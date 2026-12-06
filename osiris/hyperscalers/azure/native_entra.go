// native_entra.go - Microsoft Entra ID token acquisition for the OSIRIS
// JSON Microsoft Azure producer native (Azure SDK for Go) path.
//
// The credentials here implement azcore.TokenCredential with the Go
// standard library only, so the producer depends on no authentication
// library beyond azcore itself. Each credential implements exactly one
// OAuth 2.0 flow of the Microsoft identity platform v2.0 endpoint:
//
//   - client credentials with a client secret
//   - client credentials with a certificate (PS256 client assertion)
//   - client credentials with a federated token file (workload
//     identity)
//   - managed identity through the instance metadata service or the
//     App Service identity endpoint
//   - device authorization grant, with refresh tokens kept in memory
//
// Tokens are cached in memory per scope set and renewed five minutes
// before expiry. Nothing is written to disk. Error messages carry the
// identity platform error code and description, never a secret or a
// token.

package azure

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

// entraAuthorityHost is the Microsoft identity platform host of the
// Azure public cloud.
const entraAuthorityHost = "https://login.microsoftonline.com"

// imdsTokenEndpoint is the instance metadata service token endpoint.
// The address is the fixed link-local address Azure documents for
// the instance metadata service: it is not routable, answers only
// inside the Azure host and the managed identity flow requires the
// "Metadata: true" header that a browser cannot send. It is used only
// when managed identity is selected and no App Service identity
// endpoint is set.
const imdsTokenEndpoint = "http://169.254.169.254/metadata/identity/oauth2/token"

// tokenRenewBefore renews a cached token this long before it expires.
const tokenRenewBefore = 5 * time.Minute

// tokenHTTPTimeout bounds one identity platform request.
const tokenHTTPTimeout = 30 * time.Second

// AuthError is a failure to obtain a Microsoft Entra ID token, as
// opposed to an Azure Resource Manager authorization failure.
type AuthError struct {
	Method      string // authentication method name
	Code        string // identity platform error code, if any
	Description string // identity platform error description, if any
	Err         error  // transport or local failure, if any
}

func (e *AuthError) Error() string {
	var b strings.Builder
	b.WriteString("Microsoft Entra ID authentication (" + e.Method + ") failed")
	if e.Code != "" {
		b.WriteString(": " + e.Code)
	}
	if e.Description != "" {
		// The first line holds the message; later lines are trace and
		// correlation IDs.
		d, _, _ := strings.Cut(e.Description, "\r\n")
		b.WriteString(": " + strings.TrimSpace(d))
	}
	if e.Err != nil {
		b.WriteString(": " + e.Err.Error())
	}
	return b.String()
}

func (e *AuthError) Unwrap() error { return e.Err }

// tokenResponse is an identity platform or managed identity token
// response.
type tokenResponse struct {
	AccessToken  string          `json:"access_token"`
	RefreshToken string          `json:"refresh_token"`
	ExpiresIn    json.RawMessage `json:"expires_in"` // number or string
	ExpiresOn    json.RawMessage `json:"expires_on"` // managed identity: string seconds
	Error        string          `json:"error"`
	Description  string          `json:"error_description"`
}

