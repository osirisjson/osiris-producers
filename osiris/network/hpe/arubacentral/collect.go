// collect.go - Site collection for the HPE Aruba Networking Central
// OSIRIS JSON producer.
//
// collectSite builds one site document in fixed phases, so the output
// never depends on which device or endpoint answered first:
//
//  1. inventory: the site, then its managed switches, access points
//     and gateways, selected by native site ID. A failed switch or
//     access point listing fails the site; a failed gateway listing
//     makes it partial;
//  2. owned detail: per device, interfaces and ports, VLANs, LAGs,
//     hardware, stacks, VSX, tunnels, broadcast WLANs, configuration
//     health and the raw neighbor observations;
//  3. account-level families, closed over the site: radios and
//     BSSIDs of the site's access points, WLANs they broadcast, swarms
//     and device groups with a member in the site, connected clients
//     of the site;
//  4. relationships: neighbor observations are resolved into links
//     against the complete inventory, then site containment;
//  5. assembly: redaction (log-and-redact), document build, the
//     collection summary and the final secret scan.
//
// Every call is accounted in the site result (result.go). Records that
// cannot be identified are omitted and counted, never given an
// identifier derived from position or name.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"go.osirisjson.org/producers/pkg/sdk"
)

// configHealthGate stops calling the config-health summary endpoint
// for one device type (switch, access point, gateway) of a site after
// gateThreshold failures with no success, so an endpoint unavailable to
// the account does not cost one request per device. Device types are
// gated separately and a gate closed by 404 answers counts the skipped
// devices as absent (the 404 already answered "not present"); any other
// failure counts them as skipped (incomplete). It is per site so each
// document's accounting depends only on that site.
type configHealthGate struct {
	mu        sync.Mutex
	successes int
	failures  int
	absent    bool // every failure was a 404 (feature not present)
}

const gateThreshold = 3

func (g *configHealthGate) open() (ok, absent bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.successes == 0 && g.failures >= gateThreshold {
		return false, g.absent
	}
	return true, false
}

func (g *configHealthGate) observe(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err == nil {
		g.successes++
		return
	}
	if g.failures == 0 {
		g.absent = true
	}
	g.failures++
	if errorKind(err) != kindNotFound {
		g.absent = false
	}
}

// siteCollector holds the working state of one site collection.
type siteCollector struct {
	ctx    context.Context
	log    *slog.Logger
	p      *Producer
	m      *mapper
	site   SiteRef
	res    *siteResult
	g      *graph
	ports  *interfaceIndex
	serial map[string]bool // managed device serials of the site
	obs    []neighborObservation

	siteResID   string
	siteGroupID string
	siteGroup   *sdk.Group

	// Pending work resolved once the inventory is complete.
	unmanaged          []unmanagedDetail
	pendingBroadcasts  []sdk.Connection
	pendingClientConns []sdk.Connection
	wlanRefs           map[string]APWLAN
	wlans              *wlanCatalog
	wlanRaw            map[string]json.RawMessage
	reportedConflicts  int
	groupEvidence      []deviceGroupEvidence
	gates              map[string]*configHealthGate
}

// deviceGroupEvidence is a device group name reported for a device by
// its config-health summary.
type deviceGroupEvidence struct{ serial, group string }

func (sc *siteCollector) inSite(serial string) bool { return sc.serial[serial] }

// recordDevice records a per-device call. A 404 from a device the
// inventory reports offline is classified not_found_device_offline:
// Central keeps no monitoring detail for an offline device.
func (sc *siteCollector) recordDevice(tmpl, serial string, items int, err error) bool {
	class := ""
	if errorKind(err) == kindNotFound && !notFoundIsAbsent[tmpl] && sc.g.resources[sc.m.deviceID(serial)].Status == "inactive" {
		class = "not_found_device_offline"
	}
	return sc.res.recordAs(tmpl, items, err, class)
}

// attachRaw sets a raw extension key on resource id when raw export is
// enabled.
func (sc *siteCollector) attachRaw(id, key string, raw any) {
	if !sc.m.raw || raw == nil {
		return
	}
	r, ok := sc.g.resources[id]
	if !ok {
		return
	}
	setExtension(&r, key, raw)
	sc.g.resources[id] = r
}

