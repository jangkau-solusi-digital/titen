package kafka

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

// topicSeq keeps topic and group names unique within a test run.
var topicSeq atomic.Int64

// uniqueName returns a name unique to this test run.
func uniqueName(prefix string) string {
	return fmt.Sprintf("titen-test-%s-%d-%d", prefix, time.Now().UnixNano(), topicSeq.Add(1))
}

// newTopic creates a topic with the given partitions, deleted when the test ends.
func newTopic(t *testing.T, brokers []string, partitions int32) string {
	t.Helper()

	kc, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(kc.Close)

	adm := kadm.NewClient(kc)
	topic := uniqueName("topic")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := adm.CreateTopic(ctx, partitions, 1, nil, topic)
	if !assert.NoError(t, err) || !assert.NoError(t, resp.Err) {
		t.FailNow()
	}

	t.Cleanup(func() {
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dcancel()
		_, _ = adm.DeleteTopics(dctx, topic)
	})

	return topic
}

// newTestClient builds a titen client against the local test broker, shut down when the test ends.
func newTestClient(t *testing.T, brokers []string, opts ...Option) *Client {
	t.Helper()

	c, err := NewClient(context.Background(), append([]Option{WithBrokers(brokers...)}, opts...)...)
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	t.Cleanup(func() { _ = Shutdown(context.Background(), c) })

	return c
}

// produceValues produces one record per value (key "k<i>") and fails the test on any error.
func produceValues(t *testing.T, ctx context.Context, c *Client, topic string, values ...string) {
	t.Helper()

	recs := make([]*kgo.Record, len(values))
	for i, v := range values {
		recs[i] = &kgo.Record{Topic: topic, Key: fmt.Appendf(nil, "k%d", i), Value: []byte(v)}
	}

	if !assert.NoError(t, c.ProduceSync(ctx, recs...).FirstErr()) {
		t.FailNow()
	}
}

// readAll reads every record of topic from the start with a plain client, until want records or the timeout.
func readAll(t *testing.T, brokers []string, topic string, want int) []*kgo.Record {
	t.Helper()

	kc, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if !assert.NoError(t, err) {
		t.FailNow()
	}
	defer kc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var out []*kgo.Record
	for len(out) < want && ctx.Err() == nil {
		kc.PollFetches(ctx).EachRecord(func(r *kgo.Record) { out = append(out, r) })
	}

	return out
}

// recorder is a handler that records what it saw and fails while fail returns true.
type recorder struct {
	fail   func(r *kgo.Record, call int) error
	values []string
	calls  int
	mu     sync.Mutex
}

// handle implements Handler.
func (h *recorder) handle(_ context.Context, r *kgo.Record) error {
	h.mu.Lock()
	h.calls++
	call := h.calls
	h.values = append(h.values, string(r.Value))
	h.mu.Unlock()

	if h.fail != nil {
		return h.fail(r, call)
	}

	return nil
}

// seen returns the number of calls and a copy of the values handled so far.
func (h *recorder) seen() (int, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.calls, append([]string(nil), h.values...)
}

// running is a Consume call in the background.
type running struct {
	cancel context.CancelFunc
	errc   chan error
	err    error
	once   sync.Once
}

// startConsume runs Consume in the background until stop is called or it returns on its own.
func startConsume(c *Client, h Handler, opts ...ConsumeOption) *running {
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{cancel: cancel, errc: make(chan error, 1)}

	go func() { r.errc <- Consume(ctx, c, h, opts...) }()

	return r
}

// stop cancels Consume and returns its error.
func (r *running) stop() error {
	r.cancel()

	return r.result()
}

// wait returns Consume's error once it returned on its own, failing the test after timeout.
func (r *running) wait(t *testing.T, timeout time.Duration) error {
	t.Helper()

	select {
	case err := <-r.errc:
		r.once.Do(func() { r.err = err })
		return r.err
	case <-time.After(timeout):
		t.Fatal("Consume did not return")
		return nil
	}
}

// result waits for Consume's error (once).
func (r *running) result() error {
	r.once.Do(func() { r.err = <-r.errc })

	return r.err
}
