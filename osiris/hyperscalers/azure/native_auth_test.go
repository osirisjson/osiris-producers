// native_auth_test.go - Tests for the OSIRIS JSON Microsoft Azure
// producer authentication selection and sign-in lifecycle: the
// credential each --auth method builds from complete inputs, the
// signed-in identity shown in the run log and "azure logout".

package azure

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

// tokenCred returns one fixed access token.
type tokenCred string

func (c tokenCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: string(c), ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestSignedInAs(t *testing.T) {
	tests := []struct {
		name string
		cred azcore.TokenCredential
		want string
	}{
		{"user", tokenCred(testToken(`{"upn":"lab-user@example.com","tid":"` + homeTenant + `"}`)),
			"lab-user@example.com (tenant " + homeTenant + ")"},
		{"no tenant claim", tokenCred(testToken(`{"upn":"lab-user@example.com"}`)), "lab-user@example.com"},
		{"no identity claim", tokenCred(testToken(`{"tid":"` + homeTenant + `"}`)), ""},
		{"token failure", failingCred{}, ""},
	}
	for _, tt := range tests {
		if got := signedInAs(context.Background(), tt.cred); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestNewNativeCredentialMethods: each service principal method with
// complete inputs builds its own credential, never another method.
func TestNewNativeCredentialMethods(t *testing.T) {
	defer func(f func(string) string) { envLookup = f }(envLookup)
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "federated-token")
	if err := os.WriteFile(tokenFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"AZURE_TENANT_ID":            homeTenant,
		"AZURE_CLIENT_ID":            "00000000-0000-1000-8000-000000000016",
		"AZURE_CLIENT_SECRET":        "changeme",
		"AZURE_FEDERATED_TOKEN_FILE": tokenFile,
	}
	envLookup = func(k string) string { return env[k] }

	for method, want := range map[string]string{
		authClientSecret:     authClientSecret,
		authWorkloadIdentity: authWorkloadIdentity,
	} {
		cred, err := newNativeCredential(method)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		cc, ok := cred.(*clientCredential)
		if !ok {
			t.Fatalf("%s: got %T", method, cred)
		}
		if cc.entra.method != want || cc.entra.tenant != homeTenant || cc.clientID != env["AZURE_CLIENT_ID"] {
			t.Errorf("%s: method %q tenant %q client %q", method, cc.entra.method, cc.entra.tenant, cc.clientID)
		}
	}

	env["AZURE_CLIENT_CERTIFICATE_PATH"] = filepath.Join(dir, "missing.pem")
	_, err := newNativeCredential(authClientCertificate)
	if err == nil || !strings.Contains(err.Error(), "reading client certificate") {
		t.Errorf("missing certificate file: got %v", err)
	}
}

func TestRunLogout(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	store, err := defaultSignInStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.save(signIn{Tenant: homeTenant, ClientID: azureCLIClientID, RefreshToken: "test"}); err != nil {
		t.Fatal(err)
	}

	if err := runLogout([]string{"--all"}); !IsUsageError(err) {
		t.Errorf("logout with an argument: got %v, want a usage error", err)
	}
	if _, err := store.load(); err != nil {
		t.Fatalf("a rejected logout removed the sign-in: %v", err)
	}
	if err := runLogout(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.path); !os.IsNotExist(err) {
		t.Errorf("sign-in file still present after logout: %v", err)
	}
	if err := runLogout(nil); err != nil {
		t.Errorf("logout without a saved sign-in: %v", err)
	}
}