func (sc *siteCollector) addAll(res []sdk.Resource, conns []sdk.Connection, prec int) {
	for _, r := range res {
		sc.g.addResource(r, prec)
	}
	for _, c := range conns {
		sc.g.addConnection(c)
	}
}

// collectSite collects one site and returns its document, or nil when
// the site failed (see res.Fatal).
func (p *Producer) collectSite(ctx context.Context, sdkCtx *sdk.Context, site SiteRef) (*sdk.Document, *siteResult) {
	sc := &siteCollector{
		ctx:      ctx,
		log:      sdkCtx.Logger.With("site", site.Name),
		p:        p,
		m:        p.mapper(),
		site:     site,
		res:      newSiteResult(site),
		g:        newGraph(),
		ports:    newInterfaceIndex(),
		serial:   map[string]bool{},
		wlanRefs: map[string]APWLAN{},
	}
	if !sc.collectInventory() {
		sc.res.finalize()
		return nil, sc.res
	}
	sc.collectSwitchDetail()
	sc.collectAPDetail()
	sc.collectGatewayDetail()
	sc.collectWireless()
	sc.collectGroupsAndClients()
	sc.resolveRelationships()
	doc := sc.assemble(sdkCtx)
	sc.res.finalize()
	if doc != nil {
		doc.Metadata.Scope.Description = sc.res.description()
		doc.Metadata.Extensions = map[string]any{extensionNamespace: sc.res.metadataSummary(p.cfg.SourceID)}
		if err := sdk.VerifyNoSecrets(doc); err != nil {
			sc.log.Error("document rejected by the final secret scan", "err", err)
			sc.res.fail("secret detected in the assembled document")
			sc.res.finalize()
			return nil, sc.res
		}
	}
	return doc, sc.res
}

// collectInventory runs phase 1. It returns false when the site failed.
func (sc *siteCollector) collectInventory() bool {
	ctx := sc.ctx
	inv := sc.p.inv
	sites, err := inv.Sites(ctx)
	sc.res.record(epSites, len(sites), err)
	if err != nil {
		sc.res.fail("site listing failed")
		return false
	}
	var site *Site
	for i := range sites {
		if siteNativeID(sites[i]) == sc.site.ID {
			site = &sites[i]
			break
		}
	}
	if site == nil {
		sc.res.fail("site not found in the account")
		return false
	}
	if sc.site.Name == "" {
		sc.site.Name = site.ScopeName
		sc.res.SiteName = site.ScopeName
	}
	siteRes, ok := sc.m.TransformSite(*site)
	if !ok {
		sc.res.fail("site has no native identifier")
		return false
	}
	health, err := inv.Health(ctx)
	sc.res.record(epSitesHealth, len(health), err)
	siteIDs := map[string]bool{site.ScopeID: site.ScopeID != "", site.ID: site.ID != ""}
	for _, h := range health {
		if siteIDs[h.ID] {
			sc.m.EnrichSiteHealth(&siteRes, h)
		}
	}
	dh, err := inv.DeviceHealth(ctx)
	sc.res.record(epSitesDeviceHealth, len(dh), err)
	for _, h := range dh {
		if siteIDs[h.ID] {
			sc.m.EnrichSiteDeviceHealth(&siteRes, h)
		}
	}
	sc.siteResID = siteRes.ID
	sc.g.addResource(siteRes, precManaged)
	if grp, ok := sc.m.TransformSiteGroup(*site); ok {
		sc.siteGroup = &grp
		sc.siteGroupID = grp.ID
	}
	if sc.m.raw {
		iso, err := sc.p.client.ListIsolatedDevices(ctx, sc.site.ID)
		sc.res.record(epIsolatedDevices, len(iso), err)
		if len(iso) > 0 {
			sc.attachRaw(sc.siteResID, "isolated_devices_raw", iso)
		}
	}

	switches, swRaw, err := inv.Switches(ctx)
	sc.res.record(epSwitches, len(switches), err)
	if err != nil {
		sc.res.fail("switch listing failed")
		return false
	}
	aps, apRaw, err := inv.APs(ctx)
	sc.res.record(epAPs, len(aps), err)
	if err != nil {
		sc.res.fail("access point listing failed")
		return false
	}
	gateways, gwRaw, err := inv.Gateways(ctx)
	sc.res.record(epGateways, len(gateways), err)

	noSerial := 0
	addDevice := func(r sdk.Resource, ok bool, serial string, raw json.RawMessage) {
		if !ok {
			noSerial++
			return
		}
		if sc.serial[serial] {
			sc.g.conflicts++
			return
		}
		sc.serial[serial] = true
		sc.g.addResource(r, precManaged)
		sc.attachRaw(r.ID, "raw", raw)
	}
	for i, sw := range switches {
		if sw.SiteID == sc.site.ID {
			r, ok := sc.m.TransformSwitch(sw)
			addDevice(r, ok, sw.SerialNumber, rawAt(swRaw, i))
		}
	}
	for i, ap := range aps {
		if ap.SiteID == sc.site.ID {
			r, ok := sc.m.TransformAccessPoint(ap)
			addDevice(r, ok, ap.SerialNumber, rawAt(apRaw, i))
		}
	}
	for i, gw := range gateways {
		if gw.SiteID == sc.site.ID {
			r, ok := sc.m.TransformGateway(gw)
			addDevice(r, ok, gw.SerialNumber, rawAt(gwRaw, i))
		}
	}
	sc.res.omit("device", "missing serial number", noSerial)
	if sc.g.conflicts > 0 {
		sc.res.omit("device", "duplicate serial number", sc.g.conflicts)
		sc.reportedConflicts = sc.g.conflicts
	}
	sc.log.Info("site inventory", "switches", countType(sc.g, "network.switch"), "access_points", countType(sc.g, "osiris.hpe.arubacentral.accesspoint"), "gateways", countType(sc.g, "network.gateway"))
	return true
}

