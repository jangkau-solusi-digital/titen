package titenriver

// WithLogFields copies string fields from the inserting context into each job (at most MaxLogFields, values cut
// to MaxLogFieldBytes). The worker puts them on every log line of the job, canonical line included. Use it for
// low-cardinality context such as a tenant or the caller's route; never for secrets or personal data, since job
// metadata is stored in plain text.
func WithLogFields(fn LogFieldsFunc) Option {
	return func(c *config) { c.logFields = fn }
}

// WithParentSpan makes each job span a child of the span that inserted it, so job and request share one trace.
// By default the job span starts a new trace and links to the inserting span: jobs may run minutes or days later,
// retry many times, and would otherwise stretch the request's trace (and its sampling decision) over all of it.
func WithParentSpan() Option {
	return func(c *config) { c.parentSpan = true }
}

// WithoutRiverMetrics leaves out otelriver, River's own OpenTelemetry middleware, which Plugins adds by default
// for River's metrics (river.work_count, river.insert_count, river.job_get_available_duration, ...).
func WithoutRiverMetrics() Option {
	return func(c *config) { c.riverMetrics = false }
}

// newConfig applies opts on top of the defaults.
func newConfig(opts []Option) config {
	c := config{riverMetrics: true}
	for _, o := range opts {
		o(&c)
	}

	return c
}
