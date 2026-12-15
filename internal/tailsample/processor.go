package tailsample

import (
	"context"
	"encoding/binary"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Reasons a trace was kept or dropped, recorded on titen.sampler.traces.
const (
	reasonError    = "error"
	reasonSlow     = "slow"
	reasonRatio    = "ratio"
	reasonForced   = "forced"
	reasonOverflow = "overflow"
	reasonNone     = "none"
)

const (
	// shardCount splits the buffers so concurrent traces rarely contend on one lock.
	shardCount = 16

	// maxRootWait bounds how long a trace with a still-running local root stays buffered.
	maxRootWait = 10 * time.Minute
)

var _ sdktrace.SpanProcessor = (*Processor)(nil)

// traceBuf holds the ended spans of one undecided trace.
type traceBuf struct {
	created   time.Time
	spans     []sdktrace.ReadOnlySpan
	openRoots int
	forced    bool
	hasError  bool
	slow      bool
}

// decision is a remembered keep/drop for spans that end after their local root.
type decision struct {
	expires time.Time
	keep    bool
}

// shard is one lock's worth of buffered traces and decisions.
type shard struct {
	traces  map[trace.TraceID]*traceBuf
	decided map[trace.TraceID]decision
	mu      sync.Mutex
}

// New builds a processor that hands the spans of kept traces to next (nil drops everything) and starts its
// sweeper; Shutdown stops it. Decisions are counted on titen.sampler.traces, created from meter. Install it with
// its Sampler on the tracer provider.
func New(ctx context.Context, next sdktrace.SpanProcessor, cfg Config, meter metric.Meter) *Processor {
	p := &Processor{
		ctx:         context.WithoutCancel(ctx),
		next:        next,
		cfg:         cfg,
		bound:       ratioBound(cfg.Ratio),
		maxPerShard: max(cfg.MaxTraces/shardCount, 1),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
		now:         time.Now,
	}

	for i := range p.shards {
		p.shards[i].traces = make(map[trace.TraceID]*traceBuf)
		p.shards[i].decided = make(map[trace.TraceID]decision)
	}

	p.decisions, _ = meter.Int64Counter("titen.sampler.traces",
		metric.WithDescription("Traces decided by the titen tail sampler."), metric.WithUnit("{trace}"))

	go p.sweepLoop()

	return p
}

// Sampler returns the sampler to install next to p: it records and samples every span, and adds titen=k to the
// trace state of new spans whose trace p was told to keep, so the flag propagates downstream.
func (p *Processor) Sampler() sdktrace.Sampler { return sampler{p: p} }

// Keep marks the trace in ctx to be kept, whatever its outcome. Spans started after the call carry the keep flag
// downstream (trace state titen=k). It is a no-op when ctx carries no span.
func (p *Processor) Keep(ctx context.Context) {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return
	}

	p.forceKeep(sc.TraceID())
}

// Kept reports whether the trace in ctx is already marked to be kept (by Keep, an upstream service, or a recorded
// error). It is false when ctx carries no span.
func (p *Processor) Kept(ctx context.Context) bool {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return false
	}

	if sc.TraceState().Get(traceStateKey) == traceStateKeep {
		return true
	}

	return p.isMarked(sc.TraceID())
}

// OnStart implements sdktrace.SpanProcessor: it registers the span's trace in the buffer and counts open
// local roots.
func (p *Processor) OnStart(_ context.Context, s sdktrace.ReadWriteSpan) {
	id := s.SpanContext().TraceID()
	sh := p.shard(id)

	sh.mu.Lock()
	defer sh.mu.Unlock()

	if d, ok := sh.decided[id]; ok && p.now().Before(d.expires) {
		return
	}

	buf := sh.traces[id]
	if buf == nil {
		if len(sh.traces) >= p.maxPerShard {
			p.overflowLocked(sh, id, s)
			return
		}

		buf = &traceBuf{created: p.now()}
		sh.traces[id] = buf
	}

	if isLocalRoot(s) {
		buf.openRoots++
	}

	if s.SpanContext().TraceState().Get(traceStateKey) == traceStateKeep {
		buf.forced = true
	}
}

