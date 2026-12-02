// transform.go - Shared mapping utilities for the
// HPE Aruba Networking Central OSIRIS JSON producer.
//
// Domain-specific transforms are organized in dedicated files:
//
//	transform_sites.go    - Site, site group, device group
//	transform_switches.go - Switch, interface, VLAN, LAG, stack, VSX
//	transform_networks.go - Access point, AP port and tunnel, radio,
//	                        BSSID, WLAN, swarm
//	transform_topology.go - Gateway, gateway port, VLAN and uplink;
//	                        neighbor link resolution
//	transform_clients.go  - Unified wired/wireless client
//	transform_devices.go  - Config-health enrichment
//
// Identity contract (stable across renames, site moves and response
// order; never derived from display names, positions or time):
//
//	device     hpe.arubacentral::[<source>/]<serial>
//	interface  hpe.arubacentral::[<source>/]<owner serial>/interface/<name>
//	AP port    hpe.arubacentral::[<source>/]<serial>/port/<name>
//	gw port    hpe.arubacentral::[<source>/]<serial>/port/<name>
//	uplink     hpe.arubacentral::[<source>/]<serial>/uplink/<name>
//	radio      hpe.arubacentral::[<source>/]<serial>/radio/<number>
//	BSSID      hpe.arubacentral::[<source>/]bssid/<normalized MAC>
//	WLAN       hpe.arubacentral::[<source>/]wlan/<native WLAN id>
//	           (wlan-name/<WLAN name> only when the account WLAN list is
//	           unavailable)
//	site       hpe.arubacentral::[<source>/]site/<site ID>
//	client     hpe.arubacentral::[<source>/]client/<normalized MAC>
//	tunnel end hpe.arubacentral::[<source>/]tunnel-endpoint/<MAC|IP|name>
//
// <source> is the optional --source-id; every segment is escaped for
// the canonical-key reserved characters and the free-form segment is
// always last, so no value can forge another ID. Group IDs carry
// the source ID as an SDK scope field and never depend on membership;
// connection IDs are derived from their endpoint IDs.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.osirisjson.org/producers/pkg/sdk"
)

const (
	// providerName is the OSIRIS provider.name of every resource this
	// producer emits: the product within the HPE namespace, so Aruba
	// Central stays distinguishable from other future developed
	// OSIRIS JSON HPE product producers.
	providerName = "hpe.arubacentral"

	// providerSource is the OSIRIS provider.source of every resource:
	// the New Central API surface this producer collects from.
	providerSource = "aruba-new-central-api"

	// extensionNamespace is the extension key for optional,
	// producer-specific detail (raw items, config-health issues and
	// the collection summary).
	extensionNamespace = "osiris.hpe.arubacentral"
)

// mapper holds the per-run mapping settings shared by every transform.
type mapper struct {
	sourceID string
	purpose  string
	raw      bool
}

func (m *mapper) audit() bool { return m.purpose == "audit" }

// id builds a resource ID from its identity segments (see the file
// comment), each percent-escaped.
func (m *mapper) id(segments ...string) string {
	var b strings.Builder
	b.WriteString(providerName)
	b.WriteString("::")
	if m.sourceID != "" {
		b.WriteString(sdk.EncodeComponent(m.sourceID))
		b.WriteByte('/')
	}
	for i, s := range segments {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(sdk.EncodeComponent(s))
	}
	return b.String()
}

// deviceID is the resource ID of a managed or observed device.
func (m *mapper) deviceID(serial string) string { return m.id(serial) }

// groupID builds a group ID scoped to the source.
func (m *mapper) groupID(groupType, boundary string) string {
	in := sdk.GroupIDInput{Type: groupType, BoundaryToken: boundary}
	if m.sourceID != "" {
		in.ScopeFields = map[string]string{"source": m.sourceID}
	}
	return sdk.GroupID(in)
}

// provider builds the provider of a resource with its own native ID.
func (m *mapper) provider(nativeID string) sdk.Provider {
	return sdk.Provider{Name: providerName, NativeID: nativeID, Source: providerSource, System: m.sourceID}
}

// deviceProvider builds the provider of a managed device: native type
// as reported by Central, hardware model and firmware.
func (m *mapper) deviceProvider(serial, nativeType, model, firmware, siteName string) sdk.Provider {
	p := m.provider(serial)
	p.Type = nativeType
	p.Model = model
	p.Version = firmware
	p.Site = siteName
	return p
}

// mapDeviceStatus translates an Aruba Central status value (observed
// case-insensitively) to an OSIRIS JSON status. Anything not recognized
// is "unknown": absence of evidence is never "active".
func mapDeviceStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "up", "online", "connected", "active":
		return "active"
	case "down", "offline", "disconnected", "inactive":
		return "inactive"
	default:
		return "unknown"
	}
}

// mapHealthStatus translates a health grade (Good/Fair/Poor) to an
// OSIRIS JSON status. A health grade only says how well something
// works, so it never yields "inactive".
func mapHealthStatus(health string) string {
	switch strings.ToLower(strings.TrimSpace(health)) {
	case "good", "up":
		return "active"
	case "fair", "poor", "critical":
		return "degraded"
	default:
		return "unknown"
	}
}

// degrade lowers an active status to degraded. Any other status is
// kept: an inactive or unknown element never becomes degraded (which
// would read as "operating") because of a health or compliance signal.
func degrade(status string) string {
	if status == "active" {
		return "degraded"
	}
	return status
}

