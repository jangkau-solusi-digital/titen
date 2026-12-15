// Testify, table-driven.
package log_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/log"
)

func setupFieldTest(t *testing.T) (*bytes.Buffer, zerolog.Logger) {
	t.Helper()

	buf := &bytes.Buffer{}

	return buf, zerolog.New(buf)
}

func TestField_AppendTo(t *testing.T) {
	t.Parallel()

	codeSoldOut := errs.MustCode("ORDER_SOLD_OUT", errs.FailedPrecondition)
	errNotFound := errs.Define(errs.NotFound, "order not found")

	type args struct {
		field log.Field
	}
	tests := []struct {
		name          string
		args          args
		wantError     any
		wantErrorCode any
	}{
		{
			name:      "given a plain error when appended then writes no error_code",
			args:      args{field: log.Err(errors.New("boom"))},
			wantError: "boom",
		},
		{
			name:          "given a coded error wrapped by fmt when appended then writes its error_code",
			args:          args{field: log.Err(fmt.Errorf("handler: %w", errs.Wrap(errNotFound, "load order")))},
			wantError:     "handler: load order: order not found",
			wantErrorCode: "NOT_FOUND",
		},
		{
			name:          "given a custom code when appended then writes the custom name",
			args:          args{field: log.Err(errs.New(codeSoldOut, "sold out"))},
			wantError:     "sold out",
			wantErrorCode: "ORDER_SOLD_OUT",
		},
		{
			name:          "given a joined error when appended then writes the first code",
			args:          args{field: log.Err(errors.Join(errors.New("first"), errNotFound))},
			wantError:     "first\norder not found",
			wantErrorCode: "NOT_FOUND",
		},
		{
			name: "given a nil error when appended then writes nothing",
			args: args{field: log.Err(nil)},
		},
		{
			name: "given a named error when appended then writes no error_code",
			args: args{field: log.NamedErr("cause", errNotFound)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buf, l := setupFieldTest(t)

			l.Info().Func(func(e *zerolog.Event) { tt.args.field.AppendTo(e) }).Msg("x")

			var got map[string]any
			assert.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, tt.wantError, got["error"])
			assert.Equal(t, tt.wantErrorCode, got[log.ErrorCodeKey])
		})
	}
}
