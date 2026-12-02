// transport.go - HTTP request execution for the HPE Aruba Networking
// Central OSIRIS JSON producer.
//
// Every API call goes through Client.get, which owns the request
// policy for the whole run:
//
//   - pacing: one rateLimiter shared by every request of the run keeps
//     the producer at 8 requests/second, below the documented New
//     Central account limit of 10 requests/second across all tokens;
//   - authentication: the bearer token comes from the run's single
//     tokenSource (auth.go); a 401 triggers one renewal of that token
//     generation and one retry, a second 401 is terminal;
//   - retries: only idempotent GETs are retried, only on 429, 5xx and
//     network errors, with bounded exponential backoff plus jitter and
//     Retry-After (seconds or HTTP date) honored up to a cap; a 403 is
//     a permission outcome and is never retried;
//   - bounds: every request carries the collection context, response
//     bodies are read through a size limit and redirects are never
//     followed so a bearer token cannot be replayed to another origin;
//   - diagnostics: errors carry the endpoint path template, the HTTP
//     status and a classified kind, never the response body, which may
//     contain sensitive vendor content.
//
// Pagination (listCursor/listOffset) follows each endpoint's
// documented completion signal: a cursor endpoint continues while
// "next" is present regardless of page size and fails on a repeated
// cursor; an offset endpoint stops on a short page or when the
// reported total is reached and fails when a page repeats.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// minRequestInterval paces requests to 8 per second, a safety
	// margin below the account-wide 10 requests/second documented for
	// New Central (shared by every token of the account, other tools
	// using the same account are outside this process's control).
	minRequestInterval = 125 * time.Millisecond

	// requestTimeout bounds one HTTP exchange.
	requestTimeout = 30 * time.Second

	// maxResponseBytes bounds one API response body. A larger body is
	// reported as an error, never silently truncated.
	maxResponseBytes = 64 << 20

	// maxAttempts is the number of tries of one GET on retryable
	// failures (429, 5xx, network errors).
	maxAttempts = 4

	// retryBaseDelay and retryMaxDelay bound exponential backoff.
	retryBaseDelay = 1 * time.Second
	retryMaxDelay  = 30 * time.Second

	// maxRetryAfter is the longest Retry-After this producer waits
	// for, a longer requested delay ends the call as rate limited.
	maxRetryAfter = 60 * time.Second

	// maxPages bounds one paginated collection.
	maxPages = 10000

	// pageLimit is the default page size of network-monitoring/v1
	// list endpoints (documented maximum 1000).
	pageLimit = 1000

	// configPageLimit is the page size of network-config/v1 endpoints
	// (sites, device groups), documented maximum 100.
	configPageLimit = 100

	// gatewayVLANPageLimit is the documented maximum page size of
	// /gateways/{serial}/vlans.
	gatewayVLANPageLimit = 100
)

// errKind classifies a failed API call for outcome accounting.
type errKind string

const (
	kindUnauthorized errKind = "rejected_after_renewal"
	kindForbidden    errKind = "forbidden"
	kindNotFound     errKind = "not_found"
	kindRateLimited  errKind = "rate_limited"
	kindServer       errKind = "server_error"
	kindClient       errKind = "client_error"
	kindNetwork      errKind = "network_error"
	kindRedirect     errKind = "redirect"
	kindDecode       errKind = "decode_error"
	kindTooLarge     errKind = "response_too_large"
	kindPagination   errKind = "pagination_error"
	kindCanceled     errKind = "canceled"
	kindAuth         errKind = "token_unavailable"
)

// APIError is a failed API call. It carries the endpoint path
// template (never the expanded path with serials, never a query or
// body), the HTTP status when one was received and a classified kind.
type APIError struct {
	Method   string
	Endpoint string
	Status   int
	Kind     errKind
	Detail   string
	Err      error
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s failed: %s", e.Method, e.Endpoint, e.Kind)
	if e.Status != 0 {
		fmt.Fprintf(&b, " (HTTP %d)", e.Status)
	}
	if e.Detail != "" {
		b.WriteString(": " + e.Detail)
	}
	return b.String()
}

func (e *APIError) Unwrap() error { return e.Err }

// errorKind returns the classified kind of err, or kindNetwork for an
// unclassified error.
func errorKind(err error) errKind {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Kind
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return kindCanceled
	}
	return kindNetwork
}