func rawSeconds(r json.RawMessage) (int64, bool) {
	s := strings.Trim(string(r), `"`)
	if s == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// expiry returns the absolute expiry of r, received at now.
func (r tokenResponse) expiry(now time.Time) time.Time {
	if on, ok := rawSeconds(r.ExpiresOn); ok {
		return time.Unix(on, 0)
	}
	if in, ok := rawSeconds(r.ExpiresIn); ok {
		return now.Add(time.Duration(in) * time.Second)
	}
	return now.Add(time.Hour)
}

// tokenCache keeps one token per tenant and scope set, the tenant is
// "" for the credential's own tenant.
type tokenCache struct {
	mu     sync.Mutex
	tokens map[string]azcore.AccessToken
	now    func() time.Time
}

func scopeKey(scopes []string) string {
	s := append([]string(nil), scopes...)
	sort.Strings(s)
	return strings.Join(s, " ")
}

// get returns a cached token for tenant and scopes or calls fetch for
// a new one. Concurrent callers wait for one fetch.
func (c *tokenCache) get(tenant string, scopes []string, fetch func() (azcore.AccessToken, error)) (azcore.AccessToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokens == nil {
		c.tokens = map[string]azcore.AccessToken{}
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	key := strings.ToLower(tenant) + "|" + scopeKey(scopes)
	if t, ok := c.tokens[key]; ok && now().Add(tokenRenewBefore).Before(t.ExpiresOn) {
		return t, nil
	}
	t, err := fetch()
	if err != nil {
		return azcore.AccessToken{}, err
	}
	c.tokens[key] = t
	return t, nil
}

// entraClient posts to the identity platform of one tenant.
type entraClient struct {
	method    string
	authority string // e.g. https://login.microsoftonline.com
	tenant    string
	http      *http.Client
}

func newEntraClient(method, tenant string) entraClient {
	return entraClient{method: method, authority: entraAuthorityHost, tenant: tenant,
		http: &http.Client{Timeout: tokenHTTPTimeout}}
}

func (e entraClient) endpoint(name string) string {
	return strings.TrimRight(e.authority, "/") + "/" + url.PathEscape(e.tenant) + "/oauth2/v2.0/" + name
}

// post sends form to the named endpoint and decodes the response. A
// response with an error code is returned as *AuthError with the code
// so callers can act on pending device code polls.
func (e entraClient) post(ctx context.Context, name string, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint(name), strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, &AuthError{Method: e.method, Err: err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return e.send(req)
}

func (e entraClient) send(req *http.Request) (tokenResponse, error) {
	resp, err := e.http.Do(req)
	if err != nil {
		return tokenResponse{}, &AuthError{Method: e.method, Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, &AuthError{Method: e.method, Err: err}
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return tokenResponse{}, &AuthError{Method: e.method, Err: fmt.Errorf("HTTP %d: undecodable token response", resp.StatusCode)}
	}
	if tr.Error != "" || resp.StatusCode != http.StatusOK || tr.AccessToken == "" {
		code := tr.Error
		if code == "" {
			code = "HTTP " + strconv.Itoa(resp.StatusCode)
		}
		return tokenResponse{}, &AuthError{Method: e.method, Code: code, Description: tr.Description}
	}
	return tr, nil
}

// otherTenant returns the tenant a token request names when it differs
// from home, else "" (the credential's own tenant).
func otherTenant(requested, home string) string {
	requested = strings.TrimSpace(requested)
	if requested == "" || strings.EqualFold(requested, home) {
		return ""
	}
	return requested
}

func accessToken(tr tokenResponse, now time.Time) azcore.AccessToken {
	exp := tr.expiry(now)
	return azcore.AccessToken{Token: tr.AccessToken, ExpiresOn: exp, RefreshOn: exp.Add(-tokenRenewBefore)}
}

// armTokenScope is the scope the ARM pipeline requests (public cloud).
var armTokenScope = cloud.AzurePublic.Services[cloud.ResourceManager].Audience + "/.default"

// tokenIdentity returns, for display only, the principal and tenant
// an access token was issued to: the user name for a user, the
// application ID for a service principal or managed identity. The
// token is not validated it is the one Entra ID just returned.
func tokenIdentity(token string) (who, tenant string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return "", ""
	}
	var c struct {
		UPN               string `json:"upn"`
		UniqueName        string `json:"unique_name"`
		PreferredUsername string `json:"preferred_username"`
		AppID             string `json:"appid"`
		TenantID          string `json:"tid"`
	}
	if json.Unmarshal(payload, &c) != nil {
		return "", ""
	}
	for _, v := range []string{c.UPN, c.PreferredUsername, c.UniqueName} {
		if v != "" {
			return v, c.TenantID
		}
	}
	if c.AppID != "" {
		return "application " + c.AppID, c.TenantID
	}
	return "", c.TenantID
}

// signedInAs describes the principal cred signs in as, or "" when no
// token can be obtained (the first ARM call then reports the error).
func signedInAs(ctx context.Context, cred azcore.TokenCredential) string {
	tok, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{armTokenScope}})
	if err != nil {
		return ""
	}
	who, tenant := tokenIdentity(tok.Token)
	if who == "" {
		return ""
	}
	if tenant != "" {
		who += " (tenant " + tenant + ")"
	}
	return who
}

// clientCredential implements the client credentials grant with a
// secret, a certificate assertion or a federated assertion.
type clientCredential struct {
	entra    entraClient
	clientID string
	cache    tokenCache
	// authenticate adds the client authentication fields to form.
	authenticate func(form url.Values) error
}

// GetToken implements azcore.TokenCredential.
// A request for another tenant (opts.TenantID) uses that tenant token
// endpoint, which succeeds only where the application is registered.
func (c *clientCredential) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	tenant := otherTenant(opts.TenantID, c.entra.tenant)
	entra := c.entra
	if tenant != "" {
		entra.tenant = tenant
	}
	return c.cache.get(tenant, opts.Scopes, func() (azcore.AccessToken, error) {
		form := url.Values{
			"grant_type": {"client_credentials"},
			"client_id":  {c.clientID},
			"scope":      {strings.Join(opts.Scopes, " ")},
		}
		if err := c.authenticate(form); err != nil {
			return azcore.AccessToken{}, &AuthError{Method: c.entra.method, Err: err}
		}
		now := time.Now()
		tr, err := entra.post(ctx, "token", form)
		if err != nil {
			return azcore.AccessToken{}, err
		}
		return accessToken(tr, now), nil
	})
}

