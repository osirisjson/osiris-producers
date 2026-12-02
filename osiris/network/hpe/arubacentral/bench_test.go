// bench_test.go - Synthetic full-replay benchmark of one site
// collection through the real client, collector and document builder:
// switches with 48 interfaces and VLAN lists, APs with radios,
// BSSIDs and WLAN broadcasts, connected clients. Pacing and backoff are
// disabled, so the figures measure producer work (decode, transform,
// graph resolution, build, secret scan), not API latency. Run with:
//
//	go test -run '^$' -bench BenchmarkCollectSite -benchmem ./osiris/network/hpe/arubacentral
//
// The requests/op metric is the number of API requests one site
// collection makes for the synthetic inventory.

package arubacentral

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"go.osirisjson.org/producers/pkg/sdk"
)

// syntheticSite serves a site with nSwitches switches and nAPs access
// points.
func syntheticSite(nSwitches, nAPs int) http.Handler {
	join := func(items []string) string {
		return `{"items":[` + strings.Join(items, ",") + `],"count":` + itoa(len(items)) + `}`
	}
	routes := map[string]string{
		epSites:             join([]string{`{"scopeId":"1001","scopeName":"MXP"}`}),
		epDeviceGroups:      join(nil),
		epSitesHealth:       join(nil),
		epSitesDeviceHealth: join(nil),
		epGateways:          join(nil),
		epSwarms:            join(nil),
		epWLANs:             join([]string{`{"id":"w-1","wlanName":"LAB-WLAN","status":"Up"}`}),
	}
	var sw, aps, radios, bssids, clients []string
	for i := range nSwitches {
		s := fmt.Sprintf("TST%07d", i)
		sw = append(sw, fmt.Sprintf(`{"serialNumber":"%s","siteId":"1001","status":"ONLINE","deployment":"Standalone","deviceName":"LAB-SW%d"}`, s, i))
		var ifs, ports []string
		for p := 1; p <= 48; p++ {
			n := fmt.Sprintf("1/1/%d", p)
			ifs = append(ifs, fmt.Sprintf(`{"id":"if-%s-%d","serialNumber":"%s","name":"%s","status":"Up","speed":1000}`, s, p, s, n))
			ports = append(ports, `"`+n+`"`)
		}
		routes[expandPath(epSwitchInterfaces, s)] = join(ifs)
		routes[expandPath(epSwitchVLANs, s)] = join([]string{`{"id":"10","interfaces":["1/1/1-1/1/48"],"taggedPorts":[` + strings.Join(ports, ",") + `]}`})
		routes[expandPath(epSwitchLAG, s)] = join(nil)
		routes[expandPath(epSwitchHardware, s)] = join([]string{fmt.Sprintf(`{"serialNumber":"%s","cpu":{"health":"Good"}}`, s)})
		routes[expandPath(epSwitchVSX, s)] = `{}`
		routes[expandPath(epNeighbors, s)] = `{"neighbours":[]}`
	}
	for i := range nAPs {
		s := fmt.Sprintf("TSTAP%05d", i)
		aps = append(aps, fmt.Sprintf(`{"serialNumber":"%s","siteId":"1001","status":"ONLINE"}`, s))
		for r := range 2 {
			radios = append(radios, fmt.Sprintf(`{"serialNumber":"%s","radioNumber":%d,"status":"Up"}`, s, r))
			bssids = append(bssids, fmt.Sprintf(`{"bssid":"02:00:%02x:%02x:%02x:%02x","serialNumber":"%s","radioNumber":%d,"wlanName":"LAB-WLAN"}`, i>>8, i&0xff, r, 1, s, r))
		}
		clients = append(clients, fmt.Sprintf(`{"macAddress":"02:10:%02x:%02x:00:01","siteId":"1001","status":"Connected","connectedDeviceSerial":"%s"}`, i>>8, i&0xff, s))
		routes[expandPath(epAPPorts, s)] = join([]string{`{"name":"eth0","status":"Up"}`})
		routes[expandPath(epAPTunnels, s)] = join(nil)
		routes[expandPath(epAPWLANs, s)] = join([]string{`{"id":"w-1","wlanName":"LAB-WLAN","band":"5 GHz"}`})
		routes[expandPath(epNeighbors, s)] = `{"neighbours":[]}`
	}
	routes[epSwitches] = join(sw)
	routes[epAPs] = join(aps)
	routes[epRadios] = join(radios)
	routes[epBSSIDs] = join(bssids)
	routes[epClients] = join(clients)
	return handlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.EscapedPath()]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, body)
	})
}

func BenchmarkCollectSite(b *testing.B) {
	for _, size := range []struct{ switches, aps int }{{10, 20}, {50, 200}} {
		b.Run(fmt.Sprintf("switches=%d/aps=%d", size.switches, size.aps), func(b *testing.B) {
			h := syntheticSite(size.switches, size.aps)
			site := SiteRef{ID: "1001", Name: "MXP"}
			var requests int
			for b.Loop() {
				client := testClient(h)
				p := NewProducer(&Config{Purpose: "documentation", SafeFailureMode: sdk.FailClosed, Sites: []SiteRef{site}}, client)
				ctx := sdk.NewContext(&sdk.ProducerConfig{SafeFailureMode: sdk.FailClosed})
				ctx.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
				doc, res := p.collectSite(context.Background(), ctx, site)
				if doc == nil {
					b.Fatalf("collection failed: %s", res.Fatal)
				}
				if _, err := sdk.MarshalDocument(doc); err != nil {
					b.Fatal(err)
				}
				requests = 0
				for _, s := range client.requestStats() {
					requests += s.Requests
				}
			}
			b.ReportMetric(float64(requests), "requests/op")
		})
	}
}
