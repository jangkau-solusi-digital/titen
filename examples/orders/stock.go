package main

import (
	"context"
	"sync"

	"github.com/jangkau-solusi-digital/titen/errs"
	"github.com/jangkau-solusi-digital/titen/examples/orders/stockpb"
	grpcserver "github.com/jangkau-solusi-digital/titen/grpc/server"
)

// stockServer is the fake stock downstream, served over gRPC: "sold-out" fails with the custom ORDER_SOLD_OUT code
// (FAILED_PRECONDITION plus an ErrorInfo, a caller-side code: no retry, no breaker), and "flaky" fails its first
// attempt with Unavailable, so the client retries it. titen's gRPC server turns the errs errors into statuses.
type stockServer struct {
	stockpb.UnimplementedStockServer

	failed sync.Map // request IDs whose first "flaky" attempt already failed
}

// Check reports the units available for a SKU.
func (s *stockServer) Check(ctx context.Context, req *stockpb.CheckRequest) (*stockpb.CheckResponse, error) {
	switch req.GetSku() {
	case "sold-out":
		return nil, errs.New(codeSoldOut, "sold out")
	case "flaky":
		// The client forwards the request ID, so a retry of the same order carries the same one.
		if _, retried := s.failed.LoadAndDelete(grpcserver.RequestID(ctx)); !retried {
			s.failed.Store(grpcserver.RequestID(ctx), struct{}{})
			return nil, errs.New(errs.Unavailable, "stock briefly unavailable")
		}
	}

	return &stockpb.CheckResponse{Available: 42}, nil
}
