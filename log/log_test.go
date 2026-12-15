// Testify, table-driven and sub-tests. Most tests install a capturing base logger with log.Replace, a process
// global, so they are not parallel.
package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/jangkau-solusi-digital/titen/log"
)

type syncBuf struct {
	b  bytes.Buffer
	mu sync.Mutex
}

type money struct{ v string }

type loginRequest struct {
	Email    string             `json:"email"`
	Password log.Secret[string] `json:"password"`
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.String()
}

func (m money) String() string { return m.v }

func setupLogTest(t *testing.T, lvl zerolog.Level) *syncBuf {
	t.Helper()

	buf := &syncBuf{}
	restore := log.Replace(log.New(log.Config{Writer: buf, Level: &lvl, Fields: []log.Field{log.Str("service", "svc")}}))
	t.Cleanup(restore)

	return buf
}

func TestInfo(t *testing.T) {
	t.Run("given typed fields when Info writes then renders each with its type", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.DebugLevel)
		ts := time.Date(2026, 10, 10, 1, 2, 3, 0, time.UTC)

		log.Info(context.Background(), "m",
			log.Str("s", "x"), log.Int("i", 7), log.Int64("i64", -1), log.Uint64("u", 9), log.Float64("f", 1.5),
			log.Bool("b", true), log.Dur("d", 1500*time.Millisecond), log.Time("t", ts), log.Err(assert.AnError),
			log.Stringer("amount", money{"125000.50"}), log.Strs("tags", []string{"a", "b"}),
			log.Any("obj", map[string]int{"k": 1}), log.Err(nil), log.Stringer("nil", nil),
		)

		got := lastLine(t, buf)
		assert.Equal(t, "svc", got["service"])
		assert.Equal(t, "x", got["s"])
		assert.EqualValues(t, 7, got["i"])
		assert.EqualValues(t, -1, got["i64"])
		assert.EqualValues(t, 9, got["u"])
		assert.InDelta(t, 1.5, got["f"], 1e-9)
		assert.Equal(t, true, got["b"])
		assert.EqualValues(t, 1500, got["d"])
		assert.Equal(t, "2026-10-10T01:02:03Z", got["t"])
		assert.Equal(t, assert.AnError.Error(), got["error"])
		assert.Equal(t, "125000.50", got["amount"])
		assert.Equal(t, []any{"a", "b"}, got["tags"])
		assert.Equal(t, map[string]any{"k": float64(1)}, got["obj"])
		assert.NotContains(t, got, "nil")
	})

	t.Run("given a span in the context when Info writes then adds its trace and span IDs", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx, span := sdktrace.NewTracerProvider().Tracer("t").Start(context.Background(), "s")
		t.Cleanup(func() { span.End() })

		log.Info(ctx, "traced")

		got := lastLine(t, buf)
		assert.Equal(t, span.SpanContext().TraceID().String(), got["trace_id"])
		assert.Equal(t, span.SpanContext().SpanID().String(), got["span_id"])
	})

	t.Run("given no span in the context when Info writes then omits trace IDs", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		log.Info(context.Background(), "untraced")

		assert.NotContains(t, lastLine(t, buf), "trace_id")
	})

	t.Run("given a few fields when Info writes then allocates nothing for them", func(t *testing.T) {
		t.Cleanup(log.Replace(log.New(log.Config{Writer: io.Discard})))

		allocs := testing.AllocsPerRun(100, func() {
			log.Info(context.Background(), "order created", log.Str("order_id", "o_1"), log.Int("items", 3), log.Dur("took_ms", time.Second))
		})

		assert.Zero(t, allocs)
	})
}

func TestLevel(t *testing.T) {
	type args struct {
		min zerolog.Level
		lvl zerolog.Level
	}
	tests := []struct {
		name        string
		args        args
		wantWritten bool
	}{
		{name: "given a warn logger when an info line is written then drops it", args: args{min: zerolog.WarnLevel, lvl: log.InfoLevel}},
		{name: "given a warn logger when a debug line is written then drops it", args: args{min: zerolog.WarnLevel, lvl: log.DebugLevel}},
		{name: "given a warn logger when a warn line is written then writes it", args: args{min: zerolog.WarnLevel, lvl: log.WarnLevel}, wantWritten: true},
		{name: "given an info logger when an error line is written then writes it", args: args{min: zerolog.InfoLevel, lvl: log.ErrorLevel}, wantWritten: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := setupLogTest(t, tt.args.min)

			log.Level(context.Background(), tt.args.lvl, "line")

			assert.Equal(t, tt.wantWritten, buf.String() != "")
		})
	}
}

