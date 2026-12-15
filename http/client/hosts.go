package client

import (
	"context"
	"net/url"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/jangkau-solusi-digital/titen/resilience/breaker"
	"github.com/jangkau-solusi-digital/titen/resilience/retry"
)

// host is the per-host state: breaker, retry budget and pre-built metric attributes.
type host struct {
	breaker *breaker.Breaker // nil without a breaker (or beyond maxHosts)
	budget  *retry.Budget
	attrs   metric.MeasurementOption // server.address and service.peer.name
	name    string                   // server.address: the hostname, or "_OTHER"
	peer    string                   // service.peer.name: WithName, else name
}

// hostRegistry hands out per-host state, bounded to maxHosts entries.
type hostRegistry struct {
	ctx      context.Context // background: per-host state outlives the request that created it
	hosts    map[string]*host
	overflow *host // shared by every host beyond maxHosts
	cfg      config
	mu       sync.RWMutex
}

// newHostRegistry returns an empty registry for cfg.
func newHostRegistry(cfg config) *hostRegistry {
	return &hostRegistry{
		ctx:      context.Background(),
		cfg:      cfg,
		hosts:    make(map[string]*host),
		overflow: newHostState(cfg, otherValue),
	}
}

// get returns the state for u's host (host:port), creating it on first use.
func (r *hostRegistry) get(u *url.URL) *host {
	key := u.Host

	r.mu.RLock()
	h := r.hosts[key]
	r.mu.RUnlock()

	if h != nil {
		return h
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if h = r.hosts[key]; h != nil {
		return h
	}
	if len(r.hosts) >= maxHosts {
		return r.overflow
	}

	h = r.newHost(u.Hostname())
	r.hosts[key] = h

	return h
}

// newHost builds the state for a host named name.
func (r *hostRegistry) newHost(name string) *host {
	h := newHostState(r.cfg, name)
	if r.cfg.breakerOff {
		return h
	}

	h.breaker = newHostBreaker(r.ctx, r.cfg.breaker, h)

	return h
}

// newHostState builds the breaker-less state for a host named name.
func newHostState(cfg config, name string) *host {
	peer := peerName(cfg, name)

	return &host{
		name:   name,
		peer:   peer,
		budget: retry.NewBudget(cfg.retry),
		attrs: metric.WithAttributeSet(attribute.NewSet(
			attribute.String("server.address", name), semconv.ServicePeerName(peer))),
	}
}

// peerName is the service.peer.name for a host: the client's name, or the host itself.
func peerName(cfg config, hostName string) string {
	if cfg.name != "" {
		return cfg.name
	}

	return hostName
}