// rateLimiter spaces requests at least interval apart. One instance is
// shared by every request of a run. Waiting honors the request
// context.
type rateLimiter struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
}

func newRateLimiter(interval time.Duration) *rateLimiter {
	return &rateLimiter{interval: interval, now: time.Now, sleep: sleepContext}
}

// wait reserves the next request slot and blocks until it is due.
func (l *rateLimiter) wait(ctx context.Context) error {
	l.mu.Lock()
	now := l.now()
	slot := l.next
	if slot.Before(now) {
		slot = now
	}
	l.next = slot.Add(l.interval)
	l.mu.Unlock()
	if d := slot.Sub(now); d > 0 {
		return l.sleep(ctx, d)
	}
	return ctx.Err()
}

// sleepContext sleeps for d or until ctx is done.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// noRedirect makes an http.Client return a redirect response instead
// of following it, so credentials are never replayed to another
// location.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// newHTTPClient returns the HTTP client used for every API and token
// request: bounded per exchange, never following redirects.
func newHTTPClient() *http.Client {
	return &http.Client{Timeout: requestTimeout, CheckRedirect: noRedirect}
}

// Client is the run's Aruba Central API client. One Client is shared by
// site enumeration and by the collection of every site, so the token,
// its renewal and the request pacing are owned once per run. A Client
// is safe for concurrent use.
type Client struct {
	baseURL    string
	httpClient *http.Client
	logger     *slog.Logger
	auth       tokenSource
	limiter    *rateLimiter

	// sleep and jitter are injectable so tests can observe backoff
	// without waiting.
	sleep  func(context.Context, time.Duration) error
	jitter func(time.Duration) time.Duration

	statsMu sync.Mutex
	stats   map[string]*endpointStats
}

// endpointStats counts requests per endpoint path template.
type endpointStats struct {
	Requests int
	Retries  int
}

// NewClient creates the run's client for baseURL authenticated by
// auth.
func NewClient(baseURL string, auth tokenSource, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: newHTTPClient(),
		logger:     logger,
		auth:       auth,
		limiter:    newRateLimiter(minRequestInterval),
		sleep:      sleepContext,
		jitter:     defaultJitter,
		stats:      map[string]*endpointStats{},
	}
}

// defaultJitter returns a random extra delay of up to a quarter of d.
func defaultJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)/4 + 1))
}

// requestStats returns a copy of the per-endpoint request counters.
func (c *Client) requestStats() map[string]endpointStats {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	out := make(map[string]endpointStats, len(c.stats))
	for k, v := range c.stats {
		out[k] = *v
	}
	return out
}

func (c *Client) count(tmpl string, retry bool) {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	s := c.stats[tmpl]
	if s == nil {
		s = &endpointStats{}
		c.stats[tmpl] = s
	}
	s.Requests++
	if retry {
		s.Retries++
	}
}

// expandPath fills each "{...}" placeholder of tmpl, in order, with the
// path-escaped value from args.
func expandPath(tmpl string, args ...string) string {
	var b strings.Builder
	rest := tmpl
	for _, a := range args {
		i := strings.IndexByte(rest, '{')
		j := strings.IndexByte(rest, '}')
		if i < 0 || j < i {
			break
		}
		b.WriteString(rest[:i])
		b.WriteString(url.PathEscape(a))
		rest = rest[j+1:]
	}
	b.WriteString(rest)
	return b.String()
}