// OnEnd implements sdktrace.SpanProcessor: it buffers the span, or forwards it if its trace is already decided,
// and decides the trace when its last local root ends.
func (p *Processor) OnEnd(s sdktrace.ReadOnlySpan) {
	id := s.SpanContext().TraceID()
	sh := p.shard(id)

	sh.mu.Lock()

	if d, ok := sh.decided[id]; ok && p.now().Before(d.expires) {
		sh.mu.Unlock()

		if d.keep {
			p.forward(s)
		}

		return
	}

	spans, keep := p.bufferLocked(sh, id, s)
	sh.mu.Unlock()

	if keep {
		p.forward(spans...)
	}
}

// Shutdown implements sdktrace.SpanProcessor: it stops the sweeper, decides every pending trace and shuts down
// the exporting processor.
func (p *Processor) Shutdown(ctx context.Context) error {
	p.stopOnce.Do(func() {
		close(p.stop)
		<-p.done
		p.sweep(true)
	})

	if p.next == nil {
		return nil
	}

	return p.next.Shutdown(ctx)
}

// ForceFlush implements sdktrace.SpanProcessor by flushing the exporting processor; undecided traces stay
// buffered.
func (p *Processor) ForceFlush(ctx context.Context) error {
	if p.next == nil {
		return nil
	}

	return p.next.ForceFlush(ctx)
}

// overflowLocked decides a new trace at once by ratio (or an upstream keep flag) when the shard is full,
// instead of buffering it.
func (p *Processor) overflowLocked(sh *shard, id trace.TraceID, s sdktrace.ReadWriteSpan) {
	keep := p.inRatio(id) || s.SpanContext().TraceState().Get(traceStateKey) == traceStateKeep
	sh.decided[id] = decision{keep: keep, expires: p.now().Add(p.cfg.DecisionTTL)}
	p.record(keep, reasonOverflow)
}

// bufferLocked adds an ended span to its trace and decides the trace when its last local root ended or the
// trace hit its span bound. It returns the spans to export, if any.
func (p *Processor) bufferLocked(sh *shard, id trace.TraceID, s sdktrace.ReadOnlySpan) ([]sdktrace.ReadOnlySpan, bool) {
	buf := sh.traces[id]
	if buf == nil { // decision expired or never buffered: keep it bounded and let the sweeper decide
		buf = &traceBuf{created: p.now()}
		sh.traces[id] = buf
	}

	buf.spans = append(buf.spans, s)
	if spanFailed(s) {
		buf.hasError = true
	}

	root := isLocalRoot(s)
	if root {
		buf.openRoots--
		buf.slow = buf.slow || s.EndTime().Sub(s.StartTime()) >= p.cfg.SlowThreshold
	}

	if (root && buf.openRoots <= 0) || len(buf.spans) >= p.cfg.MaxSpansPerTrace {
		return p.decideLocked(sh, id, buf)
	}

	return nil, false
}

// decideLocked decides a buffered trace, remembers the decision for late spans and returns the spans to export.
func (p *Processor) decideLocked(sh *shard, id trace.TraceID, buf *traceBuf) ([]sdktrace.ReadOnlySpan, bool) {
	keep, reason := p.verdict(id, buf)

	delete(sh.traces, id)
	if len(sh.decided) < p.maxPerShard*4 {
		sh.decided[id] = decision{keep: keep, expires: p.now().Add(p.cfg.DecisionTTL)}
	}

	p.record(keep, reason)

	return buf.spans, keep
}

// verdict applies the keep rules in priority order.
func (p *Processor) verdict(id trace.TraceID, buf *traceBuf) (bool, string) {
	switch {
	case buf.hasError:
		return true, reasonError
	case buf.forced:
		return true, reasonForced
	case buf.slow:
		return true, reasonSlow
	case p.inRatio(id):
		return true, reasonRatio
	default:
		return false, reasonNone
	}
}

// record counts one decision on titen.sampler.traces.
func (p *Processor) record(keep bool, reason string) {
	d := "drop"
	if keep {
		d = "keep"
	}

	p.decisions.Add(p.ctx, 1, metric.WithAttributes(
		attribute.String("titen.sampler.decision", d), attribute.String("titen.sampler.reason", reason)))
}

