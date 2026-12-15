package main

// collectSpans walks Tempo's OTLP-JSON trace (batches or resourceSpans, scopeSpans or instrumentationLibrarySpans)
// and returns its spans.
func collectSpans(node any) []span {
	var out []span

	switch n := node.(type) {
	case map[string]any:
		if _, ok := n["spanId"]; ok {
			return []span{toSpan(n)}
		}

		for _, v := range n {
			out = append(out, collectSpans(v)...)
		}
	case []any:
		for _, v := range n {
			out = append(out, collectSpans(v)...)
		}
	}

	return out
}

// toSpan converts one OTLP-JSON span.
func toSpan(m map[string]any) span {
	s := span{attrs: map[string]string{}}
	s.name, _ = m["name"].(string)
	s.kind, _ = m["kind"].(string)

	if st, ok := m["status"].(map[string]any); ok {
		code, _ := st["code"].(string)
		s.error = code == "STATUS_CODE_ERROR"
	}

	for _, a := range asList(m["attributes"]) {
		kv, _ := a.(map[string]any)
		key, _ := kv["key"].(string)
		s.attrs[key] = attrValue(kv["value"])
	}

	for _, e := range asList(m["events"]) {
		ev, _ := e.(map[string]any)
		name, _ := ev["name"].(string)
		s.events = append(s.events, name)
	}

	return s
}

// attrValue renders an OTLP-JSON AnyValue as a string.
func attrValue(v any) string {
	m, _ := v.(map[string]any)
	for _, k := range []string{"stringValue", "intValue", "boolValue", "doubleValue"} {
		if x, ok := m[k]; ok {
			return fmtAny(x)
		}
	}

	return ""
}

// asList returns v as a JSON array, or nil when it is something else.
func asList(v any) []any {
	l, _ := v.([]any)
	return l
}
