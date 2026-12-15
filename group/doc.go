// Package group runs concurrent tasks like golang.org/x/sync/errgroup, except each task is observed with
// titen.Run and a panicking task can't take the process down.
//
// # Quick start
//
//	import (
//		"context"
//
//		"github.com/jangkau-solusi-digital/titen/group"
//	)
//
//	func reconcileAll(ctx context.Context, ids []string) error {
//		g, ctx := group.WithContext(ctx)
//		g.SetLimit(8) // at most 8 tasks at once
//
//		for _, id := range ids {
//			g.Go("orders.reconcile.one", func(ctx context.Context) error {
//				return reconcile(ctx, id)
//			})
//		}
//
//		return g.Wait() // the first error, a recovered panic included
//	}
//
// # What you get per task
//
//   - A child span named after the task, and a titen.run.duration measurement.
//   - A log line only when the task fails (successful tasks log at debug), with the error and its stack.
//   - Panics recovered into a *titen.PanicError. In a plain errgroup a panic in any goroutine crashes the
//     whole service.
//   - The first error cancels the group's context, so the other tasks can stop early.
//
// Fields a task adds with log.Add or log.With land on the canonical line of the surrounding request or job.
//
// # Gotchas
//
//   - Use the context each task receives (or the one WithContext returns): it's the one that gets cancelled.
//   - Task names go on metrics, so keep them constant ("orders.reconcile.one"), never per-item IDs.
//   - Go blocks once the limit is reached; TryGo returns false instead.
package group
