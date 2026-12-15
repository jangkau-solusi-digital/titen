package titenriver

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"github.com/jangkau-solusi-digital/titen"
)

// metadataFields returns the top-level metadata entries to merge into every job inserted with ctx: the
// propagator's fields (traceparent, tracestate, baggage) and the "titen" object. It returns nil when there is
// nothing to carry.
func (m *middleware) metadataFields(ctx context.Context) map[string]json.RawMessage {
	fields := make(map[string]json.RawMessage)

	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)

	for k, v := range carrier {
		if raw, err := json.Marshal(v); err == nil {
			fields[k] = raw
		}
	}

	meta := titenMeta{RequestID: titen.RequestID(ctx)}
	if m.cfg.logFields != nil {
		meta.Log = boundFields(m.cfg.logFields(ctx))
	}

	if meta.RequestID != "" || len(meta.Log) > 0 {
		if raw, err := json.Marshal(meta); err == nil {
			fields[metadataKey] = raw
		}
	}

	if len(fields) == 0 {
		return nil
	}

	return fields
}

// mergeMetadata sets fields on a job's metadata object, keeping every other key. Metadata that isn't a JSON
// object is returned unchanged: losing telemetry is better than failing the insert.
func mergeMetadata(metadata []byte, fields map[string]json.RawMessage) []byte {
	obj := make(map[string]json.RawMessage, len(fields))
	if len(metadata) > 0 {
		if err := json.Unmarshal(metadata, &obj); err != nil || obj == nil {
			return metadata
		}
	}

	maps.Copy(obj, fields)

	out, err := json.Marshal(obj)
	if err != nil {
		return metadata
	}

	return out
}

// readMetadata returns the propagator fields and the "titen" object stored in a job's metadata. Missing or
// malformed entries are skipped.
func readMetadata(metadata []byte) (propagation.MapCarrier, titenMeta) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(metadata, &obj); err != nil || obj == nil {
		return propagation.MapCarrier{}, titenMeta{}
	}

	carrier := propagation.MapCarrier{}
	for _, k := range otel.GetTextMapPropagator().Fields() {
		var v string
		if raw, ok := obj[k]; ok && json.Unmarshal(raw, &v) == nil {
			carrier[k] = v
		}
	}

	var meta titenMeta
	if raw, ok := obj[metadataKey]; ok {
		_ = json.Unmarshal(raw, &meta) // best effort: a malformed object only costs the request ID
	}

	meta.Log = boundFields(meta.Log)

	return carrier, meta
}

// boundFields keeps at most MaxLogFields fields (by key order) with values cut to MaxLogFieldBytes.
func boundFields(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}

	keys := slices.Sorted(maps.Keys(in))
	if len(keys) > MaxLogFields {
		keys = keys[:MaxLogFields]
	}

	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = truncate(in[k], MaxLogFieldBytes)
	}

	return out
}

// truncate cuts s to at most n bytes without leaving a broken UTF-8 sequence at the end.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return strings.ToValidUTF8(s[:n], "")
}