func rawAt(raw []json.RawMessage, i int) json.RawMessage {
	if i < len(raw) {
		return raw[i]
	}
	return nil
}

func countType(g *graph, t string) int {
	n := 0
	for _, r := range g.resources {
		if r.Type == t {
			n++
		}
	}
	return n
}

// siteSwitches returns the site's switches in serial order.
func (sc *siteCollector) siteSwitches() []Switch {
	all, _, _ := sc.p.inv.Switches(sc.ctx)
	var out []Switch
	for _, sw := range all {
		if sw.SiteID == sc.site.ID && sc.serial[sw.SerialNumber] {
			out = append(out, sw)
		}
	}
	slices.SortFunc(out, func(a, b Switch) int { return strings.Compare(a.SerialNumber, b.SerialNumber) })
	return out
}

func (sc *siteCollector) siteAPs() []AccessPoint {
	all, _, _ := sc.p.inv.APs(sc.ctx)
	var out []AccessPoint
	for _, ap := range all {
		if ap.SiteID == sc.site.ID && sc.serial[ap.SerialNumber] {
			out = append(out, ap)
		}
	}
	slices.SortFunc(out, func(a, b AccessPoint) int { return strings.Compare(a.SerialNumber, b.SerialNumber) })
	return out
}

func (sc *siteCollector) siteGateways() []Gateway {
	all, _, _ := sc.p.inv.Gateways(sc.ctx)
	var out []Gateway
	for _, gw := range all {
		if gw.SiteID == sc.site.ID && sc.serial[gw.SerialNumber] {
			out = append(out, gw)
		}
	}
	slices.SortFunc(out, func(a, b Gateway) int { return strings.Compare(a.SerialNumber, b.SerialNumber) })
	return out
}

// isStackDeployment and isVSXDeployment read the switch deployment
// reported by the switch list.
func isStackDeployment(sw Switch) bool { return strings.EqualFold(sw.Deployment, "Stack") }

func isVSXDeployment(sw Switch) bool {
	return sw.Deployment == "" || strings.EqualFold(sw.Deployment, "VSX")
}

