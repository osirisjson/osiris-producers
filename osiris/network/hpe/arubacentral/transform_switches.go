// transform_switches.go - Switch, interface, VLAN, LAG, stack and VSX
// transforms.
//
// Stack handling: for a stack, the interfaces and hardware endpoints
// answer only on the conductor and return every member's records, each
// carrying its own serialNumber. Interfaces are therefore owned by the
// member named in the record (never by the conductor that was queried)
// and the interface index is qualified by owner serial so two members
// ports with the same name can never be confused.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.osirisjson.org/producers/pkg/sdk"
)

// TransformSwitch converts an Aruba Central switch into an OSIRIS JSON
// network.switch resource.
func (m *mapper) TransformSwitch(sw Switch) (sdk.Resource, bool) {
	if sw.SerialNumber == "" {
		return sdk.Resource{}, false
	}
	prov := m.deviceProvider(sw.SerialNumber, sw.Type, sw.Model, sw.FirmwareVersion, sw.SiteName)
	r, err := sdk.NewResource(m.deviceID(sw.SerialNumber), "network.switch", prov)
	if err != nil {
		return sdk.Resource{}, false
	}
	r.Name = sw.DeviceName
	r.Status = mapDeviceStatus(sw.Status)
	r.State = sw.Status

	props := map[string]any{"serial_number": sw.SerialNumber}
	setIfNotEmpty(props, "site_id", sw.SiteID)
	setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(sw.IPv4))
	setIfNotEmpty(props, "ipv6", sdk.NormalizeIP(sw.IPv6))
	setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(sw.MACAddress))
	setIfNotEmpty(props, "public_ip", sdk.NormalizeIP(sw.PublicIP))
	setIfNotEmpty(props, "switch_role", sw.SwitchRole)
	setIfNotEmpty(props, "switch_type", sw.SwitchType)
	setIfNotEmpty(props, "deployment", sw.Deployment)
	setIfNotEmpty(props, "stack_id", sw.StackID)
	setIfNotEmpty(props, "part_number", sw.JNumber)
	if sw.UptimeInMillis > 0 {
		props["uptime_seconds"] = sw.UptimeInMillis / 1000
	}
	if ts := epochMillisToRFC3339(sw.LastSeenAt); ts != "" {
		props["last_seen_at"] = ts
	}
	if len(sw.SwitchTrends) > 0 {
		t := sw.SwitchTrends[0]
		setIfPresent(props, "cpu_utilization_pct", t.CPUUtilization)
		setIfPresent(props, "memory_utilization_pct", t.MemoryUtilization)
		setIfPresent(props, "power_consumption_watts", t.PowerConsumption)
		setIfPresent(props, "system_temperature_celsius", t.SystemTemperature)
	}
	r.Properties = props
	return r, true
}

// interfaceIndex resolves port names to interface resource IDs,
// qualified by owner serial. A name reported for a stack member is
// also searched on its stack mates (a conductor reports the ports of
// the whole stack) and resolves only when exactly one mate owns it.
// byName serves one query response: it holds the names that are
// unique in that response, for VLAN and LAG membership.
type interfaceIndex struct {
	byOwner map[string]map[string]string
	mates   map[string][]string
	byName  map[string]string
	dupName map[string]bool
}

func newInterfaceIndex() *interfaceIndex {
	return &interfaceIndex{byOwner: map[string]map[string]string{}, mates: map[string][]string{}, byName: map[string]string{}, dupName: map[string]bool{}}
}

func (x *interfaceIndex) add(owner, name, id string) {
	if x.byOwner[owner] == nil {
		x.byOwner[owner] = map[string]string{}
	}
	x.byOwner[owner][name] = id
	if prev, ok := x.byName[name]; ok && prev != id {
		x.dupName[name] = true
		delete(x.byName, name)
		return
	}
	if !x.dupName[name] {
		x.byName[name] = id
	}
}

