package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// DefaultCoalesceMaxBodyBytes is how much of a shared response body is buffered for the waiting callers.
const DefaultCoalesceMaxBodyBytes = 1 << 20 // 1 MiB

// Values of the outcome attribute of titen.http.client.coalesced.
const (
	outcomeShared   = "shared"
	outcomeFallback = "fallback"
)

// coalesceVaryHeaders are the request headers that change the response, so requests that differ in them never
// share one. Conditional headers are included: a 304 is only an answer to the caller that asked conditionally.
var coalesceVaryHeaders = []string{
	"Authorization", "Cookie", "Accept", "Accept-Encoding", "Range", "If-None-Match", "If-Modified-Since",
}

var _ io.ReadCloser = (*prefixedBody)(nil)

// CoalesceConfig configures request coalescing (WithCoalescing). Zero fields keep the defaults documented on
// each field.
type CoalesceConfig struct {
	// Headers are extra request headers that change the response (for example "X-Tenant" or "Accept-Language").
	// Requests that differ in any of them are never coalesced. Authorization, Cookie, Accept, Accept-Encoding,
	// Range, If-None-Match and If-Modified-Since are always part of the key.
	Headers []string

	// MaxBodyBytes is how much of the shared response body is buffered for the waiting callers. Default 1 MiB,
	// never more than WithMaxResponseBytes. A bigger body goes to the first caller only, as a stream; the others
	// send their own request.
	MaxBodyBytes int64
}

// coalescer tracks the requests currently in flight, by key.
type coalescer struct {
	flights map[[sha256.Size]byte]*flight
	headers []string // coalesceVaryHeaders plus CoalesceConfig.Headers, canonical
	maxBody int64
	mu      sync.Mutex
}

// flight is one shared upstream request and its waiting callers. Fields below done are guarded by coalescer.mu
// until done is closed; the result fields are written once, before done is closed.
type flight struct {
	ctx      context.Context // detached from the callers, bounded by the total timeout
	cancel   context.CancelFunc
	done     chan struct{}
	resp     *http.Response // shared response (Body nil) when buffered
	stream   *http.Response // over the cap: the response for the leader, until taken
	err      error
	body     []byte
	key      [sha256.Size]byte
	attempts int
	waiters  int

	buffered   bool
	finished   bool
	leaderGone bool
}

// prefixedBody is a response body that starts with bytes already read and releases contexts when closed.
type prefixedBody struct {
	io.Reader
	rc     io.Closer
	cancel func()
}

// newCoalescer returns a coalescer for cc; maxResponse is the client's response size limit (< 0: unlimited).
func newCoalescer(cc CoalesceConfig, maxResponse int64) *coalescer {
	maxBody := cc.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultCoalesceMaxBodyBytes
	}
	if maxResponse > 0 {
		maxBody = min(maxBody, maxResponse)
	}

	headers := slices.Clone(coalesceVaryHeaders)
	for _, h := range cc.Headers {
		headers = append(headers, http.CanonicalHeaderKey(h))
	}

	return &coalescer{flights: make(map[[sha256.Size]byte]*flight), headers: headers, maxBody: maxBody}
}

// Close implements io.Closer.
func (p *prefixedBody) Close() error {
	err := p.rc.Close()
	p.cancel()

	return err
}

// coalesce is the coalescing layer: identical GET/HEAD requests in flight at the same time share one upstream
// request. Everything else goes straight to the rate limiter.
func (t *transport) coalesce(ctx context.Context, c *call) (*http.Response, context.CancelFunc, error) {
	if t.coalescer == nil || !coalescable(c.req) {
		return t.limit(ctx, c)
	}

	f, leader := t.coalescer.join(t.coalescer.key(c.req), ctx, t.cfg.totalTimeout)
	if leader {
		go t.fly(f, c)
	}

	select {
	case <-f.done:
		return t.collect(ctx, c, f, leader)
	case <-ctx.Done():
		t.coalescer.leave(f, leader)
		return nil, noop, ctx.Err()
	}
}

// fly runs the shared request through the rest of the chain and buffers its body for the callers.
func (t *transport) fly(f *flight, c *call) {
	fc := &call{
		req:    c.req.WithContext(f.ctx),
		caller: f.ctx,
		host:   c.host,
		method: c.method,
		peer:   c.peer,
		route:  c.route,
	}

	resp, cancelAttempt, err := t.limit(f.ctx, fc)
	f.attempts = fc.attempts

	if err != nil {
		t.coalescer.finish(f, func() { f.err = err })
		return
	}

	buf, err := io.ReadAll(io.LimitReader(resp.Body, t.coalescer.maxBody+1))
	switch {
	case err != nil:
		release(f, resp, cancelAttempt)
		t.coalescer.finish(f, func() { f.err = err })
	case int64(len(buf)) > t.coalescer.maxBody:
		stream := streamOf(f, resp, buf, cancelAttempt)
		t.coalescer.finish(f, func() { f.stream = stream })
	default:
		release(f, resp, cancelAttempt)
		resp.Body = nil
		t.coalescer.finish(f, func() {
			f.resp = resp
			f.body = buf
			f.buffered = true
		})
	}
}

