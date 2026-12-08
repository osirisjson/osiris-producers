// flags_test.go - Tests for the OSIRIS JSON Microsoft Azure producer
// command line: the --auth authentication method and its
// OSIRIS_AZURE_AUTH default, and the command line errors that exit with
// status 2.

package azure

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestParseFlagsAuth(t *testing.T) {
	defer func(m string, f func(string) string) { authMethod, envLookup = m, f }(authMethod, envLookup)
	env := ""
	envLookup = func(k string) string {
		if k == envAuth {
			return env
		}
		return ""
	}
	sub := []string{"-S", "00000000-0000-4000-8000-000000000001"}
	cases := []struct {
		env  string
		args []string
		want string
	}{
		{"", nil, ""},
		{"client-secret", nil, authClientSecret},
		{"client-secret", []string{"--auth", "device-code"}, authDeviceCode},
		{"", []string{"--auth", "managed-identity"}, authManagedIdentity},
	}
	for _, tc := range cases {
		env = tc.env
		authMethod = "unset"
		if _, err := ParseFlags(append(append([]string{}, sub...), tc.args...)); err != nil {
			t.Fatalf("env %q args %v: %v", tc.env, tc.args, err)
		}
		if authMethod != tc.want {
			t.Errorf("env %q args %v: method %q, want %q", tc.env, tc.args, authMethod, tc.want)
		}
	}
	env = ""
	if _, err := ParseFlags(append(sub, "--auth", "azure-cli")); err == nil || !strings.Contains(err.Error(), "--auth") {
		t.Errorf("unknown method: err = %v", err)
	}
	env = "bogus"
	if _, err := ParseFlags(sub); err == nil {
		t.Error("unknown method in OSIRIS_AZURE_AUTH accepted")
	}
}

// TestCommandLineErrorsAreUsageErrors checks that every invalid command
// line is a usage error (exit status 2), that a valid command line is
// not rejected and that help is not an error.
func TestCommandLineErrorsAreUsageErrors(t *testing.T) {
	defer func(m string, f func(string) string) { authMethod, envLookup = m, f }(authMethod, envLookup)
	envLookup = func(string) string { return "" }
	sub := "00000000-0000-4000-8000-000000000001"
	for _, args := range [][]string{
		{"-S", sub, "--unknown"},
		{"-S", sub, "--auth", "bogus"},
		{"-S", sub, "--safe-failure-mode", "bogus"},
		{"-S", sub, "--purpose", "bogus"},
		{"-S", sub, "--all"},
		{"--all"},
		{"-s", "targets.csv"},
		{"-S", " , "},
		{"-S", sub, "extra"},
	} {
		_, err := ParseFlags(args)
		if !IsUsageError(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
			continue
		}
		var coded interface{ ExitCode() int }
		if !errors.As(err, &coded) || coded.ExitCode() != 2 {
			t.Errorf("%v: no exit status 2", args)
		}
	}
	if _, err := ParseFlags([]string{"-S", sub}); err != nil {
		t.Errorf("valid command line rejected: %v", err)
	}
	if err := Run([]string{"-S", sub, "-h"}); err != nil {
		t.Errorf("help after a flag: %v", err)
	}
	if _, err := ParseFlags([]string{"-S", sub, "-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: err = %v, want flag.ErrHelp", err)
	}
	for _, args := range [][]string{{"logout", "now"}, {"login", "extra"}, {"login", "--bogus"}} {
		if err := Run(args); !IsUsageError(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
	if IsUsageError(errors.New("collection failed")) {
		t.Error("runtime error reported as a usage error")
	}
}
