package grpcx

import (
	"strconv"

	"google.golang.org/grpc/codes"

	"github.com/jangkau-solusi-digital/titen/errs"
)

// CodeName returns the canonical name of c ("FAILED_PRECONDITION"), so log lines match the rpc.response.status_code
// label on metrics and spans; codes.Code.String spells them in Go style ("FailedPrecondition"). Codes outside the
// spec are returned as their number.
func CodeName(c codes.Code) string {
	if c == codes.OK {
		return "OK"
	}

	if e := FromGRPC(c); uint32(e) == uint32(c) {
		return e.String()
	}

	return strconv.FormatUint(uint64(c), 10)
}

// ToGRPC returns the gRPC code for an errs code. They share gRPC's numbering, so it is a cast; an invalid errs
// code becomes codes.Unknown.
func ToGRPC(c errs.Code) codes.Code {
	if c < errs.Canceled || c > errs.Unauthenticated {
		return codes.Unknown
	}

	return codes.Code(c)
}

// FromGRPC returns the errs code for a gRPC error code. OK and codes outside the spec become errs.Unknown: an error
// carrying them is still a failure nothing classified.
func FromGRPC(c codes.Code) errs.Code {
	if c < codes.Canceled || c > codes.Unauthenticated {
		return errs.Unknown
	}

	return errs.Code(c)
}