// collectSwitchDetail runs phase 2 for switches.
func (sc *siteCollector) collectSwitchDetail() {
	ctx, client := sc.ctx, sc.p.client
	switches := sc.siteSwitches()
	stacks := map[string][]string{}
	for _, sw := range switches {
		if sw.StackID != "" {
			stacks[sw.StackID] = append(stacks[sw.StackID], sw.SerialNumber)
		}
	}
	for _, members := range stacks {
		sc.ports.setStack(members)
	}
	for i, sw := range switches {
		serial := sw.SerialNumber
		switchID := sc.m.deviceID(serial)
		// local resolves this query's port names for VLAN and LAG
		// membership; sc.ports holds every port of the site.
		local := newInterfaceIndex()
		sc.log.Info("processing switch", "index", i+1, "total", len(switches), "serial", serial)

		// Stack members other than the conductor answer 404 on these
		// endpoints; the conductor's response covers every member.
		queryOwned := !isStackDeployment(sw) || strings.EqualFold(sw.SwitchRole, "Conductor")
		if queryOwned {
			ifaces, raw, err := client.ListSwitchInterfaces(ctx, serial)
			if sc.recordDevice(epSwitchInterfaces, serial, len(ifaces), err) {
				res, conns, skipped := sc.m.TransformSwitchInterfaces(serial, ifaces, sc.inSite, local)
				sc.ports.merge(local)
				sc.addAll(res, conns, precManaged)
				sc.res.omit("switch interface", "missing name or owner outside the site", skipped)
				sc.attachRaw(switchID, "interfaces_raw", raw)
			}
			vlans, raw, err := client.ListSwitchVLANs(ctx, serial)
			if sc.recordDevice(epSwitchVLANs, serial, len(vlans), err) {
				groups, skipped := sc.m.TransformSwitchVLANs(serial, vlans, local)
				for _, g := range groups {
					sc.g.addGroup(g)
				}
				sc.res.omit("switch VLAN", "invalid VLAN ID", skipped)
				sc.attachRaw(switchID, "vlans_raw", raw)
			}
			lags, raw, err := client.ListSwitchLAG(ctx, serial)
			if sc.recordDevice(epSwitchLAG, serial, len(lags), err) {
				groups, skipped := sc.m.TransformSwitchLAGs(serial, lags, local)
				for _, g := range groups {
					sc.g.addGroup(g)
				}
				sc.res.omit("switch LAG", "missing LAG ID", skipped)
				sc.attachRaw(switchID, "lag_raw", raw)
			}
			hw, raw, err := client.ListSwitchHardware(ctx, serial)
			if sc.recordDevice(epSwitchHardware, serial, len(hw), err) {
				for _, h := range hw {
					owner := firstNonEmpty(h.SerialNumber, serial)
					if r, ok := sc.g.resources[sc.m.deviceID(owner)]; ok && sc.inSite(owner) {
						EnrichSwitchHardware(&r, h)
						sc.g.resources[r.ID] = r
					}
				}
				sc.attachRaw(switchID, "hardware_raw", raw)
			}
		}
		if isVSXDeployment(sw) {
			vsx, err := client.GetSwitchVSX(ctx, serial)
			if sc.res.record(epSwitchVSX, 0, err) {
				if conn, peer, ok := sc.m.TransformSwitchVSX(serial, vsx, sc.inSite); ok {
					if peer != nil {
						sc.g.addResource(*peer, precObserved)
					}
					sc.g.addConnection(conn)
				} else if vsx != nil && vsx.VSXPeerSerial == serial {
					sc.res.omit("VSX peering", "switch reported as its own peer", 1)
				}
			}
		}
		sc.configHealth(serial)
		sc.neighbors(serial)
	}

	// One stack group per stack ID, queried once by stack ID.
	for _, stackID := range slices.Sorted(mapsKeys(stacks)) {
		detail, raw, err := client.GetStackMembers(ctx, stackID)
		if !sc.res.record(epStackMembers, 0, err) {
			detail = nil
		}
		if g, ok := sc.m.TransformSwitchStack(stackID, stacks[stackID], detail, sc.inSite); ok {
			if sc.m.raw && raw != nil {
				setGroupExtension(&g, "raw", raw)
			}
			sc.g.addGroup(g)
		}
	}
}

