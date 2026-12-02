// transform_networks.go - Access point, AP port, AP tunnel, radio,
// BSSID, WLAN and swarm transforms.
//
// The OSIRIS JSON v1.0 resource taxonomy defines no wireless family,
// so access points, radios, BSSIDs and WLANs use the
// osiris.hpe.arubacentral.* namespaced types; every relationship
// between them is a core connection, so a consumer that knows none of
// these types can still traverse AP -> radio -> BSSID -> WLAN.
//
// Site closure: radios, BSSIDs and swarms are listed account-wide by
// Central, only those owned by an access point of the document are
// emitted. A WLAN is account-level configuration and is emitted only
// when an access point or BSSID of the document broadcasts it.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"fmt"

	"go.osirisjson.org/producers/pkg/sdk"
)

// TransformAccessPoint converts an access point into an
// osiris.hpe.arubacentral.accesspoint resource as still in OSIRIS JSON
// v1.0 there is no reference type for an access point.
func (m *mapper) TransformAccessPoint(ap AccessPoint) (sdk.Resource, bool) {
	if ap.SerialNumber == "" {
		return sdk.Resource{}, false
	}
	prov := m.deviceProvider(ap.SerialNumber, ap.Type, ap.Model, ap.FirmwareVersion, ap.SiteName)
	r, err := sdk.NewResource(m.deviceID(ap.SerialNumber), "osiris.hpe.arubacentral.accesspoint", prov)
	if err != nil {
		return sdk.Resource{}, false
	}
	r.Name = ap.DeviceName
	r.Status = mapDeviceStatus(ap.Status)
	r.State = ap.Status

	props := map[string]any{"serial_number": ap.SerialNumber}
	setIfNotEmpty(props, "site_id", ap.SiteID)
	setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(ap.IPv4))
	setIfNotEmpty(props, "ipv6", sdk.NormalizeIP(ap.IPv6))
	setIfNotEmpty(props, "public_ipv4", sdk.NormalizeIP(ap.PublicIPv4))
	setIfNotEmpty(props, "subnet_mask", ap.SubnetMask)
	setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(ap.MACAddress))
	setIfNotEmpty(props, "part_number", ap.PartNumber)
	setIfNotEmpty(props, "deployment", ap.Deployment)
	setIfNotEmpty(props, "device_function", ap.DeviceFunction)
	setIfNotEmpty(props, "role", ap.Role)
	setIfNotEmpty(props, "mesh_role", ap.MeshRole)
	setIfNotEmpty(props, "cluster_id", ap.ClusterID)
	setIfNotEmpty(props, "cluster_name", ap.ClusterName)
	setIfNotEmpty(props, "device_group_id", ap.DeviceGroupID)
	setIfNotEmpty(props, "device_group_name", ap.DeviceGroupName)
	setIfPresent(props, "client_count", ap.ClientCount)
	setIfPresent(props, "wlan_count", ap.WLANCount)
	setIfPresent(props, "cpu_utilization_pct", ap.CPUUtilization)
	setIfPresent(props, "memory_utilization_pct", ap.MemoryUtilization)
	setIfPresent(props, "power_consumption_watts", ap.PowerConsumption)
	if ap.UptimeInMillis > 0 {
		props["uptime_seconds"] = ap.UptimeInMillis / 1000
	}
	r.Properties = props
	return r, true
}

// TransformAPPorts converts an AP's wired ports into network.interface
// resources contained by the AP, indexed in idx by port name.
func (m *mapper) TransformAPPorts(serial string, ports []APPort, idx *interfaceIndex) (res []sdk.Resource, conns []sdk.Connection, skipped int) {
	apID := m.deviceID(serial)
	for _, p := range ports {
		if p.Name == "" {
			skipped++
			continue
		}
		id := m.id(serial, "port", p.Name)
		r, err := sdk.NewResource(id, "network.interface", m.provider(p.ID))
		if err != nil {
			skipped++
			continue
		}
		r.Name = p.Name
		r.Status = mapDeviceStatus(p.Status)
		props := map[string]any{"device_serial": serial}
		setIfNotEmpty(props, "connector", p.Connector)
		setIfNotEmpty(props, "duplex", p.Duplex)
		setIfNotEmpty(props, "speed", p.Speed)
		setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(p.MACAddress))
		setIfNotEmpty(props, "native_vlan", p.NativeVlan)
		setIfNotEmpty(props, "allowed_vlan", p.AllowedVlan)
		setIfNotEmpty(props, "access_vlan", p.AccessVlan)
		setIfNotEmpty(props, "vlan_mode", p.VlanMode)
		r.Properties = props
		idx.add(serial, p.Name, id)
		res = append(res, r)
		conns = append(conns, containsConnection(apID, id, fmt.Sprintf("%s -> %s", serial, p.Name)))
	}
	return res, conns, skipped
}

