package grpcserver

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/grpcx"
	"github.com/jangkau-solusi-digital/titen/log"
)

var (
	// keepTrailer marks a call whose trace is kept, for the titen client upstream.
	keepTrailer = metadata.Pairs(KeepMetadata, "1")

	// serverErrors are the codes OpenTelemetry's RPC conventions count as server errors.
	serverErrors = map[codes.Code]bool{
		codes.Unknown:          true,
		codes.DeadlineExceeded: true,
		codes.Unimplemented:    true,
		codes.Internal:         true,
		codes.Unavailable:      true,
		codes.DataLoss:         true,
	}
)

// logged emits one "rpc" line per call when it finishes: the call summary, the payload log (when on) and every field
// the call's code added through log.Add. It turns what the handler returned into the caller's status (see
// toStatus), and sets KeepMetadata on failures the server is to blame for.
func (c *chain) logged(ctx context.Context, st *rpcState, tr transport, next func(context.Context) error) error {
	start := time.Now()
	ctx = log.NewBag(ctx)

	service, method := splitMethod(st.fullMethod)
	raw := next(ctx)
	err := toStatus(raw, service)
	code := status.Code(err)

	if serverError(code) || titen.TraceKept(ctx) {
		tr.setTrailer(keepTrailer)
	}

	e := log.Summary(ctx, levelFor(code)).
		Str("rpc_service", service).
		Str("rpc_method", method).
		Str("grpc_code", grpcx.CodeName(code)).
		Dur("duration_ms", time.Since(start)).
		Str("client_ip", st.clientIP) // request_id comes from the call's logger (see begin)

	e = appendError(e, raw)

	if st.stream {
		e = e.Int64("messages_received", st.received).Int64("messages_sent", st.sent)
	}

	if c.payload != nil {
		e = c.payload.appendTo(e, st)
	}

	log.AppendBag(ctx, e).Msg("rpc")

	return err
}

// levelFor maps a status code to the line's level: info for OK, error for failures the server is to blame for,
// warn for the rest (the caller's mistakes, cancellations, missing data).
func levelFor(code codes.Code) zerolog.Level {
	switch {
	case code == codes.OK:
		return zerolog.InfoLevel
	case serverError(code):
		return zerolog.ErrorLevel
	default:
		return zerolog.WarnLevel
	}
}

// serverError reports whether the server is to blame for a failure with this code.
func serverError(code codes.Code) bool { return serverErrors[code] }

// appendError puts what the handler returned on the line: a status error as its message (what the caller saw), any
// other error whole, with its error_code and stack, since the caller only got a safe message.
func appendError(e *zerolog.Event, err error) *zerolog.Event {
	if err == nil {
		return e
	}

	if s, direct := err.(grpcStatuser); direct && errs.NameOf(err) == "" {
		return e.Str("error", s.GRPCStatus().Message())
	}

	return log.Err(err).AppendTo(e)
}

// splitMethod turns "/pkg.Service/Method" into "pkg.Service" and "pkg.Service/Method" (the fully qualified method,
// as OpenTelemetry's rpc.method and the span name have it).
func splitMethod(fullMethod string) (service, method string) {
	method = strings.TrimPrefix(fullMethod, "/")
	service, _, _ = strings.Cut(method, "/")

	return service, method
}
