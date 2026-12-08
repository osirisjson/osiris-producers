// exit_test.go - Tests for the exit status the OSIRIS JSON producer
// dispatcher returns for an error of a built-in vendor.

package main

import (
	"errors"
	"fmt"
	"testing"
)

type codedError struct{ code int }

func (e codedError) Error() string { return "coded" }
func (e codedError) ExitCode() int { return e.code }

func TestExitStatus(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{errors.New("runtime failure"), 1},
		{codedError{2}, 2},
		{fmt.Errorf("wrapped: %w", codedError{2}), 2},
	}
	for _, tc := range cases {
		if got := exitStatus(tc.err); got != tc.want {
			t.Errorf("exitStatus(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}