// merge copies the owner-qualified entries of a query index into x.
func (x *interfaceIndex) merge(q *interfaceIndex) {
	for owner, names := range q.byOwner {
		for name, id := range names {
			if x.byOwner[owner] == nil {
				x.byOwner[owner] = map[string]string{}
			}
			x.byOwner[owner][name] = id
		}
	}
}

// setStack records the members of one stack as mates of each other.
func (x *interfaceIndex) setStack(members []string) {
	for _, m := range members {
		x.mates[m] = members
	}
}

// lookup resolves a port name reported for owner: the owner's own port,
// else the single stack mate owning that name. With owner "" it uses
// the names unique in the query response.
func (x *interfaceIndex) lookup(owner, name string) (string, bool) {
	if owner == "" {
		id, ok := x.byName[name]
		return id, ok
	}
	if id, ok := x.byOwner[owner][name]; ok {
		return id, true
	}
	found := ""
	for _, mate := range x.mates[owner] {
		if id, ok := x.byOwner[mate][name]; ok && mate != owner {
			if found != "" {
				return "", false
			}
			found = id
		}
	}
	return found, found != ""
}

// TransformSwitchInterfaces converts the interfaces returned by one
// switch query into network.interface resources and "contains"
// connections from their owning switch. inSite reports whether a
// serial is a switch of the document. Records without a name or whose
// owner is not a switch of the document are counted in skipped.
func (m *mapper) TransformSwitchInterfaces(queried string, ifaces []SwitchInterface, inSite func(string) bool, idx *interfaceIndex) (res []sdk.Resource, conns []sdk.Connection, skipped int) {
	for _, iface := range ifaces {
		owner := firstNonEmpty(iface.SerialNumber, queried)
		if iface.Name == "" || !inSite(owner) {
			skipped++
			continue
		}
		id := m.id(owner, "interface", iface.Name)
		r, err := sdk.NewResource(id, "network.interface", m.provider(iface.ID))
		if err != nil {
			skipped++
			continue
		}
		r.Name = iface.Name
		r.Description = iface.Description
		r.Status = mapDeviceStatus(firstNonEmpty(iface.Status, iface.OperStatus))

		props := map[string]any{"device_serial": owner}
		setIfNotEmpty(props, "alias", iface.Alias)
		setIfNotEmpty(props, "admin_status", iface.AdminStatus)
		setIfNotEmpty(props, "oper_status", iface.OperStatus)
		setIfNotEmpty(props, "connector", iface.Connector)
		setIfNotEmpty(props, "duplex", iface.Duplex)
		setIfPresent(props, "speed_mbps", iface.Speed)
		setIfPresent(props, "mtu", iface.MTU)
		setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(iface.IPv4))
		setIfPresent(props, "native_vlan", iface.NativeVlan)
		if len(iface.AllowedVlans) > 0 {
			props["allowed_vlans"] = iface.AllowedVlans
		}
		setIfNotEmpty(props, "lag", iface.Lag)
		setIfNotEmpty(props, "module", iface.Module)
		setIfNotEmpty(props, "poe_status", iface.PoEStatus)
		setIfNotEmpty(props, "poe_class", iface.PoEClass)
		r.Properties = props

		idx.add(owner, iface.Name, id)
		res = append(res, r)
		conns = append(conns, containsConnection(m.deviceID(owner), id, fmt.Sprintf("%s -> %s", owner, iface.Name)))
	}
	return res, conns, skipped
}

// portRangePattern matches a port range whose ends share every
// segment but the last, e.g. "1/1/1-1/1/10".
var portRangePattern = regexp.MustCompile(`^((?:\d+/)+)(\d+)-((?:\d+/)+)(\d+)$`)

// maxRangePorts bounds the expansion of one port range.
const maxRangePorts = 1024

// expandPortNames expands port ranges into their port names any other
// name is returned unchanged.
func expandPortNames(names []string) []string {
	var out []string
	for _, n := range names {
		m := portRangePattern.FindStringSubmatch(strings.TrimSpace(n))
		if m == nil || m[1] != m[3] {
			out = append(out, n)
			continue
		}
		lo, errLo := strconv.Atoi(m[2])
		hi, errHi := strconv.Atoi(m[4])
		if errLo != nil || errHi != nil || lo > hi || hi-lo >= maxRangePorts {
			out = append(out, n)
			continue
		}
		for i := lo; i <= hi; i++ {
			out = append(out, m[1]+strconv.Itoa(i))
		}
	}
	return out
}

