// client.go - Aruba Central API endpoint catalog for the HPE Aruba
// Networking Central OSIRIS JSON producer: the response types and one
// method per called endpoint.
//
// Every method names its endpoint by path template (the key used in
// collection outcomes and request statistics) and uses the pagination
// mode documented for that endpoint by the New Central API reference:
// cursor ("next") for top-level monitoring lists and per-AP lists,
// offset for switch sub-resources and network-config lists, a single
// response for detail endpoints. Request execution, retries and
// pagination mechanics live in transport.go.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// --- Response types --------------------------------------------------
// Field names and JSON tags mirror the Aruba Central
// network-monitoring/v1 response shapes.

// Switch is a "GET /network-monitoring/v1/switches" list item.
type Switch struct {
	ID              string        `json:"id"`
	Kind            string        `json:"_kind"`
	Deployment      string        `json:"deployment"`
	DeviceName      string        `json:"deviceName"`
	FirmwareVersion string        `json:"firmwareVersion"`
	IPv4            string        `json:"ipv4"`
	IPv6            string        `json:"ipv6"`
	JNumber         string        `json:"jNumber"`
	LastSeenAt      int64         `json:"lastSeenAt"`
	MACAddress      string        `json:"macAddress"`
	Model           string        `json:"model"`
	PublicIP        string        `json:"publicIp"`
	SerialNumber    string        `json:"serialNumber"`
	SiteID          string        `json:"siteId"`
	SiteName        string        `json:"siteName"`
	StackID         string        `json:"stackId"`
	StackMemberID   int           `json:"stackMemberId"`
	Status          string        `json:"status"`
	SwitchRole      string        `json:"switchRole"`
	SwitchType      string        `json:"switchType"`
	Type            string        `json:"type"`
	UptimeInMillis  int64         `json:"uptimeInMillis"`
	SwitchTrends    []SwitchTrend `json:"switchTrends"`
}

// SwitchTrend is the embedded latest-sample telemetry on a Switch.
type SwitchTrend struct {
	CPUUtilization        *float64 `json:"cpuUtilization"`
	MemoryUtilization     *float64 `json:"memoryUtilization"`
	PoEAvailable          float64  `json:"poeAvailable"`
	PoEConsumption        float64  `json:"poeConsumption"`
	PowerConsumption      *float64 `json:"powerConsumption"`
	SystemTemperature     *float64 `json:"systemTemperature"`
	TotalPowerConsumption float64  `json:"totalPowerConsumption"`
	Usage                 float64  `json:"usage"`
}

// SwitchInterface is a "GET /switches/{serial}/interfaces" list item.
type SwitchInterface struct {
	ID              string   `json:"id"`
	SerialNumber    string   `json:"serialNumber"`
	Name            string   `json:"name"`
	Index           int      `json:"index"`
	PortIndex       int      `json:"portIndex"`
	Description     string   `json:"description"`
	Alias           string   `json:"alias"`
	AdminStatus     string   `json:"adminStatus"`
	OperStatus      string   `json:"operStatus"`
	Status          string   `json:"status"`
	Connector       string   `json:"connector"`
	Duplex          string   `json:"duplex"`
	Speed           *int     `json:"speed"`
	MTU             *int     `json:"mtu"`
	IPv4            string   `json:"ipv4"`
	NativeVlan      *int     `json:"nativeVlan"`
	AllowedVlans    []string `json:"allowedVlans"`
	Lag             string   `json:"lag"`
	Module          string   `json:"module"`
	PoEStatus       string   `json:"poeStatus"`
	PoEClass        string   `json:"poeClass"`
	Neighbour       string   `json:"neighbour"`
	NeighbourSerial string   `json:"neighbourSerial"`
	NeighbourPort   string   `json:"neighbourPort"`
	NeighbourHealth string   `json:"neighbourHealth"`
}

// SwitchVLAN is a "GET /switches/{serial}/vlans" list item.
type SwitchVLAN struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Status        string   `json:"status"`
	IPv4          string   `json:"ipv4"`
	Interfaces    []string `json:"interfaces"`
	TaggedPorts   []string `json:"taggedPorts"`
	UntaggedPorts []string `json:"untaggedPorts"`
	Voice         string   `json:"voice"`
}