// forward hands kept spans to the exporting processor.
func (p *Processor) forward(spans ...sdktrace.ReadOnlySpan) {
	if p.next == nil {
		return
	}

	for _, s := range spans {
		p.next.OnEnd(s)
	}
}

// forceKeep marks a trace as kept, whether it is still buffered or already decided.
func (p *Processor) forceKeep(id trace.TraceID) {
	sh := p.shard(id)

	sh.mu.Lock()
	defer sh.mu.Unlock()

	if d, ok := sh.decided[id]; ok {
		d.keep = true
		sh.decided[id] = d

		return
	}

	if buf := sh.traces[id]; buf != nil {
		buf.forced = true
	}
}

// isForced reports whether a buffered trace was marked with KeepTrace.
func (p *Processor) isForced(id trace.TraceID) bool {
	sh := p.shard(id)

	sh.mu.Lock()
	defer sh.mu.Unlock()

	if buf := sh.traces[id]; buf != nil {
		return buf.forced
	}

	return false
}

// isMarked reports whether a trace will be kept so far (forced or failed), or was kept.
func (p *Processor) isMarked(id trace.TraceID) bool {
	sh := p.shard(id)

	sh.mu.Lock()
	defer sh.mu.Unlock()

	if buf := sh.traces[id]; buf != nil {
		return buf.forced || buf.hasError
	}

	if d, ok := sh.decided[id]; ok {
		return d.keep
	}

	return false
}

// sweepLoop runs sweep every half decision TTL until Shutdown.
func (p *Processor) sweepLoop() {
	defer close(p.done)

	t := time.NewTicker(p.cfg.DecisionTTL / 2)
	defer t.Stop()

	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.sweep(false)
		}
	}
}

// sweep forgets expired decisions and decides traces that have waited too long (spans whose local root ended
// long ago, or roots that never end). With all=true it decides everything (shutdown).
func (p *Processor) sweep(all bool) {
	now := p.now()

	for i := range p.shards {
		sh := &p.shards[i]

		sh.mu.Lock()
		out := p.sweepShardLocked(sh, now, all)
		sh.mu.Unlock()

		p.forward(out...)
	}
}

// sweepShardLocked sweeps one shard and returns the spans of the traces it kept.
func (p *Processor) sweepShardLocked(sh *shard, now time.Time, all bool) []sdktrace.ReadOnlySpan {
	for id, d := range sh.decided {
		if !now.Before(d.expires) {
			delete(sh.decided, id)
		}
	}

	var out []sdktrace.ReadOnlySpan

	for id, buf := range sh.traces {
		// Orphans (no open local root) wait one TTL; traces with a running root wait up to maxRootWait.
		limit := p.cfg.DecisionTTL
		if buf.openRoots > 0 {
			limit = maxRootWait
		}

		if !all && now.Sub(buf.created) < limit {
			continue
		}

		if spans, keep := p.decideLocked(sh, id, buf); keep {
			out = append(out, spans...)
		}
	}

	return out
}

// inRatio reports whether the trace ID falls in the random keep ratio.
func (p *Processor) inRatio(id trace.TraceID) bool {
	return binary.BigEndian.Uint64(id[8:16])>>1 < p.bound
}

// shard returns the shard owning a trace.
func (p *Processor) shard(id trace.TraceID) *shard { return &p.shards[id[15]%shardCount] }

// ratioBound mirrors sdktrace.TraceIDRatioBased so decisions are consistent with other OTel SDKs for the same
// trace ID.
func ratioBound(r float64) uint64 { return uint64(r * (1 << 63)) }

// isLocalRoot reports whether s is the first span of its trace in this process.
func isLocalRoot(s sdktrace.ReadOnlySpan) bool {
	parent := s.Parent()

	return !parent.IsValid() || parent.IsRemote()
}

// spanFailed reports whether s has status Error or recorded an exception.
func spanFailed(s sdktrace.ReadOnlySpan) bool {
	if s.Status().Code == codes.Error {
		return true
	}

	for _, e := range s.Events() {
		if e.Name == "exception" {
			return true
		}
	}

	return false
}
