// No t.Parallel: titen.Setup installs the global tail sampler the cases read.
package titenriver

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"

	"github.com/jangkau-solusi-digital/titen"
)

// setupAttemptTest installs titen's tail sampler for the test, so KeepTrace has an effect.
func setupAttemptTest(t *testing.T) {
	t.Helper()

	prevTP, prevMP, prevProp := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	tel, err := titen.Setup(context.Background(), titen.WithoutExporters(), titen.WithoutRuntimeMetrics(),
		titen.WithLogWriter(io.Discard))
	if !assert.NoError(t, err) {
		t.FailNow()
	}

	t.Cleanup(func() {
		_ = tel.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		otel.SetTextMapPropagator(prevProp)
	})
}

func TestAttempt_Run(t *testing.T) {
	setupAttemptTest(t)

	type args struct {
		work    func(context.Context) error
		attempt int
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "given the final attempt when it fails then the trace is kept",
			args: args{work: func(context.Context) error { return errors.New("down") }, attempt: 3},
			want: true,
		},
		{
			name: "given the final attempt when it panics then the trace is kept",
			args: args{work: func(context.Context) error { panic("boom") }, attempt: 3},
			want: true,
		},
		{
			name: "given an earlier attempt when it fails then the trace is left to the sampler",
			args: args{work: func(context.Context) error { return errors.New("down") }, attempt: 2},
		},
		{
			name: "given the final attempt when it succeeds then the trace is left to the sampler",
			args: args{work: func(context.Context) error { return nil }, attempt: 3},
		},
		{
			name: "given the final attempt when it cancels the job then the trace is left to the sampler",
			args: args{work: func(context.Context) error { return river.JobCancel(errors.New("gone")) }, attempt: 3},
		},
		{
			name: "given the final attempt when it snoozes then the trace is left to the sampler",
			args: args{work: func(context.Context) error { return river.JobSnooze(time.Minute) }, attempt: 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, span := otel.Tracer("test").Start(context.Background(), "job")
			defer span.End()
			job := &rivertype.JobRow{ID: 1, Kind: "k", Attempt: tt.args.attempt, MaxAttempts: 3}

			func() {
				defer func() { _ = recover() }()
				var a attempt
				_ = a.run(ctx, job, tt.args.work)
			}()

			assert.Equal(t, tt.want, titen.TraceKept(ctx))
		})
	}
}
