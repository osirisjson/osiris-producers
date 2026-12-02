// auth_test.go - Tests for authentication modes and credential
// resolution: client-credentials minting with expiry-based renewal and
// a single renewal under concurrent invalidation, form-body credentials
// with redirects refused, the GLP workspace endpoint, supplied tokens
// that are never renewed, Classic refresh tokens rejected, mode
// inference, single-source credentials, token-file permissions and the
// no-clobber template.

package arubacentral

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mintServer counts token requests and checks the form body.
func mintServer(t *testing.T, expiresIn string, mints *atomic.Int32) http.Handler {
	return handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("token request method %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_id") != "test" || r.PostForm.Get("client_secret") != "secret" {
			t.Errorf("unexpected token form %v", r.PostForm)
		}
		n := mints.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok-` + itoa(int(n)) + `","token_type":"Bearer","expires_in":` + expiresIn + `}`))
	})
}

func newTestCredentials(h http.Handler) *clientCredentials {
	c := newClientCredentials(authModeCentral, "https://sso.example.com/token", "test", "secret")
	c.httpClient = &http.Client{Transport: handlerTransport{h}, CheckRedirect: noRedirect}
	return c
}

func TestClientCredentialsRenewsBeforeExpiry(t *testing.T) {
	var mints atomic.Int32
	c := newTestCredentials(mintServer(t, "7199", &mints))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	tok1, _, err := c.Token(context.Background())
	if err != nil || tok1 != "tok-1" {
		t.Fatalf("first token = %q, %v", tok1, err)
	}
	now = now.Add(time.Hour)
	if tok, _, _ := c.Token(context.Background()); tok != "tok-1" {
		t.Errorf("token renewed early: %q", tok)
	}
	now = now.Add(time.Hour)
	if tok, _, _ := c.Token(context.Background()); tok != "tok-2" {
		t.Errorf("token not renewed near expiry: %q", tok)
	}
}

func TestClientCredentialsSingleRenewalUnderConcurrentRejection(t *testing.T) {
	var mints atomic.Int32
	c := newTestCredentials(mintServer(t, "899", &mints))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	_, gen, err := c.Token(context.Background())
	now = now.Add(minRemintAge)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			c.Invalidate(gen)
			if _, _, err := c.Token(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if mints.Load() != 2 {
		t.Errorf("mints = %d, want 2 (initial + one renewal)", mints.Load())
	}
}

func TestClientCredentialsRejectsRedirectAndHidesBody(t *testing.T) {
	c := newTestCredentials(handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://other.example.net/token", http.StatusTemporaryRedirect)
	}))
	if _, _, err := c.Token(context.Background()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("err = %v, want redirect refusal", err)
	}
	bad := newTestCredentials(handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client","client_secret":"secret"}`))
	}))
	_, _, err := bad.Token(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret\"") || strings.Contains(err.Error(), "invalid_client") {
		t.Fatalf("err = %v, want a body-free rejection", err)
	}
}

func TestNewTokenSourceModes(t *testing.T) {
	glp, err := newTokenSource(authSettings{Mode: authModeGLP, ClientID: "test", ClientSecret: "secret", WorkspaceID: "ws 1"})
	if err != nil {
		t.Fatal(err)
	}
	if u := glp.(*clientCredentials).tokenURL; u != "https://global.api.greenlake.hpe.com/authorization/v2/oauth2/ws%201/token" {
		t.Errorf("glp token URL = %q", u)
	}
	if _, err := newTokenSource(authSettings{Mode: authModeGLP, ClientID: "test", ClientSecret: "secret"}); err == nil {
		t.Error("glp without workspace accepted")
	}
	central, _ := newTokenSource(authSettings{Mode: authModeCentral, ClientID: "test", ClientSecret: "secret"})
	if central.(*clientCredentials).tokenURL != centralTokenURL {
		t.Error("central mode does not use the SSO endpoint")
	}
	st, _ := newTokenSource(authSettings{Mode: authModeToken, AccessToken: "test"})
	_, gen, _ := st.Token(context.Background())
	st.Invalidate(gen)
	if tok, _, err := st.Token(context.Background()); err != nil || tok != "test" {
		t.Error("one rejection disabled the supplied token for the run")
	}
}

func clearCredentialEnv(t *testing.T) {
	for _, k := range []string{"ARUBA_CENTRAL_CLIENT_ID", "ARUBA_CENTRAL_CLIENT_SECRET", "ARUBA_CENTRAL_ACCESS_TOKEN", "ARUBA_CENTRAL_REFRESH_TOKEN", "ARUBA_CENTRAL_AUTH_MODE", "ARUBA_CENTRAL_WORKSPACE_ID", "ARUBA_CENTRAL_TOKEN_FILE"} {
		t.Setenv(k, "")
	}
}

func noPrompt(string) (string, error) { return "", os.ErrNotExist }

