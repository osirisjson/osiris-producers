// transform_topology.go - Gateway, gateway port, VLAN and uplink
// transforms and the resolution of neighbor observations into links.
//
// Neighbor links are resolved only after the whole site inventory is
// known (resolveNeighbors), so a managed device seen first as somebody
// else's neighbor always keeps its managed record. Each observation is
// keyed by its two (device serial, port) endpoints taken together and
// order-independently: the reports of both ends of one link merge into
// one connection, while two parallel links between the same devices
// stay two connections. An end resolves to its interface resource when
// that port is known, otherwise to the device. A remote device that is
// not part of the OSIRIS JSON document becomes an observed placeholder;
// a device reporting itself as its own neighbor is rejected. Links are
// "network" connections: a neighbor report proves adjacency, not the
// physical medium.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"fmt"
	"slices"
	"strings"

	"go.osirisjson.org/producers/pkg/sdk"
)

// TransformGateway converts a gateway into an OSIRIS JSON
// network.gateway resource.
func (m *mapper) TransformGateway(gw Gateway) (sdk.Resource, bool) {
	if gw.SerialNumber == "" {
		return sdk.Resource{}, false
	}
	prov := m.deviceProvider(gw.SerialNumber, gw.Type, gw.Model, gw.FirmwareVersion, gw.SiteName)
	r, err := sdk.NewResource(m.deviceID(gw.SerialNumber), "network.gateway", prov)
	if err != nil {
		return sdk.Resource{}, false
	}
	r.Name = gw.DeviceName
	r.Status = mapDeviceStatus(gw.Status)
	r.State = gw.Status
	props := map[string]any{"serial_number": gw.SerialNumber}
	setIfNotEmpty(props, "site_id", gw.SiteID)
	setIfNotEmpty(props, "ip_address", sdk.NormalizeIP(gw.IPAddress))
	setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(gw.MACAddress))
	setIfNotEmpty(props, "mac_range", gw.MACRange)
	setIfNotEmpty(props, "device_function", gw.DeviceFunction)
	setIfNotEmpty(props, "role", gw.Role)
	setIfNotEmpty(props, "mode", gw.Mode)
	setIfNotEmpty(props, "cluster_name", gw.ClusterName)
	setIfNotEmpty(props, "reboot_reason", gw.RebootReason)
	setIfPresent(props, "cpu_utilization_pct", gw.CPUUtilization)
	setIfPresent(props, "memory_utilization_pct", gw.MemoryUtilization)
	if gw.UptimeInMillis > 0 {
		props["uptime_seconds"] = gw.UptimeInMillis / 1000
	}
	r.Properties = props
	return r, true
}

// TransformGatewayPorts converts a gateway's ports into OSIRIS JSON
// network.interface resources contained by the gateway. Status comes
// from the operational state; the health grade is a property and can
// only degrade an operating port.
func (m *mapper) TransformGatewayPorts(serial string, ports []GatewayPort, idx *interfaceIndex) (res []sdk.Resource, conns []sdk.Connection, skipped int) {
	gwID := m.deviceID(serial)
	for _, p := range ports {
		name := firstNonEmpty(p.Name, p.PortNumber)
		if name == "" {
			skipped++
			continue
		}
		id := m.id(serial, "port", name)
		r, err := sdk.NewResource(id, "network.interface", m.provider(p.ID))
		if err != nil {
			skipped++
			continue
		}
		r.Name = name
		r.Status = mapDeviceStatus(p.OperState)
		if mapHealthStatus(p.Health) == "degraded" {
			r.Status = degrade(r.Status)
		}
		props := map[string]any{"device_serial": serial}
		setIfNotEmpty(props, "port_number", p.PortNumber)
		setIfNotEmpty(props, "admin_state", p.AdminState)
		setIfNotEmpty(props, "oper_state", p.OperState)
		setIfNotEmpty(props, "health", p.Health)
		setIfNotEmpty(props, "connector_type", p.ConnectorType)
		setIfNotEmpty(props, "port_type", p.PortType)
		setIfNotEmpty(props, "speed", p.Speed)
		setIfNotEmpty(props, "duplex", p.Duplex)
		setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(p.MACAddress))
		setIfNotEmpty(props, "vlan", p.VLAN)
		r.Properties = props
		idx.add(serial, name, id)
		if p.PortNumber != "" && p.PortNumber != name {
			idx.add(serial, p.PortNumber, id)
		}
		res = append(res, r)
		conns = append(conns, containsConnection(gwID, id, fmt.Sprintf("%s -> %s", serial, name)))
	}
	return res, conns, skipped
}

// splitPortList splits a gateway VLAN "interfaces" value, a list of
// port names separated by commas or blanks.
func splitPortList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
}

