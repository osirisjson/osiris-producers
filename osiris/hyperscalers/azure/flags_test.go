// flags_test.go - Tests for the OSIRIS JSON Microsoft Azure producer
// command line: the --auth authentication method and its
// OSIRIS_AZURE_AUTH default.

package azure

import (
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
