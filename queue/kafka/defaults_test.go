// TestNewConfig doesn't call t.Parallel: it sets environment variables.
package kafka

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

var (
	defaultRetry = retry.Config{
		BudgetRatio: 0.2, MaxAttempts: 3, BaseDelay: 100 * time.Millisecond, MaxDelay: 2 * time.Second,
		MaxRetryAfter: 10 * time.Second, BudgetMin: 10, BudgetWindow: 10 * time.Second,
	}
	defaultBreaker = breaker.Config{
		FailureRatio: 0.5, MinRequests: 20, Window: 10 * time.Second, OpenTimeout: 30 * time.Second, HalfOpenRequests: 3,
	}
)

func TestNewConfig(t *testing.T) {
	type args struct {
		brokersEnv string
		opts       []Option
	}
	type view struct {
		brokers         []string
		clientID        string
		dialTimeout     time.Duration
		deliveryTimeout time.Duration
		shutdownTimeout time.Duration
		produceRetry    *retry.Config
		produceBreaker  *breaker.Config
		kgoOpts         int
	}
	tests := []struct {
		name string
		args args
		want view
	}{
		{
			name: "given no environment and no options when building the config then the defaults apply and retries are opt-in",
			want: view{
				brokers: []string{"127.0.0.1:9092"}, clientID: "orders", dialTimeout: 5 * time.Second,
				deliveryTimeout: 30 * time.Second, shutdownTimeout: 5 * time.Second,
			},
		},
		{
			name: "given KAFKA_BROKERS with blanks when building the config then the list is trimmed",
			args: args{brokersEnv: " k1:9092, ,k2:9092 "},
			want: view{
				brokers: []string{"k1:9092", "k2:9092"}, clientID: "orders", dialTimeout: 5 * time.Second,
				deliveryTimeout: 30 * time.Second, shutdownTimeout: 5 * time.Second,
			},
		},
		{
			name: "given zero-valued retry and breaker configs when building the config then they get the defaults",
			args: args{opts: []Option{WithProduceRetry(retry.Config{}), WithProduceBreaker(breaker.Config{})}},
			want: view{
				brokers: []string{"127.0.0.1:9092"}, clientID: "orders", dialTimeout: 5 * time.Second,
				deliveryTimeout: 30 * time.Second, shutdownTimeout: 5 * time.Second,
				produceRetry: &defaultRetry, produceBreaker: &defaultBreaker,
			},
		},
		{
			name: "given every option when building the config then each wins and zero fields keep their defaults",
			args: args{opts: []Option{
				WithBrokers("x:1"), WithClientID("id"), WithDeliveryTimeout(time.Second), WithDialTimeout(time.Second),
				WithShutdownTimeout(time.Second), WithProduceRetry(retry.Config{MaxAttempts: 5}),
				WithProduceBreaker(breaker.Config{MinRequests: 2}), WithKgoOptions(kgo.ProducerLinger(time.Millisecond)),
			}},
			want: view{
				brokers: []string{"x:1"}, clientID: "id", dialTimeout: time.Second, deliveryTimeout: time.Second,
				shutdownTimeout: time.Second,
				produceRetry:    withRetry(func(c *retry.Config) { c.MaxAttempts = 5 }),
				produceBreaker:  withBreaker(func(c *breaker.Config) { c.MinRequests = 2 }),
				kgoOpts:         1,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("KAFKA_BROKERS", tt.args.brokersEnv)
			t.Setenv("OTEL_SERVICE_NAME", "orders")

			cfg := newConfig(tt.args.opts)

			assert.Equal(t, tt.want, view{
				brokers: cfg.brokers, clientID: cfg.clientID, dialTimeout: cfg.dialTimeout,
				deliveryTimeout: cfg.deliveryTimeout, shutdownTimeout: cfg.shutdownTimeout,
				produceRetry: cfg.produceRetry, produceBreaker: cfg.produceBreaker, kgoOpts: len(cfg.kgoOpts),
			})
		})
	}
}

