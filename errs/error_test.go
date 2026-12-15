// Testify, table-driven.
package errs_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
)

var (
	errOrderNotFound = errs.Define(errs.NotFound, "order not found")
	codeSoldOut      = errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))
	errNoRows        = errors.New("no rows")
)

// stackError is a foreign error that already carries a stack, like log.WithStack's.
type stackError struct{ err error }

func (e stackError) Error() string    { return e.err.Error() }
func (e stackError) Unwrap() error    { return e.err }
func (e stackError) Stack() []uintptr { return []uintptr{1} }

func TestDefine(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Coder
		msg  string
		opts []errs.Option
	}
	tests := []struct {
		name           string
		args           args
		wantText       string
		wantName       string
		wantCode       errs.Code
		wantHTTPStatus int
		wantFields     []errs.FieldError
	}{
		{
			name:           "given a canonical code when Define called then returns a sentinel without a stack",
			args:           args{code: errs.NotFound, msg: "order not found"},
			wantText:       "order not found",
			wantName:       "NOT_FOUND",
			wantCode:       errs.NotFound,
			wantHTTPStatus: 404,
		},
		{
			name:           "given a custom code when Define called then keeps the custom name and status",
			args:           args{code: codeSoldOut, msg: "sold out"},
			wantText:       "sold out",
			wantName:       "ORDER_SOLD_OUT",
			wantCode:       errs.FailedPrecondition,
			wantHTTPStatus: 409,
		},
		{
			name:           "given an empty message when Define called then uses the code's generic message",
			args:           args{code: errs.PermissionDenied},
			wantText:       "permission denied",
			wantName:       "PERMISSION_DENIED",
			wantCode:       errs.PermissionDenied,
			wantHTTPStatus: 403,
		},
		{
			name:           "given an invalid code when Define called then treats it as Unknown",
			args:           args{code: errs.Code(0), msg: "boom"},
			wantText:       "boom",
			wantName:       "UNKNOWN",
			wantCode:       errs.Unknown,
			wantHTTPStatus: 500,
		},
		{
			name:           "given a nil coder when Define called then treats it as Unknown",
			args:           args{msg: "boom"},
			wantText:       "boom",
			wantName:       "UNKNOWN",
			wantCode:       errs.Unknown,
			wantHTTPStatus: 500,
		},
		{
			name:           "given field options when Define called then keeps the fields in order",
			args:           args{code: errs.InvalidArgument, msg: "invalid order", opts: []errs.Option{errs.Field("sku", "required"), errs.Field("qty", "must be positive")}},
			wantText:       "invalid order",
			wantName:       "INVALID_ARGUMENT",
			wantCode:       errs.InvalidArgument,
			wantHTTPStatus: 400,
			wantFields:     []errs.FieldError{{Key: "sku", Message: "required"}, {Key: "qty", Message: "must be positive"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := errs.Define(tt.args.code, tt.args.msg, tt.args.opts...)

			assert.Equal(t, tt.wantText, got.Error())
			assert.Equal(t, tt.wantText, got.Message())
			assert.Equal(t, tt.wantName, got.ErrorCode())
			assert.Equal(t, tt.wantName, got.Name())
			assert.Equal(t, tt.wantCode, got.Code())
			assert.Equal(t, tt.wantHTTPStatus, got.HTTPStatus())
			assert.Equal(t, tt.wantFields, got.Fields())
			assert.Empty(t, got.Stack())
			assert.NoError(t, got.Unwrap())
		})
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	type args struct {
		code errs.Coder
		msg  string
	}
	tests := []struct {
		name     string
		args     args
		wantText string
		wantName string
		wantCode errs.Code
	}{
		{
			name:     "given a canonical code when New called then returns a coded error",
			args:     args{code: errs.InvalidArgument, msg: "invalid order"},
			wantText: "invalid order",
			wantName: "INVALID_ARGUMENT",
			wantCode: errs.InvalidArgument,
		},
		{
			name:     "given a custom code when New called then carries the custom name",
			args:     args{code: codeSoldOut, msg: "this item is sold out"},
			wantText: "this item is sold out",
			wantName: "ORDER_SOLD_OUT",
			wantCode: errs.FailedPrecondition,
		},
		{
			name:     "given a sentinel as the coder when New called then reuses its code and name",
			args:     args{code: errs.Define(codeSoldOut, "sold out"), msg: "sku-1 is sold out"},
			wantText: "sku-1 is sold out",
			wantName: "ORDER_SOLD_OUT",
			wantCode: errs.FailedPrecondition,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := errs.New(tt.args.code, tt.args.msg)

			assert.EqualError(t, err, tt.wantText)
			assert.Equal(t, tt.wantName, errs.NameOf(err))
			assert.Equal(t, tt.wantCode, errs.CodeOf(err))
			assert.NotEmpty(t, stackOf(err))
		})
	}
}