// SwitchHardware is "GET /switches/{serial}/hardware-categories" item.
type SwitchHardware struct {
	ID            string             `json:"id"`
	Model         string             `json:"model"`
	Role          string             `json:"role"`
	SerialNumber  string             `json:"serialNumber"`
	StackMemberID int                `json:"stackMemberId"`
	Status        string             `json:"status"`
	CPU           SwitchHealthStatus `json:"cpu"`
	Memory        SwitchHealthStatus `json:"memory"`
	Temperature   SwitchHealthStatus `json:"temperature"`
	Fans          SwitchComponentSet `json:"fans"`
	PowerSupplies SwitchComponentSet `json:"powerSupplies"`
}

// SwitchHealthStatus is a simple {health} status block used
// across hardware categories.
type SwitchHealthStatus struct {
	Health string `json:"health"`
}

// SwitchComponentSet describes redundant component group (fans, PSUs).
type SwitchComponentSet struct {
	Health     string `json:"health"`
	TotalCount int    `json:"totalCount"`
	UpCount    int    `json:"upCount"`
	FailedIDs  []int  `json:"failedIds"`
}

// SwitchLAG is a "GET /switches/{serial}/lag" list item.
type SwitchLAG struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Ports []string `json:"ports"`
}

// StackMembers is the "GET /stack/{serial}/members"
// response (a bare object, not a list).
type StackMembers struct {
	ID        string             `json:"id"`
	StackType string             `json:"stackType"`
	Topology  string             `json:"topology"`
	Members   []StackMember      `json:"members"`
	PortLinks []StackPortLinkSet `json:"portLinks"`
}

// StackMember is one chassis participating in a switch stack.
type StackMember struct {
	SerialNumber  string `json:"serialNumber"`
	MACAddress    string `json:"macAddress"`
	Model         string `json:"model"`
	JNumber       string `json:"jNumber"`
	StackMemberID int    `json:"stackMemberId"`
	SwitchRole    string `json:"switchRole"`
	Status        string `json:"status"`
	Health        string `json:"health"`
}

// StackPortLinkSet groups the inter-member links reported
// by one stack member.
type StackPortLinkSet struct {
	SerialNumber string          `json:"serialNumber"`
	Links        []StackPortLink `json:"links"`
}

// StackPortLink is a single inter-member stacking link.
type StackPortLink struct {
	Name         string `json:"name"`
	PeerMemberID int    `json:"peerMemberId"`
	PeerPort     string `json:"peerPort"`
	Serial       string `json:"serial"`
	Speed        int    `json:"speed"`
	Status       string `json:"status"`
	ErrorReason  string `json:"errorReason"`
}

// SwitchVSX is the "GET /switches/{serial}/vsx" response
// (a bare object, not a list).
type SwitchVSX struct {
	Role              string `json:"role"`
	PeerRole          string `json:"peerRole"`
	VSXPeerSerial     string `json:"vsxPeerSerial"`
	VSXPeerSiteID     string `json:"vsxPeerSiteId"`
	VSXPeerName       string `json:"vsxPeerName"`
	ISLPort           string `json:"islPort"`
	PeerISLPort       string `json:"peerIslPort"`
	KeepaliveStatus   string `json:"keepaliveStatus"`
	KeepaliveHealth   string `json:"keepaliveHealth"`
	ConfigSyncDisable bool   `json:"configSyncDisable"`
	VSXHealth         struct {
		Health            string `json:"health"`
		HealthDescription string `json:"healthDescription"`
	} `json:"vsxHealth"`
}

// AccessPoint is a "GET /network-monitoring/v1/aps" list item.
type AccessPoint struct {
	ID                string   `json:"id"`
	SerialNumber      string   `json:"serialNumber"`
	DeviceName        string   `json:"deviceName"`
	MACAddress        string   `json:"macAddress"`
	Model             string   `json:"model"`
	PartNumber        string   `json:"partNumber"`
	FirmwareVersion   string   `json:"firmwareVersion"`
	Deployment        string   `json:"deployment"`
	DeviceFunction    string   `json:"deviceFunction"`
	Role              string   `json:"role"`
	MeshRole          string   `json:"meshRole"`
	Status            string   `json:"status"`
	IPv4              string   `json:"ipv4"`
	IPv6              string   `json:"ipv6"`
	PublicIPv4        string   `json:"publicIpv4"`
	SubnetMask        string   `json:"subnetMask"`
	SiteID            string   `json:"siteId"`
	SiteName          string   `json:"siteName"`
	ClusterID         string   `json:"clusterId"`
	ClusterName       string   `json:"clusterName"`
	DeviceGroupID     string   `json:"deviceGroupId"`
	DeviceGroupName   string   `json:"deviceGroupName"`
	ClientCount       *int     `json:"clientCount"`
	WLANCount         *int     `json:"wlanCount"`
	CPUUtilization    *float64 `json:"cpuUtilization"`
	MemoryUtilization *float64 `json:"memoryUtilization"`
	PowerConsumption  *float64 `json:"powerConsumption"`
	UptimeInMillis    int64    `json:"uptimeInMillis"`
	Type              string   `json:"type"`
}

