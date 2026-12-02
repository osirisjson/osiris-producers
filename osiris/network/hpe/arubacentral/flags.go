// flags.go - CLI flag and credential resolution for the HPE Aruba
// Networking Central OSIRIS JSON producer.
//
// There are deliberately no flags carrying secrets: flag values are
// visible to every local user and end up in shell history.
// Credentials come from exactly one source, in this order:
//
//  1. --token-file (or ARUBA_CENTRAL_TOKEN_FILE): a JSON file that must
//     be a regular file readable by its owner only (mode 0600);
//  2. the ARUBA_CENTRAL_CLIENT_ID / ARUBA_CENTRAL_CLIENT_SECRET /
//     ARUBA_CENTRAL_ACCESS_TOKEN / ARUBA_CENTRAL_WORKSPACE_ID
//     environment variables;
//  3. interactive prompts on the controlling terminal (tty.go).
//
// Fields are never merged across sources, so incompatible credentials
// cannot be combined by accident. The file is only read: the producer
// never writes credentials or tokens back to disk.
//
// The authentication mode (auth.go) is --auth-mode, else
// ARUBA_CENTRAL_AUTH_MODE, else the file's auth_mode, else inferred
// when unambiguous: a workspace_id with client credentials is glp,
// client credentials are central, a lone access token is token. A
// refresh_token is a Classic Central credential and is rejected.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"strings"

	"go.osirisjson.org/producers/pkg/osirismeta"
	"go.osirisjson.org/producers/pkg/sdk"
)

// errClassicCredentials explains why a refresh token is rejected.
var errClassicCredentials = errors.New("a refresh_token is a Classic Central API Gateway credential, which HPE documents as incompatible with New Central. Create a Central personal API client (client_id/client_secret) in HPE GreenLake and use --auth-mode central")