func writeTokenFile(t *testing.T, body string, mode os.FileMode) string {
	path := filepath.Join(t.TempDir(), "token.json")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveAuthFromTokenFile(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("ARUBA_CENTRAL_CLIENT_SECRET", "ignored")
	path := writeTokenFile(t, `{"client_id":"test","client_secret":"secret","access_token":"test","source_id":"lab"}`, 0o600)
	s, sourceID, err := resolveAuth(&cliOptions{tokenFile: path}, discardLogger(), noPrompt, noPrompt)
	if err != nil {
		t.Fatal(err)
	}
	if s.Mode != authModeCentral || s.ClientSecret != "secret" || s.AccessToken != "" || sourceID != "lab" {
		t.Errorf("resolved %+v source %q", s, sourceID)
	}
}

func TestResolveAuthRejectsClassicRefreshToken(t *testing.T) {
	clearCredentialEnv(t)
	path := writeTokenFile(t, `{"client_id":"test","client_secret":"secret","access_token":"test","refresh_token":"secret"}`, 0o600)
	if _, _, err := resolveAuth(&cliOptions{tokenFile: path}, discardLogger(), noPrompt, noPrompt); err != errClassicCredentials {
		t.Fatalf("err = %v, want Classic rejection", err)
	}
}

func TestResolveAuthInference(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("ARUBA_CENTRAL_ACCESS_TOKEN", "test")
	s, _, err := resolveAuth(&cliOptions{}, discardLogger(), noPrompt, noPrompt)
	if err != nil || s.Mode != authModeToken {
		t.Fatalf("token inference = %+v, %v", s, err)
	}
	clearCredentialEnv(t)
	t.Setenv("ARUBA_CENTRAL_CLIENT_ID", "test")
	t.Setenv("ARUBA_CENTRAL_CLIENT_SECRET", "secret")
	s, _, err = resolveAuth(&cliOptions{workspaceID: "ws"}, discardLogger(), noPrompt, noPrompt)
	if err != nil || s.Mode != authModeGLP {
		t.Fatalf("glp inference = %+v, %v", s, err)
	}
	clearCredentialEnv(t)
	if _, _, err := resolveAuth(&cliOptions{}, discardLogger(), noPrompt, noPrompt); err == nil {
		t.Fatal("no credentials and no terminal accepted")
	}
}

func TestResolveAuthPrompts(t *testing.T) {
	clearCredentialEnv(t)
	visible := func(string) (string, error) { return "test", nil }
	hidden := func(string) (string, error) { return "secret", nil }
	s, _, err := resolveAuth(&cliOptions{}, discardLogger(), visible, hidden)
	if err != nil || s.Mode != authModeCentral || s.ClientSecret != "secret" {
		t.Fatalf("prompted = %+v, %v", s, err)
	}
}

func TestLoadTokenFileRejectsOpenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	path := writeTokenFile(t, `{"client_id":"test"}`, 0o644)
	if _, err := loadTokenFile(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("err = %v, want permission refusal", err)
	}
}

func TestWriteTemplateNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), templateFile)
	if err := writeTemplate(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeTemplate(path); err == nil {
		t.Fatal("template overwrote an existing file")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Errorf("existing file changed: %q", b)
	}
}

func TestParseOptionsRejectsOffAndStrayArgs(t *testing.T) {
	if _, err := parseOptions([]string{"--safe-failure-mode", "off"}); err == nil {
		t.Error("off accepted")
	}
	if _, err := parseOptions([]string{"extra"}); err == nil {
		t.Error("stray argument accepted")
	}
	if _, err := parseOptions([]string{"--all", "--site", "MXP"}); err == nil {
		t.Error("--all with --site accepted")
	}
}

func TestValidateBaseURL(t *testing.T) {
	for in, ok := range map[string]bool{
		"https://de3.api.central.arubanetworks.com":  true,
		"https://de3.api.central.arubanetworks.com/": true,
		"http://de3.api.central.arubanetworks.com":   false,
		"https://admin:password@api.example.com":     false,
		"https://api.example.com/path":               false,
		"https://api.example.com?x=1":                false,
	} {
		if _, err := validateBaseURL(in); (err == nil) != ok {
			t.Errorf("validateBaseURL(%q) err = %v", in, err)
		}
	}
	if validateSourceID("corp-eu") != nil || validateSourceID("Bad/ID") == nil {
		t.Error("source ID validation")
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestClientCredentialsDoesNotRemintFreshToken(t *testing.T) {
	var mints atomic.Int32
	c := newTestCredentials(mintServer(t, "7199", &mints))
	_, gen, _ := c.Token(context.Background())
	c.Invalidate(gen)
	if _, _, err := c.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if mints.Load() != 1 {
		t.Errorf("a fresh token was re-minted after an endpoint 401 (mints %d)", mints.Load())
	}
}

func TestTokenFileIgnoresEnvironmentModeAndWorkspace(t *testing.T) {
	clearCredentialEnv(t)
	t.Setenv("ARUBA_CENTRAL_WORKSPACE_ID", "ws-env")
	t.Setenv("ARUBA_CENTRAL_AUTH_MODE", "glp")
	path := writeTokenFile(t, `{"client_id":"test","client_secret":"secret"}`, 0o600)
	o, err := parseOptions([]string{"--token-file", path})
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := resolveAuth(o, discardLogger(), noPrompt, noPrompt)
	if err != nil || s.Mode != authModeCentral || s.WorkspaceID != "" {
		t.Fatalf("environment leaked into token-file credentials: %+v, %v", s, err)
	}
	o, _ = parseOptions([]string{"--token-file", path, "--workspace-id", "ws-flag"})
	if s, _, _ := resolveAuth(o, discardLogger(), noPrompt, noPrompt); s.Mode != authModeGLP || s.WorkspaceID != "ws-flag" {
		t.Errorf("explicit flag ignored: %+v", s)
	}
}

func TestInvalidFlagValuesAreUsageErrors(t *testing.T) {
	clearCredentialEnv(t)
	path := writeTokenFile(t, `{"client_id":"test","client_secret":"secret"}`, 0o600)
	for _, args := range [][]string{
		{"--token-file", path, "--purpose", "bogus"},
		{"--token-file", path, "--cluster", "xx"},
		{"--token-file", path, "--base-url", "http://api.example.com"},
		{"--token-file", path, "--source-id", "Bad/ID", "--cluster", "eu"},
		{"--token-file", path, "--auth-mode", "classic", "--cluster", "eu"},
	} {
		_, _, err := ParseFlags(context.Background(), args, discardLogger())
		if !IsUsageError(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}
