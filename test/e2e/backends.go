package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// backends talks to the Grafana LGTM container: Prometheus, Tempo and Loki.
type backends struct {
	since time.Time
	prom  string
	tempo string
	loki  string
}

// query runs an instant PromQL query.
func (b backends) query(ctx context.Context, q string) ([]series, error) {
	var out struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  [2]any            `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}

	if err := getJSON(ctx, b.prom+"/api/v1/query?query="+url.QueryEscape(q), &out); err != nil {
		return nil, err
	}

	res := make([]series, 0, len(out.Data.Result))
	for _, r := range out.Data.Result {
		s, _ := r.Value[1].(string)
		v, _ := strconv.ParseFloat(s, 64)
		res = append(res, series{labels: r.Metric, value: v})
	}

	return res, nil
}

// searchTraces runs a TraceQL search and returns the matching trace IDs.
func (b backends) searchTraces(ctx context.Context, traceql string) ([]string, error) {
	var out struct {
		Traces []struct {
			TraceID string `json:"traceID"`
		} `json:"traces"`
	}

	u := fmt.Sprintf("%s/api/search?limit=50&start=%d&end=%d&q=%s", b.tempo, b.since.Unix()-60,
		time.Now().Unix()+60, url.QueryEscape(traceql))
	if err := getJSON(ctx, u, &out); err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(out.Traces))
	for _, t := range out.Traces {
		ids = append(ids, t.TraceID)
	}

	return ids, nil
}

// trace fetches every span of one trace.
func (b backends) trace(ctx context.Context, id string) ([]span, error) {
	var raw map[string]any
	if err := getJSON(ctx, b.tempo+"/api/traces/"+id, &raw); err != nil {
		return nil, err
	}

	return collectSpans(raw), nil
}

// logs returns the lines matching a LogQL query since the run started.
func (b backends) logs(ctx context.Context, logql string) ([]logLine, error) {
	var out struct {
		Data struct {
			Result []struct {
				Values [][2]string `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}

	u := fmt.Sprintf("%s/loki/api/v1/query_range?limit=5000&start=%d&end=%d&query=%s", b.loki,
		b.since.Add(-time.Minute).UnixNano(), time.Now().Add(time.Minute).UnixNano(), url.QueryEscape(logql))
	if err := getJSON(ctx, u, &out); err != nil {
		return nil, err
	}

	var lines []logLine
	for _, r := range out.Data.Result {
		for _, v := range r.Values {
			var l logLine
			if json.Unmarshal([]byte(v[1]), &l) == nil {
				lines = append(lines, l)
			}
		}
	}

	return lines, nil
}

// linesFor returns the service's lines containing id (a request or trace ID), so checks don't depend on how many
// other lines the service wrote.
func (b backends) linesFor(ctx context.Context, id string) []logLine {
	if id == "" {
		return nil
	}

	lines, _ := b.logs(ctx, logQuery+` |= "`+id+`"`)

	return lines
}

// getJSON GETs u and decodes the JSON body into out.
func getJSON(ctx context.Context, u string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}

	return json.NewDecoder(resp.Body).Decode(out)
}
