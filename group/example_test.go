package group_test

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/group"
	"github.com/jangkau-solusi-digital/titen/log"
)

func Example() {
	restore := log.Replace(log.New(log.Config{Writer: io.Discard})) // keep the output to what we print
	defer restore()

	g, _ := group.WithContext(context.Background())
	g.SetLimit(2)

	g.Go("orders.reconcile.one", func(context.Context) error { return nil })
	g.Go("orders.reconcile.one", func(context.Context) error { panic("nil map") })

	err := g.Wait()

	var pe *titen.PanicError
	fmt.Println(errors.As(err, &pe), err)

	// Output: true panic: nil map
}

func ExampleGroup_TryGo() {
	g, _ := group.WithContext(context.Background())
	g.SetLimit(1)

	started := g.TryGo("warmup", func(context.Context) error { return nil })
	fmt.Println(started)

	_ = g.Wait()

	// Output: true
}

func ExampleWithContext() {
	restore := log.Replace(log.New(log.Config{Writer: io.Discard}))
	defer restore()

	g, _ := group.WithContext(context.Background())

	g.Go("stock.reserve", func(context.Context) error {
		return errors.New("sku_9 out of stock")
	})
	g.Go("payments.authorize", func(ctx context.Context) error {
		<-ctx.Done() // cancelled by the failed reservation

		return ctx.Err()
	})

	fmt.Println(g.Wait())

	// Output: sku_9 out of stock
}