func newClientSecretCredential(tenant, clientID, secret string) *clientCredential {
	return &clientCredential{
		entra:    newEntraClient(authClientSecret, tenant),
		clientID: clientID,
		authenticate: func(form url.Values) error {
			form.Set("client_secret", secret)
			return nil
		},
	}
}

const jwtBearerAssertion = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

func newWorkloadIdentityCredential(tenant, clientID, tokenFile string) *clientCredential {
	return &clientCredential{
		entra:    newEntraClient(authWorkloadIdentity, tenant),
		clientID: clientID,
		authenticate: func(form url.Values) error {
			// The federated token rotates; read it for every request.
			b, err := os.ReadFile(tokenFile)
			if err != nil {
				return fmt.Errorf("reading federated token file: %w", err)
			}
			form.Set("client_assertion_type", jwtBearerAssertion)
			form.Set("client_assertion", strings.TrimSpace(string(b)))
			return nil
		},
	}
}

// newClientCertificateCredential signs a PS256 client assertion with
// the RSA key of a PEM file holding the certificate and its key.
func newClientCertificateCredential(tenant, clientID string, pemData []byte) (*clientCredential, error) {
	cert, key, err := parseCertificatePEM(pemData)
	if err != nil {
		return nil, err
	}
	c := &clientCredential{entra: newEntraClient(authClientCertificate, tenant), clientID: clientID}
	c.authenticate = func(form url.Values) error {
		assertion, err := clientAssertion(cert, key, clientID, c.entra.endpoint("token"), time.Now())
		if err != nil {
			return err
		}
		form.Set("client_assertion_type", jwtBearerAssertion)
		form.Set("client_assertion", assertion)
		return nil
	}
	return c, nil
}

