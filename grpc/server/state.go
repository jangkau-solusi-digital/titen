package grpcserver

import (
	"context"

	"github.com/jangkau-solusi-digital/titen"
)

// RequestID returns the current call's ID ("" outside the interceptors). It is the same as titen.RequestID, which
// other modules use (titen/http/client and titen/grpc/client forward it downstream).
func RequestID(ctx context.Context) string { return titen.RequestID(ctx) }

// ClientIP returns the client IP of the current call: the TCP peer, or the x-forwarded-for entry of the last trusted
// proxy (see WithTrustedProxies). It is "" outside the interceptors.
func ClientIP(ctx context.Context) string {
	if st := stateFrom(ctx); st != nil {
		return st.clientIP
	}

	return ""
}

func stateFrom(ctx context.Context) *rpcState {
	st, _ := ctx.Value(stateKey{}).(*rpcState)
	return st
}
