package kafka

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/jangkau-solusi-digital/titen/log"
	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
)

// newBreaker builds the breaker spec describes. ctx carries the logger and is used for state changes, which happen
// inside whichever call observes them.
func newBreaker(ctx context.Context, spec breakerSpec) *breaker.Breaker {
	opt := metric.WithAttributeSet(spec.attrs)

	b := breaker.New(spec.name, spec.cfg, func(from, to breaker.State) {
		spec.gauge.Get().Record(ctx, int64(to), opt)
		log.Warn(ctx, "kafka circuit breaker state changed", log.Str("breaker", spec.name), log.Str("from", from.String()),
			log.Str("to", to.String()))

		if spec.onChange != nil {
			spec.onChange(to)
		}
	})
	spec.gauge.Get().Record(ctx, int64(breaker.Closed), opt)

	return b
}

// newTopicBreakers returns the per-topic producer breakers, bounded to maxTopics (topics beyond it get none).
// ctx is NewClient's, detached: breakers outlive the call that created them.
func newTopicBreakers(ctx context.Context, bc breaker.Config) *breaker.Set {
	ctx = context.WithoutCancel(ctx)

	return breaker.NewSet(maxTopics, func(topic string) *breaker.Breaker {
		return newBreaker(ctx, breakerSpec{cfg: bc, name: topic, attrs: topicAttrs(topic), gauge: produceBreakerState})
	})
}

// topicAttrs is the attribute set naming a topic on metrics.
func topicAttrs(topic string) attribute.Set {
	return attribute.NewSet(attribute.String("messaging.destination.name", topic))
}