// lagRefPattern matches a LAG reference in a VLAN port list and
// lagRangePattern a LAG range ("lag1-lag8").
var (
	lagRefPattern   = regexp.MustCompile(`(?i)^lag\d+$`)
	lagRangePattern = regexp.MustCompile(`(?i)^lag(\d+)-lag(\d+)$`)
)

// splitPortRefs separates the LAG references of a VLAN port list
// (single or ranges, normalized to lowercase) from its port names and
// drops the "Unassigned" placeholder.
func splitPortRefs(lists ...[]string) (ports []string, lags []string) {
	seen := map[string]bool{}
	for _, l := range lists {
		for _, n := range l {
			n = strings.TrimSpace(n)
			switch {
			case n == "" || strings.EqualFold(n, "Unassigned"):
			case lagRefPattern.MatchString(n):
				if ref := strings.ToLower(n); !seen[ref] {
					seen[ref] = true
					lags = append(lags, ref)
				}
			case lagRangePattern.MatchString(n):
				m := lagRangePattern.FindStringSubmatch(n)
				lo, _ := strconv.Atoi(m[1])
				hi, _ := strconv.Atoi(m[2])
				if lo > hi || hi-lo >= maxRangePorts {
					ports = append(ports, n)
					continue
				}
				for i := lo; i <= hi; i++ {
					if ref := "lag" + strconv.Itoa(i); !seen[ref] {
						seen[ref] = true
						lags = append(lags, ref)
					}
				}
			default:
				ports = append(ports, n)
			}
		}
	}
	slices.SortFunc(lags, compareLAGRefs)
	return ports, lags
}

// compareLAGRefs orders LAG references by number ("lag2" before
// "lag10").
func compareLAGRefs(a, b string) int {
	na, _ := strconv.Atoi(a[3:])
	nb, _ := strconv.Atoi(b[3:])
	if na != nb {
		return na - nb
	}
	return strings.Compare(a, b)
}

// resolvePorts maps port names (ranges expanded) to interface IDs
// through idx and returns the resolved IDs and the number of names that
// did not resolve.
func resolvePorts(idx *interfaceIndex, owner string, lists ...[]string) ([]string, int) {
	var ids []string
	unresolved := 0
	seen := map[string]bool{}
	for _, names := range lists {
		for _, n := range expandPortNames(names) {
			if seen[n] {
				continue
			}
			seen[n] = true
			if id, ok := idx.lookup(owner, n); ok {
				ids = append(ids, id)
			} else {
				unresolved++
			}
		}
	}
	return ids, unresolved
}

// TransformSwitchVLANs converts a switch's VLANs into network.vlan
// groups bounded by the queried switch and the VLAN number. Tagged and
// untagged port lists are kept as properties, members are the resolved
// interfaces and unresolved_ports counts names with no interface.
func (m *mapper) TransformSwitchVLANs(serial string, vlans []SwitchVLAN, idx *interfaceIndex) (groups []sdk.Group, skipped int) {
	for _, v := range vlans {
		num, ok := vlanNumber(v.ID)
		if !ok {
			skipped++
			continue
		}
		g, err := sdk.NewGroup(m.groupID("network.vlan", fmt.Sprintf("%s|vlan-%d", serial, num)), "network.vlan")
		if err != nil {
			skipped++
			continue
		}
		g.Name = fmt.Sprintf("VLAN %d", num)
		g.Description = v.Name
		props := map[string]any{"vlan_id": num, "device_serial": serial}
		setIfNotEmpty(props, "vlan_name", v.Name)
		setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(v.IPv4))
		setIfNotEmpty(props, "voice", v.Voice)
		setIfNotEmpty(props, "state", v.Status)
		if len(v.TaggedPorts) > 0 {
			props["tagged_ports"] = v.TaggedPorts
		}
		if len(v.UntaggedPorts) > 0 {
			props["untagged_ports"] = v.UntaggedPorts
		}
		ports, lags := splitPortRefs(v.Interfaces, v.TaggedPorts, v.UntaggedPorts)
		if len(lags) > 0 {
			props["lags"] = lags
		}
		members, unresolved := resolvePorts(idx, "", ports)
		if unresolved > 0 {
			props["unresolved_ports"] = unresolved
		}
		g.Properties = props
		g.AddMembers(members...)
		groups = append(groups, g)
	}
	return groups, skipped
}

