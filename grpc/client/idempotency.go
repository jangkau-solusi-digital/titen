package grpcclient

import (
	"context"
	"strings"
	"sync"

	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// declaredIdempotent caches, per full method name, whether the method's proto declares it safe to retry.
var declaredIdempotent sync.Map // map[string]bool

// WithIdempotencyKey returns a context whose calls carry key as IdempotencyKeyMetadata, which makes them safe to
// retry: the server can deduplicate them. Use it for methods that create something (an order ID, a payment
// reference), and make sure the server honours it.
func WithIdempotencyKey(ctx context.Context, key string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, IdempotencyKeyMetadata, key)
}

// idempotent reports whether a call to method in ctx may be sent more than once: listed with
// WithIdempotentMethods, declared idempotent in its proto, or carrying an idempotency key.
func (c *Conn) idempotent(ctx context.Context, method string) bool {
	if c.cfg.idempotent[method] || protoIdempotent(protoregistry.GlobalFiles, method) {
		return true
	}

	md, _ := metadata.FromOutgoingContext(ctx)

	return len(md.Get(IdempotencyKeyMetadata)) > 0
}

// protoIdempotent reports whether method ("/pkg.Service/Method") is declared with option idempotency_level =
// NO_SIDE_EFFECTS or IDEMPOTENT in the descriptors registered in files (generated code registers them in
// protoregistry.GlobalFiles). The answer is cached per method.
func protoIdempotent(files *protoregistry.Files, method string) bool {
	if v, ok := declaredIdempotent.Load(method); ok {
		return v.(bool) // only bools are stored
	}

	ok := lookupIdempotent(files, method)
	declaredIdempotent.Store(method, ok)

	return ok
}

// lookupIdempotent reads the idempotency level from the method's descriptor.
func lookupIdempotent(files *protoregistry.Files, method string) bool {
	name := protoreflect.FullName(strings.ReplaceAll(strings.TrimPrefix(method, "/"), "/", "."))

	d, err := files.FindDescriptorByName(name)
	if err != nil {
		return false
	}

	md, ok := d.(protoreflect.MethodDescriptor)
	if !ok {
		return false
	}

	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok {
		return false
	}

	switch opts.GetIdempotencyLevel() {
	case descriptorpb.MethodOptions_NO_SIDE_EFFECTS, descriptorpb.MethodOptions_IDEMPOTENT:
		return true
	default:
		return false
	}
}
