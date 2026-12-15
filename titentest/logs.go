package titentest

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

var _ io.Writer = (*buffer)(nil)

// LogAssert asserts on captured JSON log lines.
type LogAssert struct {
	tb  testing.TB
	raw string
}

// Logs returns assertions over the log output captured so far.
func (t *T) Logs() *LogAssert { return &LogAssert{tb: t.tb, raw: t.logs.String()} }

// Lines parses every captured line.
func (l *LogAssert) Lines() []map[string]any {
	l.tb.Helper()

	var out []map[string]any

	for line := range strings.SplitSeq(strings.TrimSpace(l.raw), "\n") {
		if line == "" {
			continue
		}

		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			l.tb.Fatalf("titentest: log line is not JSON: %q", line)
		}

		out = append(out, m)
	}

	return out
}

// Line returns the first line whose message equals msg, failing the test if there is none.
func (l *LogAssert) Line(msg string) map[string]any {
	l.tb.Helper()

	for _, m := range l.Lines() {
		if m[zerolog.MessageFieldName] == msg {
			return m
		}
	}

	l.tb.Fatalf("titentest: no log line with message %q", msg)

	return nil
}

// Has checks that some line has key with a value equal to want (compared by string form).
func (l *LogAssert) Has(key string, want any) *LogAssert {
	l.tb.Helper()

	for _, m := range l.Lines() {
		if v, ok := m[key]; ok && fmt.Sprint(v) == fmt.Sprint(want) {
			return l
		}
	}

	l.tb.Errorf("titentest: no log line has %s=%v", key, want)

	return l
}

// Lacks checks that the raw log output never contains s (secrets, PII).
func (l *LogAssert) Lacks(s string) *LogAssert {
	l.tb.Helper()

	if strings.Contains(l.raw, s) {
		l.tb.Errorf("titentest: logs contain %q", s)
	}

	return l
}

// Write implements io.Writer.
func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.Write(p)
}

// String returns everything written so far.
func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.String()
}

// reset forgets everything written so far.
func (b *buffer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.b.Reset()
}