// configHealth enriches a device with its config-health summary and
// issues, behind the availability gate of its device type.
func (sc *siteCollector) configHealth(serial string) {
	kind := sc.g.resources[sc.m.deviceID(serial)].Type
	if sc.gates == nil {
		sc.gates = map[string]*configHealthGate{}
	}
	gate := sc.gates[kind]
	if gate == nil {
		gate = &configHealthGate{}
		sc.gates[kind] = gate
	}
	ok, absent := gate.open()
	if !ok {
		sc.res.skip(epConfigHealthSum, absent)
		return
	}
	summary, err := sc.p.client.GetConfigHealthSummary(sc.ctx, serial)
	gate.observe(err)
	if !sc.res.record(epConfigHealthSum, 0, err) {
		return
	}
	issues, err := sc.p.client.GetConfigHealthIssues(sc.ctx, serial)
	if !sc.res.record(epConfigHealthIssue, 0, err) {
		issues = nil
	}
	id := sc.m.deviceID(serial)
	if r, ok := sc.g.resources[id]; ok {
		sc.m.EnrichConfigHealth(&r, summary, issues)
		sc.g.resources[id] = r
	}
	if summary.DeviceGroupName != "" {
		sc.groupEvidence = append(sc.groupEvidence, deviceGroupEvidence{serial: serial, group: summary.DeviceGroupName})
	}
}

// neighbors records the neighbor observations of a device for phase 4.
func (sc *siteCollector) neighbors(serial string) {
	ns, raw, err := sc.p.client.ListNeighbors(sc.ctx, serial)
	if !sc.res.record(epNeighbors, len(ns), err) {
		return
	}
	sc.attachRaw(sc.m.deviceID(serial), "neighbors_raw", raw)
	for _, n := range ns {
		// A stack reports each row's owning member in memberSerial.
		local := serial
		if n.MemberSerial != "" && sc.inSite(n.MemberSerial) {
			local = n.MemberSerial
		}
		sc.obs = append(sc.obs, neighborObservation{
			LocalSerial: local, LocalPort: n.LocalPort,
			RemoteSerial: n.RemoteSerial, RemotePort: n.ToPort,
			RemoteName: n.Name, RemoteType: n.Type, Health: n.Health,
		})
		if sc.m.raw && n.Type == "Unmanaged" && !sc.inSite(n.RemoteSerial) {
			if mac := unmanagedDeviceMAC(n.RemoteSerial); mac != "" && n.SiteID != "" {
				detail, err := sc.p.client.GetUnmanagedDevice(sc.ctx, mac, n.SiteID)
				if sc.res.record(epUnmanagedDevice, 0, err) {
					sc.unmanaged = append(sc.unmanaged, unmanagedDetail{serial: n.RemoteSerial, detail: detail})
				}
			}
		}
	}
}

// wlanCatalog loads the account WLAN list once per site collection and
// returns the resolver of WLAN references.
func (sc *siteCollector) wlanCatalog() *wlanCatalog {
	if sc.wlans != nil {
		return sc.wlans
	}
	wlans, raw, err := sc.p.inv.WLANs(sc.ctx)
	sc.res.record(epWLANs, len(wlans), err)
	sc.wlans = newWLANCatalog(wlans, err == nil)
	sc.wlanRaw = map[string]json.RawMessage{}
	for i, w := range wlans {
		if w.ID != "" {
			sc.wlanRaw[w.ID] = rawAt(raw, i)
		}
	}
	return sc.wlans
}