// tunnelConnectionType is the connection type of an AP tunnel: a
// logical overlay to a tunnel destination, not a physical path.
const tunnelConnectionType = "osiris.hpe.arubacentral.tunnel"

// TransformAPTunnels converts an AP's tunnels into tunnel connections.
// The destination is the gateway of the document whose MAC address
// matches the tunnel's destination MAC; otherwise an
// osiris.hpe.arubacentral.tunnelendpoint placeholder keyed by the
// destination MAC, else IP address, else name. The connection is
// qualified by the tunnel ID (else its name), so several tunnels to
// one destination stay distinct.
func (m *mapper) TransformAPTunnels(serial string, tunnels []APTunnel, gatewayByMAC map[string]string) (conns []sdk.Connection, stubs []sdk.Resource, skipped int) {
	apID := m.deviceID(serial)
	for _, t := range tunnels {
		tunnelKey := firstNonEmpty(t.TunnelID, t.TunnelName)
		mac := sdk.NormalizeMAC(t.DestinationMACAddress)
		ip := sdk.NormalizeIP(t.DestinationIPAddress)
		destKey := firstNonEmpty(mac, ip, t.DestinationName)
		if tunnelKey == "" || destKey == "" {
			skipped++
			continue
		}
		destID, managed := gatewayByMAC[mac]
		if mac == "" || !managed {
			destID = m.id("tunnel-endpoint", destKey)
			stub, err := sdk.NewResource(destID, "osiris.hpe.arubacentral.tunnelendpoint", m.provider(""))
			if err != nil {
				skipped++
				continue
			}
			stub.Name = firstNonEmpty(t.DestinationName, ip, mac)
			stub.Status = "unknown"
			props := map[string]any{"observed_via": "ap_tunnel"}
			setIfNotEmpty(props, "ipv4", ip)
			setIfNotEmpty(props, "mac_address", mac)
			setIfNotEmpty(props, "destination_name", t.DestinationName)
			stub.Properties = props
			stubs = append(stubs, stub)
		}
		key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{
			Type: tunnelConnectionType, Direction: "forward", Source: apID, Target: destID,
			Qualifiers: map[string]string{"tunnel": tunnelKey},
		})
		c, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), tunnelConnectionType, apID, destID)
		if err != nil {
			skipped++
			continue
		}
		_ = c.SetDirection("forward")
		c.Name = firstNonEmpty(t.TunnelName, t.TunnelID)
		c.Status = mapDeviceStatus(t.Status)
		props := map[string]any{}
		setIfNotEmpty(props, "tunnel_id", t.TunnelID)
		setIfNotEmpty(props, "crypto_type", t.CryptoType)
		setIfNotEmpty(props, "encapsulation_type", t.EncapsulationType)
		setIfNotEmpty(props, "source_ipv4", sdk.NormalizeIP(t.SourceIPAddress))
		props["active"] = t.Active
		c.Properties = props
		conns = append(conns, c)
	}
	return conns, stubs, skipped
}

// wlanCatalog resolves WLAN references to WLAN identities. A WLAN is
// identified by its native ID, which the account WLAN list and the
// per-AP WLAN rows share, so renaming a WLAN keeps its identity. BSSID
// and client records carry only the WLAN name; a name resolves when it
// names exactly one WLAN of the account list. When the account list is
// unavailable, a reference with no resolvable ID falls back to a
// name-keyed identity (wlan-name/<name>).
type wlanCatalog struct {
	byID      map[string]APWLAN
	nameToIDs map[string][]string
	available bool
}

func newWLANCatalog(wlans []APWLAN, available bool) *wlanCatalog {
	c := &wlanCatalog{byID: map[string]APWLAN{}, nameToIDs: map[string][]string{}, available: available}
	for _, w := range wlans {
		if w.ID == "" {
			continue
		}
		if _, dup := c.byID[w.ID]; dup {
			continue
		}
		c.byID[w.ID] = w
		if w.WLANName != "" {
			c.nameToIDs[w.WLANName] = append(c.nameToIDs[w.WLANName], w.ID)
		}
	}
	return c
}

// Reasons a WLAN reference does not resolve.
const (
	wlanUnresolvedAmbiguous = "WLAN name shared by several WLANs"
	wlanUnresolvedUnknown   = "WLAN absent from the account WLAN list"
)

