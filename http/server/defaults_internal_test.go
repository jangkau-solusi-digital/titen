// No t.Parallel: the cases set environment variables with t.Setenv.
package server

import (
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/reqid"
)

// serverEnv lists every environment variable the server reads.
var serverEnv = []string{"PORT", "TITEN_ADMIN_ADDR", "TITEN_MAX_IN_FLIGHT", "TITEN_DRAIN_DELAY", "TITEN_DRAIN_TIMEOUT", "TITEN_ENV"}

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
		addr              string
		adminAddr         string
		readHeaderTimeout time.Duration
		readTimeout       time.Duration
		writeTimeout      time.Duration
		idleTimeout       time.Duration
		maxHeaderBytes    int
		maxBodyBytes      int64
		requestTimeout    time.Duration
		maxInFlight       int
		noAdmin           bool
	}
	defaults := want{
		addr: ":8080", adminAddr: ":9090", readHeaderTimeout: 2 * time.Second, readTimeout: 15 * time.Second,
		writeTimeout: 30 * time.Second, idleTimeout: 120 * time.Second, maxHeaderBytes: 64 << 10, maxBodyBytes: 1 << 20,
		requestTimeout: 10 * time.Second, maxInFlight: 256 * runtime.GOMAXPROCS(0),
	}
	tests := []struct {
		name string
		args args
		want want
	}{
		{
			name: "given no options and no environment when New called then every default applies",
			want: defaults,
		},
		{
			name: "given PORT, TITEN_ADMIN_ADDR and TITEN_MAX_IN_FLIGHT when New called then the environment applies",
			args: args{env: map[string]string{"PORT": "8181", "TITEN_ADMIN_ADDR": "127.0.0.1:9191", "TITEN_MAX_IN_FLIGHT": "7"}},
			want: func() want {
				w := defaults
				w.addr, w.adminAddr, w.maxInFlight = ":8181", "127.0.0.1:9191", 7

				return w
			}(),
		},
		{
			name: "given the environment and options when New called then the options win",
			args: args{
				env:  map[string]string{"PORT": "8181", "TITEN_ADMIN_ADDR": "127.0.0.1:9191", "TITEN_MAX_IN_FLIGHT": "7"},
				opts: []Option{WithAddr(":1"), WithAdminAddr(":2"), WithMaxInFlight(3)},
			},
			want: func() want {
				w := defaults
				w.addr, w.adminAddr, w.maxInFlight = ":1", ":2", 3

				return w
			}(),
		},
		{
			name: "given a full address in PORT when New called then it is used as is",
			args: args{env: map[string]string{"PORT": "0.0.0.0:7000"}},
			want: func() want {
				w := defaults
				w.addr = "0.0.0.0:7000"

				return w
			}(),
		},
		{
			name: "given every timeout option when New called then the http.Server gets them",
			args: args{opts: []Option{
				WithReadHeaderTimeout(time.Second), WithReadTimeout(2 * time.Second), WithWriteTimeout(3 * time.Second),
				WithIdleTimeout(4 * time.Second), WithMaxHeaderBytes(1024), WithMaxBodyBytes(10),
				WithRequestTimeout(time.Second), WithoutAdmin(),
			}},
			want: want{
				addr: ":8080", readHeaderTimeout: time.Second, readTimeout: 2 * time.Second, writeTimeout: 3 * time.Second,
				idleTimeout: 4 * time.Second, maxHeaderBytes: 1024, maxBodyBytes: 10, requestTimeout: time.Second,
				maxInFlight: 256 * runtime.GOMAXPROCS(0), noAdmin: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupConfigTest(t, tt.args.env)

			s := New(http.NotFoundHandler(), tt.args.opts...)

			hs := s.HTTPServer()
			assert.Equal(t, tt.want.addr, hs.Addr)
			assert.Equal(t, tt.want.readHeaderTimeout, hs.ReadHeaderTimeout)
			assert.Equal(t, tt.want.readTimeout, hs.ReadTimeout)
			assert.Equal(t, tt.want.writeTimeout, hs.WriteTimeout)
			assert.Equal(t, tt.want.idleTimeout, hs.IdleTimeout)
			assert.Equal(t, tt.want.maxHeaderBytes, hs.MaxHeaderBytes)
			assert.NotNil(t, hs.ErrorLog)
			assert.Equal(t, tt.want.maxBodyBytes, s.cfg.maxBodyBytes)
			assert.Equal(t, tt.want.requestTimeout, s.cfg.requestTimeout)
			assert.Equal(t, tt.want.maxInFlight, s.cfg.maxInFlight)
			assert.Equal(t, tt.want.noAdmin, s.AdminHandler() == nil)
			assert.Equal(t, tt.want.adminAddr, adminAddr(s))
		})
	}
}

