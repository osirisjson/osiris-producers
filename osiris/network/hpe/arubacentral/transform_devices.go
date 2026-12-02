// transform_devices.go - Config-health enrichment shared across device
// resource types (switch, access point, gateway).
//
// Configuration compliance is a separate signal from availability: it
// is exported as config_status (and an issue count) and drift or a
// failed configuration can lower an active device to degraded, but
// never changes an inactive or unknown device, so an offline device
// is never shown as operating.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"strings"

	"go.osirisjson.org/producers/pkg/sdk"
)

// configDrift reports whether a config-health configStatus value
// ("Up-to-date", "Out-of-sync", "Failed", ...) signals drift or
// failure.
func configDrift(status string) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	return strings.Contains(s, "fail") || strings.Contains(s, "error") ||
		(strings.Contains(s, "sync") && strings.Contains(s, "out"))
}

// EnrichConfigHealth folds a device's configuration compliance summary
// and active issue count onto its resource. The issue payload is
// attached only under "--purpose audit" flag.
func (m *mapper) EnrichConfigHealth(r *sdk.Resource, summary *ConfigHealthSummary, issues *ConfigHealthIssue) {
	if r.Properties == nil {
		r.Properties = map[string]any{}
	}
	drift := false
	if summary != nil {
		setIfNotEmpty(r.Properties, "config_status", summary.ConfigStatus)
		setIfNotEmpty(r.Properties, "top_priority_issue", summary.TopPriorityIssue)
		setIfNotEmpty(r.Properties, "recommended_action", summary.RecommendedAction)
		setIfNotEmpty(r.Properties, "last_config_timestamp", summary.LastConfigTimestamp)
		setIfNotEmpty(r.Properties, "device_group_name", summary.DeviceGroupName)
		drift = configDrift(summary.ConfigStatus)
	}
	if issues != nil {
		n := len(issues.ConfigPullFailures) + len(issues.ConfigPushFailures) + len(issues.InvalidConfig) + len(issues.FilteredConfig)
		r.Properties["config_issue_count"] = n
		if n > 0 {
			drift = true
			if m.audit() {
				setExtension(r, "config_issues", map[string]any{
					"config_pull_failures": issues.ConfigPullFailures,
					"config_push_failures": issues.ConfigPushFailures,
					"invalid_config":       issues.InvalidConfig,
					"filtered_config":      issues.FilteredConfig,
				})
			}
		}
	}
	if drift {
		r.Status = degrade(r.Status)
	}
}
