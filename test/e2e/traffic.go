package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// traffic remembers what was sent, so the checks can look for it.
type traffic struct {
	statusCounts  map[int]int
	brokenID      string // request ID of a request whose pricing call fails (503 → retries → 503 Unavailable)
	boomID        string // request ID of a request that panics
	slowID        string // request ID of a request slower than the 1s threshold
	orderID       string // request ID of a successful POST /orders
	flakyID       string // request ID of an order whose first gRPC stock check fails (Unavailable → retry → 201)
	soldOutID     string // request ID of an order the gRPC stock service refuses (ORDER_SOLD_OUT → 409)
	secretMarker  string // must never show up in Loki
	soldOutBody   []byte // the response body of that order
	soldOutStatus int
	created       atomic.Int64
	statusCountMu sync.Mutex
}

// sendTraffic runs the scripted requests once (the ones the checks look for), then keeps a steady mixed load until
// load has passed.
func sendTraffic(ctx context.Context, pods []string, load time.Duration) *traffic {
	t := &traffic{statusCounts: map[int]int{}, secretMarker: "sk_live_e2e_" + strconv.FormatInt(time.Now().Unix(), 10)}

	t.orderID = t.do(ctx, http.MethodPost, pods[0]+"/orders", `{"id":"o-e2e-1","sku":"sku-1"}`)
	t.brokenID = t.do(ctx, http.MethodPost, pods[len(pods)-1]+"/orders?api_key="+t.secretMarker, `{"id":"o-e2e-broken","sku":"broken"}`)
	t.flakyID = t.do(ctx, http.MethodPost, pods[0]+"/orders", `{"id":"o-e2e-flaky","sku":"flaky"}`)
	t.soldOutID, t.soldOutStatus, t.soldOutBody = t.send(ctx, http.MethodPost, pods[0]+"/orders", `{"id":"o-e2e-sold-out","sku":"sold-out"}`)
	t.slowID = t.do(ctx, http.MethodGet, pods[0]+"/slow?ms=1300", "")
	t.boomID = t.do(ctx, http.MethodGet, pods[0]+"/boom", "")
	t.do(ctx, http.MethodGet, pods[0]+"/orders/o-e2e-1?api_key="+t.secretMarker, "")

	deadline := time.Now().Add(load)

	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() { t.steady(ctx, pods, w, deadline) })
	}
	wg.Wait()

	return t
}

// steady is one load worker: a realistic mix of creates, reads, misses, bad input and the occasional failure.
func (t *traffic) steady(ctx context.Context, pods []string, worker int, deadline time.Time) {
	for i := 0; time.Now().Before(deadline) && ctx.Err() == nil; i++ {
		pod := pods[(worker+i)%len(pods)]
		id := fmt.Sprintf("o-%d-%d", worker, i)

		switch {
		case i%40 == 39:
			t.do(ctx, http.MethodGet, pod+"/boom", "")
		case i%25 == 24:
			t.do(ctx, http.MethodPost, pod+"/orders", `{"id":"`+id+`","sku":"broken"}`)
		case i%20 == 19:
			t.do(ctx, http.MethodPost, pod+"/orders", `{"id":"`+id+`","sku":"sold-out"}`)
		case i%16 == 15:
			t.do(ctx, http.MethodPost, pod+"/orders", `{"id":"`+id+`","sku":"flaky"}`)
		case i%15 == 14:
			t.do(ctx, http.MethodPost, pod+"/orders", `{"sku":`) // malformed JSON
		case i%10 == 9:
			t.do(ctx, http.MethodGet, pod+"/orders/missing-"+id, "")
		case i%2 == 0:
			t.do(ctx, http.MethodPost, pod+"/orders", fmt.Sprintf(`{"id":%q,"sku":"sku-%d"}`, id, i%5))
		default:
			t.do(ctx, http.MethodGet, pod+fmt.Sprintf("/orders/o-%d-%d", worker, i-1), "")
		}

		time.Sleep(50 * time.Millisecond)
	}
}

// do sends one request and returns the X-Request-Id the server answered with.
func (t *traffic) do(ctx context.Context, method, url, body string) string {
	id, _, _ := t.send(ctx, method, url, body)

	return id
}

// send sends one request and returns the X-Request-Id, the status and the body the server answered with.
func (t *traffic) send(ctx context.Context, method, url, body string) (requestID string, status int, respBody []byte) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewBufferString(body))
	if err != nil {
		return "", 0, nil
	}

	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, nil
	}
	defer resp.Body.Close()

	respBody, _ = io.ReadAll(resp.Body)

	t.statusCountMu.Lock()
	t.statusCounts[resp.StatusCode]++
	t.statusCountMu.Unlock()

	if resp.StatusCode == http.StatusCreated {
		t.created.Add(1)
	}

	return resp.Header.Get("X-Request-Id"), resp.StatusCode, respBody
}