// epochMillisToRFC3339 converts a Unix epoch-milliseconds timestamp to
// RFC3339 UTC. Returns "" for a zero or negative value.
func epochMillisToRFC3339(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return sdk.NormalizeRFC3339UTC(time.UnixMilli(ms))
}

// setIfNotEmpty assigns props[key] = value when value is non-empty.
func setIfNotEmpty(props map[string]any, key, value string) {
	if value != "" {
		props[key] = value
	}
}

// setIfPresent assigns props[key] = *value when the source supplied the
// field, including a zero value.
func setIfPresent[T int | int64 | float64](props map[string]any, key string, value *T) {
	if value != nil {
		props[key] = *value
	}
}

// vlanNumber parses a VLAN identifier ("10", " 10 ") to its integer;
// ok is false when it is not a valid 802.1Q VLAN ID (1-4094).
func vlanNumber(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 4094 {
		return 0, false
	}
	return n, true
}

// firstNonEmpty returns the first non-empty argument, or "".
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// containsConnection builds the deterministic "contains" connection
// from parent to child.
func containsConnection(parentID, childID, name string) sdk.Connection {
	key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{Type: "contains", Direction: "forward", Source: parentID, Target: childID})
	conn, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), "contains", parentID, childID)
	if err != nil {
		return sdk.Connection{}
	}
	conn.Name = name
	_ = conn.SetDirection("forward")
	return conn
}

// setExtension merges one key into a resource's namespaced extension
// map, preserving keys already set by other enrichment steps.
func setExtension(r *sdk.Resource, key string, value any) {
	if r.Extensions == nil {
		r.Extensions = map[string]any{}
	}
	ext, _ := r.Extensions[extensionNamespace].(map[string]any)
	merged := make(map[string]any, len(ext)+1)
	maps.Copy(merged, ext)
	merged[key] = value
	r.Extensions[extensionNamespace] = merged
}

// setGroupExtension is setExtension for a group.
func setGroupExtension(g *sdk.Group, key string, value any) {
	if g.Extensions == nil {
		g.Extensions = map[string]any{}
	}
	ext, _ := g.Extensions[extensionNamespace].(map[string]any)
	merged := make(map[string]any, len(ext)+1)
	maps.Copy(merged, ext)
	merged[key] = value
	g.Extensions[extensionNamespace] = merged
}

// graph accumulates the resources, connections and groups of one site
// document. Resources and groups are keyed by ID; adding an ID twice
// keeps the record with the higher precedence (managed inventory over
// observed placeholder) and merges nothing silently: conflicting
// records of equal precedence keep the first and count a conflict.
// Connections with the same ID describe the same relationship and are
// kept once.
type graph struct {
	resources   map[string]sdk.Resource
	precedence  map[string]int
	connections map[string]sdk.Connection
	groups      map[string]sdk.Group
	conflicts   int
}

// Resource precedence: a managed inventory record beats a record
// derived from another device's observation.
const (
	precObserved = 1
	precManaged  = 2
)

func newGraph() *graph {
	return &graph{
		resources:   map[string]sdk.Resource{},
		precedence:  map[string]int{},
		connections: map[string]sdk.Connection{},
		groups:      map[string]sdk.Group{},
	}
}

func (g *graph) has(id string) bool { _, ok := g.resources[id]; return ok }

// addResource adds r with precedence prec.
func (g *graph) addResource(r sdk.Resource, prec int) {
	if r.ID == "" {
		return
	}
	old, ok := g.precedence[r.ID]
	switch {
	case !ok || prec > old:
		g.resources[r.ID] = r
		g.precedence[r.ID] = prec
	case prec == old && prec == precManaged:
		g.conflicts++
	}
}

// addConnection adds c unless a connection with its ID exists. A
// connection whose endpoints are missing or equal is dropped.
func (g *graph) addConnection(c sdk.Connection) bool {
	if c.ID == "" || c.Source == c.Target || !g.has(c.Source) || !g.has(c.Target) {
		return false
	}
	if _, ok := g.connections[c.ID]; !ok {
		g.connections[c.ID] = c
	}
	return true
}

// addGroup adds grp, merging members into an existing group of the
// same ID.
func (g *graph) addGroup(grp sdk.Group) {
	if grp.ID == "" {
		return
	}
	if old, ok := g.groups[grp.ID]; ok {
		old.AddMembers(grp.Members...)
		g.groups[grp.ID] = old
		return
	}
	g.groups[grp.ID] = grp
}

// sortedResources returns the resources ordered by ID.
func (g *graph) sortedResources() []sdk.Resource {
	return sortedValues(g.resources, func(r sdk.Resource) string { return r.ID })
}

func (g *graph) sortedConnections() []sdk.Connection {
	return sortedValues(g.connections, func(c sdk.Connection) string { return c.ID })
}

// sortedGroups returns the groups ordered by ID, keeping only members
// that resolve to a resource in the document.
func (g *graph) sortedGroups() []sdk.Group {
	out := sortedValues(g.groups, func(x sdk.Group) string { return x.ID })
	for i := range out {
		var kept []string
		for _, m := range out[i].Members {
			if g.has(m) {
				kept = append(kept, m)
			}
		}
		out[i].Members = kept
	}
	return out
}

func sortedValues[T any](m map[string]T, key func(T) string) []T {
	out := slices.Collect(maps.Values(m))
	slices.SortFunc(out, func(a, b T) int { return cmp.Compare(key(a), key(b)) })
	return out
}
