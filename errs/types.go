package errs

// Code is a canonical error code. The values and names are gRPC's canonical codes, the set Google APIs,
// grpc-gateway and Connect share, so a code means the same thing over HTTP and gRPC. The zero value is not a
// valid code; anything built with an invalid code is treated as Unknown.
type Code uint32

// The canonical codes, numbered like gRPC's (so a conversion is a cast).
const (
	// Canceled: the caller gave up. HTTP 499.
	Canceled Code = iota + 1
	// Unknown: a failure nothing classified. HTTP 500.
	Unknown
	// InvalidArgument: the request is malformed, whatever the system's state. HTTP 400.
	InvalidArgument
	// DeadlineExceeded: the deadline passed before the work finished. HTTP 504.
	DeadlineExceeded
	// NotFound: the thing asked for doesn't exist. HTTP 404.
	NotFound
	// AlreadyExists: the thing to create exists already. HTTP 409.
	AlreadyExists
	// PermissionDenied: the caller is known but not allowed. HTTP 403.
	PermissionDenied
	// ResourceExhausted: a quota or rate limit ran out. HTTP 429.
	ResourceExhausted
	// FailedPrecondition: the system isn't in a state that allows the request (a business rule said no). HTTP 400.
	FailedPrecondition
	// Aborted: a concurrency conflict, such as a lost optimistic lock; retrying the whole operation may work.
	// HTTP 409.
	Aborted
	// OutOfRange: a value is past the valid range (reading past the end). HTTP 400.
	OutOfRange
	// Unimplemented: the operation isn't supported. HTTP 501.
	Unimplemented
	// Internal: an invariant broke; a bug. HTTP 500.
	Internal
	// Unavailable: temporarily unable to serve; retrying later may work. HTTP 503.
	Unavailable
	// DataLoss: unrecoverable data loss or corruption. HTTP 500.
	DataLoss
	// Unauthenticated: the caller has no valid credentials. HTTP 401.
	Unauthenticated
)

// Coder is anything that names a code: a canonical Code, a CustomCode from MustCode, or an *Error (whose code is
// reused). New, Define and WrapAs take one.
type Coder interface {
	// Code returns the canonical code, which decides the HTTP status and the gRPC code.
	Code() Code
}

// Coded is an error that carries a code. *Error implements it, and so can other packages' errors (the titen
// gRPC client's errors do), so CodeOf, NameOf, HasCode and Public read them all the same way.
type Coded interface {
	error
	Coder

	// ErrorCode returns the code's name: the custom code's name, or the canonical name ("NOT_FOUND").
	ErrorCode() string
}

// Option adds detail to an error built by New, Define or WrapAs.
type Option func(*Error)

// CodeOption configures a custom code built by MustCode.
type CodeOption func(*CustomCode)

// FieldError is one problem with one input field, such as a validation failure. Clients see it next to the
// error's message.
type FieldError struct {
	// Key names the field, in the client's terms ("email", "items[2].sku").
	Key string `json:"key"`

	// Message says what is wrong with it ("must be a valid email").
	Message string `json:"message"`
}

// PublicError is what a client may see of an error: the code, its name, a safe message, the field problems and
// the HTTP status. Public builds it.
type PublicError struct {
	// Name is the code's name ("NOT_FOUND", or a custom name such as "ORDER_SOLD_OUT"); empty when nothing in
	// the chain carries a code.
	Name string

	// Message is safe to show: the message given to New, Define or WrapAs, or a generic one ("internal error")
	// for server-side failures and plain errors.
	Message string

	// Fields are the per-field problems, if any (never for server-side failures).
	Fields []FieldError

	// HTTPStatus is the status to answer with: the code's, or the custom code's override.
	HTTPStatus int

	// Code is the canonical code.
	Code Code
}

// CustomCode is your own code on top of a canonical one, built by MustCode. It is a plain comparable value: declare
// it once as a package variable. Custom codes match by name (HasCode), so two services that declare the same code
// recognise it across the network.
type CustomCode struct {
	name       string
	base       Code
	httpStatus int // 0: the base code's status
}

// Error is an error with a code, a client-safe message, optional field problems and (except for Define's
// sentinels) the stack where it was created. Build it with Define, New or WrapAs.
type Error struct {
	cause      error
	name       string
	msg        string
	fields     []FieldError
	pcs        []uintptr
	httpStatus int
	code       Code
}

// wrapped adds internal context to an error without changing its code (Wrap).
type wrapped struct {
	cause error
	msg   string
	pcs   []uintptr
}

// spec is what build assembles an *Error from: the cause (WrapAs), the code, the client-safe message and the
// captured stack.
type spec struct {
	cause error
	coder Coder
	msg   string
	pcs   []uintptr
}