// collectAPDetail runs phase 2 for access points.
func (sc *siteCollector) collectAPDetail() {
	ctx, client := sc.ctx, sc.p.client
	gatewayByMAC := map[string]string{}
	for _, gw := range sc.siteGateways() {
		if mac := sdk.NormalizeMAC(gw.MACAddress); mac != "" {
			gatewayByMAC[mac] = sc.m.deviceID(gw.SerialNumber)
		}
	}
	aps := sc.siteAPs()
	for i, ap := range aps {
		serial := ap.SerialNumber
		apID := sc.m.deviceID(serial)
		sc.log.Info("processing access point", "index", i+1, "total", len(aps), "serial", serial)
		ports, raw, err := client.ListAPPorts(ctx, serial)
		if sc.recordDevice(epAPPorts, serial, len(ports), err) {
			res, conns, skipped := sc.m.TransformAPPorts(serial, ports, sc.ports)
			sc.addAll(res, conns, precManaged)
			sc.res.omit("AP port", "missing name", skipped)
			sc.attachRaw(apID, "ports_raw", raw)
		}
		tunnels, raw, err := client.ListAPTunnels(ctx, serial)
		if sc.recordDevice(epAPTunnels, serial, len(tunnels), err) {
			conns, stubs, skipped := sc.m.TransformAPTunnels(serial, tunnels, gatewayByMAC)
			sc.addAll(stubs, nil, precObserved)
			sc.addAll(nil, conns, precManaged)
			sc.res.omit("AP tunnel", "missing tunnel or destination identifier", skipped)
			sc.attachRaw(apID, "tunnels_raw", raw)
		}
		wl, raw, err := client.ListAPWLANs(ctx, serial)
		if sc.recordDevice(epAPWLANs, serial, len(wl), err) {
			conns, refs, unresolved := sc.m.TransformAPWLANConnections(serial, wl, sc.wlanCatalog())
			sc.pendingBroadcasts = append(sc.pendingBroadcasts, conns...)
			for _, ref := range refs {
				sc.wlanRefs[ref.resID] = ref.rec
			}
			for reason, n := range unresolved {
				sc.res.omit("AP WLAN broadcast", reason, n)
			}
			sc.attachRaw(apID, "wlans_raw", raw)
		}
		sc.configHealth(serial)
		sc.neighbors(serial)
	}
}

// collectGatewayDetail runs phase 2 for gateways.
func (sc *siteCollector) collectGatewayDetail() {
	ctx, client := sc.ctx, sc.p.client
	gws := sc.siteGateways()
	for i, gw := range gws {
		serial := gw.SerialNumber
		gwID := sc.m.deviceID(serial)
		sc.log.Info("processing gateway", "index", i+1, "total", len(gws), "serial", serial)
		ports, raw, err := client.ListGatewayPorts(ctx, serial)
		if sc.recordDevice(epGatewayPorts, serial, len(ports), err) {
			res, conns, skipped := sc.m.TransformGatewayPorts(serial, ports, sc.ports)
			sc.addAll(res, conns, precManaged)
			sc.res.omit("gateway port", "missing name", skipped)
			sc.attachRaw(gwID, "ports_raw", raw)
		}
		vlans, raw, err := client.ListGatewayVLANs(ctx, serial)
		if sc.recordDevice(epGatewayVLANs, serial, len(vlans), err) {
			groups, skipped := sc.m.TransformGatewayVLANs(serial, vlans, sc.ports)
			for _, g := range groups {
				sc.g.addGroup(g)
			}
			sc.res.omit("gateway VLAN", "invalid VLAN ID", skipped)
			sc.attachRaw(gwID, "vlans_raw", raw)
		}
		uplinks, raw, err := client.ListGatewayUplinks(ctx, serial)
		if sc.recordDevice(epGatewayUplinks, serial, len(uplinks), err) {
			res, conns, marked, skipped := sc.m.TransformGatewayUplinks(serial, uplinks, sc.ports)
			sc.addAll(res, conns, precManaged)
			for id, status := range marked {
				if r, ok := sc.g.resources[id]; ok {
					r.Properties["role"] = "uplink"
					setIfNotEmpty(r.Properties, "uplink_status", status)
					sc.g.resources[id] = r
				}
			}
			sc.res.omit("gateway uplink", "missing name", skipped)
			sc.attachRaw(gwID, "uplinks_raw", raw)
		}
		sc.configHealth(serial)
		sc.neighbors(serial)
	}
}

