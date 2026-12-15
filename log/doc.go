// Package log is titen's thin layer over zerolog: trace IDs on every line, typed fields, loggers scoped through
// the context, a stack trace on error lines, and one canonical summary line per request or job.
//
// # Quick start
//
//	import (
//		"context"
//
//		"github.com/jangkau-solusi-digital/titen/log"
//	)
//
//	func checkout(ctx context.Context, order Order) error {
//		ctx = log.With(ctx, log.Str("order_id", order.ID)) // on every later line in this scope
//		log.Info(ctx, "charging card", log.Int("items", len(order.Items))) // trace_id, span_id from ctx
//
//		if err := charge(ctx, order); err != nil {
//			log.Error(ctx, "charge failed", log.Err(err)) // adds error_code and a stack field
//			return err
//		}
//
//		log.Add(ctx, log.Stringer("amount", order.Total)) // on the request's summary line only
//
//		return nil
//	}
//
// titen.Setup configures the base logger for you (JSON on stdout, info level, the service name on every line).
// Inside a request handled by titen's servers or consumers, the context's logger also carries request_id.
//
// # Writing lines
//
// Debug, Info, Warn and Error take the context, the message and typed fields, and write the line right away;
// Level does the same at a level you pick. It's the same shape as With and Add, so a field you log, scope or
// put on the summary line is always built the same way. The fields slice stays on the stack: a line with a
// handful of typed fields allocates nothing, and a line below the level costs a level check.
//
// Keep keys snake_case (order_id, duration_ms), like everything titen writes. Durations are logged in
// milliseconds, so name them *_ms.
//
// When a field is expensive to build (formatting, redaction), check Enabled first:
//
//	if log.Enabled(ctx, log.DebugLevel) {
//		log.Debug(ctx, "cart", log.Str("items", describe(cart)))
//	}
//
// Need something the helpers don't have (RawJSON, Dict, sampling)? Ctx returns the zerolog logger, and Event
// starts a zerolog event at a level with titen's stack handling, for lines built step by step. Fields writes
// titen fields onto either:
//
//	log.Ctx(ctx).Info().Ctx(ctx).RawJSON("payload", body).Msg("webhook received")
//
// # Typed fields
//
// Str, Int, Int64, Uint64, Float64, Bool, Dur, Time, Strs, Err, NamedErr, Stringer and Any build fields that
// are typed at compile time and cost about the same as zerolog's native chain. Any uses reflection and is
// about 2.6x slower with 5x the allocations, so keep it off hot paths. Log decimal.Decimal, UUIDs and other
// value types with Stringer.
//
// # Scoped loggers and the canonical line
//
// With returns a context whose logger carries fields on every later line. It replaces the zerolog chain
// log.Ctx(ctx).With().Str(...).Logger().WithContext(ctx).
//
// The http/server middleware and titen.Run put a field bag in the context of each request or job (NewBag), and
// write it once, on the summary line, when the work ends (AppendBag). Two ways to fill it:
//
//   - Add puts fields on the summary line only. Use it for facts about the request you don't need on every
//     line: the amount charged, the PSP that answered, how many rows were expired.
//   - With puts fields on every later line in its scope and, when a bag is around, on the summary line too.
//     So metadata you forward through the context (order_id, user_id, tenant) also reaches the one line you
//     search for first.
//
// Both are safe from any goroutine. A bag holds at most MaxBagFields fields and MaxBagBytes bytes; extra
// fields are dropped and counted in log_dropped_fields, so a loop calling With or Add can't grow a line
// without limit.
//
// # Stack traces
//
// An error line (Error, or Level and Event at error and above) that carries an error in the Err field gets
// a stack field: one "package.Function dir/file.go:line" per line, at most 32 frames, runtime frames left out:
//
//	"stack": "orders.(*Repo).Load orders/repo.go:42\norders.(*Service).Checkout orders/svc.go:88\n..."
//
// The stack shows where the error came from when the error knows it: errors wrapped with WithStack, errors
// with a Stack() []uintptr method, pkg/errors-style StackTrace() methods, and titen.PanicError (the panicking
// frame). Otherwise it shows where the line was logged. Errors built with titen's errs package (errs.New,
// errs.Wrap, errs.WrapAs) already carry their stack. For other errors that travel far before being logged, wrap
// them with WithStack where they're created:
//
//	if err := row.Scan(&o.ID); err != nil {
//		return log.WithStack(err)
//	}
//
// When the error carries a code (titen's errs package, or any error with an ErrorCode() string method), Err also
// adds error_code with the code's name, outermost first, so a search for error_code="ORDER_SOLD_OUT" finds every
// line about it:
//
//	"error": "load order o_1: order not found", "error_code": "NOT_FOUND", "stack": "..."
//
// Only the error path pays for it: about 1 µs and 9 allocations per error line, while debug, info and warn
// lines are unchanged (go test -bench ErrorLine ./log). Turn it off with titen.WithLogStack(false) or
// TITEN_LOG_STACK=false. Lines started from zerolog directly (log.Ctx(ctx).Error()) don't get a stack; use
// the helpers or Event.
//
// # Secrets
//
// Secret wraps credentials and personal data so they render as [REDACTED] in fmt, JSON, zerolog and slog
// output, while still decoding from JSON request bodies. Read the value explicitly with Value.
//
// # slog
//
// Slog returns a *slog.Logger writing through the base zerolog logger, for libraries that log with log/slog.
//
// # Testing
//
// titentest captures log lines for you. Without it, build a logger with New and swap it in with Replace,
// which only touches titen's own base logger and is safe while other goroutines log:
//
//	restore := log.Replace(log.New(log.Config{Writer: &buf}))
//	defer restore()
//
// # Gotchas
//
//   - zerolog events have pointer receivers: always finish an event with Msg or Send, never keep it around.
//   - Write a canonical line with the context the bag was created in, not one returned by With: that logger
//     already carries the With fields, so they would be written twice.
//   - Setup writes zerolog's package globals; call it once at startup (titen.Setup does), never in tests.
package log