func TestKgoOptions(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
		want map[string]any
	}{
		{
			name: "given the defaults when building franz-go options then the producer is durable, idempotent and compressed",
			args: args{opts: []Option{WithBrokers("127.0.0.1:9092")}},
			want: map[string]any{
				"acks":        kgo.AllISRAcks(),
				"noIdempot":   false,
				"delivery":    30 * time.Second,
				"dial":        5 * time.Second,
				"compression": []kgo.CompressionCodec{kgo.Lz4Compression(), kgo.NoCompression()},
			},
		},
		{
			name: "given a consumer group when building franz-go options then only finished records are committed",
			args: args{opts: []Option{WithBrokers("127.0.0.1:9092"), WithConsumerGroup("billing", "orders.created")}},
			want: map[string]any{
				"group":       "billing",
				"commitMarks": true,
				"blockPoll":   true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			kc, err := kgo.NewClient(kgoOptions(context.Background(), newConfig(tt.args.opts))...)
			assert.NoError(t, err)
			t.Cleanup(kc.Close)

			got := map[string]any{
				"acks":        kc.OptValue(kgo.RequiredAcks),
				"noIdempot":   kc.OptValue(kgo.DisableIdempotentWrite),
				"delivery":    kc.OptValue(kgo.RecordDeliveryTimeout),
				"dial":        kc.OptValue(kgo.DialTimeout),
				"compression": kc.OptValue(kgo.ProducerBatchCompression),
				"group":       kc.OptValue(kgo.ConsumerGroup),
				"commitMarks": kc.OptValue(kgo.AutoCommitMarks),
				"blockPoll":   kc.OptValue(kgo.BlockRebalanceOnPoll),
			}
			for k, want := range tt.want {
				assert.Equal(t, want, got[k], k)
			}
		})
	}
}

func TestNewConsumeConfig(t *testing.T) {
	t.Parallel()

	type args struct {
		opts []ConsumeOption
	}
	tests := []struct {
		name string
		args args
		want consumeConfig
	}{
		{
			name: "given no options when building the consume config then one worker, 500 records, 30s and nothing opt-in",
			want: consumeConfig{concurrency: 1, maxPollRecords: 500, handlerTimeout: 30 * time.Second},
		},
		{
			name: "given zero-valued retry and breaker configs when building the consume config then they get the defaults",
			args: args{opts: []ConsumeOption{WithConsumeRetry(retry.Config{}), WithConsumeBreaker(breaker.Config{})}},
			want: consumeConfig{
				concurrency: 1, maxPollRecords: 500, handlerTimeout: 30 * time.Second,
				retry: &defaultRetry, breaker: &defaultBreaker,
			},
		},
		{
			name: "given every option when building the consume config then each is applied",
			args: args{opts: []ConsumeOption{
				WithConcurrency(4), WithMaxPollRecords(10), WithHandlerTimeout(time.Second), WithDeadLetter("dlq"),
				WithSkipFailed(), WithLinkedTrace(), WithConsumeRetry(retry.Config{}), WithConsumeBreaker(breaker.Config{}),
			}},
			want: consumeConfig{
				concurrency: 4, maxPollRecords: 10, handlerTimeout: time.Second, deadLetter: "dlq", skipFailed: true,
				linked: true, retry: &defaultRetry, breaker: &defaultBreaker,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, newConsumeConfig(tt.args.opts))
		})
	}
}

func TestRetriableProduceError(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a record timeout when classifying then it is retriable", args: args{err: kgo.ErrRecordTimeout}, want: true},
		{name: "given wrapped exhausted retries when classifying then it is retriable", args: args{err: fmt.Errorf("x: %w", kgo.ErrRecordRetries)}, want: true},
		{name: "given a leader change when classifying then it is retriable", args: args{err: kerr.NotLeaderForPartition}, want: true},
		{name: "given a network error when classifying then it is retriable", args: args{err: &net.OpError{Op: "dial", Err: assert.AnError}}, want: true},
		{name: "given no error when classifying then it is not retriable"},
		{name: "given a record too large when classifying then it is not retriable", args: args{err: kerr.MessageTooLarge}},
		{name: "given a cancelled context when classifying then it is not retriable", args: args{err: context.Canceled}},
		{name: "given a closed client when classifying then it is not retriable", args: args{err: kgo.ErrClientClosed}},
		{name: "given an open circuit when classifying then it is not retriable", args: args{err: ErrCircuitOpen}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, retriableProduceError(tt.args.err))
		})
	}
}