// TransformSwitchLAGs converts a switch's link aggregation groups into
// osiris.hpe.arubacentral.lag groups bounded by the queried switch and
// the LAG ID, with member interfaces resolved through idx.
func (m *mapper) TransformSwitchLAGs(serial string, lags []SwitchLAG, idx *interfaceIndex) (groups []sdk.Group, skipped int) {
	for _, l := range lags {
		if l.ID == "" {
			skipped++
			continue
		}
		g, err := sdk.NewGroup(m.groupID("osiris.hpe.arubacentral.lag", fmt.Sprintf("%s|lag-%s", serial, l.ID)), "osiris.hpe.arubacentral.lag")
		if err != nil {
			skipped++
			continue
		}
		g.Name = firstNonEmpty(l.Name, "LAG "+l.ID)
		props := map[string]any{"lag_id": l.ID, "device_serial": serial, "port_count": len(l.Ports)}
		members, unresolved := resolvePorts(idx, "", l.Ports)
		if unresolved > 0 {
			props["unresolved_ports"] = unresolved
		}
		g.Properties = props
		g.AddMembers(members...)
		groups = append(groups, g)
	}
	return groups, skipped
}

// EnrichSwitchHardware folds one hardware health category into the
// switch resource's properties. An unhealthy component degrades an
// active switch; it never changes an inactive or unknown one.
func EnrichSwitchHardware(r *sdk.Resource, hw SwitchHardware) {
	if r.Properties == nil {
		r.Properties = map[string]any{}
	}
	unhealthy := false
	check := func(health string) string {
		if mapHealthStatus(health) == "degraded" {
			unhealthy = true
		}
		return health
	}
	hwProps := map[string]any{}
	setIfNotEmpty(hwProps, "cpu_health", check(hw.CPU.Health))
	setIfNotEmpty(hwProps, "memory_health", check(hw.Memory.Health))
	setIfNotEmpty(hwProps, "temperature_health", check(hw.Temperature.Health))
	setIfNotEmpty(hwProps, "fans_health", check(hw.Fans.Health))
	setIfNotEmpty(hwProps, "power_supplies_health", check(hw.PowerSupplies.Health))
	if hw.Fans.TotalCount > 0 {
		hwProps["fans_up_count"] = hw.Fans.UpCount
		hwProps["fans_total_count"] = hw.Fans.TotalCount
	}
	if hw.PowerSupplies.TotalCount > 0 {
		hwProps["power_supplies_up_count"] = hw.PowerSupplies.UpCount
		hwProps["power_supplies_total_count"] = hw.PowerSupplies.TotalCount
	}
	if len(hwProps) > 0 {
		r.Properties["hardware"] = hwProps
	}
	if unhealthy {
		r.Status = degrade(r.Status)
	}
}

