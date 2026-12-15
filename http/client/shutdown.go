package client

import (
	"context"
	"net/http"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// Shutdown stops c's titen transport: new requests fail at once with ErrClientClosed, Shutdown waits for in-flight
// logical requests (a request is in flight until its response body is closed or it fails) for up to the shutdown
// timeout (WithShutdownTimeout, default 5s) or ctx's deadline, whichever is sooner, then closes idle connections.
// It returns an error wrapping ctx's error if requests are still in flight; they are not cancelled and keep their own
// timeouts. It is idempotent: a later call waits again for whatever is still running.
//
// If c's Transport is not a titen transport, Shutdown only closes idle connections and returns nil.
func Shutdown(ctx context.Context, c *http.Client) error {
	if c == nil {
		return nil
	}

	if c.Transport == nil {
		c.CloseIdleConnections()
		return nil
	}

	return ShutdownTransport(ctx, c.Transport)
}

// ShutdownTransport is Shutdown for a RoundTripper from Transport, for clients built around it (e.g. third-party
// SDKs). A RoundTripper that is not a titen transport only gets its idle connections closed, when it supports that.
func ShutdownTransport(ctx context.Context, rt http.RoundTripper) error {
	switch t := rt.(type) {
	case interface {
		Shutdown(ctx context.Context) error
	}:
		return t.Shutdown(ctx)
	case interface{ CloseIdleConnections() }:
		t.CloseIdleConnections()
	}

	return nil
}

// Shutdown implements ShutdownTransport for titen's transport.
func (t *transport) Shutdown(ctx context.Context) error {
	drained := t.life.Close()

	ctx, cancel := context.WithTimeout(ctx, t.cfg.shutdownTimeout)
	defer cancel()

	var err error
	select {
	case <-drained:
	case <-ctx.Done():
		if n := t.life.InFlight(); n > 0 {
			err = errs.Wrap(ctx.Err(), "http client: shutdown: %d requests still in flight", n)
		}
	}

	t.CloseIdleConnections()

	return err
}