func TestDebug(t *testing.T) {
	t.Run("given an info logger when a debug line is written then it costs nothing", func(t *testing.T) {
		t.Cleanup(log.Replace(log.New(log.Config{Writer: io.Discard})))

		allocs := testing.AllocsPerRun(100, func() { log.Debug(context.Background(), "filtered", log.Str("k", "v")) })

		assert.Zero(t, allocs)
	})

	t.Run("given a zero Config when a debug and an info line are written then only info is kept", func(t *testing.T) {
		buf := &syncBuf{}
		t.Cleanup(log.Replace(log.New(log.Config{Writer: buf})))

		log.Debug(context.Background(), "hidden")
		log.Info(context.Background(), "shown")

		assert.NotContains(t, buf.String(), "hidden")
		assert.Contains(t, buf.String(), "shown")
	})
}

func TestEnabled(t *testing.T) {
	type args struct {
		lvl zerolog.Level
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a warn logger when info is checked then reports false", args: args{lvl: log.InfoLevel}},
		{name: "given a warn logger when warn is checked then reports true", args: args{lvl: log.WarnLevel}, want: true},
		{name: "given a warn logger when error is checked then reports true", args: args{lvl: log.ErrorLevel}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupLogTest(t, zerolog.WarnLevel)

			assert.Equal(t, tt.want, log.Enabled(context.Background(), tt.args.lvl))
		})
	}
}

func TestWith(t *testing.T) {
	t.Run("given fields added with With when later lines are written then they carry the fields", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := log.With(context.Background(), log.Str("order_id", "o_1"))
		ctx = log.With(ctx, log.Int("attempt", 2))

		log.Warn(ctx, "second")

		got := lastLine(t, buf)
		assert.Equal(t, "o_1", got["order_id"])
		assert.EqualValues(t, 2, got["attempt"])
	})

	t.Run("given fields added with With when another context logs then it lacks them", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		log.With(context.Background(), log.Str("order_id", "o_1"))

		log.Info(context.Background(), "other")

		assert.NotContains(t, lastLine(t, buf), "order_id")
	})

	t.Run("given a bag in the context when With adds fields then the canonical line has them once", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		reqCtx := log.NewBag(context.Background())
		log.With(reqCtx, log.Str("order_id", "o_1"))

		log.AppendBag(reqCtx, log.Summary(reqCtx, log.InfoLevel)).Msg("request")

		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		assert.Equal(t, "o_1", lastLine(t, buf)["order_id"])
		assert.Equal(t, 1, strings.Count(lines[len(lines)-1], `"order_id"`))
	})

	t.Run("given no bag when With adds fields then no bag is created", func(t *testing.T) {
		setupLogTest(t, zerolog.InfoLevel)

		got := log.With(context.Background(), log.Str("k", "v"))

		assert.False(t, log.HasBag(got))
	})
}

func TestEvent(t *testing.T) {
	t.Run("given an info event when fields are added then writes them", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		log.Fields(log.Event(context.Background(), log.InfoLevel), log.Str("k", "v")).Msg("built")

		assert.Equal(t, "v", lastLine(t, buf)["k"])
	})

	t.Run("given an error event when an error is attached then adds a stack", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		log.Event(context.Background(), log.ErrorLevel).Err(assert.AnError).Msg("failed")

		assert.Contains(t, lastLine(t, buf), "stack")
	})

	t.Run("given a raw zerolog event when fields are added then writes them", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := context.Background()

		log.Fields(log.Ctx(ctx).Info().Ctx(ctx), log.Int("n", 1)).Msg("raw")

		assert.EqualValues(t, 1, lastLine(t, buf)["n"])
	})
}

