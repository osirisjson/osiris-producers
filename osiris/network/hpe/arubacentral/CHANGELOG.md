# Changelog - HPE Aruba Networking Central OSIRIS JSON producer

All notable behavioral changes to the **`osirisjson-producer-hpe-arubacentral`**
producer (also reachable as `osirisjson-producer-arubacentral`) are
documented in this file.

The format follows:
- [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)

Specification versioning follows:
- [Semantic Versioning](https://semver.org/spec/v2.0.0.html)

To maintain a consistent line width across `CHANGELOG.md` and all
documents (excluding links, code examples and tables), we adhere to:
- [RFC 7994](https://datatracker.ietf.org/doc/html/rfc7994#section-4.3)

This file tracks the **producer's behavior version**
(`metadata.generator.version` in emitted documents). It is independent
of the repository's git tag - a single git tag may bump several
producers. See the root [`CHANGELOG.md`](../../../../CHANGELOG.md) for
the release-level index of which producers shipped under each tag.

---

## [Unreleased]

## [0.2.1] - 2026-12-10

Log-only release, the run log reports elapsed time for pipeline.
Emitted OSIRIS JSON documents are identical to `0.2.0` apart from the
`metadata.generator.version` bump.

### Changed
- `site collected`, `site collected partially` and `site failed` carry
  `elapsed`, the time of that site from collection to publication.
  `export finished` carries `elapsed`, the time of the whole run.
  `elapsed` is a slog duration rounded to the millisecond: text output
  such as `elapsed=1m19.378s`, nanoseconds as a number in JSON.

## [0.2.0] - 2026-12-02

Correctness, security and interoperability release: the existing
inventory is now scoped to its site, identified stably, linked port to
port, accounted for endpoint by endpoint and published safely. Document
format stays OSIRIS JSON 1.0.0; `provider.name` stays
`hpe.arubacentral`.

### Security

- **Secrets are never exported.** `--safe-failure-mode log-and-redact`
  now replaces every detected value (names, descriptions, properties,
  extensions, raw payloads at any depth) and then scans the assembled
  document again; a document that still carries a detectable secret
  is not written. `--safe-failure-mode off` is removed (usage error).
- **Safe diagnostics.** API errors carry the endpoint path template,
  the HTTP status and a classified kind (`forbidden`, `not_found`,
  `rate_limited`, ...), never the response body. Token endpoint errors
  never quote the response.
- **No redirects.** API, token and cluster-probe requests never follow
  a redirect, so a bearer token or client secret is never replayed to
  another origin. `--base-url` accepts an https origin only (no user
  information, path, query or fragment).
- **Credential file.** `--token-file` must be a regular file that is
  not readable or writable by group or others (`chmod 600`). It is only
  read: tokens and credentials are never written back to disk.
  `template --generate` never overwrites an existing file.
- **Private, atomic publication.** Documents are written through a
  temporary file, synced and published under their final name only
  when complete; an existing file is never replaced (a rerun within
  the same second gets a numbered name). The output directory is
  created `0700`, files `0600` and a path can never leave the output
  directory.

### Added

- **Explicit authentication modes:** `--auth-mode` (or
  `ARUBA_CENTRAL_AUTH_MODE` or the token file `auth_mode`): `central`
  (Central-scoped personal API client, token minted at the HPE SSO
  endpoint), `glp` (HPE GreenLake platform workspace client,
  `--workspace-id`) and `token` (supplied access token, never renewed).
  The mode is inferred only when the supplied fields are unambiguous.
  Minted tokens are renewed before they expire and at most once per
  token generation after a 401, shared by every request of the run.
- **`--source-id`:** optional, non-secret identifier of the Central
  instance (also `ARUBA_CENTRAL_SOURCE_ID` or the token file
  `source_id`). When set it qualifies every resource, connection and
  group ID and is recorded as `provider.system`, so documents of
  different accounts never share an identifier.
- **Collection outcome:** every API call is accounted per endpoint.
  Each document carries its outcome (`complete`, `partial`) and its
  limitations in `metadata.scope.description` and the namespaced
  summary `metadata["osiris.hpe.arubacentral"].collection` (endpoint
  calls, failures by class, omitted records). A 404 from a device the
  inventory reports offline is classified `not_found_device_offline`.
- **`--require-complete`:** a partial site fails the run.
- **Stack groups** keyed by stack ID, with members from the switch list
  and the stack members endpoint (queried once per stack).
- **Neighbor links** from the documented `neighbours` response,
  attributed to the stack member that owns the local port
  (`memberSerial`).
- **Site health counts:** `health_counts` and `alert_count`
  (documentation), device, client and per device type counts (audit),
  joined by native site ID.
- `provider.model` (hardware model) on switches, access points and
  gateways; `provider.type` carries the native resource type reported
  by Central.
- Interfaces, ports, radios and WLANs carry their own source ID in
  `provider.native_id` (0.1.0 repeated the parent serial) and the
  owning device in `device_serial`; BSSIDs add `mac_address` and
  `radio_mac_address`.
- VLAN groups record `lags` (LAG references, ranges expanded) and
  expand port ranges such as `1/1/1-1/1/10`; `unresolved_ports` counts
  only port names with no known interface.
- Raw export (`--purpose audit --include-raw-body`) also covers switch
  interfaces, VLANs, LAGs, hardware, AP and gateway ports, AP tunnels
  and WLANs, gateway VLANs and uplinks, neighbor responses, radios,
  BSSIDs, WLANs and stacks. Clients are never exported raw.

### Changed

- **Site scope:** sites are resolved to their native site ID
  (`scopeId`) and every family is selected by it. Radios, BSSIDs,
  swarms and device groups are emitted only when they belong to an
  access point or device of the site, WLANs only when broadcast in the
  site, clients only when connected in the site. `--site` accepts site
  names or site IDs; a name shared by several sites is rejected. A
  failed or empty site listing stops the run instead of exporting the
  whole account unfiltered.
- **Inventory first:** the site's managed devices are collected before
  any relationship is resolved, so a managed device reported first as
  another device's neighbor keeps its managed record.
- **Requests:** account-wide lists are fetched once per run and shared
  by every site. Cursor pagination continues while `next` is present
  (a short page no longer ends it) and fails on a repeated cursor;
  offset pagination follows server-capped pages up to the reported
  total and fails on a repeated page. AP ports and AP WLANs use
  cursor pagination as documented. 429 and 5xx are retried with
  bounded backoff honoring `Retry-After`; 403 is never retried. Every
  request honors cancellation (Ctrl-C) and response bodies are size
  bounded. Config-health stops being queried for one device type of a
  site after three failures without a success. A 401 fails only that
  request: a supplied token is never disabled for the run and a token
  minted less than 30 seconds earlier is not re-minted.
- **Status:** a status is set only from evidence; anything else is
  `unknown` (sites and BSSIDs were always `active`). Configuration
  drift and hardware faults can lower an active device to `degraded`
  but never change an inactive or unknown one. Gateway ports follow
  their operational state; their health is a property. A reported zero
  value is kept instead of dropped.
- **Documentation purpose** names clients by their MAC address; host,
  user and operating system fields stay audit only.
- **Uplinks** are local gateway interfaces (an existing port is marked
  `role: uplink`); no remote WAN endpoint is created.
- **Output layout is flat:**
  `<output>/hpe-arubacentral-<timestamp>-<site>.json` (0.1.0 wrote one
  subdirectory per site). A site name that cannot form a safe file
  name uses its site ID.
- Exit status `2` for invalid flags and flag values (purpose, cluster,
  base URL, source ID, auth mode, site selector), `1` when any selected
  site failed. Duplicate records are counted as omitted.
- Help and examples use `osirisjson-producer hpe arubacentral`.

### Removed

- Classic Central API Gateway refresh tokens: HPE documents them as
  incompatible with New Central. A `refresh_token` in the credentials
  stops the run with guidance to use a personal API client.
- `--safe-failure-mode off`.
- Writing tokens back to `--token-file`: client-credential modes mint
  their own token for each run and keep it in memory only.
- `osiris.hpe.arubacentral.uplinkendpoint` resources and
  `osiris.hpe.arubacentral.uplink` connections.

### Fixed

- Account-wide radios, BSSIDs, WLANs and swarms no longer leak into
  every site document.
- Stack groups are emitted (0.1.0 queried the members endpoint with a
  member serial and never produced one).
- Neighbor responses are parsed (0.1.0 silently read every response as
  empty).
- Site health is parsed from the documented response (0.1.0 never
  matched a health record).
- Two parallel links between the same devices are two connections,
  each between the ports' interfaces; reports from both ends of one
  link merge into one connection. A device reported as its own
  neighbor or VSX peer is rejected.
- VSX peering is one connection whatever peer reports it.
- Several tunnels to one destination keep distinct connections
  (keyed by tunnel ID).
- Stack member ports with the same label on different members are
  never confused.

### Migration from 0.1.0

Unchanged identifiers (without `--source-id`): devices, switch
interfaces, AP and gateway ports, radios, sites, clients, site groups,
VLAN, LAG and device groups. Consumers comparing snapshots across the
upgrade should expect these re-keyed families:

| Family | 0.1.0 | 0.2.0 |
|---|---|---|
| WLAN | `wlan/<name>` | `wlan/<native WLAN id>` |
| AP and BSSID broadcast links | target `wlan/<name>` | target `wlan/<id>` |
| Neighbor links | device to device, no port in the ID | interface to interface (or device when the port is unknown), keyed by both ports |
| Client attachment | client to device | client to the access port interface when known |
| VSX peering | oriented by the reporting switch | endpoints ordered by ID |
| AP tunnels | to `tunnel-endpoint/<name>` | to the managed gateway (MAC match), else `tunnel-endpoint/<MAC or IP or name>`, keyed by tunnel ID |
| BSSID | `bssid/<as reported>` | `bssid/<normalized MAC>` |
| Uplinks | `uplinkendpoint` resource | local `network.interface` |
| Stack groups | (none emitted) | boundary is the stack ID |

Renamed properties: switch `system_temperature` ->
`system_temperature_celsius`; VLAN `status` -> `state`; VSX `role`,
`peer_role`, `isl_port`, `peer_isl_port` -> `source_role`,
`target_role`, `source_isl_port`, `target_isl_port`; neighbor
`local_port`, `remote_port` -> `source_port`, `target_port`; device
group `device_count` -> `account_device_count`. VLAN `vlan_id` is an
integer for switch and gateway VLANs alike. Site `health_status`,
`device_health`, `client_health`, `ap_health`, `switch_health`,
`gateway_health` and `bridge_health` (never populated by 0.1.0) are
replaced by `health_counts`, `device_health_counts`,
`client_health_counts` and `device_type_health_counts`. Device group
names use the group scope name.

### Known limitations

- The `glp` and `token` authentication modes are verified against the
  documented token contract and synthetic tests only.
- Config-health summary and issues may be unavailable to an account
  (every device answers 404); the device groups then carry only the
  members reported by access points.
- Only connected clients are collected; disconnected and failed client
  populations are not.
- WLAN, BSSID and client links to a WLAN whose name is shared by
  several account WLANs are withheld and counted as omitted.

## [0.1.0] - 2026-07-23

Initial HPE Aruba Networking Central producer release.

### Added
- OAuth2 API Gateway authentication (access/refresh token pair,
  refresh-on-401, `--token-file` persistence for rotated refresh tokens)
  and account-wide throttling to 8 req/s (a safety margin below the
  documented 10 req/s account limit).
- No `--client-id`/`--client-secret`/`--access-token`/`--refresh-token`
  CLI flags (visible via `ps` and shell history); credentials come from
  `--token-file`, environment variables, or an interactive `/dev/tty`
  prompt (hidden echo for secrets) for whatever those two didn't supply.
  Interactively-entered values are never written to disk.
- Cluster short-code -> base URL resolution for all 15 published Aruba
  Central clusters, plus `--base-url` override, plus automatic cluster
  detection (probes every cluster with the access token and uses
  whichever one accepts it) when neither is supplied.
- Interactive site picker when `--site` is omitted: lists the account's
  sites and accepts a numeric selection (`1`, `1,3,5`, `1-4`,
  combinations, or `all`), mirroring the Azure producer's subscription
  picker syntax. Falls back to collecting every site (no prompt) when
  the sites endpoint is unavailable or empty.
- Devices: switches (`network.switch`), access points
  (`osiris.hpe.arubacentral.accesspoint` - OSIRIS JSON's standard
  resource type taxonomy, chapter 7, defines no wireless family still,
  so this is vendor-namespaced per the taxonomy's custom-type fallback
  rather than invented under `network.*`), gateways (`network.gateway`),
  interfaces/ports (`network.interface`) with `contains` connections to
  their parent device.
- Switch sub-resources: VLANs and LAGs as `network.vlan` (standard) /
  `osiris.hpe.arubacentral.lag` (no standard link-aggregation group type
  exists in OSIRIS JSON spec chapter 6.2.3) groups, hardware health
  (CPU/memory/temperature/fans/PSU) folded into switch properties and
  status, stack membership (`osiris.hpe.arubacentral.stack` group - same
  rationale as LAG), VSX peering (`osiris.hpe.arubacentral.vsx`
  connection - VSX is proprietary Aruba AOS-CX technology, namespaced
  per OSIRIS JSON spec chapter 5.2.4 rather than treated as a standard
  `network.*` subtype).
- Wireless: WLANs (`osiris.hpe.arubacentral.wlan`), radios
  (`osiris.hpe.arubacentral.radio`), BSSIDs
  (`osiris.hpe.arubacentral.bssid`) with `contains`/broadcast
  connections from AP -> radio -> BSSID -> WLAN, IAP mesh swarms
  (`osiris.hpe.arubacentral.swarm` group) - same vendor-namespace
  rationale as access points, above.
- AP sub-resources: wired ports, tunnels
  (`osiris.hpe.arubacentral.tunnel` connection to a stub remote endpoint
  `network.tunnel` is not a standard connection subtype under OSIRIS
  JSON spec chapter 5.2.3, so this follows chapter 5.2.4's
  vendor-namespace pattern instead), per-AP WLAN broadcast connections.
- Gateway sub-resources: ports, VLANs, WAN uplinks
  (`osiris.hpe.arubacentral.uplink` connection to a stub WAN endpoint
  "uplink"/"uplinkendpoint" are not standard OSIRIS JSON types either,
  same rationale as the tunnel pair above).
- Unified wired/wireless clients (`osiris.hpe.arubacentral.client` no
  standard "client device" resource type exists in chapter 7.5)
  connected to their access device.
- Device-to-device neighbor adjacency (LLDP/CDP-like `network`
  connections, mirroring the Cisco NX-OS/IOS-XE neighbor-stub pattern)
  across switches, APs and gateways; a neighbor of not-yet-known device
  category is stubbed as `osiris.hpe.arubacentral.device` (no standard
  OSIRIS JSON type exists for a generic, unclassified network device).
- Sites (`physical.building` no standard OSIRIS JSON
  resource type exists for a physical site/campus; the closest narrative
  example, `logical.site`, is a group type for location-based grouping,
  not this producer's inventory-item-with-health-status shape) and
  device groups (`logical.devicegroup`, with devices wired in via
  config-health device-group membership) best-effort, since the
  scope-management endpoint paths are inferred rather than confirmed
  against the API reference (see `client.go` doc comments). Each site
  also gets a `contains` connection (the authoritative graph edge, per
  OSIRIS JSON spec chapter 6.4.2's own "rack contains servers" example
  for physical, single-parent containment) to every switch/AP/gateway
  found there, plus a parallel, deliberately lean `logical.site` group
  (chapter 6.4.3's presentation layer membership only, no properties)
  with those same devices as members. Clients are intentionally not
  wired into either: they are numerous and already carry their site via
  `provider.site` and a site's `device_count` refers to infrastructure,
  not end users.
- Config-health compliance summary/issues folded onto the matching
  device resource as a drift-detection signal (status downgrade +
  `config_status`/`top_priority_issue`/`config_issue_count` properties;
  full issue payload under `extensions["osiris.hpe.arubacentral"]` in
  `--purpose audit` only) also best-effort/inferred paths.
- `--site` filter to scope collection to a subset of sites, plus `--all`
  to auto-discover and export every accessible site non-interactively.
- `--purpose documentation|audit` and `--safe-failure-mode` per the
  OSIRIS JSON producer SDK contract the producer's only
  document-shaping contract.
- `metadata.scope.clusters` records which API Gateway cluster/base URL
  the export came from (e.g. `"eucentral3 (https://de3.api.central.arubanetworks.com)"`)
  and `metadata.scope.purpose` records which of `documentation`/`audit`
  the document was generated under document-wide context per OSIRIS JSON
  spec chapter 4.3.6/13.1.3.
- Site health (`GET /network-monitoring/v1/sites-health`) folded onto
  the matching `physical.building` resource: overall health
  as a drift-detection signal (documentation; degrades the resource's
  status), plus device/client health breakdowns (audit only) - mirrors
  the device config-health enrichment. Best-effort: only the endpoint's
  documented sortable fields (site/device/client health) are modeled;
  the API also describes poor-health reasons and device/client/VM/host
  counts by tier that aren't confirmed field names against a live
  tenant, so they're not guessed at (see `client.go` doc comment
  re-run with `--purpose audit --include-raw-body` to capture the true
  payload and correct this).
- Per-device-category site health
  (`GET /network-monitoring/v1/sites-device-health` AP/switch/gateway/
  bridge health) folded onto `physical.building`
  as `ap_health`/`switch_health`/`gateway_health`/`bridge_health` 
  audit only.
- `Unmanaged` type neighbors (the devices Central sees via LLDP/CDP but
  doesn't manage) get their stub resource enriched via
  `GET /network-monitoring/v1/unmanaged-device/{mac}` audit +
  `--include-raw-body` only, since the response shape isn't documented.
  The MAC is derived from the neighbor's `tpd_<12 hex chars>` synthetic
  serial (inferred pattern, not documented).
- Isolated-device reports
  (`GET /network-monitoring/v1/isolated-devices/{site-id}`) attached as
  raw data on the matching `physical.building` resource
  audit + `--include-raw-body` only. Not modeled as named resources:
  the one tested example of this endpoint's response had an empty array,
  so per-device field names are unconfirmed.
- Support for HPE GreenLake "Personal API clients" (self-service
  client_id/client_secret pairs generated under
  `common.cloud.hpe.com/manage-account/api` when no IT-provisioned API
  Gateway application is available). An access token is minted via
  `grant_type=client_credentials` against the fixed GreenLake SSO
  endpoint (`sso.common.cloud.hpe.com/as/token.oauth2`) and re-minted
  the same way on expiry/401, rather than requiring a pre-issued
  access/refresh token pair the user of a personal client would not have.
- `--include-raw-body`: attaches the true, unmodified API response body
  for each switch/AP/gateway under
  `extensions["osiris.hpe.arubacentral"].raw` when combined with
  `--purpose audit` (a lossless fallback for fields not yet modeled).

### Changed
- Output layout unified across every run, one site or many:
  `<output-dir>/<site-name>/hpe-arubacentral-<timestamp>-<site-name>.json`
  `-o`/`--output` is always an output directory for a single site it
  previously meant a literal output file path; that mode is removed.
  Default when `-o` is omitted is a fixed directory name,
  `osirisjson-hpe-arubacentral`, not a timestamped one: re-running from
  the same working directory (or with `-o` pointing at the same
  directory) reuses the existing hierarchy and adds each site's new
  timestamped file alongside prior ones, instead of scattering a new
  directory per run. Running from a fresh working directory (or a new
  `-o` target) builds the hierarchy from scratch.
  See `OutputPath` in `config.go`.
- Every "Saved to" line and the final "export complete" `output_dir` log
  field now show the resolved absolute path, not whatever relative form
  `--output` (or the default) was given in so the log alone is enough
  to locate the files regardless of the working directory a run happened
  to start from.
- `-o`/`--output` is dual-purpose: for a single site it is a literal
  output file path; for a run that resolves to two or more sites
  (`--all`, a comma-separated `--site` list, or a numeric multi-pick) it
  is an output directory created if missing that each site's
  auto-generated filename is written into. With no `-o`, multi-site runs
  write to the current directory.
- A multi-site run (`--all`, interactive "all"/blank, a comma-separated
  `--site` list, or a numeric multi-pick) collects and writes one
  document per site, one `hpe-arubacentral-<timestamp>-<sitename>.json`
  per site, instead of bundling every selected site into one combined
  document (e.g. what would otherwise be
  `hpe-arubacentral-<timestamp>-all-sites.json` for "all"). A single
  site is unaffected. The default output filename is
  `hpe-arubacentral-<filesystem-safe-timestamp>-<sitename>.json`
  (`all-sites` for the unfiltered fallback, the sanitized site name for
  a single site, `+`-joined names for a few, `<n>-sites` beyond that);
  RFC3339 colons are replaced with dashes since they are illegal in
  Windows filenames.
- `--purpose audit` vs `documentation`: client
  (`osiris.hpe.arubacentral.client`) properties that fingerprint the
  specific device host name, user name, OS, manufacturer,
  authentication type, connection timestamp are audit-purpose only;
  `documentation` keeps just connectivity (MAC, VLAN/WLAN, site, IP).
- `ListAPsWithRaw` scopes to the requested site(s) server-side
  (`siteId in (...)`, alongside the status filter) whenever `--site`
  resolves to specific sites, instead of always fetching every access
  point in the account and discarding the rest client-side.

### Fixed
- Fatal crash on every tested account: `Switch.stackMemberId` was typed
  as Go string but the API returns a JSON number, so `ListSwitches` (and
  therefore the whole run) failed with `json: cannot unmarshal number
  into Go struct field Switch.stackMemberId of type string`. Corrected
  to an int.
- Sites/device-groups collection always failing with
  `400 PAGE_LIMIT_SIZE_EXCEEDED`: those two `network-config/v1alpha1`
  endpoints reject the 1000-item page size used elsewhere in this
  client. They now page at 100 items (`configPageLimit`) instead. This
  also confirms both endpoint paths are correct against a test (a
  specific 400, not a 404).
- Another fatal crash on tested switch telemetry:
  `SwitchTrend.cpuUtilization`/`memoryUtilization`/`systemTemperature`
  (and the same two fields on `AccessPoint`/`Gateway`) were typed as Go
  ints but the API reports them as fractional numbers (e.g. `31.25`), so
  `ListSwitches` failed with
  `json: cannot unmarshal number 31.25 into Go struct field ... of type int`.
  Corrected to float64, matching the PoE/power fields already on `SwitchTrend`.
- Device-to-device topology (neighbor adjacency) was silently dropped
  entirely: `/neighbours/{serial}` doesn't use the `{"items": [...]}`
  envelope every other list endpoint in this client does and since the
  only caller checked `err == nil` with no logging, a parsing failure
  read as "no neighbors" instead of a bug - no switch-to-switch,
  switch-to-AP, or unmanaged-device adjacency was ever collected. A
  first fix (assuming a bare array, based on the fixture-dumping tool
  splitting results into one file per neighbor) was itself disproved
  against a test (`cannot unmarshal object into []Neighbor`);
  parsing is now tolerant of multiple shapes (bare array, the standard
  envelope, or a flat object keyed by neighbor identifier) so the next
  surprise degrades gracefully instead of silently dropping data again.
  Also: `/neighbours` mixes in `Client` and `Stack` type entries that
  duplicate data already modeled elsewhere
  (`osiris.hpe.arubacentral.client` connections,
  `osiris.hpe.arubacentral.stack` groups) - these are filtered out to
  avoid double-counting/bogus stubs; genuine device types (`Switch`,
  `Access Point`, `Gateway`, `Unmanaged` and any not yet seen) are kept.
- Switch stacks: `/switches/{serial}/interfaces` and
  `/hardware-categories` 404 when queried by a non-conductor stack
  member's own serial (confirmed against a test); only the
  stack's conductor accepts these two and its response covers every
  physical member (each item carrying its own `serialNumber`).
  Collection now queries only the conductor for a stack and routes each
  returned interface/hardware item back to its own member's switch
  resource, instead of erroring per member and misattributing everything
  it did get to the conductor alone.
- `/gateways/{serial}/vlans` always failing with
  `400 "limit value was either less than 0 or greater than the maximum supported limit"`:
  the API reference caps this endpoint at 100 items/page and requires cursor
  pagination, unlike the 1000/offset used elsewhere in this client. Also
  switched `/gateways/{serial}/ports` and `/aps/{serial}/tunnels` to
  cursor pagination per the reference (dormant bug: within limit range
  today, so not yet observed failing, but wrong pagination style).
- `physical.building` resources were not filtered by `--site`:
  a single-site export still listed every site in the account
  (`/network-config/v1alpha1/sites` was never passed through the same
  site filter already applied to switches/APs/gateways). The document
  now only describes the site(s) it was scoped to collect, per OSIRIS
  JSON spec chapter 4.3.6 (`metadata.scope` sets the boundary;
  resources must stay within it).
- Same class of bug, found during tests against a multi-site account:
  `osiris.hpe.arubacentral.client` resources were not filtered by
  `--site` either. `/network-monitoring/v1/clients` is an account-wide
  endpoint with no site-scoped query parameter and unlike
  switches/APs/gateways/sites its result was never passed through
  `keepSite` before being transformed, so every site's export bundled
  every other site's clients too - inflating each document's size and
  making every per-site snapshot inaccurate (each one described the
  whole account's client population, not just that site's).
- Found during tests with thousands of clients:
  `--purpose audit --safe-failure-mode fail-closed` aborted the entire
  document build for any site with client data, erroring "secret
  scanning detected N finding(s)" against every client's
  `authentication_type` property. The value is a classification string
  (e.g. "802.1X", "WPA3-PSK"), not a secret, but the key name contains
  the substring "auth", which `pkg/sdk`'s cross-producer secret scanner
  (`redact.go`, `SensitiveKeyPatterns`) treats as sensitive by design
  (to catch `auth_token`, `authorization_header`, etc.) - a false
  positive this producer triggered, not a scanner bug, so the fix is
  here rather than in the shared SDK. The property is now named
  `security_type`, matching `TransformWLANs`' `security`/
  `security_level` naming convention.
- `ListSites` called the pre-release `network-config/v1alpha1/sites`
  path (inferred from the `device-groups` endpoint naming convention,
  since sites was never part of the curated API reference this producer
  otherwise follows). Confirmed against the official reference: the
  stable path is `network-config/v1/sites`. Switched to it; the response
  shape (`items`, offset/limit pagination) is unchanged, so no transform
  changes were needed.

### Known limitations (follow-up work)
- Found during tests, confirmed by crosschecking a tested site's export
  against Aruba Central's own CSV status report:
  `/network-monitoring/v1/aps` returned only `ONLINE` access points when
  called with no filter offline APs were silently absent from the result
  entirely, not merely mis-reported.
  Unlike this same gap, `/switches` and `/gateways` do not default this
  way (confirmed: every offline switch/gateway on the test site was
  present, just occasionally with a stale `status` value a separate,
  upstream Aruba Central data-freshness issue this producer cannot
  correct, since it faithfully reports whatever status string the API
  endpoint itself returns).
  [Opened a discussion on Airheads community about this issue](https://airheads.hpe.com/discussion/new-central-api-get-a-list-of-access-points)
- Sites and device-groups endpoint paths are confirmed to work against a
  test (see Fixed, above). `ListSites` now additionally uses the
  confirmed-stable `network-config/v1/sites` path per the official API
  reference, not the pre-release `v1alpha1` path this producer used
  before that reference was checked. `device-groups` and config-health
  summary/issues remain on the unconfirmed `v1alpha1`-pattern paths -
  not yet verified against the official reference.
- Not yet collected: `mon-topology` (redundant with device+neighbor data
  collected today), `mon-isolated-device`, gateway DHCP pools/leases,
  gateway WAN/LAN tunnel health summaries, application visibility,
  firmware/audit/webhook/event services and the full
  `network-config/v1alpha1` configuration-management surface
  (deliberately out of scope - OSIRIS models topology, not
  configuration/IaC).
- No multi-account batch mode: one credential set collects one Aruba
  Central account per run (unlike the Azure/AWS producers' CSV batch
  across many accounts), since Aruba Central's auth model is
  account-scoped, not subscription-scoped.

[Unreleased]: ../../../../CHANGELOG.md
[0.2.1]: ../../../../CHANGELOG.md#0161---2026-12-10
[0.2.0]: ../../../../CHANGELOG.md#0150---2026-12-02
[0.1.0]: ../../../../CHANGELOG.md#064---2026-07-23
