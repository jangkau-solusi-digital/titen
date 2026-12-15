// Testify, sub-tests: each case arranges a different set of spans. An internal test: it drives Processor directly
// and reads its shards.
package tailsample

import (
	"cmp"
	"context"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
)

type tailHarness struct {
	tp     *sdktrace.TracerProvider
	p      *Processor
	rec    *tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	tracer trace.Tracer
}

func setupProcessorTest(t *testing.T, cfg Config) *tailHarness {
	t.Helper()

	cfg.SlowThreshold = cmp.Or(cfg.SlowThreshold, time.Second)
	cfg.MaxSpansPerTrace = cmp.Or(cfg.MaxSpansPerTrace, 1000)
	cfg.MaxTraces = cmp.Or(cfg.MaxTraces, 10000)
	cfg.DecisionTTL = cmp.Or(cfg.DecisionTTL, 10*time.Second)
	rec := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	p := New(context.Background(), rec, cfg, mp.Meter("test"))
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(p.Sampler()), sdktrace.WithSpanProcessor(p))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	return &tailHarness{tp: tp, p: p, rec: rec, reader: reader, tracer: tp.Tracer("test")}
}

func (h *tailHarness) exported() []string {
	var names []string
	for _, s := range h.rec.Ended() {
		names = append(names, s.Name())
	}

	return names
}

func (h *tailHarness) decisions(t *testing.T) map[string]int64 {
	t.Helper()

	sum, _ := metrictest.Collect(t, h.reader)["titen.sampler.traces"].Data.(metricdata.Sum[int64])

	out := map[string]int64{}
	for _, dp := range sum.DataPoints {
		d, _ := dp.Attributes.Value("titen.sampler.decision")
		r, _ := dp.Attributes.Value("titen.sampler.reason")
		out[d.AsString()+"/"+r.AsString()] += dp.Value
	}

	return out
}

func TestProcessor_OnEnd(t *testing.T) {
	t.Parallel()

	t.Run("given a fast successful trace when it ends then drops it", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})

		ctx, root := h.tracer.Start(context.Background(), "root")
		_, child := h.tracer.Start(ctx, "child")
		child.End()
		root.End()

		assert.Empty(t, h.exported())
		assert.Equal(t, int64(1), h.decisions(t)["drop/none"])
	})

	t.Run("given an error in any span when the trace ends then keeps the whole trace", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})

		ctx, root := h.tracer.Start(context.Background(), "root")
		_, child := h.tracer.Start(ctx, "child")
		child.SetStatus(codes.Error, "boom")
		child.End()
		root.End()

		assert.ElementsMatch(t, []string{"child", "root"}, h.exported())
		assert.Equal(t, int64(1), h.decisions(t)["keep/error"])
	})

	t.Run("given a recorded exception when the trace ends then keeps it", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})

		_, root := h.tracer.Start(context.Background(), "root")
		root.RecordError(assert.AnError)
		root.End()

		assert.Equal(t, []string{"root"}, h.exported())
	})

	t.Run("given a trace slower than the threshold when it ends then keeps it and drops the fast one", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{SlowThreshold: 20 * time.Millisecond})
		start := time.Now()

		_, root := h.tracer.Start(context.Background(), "root", trace.WithTimestamp(start))
		root.End(trace.WithTimestamp(start.Add(25 * time.Millisecond)))
		_, fast := h.tracer.Start(context.Background(), "fast", trace.WithTimestamp(start))
		fast.End(trace.WithTimestamp(start.Add(5 * time.Millisecond)))

		assert.Equal(t, []string{"root"}, h.exported())
		assert.Equal(t, int64(1), h.decisions(t)["keep/slow"])
	})

	t.Run("given a ratio of 1 when traces end then keeps every one", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{Ratio: 1})

		for range 20 {
			_, s := h.tracer.Start(context.Background(), "r")
			s.End()
		}

		assert.Len(t, h.exported(), 20)
	})

	t.Run("given a remote parent carrying the keep flag when the span ends then keeps it", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})
		ts, err := trace.TraceState{}.Insert("titen", "k")
		assert.NoError(t, err)
		parent := trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: trace.FlagsSampled, TraceState: ts, Remote: true,
		})

		_, s := h.tracer.Start(trace.ContextWithRemoteSpanContext(context.Background(), parent), "server")
		s.End()

		assert.Equal(t, []string{"server"}, h.exported())
	})

	t.Run("given spans ending after their root when the trace is decided then they follow the decision", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})

		ctx, root := h.tracer.Start(context.Background(), "kept-root")
		_, late := h.tracer.Start(ctx, "kept-late")
		root.SetStatus(codes.Error, "x")
		root.End()
		late.End()
		ctx2, root2 := h.tracer.Start(context.Background(), "drop-root")
		_, late2 := h.tracer.Start(ctx2, "drop-late")
		root2.End()
		late2.End()

		assert.ElementsMatch(t, []string{"kept-root", "kept-late"}, h.exported())
	})

	t.Run("given more open traces than the buffer when they end then the overflow is decided at once", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{MaxTraces: shardCount})
		var open []trace.Span

		for range 200 {
			_, s := h.tracer.Start(context.Background(), "open")
			open = append(open, s)
		}
		for _, s := range open {
			s.End()
		}

		assert.Positive(t, h.decisions(t)["drop/overflow"])
		assert.LessOrEqual(t, len(h.p.shards[0].traces), 1)
	})

	t.Run("given a trace reaching the span bound when its children end then decides it early", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{MaxSpansPerTrace: 3})
		ctx, root := h.tracer.Start(context.Background(), "root")
		t.Cleanup(func() { root.End() })

		for range 3 {
			_, c := h.tracer.Start(ctx, "child")
			c.End()
		}

		assert.Equal(t, int64(1), h.decisions(t)["drop/none"])
	})

	t.Run("given concurrent traces when they end then every one is decided once and nothing stays buffered", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})
		var wg sync.WaitGroup

		for i := range 64 {
			wg.Go(func() { runTraces(h.tracer, i, 200) })
		}
		wg.Wait()

		d := h.decisions(t)
		assert.Equal(t, int64(64*200), d["keep/error"]+d["drop/none"])
		assert.Len(t, h.exported(), int(d["keep/error"])*5)
		assert.Zero(t, bufferedTraces(h.p))
	})
}