// get performs one authenticated GET of the endpoint template tmpl
// (expanded with args) and returns the response body of a 200.
func (c *Client) get(ctx context.Context, tmpl string, args []string, query url.Values) ([]byte, error) {
	u := c.baseURL + expandPath(tmpl, args...)
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	renewed := false
	for attempt := 1; ; attempt++ {
		token, gen, err := c.auth.Token(ctx)
		if err != nil {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindAuth, Detail: "obtaining access token", Err: err}
		}
		if err := c.limiter.wait(ctx); err != nil {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindCanceled, Err: err}
		}
		c.count(tmpl, attempt > 1)
		body, resp, err := c.do(ctx, u, token)
		if err != nil {
			if ctx.Err() != nil {
				return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindCanceled, Err: ctx.Err()}
			}
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				apiErr.Endpoint = tmpl
				return nil, apiErr
			}
			if attempt < maxAttempts {
				if werr := c.backoff(ctx, attempt, 0); werr != nil {
					return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindCanceled, Err: werr}
				}
				continue
			}
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindNetwork, Detail: "request failed", Err: err}
		}

		status := resp.StatusCode
		switch {
		case status == http.StatusOK:
			return body, nil
		case status == http.StatusUnauthorized && !renewed:
			renewed = true
			c.auth.Invalidate(gen)
			c.logger.Info("access token rejected, renewing once", "endpoint", tmpl)
			continue
		case status == http.StatusUnauthorized:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kindUnauthorized, Detail: "token rejected after renewal"}
		case status == http.StatusForbidden:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kindForbidden}
		case status == http.StatusNotFound:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kindNotFound}
		case status >= 300 && status < 400:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kindRedirect, Detail: "redirects are not followed"}
		case status == http.StatusTooManyRequests || status >= 500:
			kind := kindServer
			if status == http.StatusTooManyRequests {
				kind = kindRateLimited
			}
			delay, ok := retryAfter(resp.Header.Get("Retry-After"), time.Now())
			if !ok {
				return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kind, Detail: "Retry-After beyond the retry budget"}
			}
			if attempt < maxAttempts {
				if werr := c.backoff(ctx, attempt, delay); werr != nil {
					return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindCanceled, Err: werr}
				}
				continue
			}
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kind, Detail: fmt.Sprintf("gave up after %d attempts", attempt)}
		default:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Status: status, Kind: kindClient}
		}
	}
}

// do sends one GET and reads its bounded body. A transport failure is
// returned as a plain error (retryable), an oversized body is an
// *APIError (not retryable).
func (c *Client) do(ctx context.Context, u, token string) ([]byte, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, &APIError{Method: http.MethodGet, Kind: kindClient, Detail: "building request"}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := readBounded(resp.Body, maxResponseBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			return nil, nil, &APIError{Method: http.MethodGet, Status: resp.StatusCode, Kind: kindTooLarge, Detail: fmt.Sprintf("body exceeds %d bytes", maxResponseBytes)}
		}
		return nil, nil, err
	}
	return body, resp, nil
}

var errBodyTooLarge = errors.New("response body too large")

// readBounded reads at most limit bytes from r and reports
// errBodyTooLarge when more are available.
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errBodyTooLarge
	}
	return body, nil
}

// backoff waits before retry attempt+1: the server-requested delay when
// given, otherwise exponential backoff, plus jitter, capped.
func (c *Client) backoff(ctx context.Context, attempt int, requested time.Duration) error {
	d := requested
	if d <= 0 {
		d = retryBaseDelay << (attempt - 1)
	}
	if d > retryMaxDelay && requested <= 0 {
		d = retryMaxDelay
	}
	d += c.jitter(d)
	c.logger.Info("retrying request", "attempt", attempt+1, "delay", d.Round(time.Millisecond).String())
	return c.sleep(ctx, d)
}

// retryAfter parses a Retry-After header (delay seconds or HTTP date).
// It returns 0, true when the header is absent or unparsable (use
// normal backoff) and false when the requested delay exceeds
// maxRetryAfter.
func retryAfter(h string, now time.Time) (time.Duration, bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0, true
	}
	var d time.Duration
	if secs, err := strconv.Atoi(h); err == nil {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(h); err == nil {
		d = t.Sub(now)
	} else {
		return 0, true
	}
	if d < 0 {
		d = 0
	}
	if d > maxRetryAfter {
		return 0, false
	}
	return d, true
}

// listEnvelope covers the list response shapes of the Aruba Central
// monitoring and configuration endpoints: a top-level "items" array or
// the same nested under "response", with optional count/total/next.
type listEnvelope struct {
	Total    *int             `json:"total"`
	Count    *int             `json:"count"`
	Next     *json.RawMessage `json:"next"`
	Items    json.RawMessage  `json:"items"`
	Response *struct {
		Items json.RawMessage `json:"items"`
		Count *int            `json:"count"`
		Total *int            `json:"total"`
	} `json:"response"`
}

