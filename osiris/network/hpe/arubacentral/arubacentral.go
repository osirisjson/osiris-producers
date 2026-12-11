// Package arubacentral implements the HPE Aruba Networking Central
// OSIRIS JSON producer.
//
// It collects the managed infrastructure of one or more sites of an
// Aruba Central (New Central API) account, switches and their
// interfaces, VLANs, LAGs, stacks and VSX peering; access points and
// their ports, radios, BSSIDs, broadcast WLANs, tunnels and swarms;
// gateways and their ports, VLANs and uplinks; neighbor links;
// connected clients and writes one OSIRIS JSON document per site (see
// config.go for the output layout, collect.go for the collection
// phases, result.go for the complete/partial/failed outcomes and
// transform.go for the identity contract).
//
// Invocation:
//
//	osirisjson-producer hpe arubacentral [flags]
//	osirisjson-producer-arubacentral [flags]
//
// Run --help for the flags. Exit status: 0 when every selected site
// was collected (partial sites included unless --require-complete), 1
// when a site failed or the run could not start, 2 for invalid flags
// (set by the calling binary).
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification
package arubacentral

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.osirisjson.org/producers/pkg/sdk"
)

const (
	generatorName    = "osirisjson-producer-hpe-arubacentral"
	generatorVersion = "0.2.1"
	generatorURL     = "https://docs.osirisjson.org/osiris-producers/network/hpe"
)

// Producer implements sdk.Producer for Aruba Central. One Producer
// serves a whole run: it shares the client (and so the token and the
// request pacing) and the account inventory across every site.
type Producer struct {
	cfg    *Config
	client *Client
	inv    *accountInventory

	// ctx cancels collection (signals); defaults to Background.
	ctx context.Context
}

// NewProducer creates the producer of a run with its shared client.
func NewProducer(cfg *Config, client *Client) *Producer {
	return &Producer{cfg: cfg, client: client, inv: newAccountInventory(client), ctx: context.Background()}
}

func (p *Producer) mapper() *mapper {
	return &mapper{sourceID: p.cfg.SourceID, purpose: p.cfg.Purpose, raw: p.cfg.IncludeRawBody && p.cfg.Purpose == "audit"}
}

// Collect implements sdk.Producer: it collects the single site of the
// configuration and returns its document. A failed or partial site is
// an error only when no document could be built.
func (p *Producer) Collect(ctx *sdk.Context) (*sdk.Document, error) {
	if len(p.cfg.Sites) != 1 {
		return nil, fmt.Errorf("Collect requires exactly one site, got %d", len(p.cfg.Sites))
	}
	doc, res := p.collectSite(p.ctx, ctx, p.cfg.Sites[0])
	if doc == nil {
		return nil, fmt.Errorf("site %q collection failed: %s", res.SiteName, res.Fatal)
	}
	return doc, nil
}

// errUsage marks command-line errors (exit status 2).
var errUsage = errors.New("usage error")

// IsUsageError reports whether err comes from invalid command-line
// input, which the calling binary maps to exit status 2.
func IsUsageError(err error) bool { return errors.Is(err, errUsage) }

// Run is the CLI entry point. It receives the arguments after
// "arubacentral".
func Run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "--help", "-h", "help":
			printHelp()
			return nil
		case "template":
			return runTemplate(args[1:])
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := defaultLogger()
	if _, err := parseOptions(args); err != nil {
		return usageError(err)
	}
	cfg, client, err := ParseFlags(ctx, args, logger)
	if err != nil {
		return err
	}
	return runExport(ctx, cfg, client, logger, time.Now)
}