func TestProcessor_inRatio(t *testing.T) {
	t.Parallel()

	t.Run("given random trace IDs when checked then agrees with OTel's TraceIDRatioBased sampler", func(t *testing.T) {
		t.Parallel()

		p := &Processor{bound: ratioBound(0.1)}
		ref := sdktrace.TraceIDRatioBased(0.1)
		kept, disagreements := 0, 0

		for range 20000 {
			var id trace.TraceID
			_, _ = rand.Read(id[:])
			want := ref.ShouldSample(sdktrace.SamplingParameters{TraceID: id}).Decision == sdktrace.RecordAndSample
			if want != p.inRatio(id) {
				disagreements++
			}
			if want {
				kept++
			}
		}

		assert.Zero(t, disagreements)
		assert.InDelta(t, 2000, kept, 300)
	})
}

func TestProcessor_Shutdown(t *testing.T) {
	t.Parallel()

	t.Run("given a still-open trace with a failed child when shut down then decides and exports it", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})
		ctx, root := h.tracer.Start(context.Background(), "never-ends")
		t.Cleanup(func() { root.End() })
		_, child := h.tracer.Start(ctx, "failed-child")
		child.SetStatus(codes.Error, "x")
		child.End()

		err := h.p.Shutdown(context.Background())

		assert.NoError(t, err)
		assert.Equal(t, []string{"failed-child"}, h.exported())
	})
}

func TestProcessor_Keep(t *testing.T) {
	t.Parallel()

	t.Run("given an open trace when Keep is called then keeps the trace and propagates the flag", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})
		ctx, root := h.tracer.Start(context.Background(), "root")
		keptBefore := h.p.Kept(ctx)

		h.p.Keep(ctx)
		cctx, child := h.tracer.Start(ctx, "child")
		child.End()
		root.End()

		assert.False(t, keptBefore)
		assert.True(t, h.p.Kept(ctx))
		assert.Equal(t, "k", trace.SpanContextFromContext(cctx).TraceState().Get("titen"))
		assert.ElementsMatch(t, []string{"child", "root"}, h.exported())
		assert.Equal(t, int64(1), h.decisions(t)["keep/forced"])
	})

	t.Run("given a context without a span when Keep is called then nothing is marked", func(t *testing.T) {
		t.Parallel()

		h := setupProcessorTest(t, Config{})

		h.p.Keep(context.Background())

		assert.False(t, h.p.Kept(context.Background()))
	})
}

func runTraces(tracer trace.Tracer, worker, n int) {
	for j := range n {
		ctx, root := tracer.Start(context.Background(), "root")

		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				_, c := tracer.Start(ctx, "child")
				if (worker+j)%50 == 0 {
					c.SetStatus(codes.Error, "x")
				}
				c.End()
			})
		}
		wg.Wait()

		root.End()
	}
}

func bufferedTraces(p *Processor) int {
	n := 0
	for i := range p.shards {
		p.shards[i].mu.Lock()
		n += len(p.shards[i].traces)
		p.shards[i].mu.Unlock()
	}

	return n
}
