// No t.Parallel: the cases set environment variables with t.Setenv.
package grpcserver

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen"
	"github.com/jangkau-solusi-digital/titen/internal/reqid"
)

// serverEnv lists every environment variable the server reads.
var serverEnv = []string{"TITEN_GRPC_ADDR", "TITEN_ADMIN_ADDR", "TITEN_MAX_IN_FLIGHT", "TITEN_DRAIN_DELAY", "TITEN_DRAIN_TIMEOUT", "TITEN_ENV"}

func setupConfigTest(t *testing.T, env map[string]string) {
	t.Helper()

	for _, k := range serverEnv {
		t.Setenv(k, env[k])
	}
}

// adminAddr returns the admin server's address, "" without one.
func adminAddr(s *Server) string {
	if s.admin == nil {
		return ""
	}

	return s.admin.Addr()
}

func TestNew(t *testing.T) {
	type args struct {
		env  map[string]string
		opts []Option
	}
	type want struct {
		addr            string
		adminAddr       string
		maxInFlight     int
		drainDelay      time.Duration
		shutdownTimeout time.Duration
		health          bool
		reflection      bool
	}
	tests := []struct {
		name string
		args args
		want want
	}{
		{
			name: "given no options and no environment when New called then every default applies",
			want: want{
				addr: ":50051", adminAddr: ":9090", maxInFlight: 256 * runtime.GOMAXPROCS(0), drainDelay: 5 * time.Second,
				shutdownTimeout: 25 * time.Second, health: true,
			},
		},
		{
			name: "given every environment variable when New called then the environment applies",
			args: args{env: map[string]string{
				"TITEN_GRPC_ADDR": "50052", "TITEN_ADMIN_ADDR": "127.0.0.1:9191", "TITEN_MAX_IN_FLIGHT": "7",
				"TITEN_DRAIN_DELAY": "7s", "TITEN_DRAIN_TIMEOUT": "40s",
			}},
			want: want{
				addr: ":50052", adminAddr: "127.0.0.1:9191", maxInFlight: 7, drainDelay: 7 * time.Second,
				shutdownTimeout: 40 * time.Second, health: true,
			},
		},
		{
			name: "given the environment and options when New called then the options win",
			args: args{
				env:  map[string]string{"TITEN_GRPC_ADDR": "50052", "TITEN_ADMIN_ADDR": "127.0.0.1:9191", "TITEN_MAX_IN_FLIGHT": "7"},
				opts: []Option{WithAddr(":1"), WithAdminAddr(":2"), WithMaxInFlight(3), WithDrain(time.Second, 2*time.Second)},
			},
			want: want{
				addr: ":1", adminAddr: ":2", maxInFlight: 3, drainDelay: time.Second, shutdownTimeout: 2 * time.Second, health: true,
			},
		},
		{
			name: "given dev mode when New called then the reflection service is registered",
			args: args{env: map[string]string{"TITEN_ENV": "development"}, opts: []Option{WithoutAdmin()}},
			want: want{
				addr: ":50051", maxInFlight: 256 * runtime.GOMAXPROCS(0), drainDelay: 5 * time.Second,
				shutdownTimeout: 25 * time.Second, health: true, reflection: true,
			},
		},
		{
			name: "given WithoutAdmin and WithoutHealthService when New called then neither exists",
			args: args{opts: []Option{WithoutAdmin(), WithoutHealthService()}},
			want: want{
				addr: ":50051", maxInFlight: 256 * runtime.GOMAXPROCS(0), drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupConfigTest(t, tt.args.env)

			s := New(tt.args.opts...)

			services := s.GRPCServer().GetServiceInfo()
			_, health := services["grpc.health.v1.Health"]
			_, reflection := services["grpc.reflection.v1.ServerReflection"]
			assert.Equal(t, tt.want.addr, s.cfg.addr)
			assert.Equal(t, tt.want.adminAddr, adminAddr(s))
			assert.Equal(t, tt.want.adminAddr == "", s.AdminHandler() == nil)
			assert.Equal(t, tt.want.maxInFlight, s.cfg.maxInFlight)
			assert.Equal(t, tt.want.drainDelay, s.cfg.drainDelay)
			assert.Equal(t, tt.want.shutdownTimeout, s.cfg.shutdownTimeout)
			assert.Equal(t, tt.want.health, health)
			assert.Equal(t, tt.want.reflection, reflection)
		})
	}
}