// parseCertificatePEM returns the first certificate whose public key
// matches the RSA private key in pemData.
func parseCertificatePEM(pemData []byte) (*x509.Certificate, *rsa.PrivateKey, error) {
	var certs []*x509.Certificate
	var key *rsa.PrivateKey
	for rest := pemData; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parsing certificate: %w", err)
			}
			certs = append(certs, c)
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parsing private key: %w", err)
			}
			key = k
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parsing private key: %w", err)
			}
			rk, ok := k.(*rsa.PrivateKey)
			if !ok {
				return nil, nil, errors.New("client certificate key must be RSA")
			}
			key = rk
		case "ENCRYPTED PRIVATE KEY":
			return nil, nil, errors.New("encrypted PEM private keys are not supported; provide an unencrypted PEM with restricted file permissions")
		}
	}
	if key == nil {
		return nil, nil, errors.New("no RSA private key in client certificate PEM")
	}
	for _, c := range certs {
		if pub, ok := c.PublicKey.(*rsa.PublicKey); ok && pub.Equal(&key.PublicKey) {
			return c, key, nil
		}
	}
	return nil, nil, errors.New("no certificate in the PEM matches its private key")
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// clientAssertion returns a signed JWT client assertion for the token
// endpoint aud, valid for ten minutes from now, in the format the
// Microsoft identity platform documents for certificate credentials:
// PS256 (RSASSA-PSS with SHA-256, salt length equal to the hash
// length) and the certificate identified by its SHA-256 thumbprint
// (x5t#S256).
func clientAssertion(cert *x509.Certificate, key *rsa.PrivateKey, clientID, aud string, now time.Time) (string, error) {
	thumbprint := sha256.Sum256(cert.Raw)
	header, err := json.Marshal(map[string]string{
		"alg":      "PS256",
		"typ":      "JWT",
		"x5t#S256": b64url(thumbprint[:]),
	})
	if err != nil {
		return "", err
	}
	jti := make([]byte, 16)
	if _, err := rand.Read(jti); err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"aud": aud,
		"iss": clientID,
		"sub": clientID,
		"jti": hex.EncodeToString(jti),
		"nbf": now.Unix(),
		"iat": now.Unix(),
		"exp": now.Add(10 * time.Minute).Unix(),
	})
	if err != nil {
		return "", err
	}
	signing := b64url(header) + "." + b64url(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPSS(rand.Reader, key, crypto.SHA256, digest[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
	if err != nil {
		return "", fmt.Errorf("signing client assertion: %w", err)
	}
	return signing + "." + b64url(sig), nil
}

// managedIdentityCredential obtains tokens from the App Service
// identity endpoint when its environment is present, otherwise from
// the instance metadata service.
type managedIdentityCredential struct {
	clientID string // user-assigned identity client ID, optional
	endpoint string
	header   string // App Service identity header; "" for IMDS
	http     *http.Client
	cache    tokenCache
}

func newManagedIdentityCredential(clientID string) *managedIdentityCredential {
	m := &managedIdentityCredential{clientID: clientID, endpoint: imdsTokenEndpoint,
		http: &http.Client{Timeout: tokenHTTPTimeout}}
	if ep, h := envLookup("IDENTITY_ENDPOINT"), envLookup("IDENTITY_HEADER"); ep != "" && h != "" {
		m.endpoint, m.header = ep, h
	}
	return m
}

// GetToken implements azcore.TokenCredential.
func (m *managedIdentityCredential) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if len(opts.Scopes) != 1 {
		return azcore.AccessToken{}, &AuthError{Method: authManagedIdentity, Err: errors.New("managed identity takes exactly one scope")}
	}
	if strings.TrimSpace(opts.TenantID) != "" {
		return azcore.AccessToken{}, &AuthError{Method: authManagedIdentity, Err: errors.New("managed identity has tokens for its own tenant only")}
	}
	return m.cache.get("", opts.Scopes, func() (azcore.AccessToken, error) {
		q := url.Values{"resource": {strings.TrimSuffix(opts.Scopes[0], "/.default")}}
		if m.header != "" {
			q.Set("api-version", "2019-08-01")
		} else {
			q.Set("api-version", "2018-02-01")
		}
		if m.clientID != "" {
			q.Set("client_id", m.clientID)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.endpoint+"?"+q.Encode(), nil)
		if err != nil {
			return azcore.AccessToken{}, &AuthError{Method: authManagedIdentity, Err: err}
		}
		if m.header != "" {
			req.Header.Set("X-IDENTITY-HEADER", m.header)
		} else {
			req.Header.Set("Metadata", "true")
		}
		now := time.Now()
		tr, err := entraClient{method: authManagedIdentity, http: m.http}.send(req)
		if err != nil {
			return azcore.AccessToken{}, err
		}
		return accessToken(tr, now), nil
	})
}

// interactiveFlow signs a user in for scope and returns the token
// response (with a refresh token).
type interactiveFlow func(ctx context.Context, entra entraClient, clientID, scope string) (tokenResponse, error)

// interactiveCredential implements user sign-in with a browser or a
// device code. After the first sign-in every token, for any scope,
// comes from the refresh token, which is kept in memory and when
// store is set, in the sign-in file so later runs do not prompt.
type interactiveCredential struct {
	entra    entraClient
	clientID string
	flow     interactiveFlow
	store    *signInStore // nil = memory only
	// canPrompt reports whether a sign-in may be started; when it
	// returns false and no refresh token works, GetToken fails with
	// a "run login" error instead of waiting for a user.
	canPrompt func() bool
	cache     tokenCache

	mu      sync.Mutex
	refresh string
	loaded  bool
}

func newInteractiveCredential(method, tenant, clientID string, flow interactiveFlow, store *signInStore, canPrompt func() bool) *interactiveCredential {
	if clientID == "" {
		clientID = azureCLIClientID
	}
	if store != nil && tenant == "" {
		if s, err := store.load(); err == nil && s.ClientID == clientID {
			tenant = s.Tenant
		}
	}
	if tenant == "" {
		tenant = "organizations"
	}
	return &interactiveCredential{entra: newEntraClient(method, tenant), clientID: clientID, flow: flow,
		store: store, canPrompt: canPrompt}
}

// GetToken implements azcore.TokenCredential. A request for another
// tenant the user belongs to (opts.TenantID) redeems the saved refresh
// token at that tenant and never prompts: a tenant that needs its own
// interactive sign-in (for example multifactor authentication) fails.
func (c *interactiveCredential) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if tenant := otherTenant(opts.TenantID, c.entra.tenant); tenant != "" {
		return c.cache.get(tenant, opts.Scopes, func() (azcore.AccessToken, error) {
			return c.tenantToken(ctx, tenant, opts.Scopes)
		})
	}
	return c.cache.get("", opts.Scopes, func() (azcore.AccessToken, error) {
		scope := strings.Join(append(append([]string(nil), opts.Scopes...), "offline_access"), " ")
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.loaded && c.store != nil {
			c.loaded = true
			if s, err := c.store.load(); err == nil && s.ClientID == c.clientID {
				c.refresh = s.RefreshToken
			}
		}
		if c.refresh != "" {
			now := time.Now()
			tr, err := c.entra.post(ctx, "token", url.Values{
				"grant_type": {"refresh_token"}, "client_id": {c.clientID},
				"refresh_token": {c.refresh}, "scope": {scope},
			})
			if err == nil {
				c.keep(tr)
				return accessToken(tr, now), nil
			}
			c.refresh = "" // expired or revoked: sign in again
		}
		if c.canPrompt != nil && !c.canPrompt() {
			return azcore.AccessToken{}, &AuthError{Method: c.entra.method, Code: "not_signed_in",
				Description: "no valid sign-in please run: osirisjson-producer azure login"}
		}
		now := time.Now()
		tr, err := c.flow(ctx, c.entra, c.clientID, scope)
		if err != nil {
			return azcore.AccessToken{}, err
		}
		c.keep(tr)
		return accessToken(tr, now), nil
	})
}

