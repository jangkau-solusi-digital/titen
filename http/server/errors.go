package server

import (
	"context"
	"net/http"

	"github.com/rs/zerolog"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/internal/envelope"
	"github.com/jangkau-solusi-digital/titen/log"
)

// WriteResponse writes resp as JSON with the given status. Data defaults to {} and Errors to [], so clients never
// have to check for null. Use it in your handlers so they answer in the same shape as titen's own endpoints.
func WriteResponse(w http.ResponseWriter, code int, resp Response) {
	envelope.Write(w, code, envelope.Body{Message: resp.Message, Data: resp.Data, Errors: resp.Errors})
}

// WriteError writes the standard error body with the given status, the default body the middleware uses for 413,
// 429, 500 and 503:
//
//	{"message": msg, "data": {}, "errors": [...]}
//
// msg must be a constant, client-safe message (no internal details). problems lists per-field problems, such as
// validation errors. The request and trace IDs travel in the X-Request-Id and X-Trace-Id response headers, not in
// the body. To answer from an error instead, use WriteErr.
func WriteError(w http.ResponseWriter, _ *http.Request, code int, msg string, problems ...ResponseError) {
	writeError(w, code, msg, problems...)
}

// WriteTimeout lets adapters report a request deadline before their framework commits a response.
// It counts the rejection and uses the middleware's configured error writer.
func WriteTimeout(w http.ResponseWriter, r *http.Request) {
	countRejected(r.Context(), ReasonTimeout)
	writeMiddlewareError(w, r, http.StatusServiceUnavailable, ReasonTimeout, "request timed out")
}

// WriteErr answers with err, built with titen's errs package: the code's HTTP status (or a custom code's
// override), the client-safe message, the code's name in data, and the field problems in errors:
//
//	{"message": "order not found", "data": {"code": "NOT_FOUND"}, "errors": []}
//
// Internal text never reaches the client: plain errors and server-side codes that hide details (Internal,
// Unknown, DataLoss) answer 500 "internal error" (see errs.Public). The error itself, with its code and stack, goes
// on the request's log line (unless the handler already put an error there with log.Add).
func WriteErr(w http.ResponseWriter, r *http.Request, err error) {
	p := errs.Public(err)
	addErrorToLine(r.Context(), err)

	data := map[string]string{}
	if p.Name != "" {
		data["code"] = p.Name
	}

	problems := make([]ResponseError, 0, len(p.Fields))
	for _, f := range p.Fields {
		problems = append(problems, ResponseError{Key: f.Key, Message: f.Message})
	}

	WriteResponse(w, p.HTTPStatus, Response{Message: p.Message, Data: data, Errors: problems})
}

// MarshalJSON encodes the response as {"message", "data", "errors"}, with nil Data and Errors as {} and [], so it
// keeps that shape with any encoder (gin's c.JSON, huma, ...).
func (r Response) MarshalJSON() ([]byte, error) { return envelope.Marshal(r.Message, r.Data, r.Errors) }

// writeError writes the standard error body, with data {}. It never includes internal details; a client quotes
// the X-Request-Id or X-Trace-Id response header in a support ticket.
func writeError(w http.ResponseWriter, code int, msg string, problems ...ResponseError) {
	WriteResponse(w, code, Response{Message: msg, Errors: problems})
}

func writeMiddlewareError(w http.ResponseWriter, r *http.Request, status int, reason, msg string) {
	st := stateFrom(r.Context())
	if st == nil || st.errorWriter == nil {
		writeError(w, status, msg)
		return
	}

	headers := w.Header().Clone()
	defer func(ctx context.Context) {
		if recover() != nil {
			log.Error(ctx, "error writer panicked", log.Str("reason", reason))
		}
		if !st.w.wroteHeader {
			clear(w.Header())
			for key, values := range headers {
				w.Header()[key] = values
			}
			writeError(w, status, msg)
		}
	}(r.Context())
	st.errorWriter(w, r, status, reason)
}

// addErrorToLine puts err on the request's canonical log line (with error_code and its stack), unless an error is
// there already: a handler that logged its error with log.Add keeps it, and the line gets one "error" field.
func addErrorToLine(ctx context.Context, err error) {
	for _, f := range log.BagFields(ctx) {
		if f.Key == zerolog.ErrorFieldName {
			return
		}
	}

	log.Add(ctx, log.Err(err))
}