// TransformSwitchStack builds the osiris.hpe.arubacentral.stack group
// of stackID. Its boundary is the stack ID, so a conductor change or a
// membership change keeps the group ID. Members are the switches of
// the document that report this stack ID (switch list) or appear in
// the stack members response; detail may be nil when that endpoint was
// unavailable.
func (m *mapper) TransformSwitchStack(stackID string, listMembers []string, detail *StackMembers, inSite func(string) bool) (sdk.Group, bool) {
	g, err := sdk.NewGroup(m.groupID("osiris.hpe.arubacentral.stack", stackID), "osiris.hpe.arubacentral.stack")
	if err != nil {
		return sdk.Group{}, false
	}
	g.Name = "Stack " + stackID
	props := map[string]any{"stack_id": stackID}
	members := map[string]bool{}
	for _, s := range listMembers {
		members[s] = true
	}
	if detail != nil {
		setIfNotEmpty(props, "stack_type", detail.StackType)
		setIfNotEmpty(props, "topology", detail.Topology)
		for _, mm := range detail.Members {
			if mm.SerialNumber != "" && inSite(mm.SerialNumber) {
				members[mm.SerialNumber] = true
			}
			if mm.SwitchRole == "Conductor" {
				props["conductor_serial"] = mm.SerialNumber
			}
		}
	}
	if len(members) == 0 {
		return sdk.Group{}, false
	}
	for s := range members {
		g.AddMembers(m.deviceID(s))
	}
	props["member_count"] = len(members)
	g.Properties = props
	return g, true
}

// vsxConnectionType is the connection type of VSX peering: a logical
// multi-chassis relationship between two AOS-CX switches, not proof of
// a cable (the inter-switch link ports are properties).
const vsxConnectionType = "osiris.hpe.arubacentral.vsx"

// TransformSwitchVSX converts a VSX peering report into a
// bidirectional connection between the two switches. The endpoints are
// ordered by resource ID and the role and ISL port properties follow
// that order, so the report of either peer yields the same connection.
// peer is the peer switch resource when it is not part of the
// document (an observed placeholder), a self-peer is rejected.
func (m *mapper) TransformSwitchVSX(serial string, vsx *SwitchVSX, inSite func(string) bool) (conn sdk.Connection, peer *sdk.Resource, ok bool) {
	if vsx == nil || vsx.VSXPeerSerial == "" || vsx.VSXPeerSerial == serial {
		return sdk.Connection{}, nil, false
	}
	localID, peerID := m.deviceID(serial), m.deviceID(vsx.VSXPeerSerial)
	if !inSite(vsx.VSXPeerSerial) {
		r, err := sdk.NewResource(peerID, "network.switch", m.provider(vsx.VSXPeerSerial))
		if err != nil {
			return sdk.Connection{}, nil, false
		}
		r.Name = vsx.VSXPeerName
		r.Status = "unknown"
		r.Properties = map[string]any{"serial_number": vsx.VSXPeerSerial, "observed_via": "vsx"}
		setIfNotEmpty(r.Properties, "site_id", vsx.VSXPeerSiteID)
		peer = &r
	}

	src, dst := localID, peerID
	srcRole, dstRole, srcISL, dstISL := vsx.Role, vsx.PeerRole, vsx.ISLPort, vsx.PeerISLPort
	if dst < src {
		src, dst = dst, src
		srcRole, dstRole, srcISL, dstISL = dstRole, srcRole, dstISL, srcISL
	}
	key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{Type: vsxConnectionType, Direction: "bidirectional", Source: src, Target: dst})
	c, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), vsxConnectionType, src, dst)
	if err != nil {
		return sdk.Connection{}, nil, false
	}
	_ = c.SetDirection("bidirectional")
	c.Name = "VSX"
	c.Status = mapHealthStatus(vsx.VSXHealth.Health)
	props := map[string]any{}
	setIfNotEmpty(props, "source_role", srcRole)
	setIfNotEmpty(props, "target_role", dstRole)
	setIfNotEmpty(props, "source_isl_port", srcISL)
	setIfNotEmpty(props, "target_isl_port", dstISL)
	setIfNotEmpty(props, "keepalive_status", vsx.KeepaliveStatus)
	setIfNotEmpty(props, "keepalive_health", vsx.KeepaliveHealth)
	setIfNotEmpty(props, "health", vsx.VSXHealth.Health)
	if vsx.ConfigSyncDisable {
		props["config_sync_disabled"] = true
	}
	c.Properties = props
	return c, peer, true
}

// itoa is strconv.Itoa for brevity in identity segments.
func itoa(n int) string { return strconv.Itoa(n) }