// collectWireless runs phase 3 for radios, BSSIDs, WLANs and swarms.
func (sc *siteCollector) collectWireless() {
	ctx, inv := sc.ctx, sc.p.inv
	aps := sc.siteAPs()
	if len(aps) == 0 {
		return
	}
	radios, radioRaw, err := inv.Radios(ctx)
	sc.res.record(epRadios, len(radios), err)
	noNumber := 0
	for i, radio := range radios {
		if !sc.inSite(radio.SerialNumber) {
			continue
		}
		r, c, ok := sc.m.TransformRadio(radio)
		if !ok {
			noNumber++
			continue
		}
		sc.g.addResource(r, precManaged)
		sc.g.addConnection(c)
		sc.attachRaw(r.ID, "raw", rawAt(radioRaw, i))
	}
	sc.res.omit("radio", "missing radio number", noNumber)

	bssids, bssidRaw, err := inv.BSSIDs(ctx)
	sc.res.record(epBSSIDs, len(bssids), err)
	rejected := 0
	for i, b := range bssids {
		if !sc.inSite(b.SerialNumber) {
			continue
		}
		r, conns, ref, unresolved, ok := sc.m.TransformBSSID(b, sc.g.has, sc.wlanCatalog())
		if !ok {
			rejected++
			continue
		}
		sc.g.addResource(r, precManaged)
		sc.g.addConnection(conns[0])
		sc.pendingBroadcasts = append(sc.pendingBroadcasts, conns[1:]...)
		if ref != nil {
			sc.wlanRefs[ref.resID] = ref.rec
		}
		if unresolved != "" {
			sc.res.omit("BSSID WLAN link", unresolved, 1)
		}
		sc.attachRaw(r.ID, "raw", rawAt(bssidRaw, i))
	}
	sc.res.omit("BSSID", "invalid BSSID or unknown radio", rejected)

	for _, resID := range slices.Sorted(mapsKeys(sc.wlanRefs)) {
		if r, ok := sc.m.TransformWLAN(resID, sc.wlanRefs[resID]); ok {
			sc.g.addResource(r, precManaged)
			sc.attachRaw(r.ID, "raw", sc.wlanRaw[r.Provider.NativeID])
		}
	}
	for _, c := range sc.pendingBroadcasts {
		sc.g.addConnection(c)
	}

	swarms, _, err := inv.Swarms(ctx)
	sc.res.record(epSwarms, len(swarms), err)
	byCluster := map[string][]string{}
	for _, ap := range aps {
		if ap.ClusterID != "" {
			byCluster[ap.ClusterID] = append(byCluster[ap.ClusterID], ap.SerialNumber)
		}
	}
	for _, s := range swarms {
		if g, ok := sc.m.TransformSwarm(s, byCluster[swarmKey(s)]); ok {
			sc.g.addGroup(g)
		}
	}
}

// collectGroupsAndClients runs phase 3 for device groups and clients.
func (sc *siteCollector) collectGroupsAndClients() {
	ctx, inv := sc.ctx, sc.p.inv
	groups, err := inv.DeviceGroups(ctx)
	sc.res.record(epDeviceGroups, len(groups), err)
	byKey := map[string]sdk.Group{}
	keyOf := map[string]string{}
	for _, dg := range groups {
		g, ok := sc.m.TransformDeviceGroup(dg)
		if !ok {
			continue
		}
		byKey[g.ID] = g
		for _, k := range []string{dg.ID, dg.ScopeID, dg.ScopeName} {
			if k != "" {
				keyOf[k] = g.ID
			}
		}
	}
	addMember := func(groupKey, serial string) {
		if gid, ok := keyOf[groupKey]; ok && sc.inSite(serial) {
			g := byKey[gid]
			g.AddMembers(sc.m.deviceID(serial))
			byKey[gid] = g
		}
	}
	for _, ap := range sc.siteAPs() {
		addMember(firstNonEmpty(ap.DeviceGroupID, ap.DeviceGroupName), ap.SerialNumber)
	}
	for _, ev := range sc.groupEvidence {
		addMember(ev.group, ev.serial)
	}
	for _, g := range byKey {
		if len(g.Members) > 0 {
			sc.g.addGroup(g)
		}
	}

	clients, _, err := inv.Clients(ctx)
	sc.res.record(epClients, len(clients), err)
	noMAC := 0
	var conns []sdk.Connection
	for _, cl := range clients {
		if cl.SiteID != sc.site.ID {
			continue
		}
		r, c, ok := sc.m.TransformClient(cl, sc.inSite, sc.ports)
		if !ok {
			noMAC++
			continue
		}
		if sc.g.has(r.ID) {
			sc.res.omit("client", "duplicate MAC address", 1)
			continue
		}
		sc.g.addResource(r, precManaged)
		if c != nil {
			conns = append(conns, *c)
		}
	}
	sc.pendingClientConns = conns
	sc.res.omit("client", "missing or invalid MAC address", noMAC)
}

