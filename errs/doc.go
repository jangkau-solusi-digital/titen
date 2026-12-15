// Package errs gives your errors a code that maps to HTTP and gRPC, a message that is safe to show clients,
// context you can wrap on the way up, and a stack trace pointing where things went wrong. titen's servers turn
// these errors into the right response on their own, and titen's log lines show the code and the stack.
//
// # Quick start
//
// Declare the errors your domain returns, classify lower-level errors where they happen, and add context on the
// way up:
//
//	import (
//		"context"
//		"database/sql"
//		"errors"
//
//		"github.com/jmoiron/sqlx"
//
//		"github.com/jangkau-solusi-digital/titen/errs"
//	)
//
//	var ErrOrderNotFound = errs.Define(errs.NotFound, "order not found")
//
//	type Repo struct{ db *sqlx.DB }
//
//	func (r *Repo) Get(ctx context.Context, id string) (Order, error) {
//		var o Order
//		err := r.db.GetContext(ctx, &o, `-- name: Order/Get
//			SELECT id, sku FROM orders WHERE id = $1`, id)
//		if errors.Is(err, sql.ErrNoRows) {
//			return Order{}, errs.Wrap(ErrOrderNotFound, "order %s", id)
//		}
//
//		return o, errs.Wrap(err, "get order %s", id) // keeps the code, nil stays nil
//	}
//
// Then return the error from the handler. [github.com/jangkau-solusi-digital/titen/http/server]'s WriteErr (and gin's c.Error)
// and [github.com/jangkau-solusi-digital/titen/grpc/server] answer with the code's status, the safe message and the field
// problems:
//
//	import (
//		"net/http"
//
//		"github.com/jangkau-solusi-digital/titen/http/server"
//	)
//
//	func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
//		o, err := h.repo.Get(r.Context(), r.PathValue("id"))
//		if err != nil {
//			// 404 {"message":"order not found","data":{"code":"NOT_FOUND",...},"errors":[]}
//			server.WriteErr(w, r, err)
//			return
//		}
//
//		server.WriteResponse(w, http.StatusOK, server.Response{Data: o})
//	}
//
// # Codes
//
// The codes are gRPC's canonical codes, which Google APIs, grpc-gateway and Connect share; the HTTP statuses are
// grpc-gateway's:
//
//	Code                 HTTP  gRPC                 Use it when
//	InvalidArgument      400   INVALID_ARGUMENT     the request is malformed
//	FailedPrecondition   400   FAILED_PRECONDITION  a business rule says no in the current state
//	OutOfRange           400   OUT_OF_RANGE         a value is past the valid range
//	Unauthenticated      401   UNAUTHENTICATED      no valid credentials
//	PermissionDenied     403   PERMISSION_DENIED    known caller, not allowed
//	NotFound             404   NOT_FOUND            the thing doesn't exist
//	AlreadyExists        409   ALREADY_EXISTS       the thing to create exists
//	Aborted              409   ABORTED              a concurrency conflict; retry the whole operation
//	ResourceExhausted    429   RESOURCE_EXHAUSTED   a quota or rate limit ran out
//	Canceled             499   CANCELLED            the caller gave up
//	Internal             500   INTERNAL             a bug or a broken invariant
//	Unknown              500   UNKNOWN              nothing classified it (plain errors)
//	DataLoss             500   DATA_LOSS            unrecoverable data loss
//	Unimplemented        501   UNIMPLEMENTED        the operation isn't supported
//	Unavailable          503   UNAVAILABLE          temporarily down; retry later
//	DeadlineExceeded     504   DEADLINE_EXCEEDED    the deadline passed
//
// Unknown, DeadlineExceeded, Unimplemented, Internal, Unavailable and DataLoss are server errors
// (Code.IsServerError): they log at error level and mark the span failed. The rest are the caller's business.
//
// # Custom codes
//
// Your own code sits on top of a canonical one, which decides the transport mapping; your name travels next to it:
//
//	var (
//		CodeSoldOut = errs.MustCode("ORDER_SOLD_OUT",
//			errs.FailedPrecondition,
//			errs.WithHTTPStatus(http.StatusConflict),
//		)
//		CodePaymentRequired = errs.MustCode("PAYMENT_REQUIRED",
//			errs.FailedPrecondition,
//			errs.WithHTTPStatus(http.StatusPaymentRequired),
//		)
//	)
//
//	return errs.New(CodeSoldOut, "this item is sold out")
//
//	errs.HasCode(err, CodeSoldOut)             // true
//	errs.HasCode(err, errs.FailedPrecondition) // true: the base code matches too
//	errs.CodeOf(err)                           // errs.FailedPrecondition
//
// The name shows up as error_code on log lines, as data.code in HTTP error bodies, as the reason of the
// google.rpc.ErrorInfo detail in gRPC statuses, and as error.type on spans. Custom codes match by name, so a
// service that declares the same code recognises it in errors from titen's gRPC client. There is no registry: a
// code is a plain value in your package. MustCode panics on a name that isn't UPPER_SNAKE_CASE or reuses a
// canonical name, so typos fail at startup. Name codes per domain (ORDER_..., PAYMENT_...): two different codes
// with one name can't be told apart.
//
// # Wrapping
//
//   - Wrap(err, format, args...) adds internal context and keeps the code: use it on the way up, instead of
//     fmt.Errorf with %w.
//   - WrapAs(err, code, msg) classifies a lower-level error: the result has your code and message, err stays in
//     the chain as the cause.
//   - New(code, msg) starts a chain; Define(code, msg) declares a sentinel.
//
// errors.Is, errors.As and errors.Unwrap see through all of them, and errors.Is(err, ErrOrderNotFound) matches
// after any number of wraps. Error() returns the whole chain ("load order o_1: order not found"); the outermost
// code wins (WrapAs over an error that already has a code reclassifies it). Both return nil for a nil error.
//
// # What clients see
//
// Public(err) is the client's view: the code, its name, the message given to New, Define or WrapAs, the
// Field(key, msg) problems and the HTTP status. Error() is never part of it. For Internal, Unknown and DataLoss,
// and for plain errors without a code, clients only get "internal error": those messages tend to name
// internals. A bare context.Canceled or context.DeadlineExceeded counts as Canceled or DeadlineExceeded.
//
// # Stack traces
//
// New, Wrap and WrapAs capture the stack once per chain: the first of them in the chain records where the error
// was created, and later wraps don't capture again (nor when the chain already has a stack from titen's
// log.WithStack or a library using the same Stack() []uintptr shape). Define doesn't capture: wrap the sentinel
// where you return it. titen's log package prints that stack on error lines (log.Err) and on canonical request
// lines, together with error_code.
//
// Cost (go test -bench . ./errs): New about 0.3 to 0.9 µs and 2 allocations, nearly all of it the stack capture;
// Wrap over an error that already has a stack about 25 ns and 1 allocation. Next to the I/O that usually fails,
// that's noise.
//
// # Transports
//
//   - http/server: WriteErr(w, r, err) answers with the status, the safe message, data.code and the field
//     problems, and puts the error (with code and stack) on the request line.
//     http/gin does the same for c.Error(err) when the handler wrote nothing.
//   - grpc/server: handlers just return the error. It becomes a status with the gRPC code, the safe message,
//     BadRequest field violations and, for custom codes, an ErrorInfo with the code's name as reason. Plain errors
//     become INTERNAL "internal error" instead of leaking their text.
//   - grpc/client: errors keep working with status.Code, and CodeOf, NameOf and HasCode read them,
//     including a downstream's custom code from its ErrorInfo.
//   - http/client: a downstream's status is not your code. Classify it yourself where it matters, from the
//     *client.StatusError that client.CheckStatus returns:
//     errs.WrapAs(statusErr, errs.FromHTTPStatus(statusErr.StatusCode), "...").
//   - titen.Fail(span, err) sets error.type to the code's name; only server errors mark the span failed.
//
// # Gotchas
//
//   - A sentinel from Define has no stack; return errs.Wrap(ErrX, "...") rather than ErrX itself if you want one.
//   - Don't put internal details (hosts, SQL, IDs of other tenants) in the message given to New or WrapAs: it is
//     shown to clients. Put them in Wrap's context instead.
//   - Field problems are only shown for codes clients may see details of, never for Internal, Unknown or DataLoss.
//   - A custom code's WithHTTPStatus doesn't change the gRPC code, and metrics still count the response by its
//     HTTP status class.
package errs