func TestNewConfig(t *testing.T) {
	type args struct {
		env  map[string]string
		opts []Option
	}
	type want struct {
		drainDelay      time.Duration
		shutdownTimeout time.Duration
		trusted         []string
		bodyLog         bool
		limiter         bool
		rateFailClosed  bool
		cors            bool
		hsts            bool
		wantErr         assert.ErrorAssertionFunc
	}
	tests := []struct {
		name string
		args args
		want want
	}{
		{
			name: "given no options when newConfig called then protections are off and the drain is 5s plus 25s",
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given TITEN_DRAIN_DELAY and TITEN_DRAIN_TIMEOUT when newConfig called then the environment applies",
			args: args{env: map[string]string{"TITEN_DRAIN_DELAY": "7s", "TITEN_DRAIN_TIMEOUT": "40s"}},
			want: want{drainDelay: 7 * time.Second, shutdownTimeout: 40 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given drain environment and WithDrain when newConfig called then the option wins",
			args: args{
				env:  map[string]string{"TITEN_DRAIN_DELAY": "7s", "TITEN_DRAIN_TIMEOUT": "40s"},
				opts: []Option{WithDrain(time.Second, 2*time.Second)},
			},
			want: want{drainDelay: time.Second, shutdownTimeout: 2 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given unparsable or negative drain values when newConfig called then the defaults apply",
			args: args{env: map[string]string{"TITEN_DRAIN_DELAY": "soon", "TITEN_DRAIN_TIMEOUT": "-1s"}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given dev mode when newConfig called then body logging is on",
			args: args{env: map[string]string{"TITEN_ENV": "DEV"}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, bodyLog: true, wantErr: assert.NoError},
		},
		{
			name: "given dev mode and WithoutBodyLogging when newConfig called then body logging is off",
			args: args{env: map[string]string{"TITEN_ENV": "local"}, opts: []Option{WithoutBodyLogging()}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given production and WithBodyLogging when newConfig called then body logging is on",
			args: args{env: map[string]string{"TITEN_ENV": "production"}, opts: []Option{WithBodyLogging(BodyLogConfig{})}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, bodyLog: true, wantErr: assert.NoError},
		},
		{
			name: "given WithRateLimit with zero rps when newConfig called then rate limiting stays off",
			args: args{opts: []Option{WithRateLimit(0, 5)}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, wantErr: assert.NoError},
		},
		{
			name: "given WithRateLimit, WithRateLimitFailClosed, WithCORS and WithHSTS when newConfig called then all apply",
			args: args{opts: []Option{WithRateLimit(10, 0), WithRateLimitFailClosed(), WithCORS("*"), WithHSTS()}},
			want: want{
				drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, limiter: true, rateFailClosed: true,
				cors: true, hsts: true, wantErr: assert.NoError,
			},
		},
		{
			name: "given CIDRs and single IPs when WithTrustedProxies applied then single IPs become host prefixes",
			args: args{opts: []Option{WithTrustedProxies("10.0.0.0/8", "192.168.1.7", "::1")}},
			want: want{
				drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second,
				trusted: []string{"10.0.0.0/8", "192.168.1.7/32", "::1/128"}, wantErr: assert.NoError,
			},
		},
		{
			name: "given an invalid CIDR when WithTrustedProxies applied then the list is ignored and the error kept",
			args: args{opts: []Option{WithTrustedProxies("10.0.0.0/8", "not-an-ip")}},
			want: want{drainDelay: 5 * time.Second, shutdownTimeout: 25 * time.Second, wantErr: assert.Error},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupConfigTest(t, tt.args.env)

			c := newConfig(tt.args.opts)

			trusted := make([]string, 0, len(c.trusted))
			for _, p := range c.trusted {
				trusted = append(trusted, p.String())
			}
			assert.Equal(t, tt.want.drainDelay, c.drainDelay)
			assert.Equal(t, tt.want.shutdownTimeout, c.shutdownTimeout)
			assert.ElementsMatch(t, tt.want.trusted, trusted)
			assert.Equal(t, tt.want.bodyLog, c.bodyLog != nil)
			assert.Equal(t, tt.want.limiter, c.limiter != nil)
			assert.Equal(t, tt.want.rateFailClosed, c.rateFailClosed)
			assert.Equal(t, tt.want.cors, c.cors != nil)
			assert.Equal(t, tt.want.hsts, c.hsts)
			assert.NotNil(t, c.rateKey)
			assert.True(t, reqid.Valid(c.newRequestID()))
			tt.want.wantErr(t, c.err)
		})
	}
}

func TestNewBodyLogger(t *testing.T) {
	t.Parallel()

	b := newBodyLogger(BodyLogConfig{})

	assert.Equal(t, 4<<10, b.maxBytes)
	assert.Equal(t, []loggedHeader{
		{name: "User-Agent", key: "user_agent"},
		{name: "Content-Type", key: "content_type"},
		{name: "X-Request-Id", key: "x_request_id"},
	}, b.headers)
}