// tenantToken redeems the refresh token for scopes in tenant.
func (c *interactiveCredential) tenantToken(ctx context.Context, tenant string, scopes []string) (azcore.AccessToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded && c.store != nil {
		c.loaded = true
		if s, err := c.store.load(); err == nil && s.ClientID == c.clientID {
			c.refresh = s.RefreshToken
		}
	}
	if c.refresh == "" {
		return azcore.AccessToken{}, &AuthError{Method: c.entra.method, Code: "not_signed_in",
			Description: "no valid sign-in please run: osirisjson-producer azure login"}
	}
	entra := c.entra
	entra.tenant = tenant
	now := time.Now()
	tr, err := entra.post(ctx, "token", url.Values{
		"grant_type": {"refresh_token"}, "client_id": {c.clientID},
		"refresh_token": {c.refresh}, "scope": {strings.Join(append(append([]string(nil), scopes...), "offline_access"), " ")},
	})
	if err != nil {
		return azcore.AccessToken{}, err
	}
	c.keep(tr)
	return accessToken(tr, now), nil
}

// keep records a rotated refresh token in memory and in the store.
func (c *interactiveCredential) keep(tr tokenResponse) {
	if tr.RefreshToken == "" {
		return
	}
	c.refresh = tr.RefreshToken
	if c.store != nil {
		_ = c.store.save(signIn{Tenant: c.entra.tenant, ClientID: c.clientID, RefreshToken: tr.RefreshToken})
	}
}