// runExport collects every selected site and publishes one document
// per collected site. It returns an error when a site failed, when
// publication failed, or when a site was partial and RequireComplete is
// set.
func runExport(ctx context.Context, cfg *Config, client *Client, logger *slog.Logger, clock func() time.Time) error {
	start := time.Now()
	outputDir := cfg.OutputDir
	if abs, err := filepath.Abs(outputDir); err == nil {
		outputDir = abs
	}
	p := NewProducer(cfg, client)
	p.ctx = ctx
	stamp := filenameTimestamp(clock())

	slugs := siteSlugs(cfg.Sites)
	var failed, partial []string
	for _, site := range cfg.Sites {
		log := logger.With("site", site.Name)
		siteStart := time.Now()
		if ctx.Err() != nil {
			failed = append(failed, fmt.Sprintf("%s (run canceled)", site.Name))
			continue
		}
		sdkCtx := sdk.NewContext(&sdk.ProducerConfig{SafeFailureMode: cfg.SafeFailureMode, Purpose: cfg.Purpose, IncludeRawBody: cfg.IncludeRawBody})
		sdkCtx.Logger = log
		sdkCtx.Clock = clock
		doc, res := p.collectSite(ctx, sdkCtx, site)
		outcome, reason := res.Outcome, res.Fatal
		if doc != nil {
			path, err := publishDocument(outputDir, stamp, slugs[site.ID], doc)
			if err != nil {
				log.Error("publishing the document failed", "err", err)
				outcome, reason = outcomeFailed, "publication failed"
			} else {
				log.Info("document saved", "path", path)
			}
		}
		switch outcome {
		case outcomeFailed:
			log.Error("site failed", "reason", reason, slog.Duration("elapsed", time.Since(siteStart).Round(time.Millisecond)))
			failed = append(failed, fmt.Sprintf("%s (%s)", site.Name, reason))
		case outcomePartial:
			log.Warn("site collected partially", "incomplete_endpoints", res.incompleteEndpoints(), "omitted", len(res.omissionList()), slog.Duration("elapsed", time.Since(siteStart).Round(time.Millisecond)))
			partial = append(partial, site.Name)
		default:
			log.Info("site collected", "outcome", outcome, slog.Duration("elapsed", time.Since(siteStart).Round(time.Millisecond)))
		}
	}
	for k, s := range client.requestStats() {
		logger.Debug("requests", "endpoint", k, "requests", s.Requests, "retries", s.Retries)
	}
	logger.Info("export finished", "sites", len(cfg.Sites), "failed", len(failed), "partial", len(partial), "output_dir", outputDir, slog.Duration("elapsed", time.Since(start).Round(time.Millisecond)))
	switch {
	case len(failed) > 0:
		return fmt.Errorf("%d of %d site(s) failed: %s", len(failed), len(cfg.Sites), strings.Join(failed, "; "))
	case len(partial) > 0 && cfg.RequireComplete:
		return fmt.Errorf("--require-complete: %d site(s) were collected partially: %s", len(partial), strings.Join(partial, ", "))
	}
	return nil
}

// siteSlugs assigns each selected site a distinct path segment: its
// slug, or slug-<site ID> when two sites would share one.
func siteSlugs(sites []SiteRef) map[string]string {
	count := map[string]int{}
	for _, s := range sites {
		count[strings.ToLower(siteSlug(s.Name, s.ID))]++
	}
	out := make(map[string]string, len(sites))
	for _, s := range sites {
		slug := siteSlug(s.Name, s.ID)
		if count[strings.ToLower(slug)] > 1 {
			slug = slug + "-" + sanitizeFilenameSegment(s.ID)
		}
		out[s.ID] = slug
	}
	return out
}

// publishDocument serializes doc and publishes it under the site's
// timestamped name, returning the path written.
func publishDocument(outputDir, stamp, slug string, doc *sdk.Document) (string, error) {
	data, err := sdk.MarshalDocument(doc)
	if err != nil {
		return "", fmt.Errorf("serializing: %w", err)
	}
	return publishNumbered(outputDir, OutputPath(outputDir, stamp, slug), data)
}

// publishNumbered publishes data at base, or, when a file of that name
// already exists (a rerun within the same second), at base-2 ... base-9.
// An existing file is never replaced.
func publishNumbered(outputDir, base string, data []byte) (string, error) {
	path := base
	for n := 2; ; n++ {
		err := sdk.PublishFile(outputDir, path, data)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, sdk.ErrFileExists) || n > 9 {
			return "", err
		}
		path = strings.TrimSuffix(base, ".json") + fmt.Sprintf("-%d.json", n)
	}
}

// filenameTimestamp returns a filesystem-safe UTC timestamp (RFC3339
// with colons replaced, as colons are not allowed in Windows names).
func filenameTimestamp(t time.Time) string {
	return strings.ReplaceAll(sdk.NormalizeRFC3339UTC(t), ":", "-")
}