func TestWrap(t *testing.T) {
	t.Parallel()

	type args struct {
		err    error
		format string
		args   []any
	}
	tests := []struct {
		name      string
		args      args
		wantErr   assert.ErrorAssertionFunc
		wantText  string
		wantCode  errs.Code
		wantIs    error
		wantStack assert.ValueAssertionFunc
	}{
		{
			name:      "given nil when Wrap called then returns nil",
			args:      args{format: "load order"},
			wantErr:   assert.NoError,
			wantCode:  errs.Unknown,
			wantStack: assert.Empty,
		},
		{
			name:      "given a sentinel when Wrap called then keeps its code and identity and captures a stack",
			args:      args{err: errOrderNotFound, format: "load order %s", args: []any{"o_1"}},
			wantErr:   assert.Error,
			wantText:  "load order o_1: order not found",
			wantCode:  errs.NotFound,
			wantIs:    errOrderNotFound,
			wantStack: assert.NotEmpty,
		},
		{
			name:      "given a format without args when Wrap called then uses the format as is",
			args:      args{err: errNoRows, format: "100% done"},
			wantErr:   assert.Error,
			wantText:  "100% done: no rows",
			wantCode:  errs.Unknown,
			wantIs:    errNoRows,
			wantStack: assert.NotEmpty,
		},
		{
			name:      "given an error that already has a stack when Wrap called then captures none",
			args:      args{err: stackError{err: errNoRows}, format: "query"},
			wantErr:   assert.Error,
			wantText:  "query: no rows",
			wantCode:  errs.Unknown,
			wantIs:    errNoRows,
			wantStack: assert.Empty,
		},
		{
			name:      "given a joined error with a stack when Wrap called then captures none",
			args:      args{err: errors.Join(errNoRows, stackError{err: errNoRows}), format: "query"},
			wantErr:   assert.Error,
			wantText:  "query: no rows\nno rows",
			wantCode:  errs.Unknown,
			wantIs:    errNoRows,
			wantStack: assert.Empty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := errs.Wrap(tt.args.err, tt.args.format, tt.args.args...)

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantText, errText(err))
			assert.Equal(t, tt.wantCode, errs.CodeOf(err))
			assert.ErrorIs(t, err, tt.wantIs)
			tt.wantStack(t, ownStack(err))
		})
	}
}

func TestWrapAs(t *testing.T) {
	t.Parallel()

	type args struct {
		err  error
		code errs.Coder
		msg  string
	}
	tests := []struct {
		name      string
		args      args
		wantErr   assert.ErrorAssertionFunc
		wantText  string
		wantName  string
		wantIs    error
		wantStack assert.ValueAssertionFunc
	}{
		{
			name:      "given nil when WrapAs called then returns nil",
			args:      args{code: errs.NotFound, msg: "order not found"},
			wantErr:   assert.NoError,
			wantStack: assert.Empty,
		},
		{
			name:      "given a plain cause when WrapAs called then classifies it and keeps the cause",
			args:      args{err: errNoRows, code: errs.NotFound, msg: "order not found"},
			wantErr:   assert.Error,
			wantText:  "order not found: no rows",
			wantName:  "NOT_FOUND",
			wantIs:    errNoRows,
			wantStack: assert.NotEmpty,
		},
		{
			name:      "given a coded cause when WrapAs called then the outer code wins",
			args:      args{err: errOrderNotFound, code: errs.Internal, msg: "inconsistent state"},
			wantErr:   assert.Error,
			wantText:  "inconsistent state: order not found",
			wantName:  "INTERNAL",
			wantIs:    errOrderNotFound,
			wantStack: assert.NotEmpty,
		},
		{
			name:      "given a cause with a stack when WrapAs called then captures none",
			args:      args{err: stackError{err: errNoRows}, code: codeSoldOut, msg: "sold out"},
			wantErr:   assert.Error,
			wantText:  "sold out: no rows",
			wantName:  "ORDER_SOLD_OUT",
			wantIs:    errNoRows,
			wantStack: assert.Empty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := errs.WrapAs(tt.args.err, tt.args.code, tt.args.msg)

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantText, errText(err))
			assert.Equal(t, tt.wantName, errs.NameOf(err))
			assert.ErrorIs(t, err, tt.wantIs)
			tt.wantStack(t, ownStack(err))
		})
	}
}

func TestError_Fields(t *testing.T) {
	t.Parallel()

	e := errs.Define(errs.InvalidArgument, "invalid", errs.Field("sku", "required"))

	got := e.Fields()
	got[0].Key = "changed"

	assert.Equal(t, []errs.FieldError{{Key: "sku", Message: "required"}}, e.Fields())
}

func TestError_As(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("handler: %w", errs.Wrap(errOrderNotFound, "load order"))

	var target *errs.Error

	assert.ErrorAs(t, err, &target)
	assert.Same(t, errOrderNotFound, target)
}

// errText returns err's text, or "" for nil.
func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// ownStack returns the stack err itself carries (not its causes').
func ownStack(err error) []uintptr {
	if s, ok := err.(interface{ Stack() []uintptr }); ok {
		return s.Stack()
	}

	return nil
}

// stackOf returns the first stack in err's chain.
func stackOf(err error) []uintptr {
	for err != nil {
		if pcs := ownStack(err); len(pcs) > 0 {
			return pcs
		}

		err = errors.Unwrap(err)
	}

	return nil
}
