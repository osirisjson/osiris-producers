// flags.go - CLI flag parsing for the Microsoft Azure OSIRIS JSON
// producer. Supports three operating modes:
//
//   - Single mode: --subscription <id> (writes to stdout)
//   - Multi mode: --subscription sub1,sub2 -o dir (specific subscriptions)
//   - All mode: --all -o dir (auto-discovers every accessible subscription)
//   - CSV mode: --source subscriptions.csv -o dir (batch from file)
//
// Authentication uses the method of --auth (default OSIRIS_AZURE_AUTH,
// else the browser sign-in saved by azure login). No Azure CLI is
// required.
//
// For an introduction to OSIRIS JSON Producer for Microsoft Azure see:
// [OSIRIS-JSON-AZURE]: https://docs.osirisjson.org/osiris-producers/hyperscalers/microsoft-azure/
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package azure

import (
	"bufio"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"go.osirisjson.org/producers/pkg/osirismeta"
)

// usageError is invalid command line input. The binary exits with
// status 2 for it, 1 for every other error.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// ExitCode is the process exit status for a command line error.
func (usageError) ExitCode() int { return 2 }

// usagef returns a usageError with a formatted message.
func usagef(format string, a ...any) error { return usageError{fmt.Errorf(format, a...)} }

// IsUsageError reports whether err comes from invalid command line
// input, which the calling binary maps to exit status 2.
func IsUsageError(err error) bool {
	var u usageError
	return errors.As(err, &u)
}

// ParseFlags parses CLI flags for the Azure producer and returns a Config.
func ParseFlags(args []string) (*Config, error) {
	fs := flag.NewFlagSet("osirisjson-producer azure", flag.ContinueOnError)

	var (
		subscription   string
		tenant         string
		region         string
		all            bool
		source         string
		output         string
		safeFail       string
		purposeStr     string
		includeRawBody bool
		auth           string
	)

	fs.StringVar(&subscription, "S", "", "Azure subscription ID(s), comma-separated")
	fs.StringVar(&subscription, "subscription", "", "Azure subscription ID(s), comma-separated")
	fs.StringVar(&tenant, "tenant", "", "Microsoft Entra tenant ID (optional; limits --all and the interactive selection to one tenant)")
	fs.StringVar(&auth, "auth", envLookup(envAuth), "authentication method: "+strings.Join(authMethods, ", ")+" (default "+envAuth+", else browser)")
	fs.StringVar(&region, "region", "", "filter to a specific Azure region (optional)")
	fs.BoolVar(&all, "all", false, "auto-discover and export all accessible subscriptions")
	fs.StringVar(&source, "s", "", "CSV file for batch mode")
	fs.StringVar(&source, "source", "", "CSV file for batch mode")
	fs.StringVar(&output, "o", "", "output directory (required for --all, --source, or multi-subscription)")
	fs.StringVar(&output, "output", "", "output directory")
	fs.StringVar(&safeFail, "safe-failure-mode", "fail-closed", "secret handling: fail-closed, log-and-redact, or off")
	fs.StringVar(&purposeStr, "purpose", "", "OSIRIS JSON spec chapter 13.1.3 output grade: documentation (default) or audit")
	fs.BoolVar(&includeRawBody, "include-raw-body", false, "attach the full ARM object, secrets redacted, under extensions[\"osiris.azure.arm\"].body (audit mode only; carries fields still not mapped to OSIRIS JSON)")

	if err := fs.Parse(args); err != nil {
		return nil, usageError{err}
	}
	if fs.NArg() > 0 {
		return nil, usagef("unexpected argument %q", fs.Arg(0))
	}

	// The authentication method applies to every Azure request of the
	// run, subscription discovery included.
	if err := setAuthMethod(auth); err != nil {
		return nil, usageError{fmt.Errorf("invalid --auth value: %w", err)}
	}

	// Validate safe failure mode.
	switch safeFail {
	case "fail-closed", "log-and-redact", "off":
		// valid
	default:
		return nil, usagef("invalid --safe-failure-mode value %q: must be fail-closed, log-and-redact, or off", safeFail)
	}

	purpose, err := osirismeta.ParsePurpose(purposeStr)
	if err != nil {
		return nil, usageError{err}
	}

	// Mutual exclusivity checks.
	modes := 0
	if subscription != "" {
		modes++
	}
	if all {
		modes++
	}
	if source != "" {
		modes++
	}
	if modes > 1 {
		return nil, usagef("--subscription, --all and --source are mutually exclusive: use one")
	}
	if modes == 0 {
		// No mode specified - launch interactive subscription picker.
		targets, err := selectSubscriptionsInteractive(tenant, region)
		if err != nil {
			return nil, err
		}
		cfg := &Config{
			OutputDir:       output,
			SafeFailureMode: safeFail,
			Purpose:         purpose.String(),
			IncludeRawBody:  includeRawBody,
			Targets:         targets,
		}
		return cfg, nil
	}

	cfg := &Config{
		OutputDir:       output,
		SafeFailureMode: safeFail,
		Purpose:         purpose.String(),
		IncludeRawBody:  includeRawBody,
	}

	// --all: auto-discover subscriptions.
	if all {
		if output == "" {
			return nil, usagef("--all requires --output directory")
		}
		targets, err := discoverSubscriptions(tenant)
		if err != nil {
			return nil, fmt.Errorf("discovering subscriptions: %w", err)
		}
		// Apply region filter.
		for i := range targets {
			if targets[i].Region == "" && region != "" {
				targets[i].Region = region
			}
		}
		cfg.Targets = targets
		return cfg, nil
	}

	// --source CSV.
	if source != "" {
		if output == "" {
			return nil, usagef("--source requires --output directory")
		}
		targets, err := parseCSV(source)
		if err != nil {
			return nil, fmt.Errorf("parsing CSV %q: %w", source, err)
		}
		for i := range targets {
			if targets[i].TenantID == "" && tenant != "" {
				targets[i].TenantID = tenant
			}
			if targets[i].Region == "" && region != "" {
				targets[i].Region = region
			}
		}
		cfg.Targets = targets
		return cfg, nil
	}

	// --subscription (one or more, comma-separated).
	subs := strings.Split(subscription, ",")
	for _, s := range subs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		cfg.Targets = append(cfg.Targets, SubscriptionTarget{
			SubscriptionID:   s,
			SubscriptionName: s,
			TenantID:         tenant,
			Region:           region,
		})
	}
	if len(cfg.Targets) == 0 {
		return nil, usagef("--subscription requires at least one subscription ID")
	}

	return cfg, nil
}

