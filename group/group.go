package group

import (
	"context"

	"golang.org/x/sync/errgroup"

	"github.com/jangkau-solusi-digital/titen"
)

// Group is a collection of named tasks working on subtasks of the same overall job.
type Group struct {
	g   *errgroup.Group
	ctx context.Context
}

// WithContext returns a Group and a derived context that is canceled when a task fails or Wait returns.
func WithContext(ctx context.Context) (*Group, context.Context) {
	g, gctx := errgroup.WithContext(ctx)
	return &Group{g: g, ctx: gctx}, gctx
}

// SetLimit limits the number of tasks running at once (n < 0 means no limit).
func (g *Group) SetLimit(n int) { g.g.SetLimit(n) }

// Go runs fn in a new goroutine as titen.Run(ctx, name, fn), logging only failures.
// The first error (including a recovered panic) cancels the group's context.
func (g *Group) Go(name string, fn func(context.Context) error) {
	g.g.Go(func() error { return titen.Run(g.ctx, name, fn, titen.RunQuiet()) })
}

// TryGo is Go that returns false instead of blocking when the limit is reached.
func (g *Group) TryGo(name string, fn func(context.Context) error) bool {
	return g.g.TryGo(func() error { return titen.Run(g.ctx, name, fn, titen.RunQuiet()) })
}

// Wait blocks until all tasks finish and returns the first error.
func (g *Group) Wait() error { return g.g.Wait() }