// resolve returns the resource ID of the WLAN referenced by a native
// ID and/or name, the account record when known and a reason when the
// reference cannot be resolved.
func (c *wlanCatalog) resolve(m *mapper, id, name string) (resID string, rec *APWLAN, reason string) {
	if w, ok := c.byID[id]; ok && id != "" {
		return m.id("wlan", id), &w, ""
	}
	switch ids := c.nameToIDs[name]; {
	case len(ids) == 1:
		w := c.byID[ids[0]]
		return m.id("wlan", ids[0]), &w, ""
	case len(ids) > 1:
		return "", nil, wlanUnresolvedAmbiguous
	}
	if !c.available && name != "" {
		return m.id("wlan-name", name), nil, ""
	}
	return "", nil, wlanUnresolvedUnknown
}

// TransformWLAN converts a WLAN record into an
// osiris.hpe.arubacentral.wlan resource with resource ID resID.
func (m *mapper) TransformWLAN(resID string, w APWLAN) (sdk.Resource, bool) {
	if resID == "" || w.WLANName == "" {
		return sdk.Resource{}, false
	}
	r, err := sdk.NewResource(resID, "osiris.hpe.arubacentral.wlan", m.provider(w.ID))
	if err != nil {
		return sdk.Resource{}, false
	}
	r.Name = w.WLANName
	r.Status = mapDeviceStatus(w.Status)
	r.State = w.Status
	props := map[string]any{"wlan_name": w.WLANName}
	setIfNotEmpty(props, "security", w.Security)
	setIfNotEmpty(props, "security_level", w.SecurityLevel)
	setIfNotEmpty(props, "band", w.Band)
	setIfNotEmpty(props, "vlan", w.VLAN)
	setIfNotEmpty(props, "wlan_type", w.Type)
	r.Properties = props
	return r, true
}

// broadcastConnection builds the "network" connection from a
// broadcaster (AP or BSSID) to the WLAN it serves, qualified by band.
func broadcastConnection(sourceID, wlanID, wlanName, band, status, vlan string) (sdk.Connection, bool) {
	key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{
		Type: "network", Direction: "forward", Source: sourceID, Target: wlanID,
		Qualifiers: map[string]string{"band": band},
	})
	c, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), "network", sourceID, wlanID)
	if err != nil {
		return sdk.Connection{}, false
	}
	_ = c.SetDirection("forward")
	c.Name = "broadcasts " + wlanName
	if status != "" {
		c.Status = mapDeviceStatus(status)
	}
	props := map[string]any{"relation": "broadcasts"}
	setIfNotEmpty(props, "band", band)
	setIfNotEmpty(props, "vlan", vlan)
	c.Properties = props
	return c, true
}

// wlanRef is a resolved WLAN reference: its resource ID and the record
// to build the resource from (the account record, else the referencing
// row).
type wlanRef struct {
	resID string
	rec   APWLAN
}

// TransformAPWLANConnections returns the broadcast connections of an AP
// and the WLANs they reference, unresolved counts rows whose WLAN
// could not be resolved, by reason.
func (m *mapper) TransformAPWLANConnections(serial string, apWLANs []APWLAN, cat *wlanCatalog) (conns []sdk.Connection, refs []wlanRef, unresolved map[string]int) {
	apID := m.deviceID(serial)
	unresolved = map[string]int{}
	for _, w := range apWLANs {
		resID, rec, reason := cat.resolve(m, w.ID, w.WLANName)
		if reason != "" {
			unresolved[reason]++
			continue
		}
		if rec == nil {
			rec = &w
		}
		if c, ok := broadcastConnection(apID, resID, rec.WLANName, w.Band, w.Status, w.VLAN); ok {
			conns = append(conns, c)
			refs = append(refs, wlanRef{resID: resID, rec: *rec})
		}
	}
	return conns, refs, unresolved
}

// radioResourceID is the resource ID of an AP radio.
func (m *mapper) radioResourceID(serial string, number int) string {
	return m.id(serial, "radio", itoa(number))
}

