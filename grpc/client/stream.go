package grpcclient

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ grpc.ClientStream = (*clientStream)(nil)

// clientStream reports a stream's end to the breaker, the log and Shutdown, exactly once: when RecvMsg returns the
// final status, or when the caller's context ends first.
type clientStream struct {
	grpc.ClientStream
	finish        func(error)
	stop          func() bool // stops the context watcher
	once          sync.Once
	serverStreams bool
}

// newClientStream wraps cs so finish runs once, when the stream ends or ctx does.
func newClientStream(ctx context.Context, cs grpc.ClientStream, serverStreams bool, finish func(error)) *clientStream {
	s := &clientStream{ClientStream: cs, serverStreams: serverStreams, finish: finish}

	// The watcher may run before AfterFunc returns, so it must not touch s.stop.
	s.stop = context.AfterFunc(ctx, func() { s.report(status.FromContextError(ctx.Err()).Err()) })

	return s
}

// RecvMsg implements grpc.ClientStream. io.EOF, or a nil error on a stream without server streaming (its single
// response ends it), means the stream finished cleanly.
func (s *clientStream) RecvMsg(m any) error {
	err := s.ClientStream.RecvMsg(m)

	switch {
	case errors.Is(err, io.EOF):
		s.end(nil)
	case err != nil:
		err = classify(err)
		s.end(err)
	case !s.serverStreams:
		s.end(nil)
	}

	return err
}

// stream is titen's stream interceptor: request ID → rate limit → breaker, then the rest of the chain. Streams get
// no default deadline and are never retried.
func (c *Conn) stream(
	ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer,
	opts ...grpc.CallOption,
) (grpc.ClientStream, error) {
	if !c.life.Acquire() {
		return nil, classify(&callError{code: codes.Canceled, err: ErrClientClosed})
	}

	ctx = c.forwardRequestID(ctx)
	cl := c.newCall(ctx, method)
	finish := c.streamFinisher(ctx, cl)

	done, err := c.admit(ctx, cl)
	if err != nil {
		err = classify(err)
		finish(err)

		return nil, err
	}

	end := func(err error) {
		done(err)
		finish(err)
	}

	cl.attempts = 1
	cs, err := streamer(ctx, desc, cc, method, opts...)
	if err != nil {
		err = classify(err)
		end(err)

		return nil, err
	}

	return newClientStream(ctx, cs, desc.ServerStreams, end), nil
}

// streamFinisher returns the func that ends a stream's call: it logs the call and frees its Shutdown slot. The
// clock starts now, so the logged duration covers the rate-limit wait.
func (c *Conn) streamFinisher(ctx context.Context, cl *call) func(error) {
	start := time.Now()

	return func(err error) {
		c.logCall(ctx, cl, err, time.Since(start))
		c.life.Release()
	}
}

// end stops the context watcher and reports the stream's final error, unless its end was already reported.
func (s *clientStream) end(err error) {
	s.stop()
	s.report(err)
}

// report hands the stream's final error to finish, once.
func (s *clientStream) report(err error) { s.once.Do(func() { s.finish(err) }) }
