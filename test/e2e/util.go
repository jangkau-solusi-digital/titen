package main

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// waitFor bounds every eventually: metrics are exported every 5s, spans in batches, logs shipped by Alloy.
const waitFor = 150 * time.Second

// eventually retries fn until it reports success or waitFor passes (telemetry arrives in batches), and returns the
// last outcome.
func eventually(ctx context.Context, fn func() (bool, string)) (bool, string) {
	deadline := time.Now().Add(waitFor)

	for {
		ok, detail := fn()
		if ok || time.Now().After(deadline) || ctx.Err() != nil {
			return ok, detail
		}

		time.Sleep(3 * time.Second)
	}
}

// fmtAny formats JSON scalars without float noise.
func fmtAny(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}

	return fmt.Sprint(v)
}