type deviceCodeResponse struct {
	DeviceCode string          `json:"device_code"`
	Message    string          `json:"message"`
	Interval   json.RawMessage `json:"interval"`
	ExpiresIn  json.RawMessage `json:"expires_in"`
}

// deviceCodeFlow returns the device authorization grant flow. prompt
// shows the sign-in instructions; minInterval is the smallest poll
// interval.
func deviceCodeFlow(prompt func(string), minInterval time.Duration) interactiveFlow {
	return func(ctx context.Context, entra entraClient, clientID, scope string) (tokenResponse, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, entra.endpoint("devicecode"),
			strings.NewReader(url.Values{"client_id": {clientID}, "scope": {scope}}.Encode()))
		if err != nil {
			return tokenResponse{}, &AuthError{Method: entra.method, Err: err}
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := entra.http.Do(req)
		if err != nil {
			return tokenResponse{}, &AuthError{Method: entra.method, Err: err}
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err != nil {
			return tokenResponse{}, &AuthError{Method: entra.method, Err: err}
		}
		var dc deviceCodeResponse
		if json.Unmarshal(body, &dc) != nil || dc.DeviceCode == "" {
			var tr tokenResponse
			_ = json.Unmarshal(body, &tr)
			return tokenResponse{}, &AuthError{Method: entra.method, Code: tr.Error, Description: tr.Description,
				Err: fmt.Errorf("HTTP %d: no device code", resp.StatusCode)}
		}
		prompt(dc.Message)

		interval := minInterval
		if s, ok := rawSeconds(dc.Interval); ok && time.Duration(s)*time.Second > interval {
			interval = time.Duration(s) * time.Second
		}
		deadline := time.Now().Add(15 * time.Minute)
		if s, ok := rawSeconds(dc.ExpiresIn); ok {
			deadline = time.Now().Add(time.Duration(s) * time.Second)
		}
		for {
			select {
			case <-ctx.Done():
				return tokenResponse{}, &AuthError{Method: entra.method, Err: ctx.Err()}
			case <-time.After(interval):
			}
			tr, err := entra.post(ctx, "token", url.Values{
				"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
				"client_id":   {clientID},
				"device_code": {dc.DeviceCode},
			})
			if err == nil {
				return tr, nil
			}
			var ae *AuthError
			if !errors.As(err, &ae) {
				return tokenResponse{}, err
			}
			switch ae.Code {
			case "authorization_pending":
			case "slow_down":
				interval += 5 * time.Second
			default:
				return tokenResponse{}, err
			}
			if time.Now().After(deadline) {
				return tokenResponse{}, &AuthError{Method: entra.method, Code: "expired_token"}
			}
		}
	}
}
