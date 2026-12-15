package log

import (
	"context"
	"sync"

	"github.com/rs/zerolog"
)

// Bounds for a field bag, so a loop calling Add can't grow a log line without limit.
const (
	MaxBagFields = 64
	MaxBagBytes  = 8 << 10
)

// bagKey is the context key of the field bag.
type bagKey struct{}

// bag collects fields from anywhere in a request or job; they're written once, on the canonical log line.
type bag struct {
	fields  []Field
	bytes   int
	dropped int
	mu      sync.Mutex
}

// NewBag returns a context carrying a fresh field bag. Server middleware and titen.Run call it for each local root.
func NewBag(ctx context.Context) context.Context {
	return context.WithValue(ctx, bagKey{}, &bag{})
}

// HasBag reports whether ctx carries a field bag.
func HasBag(ctx context.Context) bool {
	return bagFrom(ctx) != nil
}

// Add puts fields on the current request's or job's canonical log line, wherever in the call tree it is called.
// It is safe for concurrent use. Later values for the same key are written after earlier ones.
// It returns false when ctx has no bag (fields are then dropped) or the bag is full.
func Add(ctx context.Context, fields ...Field) bool {
	b := bagFrom(ctx)
	if b == nil {
		return false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	all := true
	for _, f := range fields {
		if !b.addLocked(f) {
			b.dropped++
			all = false
		}
	}

	return all
}

// BagFields returns a copy of the fields collected in ctx's bag.
func BagFields(ctx context.Context) []Field {
	b := bagFrom(ctx)
	if b == nil {
		return nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]Field(nil), b.fields...)
}

// AppendBag writes the bag's fields onto e, plus log_dropped_fields when the bag overflowed. Write the canonical
// line with the context the bag was created in (not one returned by With, whose logger already has its fields).
func AppendBag(ctx context.Context, e *zerolog.Event) *zerolog.Event {
	b := bagFrom(ctx)
	if b == nil {
		return e
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	e = Fields(e, b.fields...)
	if b.dropped > 0 {
		e = e.Int("log_dropped_fields", b.dropped)
	}

	if pcs := b.originStackLocked(); pcs != nil && !noStacks.Load() {
		e = e.Str(zerolog.ErrorStackFieldName, formatStack(pcs, false))
	}

	return e
}

// originStackLocked returns the origin stack of the first error field that carries one (WithStack), or nil.
func (b *bag) originStackLocked() []uintptr {
	for _, f := range b.fields {
		if err, ok := f.val.(error); ok && f.kind == kindError {
			if pcs := originStack(err); pcs != nil {
				return pcs
			}
		}
	}

	return nil
}

// addLocked appends f unless it would break the bag's bounds.
func (b *bag) addLocked(f Field) bool {
	sz := f.size()
	if len(b.fields) >= MaxBagFields || b.bytes+sz > MaxBagBytes {
		return false
	}

	b.fields = append(b.fields, f)
	b.bytes += sz

	return true
}

// bagFrom returns the bag in ctx, or nil.
func bagFrom(ctx context.Context) *bag {
	b, _ := ctx.Value(bagKey{}).(*bag)

	return b
}