func TestNewConfig(t *testing.T) {
	type args struct {
		env  map[string]string
		opts []Option
	}
	type want struct {
		requestTimeout time.Duration
		maxRecvMsgSize int
		trusted        int
		limiter        bool
		rateFailClosed bool
		payloadLog     bool
		reflection     bool
		err            assert.ErrorAssertionFunc
	}
	defaults := want{requestTimeout: 10 * time.Second, maxRecvMsgSize: 4 << 20, err: assert.NoError}
	with := func(f func(w *want)) want {
		w := defaults
		f(&w)

		return w
	}
	tests := []struct {
		name string
		args args
		want want
	}{
		{
			name: "given no options when newConfig called then protections and dev features are off",
			want: defaults,
		},
		{
			name: "given dev mode when newConfig called then payload logging and reflection are on",
			args: args{env: map[string]string{"TITEN_ENV": "development"}},
			want: with(func(w *want) { w.payloadLog, w.reflection = true, true }),
		},
		{
			name: "given dev mode and the Without options when newConfig called then the options win",
			args: args{env: map[string]string{"TITEN_ENV": "development"}, opts: []Option{WithoutPayloadLogging(), WithoutReflection()}},
			want: defaults,
		},
		{
			name: "given production and the With options when newConfig called then the options win",
			args: args{env: map[string]string{"TITEN_ENV": "production"}, opts: []Option{WithPayloadLogging(PayloadLogConfig{}), WithReflection()}},
			want: with(func(w *want) { w.payloadLog, w.reflection = true, true }),
		},
		{
			name: "given a request timeout and a message size when newConfig called then they apply",
			args: args{opts: []Option{WithRequestTimeout(time.Second), WithMaxRecvMsgSize(10)}},
			want: with(func(w *want) { w.requestTimeout, w.maxRecvMsgSize = time.Second, 10 }),
		},
		{
			name: "given WithRateLimit with zero rps when newConfig called then rate limiting stays off",
			args: args{opts: []Option{WithRateLimit(0, 5)}},
			want: defaults,
		},
		{
			name: "given WithRateLimit and fail closed when newConfig called then both apply",
			args: args{opts: []Option{WithRateLimit(10, 0), WithRateLimitFailClosed()}},
			want: with(func(w *want) { w.limiter, w.rateFailClosed = true, true }),
		},
		{
			name: "given a CIDR and a single IP when WithTrustedProxies applied then both are trusted",
			args: args{opts: []Option{WithTrustedProxies("10.0.0.0/8", "::1")}},
			want: with(func(w *want) { w.trusted = 2 }),
		},
		{
			name: "given an invalid CIDR when WithTrustedProxies applied then the list is ignored and the error kept",
			args: args{opts: []Option{WithTrustedProxies("10.0.0.0/8", "nope")}},
			want: with(func(w *want) { w.err = assert.Error }),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupConfigTest(t, tt.args.env)

			c := newConfig(tt.args.opts)

			assert.Equal(t, tt.want.requestTimeout, c.requestTimeout)
			assert.Equal(t, tt.want.maxRecvMsgSize, c.maxRecvMsgSize)
			assert.Len(t, c.trusted, tt.want.trusted)
			assert.Equal(t, tt.want.limiter, c.limiter != nil)
			assert.Equal(t, tt.want.rateFailClosed, c.rateFailClosed)
			assert.Equal(t, tt.want.payloadLog, c.payloadLog != nil)
			assert.Equal(t, tt.want.reflection, c.reflection)
			assert.NotNil(t, c.rateKey)
			assert.True(t, reqid.Valid(c.newRequestID()))
			tt.want.err(t, c.err)
		})
	}
}

func TestDefaults(t *testing.T) {
	t.Parallel()

	t.Run("given the package defaults when read then connection, keepalive and readiness settings are production values", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, 5*time.Second, DefaultConnectionTimeout)
		assert.Equal(t, 5*time.Minute, DefaultMaxConnectionIdle)
		assert.Equal(t, 30*time.Minute, DefaultMaxConnectionAge)
		assert.Equal(t, 15*time.Second, DefaultMaxConnectionAgeGrace)
		assert.Greater(t, DefaultMaxConnectionAgeGrace, DefaultRequestTimeout)
		assert.Equal(t, time.Minute, DefaultKeepaliveTime)
		assert.Equal(t, 20*time.Second, DefaultKeepaliveTimeout)
		assert.Equal(t, 10*time.Second, DefaultKeepaliveMinTime)
		assert.Equal(t, time.Second, ReadinessCheckTimeout)
	})

	t.Run("given the metadata keys when compared with the HTTP headers then they are the same names", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, "x-request-id", RequestIDMetadata)
		assert.Equal(t, "titen-trace-keep", KeepMetadata)
		assert.Equal(t, "x-trace-id", TraceIDMetadata)
		assert.Equal(t, TraceIDMetadata, strings.ToLower(titen.TraceIDHeader))
		assert.Equal(t, RequestIDMetadata, strings.ToLower(titen.RequestIDHeader))
		assert.Equal(t, KeepMetadata, strings.ToLower(titen.KeepHeader))
	})
}

func TestNewPayloadLogger(t *testing.T) {
	t.Parallel()

	p := newPayloadLogger(PayloadLogConfig{})

	assert.Equal(t, 4<<10, p.maxBytes)
	assert.Equal(t, []loggedKey{
		{name: "user-agent", key: "user_agent"},
		{name: "content-type", key: "content_type"},
		{name: "x-request-id", key: "x_request_id"},
	}, p.keys)
}