// decodePage extracts the items, the continuation cursor and the
// reported total of one list page. A body that is a bare JSON array is
// a complete single page. An object without an items array is an
// unrecognized envelope unless it reports zero items.
func decodePage(body []byte) (items []json.RawMessage, next string, total int, err error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, "", -1, err
		}
		return items, "", -1, nil
	}
	var env listEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, "", -1, err
	}
	raw := env.Items
	total = -1
	if env.Total != nil {
		total = *env.Total
	}
	if len(raw) == 0 && env.Response != nil {
		raw = env.Response.Items
		if env.Response.Total != nil {
			total = *env.Response.Total
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		zero := (env.Count != nil && *env.Count == 0) || (env.Total != nil && *env.Total == 0) ||
			(env.Response != nil && ((env.Response.Count != nil && *env.Response.Count == 0) || (env.Response.Total != nil && *env.Response.Total == 0)))
		if !zero {
			return nil, "", -1, fmt.Errorf("unrecognized list envelope")
		}
		return nil, "", total, nil
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, "", -1, err
	}
	if env.Next != nil {
		next, err = cursorValue(*env.Next)
		if err != nil {
			return nil, "", -1, err
		}
	}
	return items, next, total, nil
}

// cursorValue normalizes a "next" cursor that may be a JSON string,
// number or null.
func cursorValue(raw json.RawMessage) (string, error) {
	s := strings.TrimSpace(string(raw))
	switch {
	case s == "" || s == "null":
		return "", nil
	case strings.HasPrefix(s, `"`):
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return "", err
		}
		return v, nil
	default:
		var n json.Number
		if err := json.Unmarshal(raw, &n); err != nil {
			return "", fmt.Errorf("malformed next cursor")
		}
		return n.String(), nil
	}
}

// listCursor collects every page of a cursor-paginated endpoint: it
// continues while the response carries a "next" cursor, whatever the
// page size and fails on a repeated cursor or past maxPages.
func (c *Client) listCursor(ctx context.Context, tmpl string, args []string, query url.Values, limit int) ([]json.RawMessage, error) {
	q := cloneQuery(query)
	q.Set("limit", strconv.Itoa(limit))
	seen := map[string]bool{}
	var all []json.RawMessage
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindPagination, Detail: "page limit exceeded"}
		}
		body, err := c.get(ctx, tmpl, args, q)
		if err != nil {
			return nil, err
		}
		items, next, _, err := decodePage(body)
		if err != nil {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: err.Error()}
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		if seen[next] {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindPagination, Detail: "repeated next cursor"}
		}
		seen[next] = true
		q.Set("next", next)
	}
}

// listOffset collects every page of an offset-paginated endpoint,
// advancing the offset by the items received (a server may cap the page
// below limit). With a reported total it continues until the total is
// reached and fails on an empty page before it; without one it stops on
// a short page. It fails when a page repeats the previous one or past
// maxPages.
func (c *Client) listOffset(ctx context.Context, tmpl string, args []string, query url.Values, limit int) ([]json.RawMessage, error) {
	q := cloneQuery(query)
	q.Set("limit", strconv.Itoa(limit))
	var all []json.RawMessage
	var prev [32]byte
	offset := 0
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindPagination, Detail: "page limit exceeded"}
		}
		q.Set("offset", strconv.Itoa(offset))
		body, err := c.get(ctx, tmpl, args, q)
		if err != nil {
			return nil, err
		}
		items, _, total, err := decodePage(body)
		if err != nil {
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: err.Error()}
		}
		if len(items) > 0 {
			sum := sha256.Sum256(bytes.Join(rawBytes(items), []byte{0}))
			if page > 1 && sum == prev {
				return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindPagination, Detail: "page repeated, offset ignored"}
			}
			prev = sum
		}
		all = append(all, items...)
		offset += len(items)
		switch {
		case total >= 0 && len(all) >= total:
			return all, nil
		case total >= 0 && len(items) == 0:
			return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindPagination, Detail: "empty page before the reported total"}
		case total < 0 && len(items) < limit:
			return all, nil
		}
	}
}

// getObject fetches a single-object endpoint and decodes it into out.
func (c *Client) getObject(ctx context.Context, tmpl string, args []string, query url.Values, out any) error {
	body, err := c.get(ctx, tmpl, args, query)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: err.Error()}
	}
	return nil
}

func rawBytes(items []json.RawMessage) [][]byte {
	out := make([][]byte, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out
}

func cloneQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// decodeItems decodes raw list items into out, a pointer to a slice.
func decodeItems(tmpl string, raw []json.RawMessage, out any) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: err.Error()}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: err.Error()}
	}
	return nil
}