// TransformGatewayVLANs converts a gateway's VLANs into network.vlan
// groups bounded by the gateway and the VLAN number. Members are the
// gateway ports named in the VLAN's interface list; unresolved_ports
// counts names with no known port.
func (m *mapper) TransformGatewayVLANs(serial string, vlans []GatewayVLAN, idx *interfaceIndex) (groups []sdk.Group, skipped int) {
	for _, v := range vlans {
		if v.VLANID < 1 || v.VLANID > 4094 {
			skipped++
			continue
		}
		g, err := sdk.NewGroup(m.groupID("network.vlan", fmt.Sprintf("%s|vlan-%d", serial, v.VLANID)), "network.vlan")
		if err != nil {
			skipped++
			continue
		}
		g.Name = fmt.Sprintf("VLAN %d", v.VLANID)
		g.Description = v.Name
		props := map[string]any{"vlan_id": v.VLANID, "device_serial": serial}
		setIfNotEmpty(props, "vlan_name", v.Name)
		setIfNotEmpty(props, "vlan_type", v.VLANType)
		setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(v.IPv4))
		setIfNotEmpty(props, "ipv4_mask", v.IPv4MaskAddr)
		setIfNotEmpty(props, "state", v.Status)
		setIfNotEmpty(props, "admin_state", v.AdminStatus)
		ports, lags := splitPortRefs(splitPortList(v.Interfaces))
		if len(lags) > 0 {
			props["lags"] = lags
		}
		members, unresolved := resolvePorts(idx, serial, ports)
		if unresolved > 0 {
			props["unresolved_ports"] = unresolved
		}
		g.Properties = props
		g.AddMembers(members...)
		groups = append(groups, g)
	}
	return groups, skipped
}

// TransformGatewayUplinks maps a gateway's uplinks onto local
// interfaces: an uplink naming a known gateway port marks that port
// (returned in marked, by resource ID, with the uplink status) any
// other uplink becomes a network.interface contained by the gateway.
// No remote WAN endpoint is created: the source reports only the local
// side.
func (m *mapper) TransformGatewayUplinks(serial string, uplinks []GatewayUplink, idx *interfaceIndex) (res []sdk.Resource, conns []sdk.Connection, marked map[string]string, skipped int) {
	gwID := m.deviceID(serial)
	marked = map[string]string{}
	for _, u := range uplinks {
		if u.Name == "" {
			skipped++
			continue
		}
		if id, ok := idx.lookup(serial, u.Name); ok {
			marked[id] = u.Status
			continue
		}
		id := m.id(serial, "uplink", u.Name)
		r, err := sdk.NewResource(id, "network.interface", m.provider(u.ID))
		if err != nil {
			skipped++
			continue
		}
		r.Name = u.Name
		r.Status = mapDeviceStatus(u.Status)
		r.Properties = map[string]any{"device_serial": serial, "role": "uplink"}
		res = append(res, r)
		conns = append(conns, containsConnection(gwID, id, fmt.Sprintf("%s -> %s", serial, u.Name)))
	}
	return res, conns, marked, skipped
}

// neighborTypeSkip lists neighbor "type" values modeled elsewhere:
// clients (client resources) and stack peers (stack groups).
var neighborTypeSkip = map[string]bool{"Client": true, "Stack": true}

// neighborObservation is one row of a device's neighbor report.
type neighborObservation struct {
	LocalSerial  string
	LocalPort    string
	RemoteSerial string
	RemotePort   string
	RemoteName   string
	RemoteType   string
	Health       string
}

// endpoint is one end of a link: device serial and port name.
type endpoint struct{ serial, port string }

func (e endpoint) less(o endpoint) bool {
	if e.serial != o.serial {
		return e.serial < o.serial
	}
	return e.port < o.port
}

// neighborResolution is the output of resolveNeighbors.
type neighborResolution struct {
	Connections []sdk.Connection
	Stubs       []sdk.Resource
	Self        int
	Skipped     int
}

