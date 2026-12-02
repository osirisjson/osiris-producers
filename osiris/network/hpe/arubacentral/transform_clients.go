// transform_clients.go - Unified wired/wireless client transforms.
//
// Clients come from the connected-clients list. A client is identified
// by its normalized MAC address, an observed network identity rather
// than proof of a persistent physical device.
// Different mode by purpose with dedicated OSIRIS JSON purpose flags:
//
//   - documentation: the resource name is the MAC address; host name,
//     user name, operating system, manufacturer and authentication
//     type are never exported.
//   - audit: the resource name is the client or host name and those
//     fields are exported as properties.
//
// A client is connected to the managed device it reports
// (connectedDeviceSerial) by a "network" connection whose target is
// the reported port's interface when that port is known.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"go.osirisjson.org/producers/pkg/sdk"
)

// TransformClient converts a client into an
// osiris.hpe.arubacentral.client resource and, when its access device
// is in the document, the connection to it.
func (m *mapper) TransformClient(cl ClientDevice, inSite func(string) bool, ports *interfaceIndex) (sdk.Resource, *sdk.Connection, bool) {
	mac := sdk.NormalizeMAC(cl.MACAddress)
	if mac == "" {
		return sdk.Resource{}, nil, false
	}
	id := m.id("client", mac)
	prov := m.provider(firstNonEmpty(cl.ID, mac))
	prov.Site = cl.SiteName
	r, err := sdk.NewResource(id, "osiris.hpe.arubacentral.client", prov)
	if err != nil {
		return sdk.Resource{}, nil, false
	}
	r.Name = mac
	r.Status = mapDeviceStatus(cl.Status)
	r.State = cl.Status

	props := map[string]any{"mac_address": mac}
	setIfNotEmpty(props, "client_category", cl.ClientCategory)
	setIfNotEmpty(props, "client_connection_type", cl.ClientConnectionType)
	setIfNotEmpty(props, "site_id", cl.SiteID)
	setIfNotEmpty(props, "vlan_id", cl.VLANID)
	setIfNotEmpty(props, "vlan_name", cl.VLANName)
	setIfNotEmpty(props, "wlan_name", cl.WLANName)
	setIfNotEmpty(props, "wireless_band", cl.WirelessBand)
	setIfNotEmpty(props, "ipv4", sdk.NormalizeIP(cl.IPv4))
	setIfNotEmpty(props, "ipv6", sdk.NormalizeIP(cl.IPv6))
	setIfNotEmpty(props, "connected_device_serial", cl.ConnectedDeviceSerial)
	setIfNotEmpty(props, "connected_port", cl.Port)
	if m.audit() {
		r.Name = firstNonEmpty(cl.ClientName, cl.HostName, mac)
		setIfNotEmpty(props, "client_name", cl.ClientName)
		setIfNotEmpty(props, "host_name", cl.HostName)
		setIfNotEmpty(props, "user_name", cl.UserName)
		setIfNotEmpty(props, "client_function", cl.ClientFunction)
		setIfNotEmpty(props, "client_manufacturer", cl.ClientManufacturer)
		setIfNotEmpty(props, "client_vendor", cl.ClientVendor)
		setIfNotEmpty(props, "client_operating_system", cl.ClientOperatingSystem)
		setIfNotEmpty(props, "security_type", cl.AuthenticationType)
		setIfNotEmpty(props, "connected_at", cl.ConnectedAt)
	}
	r.Properties = props

	if cl.ConnectedDeviceSerial == "" || !inSite(cl.ConnectedDeviceSerial) {
		return r, nil, true
	}
	target := m.deviceID(cl.ConnectedDeviceSerial)
	if cl.Port != "" {
		if pid, ok := ports.lookup(cl.ConnectedDeviceSerial, cl.Port); ok {
			target = pid
		}
	}
	key := sdk.ConnectionCanonicalKey(sdk.ConnectionIDInput{
		Type: "network", Direction: "forward", Source: id, Target: target,
		Qualifiers: map[string]string{"port": cl.Port},
	})
	c, err := sdk.NewConnection(sdk.BuildConnectionID(key, 16), "network", id, target)
	if err != nil {
		return r, nil, true
	}
	_ = c.SetDirection("forward")
	c.Name = "connected via " + firstNonEmpty(cl.Port, cl.ConnectedDeviceSerial)
	c.Status = mapDeviceStatus(cl.Status)
	props2 := map[string]any{"relation": "attached"}
	setIfNotEmpty(props2, "port", cl.Port)
	c.Properties = props2
	return r, &c, true
}
