// Tests using titentest don't call t.Parallel: it swaps the global telemetry providers and propagator.
package titenriver

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/titentest"
)

func TestMiddleware_MetadataFields(t *testing.T) {
	t.Run("given a traced request with an ID and log fields when merging into job metadata then all three round-trip", func(t *testing.T) {
		titentest.New(t)
		m := &middleware{cfg: newConfig([]Option{WithLogFields(func(context.Context) map[string]string {
			return map[string]string{"tenant": "acme"}
		})})}
		ctx := titen.WithRequestID(context.Background(), "req-1")
		ctx, span := otel.Tracer("test").Start(ctx, "insert")
		defer span.End()

		merged := mergeMetadata([]byte(`{"source":"import"}`), m.metadataFields(ctx))
		carrier, meta := readMetadata(merged)

		assert.Equal(t, "req-1", meta.RequestID)
		assert.Equal(t, map[string]string{"tenant": "acme"}, meta.Log)
		assert.Contains(t, carrier.Get("traceparent"), span.SpanContext().SpanID().String())
		assert.Contains(t, string(merged), `"source":"import"`)
	})

	t.Run("given no span, request ID or fields when building metadata then there is nothing to carry", func(t *testing.T) {
		titentest.New(t)
		m := &middleware{cfg: newConfig(nil)}

		got := m.metadataFields(trace.ContextWithSpanContext(context.Background(), trace.SpanContext{}))

		assert.Nil(t, got)
	})
}

func TestMergeMetadata(t *testing.T) {
	t.Parallel()

	fields := map[string]json.RawMessage{"k": json.RawMessage(`"v"`)}

	type args struct {
		metadata []byte
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given no metadata when merging then an object with the fields is created",
			want: `{"k":"v"}`,
		},
		{
			name: "given an array when merging then it is left alone",
			args: args{metadata: []byte(`[1]`)},
			want: `[1]`,
		},
		{
			name: "given null when merging then it is left alone",
			args: args{metadata: []byte(`null`)},
			want: `null`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := mergeMetadata(tt.args.metadata, fields)

			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

func TestReadMetadata(t *testing.T) {
	type args struct {
		metadata string
	}
	tests := []struct {
		name string
		args args
	}{
		{name: "given empty metadata when reading then nothing is restored"},
		{name: "given null when reading then nothing is restored", args: args{metadata: `null`}},
		{name: "given an array when reading then nothing is restored", args: args{metadata: `[]`}},
		{name: "given wrongly typed fields when reading then nothing is restored", args: args{metadata: `{"titen":"x","traceparent":1}`}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			titentest.New(t)

			carrier, meta := readMetadata([]byte(tt.args.metadata))

			assert.Empty(t, carrier.Keys())
			assert.Empty(t, meta.RequestID)
		})
	}
}

func TestBoundFields(t *testing.T) {
	t.Parallel()

	tooMany := make(map[string]string)
	for i := range MaxLogFields + 5 {
		tooMany["k"+strconv.Itoa(100+i)] = strings.Repeat("é", MaxLogFieldBytes)
	}

	type args struct {
		in map[string]string
	}
	tests := []struct {
		name    string
		args    args
		wantLen int
	}{
		{
			name:    "given too many long fields when bounding then the count and each value are capped on a rune boundary",
			args:    args{in: tooMany},
			wantLen: MaxLogFields,
		},
		{
			name: "given no fields when bounding then the result is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := boundFields(tt.args.in)

			assert.Len(t, got, tt.wantLen)
			for _, v := range got {
				assert.LessOrEqual(t, len(v), MaxLogFieldBytes)
				assert.True(t, strings.HasSuffix(v, "é"))
			}
		})
	}
}