// collect turns a finished flight into this caller's result: a copy of the shared response, the stream (leader,
// body over the cap), or the caller's own request (follower, body over the cap).
func (t *transport) collect(ctx context.Context, c *call, f *flight, leader bool) (*http.Response, context.CancelFunc, error) {
	c.attempts = f.attempts

	switch {
	case f.buffered:
		if !leader {
			recordCoalesced(ctx, c, outcomeShared)
		}

		return cloneResponse(f.resp, f.body, c.req), noop, nil
	case f.err != nil:
		return nil, noop, f.err
	}

	if leader {
		if s := t.coalescer.takeStream(f); s != nil {
			s.Request = c.req
			return s, noop, nil
		}
	}

	recordCoalesced(ctx, c, outcomeFallback)
	c.attempts = 0

	return t.limit(ctx, c)
}

// join returns the flight for key, starting one (leader true) when none is in flight.
func (co *coalescer) join(key [sha256.Size]byte, caller context.Context, total time.Duration) (*flight, bool) {
	co.mu.Lock()
	defer co.mu.Unlock()

	if f, ok := co.flights[key]; ok {
		f.waiters++
		return f, false
	}

	ctx, cancelTotal := withTimeout(context.WithoutCancel(caller), total)
	ctx, cancel := context.WithCancel(ctx)

	f := &flight{ctx: ctx, done: make(chan struct{}), key: key, waiters: 1}
	f.cancel = func() {
		cancel()
		cancelTotal()
	}
	co.flights[key] = f

	return f, true
}

// leave removes a caller that gave up. The last caller to leave cancels the shared request; a leader leaving
// after the flight finished closes the stream nobody will read.
func (co *coalescer) leave(f *flight, leader bool) {
	co.mu.Lock()

	f.waiters--
	if leader {
		f.leaderGone = true
	}
	if f.waiters == 0 && !f.finished {
		f.cancel()
		co.forgetLocked(f)
	}

	var orphan *http.Response
	if leader && f.finished {
		orphan, f.stream = f.stream, nil
	}

	co.mu.Unlock()

	closeResponse(orphan)
}

// finish records the flight's result with set, stops new callers from joining, and wakes the waiting ones.
func (co *coalescer) finish(f *flight, set func()) {
	co.mu.Lock()

	set()
	f.finished = true
	co.forgetLocked(f)

	var orphan *http.Response
	if f.leaderGone {
		orphan, f.stream = f.stream, nil
	}

	co.mu.Unlock()

	closeResponse(orphan)
	close(f.done)
}

// takeStream hands the over-cap response to the leader, once.
func (co *coalescer) takeStream(f *flight) *http.Response {
	co.mu.Lock()
	defer co.mu.Unlock()

	s := f.stream
	f.stream = nil

	return s
}

// key identifies requests that may share a response: method, full URL and the response-varying headers.
// It is a hash, so credentials are not kept in memory beyond the request itself.
func (co *coalescer) key(r *http.Request) [sha256.Size]byte {
	h := sha256.New()
	writeKeyPart(h, r.Method)
	writeKeyPart(h, r.URL.String())

	for _, name := range co.headers {
		writeKeyPart(h, name)
		for _, v := range r.Header.Values(name) {
			writeKeyPart(h, v)
		}
	}

	var k [sha256.Size]byte
	h.Sum(k[:0])

	return k
}

// forgetLocked removes f from the in-flight map, if it is still the flight for its key.
func (co *coalescer) forgetLocked(f *flight) {
	if co.flights[f.key] == f {
		delete(co.flights, f.key)
	}
}

// coalescable reports whether req may share a response: GET or HEAD without a body.
func coalescable(req *http.Request) bool {
	if req.Method != http.MethodGet && req.Method != http.MethodHead && req.Method != "" {
		return false
	}

	return req.Body == nil || req.Body == http.NoBody
}

// streamOf hands the leader the over-cap response: the buffered start followed by the rest of the body.
// Closing it releases the attempt and the shared context.
func streamOf(f *flight, resp *http.Response, buf []byte, cancelAttempt context.CancelFunc) *http.Response {
	resp.Body = &prefixedBody{
		Reader: io.MultiReader(bytes.NewReader(buf), resp.Body),
		rc:     resp.Body,
		cancel: func() {
			cancelAttempt()
			f.cancel()
		},
	}

	return resp
}

// release closes the shared response body and its contexts once the body has been read.
func release(f *flight, resp *http.Response, cancelAttempt context.CancelFunc) {
	_ = resp.Body.Close()
	cancelAttempt()
	f.cancel()
}

// cloneResponse gives one caller its own copy of a shared response: own headers, own body reader, own request.
func cloneResponse(shared *http.Response, body []byte, req *http.Request) *http.Response {
	cp := *shared
	cp.Header = shared.Header.Clone()
	cp.Trailer = shared.Trailer.Clone()
	cp.Body = io.NopCloser(bytes.NewReader(body))
	cp.Request = req

	return &cp
}

// closeResponse closes resp's body, if there is a response.
func closeResponse(resp *http.Response) {
	if resp != nil {
		_ = resp.Body.Close()
	}
}

// recordCoalesced counts a follower and adds a span event to its span.
func recordCoalesced(ctx context.Context, c *call, outcome string) {
	coalescedRequests.Get().Add(ctx, 1, c.attrs(attribute.String("outcome", outcome)))

	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent(eventCoalesced, trace.WithAttributes(attribute.String("outcome", outcome)))
	}
}

// writeKeyPart writes s and a separator, so ("ab","c") and ("a","bc") hash differently.
func writeKeyPart(w io.Writer, s string) {
	_, _ = io.WriteString(w, s)
	_, _ = w.Write([]byte{0})
}
