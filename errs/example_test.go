package errs_test

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/jangkau-solusi-digital/titen/errs"
)

func Example() {
	errNotFound := errs.Define(errs.NotFound, "order not found")

	load := func(id string) error {
		return errs.Wrap(errNotFound, "load order %s", id)
	}

	err := load("o_1")

	fmt.Println(err)
	fmt.Println(errors.Is(err, errNotFound), errs.CodeOf(err), errs.HTTPStatusOf(err))
	// Output:
	// load order o_1: order not found
	// true NOT_FOUND 404
}

func ExampleMustCode() {
	codeSoldOut := errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition, errs.WithHTTPStatus(409))

	err := errs.New(codeSoldOut, "this item is sold out")

	fmt.Println(errs.NameOf(err), errs.CodeOf(err), errs.HTTPStatusOf(err))
	fmt.Println(errs.HasCode(err, codeSoldOut), errs.HasCode(err, errs.FailedPrecondition))
	// Output:
	// ORDER_SOLD_OUT FAILED_PRECONDITION 409
	// true true
}

func ExampleWrapAs() {
	err := errs.WrapAs(sql.ErrNoRows, errs.NotFound, "order not found")

	fmt.Println(err)
	fmt.Println(errors.Is(err, sql.ErrNoRows), errs.CodeOf(err))
	// Output:
	// order not found: sql: no rows in result set
	// true NOT_FOUND
}

func ExamplePublic() {
	err := errs.Wrap(errors.New("dial tcp 10.0.0.7:5432: connection refused"), "load order o_1")

	p := errs.Public(err)

	fmt.Println(p.HTTPStatus, p.Message)
	// Output:
	// 500 internal error
}

func ExampleField() {
	err := errs.New(errs.InvalidArgument, "invalid order", errs.Field("sku", "must not be empty"))

	p := errs.Public(err)

	fmt.Println(p.HTTPStatus, p.Message, p.Fields)
	// Output:
	// 400 invalid order [{sku must not be empty}]
}

func ExampleWrap() {
	err := errs.Wrap(errs.New(errs.PermissionDenied, "not your order"), "cancel order %s", "o_1")

	fmt.Println(err)
	fmt.Println(errs.CodeOf(err), errs.Public(err).Message)
	fmt.Println(errs.Wrap(nil, "cancel order %s", "o_1") == nil)
	// Output:
	// cancel order o_1: not your order
	// PERMISSION_DENIED not your order
	// true
}

func ExampleFromHTTPStatus() {
	downstream := errors.New("payments: 503 Service Unavailable")

	err := errs.WrapAs(downstream, errs.FromHTTPStatus(503), "payments unavailable")

	fmt.Println(errs.CodeOf(err), errs.HTTPStatusOf(err), errs.CodeOf(err).IsServerError())
	// Output:
	// UNAVAILABLE 503 true
}
