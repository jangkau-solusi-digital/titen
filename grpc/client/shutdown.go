package grpcclient

import (
	"context"
	"errors"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// Shutdown stops c: new calls fail at once with ErrClientClosed, Shutdown waits for in-flight calls (a stream is in
// flight until it ends) for up to the shutdown timeout (WithShutdownTimeout, default 5s) or ctx's deadline,
// whichever is sooner, then closes the connection, which cancels whatever is still running. It returns an error
// wrapping ctx's error if calls were still in flight. It is safe to call more than once and on a nil *Conn.
func Shutdown(ctx context.Context, c *Conn) error {
	if c == nil {
		return nil
	}

	drained := c.life.Close()

	ctx, cancel := context.WithTimeout(ctx, c.cfg.shutdownTimeout)
	defer cancel()

	var err error
	select {
	case <-drained:
	case <-ctx.Done():
		if n := c.life.InFlight(); n > 0 {
			err = errs.Wrap(ctx.Err(), "grpc client: shutdown: %d calls still in flight", n)
		}
	}

	c.closeOnce.Do(func() { err = errors.Join(err, c.cc.Close()) })

	return err
}
