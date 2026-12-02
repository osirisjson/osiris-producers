// config.go - Configuration types for the
// HPE Aruba Networking Central OSIRIS JSON producer.
//
// Aruba Central is a multi-tenant SaaS network management platform:
// one credential authenticates against one customer account, which
// may contain many sites. Every run writes one OSIRIS JSON document
// per selected site, so a document's scope always matches exactly one
// Aruba Central site.
//
// Output layout (see OutputPath below), flat:
//
//	<output-dir>/
//	  hpe-arubacentral-<timestamp>-<site-slug>.json
//
// <output-dir> defaults to defaultOutputDir when --output is not given.
// Re-running against the same directory adds the new timestamped files
// next to the previous ones; an existing file is never overwritten.
// The directory is created 0700 and files 0600.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// defaultOutputDir is the --output value used when the flag is omitted.
const defaultOutputDir = "osirisjson-hpe-arubacentral"

// OutputPath returns the path of one site's document:
// <output-dir>/hpe-arubacentral-<timestamp>-<slug>.json. slug must come
// from siteSlug.
func OutputPath(outputDir, timestamp, slug string) string {
	return filepath.Join(outputDir, fmt.Sprintf("hpe-arubacentral-%s-%s.json", timestamp, slug))
}

// siteSlug returns a filesystem-safe filename segment for
// a site: the display name with unsafe characters replaced, or the
// native site ID when the name is empty or reduces to dots, so a label
// can never form a "." or ".." path segment.
func siteSlug(name, siteID string) string {
	s := sanitizeFilenameSegment(strings.TrimSpace(name))
	if strings.Trim(s, ".-") == "" {
		s = sanitizeFilenameSegment(siteID)
	}
	if strings.Trim(s, ".-") == "" {
		s = "site"
	}
	return s
}

// sanitizeFilenameSegment replaces every character outside a portable
// set (letters, digits, '.', '_', '-') with '-'.
func sanitizeFilenameSegment(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, s)
}

// clusterBaseURLs maps the Aruba Central cluster short code to its New
// Central API base URL (published region table).
var clusterBaseURLs = map[string]string{
	"eu":            "https://de1.api.central.arubanetworks.com",
	"eucentral2":    "https://de2.api.central.arubanetworks.com",
	"eucentral3":    "https://de3.api.central.arubanetworks.com",
	"ukwest2":       "https://gb1.api.central.arubanetworks.com",
	"prod":          "https://us1.api.central.arubanetworks.com",
	"central-prod2": "https://us2.api.central.arubanetworks.com",
	"uswest4":       "https://us4.api.central.arubanetworks.com",
	"uswest5":       "https://us5.api.central.arubanetworks.com",
	"us-east-1":     "https://us6.api.central.arubanetworks.com",
	"starman":       "https://ca1.api.central.arubanetworks.com",
	"apac":          "https://in1.api.central.arubanetworks.com",
	"apaceast":      "https://jp1.api.central.arubanetworks.com",
	"apacsouth":     "https://au1.api.central.arubanetworks.com",
	"uaenorth1":     "https://ae1.api.central.arubanetworks.com",
	"china-prod":    "https://cn1.api.central.arubanetworks.com.cn",
	"internal":      "https://internal.api.central.arubanetworks.com",
}

// ClusterBaseURL resolves a cluster short code to its API base URL.
// Returns "" and ok=false when the code is not recognized.
func ClusterBaseURL(cluster string) (string, bool) {
	u, ok := clusterBaseURLs[cluster]
	return u, ok
}

// validateBaseURL accepts only an https origin (scheme and host, no
// user information, path, query or fragment), so a bearer token is
// never sent in clear text or to a URL carrying embedded credentials.
func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil {
		return "", fmt.Errorf("invalid --base-url")
	}
	switch {
	case u.Scheme != "https":
		return "", fmt.Errorf("invalid --base-url: the scheme must be https")
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("invalid --base-url: a host is required")
	case u.User != nil:
		return "", fmt.Errorf("invalid --base-url: user information is not allowed")
	case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return "", fmt.Errorf("invalid --base-url: only scheme and host are allowed")
	}
	return u.Scheme + "://" + u.Host, nil
}

// sourceIDPattern is the accepted shape of --source-id.
var sourceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// validateSourceID checks an optional source identifier.
func validateSourceID(id string) error {
	if id == "" || sourceIDPattern.MatchString(id) {
		return nil
	}
	return fmt.Errorf("invalid --source-id %q: use 1-63 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", id)
}

// Config carries runtime settings resolved from CLI flags, environment
// and the token file.
type Config struct {
	BaseURL string

	// Cluster is the resolved cluster short code (e.g. "eucentral3"),
	// from --cluster or auto-detection; empty with --base-url.
	Cluster string

	// Auth is the resolved authentication input (auth.go).
	Auth authSettings

	// SourceID is the optional, non-secret identifier of the Aruba
	// Central instance this run collects from. When set it qualifies
	// every resource, connection and group ID, so documents from
	// different accounts can never share an identifier and it is
	// recorded as provider.system. It is never derived from
	// credentials, URLs or names.
	SourceID string

	// Sites are the selected sites, resolved to native site IDs.
	Sites []SiteRef

	OutputDir       string
	SafeFailureMode string // "fail-closed" | "log-and-redact".

	// Purpose is the OSIRIS JSON spec v1.0 chapter 13.1.3 output grade.
	Purpose string

	// IncludeRawBody attaches redacted raw API items under the
	// extension namespace (audit purpose only).
	IncludeRawBody bool

	// RequireComplete makes a partial site collection a failed run.
	RequireComplete bool
}

// SiteRef is one selected site: its native site ID (scopeId) and its
// display name.
type SiteRef struct {
	ID   string
	Name string
}