// CSVTemplate returns a CSV template string for batch collection of Azure subscriptions.
//
// Columns:
//
//	subscription_id   - Azure subscription UUID (required)
//	subscription_name - Human-readable label used as output filename (required)
//	tenant_id         - Azure AD / Entra ID tenant UUID (optional)
//	environment       - Deployment stage: dv, np, pr (optional)
//	region            - Filter to Azure region (optional; empty = all regions)
//	notes             - Free-text user notes (ignored by producer)
//
// The signed-in identity (see --auth) needs Reader access to all target
// subscriptions.
// Output hierarchy: <output-dir>/<TenantID>/<timestamp>/<SubscriptionName>.json
func CSVTemplate() string {
	return `subscription_id,subscription_name,tenant_id,environment,region,notes
00000000-0000-4000-8000-000000000001,my-nonprod-subscription,,np,,Non-prod subscription
00000000-0000-4000-8000-000000000002,my-prod-subscription,,pr,,Production subscription
`
}

// csvColumns defines the recognized column names and their indices.
type csvColumns struct {
	subscriptionID   int
	subscriptionName int
	tenantID         int
	environment      int
	region           int
	notes            int
}

// resolveColumns maps header names to column indices.
func resolveColumns(header []string) (*csvColumns, error) {
	idx := map[string]int{}
	for i, col := range header {
		idx[strings.TrimSpace(strings.ToLower(col))] = i
	}

	col := &csvColumns{
		subscriptionID: -1, subscriptionName: -1, tenantID: -1,
		environment: -1, region: -1, notes: -1,
	}

	var missing []string
	if v, ok := idx["subscription_id"]; ok {
		col.subscriptionID = v
	} else {
		missing = append(missing, "subscription_id")
	}
	if v, ok := idx["subscription_name"]; ok {
		col.subscriptionName = v
	} else {
		missing = append(missing, "subscription_name")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("CSV missing required columns: %s", strings.Join(missing, ", "))
	}

	if v, ok := idx["tenant_id"]; ok {
		col.tenantID = v
	}
	if v, ok := idx["environment"]; ok {
		col.environment = v
	}
	if v, ok := idx["region"]; ok {
		col.region = v
	}
	if v, ok := idx["notes"]; ok {
		col.notes = v
	}

	return col, nil
}

// field safely reads a column value from a CSV record.
func field(record []string, idx int) string {
	if idx < 0 || idx >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[idx])
}