// TransformRadio converts a radio of an AP of the document into an
// osiris.hpe.arubacentral.radio resource contained by the AP. A radio
// without a radio number cannot be identified and is rejected.
func (m *mapper) TransformRadio(radio Radio) (sdk.Resource, sdk.Connection, bool) {
	if radio.SerialNumber == "" || radio.RadioNumber == nil {
		return sdk.Resource{}, sdk.Connection{}, false
	}
	n := *radio.RadioNumber
	id := m.radioResourceID(radio.SerialNumber, n)
	r, err := sdk.NewResource(id, "osiris.hpe.arubacentral.radio", m.provider(radio.ID))
	if err != nil {
		return sdk.Resource{}, sdk.Connection{}, false
	}
	r.Name = fmt.Sprintf("%s radio %d", firstNonEmpty(radio.DeviceName, radio.SerialNumber), n)
	r.Status = mapDeviceStatus(radio.Status)
	r.State = radio.Status
	props := map[string]any{"device_serial": radio.SerialNumber, "radio_number": n}
	setIfNotEmpty(props, "band", radio.Band)
	setIfNotEmpty(props, "radio_type", radio.RadioType)
	setIfNotEmpty(props, "antenna", radio.Antenna)
	setIfNotEmpty(props, "spatial_stream", radio.SpatialStream)
	setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(radio.MACAddress))
	setIfPresent(props, "client_count", radio.ClientCount)
	r.Properties = props
	return r, containsConnection(m.deviceID(radio.SerialNumber), id, r.Name), true
}

// TransformBSSID converts a BSSID of a radio of the document into an
// osiris.hpe.arubacentral.bssid resource contained by its radio, plus
// its broadcast connection to its WLAN. The BSSID is identified by its
// normalized MAC address; a BSSID that is not a valid MAC or whose
// radio is unknown is rejected.
func (m *mapper) TransformBSSID(b BSSID, radioExists func(string) bool, cat *wlanCatalog) (res sdk.Resource, conns []sdk.Connection, ref *wlanRef, unresolved string, ok bool) {
	mac := sdk.NormalizeMAC(b.BSSID)
	if mac == "" || b.SerialNumber == "" || b.RadioNumber == nil {
		return sdk.Resource{}, nil, nil, "", false
	}
	radioID := m.radioResourceID(b.SerialNumber, *b.RadioNumber)
	if !radioExists(radioID) {
		return sdk.Resource{}, nil, nil, "", false
	}
	id := m.id("bssid", mac)
	r, err := sdk.NewResource(id, "osiris.hpe.arubacentral.bssid", m.provider(mac))
	if err != nil {
		return sdk.Resource{}, nil, nil, "", false
	}
	r.Name = mac
	r.Status = "unknown"
	props := map[string]any{"bssid": mac, "device_serial": b.SerialNumber, "radio_number": *b.RadioNumber}
	setIfNotEmpty(props, "mac_address", sdk.NormalizeMAC(b.MACAddress))
	setIfNotEmpty(props, "radio_mac_address", sdk.NormalizeMAC(b.RadioMACAddress))
	setIfNotEmpty(props, "wlan_name", b.WLANName)
	setIfPresent(props, "client_count", b.ClientCount)
	r.Properties = props
	conns = append(conns, containsConnection(radioID, id, mac))
	if b.WLANName != "" {
		resID, rec, reason := cat.resolve(m, "", b.WLANName)
		if reason != "" {
			return r, conns, nil, reason, true
		}
		if rec == nil {
			rec = &APWLAN{WLANName: b.WLANName}
		}
		if c, ok := broadcastConnection(id, resID, b.WLANName, "", "", ""); ok {
			conns = append(conns, c)
			ref = &wlanRef{resID: resID, rec: *rec}
		}
	}
	return r, conns, ref, "", true
}

// swarmKey returns the native key of a swarm: clusterId, else id.
func swarmKey(s Swarm) string { return firstNonEmpty(s.ClusterID, s.ID) }

// TransformSwarm converts an AP swarm into an
// osiris.hpe.arubacentral.swarm group whose members are the access
// points of the document reporting the swarm's cluster ID.
func (m *mapper) TransformSwarm(s Swarm, memberSerials []string) (sdk.Group, bool) {
	key := swarmKey(s)
	if key == "" || len(memberSerials) == 0 {
		return sdk.Group{}, false
	}
	g, err := sdk.NewGroup(m.groupID("osiris.hpe.arubacentral.swarm", key), "osiris.hpe.arubacentral.swarm")
	if err != nil {
		return sdk.Group{}, false
	}
	g.Name = firstNonEmpty(s.ClusterName, key)
	props := map[string]any{"cluster_id": key}
	setIfNotEmpty(props, "conductor_device_name", s.ConductorDeviceName)
	setIfNotEmpty(props, "conductor_serial", s.ConductorSerialNumber)
	setIfNotEmpty(props, "firmware_version", s.FirmwareVersion)
	g.Properties = props
	for _, serial := range memberSerials {
		g.AddMembers(m.deviceID(serial))
	}
	return g, true
}