func TestAdd(t *testing.T) {
	t.Run("given concurrent callers when they add fields then the bag keeps all of them", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := log.NewBag(context.Background())
		var wg sync.WaitGroup

		for i := range 20 {
			wg.Go(func() { log.Add(ctx, log.Int(fmt.Sprintf("k%d", i), i)) })
		}
		wg.Wait()
		log.AppendBag(ctx, log.Summary(ctx, log.InfoLevel)).Msg("request")

		got := lastLine(t, buf)
		assert.Len(t, log.BagFields(ctx), 20)
		assert.EqualValues(t, 19, got["k19"])
		assert.NotContains(t, got, "log_dropped_fields")
	})

	t.Run("given a full bag when more fields come then drops and counts them", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		ctx := log.NewBag(context.Background())
		for i := range log.MaxBagFields + 10 {
			log.Add(ctx, log.Int(fmt.Sprintf("k%d", i), i))
		}

		added := log.Add(ctx, log.Str("one_more", "x"))
		log.AppendBag(ctx, log.Summary(ctx, log.InfoLevel)).Msg("request")

		assert.False(t, added)
		assert.Len(t, log.BagFields(ctx), log.MaxBagFields)
		assert.EqualValues(t, 11, lastLine(t, buf)["log_dropped_fields"])
	})

	t.Run("given a value over the byte bound when added then refuses it", func(t *testing.T) {
		ctx := log.NewBag(context.Background())

		added := log.Add(ctx, log.Str("huge", strings.Repeat("x", log.MaxBagBytes+1)))

		assert.False(t, added)
	})

	t.Run("given no bag when Add called then does nothing", func(t *testing.T) {
		added := log.Add(context.Background(), log.Str("k", "v"))

		assert.False(t, added)
		assert.Nil(t, log.BagFields(context.Background()))
	})
}

func TestSecret_String(t *testing.T) {
	t.Parallel()

	req := loginRequest{Email: "a@b.c", Password: log.NewSecret("hunter2")}

	type args struct {
		render func() string
	}
	tests := []struct {
		name string
		args args
	}{
		{name: "given a struct holding a secret when printed with %v then hides it", args: args{render: func() string { return fmt.Sprintf("%v", req) }}},
		{name: "given a struct holding a secret when printed with %+v then hides it", args: args{render: func() string { return fmt.Sprintf("%+v", req) }}},
		{name: "given a struct holding a secret when printed with %#v then hides it", args: args{render: func() string { return fmt.Sprintf("%#v", req) }}},
		{name: "given a secret when printed with %s then hides it", args: args{render: func() string { return fmt.Sprintf("%s", req.Password) }}},
		{name: "given a secret when stringified then hides it", args: args{render: req.Password.String}},
		{name: "given a struct holding a secret when JSON-encoded then hides it", args: args{render: func() string {
			b, _ := json.Marshal(req)
			return string(b)
		}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.NotContains(t, tt.args.render(), "hunter2")
		})
	}
}

func TestSecret_Value(t *testing.T) {
	t.Parallel()

	t.Run("given a secret when Value called then returns the real value", func(t *testing.T) {
		t.Parallel()

		got := log.NewSecret("hunter2").Value()

		assert.Equal(t, "hunter2", got)
	})

	t.Run("given a JSON body when decoded into a secret then binds the value", func(t *testing.T) {
		t.Parallel()

		var got loginRequest

		err := json.Unmarshal([]byte(`{"email":"a@b.c","password":"s3cret"}`), &got)

		assert.NoError(t, err)
		assert.Equal(t, "s3cret", got.Password.Value())
	})
}

func TestSecret_LogValue(t *testing.T) {
	t.Run("given a secret when logged through zerolog and slog then never writes it", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)
		req := loginRequest{Email: "a@b.c", Password: log.NewSecret("hunter2")}

		log.Info(context.Background(), "login", log.Any("req", req), log.Stringer("pw", req.Password))
		log.Slog().Info("login", "req", req, "pw", req.Password)

		assert.NotContains(t, buf.String(), "hunter2")
	})
}

func TestSlog(t *testing.T) {
	t.Run("given the slog bridge when a line is written then goes through the base logger", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		log.Slog().Info("from slog", "k", "v")

		got := lastLine(t, buf)
		assert.Equal(t, "from slog", got["message"])
		assert.Equal(t, "v", got["k"])
		assert.Equal(t, "svc", got["service"])
	})
}

func TestBase(t *testing.T) {
	t.Run("given a replaced base logger when Base called then returns it", func(t *testing.T) {
		buf := setupLogTest(t, zerolog.InfoLevel)

		l := log.Base()
		l.Info().Msg("direct")

		assert.Equal(t, "svc", lastLine(t, buf)["service"])
	})
}

func lastLine(t *testing.T, buf *syncBuf) map[string]any {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")

	var m map[string]any
	assert.NoError(t, json.Unmarshal([]byte(lines[len(lines)-1]), &m))

	return m
}
