// Package tailsample is titen's tail sampler: a span processor that buffers each trace and keeps it when it
// failed, was slow, was asked to be kept (here or upstream, trace state titen=k), or falls in a consistent random
// ratio, plus the sampler that propagates the keep flag. It is not public API: titen.Setup installs it in
// SamplingTail mode, and titen.KeepTrace and titen.TraceKept wrap Keep and Kept.
package tailsample
