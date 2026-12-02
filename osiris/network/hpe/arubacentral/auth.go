// auth.go - Authentication modes for the HPE Aruba Networking Central
// OSIRIS JSON producer.
//
// The producer talks to the New Central API only. HPE documents three
// ways to hold a New Central bearer token and each is selected
// explicitly (--auth-mode, ARUBA_CENTRAL_AUTH_MODE or the token file's
// auth_mode) or inferred only when the supplied fields leave no doubt:
//
//   - central: a Central-scoped personal API client. The token is
//     minted with grant_type=client_credentials at the HPE SSO token
//     endpoint and is valid for about two hours;
//   - glp: a GreenLake platform (workspace-scoped) personal API client.
//     The token is minted the same way at the workspace token endpoint
//     .../oauth2/{workspace-id}/token and is valid for about fifteen
//     minutes;
//   - token: a bearer token supplied as is. It is never renewed; a
//     request it is rejected for fails on its own.
//
// Classic Central API Gateway access/refresh token pairs are not
// compatible with New Central and are rejected with guidance instead
// of being exchanged.
//
// A minted token is renewed shortly before its reported expiry and
// at most once per token generation after a 401 (Invalidate), with
// renewal serialized so concurrent requests share one new token.
// Tokens live in memory only: the producer never writes credentials
// or tokens back to disk.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// HPE Aruba Central Authentication modes.
const (
	authModeCentral = "central"
	authModeGLP     = "glp"
	authModeToken   = "token"
)

const (
	// centralTokenURL is the HPE SSO token endpoint for Central scoped
	// personal API clients.
	centralTokenURL = "https://sso.common.cloud.hpe.com/as/token.oauth2"

	// glpTokenURLFormat is the workspace token endpoint for GreenLake
	// platform personal API client %s is the path-escaped workspace ID.
	glpTokenURLFormat = "https://global.api.greenlake.hpe.com/authorization/v2/oauth2/%s/token"

	// tokenRenewSkew renews a minted token this long before its
	// reported expiry.
	tokenRenewSkew = 60 * time.Second

	// maxTokenResponseBytes bounds a token endpoint response.
	maxTokenResponseBytes = 64 << 10
)

// tokenSource provides the bearer token of the run. Token returns the
// current token and its generation; Invalidate(gen) marks that
// generation rejected so the next Token call renews it (or fails for a
// token that cannot be renewed). Implementations are safe for
// concurrent use.
type tokenSource interface {
	Token(ctx context.Context) (token string, gen uint64, err error)
	Invalidate(gen uint64)
	Mode() string
}

// staticToken is the "token" mode: a supplied bearer token. It cannot
// be renewed: a 401 fails that request only (the token may lack the
// scope of one endpoint while serving the others).
type staticToken struct {
	token string
}

func newStaticToken(token string) *staticToken { return &staticToken{token: token} }

func (s *staticToken) Mode() string { return authModeToken }

func (s *staticToken) Token(context.Context) (string, uint64, error) { return s.token, 0, nil }

func (s *staticToken) Invalidate(uint64) {}

// clientCredentials mints and renews tokens with the OAuth2
// client_credentials grant ("central" and "glp" modes).
type clientCredentials struct {
	mode         string
	tokenURL     string
	clientID     string
	clientSecret string
	httpClient   *http.Client
	now          func() time.Time

	mu      sync.Mutex
	token   string
	expiry  time.Time // zero when the endpoint reported no lifetime
	minted  time.Time
	gen     uint64
	invalid bool
}

func newClientCredentials(mode, tokenURL, clientID, clientSecret string) *clientCredentials {
	return &clientCredentials{
		mode:         mode,
		tokenURL:     tokenURL,
		clientID:     clientID,
		clientSecret: clientSecret,
		httpClient:   newHTTPClient(),
		now:          time.Now,
	}
}

func (c *clientCredentials) Mode() string { return c.mode }

// Token returns the current token, minting one when there is none,
// when it is about to expire or after it was invalidated. The lock is
// held while minting so concurrent callers wait for one renewal.
func (c *clientCredentials) Token(ctx context.Context) (string, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && !c.invalid && (c.expiry.IsZero() || c.now().Add(tokenRenewSkew).Before(c.expiry)) {
		return c.token, c.gen, nil
	}
	token, lifetime, err := mintClientCredentials(ctx, c.httpClient, c.tokenURL, c.clientID, c.clientSecret)
	if err != nil {
		return "", 0, err
	}
	c.token = token
	c.invalid = false
	c.minted = c.now()
	c.gen++
	c.expiry = time.Time{}
	if lifetime > 0 {
		c.expiry = c.now().Add(lifetime)
	}
	return c.token, c.gen, nil
}