// Gateway is a "GET /network-monitoring/v1/gateways" list item.
type Gateway struct {
	ID                string   `json:"id"`
	SerialNumber      string   `json:"serialNumber"`
	DeviceName        string   `json:"deviceName"`
	MACAddress        string   `json:"macAddress"`
	MACRange          string   `json:"macRange"`
	Model             string   `json:"model"`
	FirmwareVersion   string   `json:"firmwareVersion"`
	DeviceFunction    string   `json:"deviceFunction"`
	Role              string   `json:"role"`
	Mode              string   `json:"mode"`
	Status            string   `json:"status"`
	IPAddress         string   `json:"ipAddress"`
	SiteID            string   `json:"siteId"`
	SiteName          string   `json:"siteName"`
	ClusterName       string   `json:"clusterName"`
	CPUUtilization    *float64 `json:"cpuUtilization"`
	MemoryUtilization *float64 `json:"memoryUtilization"`
	RebootReason      string   `json:"rebootReason"`
	UptimeInMillis    int64    `json:"uptimeInMillis"`
	Type              string   `json:"type"`
}

// APPort is a "GET /aps/{serial}/ports" list item.
type APPort struct {
	ID          string `json:"id"`
	Serial      string `json:"_serial"`
	Name        string `json:"name"`
	PortIndex   int    `json:"portIndex"`
	Status      string `json:"status"`
	Connector   string `json:"connector"`
	Duplex      string `json:"duplex"`
	Speed       string `json:"speed"`
	MACAddress  string `json:"macAddress"`
	NativeVlan  string `json:"nativeVlan"`
	AllowedVlan string `json:"allowedVlan"`
	AccessVlan  string `json:"accessVlan"`
	VlanMode    string `json:"vlanMode"`
}

// APTunnel is a "GET /aps/{serial}/tunnels" list item.
type APTunnel struct {
	ID                    string `json:"id"`
	Serial                string `json:"_serial"`
	TunnelID              string `json:"tunnelId"`
	TunnelName            string `json:"tunnelName"`
	Active                bool   `json:"active"`
	Status                string `json:"status"`
	CryptoType            string `json:"cryptoType"`
	EncapsulationType     string `json:"encapsulationType"`
	SourceIPAddress       string `json:"sourceIpAddress"`
	DestinationIPAddress  string `json:"destinationIpAddress"`
	DestinationMACAddress string `json:"destinationMacAddress"`
	DestinationName       string `json:"destinationName"`
	LastChangeReason      string `json:"lastChangeReason"`
	UptimeInMillis        int64  `json:"uptimeInMillis"`
}

// APWLAN is a "GET /aps/{serial}/wlans" or top-level
// "GET /wlans" list item.
type APWLAN struct {
	ID            string `json:"id"`
	Serial        string `json:"_serial"`
	WLANName      string `json:"wlanName"`
	Band          string `json:"band"`
	Security      string `json:"security"`
	SecurityLevel string `json:"securityLevel"`
	Status        string `json:"status"`
	VLAN          string `json:"vlan"`
	Type          string `json:"type"`
}

// Radio is a "GET /network-monitoring/v1/radios" list item.
type Radio struct {
	ID                 string `json:"id"`
	SerialNumber       string `json:"serialNumber"`
	DeviceName         string `json:"deviceName"`
	SiteID             string `json:"siteId"`
	SiteName           string `json:"siteName"`
	MACAddress         string `json:"macAddress"`
	RadioNumber        *int   `json:"radioNumber"`
	RadioType          string `json:"radioType"`
	Band               string `json:"band"`
	Antenna            string `json:"antenna"`
	SpatialStream      string `json:"spatialStream"`
	Status             string `json:"status"`
	ClientCount        *int   `json:"clientCount"`
	ChannelChangeCount int    `json:"channelChangeCount"`
	PowerChangeCount   int    `json:"powerChangeCount"`
}

