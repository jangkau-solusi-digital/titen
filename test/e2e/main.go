package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	load := flag.Duration("load", 40*time.Second, "how long to keep steady traffic flowing")
	lgtm := flag.String("lgtm", "titen-e2e-lgtm", "host of the Grafana LGTM container")
	flag.Parse()

	pods, _ := strconv.Atoi(os.Getenv("E2E_PODS"))
	os.Exit(run(*lgtm, max(pods, 1), *load))
}

// run waits for the pods, sends traffic, checks every backend and prints the report; it returns the exit code.
func run(lgtm string, n int, load time.Duration) int {
	ctx := context.Background()

	pods := make([]string, n)
	for i := range n {
		pods[i] = fmt.Sprintf("http://titen-e2e-orders-%d:8080", i+1)
	}

	if err := waitReady(ctx, n); err != nil {
		fmt.Println("❌", err)
		return 1
	}

	b := backends{
		prom:  "http://" + lgtm + ":9090",
		tempo: "http://" + lgtm + ":3200",
		loki:  "http://" + lgtm + ":3100",
		since: time.Now(),
	}

	fmt.Printf("sending traffic to %d pods for %s…\n", n, load)
	t := sendTraffic(ctx, pods, load)
	fmt.Printf("responses by status: %v, orders created: %d\n", t.statusCounts, t.created.Load())

	r := &report{}
	checkResponses(r, t)
	checkMetrics(ctx, b, r, n)
	boomTraceID := checkTraces(ctx, b, r, t)
	checkLogs(ctx, b, r, t, boomTraceID)
	checkQueues(ctx, b, r, t)

	if r.print() > 0 {
		return 1
	}

	return 0
}

// waitReady polls each pod's admin /readyz until it answers 200.
func waitReady(ctx context.Context, n int) error {
	for i := range n {
		url := fmt.Sprintf("http://titen-e2e-orders-%d:9090/readyz", i+1)

		ok, _ := eventually(ctx, func() (bool, string) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return false, ""
			}

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return false, ""
			}
			_ = resp.Body.Close()

			return resp.StatusCode == http.StatusOK, ""
		})
		if !ok {
			return fmt.Errorf("%s never became ready", url)
		}
	}

	return nil
}
