// logs.go - Structured log capture for OSIRIS JSON producer tests.
// LogRecorder records the slog records a producer writes as JSON, so a
// test can check the machine-readable attributes of a log event (for
// example the elapsed duration on an end-of-run line) without parsing
// text output.

package testharness

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
)

// A LogRecorder captures slog records written through the logger
// returned by NewLogRecorder. It is safe for concurrent use, so a
// producer that logs from several goroutines can be recorded.
type LogRecorder struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// NewLogRecorder returns a recorder and a logger that writes every
// record, at every level, to it as one JSON object per line.
func NewLogRecorder() (*LogRecorder, *slog.Logger) {
	r := &LogRecorder{}
	h := slog.NewJSONHandler(r, &slog.HandlerOptions{Level: slog.LevelDebug})
	return r, slog.New(h)
}

// Write implements io.Writer for the JSON handler.
func (r *LogRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}

// Records returns every captured record decoded as a JSON object, in
// the order it was written. It fails the test on undecodable output.
func (r *LogRecorder) Records(t testing.TB) []map[string]any {
	t.Helper()
	r.mu.Lock()
	data := bytes.Clone(r.buf.Bytes())
	r.mu.Unlock()

	var out []map[string]any
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("decoding log record %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

// AssertDuration checks that at least one record has the message msg
// and that every such record carries key as a non-negative JSON
// number, which is how the JSON handler writes a slog.Duration
// (nanoseconds).
func (r *LogRecorder) AssertDuration(t testing.TB, msg, key string) {
	t.Helper()
	var found int
	for _, rec := range r.Records(t) {
		if rec[slog.MessageKey] != msg {
			continue
		}
		found++
		v, ok := rec[key]
		if !ok {
			t.Errorf("log record %q has no %q attribute: %v", msg, key, rec)
			continue
		}
		n, ok := v.(float64)
		if !ok || n < 0 {
			t.Errorf("log record %q attribute %q = %v (%T), want a non-negative number", msg, key, v, v)
		}
	}
	if found == 0 {
		t.Errorf("no log record with message %q", msg)
	}
}