// parseCSV reads an Azure subscription batch CSV file.
func parseCSV(path string) ([]SubscriptionTarget, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.Comment = '#'
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("reading CSV header: %w", err)
	}

	col, err := resolveColumns(header)
	if err != nil {
		return nil, err
	}

	var targets []SubscriptionTarget
	lineNum := 1
	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading CSV row: %w", err)
		}
		lineNum++

		subID := field(record, col.subscriptionID)
		if subID == "" {
			continue
		}

		subName := field(record, col.subscriptionName)
		if subName == "" {
			return nil, fmt.Errorf("line %d: subscription_name is required", lineNum)
		}

		targets = append(targets, SubscriptionTarget{
			SubscriptionID:   subID,
			SubscriptionName: subName,
			TenantID:         field(record, col.tenantID),
			Environment:      field(record, col.environment),
			Region:           field(record, col.region),
			Notes:            field(record, col.notes),
		})
	}

	if len(targets) == 0 {
		return nil, fmt.Errorf("CSV file %q contains no targets", path)
	}

	return targets, nil
}

// selectSubscriptionsInteractive discovers available subscriptions and presents
// an interactive numbered list for the user to pick from.
func selectSubscriptionsInteractive(tenantFilter, regionFilter string) ([]SubscriptionTarget, error) {
	available, err := discoverSubscriptions(tenantFilter)
	if err != nil {
		return nil, err
	}

	fmt.Fprintf(os.Stderr, "\nRetrieving tenants and subscriptions for the selection...\n\n")

	// Calculate column widths for alignment.
	maxName := len("Subscription name")
	maxID := len("Subscription ID")
	for _, sub := range available {
		if len(sub.SubscriptionName) > maxName {
			maxName = len(sub.SubscriptionName)
		}
		if len(sub.SubscriptionID) > maxID {
			maxID = len(sub.SubscriptionID)
		}
	}

	// Header.
	noW := 4
	sep := fmt.Sprintf("%-*s  %-*s  %-*s  %s\n", noW, "No", maxName, "Subscription name", maxID, "Subscription ID", "Tenant")
	fmt.Fprint(os.Stderr, sep)
	fmt.Fprintf(os.Stderr, "%-*s  %-*s  %-*s  %s\n",
		noW, strings.Repeat("-", noW),
		maxName, strings.Repeat("-", maxName),
		maxID, strings.Repeat("-", maxID),
		strings.Repeat("-", 36))

	// Rows.
	for i, sub := range available {
		fmt.Fprintf(os.Stderr, "%-*d  %-*s  %-*s  %s\n",
			noW, i+1,
			maxName, sub.SubscriptionName,
			maxID, sub.SubscriptionID,
			sub.TenantID)
	}

	fmt.Fprintf(os.Stderr, "\nSelect subscriptions (e.g. 1,3,5 or 30-55 or 'all'): ")

	reader := bufio.NewReader(os.Stdin)
	input, err := reader.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("reading input: %w", err)
	}
	input = strings.TrimSpace(input)

	if input == "" {
		return nil, fmt.Errorf("no subscriptions selected")
	}

	indices, err := parseSelection(input, len(available))
	if err != nil {
		return nil, err
	}

	targets := make([]SubscriptionTarget, len(indices))
	for i, idx := range indices {
		targets[i] = available[idx]
		if targets[i].Region == "" && regionFilter != "" {
			targets[i].Region = regionFilter
		}
	}

	return targets, nil
}

// parseSelection parses an interactive selection string into 0-based indices.
// Supports: "all", individual numbers "1,3,5", ranges "30-55", and combinations "1,3,30-55".
func parseSelection(input string, count int) ([]int, error) {
	if strings.EqualFold(strings.TrimSpace(input), "all") {
		indices := make([]int, count)
		for i := range indices {
			indices[i] = i
		}
		return indices, nil
	}

	seen := map[int]bool{}
	var indices []int

	parts := strings.Split(input, ",")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}

		// Check for subscription range: "30-55".
		if lo, hi, ok := strings.Cut(p, "-"); ok {
			loNum, errLo := strconv.Atoi(strings.TrimSpace(lo))
			hiNum, errHi := strconv.Atoi(strings.TrimSpace(hi))
			if errLo != nil || errHi != nil || loNum < 1 || hiNum < 1 || loNum > count || hiNum > count {
				return nil, fmt.Errorf("invalid range %q: enter numbers between 1 and %d", p, count)
			}
			if loNum > hiNum {
				return nil, fmt.Errorf("invalid range %q: start must be <= end", p)
			}
			for n := loNum; n <= hiNum; n++ {
				if !seen[n-1] {
					seen[n-1] = true
					indices = append(indices, n-1)
				}
			}
			continue
		}

		num, err := strconv.Atoi(p)
		if err != nil || num < 1 || num > count {
			return nil, fmt.Errorf("invalid selection %q: enter numbers between 1 and %d", p, count)
		}
		if !seen[num-1] {
			seen[num-1] = true
			indices = append(indices, num-1)
		}
	}

	if len(indices) == 0 {
		return nil, fmt.Errorf("no items selected")
	}
	return indices, nil
}
