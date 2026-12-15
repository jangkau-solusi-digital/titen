package errs_test

import (
	"errors"
	"testing"

	"github.com/jangkau-solusi-digital/titen/errs"
)

func BenchmarkNew(b *testing.B) {
	b.ReportAllocs()

	for b.Loop() {
		_ = errs.New(errs.NotFound, "order not found")
	}
}

func BenchmarkWrap(b *testing.B) {
	base := errs.New(errs.NotFound, "order not found")

	b.Run("over-stack", func(b *testing.B) {
		b.ReportAllocs()

		for b.Loop() {
			_ = errs.Wrap(base, "load order")
		}
	})

	b.Run("plain-cause", func(b *testing.B) {
		plain := errors.New("no rows")
		b.ReportAllocs()

		for b.Loop() {
			_ = errs.Wrap(plain, "load order")
		}
	})
}
