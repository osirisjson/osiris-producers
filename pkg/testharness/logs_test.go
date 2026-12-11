// logs_test.go - Tests for LogRecorder (record capture, logger
// attributes, duration assertions).

package testharness

import (
	"log/slog"
	"testing"
	"time"
)

func TestLogRecorderCapturesRecords(t *testing.T) {
	rec, logger := NewLogRecorder()
	logger.With("target", "TEST-SW01").Info("collection complete", slog.Duration("elapsed", 1500*time.Millisecond))
	logger.Debug("detail")

	got := rec.Records(t)
	if len(got) != 2 {
		t.Fatalf("records = %d, want 2", len(got))
	}
	if got[0]["target"] != "TEST-SW01" {
		t.Errorf("target = %v, want TEST-SW01", got[0]["target"])
	}
	if got[0]["elapsed"] != float64(1500*time.Millisecond) {
		t.Errorf("elapsed = %v, want %d", got[0]["elapsed"], 1500*time.Millisecond)
	}
	rec.AssertDuration(t, "collection complete", "elapsed")
}

func TestLogRecorderAssertDurationFailures(t *testing.T) {
	tests := []struct {
		name string
		log  func(*slog.Logger)
	}{
		{"missing record", func(l *slog.Logger) { l.Info("other") }},
		{"missing key", func(l *slog.Logger) { l.Info("done") }},
		{"string value", func(l *slog.Logger) { l.Info("done", "elapsed", "1s") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, logger := NewLogRecorder()
			tt.log(logger)
			ft := &fakeTB{TB: t}
			rec.AssertDuration(ft, "done", "elapsed")
			if !ft.failed {
				t.Error("AssertDuration did not report a failure")
			}
		})
	}
}

// fakeTB records failures instead of failing the enclosing test.
type fakeTB struct {
	testing.TB
	failed bool
}

func (f *fakeTB) Helper()               {}
func (f *fakeTB) Errorf(string, ...any) { f.failed = true }
func (f *fakeTB) Fatalf(string, ...any) { f.failed = true }

func TestLogRecorderRecordsUndecodable(t *testing.T) {
	rec, _ := NewLogRecorder()
	if _, err := rec.Write([]byte("not json\n")); err != nil {
		t.Fatal(err)
	}
	ft := &fakeTB{TB: t}
	rec.Records(ft)
	if !ft.failed {
		t.Error("Records did not report an undecodable record")
	}
}
