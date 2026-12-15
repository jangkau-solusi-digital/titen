package errs

import (
	"net/http"
	"strconv"
)

// statusClientClosed is nginx's 499, the status grpc-gateway uses for a canceled request.
const statusClientClosed = 499

// codeInfo is what a canonical code maps to.
type codeInfo struct {
	name    string
	message string // the generic client-safe message
	status  int
}

// codes holds each canonical code's name, generic message and HTTP status (grpc-gateway's mapping).
var codes = [...]codeInfo{
	Canceled:           {"CANCELLED", "request canceled", statusClientClosed},
	Unknown:            {"UNKNOWN", "internal error", http.StatusInternalServerError},
	InvalidArgument:    {"INVALID_ARGUMENT", "invalid argument", http.StatusBadRequest},
	DeadlineExceeded:   {"DEADLINE_EXCEEDED", "deadline exceeded", http.StatusGatewayTimeout},
	NotFound:           {"NOT_FOUND", "not found", http.StatusNotFound},
	AlreadyExists:      {"ALREADY_EXISTS", "already exists", http.StatusConflict},
	PermissionDenied:   {"PERMISSION_DENIED", "permission denied", http.StatusForbidden},
	ResourceExhausted:  {"RESOURCE_EXHAUSTED", "resource exhausted", http.StatusTooManyRequests},
	FailedPrecondition: {"FAILED_PRECONDITION", "failed precondition", http.StatusBadRequest},
	Aborted:            {"ABORTED", "aborted", http.StatusConflict},
	OutOfRange:         {"OUT_OF_RANGE", "out of range", http.StatusBadRequest},
	Unimplemented:      {"UNIMPLEMENTED", "not implemented", http.StatusNotImplemented},
	Internal:           {"INTERNAL", "internal error", http.StatusInternalServerError},
	Unavailable:        {"UNAVAILABLE", "service unavailable", http.StatusServiceUnavailable},
	DataLoss:           {"DATA_LOSS", "internal error", http.StatusInternalServerError},
	Unauthenticated:    {"UNAUTHENTICATED", "unauthenticated", http.StatusUnauthorized},
}

// FromHTTPStatus returns the code for an HTTP error status, for classifying a downstream's response yourself (the
// HTTP client never does it for you: a downstream's 404 isn't necessarily yours). Statuses that several codes share
// map to the most common reading: 400 to InvalidArgument, 409 to Aborted, 500 to Internal. Statuses with no
// equivalent, including anything below 400, map to Unknown.
func FromHTTPStatus(status int) Code {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return InvalidArgument
	case http.StatusUnauthorized:
		return Unauthenticated
	case http.StatusForbidden:
		return PermissionDenied
	case http.StatusNotFound:
		return NotFound
	case http.StatusConflict:
		return Aborted
	case http.StatusPreconditionFailed:
		return FailedPrecondition
	case http.StatusRequestedRangeNotSatisfiable:
		return OutOfRange
	case http.StatusTooManyRequests:
		return ResourceExhausted
	case statusClientClosed:
		return Canceled
	case http.StatusInternalServerError:
		return Internal
	case http.StatusNotImplemented:
		return Unimplemented
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return Unavailable
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return DeadlineExceeded
	default:
		return Unknown
	}
}

// Code returns c, so a Code is a Coder.
func (c Code) Code() Code { return c }

// String returns the canonical name ("NOT_FOUND", "CANCELLED"), or "CODE(n)" for an invalid code.
func (c Code) String() string {
	if !c.valid() {
		return "CODE(" + strconv.FormatUint(uint64(c), 10) + ")"
	}

	return codes[c].name
}

// HTTPStatus returns the code's HTTP status (grpc-gateway's mapping); 500 for an invalid code.
func (c Code) HTTPStatus() int { return c.orUnknown().info().status }

// IsServerError reports whether the server is to blame for a failure with this code: Unknown, DeadlineExceeded,
// Unimplemented, Internal, Unavailable and DataLoss, as OpenTelemetry's RPC conventions count them. Everything
// else is the caller's business (a bad request, a missing record, a business rule saying no).
func (c Code) IsServerError() bool {
	switch c.orUnknown() {
	case Unknown, DeadlineExceeded, Unimplemented, Internal, Unavailable, DataLoss:
		return true
	default:
		return false
	}
}

func (c Code) valid() bool { return c >= Canceled && c <= Unauthenticated }

// orUnknown returns c, or Unknown when c is invalid.
func (c Code) orUnknown() Code {
	if c.valid() {
		return c
	}

	return Unknown
}

// info returns c's mapping; c must be valid.
func (c Code) info() codeInfo { return codes[c] }

// hidesDetails reports whether clients only see a generic message for this code: the failure is a bug or a broken
// invariant, and its message may name internals.
func (c Code) hidesDetails() bool {
	switch c.orUnknown() {
	case Unknown, Internal, DataLoss:
		return true
	default:
		return false
	}
}

// builtinName reports whether name is a canonical code's name (or "OK"), which a custom code may not reuse.
func builtinName(name string) bool {
	if name == "OK" {
		return true
	}

	for c := Canceled; c <= Unauthenticated; c++ {
		if c.info().name == name {
			return true
		}
	}

	return false
}
