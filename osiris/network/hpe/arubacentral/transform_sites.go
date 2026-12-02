// transform_sites.go - Site, site group and device group transforms.
//
// A site is emitted twice, with distinct roles (OSIRIS JSON spec
// section 6.4.3): an physical.building resource that owns
// the site's inventory facts and health and is the source of the
// authoritative "contains" connections to its managed devices and a
// lean logical.site group with the same members for filtering and
// navigation. Both are keyed by the native site ID (scopeId), never by
// the site name.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"go.osirisjson.org/producers/pkg/sdk"
)

// siteResourceID is the resource ID of a site.
func (m *mapper) siteResourceID(siteID string) string { return m.id("site", siteID) }

// TransformSite converts one Aruba Central site into an
// physical.building resource. Its status is "unknown": the
// API reports no site-level operational grade.
func (m *mapper) TransformSite(s Site) (sdk.Resource, bool) {
	nativeID := siteNativeID(s)
	if nativeID == "" {
		return sdk.Resource{}, false
	}
	prov := m.provider(nativeID)
	prov.Site = s.ScopeName
	r, err := sdk.NewResource(m.siteResourceID(nativeID), "physical.building", prov)
	if err != nil {
		return sdk.Resource{}, false
	}
	r.Name = s.ScopeName
	r.Status = "unknown"

	props := map[string]any{}
	setIfNotEmpty(props, "address", s.Address)
	setIfNotEmpty(props, "city", s.City)
	setIfNotEmpty(props, "state", s.State)
	setIfNotEmpty(props, "country", s.Country)
	setIfNotEmpty(props, "zipcode", s.Zipcode)
	setIfPresent(props, "latitude", s.Latitude)
	setIfPresent(props, "longitude", s.Longitude)
	setIfPresent(props, "device_count", s.DeviceCount)
	setIfNotEmpty(props, "timezone_id", s.Timezone.TimezoneID)
	setIfNotEmpty(props, "timezone_name", s.Timezone.TimezoneName)
	r.Properties = props
	return r, true
}

// TransformSiteGroup converts a site into its logical.site group,
// whose boundary is the native site ID.
func (m *mapper) TransformSiteGroup(s Site) (sdk.Group, bool) {
	nativeID := siteNativeID(s)
	if nativeID == "" {
		return sdk.Group{}, false
	}
	g, err := sdk.NewGroup(m.groupID("logical.site", nativeID), "logical.site")
	if err != nil {
		return sdk.Group{}, false
	}
	g.Name = s.ScopeName
	return g, true
}

// EnrichSiteHealth folds a site's health overview onto its resource
// as counts per grade. The API reports no site-level grade, so the
// site status is not derived from these counts.
func (m *mapper) EnrichSiteHealth(r *sdk.Resource, health SiteHealth) {
	if r.Properties == nil {
		r.Properties = map[string]any{}
	}
	if c := health.Health.counts(); len(c) > 0 {
		r.Properties["health_counts"] = c
	}
	setIfPresent(r.Properties, "alert_count", health.Alerts.TotalCount)
	if !m.audit() {
		return
	}
	setIfPresent(r.Properties, "monitored_device_count", health.Devices.Count)
	setIfPresent(r.Properties, "connected_client_count", health.Clients.Count)
	if c := health.Devices.Health.counts(); len(c) > 0 {
		r.Properties["device_health_counts"] = c
	}
	if c := health.Clients.Health.counts(); len(c) > 0 {
		r.Properties["client_health_counts"] = c
	}
}

// EnrichSiteDeviceHealth folds a site's per-device-type health counts
// onto its resource (audit purpose only), keyed by device type name.
func (m *mapper) EnrichSiteDeviceHealth(r *sdk.Resource, health SiteDeviceHealth) {
	if !m.audit() {
		return
	}
	byType := map[string]any{}
	for _, dt := range health.DeviceTypes {
		if c := dt.Health.counts(); dt.Name != "" && len(c) > 0 {
			byType[dt.Name] = c
		}
	}
	if len(byType) == 0 {
		return
	}
	if r.Properties == nil {
		r.Properties = map[string]any{}
	}
	r.Properties["device_type_health_counts"] = byType
}

// deviceGroupKey returns the native key of a device group: id, else
// scopeId.
func deviceGroupKey(g DeviceGroup) string { return firstNonEmpty(g.ID, g.ScopeID) }

// TransformDeviceGroup converts a device group into a
// logical.devicegroup group. The group boundary is the device group's
// native key; members are added by the caller from per-device
// evidence. device_count is the account-wide count reported by
// Central, not the number of members in this site document.
func (m *mapper) TransformDeviceGroup(dg DeviceGroup) (sdk.Group, bool) {
	key := deviceGroupKey(dg)
	if key == "" {
		return sdk.Group{}, false
	}
	g, err := sdk.NewGroup(m.groupID("logical.devicegroup", key), "logical.devicegroup")
	if err != nil {
		return sdk.Group{}, false
	}
	g.Name = firstNonEmpty(dg.ScopeName, dg.ID)
	g.Description = dg.Description
	props := map[string]any{}
	setIfPresent(props, "account_device_count", dg.DeviceCount)
	setIfNotEmpty(props, "device_type", dg.Type)
	if dg.IsIap8x {
		props["is_iap8x"] = true
	}
	g.Properties = props
	return g, true
}