// minRemintAge is the youngest token a 401 may invalidate: a token
// minted moments ago that is rejected points at the endpoint (scope or
// role), not at an expired token, so it is not re-minted for every such
// request.
const minRemintAge = 30 * time.Second

// Invalidate marks generation gen rejected. A stale generation (a
// request that raced with a renewal) is ignored, so many concurrent
// 401s trigger only one renewal and so is a token younger than
// minRemintAge.
func (c *clientCredentials) Invalidate(gen uint64) {
	c.mu.Lock()
	if gen == c.gen && c.now().Sub(c.minted) >= minRemintAge {
		c.invalid = true
	}
	c.mu.Unlock()
}

// tokenResponse is the OAuth2 token endpoint response.
type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

// mintClientCredentials exchanges a client ID and secret for an access
// token. The secret travels only in the form body of a POST to the
// fixed token URL; redirects are not followed and the response body is
// never quoted in errors.
func mintClientCredentials(ctx context.Context, httpClient *http.Client, tokenURL, clientID, clientSecret string) (string, time.Duration, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("building token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		return "", 0, fmt.Errorf("token request failed: %s", safeTransportError(err))
	}
	defer resp.Body.Close()
	body, err := readBounded(resp.Body, maxTokenResponseBytes)
	if err != nil {
		return "", 0, fmt.Errorf("reading token response failed")
	}
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", 0, fmt.Errorf("token endpoint answered with a redirect (HTTP %d), which is not followed", resp.StatusCode)
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized:
		return "", 0, fmt.Errorf("token endpoint rejected the client credentials (HTTP %d); check client_id, client_secret and --auth-mode", resp.StatusCode)
	default:
		return "", 0, fmt.Errorf("token endpoint failed (HTTP %d)", resp.StatusCode)
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", 0, fmt.Errorf("parsing token response failed")
	}
	if tok.AccessToken == "" {
		return "", 0, fmt.Errorf("token response did not contain an access_token")
	}
	if tok.TokenType != "" && !strings.EqualFold(tok.TokenType, "bearer") {
		return "", 0, fmt.Errorf("token response has unsupported token_type %q", tok.TokenType)
	}
	var lifetime time.Duration
	if tok.ExpiresIn > 0 {
		lifetime = time.Duration(tok.ExpiresIn) * time.Second
	}
	return tok.AccessToken, lifetime, nil
}

// safeTransportError describes a transport failure without the request
// URL, which url.Error would otherwise embed.
func safeTransportError(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		if uerr.Timeout() {
			return "timeout"
		}
		return uerr.Err.Error()
	}
	return err.Error()
}

// authSettings is the resolved authentication input of a run.
type authSettings struct {
	Mode         string
	ClientID     string
	ClientSecret string
	AccessToken  string
	WorkspaceID  string

	// TokenURL overrides the mode's token endpoint (tests only).
	TokenURL string
}

// newTokenSource builds the token source for settings, validating
// that the mode's required fields are present.
func newTokenSource(s authSettings) (tokenSource, error) {
	switch s.Mode {
	case authModeToken:
		if s.AccessToken == "" {
			return nil, fmt.Errorf("--auth-mode token requires an access token")
		}
		return newStaticToken(s.AccessToken), nil
	case authModeCentral:
		if s.ClientID == "" || s.ClientSecret == "" {
			return nil, fmt.Errorf("--auth-mode central requires client_id and client_secret")
		}
		u := s.TokenURL
		if u == "" {
			u = centralTokenURL
		}
		return newClientCredentials(authModeCentral, u, s.ClientID, s.ClientSecret), nil
	case authModeGLP:
		if s.ClientID == "" || s.ClientSecret == "" || s.WorkspaceID == "" {
			return nil, fmt.Errorf("--auth-mode glp requires client_id, client_secret and workspace_id")
		}
		u := s.TokenURL
		if u == "" {
			u = fmt.Sprintf(glpTokenURLFormat, url.PathEscape(s.WorkspaceID))
		}
		return newClientCredentials(authModeGLP, u, s.ClientID, s.ClientSecret), nil
	case "":
		return nil, fmt.Errorf("no authentication mode resolved")
	default:
		return nil, fmt.Errorf("unknown --auth-mode %q: must be central, glp or token", s.Mode)
	}
}