const templateFile = "arubacentral-token.json"

func runTemplate(args []string) error {
	if len(args) == 0 || (args[0] != "--generate" && args[0] != "-g") {
		fmt.Println("Usage: osirisjson-producer hpe arubacentral template --generate")
		return nil
	}
	if err := writeTemplate(templateFile); err != nil {
		return fmt.Errorf("writing the template: %w", err)
	}
	fmt.Printf("Template saved to %s (mode 0600)\n", templateFile)
	return nil
}

func defaultLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}

func printHelp() {
	fmt.Print(`HPE Aruba Networking Central OSIRIS JSON producer

Usage:
  osirisjson-producer hpe arubacentral [flags]
  osirisjson-producer-arubacentral [flags]

Authentication (New Central API only):
  --auth-mode central   Central-scoped personal API client: client_id and
                        client_secret; tokens are minted at the HPE SSO
                        endpoint and renewed before they expire.
  --auth-mode glp       HPE GreenLake platform (workspace) personal API
                        client: client_id, client_secret and workspace_id.
  --auth-mode token     A supplied New Central access token, used as is.

  Without --auth-mode the mode is inferred only when unambiguous.
  Classic Central refresh tokens are not supported.
  Credentials come from exactly one source:
  --token-file, else the ARUBA_CENTRAL_CLIENT_ID /
  ARUBA_CENTRAL_CLIENT_SECRET / ARUBA_CENTRAL_ACCESS_TOKEN /
  ARUBA_CENTRAL_WORKSPACE_ID environment variables, else a terminal
  prompt. There are no flags carrying secrets and nothing is ever
  written back to the token file.

Flags:
  --token-file          JSON file with auth_mode, client_id, client_secret,
                        access_token, workspace_id, source_id.
  --auth-mode           central, glp or token
  --workspace-id        GreenLake workspace ID (glp mode)
  --cluster             Cluster short code (eu, eucentral2, eucentral3,
                        ukwest2, prod, central-prod2, uswest4, uswest5,
                        us-east-1, starman, apac, apaceast, apacsouth,
                        uaenorth1, china-prod, internal).
						Recommended: without it (and --base-url) every
						cluster is probed with the access token.
  --base-url            API base URL (https origin only); overrides
                        --cluster selection.
  --source-id           Optional non-secret identifier of this Central
                        instance (e.g. "corp-eu"). It qualifies every
                        ID so documents from different accounts never
                        collide and is recorded as provider.system.
                        Keep it constant: changing it changes every ID.
  --site                Comma-separated site names or site IDs. A name
                        shared by several sites must be given by ID.
  --all                 Every site of the account, non-interactively.
                        Without --site or --all the sites are listed
                        and you pick a subset.
  -o, --output          Output directory (default
                        "osirisjson-hpe-arubacentral"). Each run writes
                        <output>/hpe-arubacentral-<timestamp>-<site>.json
                        per site; files are 0600, the directory 0700 and
                        an existing file is never overwritten.
  --purpose             documentation (default) or audit. audit adds
                        client host/user/OS fields and detailed health.
  --include-raw-body    With --purpose audit: attach the raw API items
                        for development purpose under
						extensions["osiris.hpe.arubacentral"].
  --safe-failure-mode   fail-closed (default): a detected secret fails
                        the site. log-and-redact: detected values are
                        replaced, then the document is scanned again.
  --require-complete    Exit 1 when any site was collected partially.

Exit status: 0 success (a partial site is reported in its document's
metadata.scope.description and in the log), 1 when a site failed, 2 for
invalid flags.

Other commands:
  template --generate   Write a --token-file skeleton to
                        arubacentral-token.json (never overwrites)

Examples:
  osirisjson-producer hpe arubacentral --cluster eucentral3 --token-file ./arubacentral-token.json
  osirisjson-producer hpe arubacentral --cluster eucentral3 --token-file ./arubacentral-token.json --site MXP
  osirisjson-producer hpe arubacentral --cluster eucentral3 --token-file ./arubacentral-token.json --all -o ./output --purpose audit
  osirisjson-producer hpe arubacentral template --generate
`)
}