// BSSID is a "GET /network-monitoring/v1/bssids" list item.
type BSSID struct {
	ID              string `json:"id"`
	BSSID           string `json:"bssid"`
	MACAddress      string `json:"macAddress"`
	RadioMACAddress string `json:"radioMacAddress"`
	RadioNumber     *int   `json:"radioNumber"`
	WLANName        string `json:"wlanName"`
	DeviceName      string `json:"deviceName"`
	SerialNumber    string `json:"serialNumber"`
	SiteID          string `json:"siteId"`
	SiteName        string `json:"siteName"`
	ClusterID       string `json:"clusterId"`
	ClientCount     *int   `json:"clientCount"`
}

// Swarm is a "GET /network-monitoring/v1/swarms"
// list item (IAP mesh cluster).
type Swarm struct {
	ID                    string `json:"id"`
	ClusterID             string `json:"clusterId"`
	ClusterName           string `json:"clusterName"`
	ConductorDeviceName   string `json:"conductorDeviceName"`
	ConductorSerialNumber string `json:"conductorSerialNumber"`
	FirmwareVersion       string `json:"firmwareVersion"`
	IPv4                  string `json:"ipv4"`
	IPv6                  string `json:"ipv6"`
	PublicIPAddress       string `json:"publicIpAddress"`
	SiteID                string `json:"siteId"`
	SiteName              string `json:"siteName"`
}