// tokenFileContents is the on-disk JSON shape of --token-file.
type tokenFileContents struct {
	AuthMode     string `json:"auth_mode,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
	SourceID     string `json:"source_id,omitempty"`
}

// cliOptions are the parsed flags before credential resolution.
type cliOptions struct {
	cluster         string
	baseURL         string
	tokenFile       string
	authMode        string
	workspaceID     string
	sourceID        string
	sites           string
	all             bool
	output          string
	safeFail        string
	purpose         string
	includeRawBody  bool
	requireComplete bool

	// explicit records the flags given on the command line (not taken
	// from an environment default).
	explicit map[string]bool
}

// parseOptions parses the command line without any I/O.
func parseOptions(args []string) (*cliOptions, error) {
	fs := flag.NewFlagSet("osirisjson-producer hpe arubacentral", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	o := &cliOptions{}
	fs.StringVar(&o.cluster, "cluster", envOrDefault("ARUBA_CENTRAL_CLUSTER", ""), "cluster short code")
	fs.StringVar(&o.baseURL, "base-url", envOrDefault("ARUBA_CENTRAL_BASE_URL", ""), "API base URL (https origin)")
	fs.StringVar(&o.tokenFile, "token-file", envOrDefault("ARUBA_CENTRAL_TOKEN_FILE", ""), "credential file")
	fs.StringVar(&o.authMode, "auth-mode", envOrDefault("ARUBA_CENTRAL_AUTH_MODE", ""), "central, glp or token")
	fs.StringVar(&o.workspaceID, "workspace-id", envOrDefault("ARUBA_CENTRAL_WORKSPACE_ID", ""), "GreenLake workspace ID (glp mode)")
	fs.StringVar(&o.sourceID, "source-id", envOrDefault("ARUBA_CENTRAL_SOURCE_ID", ""), "non-secret identifier of the Central instance")
	fs.StringVar(&o.sites, "site", "", "comma-separated site names or site IDs")
	fs.BoolVar(&o.all, "all", false, "every site, non-interactively")
	fs.StringVar(&o.output, "o", "", "output directory")
	fs.StringVar(&o.output, "output", "", "output directory")
	fs.StringVar(&o.safeFail, "safe-failure-mode", sdk.FailClosed, "fail-closed or log-and-redact")
	fs.StringVar(&o.purpose, "purpose", "", "documentation or audit")
	fs.BoolVar(&o.includeRawBody, "include-raw-body", false, "attach redacted raw API items (audit only)")
	fs.BoolVar(&o.requireComplete, "require-complete", false, "treat a partial site collection as a failure")
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("%w (run with --help for usage)", err)
	}
	o.explicit = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { o.explicit[f.Name] = true })
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q (run with --help for usage)", fs.Arg(0))
	}
	switch o.safeFail {
	case sdk.FailClosed, sdk.LogAndRedact:
	case sdk.Off:
		return nil, fmt.Errorf("--safe-failure-mode off is no longer supported: secrets are never exported; use fail-closed (default) or log-and-redact")
	default:
		return nil, fmt.Errorf("invalid --safe-failure-mode %q: must be fail-closed or log-and-redact", o.safeFail)
	}
	if o.all && o.sites != "" {
		return nil, fmt.Errorf("--all and --site are mutually exclusive: use one")
	}
	return o, nil
}

// ParseFlags parses CLI flags, resolves credentials and the API base
// URL, creates the run's single authenticated client and resolves the
// selected sites. The returned client is shared by the whole run.
func ParseFlags(ctx context.Context, args []string, logger *slog.Logger) (*Config, *Client, error) {
	o, err := parseOptions(args)
	if err != nil {
		return nil, nil, err
	}
	purpose, err := osirismeta.ParsePurpose(o.purpose)
	if err != nil {
		return nil, nil, usageError(err)
	}
	if o.includeRawBody && purpose.String() != "audit" {
		logger.Warn("--include-raw-body is ignored without --purpose audit")
	}

	auth, fileSourceID, err := resolveAuth(o, logger, promptVisible, promptHidden)
	if err != nil {
		return nil, nil, err
	}
	sourceID := o.sourceID
	if sourceID == "" {
		sourceID = fileSourceID
	}
	if err := validateSourceID(sourceID); err != nil {
		return nil, nil, usageError(err)
	}
	ts, err := newTokenSource(auth)
	if err != nil {
		return nil, nil, usageError(err)
	}

	baseURL, cluster := "", o.cluster
	switch {
	case o.baseURL != "":
		if baseURL, err = validateBaseURL(o.baseURL); err != nil {
			return nil, nil, usageError(err)
		}
		cluster = ""
	case o.cluster != "":
		u, ok := ClusterBaseURL(o.cluster)
		if !ok {
			return nil, nil, usageError(fmt.Errorf("unknown --cluster %q; run 'osirisjson-producer hpe arubacentral --help' for the list of valid cluster codes", o.cluster))
		}
		baseURL = u
	default:
		logger.Info("no --cluster or --base-url given; detecting the cluster from the access token")
		token, _, err := ts.Token(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("obtaining an access token: %w", err)
		}
		cluster, baseURL, err = DetectCluster(ctx, token)
		if err != nil {
			return nil, nil, fmt.Errorf("cluster auto-detection failed: %w", err)
		}
		logger.Info("detected cluster; pass --cluster next time to skip detection", "cluster", cluster, "base_url", baseURL)
	}

	outputDir := o.output
	if outputDir == "" {
		outputDir = defaultOutputDir
	}
	cfg := &Config{
		BaseURL:         baseURL,
		Cluster:         cluster,
		Auth:            auth,
		SourceID:        sourceID,
		OutputDir:       outputDir,
		SafeFailureMode: o.safeFail,
		Purpose:         purpose.String(),
		IncludeRawBody:  o.includeRawBody && purpose.String() == "audit",
		RequireComplete: o.requireComplete,
	}
	client := NewClient(baseURL, ts, logger)

	sites, err := client.ListSites(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("listing sites failed, no site can be resolved: %w", err)
	}
	if len(sites) == 0 {
		return nil, nil, fmt.Errorf("the account has no sites, nothing to collect")
	}
	switch {
	case o.all:
		cfg.Sites = allSiteRefs(sites)
	case o.sites != "":
		if cfg.Sites, err = resolveSiteSelectors(sites, splitList(o.sites)); err != nil {
			err = usageError(err)
		}
	default:
		cfg.Sites, err = selectSitesInteractive(sites, os.Stdin)
	}
	if err != nil {
		return nil, nil, err
	}
	return cfg, client, nil
}

// resolveAuth resolves the authentication settings and the token
// file's optional source_id from exactly one credential source.
func resolveAuth(o *cliOptions, logger *slog.Logger, askVisible, askHidden func(string) (string, error)) (authSettings, string, error) {
	var file tokenFileContents
	var s authSettings
	switch {
	case o.tokenFile != "":
		loaded, err := loadTokenFile(o.tokenFile)
		if err != nil {
			return s, "", fmt.Errorf("loading --token-file: %w", err)
		}
		file = *loaded
		if credentialEnvSet() {
			logger.Warn("ARUBA_CENTRAL_CLIENT_* and ARUBA_CENTRAL_ACCESS_TOKEN environment variables are ignored because --token-file is set")
		}
	default:
		file = tokenFileContents{
			ClientID:     envOrDefault("ARUBA_CENTRAL_CLIENT_ID", ""),
			ClientSecret: envOrDefault("ARUBA_CENTRAL_CLIENT_SECRET", ""),
			AccessToken:  envOrDefault("ARUBA_CENTRAL_ACCESS_TOKEN", ""),
			RefreshToken: envOrDefault("ARUBA_CENTRAL_REFRESH_TOKEN", ""),
		}
	}
	if file.RefreshToken != "" {
		return s, "", errClassicCredentials
	}
	// With --token-file, the file's auth_mode and workspace_id apply
	// unless the flag is given on the command line: their environment
	// variables belong to the environment credential source.
	mode, workspace := o.authMode, o.workspaceID
	if o.tokenFile != "" {
		if !o.explicit["auth-mode"] {
			mode = file.AuthMode
		}
		if !o.explicit["workspace-id"] {
			workspace = file.WorkspaceID
		}
	}
	s = authSettings{
		Mode:         strings.ToLower(firstNonEmpty(mode, file.AuthMode)),
		ClientID:     file.ClientID,
		ClientSecret: file.ClientSecret,
		AccessToken:  file.AccessToken,
		WorkspaceID:  firstNonEmpty(workspace, file.WorkspaceID),
	}
	if o.tokenFile == "" && s.ClientID == "" && s.ClientSecret == "" && s.AccessToken == "" {
		var err error
		if s, err = promptAuth(s, askVisible, askHidden); err != nil {
			return s, "", err
		}
	}
	if s.Mode == "" {
		s.Mode = inferAuthMode(s)
	}
	if s.Mode == "" {
		return s, "", fmt.Errorf("no credentials: supply client_id/client_secret (central or glp) or an access token (token) via --token-file, environment or prompt")
	}
	// A client-credentials mode always mints its own token; a stored
	// access token (written by earlier release) is not reused.
	if s.Mode != authModeToken {
		s.AccessToken = ""
	}
	return s, file.SourceID, nil
}

// inferAuthMode returns the mode the supplied fields unambiguously
// describe, or "".
func inferAuthMode(s authSettings) string {
	switch {
	case s.ClientID != "" && s.ClientSecret != "" && s.WorkspaceID != "":
		return authModeGLP
	case s.ClientID != "" && s.ClientSecret != "":
		return authModeCentral
	case s.AccessToken != "" && s.ClientID == "" && s.ClientSecret == "":
		return authModeToken
	}
	return ""
}

func credentialEnvSet() bool {
	for _, k := range []string{"ARUBA_CENTRAL_CLIENT_ID", "ARUBA_CENTRAL_CLIENT_SECRET", "ARUBA_CENTRAL_ACCESS_TOKEN", "ARUBA_CENTRAL_REFRESH_TOKEN"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// maxTokenFileBytes bounds the credential file size.
const maxTokenFileBytes = 64 << 10

// loadTokenFile reads a --token-file. It must be a regular file (a
// symbolic link to one is followed) that is not readable or writable
// by group or others, so a credential store is never silently exposed.
func loadTokenFile(path string) (*tokenFileContents, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("permissions %04o are too open; restrict it with: chmod 600 %s", fi.Mode().Perm(), path)
	}
	data, err := readBounded(f, maxTokenFileBytes)
	if err != nil {
		return nil, fmt.Errorf("reading file failed")
	}
	var contents tokenFileContents
	if err := json.Unmarshal(data, &contents); err != nil {
		return nil, fmt.Errorf("parsing JSON failed")
	}
	return &contents, nil
}

// TokenFileTemplate returns a skeleton --token-file JSON document.
func TokenFileTemplate() string {
	return `{
  "auth_mode": "central",
  "client_id": "add-here-your-api-client-id",
  "client_secret": "add-here-your-api-client-secret"
}
`
}

// writeTemplate creates path with the token-file skeleton, mode 0600,
// failing when the file already exists.
func writeTemplate(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists, not overwriting credentials", path)
		}
		return err
	}
	if _, err := f.WriteString(TokenFileTemplate()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// usageError marks err as invalid command-line input (exit status 2).
func usageError(err error) error { return fmt.Errorf("%w: %w", errUsage, err) }

// splitList splits a comma-separated flag value, trimming blanks.
func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// envOrDefault returns the value of the environment variable
// named by key, or fallback if unset or empty.
func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
