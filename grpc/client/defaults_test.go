package grpcclient

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

func TestNewConfig(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want func(t *testing.T, c config)
	}{
		{
			name: "given no options when newConfig called then every default applies",
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Equal(t, 5*time.Second, DefaultAttemptTimeout)
				assert.Equal(t, 15*time.Second, DefaultTotalTimeout)
				assert.Equal(t, 4<<20, DefaultMaxRecvMsgSize)
				assert.Equal(t, 5*time.Second, DefaultShutdownTimeout)
				assert.JSONEq(t, `{"loadBalancingConfig":[{"round_robin":{}}]}`, DefaultServiceConfig)
				assert.Equal(t, []codes.Code{codes.Unavailable, codes.ResourceExhausted}, DefaultRetryCodes())
				assert.Equal(t, "idempotency-key", IdempotencyKeyMetadata)
				assert.Equal(t, DefaultAttemptTimeout, c.attemptTimeout)
				assert.Equal(t, DefaultTotalTimeout, c.totalTimeout)
				assert.Equal(t, DefaultShutdownTimeout, c.shutdownTimeout)
				assert.Equal(t, DefaultMaxRecvMsgSize, c.maxRecvMsgSize)
				assert.JSONEq(t, DefaultServiceConfig, c.serviceConfig)
				assert.Equal(t, DefaultRetryCodes(), c.retryCodes)
				assert.Equal(t, retry.Config{}.WithDefaults(), c.retry)
				assert.Equal(t, breaker.Config{}.WithDefaults(), c.breaker)
				assert.Nil(t, c.creds)
				assert.Nil(t, c.keepalive)
				assert.Nil(t, c.rateLimiter())
				assert.False(t, c.retryOff)
				assert.False(t, c.breakerOff)
				assert.False(t, c.requestIDOff)
				assert.False(t, c.rateLimitFailClosed)
			},
		},
		{
			name: "given every override when newConfig called then they apply and a negative timeout disables it",
			args: args{opts: []Option{
				WithTimeout(time.Second, -1), WithMaxRecvMsgSize(1 << 10), WithShutdownTimeout(time.Second),
				WithServiceConfig(`{}`), WithRetryCodes(codes.Internal), WithName("orders"), WithInsecure(),
			}},
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Equal(t, time.Second, c.attemptTimeout)
				assert.Equal(t, time.Duration(-1), c.totalTimeout)
				assert.Equal(t, 1<<10, c.maxRecvMsgSize)
				assert.Equal(t, time.Second, c.shutdownTimeout)
				assert.Equal(t, `{}`, c.serviceConfig)
				assert.True(t, c.retryable(codes.Internal))
				assert.False(t, c.retryable(codes.Unavailable))
				assert.Equal(t, "orders", c.name)
				assert.NotNil(t, c.creds)
			},
		},
		{
			name: "given WithRateLimit with burst 0 when newConfig called then the burst is 1",
			args: args{opts: []Option{WithRateLimit(10, 0)}},
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.NotNil(t, c.rateLimiter())
				assert.Equal(t, 1, c.rateLimit.Burst)
			},
		},
		{
			name: "given WithRateLimiter(nil) last when newConfig called then rate limiting is off",
			args: args{opts: []Option{WithRateLimit(10, 2), WithRateLimiter(nil)}},
			want: func(t *testing.T, c config) {
				t.Helper()

				assert.Nil(t, c.rateLimiter())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newConfig(tt.args.opts)

			tt.want(t, c)
		})
	}
}