// GatewayUplink is a "GET /gateways/{serial}/uplinks" list item.
type GatewayUplink struct {
	ID     string `json:"id"`
	Serial string `json:"_serial"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// GatewayVLAN is a "GET /gateways/{serial}/vlans" list item.
type GatewayVLAN struct {
	ID           string `json:"id"`
	Serial       string `json:"_serial"`
	Name         string `json:"name"`
	VLANID       int    `json:"vlanId"`
	VLANType     string `json:"vlanType"`
	Status       string `json:"status"`
	AdminStatus  string `json:"adminStatus"`
	IPv4         string `json:"ipv4"`
	IPv4MaskAddr string `json:"ipv4MaskAddr"`
	Interfaces   string `json:"interfaces"`
}

// GatewayPort is a "GET /gateways/{serial}/ports" list item.
type GatewayPort struct {
	ID            string `json:"id"`
	Serial        string `json:"_serial"`
	Name          string `json:"name"`
	PortNumber    string `json:"portNumber"`
	PortType      string `json:"portType"`
	ConnectorType string `json:"connectorType"`
	AdminState    string `json:"adminState"`
	OperState     string `json:"operState"`
	Health        string `json:"health"`
	Speed         string `json:"speed"`
	Duplex        string `json:"duplex"`
	MACAddress    string `json:"macAddress"`
	VLAN          string `json:"vlan"`
}

// ClientDevice is a "GET /network-monitoring/v1/clients" list item: one
// end-user device on the network (unified wired + wireless client)
type ClientDevice struct {
	ID                    string `json:"id"`
	MACAddress            string `json:"macAddress"`
	HostName              string `json:"hostName"`
	UserName              string `json:"userName"`
	ClientName            string `json:"clientName"`
	ClientCategory        string `json:"clientCategory"`
	ClientConnectionType  string `json:"clientConnectionType"`
	ClientFunction        string `json:"clientFunction"`
	ClientManufacturer    string `json:"clientManufacturer"`
	ClientOperatingSystem string `json:"clientOperatingSystem"`
	ClientVendor          string `json:"clientVendor"`
	AuthenticationType    string `json:"authenticationType"`
	ConnectedAt           string `json:"connectedAt"`
	LastSeenAt            string `json:"lastSeenAt"`
	ConnectedDeviceSerial string `json:"connectedDeviceSerial"`
	ConnectedDeviceType   string `json:"connectedDeviceType"`
	ConnectedTo           string `json:"connectedTo"`
	Port                  string `json:"port"`
	Status                string `json:"status"`
	SiteID                string `json:"siteId"`
	SiteName              string `json:"siteName"`
	VLANID                string `json:"vlanId"`
	VLANName              string `json:"vlanName"`
	WLANName              string `json:"wlanName"`
	WirelessBand          string `json:"wirelessBand"`
	IPv4                  string `json:"ipv4"`
	IPv6                  string `json:"ipv6"`
}

// Neighbor is a "GET /network-monitoring/v1/neighbours/{serial}"
// list item (LLDP/CDP-like adjacency).
type Neighbor struct {
	Serial       string `json:"_serial"`
	MemberSerial string `json:"memberSerial"`
	Health       string `json:"health"`
	LocalPort    string `json:"localPort"`
	Name         string `json:"name"`
	RemoteSerial string `json:"serial"`
	SiteID       string `json:"siteId"`
	SiteName     string `json:"siteName"`
	ToPort       string `json:"toPort"`
	Type         string `json:"type"`
}

// Site is a scope-management site object.
type Site struct {
	ID          string   `json:"id"`
	ScopeID     string   `json:"scopeId"`
	ScopeName   string   `json:"scopeName"`
	Address     string   `json:"address"`
	City        string   `json:"city"`
	State       string   `json:"state"`
	Country     string   `json:"country"`
	Zipcode     string   `json:"zipcode"`
	Latitude    *float64 `json:"latitude"`
	Longitude   *float64 `json:"longitude"`
	DeviceCount *int     `json:"deviceCount"`
	Timezone    struct {
		TimezoneID   string `json:"timezoneId"`
		TimezoneName string `json:"timezoneName"`
		RawOffset    int    `json:"rawOffset"`
	} `json:"timezone"`
}

// DeviceGroup is a "GET /network-config/v1/device-groups" list.
type DeviceGroup struct {
	ID          string `json:"id"`
	ScopeID     string `json:"scopeId"`
	ScopeName   string `json:"scopeName"`
	Description string `json:"description"`
	DeviceCount *int   `json:"deviceCount"`
	IsIap8x     bool   `json:"isIap8x"`
	Type        string `json:"type"`
}

// ConfigHealthSummary is a per-device configuration compliance summary.
type ConfigHealthSummary struct {
	Serial              string `json:"serial"`
	Name                string `json:"name"`
	Model               string `json:"model"`
	Deployment          string `json:"deployment"`
	DeviceFunction      string `json:"deviceFunction"`
	DeviceGroupName     string `json:"deviceGroupName"`
	SiteName            string `json:"siteName"`
	ConfigStatus        string `json:"configStatus"`
	TopPriorityIssue    string `json:"topPriorityIssue"`
	RecommendedAction   string `json:"recommendedAction"`
	LastConfigTimestamp string `json:"lastConfigTimestamp"`
}

// ConfigHealthIssue is a per-device active configuration
// issue list (arrays may all be empty).
type ConfigHealthIssue struct {
	ConfigPullFailures []map[string]any `json:"configPullFailures"`
	ConfigPushFailures []map[string]any `json:"configPushFailures"`
	InvalidConfig      []map[string]any `json:"invalidConfig"`
	FilteredConfig     []map[string]any `json:"filteredConfig"`
}

// healthGroups is a health breakdown: device or site counts per health
// grade (e.g. Good, Fair, Poor).
type healthGroups struct {
	Groups []struct {
		Name  string `json:"name"`
		Value *int   `json:"value"`
	} `json:"groups"`
}

// counts returns the breakdown as grade -> count, skipping unnamed or
// absent entries.
func (h healthGroups) counts() map[string]int {
	out := map[string]int{}
	for _, g := range h.Groups {
		if g.Name != "" && g.Value != nil {
			out[g.Name] = *g.Value
		}
	}
	return out
}

// SiteHealth is a "GET /network-monitoring/v1/sites-health" list item:
// id is the site identifier; health, device and client health are
// counts per grade.
type SiteHealth struct {
	ID       string       `json:"id"`
	SiteName string       `json:"siteName"`
	Health   healthGroups `json:"health"`
	Devices  struct {
		Count  *int         `json:"count"`
		Health healthGroups `json:"health"`
	} `json:"devices"`
	Clients struct {
		Count  *int         `json:"count"`
		Health healthGroups `json:"health"`
	} `json:"clients"`
	Alerts struct {
		TotalCount *int `json:"totalCount"`
	} `json:"alerts"`
}

// SiteDeviceHealth is a "GET /network-monitoring/v1/sites-device-health"
// list item: per device type (e.g. Access Points), counts per grade.
type SiteDeviceHealth struct {
	ID          string `json:"id"`
	SiteName    string `json:"siteName"`
	DeviceTypes []struct {
		Name   string       `json:"name"`
		Health healthGroups `json:"health"`
	} `json:"deviceTypes"`
}

// Endpoint path templates. They are the stable endpoint keys of the
// collection outcome report and request statistics.
const (
	epSites             = "/network-config/v1/sites"
	epDeviceGroups      = "/network-config/v1/device-groups"
	epSitesHealth       = "/network-monitoring/v1/sites-health"
	epSitesDeviceHealth = "/network-monitoring/v1/sites-device-health"
	epSwitches          = "/network-monitoring/v1/switches"
	epSwitchInterfaces  = "/network-monitoring/v1/switches/{serial}/interfaces"
	epSwitchVLANs       = "/network-monitoring/v1/switches/{serial}/vlans"
	epSwitchHardware    = "/network-monitoring/v1/switches/{serial}/hardware-categories"
	epSwitchLAG         = "/network-monitoring/v1/switches/{serial}/lag"
	epSwitchVSX         = "/network-monitoring/v1/switches/{serial}/vsx"
	epStackMembers      = "/network-monitoring/v1/stack/{stack}/members"
	epAPs               = "/network-monitoring/v1/aps"
	epAPPorts           = "/network-monitoring/v1/aps/{serial}/ports"
	epAPTunnels         = "/network-monitoring/v1/aps/{serial}/tunnels"
	epAPWLANs           = "/network-monitoring/v1/aps/{serial}/wlans"
	epRadios            = "/network-monitoring/v1/radios"
	epWLANs             = "/network-monitoring/v1/wlans"
	epBSSIDs            = "/network-monitoring/v1/bssids"
	epSwarms            = "/network-monitoring/v1/swarms"
	epGateways          = "/network-monitoring/v1/gateways"
	epGatewayPorts      = "/network-monitoring/v1/gateways/{serial}/ports"
	epGatewayVLANs      = "/network-monitoring/v1/gateways/{serial}/vlans"
	epGatewayUplinks    = "/network-monitoring/v1/gateways/{serial}/uplinks"
	epClients           = "/network-monitoring/v1/clients"
	epNeighbors         = "/network-monitoring/v1/neighbours/{serial}"
	epUnmanagedDevice   = "/network-monitoring/v1/unmanaged-device/{mac}"
	epIsolatedDevices   = "/network-monitoring/v1/isolated-devices/{site}"
	epConfigHealthSum   = "/network-monitoring/v1/config-health/{serial}/summary"
	epConfigHealthIssue = "/network-monitoring/v1/config-health/{serial}/issues"
)

// listTyped decodes raw items into a typed slice and returns both.
func listTyped[T any](tmpl string, raw []json.RawMessage, err error) ([]T, []json.RawMessage, error) {
	if err != nil {
		return nil, nil, err
	}
	var out []T
	if err := decodeItems(tmpl, raw, &out); err != nil {
		return nil, nil, err
	}
	return out, raw, nil
}

// listSingle fetches an endpoint documented without pagination that
// returns a list envelope, a bare array or a single bare object (read
// as a one-item list).
func (c *Client) listSingle(ctx context.Context, tmpl string, args ...string) ([]json.RawMessage, error) {
	body, err := c.get(ctx, tmpl, args, nil)
	if err != nil {
		return nil, err
	}
	items, _, _, derr := decodePage(body)
	if derr == nil {
		return items, nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) == nil && len(obj) > 0 {
		return []json.RawMessage{json.RawMessage(body)}, nil
	}
	return nil, &APIError{Method: http.MethodGet, Endpoint: tmpl, Kind: kindDecode, Detail: derr.Error()}
}

// ListSites returns every site of the account.
func (c *Client) ListSites(ctx context.Context) ([]Site, error) {
	raw, err := c.listOffset(ctx, epSites, nil, nil, configPageLimit)
	out, _, err := listTyped[Site](epSites, raw, err)
	return out, err
}

// ListDeviceGroups returns every device group of the account.
func (c *Client) ListDeviceGroups(ctx context.Context) ([]DeviceGroup, error) {
	raw, err := c.listOffset(ctx, epDeviceGroups, nil, nil, configPageLimit)
	out, _, err := listTyped[DeviceGroup](epDeviceGroups, raw, err)
	return out, err
}

// ListSitesHealth returns the health overview of every site.
func (c *Client) ListSitesHealth(ctx context.Context) ([]SiteHealth, error) {
	raw, err := c.listOffset(ctx, epSitesHealth, nil, nil, pageLimit)
	out, _, err := listTyped[SiteHealth](epSitesHealth, raw, err)
	return out, err
}

// ListSitesDeviceHealth returns the per-category device health of
// every site.
func (c *Client) ListSitesDeviceHealth(ctx context.Context) ([]SiteDeviceHealth, error) {
	raw, err := c.listOffset(ctx, epSitesDeviceHealth, nil, nil, pageLimit)
	out, _, err := listTyped[SiteDeviceHealth](epSitesDeviceHealth, raw, err)
	return out, err
}

// ListSwitches returns every switch of the account and each item's raw
// JSON (same order).
func (c *Client) ListSwitches(ctx context.Context) ([]Switch, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epSwitches, nil, nil, pageLimit)
	return listTyped[Switch](epSwitches, raw, err)
}

// ListSwitchInterfaces returns the interfaces of a switch; queried on a
// stack conductor it covers every member.
func (c *Client) ListSwitchInterfaces(ctx context.Context, serial string) ([]SwitchInterface, []json.RawMessage, error) {
	raw, err := c.listOffset(ctx, epSwitchInterfaces, []string{serial}, nil, pageLimit)
	return listTyped[SwitchInterface](epSwitchInterfaces, raw, err)
}

// ListSwitchVLANs returns the VLANs of a switch.
func (c *Client) ListSwitchVLANs(ctx context.Context, serial string) ([]SwitchVLAN, []json.RawMessage, error) {
	raw, err := c.listOffset(ctx, epSwitchVLANs, []string{serial}, nil, pageLimit)
	return listTyped[SwitchVLAN](epSwitchVLANs, raw, err)
}

// ListSwitchHardware returns the hardware categories of a switch (one
// per stack member when queried on a conductor).
func (c *Client) ListSwitchHardware(ctx context.Context, serial string) ([]SwitchHardware, []json.RawMessage, error) {
	raw, err := c.listSingle(ctx, epSwitchHardware, serial)
	return listTyped[SwitchHardware](epSwitchHardware, raw, err)
}

// ListSwitchLAG returns the link aggregation groups of a switch.
func (c *Client) ListSwitchLAG(ctx context.Context, serial string) ([]SwitchLAG, []json.RawMessage, error) {
	raw, err := c.listSingle(ctx, epSwitchLAG, serial)
	return listTyped[SwitchLAG](epSwitchLAG, raw, err)
}

// GetStackMembers returns the membership of a stack, selected by stack
// ID or conductor serial and the raw response.
func (c *Client) GetStackMembers(ctx context.Context, stack string) (*StackMembers, json.RawMessage, error) {
	body, err := c.get(ctx, epStackMembers, []string{stack}, nil)
	if err != nil {
		return nil, nil, err
	}
	var out StackMembers
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, nil, &APIError{Method: http.MethodGet, Endpoint: epStackMembers, Kind: kindDecode, Detail: err.Error()}
	}
	return &out, json.RawMessage(body), nil
}

// GetSwitchVSX returns the VSX peering of a switch (all fields empty
// when VSX is not configured).
func (c *Client) GetSwitchVSX(ctx context.Context, serial string) (*SwitchVSX, error) {
	var out SwitchVSX
	if err := c.getObject(ctx, epSwitchVSX, []string{serial}, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListAPs returns every online and offline access point of the account
// and each item's raw JSON (same order).
func (c *Client) ListAPs(ctx context.Context) ([]AccessPoint, []json.RawMessage, error) {
	query := url.Values{"filter": {"status in ('ONLINE','OFFLINE')"}}
	raw, err := c.listCursor(ctx, epAPs, nil, query, pageLimit)
	return listTyped[AccessPoint](epAPs, raw, err)
}

// ListAPPorts returns the wired ports of an access point.
func (c *Client) ListAPPorts(ctx context.Context, serial string) ([]APPort, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epAPPorts, []string{serial}, nil, pageLimit)
	return listTyped[APPort](epAPPorts, raw, err)
}

// ListAPTunnels returns the tunnels of an access point.
func (c *Client) ListAPTunnels(ctx context.Context, serial string) ([]APTunnel, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epAPTunnels, []string{serial}, nil, pageLimit)
	return listTyped[APTunnel](epAPTunnels, raw, err)
}

// ListAPWLANs returns the WLANs broadcast by an access point.
func (c *Client) ListAPWLANs(ctx context.Context, serial string) ([]APWLAN, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epAPWLANs, []string{serial}, nil, pageLimit)
	return listTyped[APWLAN](epAPWLANs, raw, err)
}

// ListRadios returns every radio of the account.
func (c *Client) ListRadios(ctx context.Context) ([]Radio, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epRadios, nil, nil, pageLimit)
	return listTyped[Radio](epRadios, raw, err)
}

// ListWLANs returns every WLAN of the account.
func (c *Client) ListWLANs(ctx context.Context) ([]APWLAN, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epWLANs, nil, nil, pageLimit)
	return listTyped[APWLAN](epWLANs, raw, err)
}

// ListBSSIDs returns every BSSID of the account.
func (c *Client) ListBSSIDs(ctx context.Context) ([]BSSID, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epBSSIDs, nil, nil, pageLimit)
	return listTyped[BSSID](epBSSIDs, raw, err)
}

// ListSwarms returns every access point swarm of the account.
func (c *Client) ListSwarms(ctx context.Context) ([]Swarm, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epSwarms, nil, nil, pageLimit)
	return listTyped[Swarm](epSwarms, raw, err)
}

// ListGateways returns every gateway of the account and each item's
// raw JSON (same order).
func (c *Client) ListGateways(ctx context.Context) ([]Gateway, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epGateways, nil, nil, pageLimit)
	return listTyped[Gateway](epGateways, raw, err)
}

// ListGatewayPorts returns the physical ports of a gateway.
func (c *Client) ListGatewayPorts(ctx context.Context, serial string) ([]GatewayPort, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epGatewayPorts, []string{serial}, nil, pageLimit)
	return listTyped[GatewayPort](epGatewayPorts, raw, err)
}

// ListGatewayVLANs returns the VLANs of a gateway.
func (c *Client) ListGatewayVLANs(ctx context.Context, serial string) ([]GatewayVLAN, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epGatewayVLANs, []string{serial}, nil, gatewayVLANPageLimit)
	return listTyped[GatewayVLAN](epGatewayVLANs, raw, err)
}

// ListGatewayUplinks returns the uplinks of a gateway.
func (c *Client) ListGatewayUplinks(ctx context.Context, serial string) ([]GatewayUplink, []json.RawMessage, error) {
	raw, err := c.listSingle(ctx, epGatewayUplinks, serial)
	return listTyped[GatewayUplink](epGatewayUplinks, raw, err)
}

// ListClients returns the connected wired and wireless clients of the
// account.
func (c *Client) ListClients(ctx context.Context) ([]ClientDevice, []json.RawMessage, error) {
	raw, err := c.listCursor(ctx, epClients, nil, nil, pageLimit)
	return listTyped[ClientDevice](epClients, raw, err)
}

// ListNeighbors returns the neighbor adjacencies of a device and the
// raw response body.
func (c *Client) ListNeighbors(ctx context.Context, serial string) ([]Neighbor, json.RawMessage, error) {
	body, err := c.get(ctx, epNeighbors, []string{serial}, nil)
	if err != nil {
		return nil, nil, err
	}
	out, err := parseNeighborsResponse(body)
	if err != nil {
		return nil, nil, &APIError{Method: http.MethodGet, Endpoint: epNeighbors, Kind: kindDecode, Detail: err.Error()}
	}
	return out, json.RawMessage(body), nil
}

// parseNeighborsResponse reads the documented neighbor response, an
// object {id, type, neighbours: [...]} and also accepts a bare array
// or a list envelope. Any other shape is an error, never an empty list.
func parseNeighborsResponse(body []byte) ([]Neighbor, error) {
	var doc struct {
		Neighbours *[]json.RawMessage `json:"neighbours"`
	}
	var items []json.RawMessage
	if err := json.Unmarshal(body, &doc); err == nil && doc.Neighbours != nil {
		items = *doc.Neighbours
	} else {
		var derr error
		if items, _, _, derr = decodePage(body); derr != nil {
			return nil, derr
		}
	}
	var out []Neighbor
	if err := decodeItems(epNeighbors, items, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetUnmanagedDevice returns the detail record of an unmanaged device
// observed through a neighbor protocol, by MAC address and site.
func (c *Client) GetUnmanagedDevice(ctx context.Context, macAddress, siteID string) (map[string]any, error) {
	var out map[string]any
	if err := c.getObject(ctx, epUnmanagedDevice, []string{macAddress}, url.Values{"site-id": {siteID}}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListIsolatedDevices returns the isolated-device report of a site.
func (c *Client) ListIsolatedDevices(ctx context.Context, siteID string) ([]map[string]any, error) {
	var wrapper struct {
		IsolatedDevices []map[string]any `json:"isolatedDevices"`
	}
	if err := c.getObject(ctx, epIsolatedDevices, []string{siteID}, nil, &wrapper); err != nil {
		return nil, err
	}
	return wrapper.IsolatedDevices, nil
}

// GetConfigHealthSummary returns the configuration compliance summary
// of a device.
func (c *Client) GetConfigHealthSummary(ctx context.Context, serial string) (*ConfigHealthSummary, error) {
	var out ConfigHealthSummary
	if err := c.getObject(ctx, epConfigHealthSum, []string{serial}, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConfigHealthIssues returns the active configuration issues of a
// device.
func (c *Client) GetConfigHealthIssues(ctx context.Context, serial string) (*ConfigHealthIssue, error) {
	var out ConfigHealthIssue
	if err := c.getObject(ctx, epConfigHealthIssue, []string{serial}, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