// resolveRelationships runs phase 4.
func (sc *siteCollector) resolveRelationships() {
	nr := sc.m.resolveNeighbors(sc.obs, sc.inSite, sc.ports)
	for _, s := range nr.Stubs {
		sc.g.addResource(s, precObserved)
	}
	for _, u := range sc.unmanaged {
		sc.attachRaw(sc.m.deviceID(u.serial), "unmanaged_device_raw", u.detail)
	}
	for _, c := range nr.Connections {
		sc.g.addConnection(c)
	}
	sc.res.omit("neighbor observation", "device reported as its own neighbor", nr.Self)
	for _, c := range sc.pendingClientConns {
		sc.g.addConnection(c)
	}
	for _, serial := range slices.Sorted(mapsKeys(sc.serial)) {
		id := sc.m.deviceID(serial)
		name := sc.g.resources[id].Name
		sc.g.addConnection(containsConnection(sc.siteResID, id, firstNonEmpty(name, serial)))
		if sc.siteGroup != nil {
			sc.siteGroup.AddMembers(id)
		}
	}
	if sc.siteGroup != nil {
		sc.g.addGroup(*sc.siteGroup)
	}
}

// assemble runs phase 5 and returns the built document, or nil when
// the build failed.
func (sc *siteCollector) assemble(sdkCtx *sdk.Context) *sdk.Document {
	sc.res.omit("record", "duplicate identifier", sc.g.conflicts-sc.reportedConflicts)
	resources := sc.g.sortedResources()
	connections := sc.g.sortedConnections()
	groups := sc.g.sortedGroups()
	if sc.p.cfg.SafeFailureMode == sdk.LogAndRedact {
		if n := sdk.RedactElements(resources, connections, groups); n > 0 {
			sc.log.Warn("secret values redacted before build", "count", n)
		}
	}
	scope := sdk.Scope{
		Providers: []string{providerName},
		Sites:     []string{sc.site.Name},
		Purpose:   sc.p.cfg.Purpose,
	}
	if sc.p.cfg.Cluster != "" {
		scope.Clusters = []string{sc.p.cfg.Cluster}
	}
	b := sdk.NewDocumentBuilder(sdkCtx).WithGenerator(generatorName, generatorVersion, generatorURL).WithScope(scope)
	for _, r := range resources {
		b.AddResource(r)
	}
	for _, c := range connections {
		b.AddConnection(c)
	}
	for _, g := range groups {
		b.AddGroup(g)
	}
	doc, err := b.Build()
	if err != nil {
		sc.log.Error("document build failed", "err", err)
		sc.res.fail(fmt.Sprintf("document build failed: %s", buildFailureClass(err)))
		return nil
	}
	return doc
}

// buildFailureClass reduces a builder error to a safe class for the
// site result (builder messages carry paths, never values, but stay in
// the log only).
func buildFailureClass(err error) string {
	if strings.Contains(err.Error(), "secret") {
		return "secret detected"
	}
	return "invalid graph"
}

// unmanagedDetail is the raw detail record of an unmanaged neighbor.
type unmanagedDetail struct {
	serial string
	detail map[string]any
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