func TestPermanent(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name              string
		args              args
		wantErr           assert.ErrorAssertionFunc
		wantPermanent     bool
		wantBreakerFailed bool
	}{
		{
			name:          "given a wrapped permanent error when classifying then it is permanent and doesn't count against the breaker",
			args:          args{err: fmt.Errorf("decode: %w", Permanent(assert.AnError))},
			wantErr:       wantErrIs(assert.AnError),
			wantPermanent: true,
		},
		{
			name:              "given a plain error when classifying then it is not permanent and counts against the breaker",
			args:              args{err: assert.AnError},
			wantErr:           wantErrIs(assert.AnError),
			wantBreakerFailed: true,
		},
		{
			name:    "given a nil error when wrapping it as permanent then it stays nil",
			args:    args{err: Permanent(nil)},
			wantErr: assert.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.wantPermanent, isPermanent(tt.args.err))
			assert.Equal(t, tt.wantBreakerFailed, breakerOutcome(tt.args.err) != nil)
			tt.wantErr(t, tt.args.err)
		})
	}
}

func TestValidRequestID(t *testing.T) {
	t.Parallel()

	type args struct {
		id string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given a UUID when validating then it is accepted", args: args{id: "0192f1c2-7b1e-7c3a-9f00-1a2b3c4d5e6f"}, want: true},
		{name: "given a space and newline when validating then it is rejected", args: args{id: "bad id\n"}},
		{name: "given an empty ID when validating then it is rejected"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, validRequestID(tt.args.id))
		})
	}
}

func TestRequestIDFrom(t *testing.T) {
	t.Parallel()

	type args struct {
		value string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a valid header when reading the request ID then it is returned", args: args{value: "req-1"}, want: "req-1"},
		{name: "given a malformed header when reading the request ID then it is dropped", args: args{value: "evil\nid"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &kgo.Record{Headers: []kgo.RecordHeader{{Key: "x-request-id", Value: []byte(tt.args.value)}}}

			assert.Equal(t, tt.want, requestIDFrom(r))
		})
	}
}

func TestKeyHash(t *testing.T) {
	t.Parallel()

	type args struct {
		key []byte
	}
	tests := []struct {
		name    string
		args    args
		wantLen int
	}{
		{name: "given a key when hashing then 16 hex characters come back without the key", args: args{key: []byte("user-42")}, wantLen: 16},
		{name: "given no key when hashing then the hash is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := keyHash(tt.args.key)

			assert.Len(t, got, tt.wantLen)
			assert.NotContains(t, got, "user")
		})
	}
}

func TestDeadLetterRecord(t *testing.T) {
	t.Parallel()

	t.Run("given a failed record when building its dead letter then the origin is in headers and the error is capped", func(t *testing.T) {
		t.Parallel()

		r := &kgo.Record{
			Topic: "orders", Partition: 2, Offset: 41, Key: []byte("user-42"), Value: []byte("v"),
			Headers: []kgo.RecordHeader{{Key: "x-request-id", Value: []byte("req-1")}},
		}

		dl := deadLetterRecord("orders.dlq", r, 3, errors.New(strings.Repeat("e", 5000)))

		assert.Equal(t, "orders.dlq", dl.Topic)
		assert.Equal(t, r.Value, dl.Value)
		assert.Equal(t, "orders", headerValue(dl, HeaderDLQTopic))
		assert.Equal(t, "2", headerValue(dl, HeaderDLQPartition))
		assert.Equal(t, "41", headerValue(dl, HeaderDLQOffset))
		assert.Equal(t, "3", headerValue(dl, HeaderDLQAttempts))
		assert.Len(t, headerValue(dl, HeaderDLQError), 1024)
		assert.Len(t, r.Headers, 1)
	})
}

func TestNewClient(t *testing.T) {
	t.Parallel()

	t.Run("given an unreachable broker when creating the client then the ping fails fast and names the address", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		_, err := NewClient(ctx, WithBrokers("127.0.0.1:1"))

		assert.ErrorContains(t, err, "ping 127.0.0.1:1")
	})
}

func withRetry(change func(*retry.Config)) *retry.Config {
	c := defaultRetry
	change(&c)

	return &c
}

func withBreaker(change func(*breaker.Config)) *breaker.Config {
	c := defaultBreaker
	change(&c)

	return &c
}

func wantErrIs(target error) assert.ErrorAssertionFunc {
	return func(t assert.TestingT, err error, msgAndArgs ...any) bool {
		return assert.ErrorIs(t, err, target, msgAndArgs...)
	}
}