// resolveNeighbors turns the neighbor observations of a site into
// links (see the file comment). inSite reports whether a serial is a
// managed device of the document, ports resolves port names.
func (m *mapper) resolveNeighbors(obs []neighborObservation, inSite func(string) bool, ports *interfaceIndex) neighborResolution {
	var out neighborResolution
	type link struct {
		a, b     endpoint
		health   string
		remote   neighborObservation
		observed int
	}
	links := map[[2]endpoint]*link{}
	// Ends reported with a port by a complete observation, used to drop
	// a reverse report that lacks the remote port of the same link.
	complete := map[[2]string]bool{}
	var partial []neighborObservation
	add := func(o neighborObservation) {
		a, b := endpoint{o.LocalSerial, o.LocalPort}, endpoint{o.RemoteSerial, o.RemotePort}
		if b.less(a) {
			a, b = b, a
		}
		k := [2]endpoint{a, b}
		l := links[k]
		if l == nil {
			l = &link{a: a, b: b}
			links[k] = l
		}
		l.observed++
		if l.health == "" {
			l.health = o.Health
		}
		if !inSite(o.RemoteSerial) && l.remote.RemoteSerial == "" {
			l.remote = o
		}
	}
	for _, o := range obs {
		switch {
		case o.RemoteSerial == "" || o.LocalPort == "" || neighborTypeSkip[o.Type()]:
			out.Skipped++
		case o.RemoteSerial == o.LocalSerial:
			out.Self++
		case o.RemotePort == "":
			partial = append(partial, o)
		default:
			add(o)
			complete[[2]string{o.LocalSerial, o.LocalPort}] = true
			complete[[2]string{o.RemoteSerial, o.RemotePort}] = true
		}
	}
	for _, o := range partial {
		// The remote side already reported this link with both ports.
		if complete[[2]string{o.LocalSerial, o.LocalPort}] {
			continue
		}
		add(o)
	}

	keys := make([][2]endpoint, 0, len(links))
	for k := range links {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y [2]endpoint) int {
		if x[0] != y[0] {
			if x[0].less(y[0]) {
				return -1
			}
			return 1
		}
		if x[1].less(y[1]) {
			return -1
		}
		if y[1].less(x[1]) {
			return 1
		}
		return 0
	})
	stubSeen := map[string]bool{}
	for _, k := range keys {
		l := links[k]
		for _, e := range []endpoint{l.a, l.b} {
			if inSite(e.serial) || stubSeen[e.serial] {
				continue
			}
			stubSeen[e.serial] = true
			out.Stubs = append(out.Stubs, m.neighborStub(e.serial, l.remote))
		}
		src, dst := m.endpointID(l.a, inSite, ports), m.endpointID(l.b, inSite, ports)
		key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{
			Type: "network", Direction: "bidirectional", Source: src, Target: dst,
			Qualifiers: map[string]string{"ports": l.a.serial + ":" + l.a.port + "|" + l.b.serial + ":" + l.b.port},
		})
		c, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), "network", src, dst)
		if err != nil {
			continue
		}
		_ = c.SetDirection("bidirectional")
		c.Name = fmt.Sprintf("%s:%s <-> %s:%s", l.a.serial, l.a.port, l.b.serial, l.b.port)
		if l.health != "" {
			c.Status = mapHealthStatus(l.health)
		}
		props := map[string]any{"relation": "neighbor", "source_port": l.a.port, "observations": l.observed}
		setIfNotEmpty(props, "target_port", l.b.port)
		setIfNotEmpty(props, "health", l.health)
		c.Properties = props
		out.Connections = append(out.Connections, c)
	}
	return out
}

// Type returns the reported neighbor type.
func (o neighborObservation) Type() string { return o.RemoteType }

// endpointID resolves one link end: the port's interface resource when
// the device is in the document and the port is known, else the device.
func (m *mapper) endpointID(e endpoint, inSite func(string) bool, ports *interfaceIndex) string {
	if inSite(e.serial) && e.port != "" {
		if id, ok := ports.lookup(e.serial, e.port); ok {
			return id
		}
	}
	return m.deviceID(e.serial)
}

// neighborStub builds the observed placeholder of a neighbor that is
// not a managed device of the document. Its concrete class is unknown
// at this API surface, so it uses osiris.hpe.arubacentral.device with
// status "unknown".
func (m *mapper) neighborStub(serial string, o neighborObservation) sdk.Resource {
	r, _ := sdk.NewResource(m.deviceID(serial), "osiris.hpe.arubacentral.device", m.provider(serial))
	if o.RemoteSerial == serial {
		r.Name = o.RemoteName
	}
	r.Status = "unknown"
	props := map[string]any{"serial_number": serial, "observed_via": "neighbor"}
	if o.RemoteSerial == serial {
		setIfNotEmpty(props, "neighbor_type", o.RemoteType)
	}
	setIfNotEmpty(props, "mac_address", unmanagedDeviceMAC(serial))
	r.Properties = props
	return r
}

// unmanagedDeviceMAC derives a MAC address from an unmanaged neighbor
// serial of the form "tpd_<12 hex digits>", the form Central uses for
// third-party devices (the 12 digits are the device MAC without
// separators). Returns "" for any other serial.
func unmanagedDeviceMAC(serial string) string {
	hex, ok := strings.CutPrefix(serial, "tpd_")
	if !ok || len(hex) != 12 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(hex); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(hex[i : i+2])
	}
	return sdk.NormalizeMAC(b.String())
}