func TestTargetHost(t *testing.T) {
	t.Parallel()

	type args struct {
		target string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given host:port when parsed then the host is returned", args: args{"orders:50051"}, want: "orders"},
		{name: "given a dns target when parsed then the host is returned", args: args{"dns:///orders.svc:50051"}, want: "orders.svc"},
		{name: "given a dns target with an authority when parsed then the endpoint host is returned", args: args{"dns://8.8.8.8/orders:443"}, want: "orders"},
		{name: "given a passthrough IP when parsed then the IP is returned", args: args{"passthrough:///10.0.0.1:80"}, want: "10.0.0.1"},
		{name: "given a bare host when parsed then it is returned", args: args{"orders"}, want: "orders"},
		{name: "given a unix socket when parsed then the path is returned", args: args{"unix:///run/orders.sock"}, want: "/run/orders.sock"},
		{name: "given an IPv6 address when parsed then it is returned without brackets", args: args{"[::1]:50051"}, want: "::1"},
		{name: "given an xds target when parsed then the host is returned", args: args{"xds:///orders.example.com"}, want: "orders.example.com"},
		{name: "given an in-memory target when parsed then its name is returned", args: args{"passthrough:///bufnet"}, want: "bufnet"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := targetHost(tt.args.target)

			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("given a dns target when its endpoint is read then host and port are returned", func(t *testing.T) {
		t.Parallel()

		got := targetEndpoint("dns:///orders.svc:50051")

		assert.Equal(t, "orders.svc:50051", got)
	})
}

func TestProtoIdempotent(t *testing.T) {
	t.Parallel()

	files := idempotencyFiles(t)

	type args struct {
		method string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given NO_SIDE_EFFECTS when looked up then it is idempotent", args: args{"/titen.idem.S/Get"}, want: true},
		{name: "given IDEMPOTENT when looked up then it is idempotent", args: args{"/titen.idem.S/Put"}, want: true},
		{name: "given no option when looked up then it is not idempotent", args: args{"/titen.idem.S/Create"}},
		{name: "given an unknown method when looked up then it is not idempotent", args: args{"/titen.idem.S/Missing"}},
		{name: "given a message instead of a service when looked up then it is not idempotent", args: args{"/titen.idem.M/Get"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := protoIdempotent(files, tt.args.method)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want, protoIdempotent(files, tt.args.method))
		})
	}
}

func TestConn_Idempotent(t *testing.T) {
	t.Parallel()

	c := &Conn{cfg: newConfig([]Option{WithIdempotentMethods("/a.S/Listed")})}

	type args struct {
		ctx    func() context.Context
		method string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a listed method when checked then it is idempotent", args: args{ctx: context.Background, method: "/a.S/Listed"}, want: true},
		{name: "given an unlisted method when checked then it is not idempotent", args: args{ctx: context.Background, method: "/a.S/Other"}},
		{
			name: "given WithIdempotencyKey when an unlisted method is checked then it is idempotent",
			args: args{ctx: func() context.Context { return WithIdempotencyKey(context.Background(), "k") }, method: "/a.S/Other"},
			want: true,
		},
		{
			name: "given idempotency-key metadata when an unlisted method is checked then it is idempotent",
			args: args{ctx: func() context.Context {
				return metadata.AppendToOutgoingContext(context.Background(), "idempotency-key", "k")
			}, method: "/a.S/Other"},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := c.idempotent(tt.args.ctx(), tt.args.method)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConn_RetryDelay(t *testing.T) {
	t.Parallel()

	c := &Conn{cfg: newConfig(nil)}
	retryInfo := func() error {
		st, _ := status.New(codes.ResourceExhausted, "slow down").
			WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(300 * time.Millisecond)})

		return st.Err()
	}

	type args struct {
		err     error
		trailer metadata.MD
	}
	tests := []struct {
		name    string
		args    args
		want    time.Duration
		wantMax time.Duration
		wantOK  bool
	}{
		{name: "given a 250ms pushback when delayed then it waits 250ms", args: args{trailer: metadata.Pairs(pushbackKey, "250")}, want: 250 * time.Millisecond, wantMax: 250 * time.Millisecond, wantOK: true},
		{name: "given a huge pushback when delayed then it is capped at MaxRetryAfter", args: args{trailer: metadata.Pairs(pushbackKey, "999999999")}, want: retry.DefaultMaxRetryAfter, wantMax: retry.DefaultMaxRetryAfter, wantOK: true},
		{name: "given a negative pushback when delayed then it does not retry", args: args{trailer: metadata.Pairs(pushbackKey, "-1")}},
		{name: "given an unparsable pushback when delayed then it does not retry", args: args{trailer: metadata.Pairs(pushbackKey, "soon")}},
		{name: "given no pushback when delayed then the backoff applies", wantMax: retry.DefaultBaseDelay, wantOK: true},
		{name: "given a RetryInfo detail when delayed then it replaces the backoff", args: args{err: retryInfo()}, want: 300 * time.Millisecond, wantMax: 300 * time.Millisecond, wantOK: true},
		{
			name: "given a RetryInfo detail and a pushback when delayed then the pushback wins",
			args: args{err: retryInfo(), trailer: metadata.Pairs(pushbackKey, "50")},
			want: 50 * time.Millisecond, wantMax: 50 * time.Millisecond, wantOK: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := c.retryDelay(0, tt.args.err, tt.args.trailer)

			assert.Equal(t, tt.wantOK, ok)
			assert.GreaterOrEqual(t, got, tt.want)
			assert.LessOrEqual(t, got, tt.wantMax)
		})
	}
}

func TestBreakerOutcome(t *testing.T) {
	t.Parallel()

	type args struct {
		callerGone     bool
		deadlinePassed bool
		err            error
	}
	tests := []struct {
		name    string
		args    args
		wantErr assert.ErrorAssertionFunc
	}{
		{name: "given Unavailable when counted then it is a failure", args: args{err: status.Error(codes.Unavailable, "x")}, wantErr: assert.Error},
		{name: "given Internal when counted then it is a failure", args: args{err: status.Error(codes.Internal, "x")}, wantErr: assert.Error},
		{name: "given Unknown when counted then it is a failure", args: args{err: status.Error(codes.Unknown, "x")}, wantErr: assert.Error},
		{name: "given DataLoss when counted then it is a failure", args: args{err: status.Error(codes.DataLoss, "x")}, wantErr: assert.Error},
		{name: "given DeadlineExceeded when counted then it is a failure", args: args{err: status.Error(codes.DeadlineExceeded, "x")}, wantErr: assert.Error},
		{name: "given InvalidArgument when counted then it is a success", args: args{err: status.Error(codes.InvalidArgument, "x")}, wantErr: assert.NoError},
		{name: "given NotFound when counted then it is a success", args: args{err: status.Error(codes.NotFound, "x")}, wantErr: assert.NoError},
		{name: "given PermissionDenied when counted then it is a success", args: args{err: status.Error(codes.PermissionDenied, "x")}, wantErr: assert.NoError},
		{name: "given ResourceExhausted when counted then it is a success", args: args{err: status.Error(codes.ResourceExhausted, "x")}, wantErr: assert.NoError},
		{name: "given Unimplemented when counted then it is a success", args: args{err: status.Error(codes.Unimplemented, "x")}, wantErr: assert.NoError},
		{name: "given Canceled when counted then it is a success", args: args{err: status.Error(codes.Canceled, "x")}, wantErr: assert.NoError},
		{name: "given no error when counted then it is a success", wantErr: assert.NoError},
		{
			name:    "given a caller that gave up when an Unavailable is counted then it is excluded",
			args:    args{callerGone: true, err: status.Error(codes.Unavailable, "x")},
			wantErr: func(t assert.TestingT, err error, _ ...any) bool { return assert.ErrorIs(t, err, breaker.ErrExcluded) },
		},
		{
			name:    "given a caller deadline that passed before its timer fired when a DeadlineExceeded is counted then it is excluded",
			args:    args{deadlinePassed: true, err: status.Error(codes.DeadlineExceeded, "x")},
			wantErr: func(t assert.TestingT, err error, _ ...any) bool { return assert.ErrorIs(t, err, breaker.ErrExcluded) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			caller, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.args.callerGone {
				cancel()
			}

			ctx := caller
			if tt.args.deadlinePassed {
				ctx = lateTimerContext{Context: caller, deadline: time.Now().Add(-time.Millisecond)}
			}

			err := breakerOutcome(ctx, tt.args.err)

			tt.wantErr(t, err)
		})
	}
}

func TestCallError_Error(t *testing.T) {
	t.Parallel()

	t.Run("given a breaker rejection when read then it is ErrOpen with Unavailable", func(t *testing.T) {
		t.Parallel()

		err := &callError{code: codes.Unavailable, err: ErrCircuitOpen}

		assert.ErrorIs(t, err, breaker.ErrOpen)
		assert.Equal(t, codes.Unavailable, status.Code(err))
		assert.Equal(t, "breaker: open", err.Error())
	})
}

// idempotencyFiles registers a service S whose methods have each idempotency level.
func idempotencyFiles(t *testing.T) *protoregistry.Files {
	t.Helper()

	level := func(l descriptorpb.MethodOptions_IdempotencyLevel) *descriptorpb.MethodOptions {
		return &descriptorpb.MethodOptions{IdempotencyLevel: l.Enum()}
	}
	method := func(name string, opts *descriptorpb.MethodOptions) *descriptorpb.MethodDescriptorProto {
		return &descriptorpb.MethodDescriptorProto{
			Name: proto.String(name), InputType: proto.String(".titen.idem.M"), OutputType: proto.String(".titen.idem.M"), Options: opts,
		}
	}
	fdp := &descriptorpb.FileDescriptorProto{
		Name:        proto.String("titen/idem.proto"),
		Package:     proto.String("titen.idem"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("M")}},
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name: proto.String("S"),
			Method: []*descriptorpb.MethodDescriptorProto{
				method("Get", level(descriptorpb.MethodOptions_NO_SIDE_EFFECTS)),
				method("Put", level(descriptorpb.MethodOptions_IDEMPOTENT)),
				method("Create", nil),
			},
		}},
	}

	fd, err := protodesc.NewFile(fdp, nil)
	assert.NoError(t, err)

	var files protoregistry.Files
	assert.NoError(t, files.RegisterFile(fd))

	return &files
}

type lateTimerContext struct {
	context.Context
	deadline time.Time
}

func (c lateTimerContext) Deadline() (time.Time, bool) { return c.deadline, true }
