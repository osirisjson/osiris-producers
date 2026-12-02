// inventory.go - Run-scoped account inventory for the HPE Aruba
// Networking Central OSIRIS JSON producer.
//
// The account-wide lists (sites, health, device groups, switches,
// access points, gateways, radios, WLANs, BSSIDs, swarms, clients) are
// fetched at most once per run, on first use and shared by every site
// collected in the run, so a multi-site run does not repeat the same
// account scans for each site. Each site then selects its records by
// native site ID or by ownership. A failed list stays failed for the
// whole run and is accounted in every site that needed it.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"encoding/json"
	"sync"
)

// cached is one lazily fetched account list.
type cached[T any] struct {
	once  sync.Once
	items []T
	raw   []json.RawMessage
	err   error
}

func (c *cached[T]) load(fetch func() ([]T, []json.RawMessage, error)) ([]T, []json.RawMessage, error) {
	c.once.Do(func() { c.items, c.raw, c.err = fetch() })
	return c.items, c.raw, c.err
}

// accountInventory holds the account-wide lists of one run.
type accountInventory struct {
	client *Client

	sites        cached[Site]
	health       cached[SiteHealth]
	deviceHealth cached[SiteDeviceHealth]
	deviceGroups cached[DeviceGroup]
	switches     cached[Switch]
	aps          cached[AccessPoint]
	gateways     cached[Gateway]
	radios       cached[Radio]
	wlans        cached[APWLAN]
	bssids       cached[BSSID]
	swarms       cached[Swarm]
	clients      cached[ClientDevice]
}

func newAccountInventory(client *Client) *accountInventory {
	return &accountInventory{client: client}
}

func noRaw[T any](f func(context.Context) ([]T, error), ctx context.Context) func() ([]T, []json.RawMessage, error) {
	return func() ([]T, []json.RawMessage, error) {
		items, err := f(ctx)
		return items, nil, err
	}
}

func (a *accountInventory) Sites(ctx context.Context) ([]Site, error) {
	items, _, err := a.sites.load(noRaw(a.client.ListSites, ctx))
	return items, err
}

func (a *accountInventory) Health(ctx context.Context) ([]SiteHealth, error) {
	items, _, err := a.health.load(noRaw(a.client.ListSitesHealth, ctx))
	return items, err
}

func (a *accountInventory) DeviceHealth(ctx context.Context) ([]SiteDeviceHealth, error) {
	items, _, err := a.deviceHealth.load(noRaw(a.client.ListSitesDeviceHealth, ctx))
	return items, err
}

func (a *accountInventory) DeviceGroups(ctx context.Context) ([]DeviceGroup, error) {
	items, _, err := a.deviceGroups.load(noRaw(a.client.ListDeviceGroups, ctx))
	return items, err
}

func (a *accountInventory) Switches(ctx context.Context) ([]Switch, []json.RawMessage, error) {
	return a.switches.load(func() ([]Switch, []json.RawMessage, error) { return a.client.ListSwitches(ctx) })
}

func (a *accountInventory) APs(ctx context.Context) ([]AccessPoint, []json.RawMessage, error) {
	return a.aps.load(func() ([]AccessPoint, []json.RawMessage, error) { return a.client.ListAPs(ctx) })
}

func (a *accountInventory) Gateways(ctx context.Context) ([]Gateway, []json.RawMessage, error) {
	return a.gateways.load(func() ([]Gateway, []json.RawMessage, error) { return a.client.ListGateways(ctx) })
}

func (a *accountInventory) Radios(ctx context.Context) ([]Radio, []json.RawMessage, error) {
	return a.radios.load(func() ([]Radio, []json.RawMessage, error) { return a.client.ListRadios(ctx) })
}

func (a *accountInventory) WLANs(ctx context.Context) ([]APWLAN, []json.RawMessage, error) {
	return a.wlans.load(func() ([]APWLAN, []json.RawMessage, error) { return a.client.ListWLANs(ctx) })
}

func (a *accountInventory) BSSIDs(ctx context.Context) ([]BSSID, []json.RawMessage, error) {
	return a.bssids.load(func() ([]BSSID, []json.RawMessage, error) { return a.client.ListBSSIDs(ctx) })
}

func (a *accountInventory) Swarms(ctx context.Context) ([]Swarm, []json.RawMessage, error) {
	return a.swarms.load(func() ([]Swarm, []json.RawMessage, error) { return a.client.ListSwarms(ctx) })
}

func (a *accountInventory) Clients(ctx context.Context) ([]ClientDevice, []json.RawMessage, error) {
	return a.clients.load(func() ([]ClientDevice, []json.RawMessage, error) { return a.client.ListClients(ctx) })
}
