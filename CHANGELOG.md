# Changelog

Release-level index for the `go.osirisjson.org/producers` Go module.

The format follows:
- [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)

Specification versioning follows:
- [Semantic Versioning](https://semver.org/spec/v2.0.0.html)

To maintain a consistent line width across `CHANGELOG.md` and all
documents (excluding links, code examples, and tables), we adhere to:
- [RFC 7994](https://datatracker.ietf.org/doc/html/rfc7994#section-4.3)

A single git tag covers the entire Go module (Go's proxy resolves
`@latest` to the highest SemVer tag on the module). Each producer keeps
its own behavioral version (`metadata.generator.version` in emitted
documents) in its own per-producer `CHANGELOG.md`. This file lists which
producer behavior versions shipped under each module tag.

- OSIRIS JSON producer for Amazon AWS:
  [`osiris/hyperscalers/aws/CHANGELOG.md`](osiris/hyperscalers/aws/CHANGELOG.md)
- OSIRIS JSON producer for Microsoft Azure:
  [`osiris/hyperscalers/azure/CHANGELOG.md`](osiris/hyperscalers/azure/CHANGELOG.md)
- OSIRIS JSON producer for Cisco APIC:
  [`osiris/network/cisco/apic/CHANGELOG.md`](osiris/network/cisco/apic/CHANGELOG.md)
- OSIRIS JSON producer for Cisco IOS-XE:
  [`osiris/network/cisco/iosxe/CHANGELOG.md`](osiris/network/cisco/iosxe/CHANGELOG.md)
- OSIRIS JSON producer for Cisco NX-OS:
  [`osiris/network/cisco/nxos/CHANGELOG.md`](osiris/network/cisco/nxos/CHANGELOG.md)
- OSIRIS JSON producer for Cisco Catalyst SD-WAN Manager:
  [`osiris/network/cisco/catalyst-sd-wan-manager/CHANGELOG.md`](osiris/network/cisco/catalyst-sd-wan-manager/CHANGELOG.md)
- OSIRIS JSON producer for HPE Aruba Networking Central:
  [`osiris/network/hpe/arubacentral/CHANGELOG.md`](osiris/network/hpe/arubacentral/CHANGELOG.md)

For changes to the OSIRIS JSON Producer SDK architectural guidelines and
documentation, see [`docs/guidelines/v1.0/CHANGELOG.md`](docs/guidelines/v1.0/CHANGELOG.md).
For changes to the OSIRIS JSON specification, core documents and 
OSIRIS JSON core schema itself, see the [OSIRIS JSON Repository](https://github.com/osirisjson/osiris).

---

## [0.16.2] - 2026-12-26

Golden documents are validated with the [OSIRIS JSON SDK](https://github.com/osirisjson/osiris-sdk)
instead of the deprecated npm package. No OSIRIS JSON Producer's emitted
documents or behavior version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.2.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.7.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.4.1 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.2 (no change) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer | 0.2.1 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.2.1 (no change) |

### Changed
- `scripts/validate_golden.sh` and the `Golden documents` workflow
  validate with the `osirisjson` command of the OSIRIS JSON SDK
  (`go.osirisjson.org/sdk`), pinned to `v0.3.0`, instead of the
  deprecated npm package `@osirisjson/cli`. The script needs Go and no
  longer needs Node.js.
- `scripts/validate_golden.sh`: a golden file that cannot be validated,
  a missing search directory and `--profile` without a value exit with
  status 2.

### Removed
- `scripts/validate_golden.sh`: `OSIRIS_CLI_VERSION`, replaced by
  `OSIRISJSON_VERSION` (default `v0.3.0`).

## [0.16.1] - 2026-12-10

Every OSIRIS JSON producer reports elapsed time in its run log (stderr)
useful for OSIRIS JSON consumers, pipeline dashboards or CI: on each
per-target end-of-collection line and on the end-of-run line.
Emitted OSIRIS JSON documents are unchanged apart from the
`metadata.generator.version` bump.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | [0.2.1](osiris/hyperscalers/aws/CHANGELOG.md#021---2026-12-10) |
| Microsoft Azure OSIRIS JSON producer | [0.7.1](osiris/hyperscalers/azure/CHANGELOG.md#071---2026-12-10) |
| Cisco APIC OSIRIS JSON producer | [0.4.1](osiris/network/cisco/apic/CHANGELOG.md#041---2026-12-10) |
| Cisco IOS-XE OSIRIS JSON producer | [0.2.1](osiris/network/cisco/iosxe/CHANGELOG.md#021---2026-12-10) |
| Cisco NX-OS OSIRIS JSON producer | [0.2.2](osiris/network/cisco/nxos/CHANGELOG.md#022---2026-12-10) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer | [0.2.1](osiris/network/cisco/catalyst-sd-wan-manager/CHANGELOG.md#021---2026-12-10) |
| HPE Aruba Networking Central OSIRIS JSON producer | [0.2.1](osiris/network/hpe/arubacentral/CHANGELOG.md#021---2026-12-10) |

### Added
- `pkg/testharness`: `LogRecorder` captures the slog records a producer
  writes as JSON, so a test can check the attributes of a log event.

## [0.16.0] - 2026-12-08

The Microsoft Azure OSIRIS JSON producer behavior version 0.7.0: native
acquisition from Azure Resource Manager, Resource Graph and Microsoft
Graph with built-in Microsoft Entra ID sign-in, and removed dependency
on the Azure CLI. No other OSIRIS JSON producer's emitted documents or
behavior version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.2.0 (no change) |
| Microsoft Azure OSIRIS JSON producer | [0.7.0](osiris/hyperscalers/azure/CHANGELOG.md#070---2026-12-08) |
| Cisco APIC OSIRIS JSON producer | 0.4.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer | 0.2.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.2.0 (no change) |

### Highlights (Microsoft Azure 0.7.0)
- **Breaking - no Azure CLI is need:** every read goes to Azure Resource
  Manager, the Resource Graph API and Microsoft Graph directly, with
  pinned api-versions and every result page followed. The Azure CLI, its
  `resource-graph` extension and an `az login` session are no longer
  required or used.
- **Breaking - topology:** a private endpoint `contains` its network
  interface, the private endpoint -> subnet connection is emitted only
  when that interface is not in the document.
- **Breaking - command line:** command line errors exit with status 2
  instead of 1, and an unexpected argument is rejected.
- **Authentication:** `osirisjson-producer azure login`/`logout`
  (browser or device code, saved sign-in readable by the user only)
  and `--auth` (or `OSIRIS_AZURE_AUTH`) for client secret, client
  certificate, managed identity and workload identity, with secrets
  read from the `AZURE_*` environment variables only.
- **Fixes:** subscriptions selected by name, storage firewall IP
  rules, NSG rules with application security groups, container
  registry geo-replications, web app inbound addresses, Resource Graph
  enrichment beyond 1000 rows and deterministic peering connections.

See the [Microsoft Azure changelog](osiris/hyperscalers/azure/CHANGELOG.md#070---2026-12-08).

### Changed
- `go.mod`: the module requires Go 1.26 or later and depends on
  `github.com/Azure/azure-sdk-for-go/sdk/azcore` v1.24.0 (Microsoft
  Azure producer only).
- `osirisjson-producer` (bundled build): a built-in vendor error that
  names its own exit status is returned with that status instead of 1.
- `testdata-policy-allowlist.json`: exceptions for the Microsoft
  Azure sign-in constants (Instance Metadata Service address, loopback
  redirect addresses, Azure CLI public client ID); the fixture
  exceptions follow the fixtures to their Azure Resource Manager form.
- The new producer issue template no longer shows an Azure CLI example.

## [0.15.0] - 2026-12-02

The HPE Aruba Networking Central OSIRIS JSON producer behavior version
0.2.0: site-scoped, stably identified and port-level inventory, explicit
New Central authentication, per-endpoint collection outcomes and safe
publication. No other OSIRIS JSON producer's emitted documents or
behavior version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.2.0 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.4.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer | 0.2.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | [0.2.0](osiris/network/hpe/arubacentral/CHANGELOG.md#020---2026-12-02) |

### Highlights (HPE Aruba Networking Central 0.2.0)
- **Security:** log-and-redact replaces every detected secret and the
  document is scanned again before it is written, `off` is removed,
  errors carry no response bodies, redirects are never followed, the
  token file must be private and is never rewritten and documents are
  published privately and atomically without overwriting.
- **Authentication:** explicit `--auth-mode central|glp|token`, one
  token renewed before expiry and shared by the whole run; Classic
  Central refresh tokens are rejected.
- **Scope and identity:** sites are resolved by native site ID and
  account-wide radios, BSSIDs, WLANs and swarms no longer leak into
  site documents, optional `--source-id` qualifies every ID; WLANs are
  identified by native ID.
- **Graph:** inventory first, then relationships: managed devices keep
  their records, neighbor links are port to port with parallel links
  kept distinct, stack groups are emitted, tunnels resolve to the
  managed gateway, uplinks are local interfaces.
- **Outcomes:** each document records its outcome and limitations, a
  failed site fails the run, `--require-complete` also fails on partial
  sites.
- **Breaking:** identifiers of WLANs, broadcast, neighbor, client, VSX
  and tunnel connections and of BSSIDs change, several properties are
  renamed, statuses without evidence become `unknown`, and the output
  is flat (no per-site subdirectory). See the producer migration notes.
- `testdata/`: synthetic HPE Aruba Networking Central `lab_campus` and
  `partial_permissions` source and golden fixtures.

See the [HPE Aruba Networking Central changelog](osiris/network/hpe/arubacentral/CHANGELOG.md#020---2026-12-02).

### Added
- `pkg/sdk`: `Provider.Model` (`provider.model`, OSIRIS JSON spec
  section 4.3.4) for the hardware model of physical devices.
- `pkg/sdk`: `RedactElements` replaces detected secrets in the
  producer-defined members of resources, connections and groups and
  `VerifyNoSecrets` reject an assembled document that still carries one.
- `pkg/sdk`: `PublishFile` writes an artifact privately, atomically and
  without overwriting, confined to an output root.

### Changed
- `testdata-policy-allowlist.json`: the two exceptions for the removed
  HPE Aruba Networking Central 0.1.0 test file are dropped.

## [0.14.0] - 2026-11-27

The Amazon AWS OSIRIS JSON producer behavior version 0.2.0: safe export,
verified caller identity, account selection, an organization and account
catalog, paged core collection with operation outcomes and a
schema-valid VPC graph. No other OSIRIS JSON producer's emitted
documents or behavior version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | [0.2.0](osiris/hyperscalers/aws/CHANGELOG.md#020---2026-11-27) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.4.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer | 0.2.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Amazon AWS 0.2.0)
- **Security:** raw SDK bodies are built only for `--purpose audit`
  with `--include-raw-body` and are redacted, every document is
  checked for secrets before it is written, AWS error text is reduced
  to service, operation and error code, `--safe-failure-mode off` is
  removed.
- **Identity and output:** every target is verified with STS and an
  account mismatch is rejected, documents are written privately and
  atomically and never overwrite an existing file, regions and account
  IDs are validated.
- **Account selection:** flag `-A` / `--account` collects one or more
  comma-separated account profiles.
- **Account catalog:** `metadata["osiris.aws"]` carries the AWS
  organization and the exported and referenced accounts. Adds the
  official AWS SDK modules `service/account` and `service/organizations`.
- **Coverage:** VPCs, subnets, route tables, network interfaces and
  instances are paged, `metadata["osiris.aws"].coverage` reports
  per-operation outcomes; a batch in which every target fails exits
  nonzero.
- **Graph:** schema-valid statuses everywhere, effective route table
  associations (explicit and main) and instance network interface
  attachments.
- **S3:** bucket security settings that could not be read are listed
  as unverified instead of being reported as disabled.
- **Breaking:** route table to subnet connections use type
  `osiris.aws.routetable.association`, so their IDs change, connection
  endpoints that were not collected no longer become fabricated
  cross-account stubs, a transit gateway shared through AWS RAM is
  keyed by its owner account, so it is emitted once and its ID changes.
- `testdata/`: synthetic Amazon AWS `core-vpc`, `s3-unverified` and
  `shared-tgw` source and golden fixtures for both purposes.

See the [Amazon AWS changelog](osiris/hyperscalers/aws/CHANGELOG.md#020---2026-11-27).

## [0.13.0] - 2026-11-21

Repository test data policy and its CI gate and the Cisco Catalyst
SD-WAN Manager OSIRIS JSON producer behavior version 0.2.0 (formerly
vManage). No other OSIRIS JSON producer's emitted documents or behavior
version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.4.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco Catalyst SD-WAN Manager OSIRIS JSON producer (formerly vManage) | [0.2.0](osiris/network/cisco/catalyst-sd-wan-manager/CHANGELOG.md#020---2026-11-19) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Cisco Catalyst SD-WAN Manager 0.2.0)
- **Rename:** `cisco catalyst-sdwan-manager` replaces `cisco vmanage`
  (no alias) with new provider, namespace, generator and file names.
- **Cross-site graph:** each site document keeps its cross-site OMP
  sessions and tunnels through neighbor resources whose IDs match
  their own site documents, so an OSIRIS JSON Consumer can analyze and
  merge the documents by ID.
- **Security:** documentation allowlist, redacted raw export, private
  atomic publication, bounded and classified API errors, same-origin
  redirects, a coverage record in every document and a strict exit
  contract (`--require-complete`).
- **Breaking:** Cisco Catalyst SD-WAN Manager OSIRIS JSON Producer
  behavior version 0.2.0. The vManage OSIRIS JSON Producer is renamed:
  `cisco catalyst-sdwan-manager` replaces `cisco vmanage` (no alias),
  the package moves to `osiris/network/cisco/catalyst-sd-wan-manager`,
  and documents use `provider.name` `cisco.catalystsdwanmanager`, the
  `osiris.cisco.catalystsdwanmanager` extension namespace and the
  `osirisjson-producer-cisco-catalyst-sdwan-manager` generator name.
  Each site document now keeps its cross-site OMP sessions and tunnels
  by carrying the remote endpoints as neighbor resources with the same
  IDs as in their own site documents; sites are `logical.site` groups;
  `--purpose documentation` keeps an explicit field allowlist;
  `--include-raw-body` redacts every row; documents are published
  privately and atomically; diagnostics carry no response bodies;
  redirects stay on the controller origin; every document records its
  discovery coverage; and a run fails when a selected site is not
  written (`--require-complete` also fails on partial documents).
  See the producer [`CHANGELOG.md`](osiris/network/cisco/catalyst-sd-wan-manager/CHANGELOG.md#020---2026-11-21).

### Added
- [OSIRIS JSON Producers Test Data Policy](docs/policies/OSIRIS-PRODUCER-TEST-DATA-POLICY.md):
  the approved example addresses, MACs, hostnames, device names,
  coordinates, sites, AS numbers, serial numbers and credentials for
  every committed file, with a reviewed exception contract. Policy
  changes are tracked in [`docs/policies/CHANGELOG.md`](docs/policies/CHANGELOG.md).
- `internal/policies/testdatapolicy`: an offline, standard-library
  checker run by `go test ./...` that scans every file in the
  repository index and fails on any non-approved identifier, stale or
  expired exception, symlink, submodule or unreviewed binary.
- Hyperscalers identity rules for Microsoft Azure (tenant and
  subscription GUIDs, Azure Resource Manager paths, resource groups and
  resource names) and Amazon AWS (account IDs, ARNs, hexadecimal
  resource IDs and resource names).
- `testdata-policy-allowlist.json`: reviewed, per-occurrence exceptions
  for protocol-semantic literals (link-local and non-contiguous mask
  negative tests), secret-detection test shapes and the service-defined
  Recovery Services backup fabric name.
- `test-data-policy.yml` workflow: a dedicated check on pushes, pull
  requests to `main` and `dev` and manual runs.
- Cisco Catalyst SD-WAN Manager source-to-golden `/testdata` fixtures:
  `lab_sdwan` (a control-plane site) and `lab_cross_site` (two WAN edge
  sites and a controller site joined by a cross-site tunnel and OMP
  sessions), with the expected per-site documents at both `--purpose`
  levels, checked byte for byte by `TestGolden`.
- Cisco NX-OS source-to-golden `/testdata` fixtures (`n9k_c9300v`):
  synthetic NX-API command bodies for a Nexus 9300v and the expected
  documents at both `--purpose` levels, checked byte for byte by
  `TestGolden`. The NX-OS behavior version is unchanged.

### Changed
- Tests, fixtures, help text and changelog examples across the AWS,
  Azure, Cisco, HPE Aruba Networking Central, SDK and `osirismeta`
  packages now use only approved example values. Changed golden
  documents: the Cisco IOS-XE `c8000v` audit golden (`TST`
  certificate serial numbers) and the four Microsoft Azure hub-spoke
  goldens (synthetic GUIDs and `RG-LAB-*` resource groups). Resource,
  connection and group counts and relationships are unchanged.
- Cisco command help no longer documents a `-p` password flag; the
  password is prompted for.

---

## [0.12.0] - 2026-11-15

Cisco APIC OSIRIS JSON producer behavior version 0.4.0: logical paths,
vPC and pods, L3Out external connectivity and source-typed external
neighbour identity. No shared package changed. No other OSIRIS JSON
producer's behavior version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | [0.4.0](osiris/network/cisco/apic/CHANGELOG.md#040---2026-11-15) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.1 (no change) |
| Cisco vManage OSIRIS JSON producer | 0.1.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Cisco APIC 0.4.0)
- **Logical paths and vPC:** `osiris.cisco.path` resources per
  `fabricPathEp` DN with one member edge per leg (port, port-channel,
  vPC leg port-channel or leaf node), EPG -> path static attachments,
  endpoint -> path observations, vPC domains with their member leaves
  and `physical.pod` groups. A vPC never gets a single owner and no
  placeholder path is created for an unresolved attachment.
- **L3Out:** external EPGs and their policy prefixes as resources,
  external EPG provide/consume edges, L3Out -> border leaf and
  L3Out -> routed path edges and bridge domain -> L3Out edges.
  Configured intent only: no installed route or routing session is
  implied.
- **External neighbour identity:** LLDP chassis id, then CDP device
  id, never a shortened system name; conflicting observations stay
  separate and flagged.
- **Fixed:** port-channel paths resolve by interface policy group
  name; FEX paths no longer resolve to a leaf port; bridge-domain,
  subnet, L3Out and endpoint resources carry `provider.type`.

All APIC fabric, tenant, policy, port and group IDs emitted by precedent
release `0.3.0` remain unchanged.

**Breaking** for APIC external neighbour IDs and the connections that
reach them; each new neighbour lists the IDs it replaces
in `legacy_ids`.

### Changed
- Cisco APIC: logical paths, vPC domains, pods, L3Out external
  connectivity and external neighbour identity. See the
  [Cisco APIC 0.4.0 entry](osiris/network/cisco/apic/CHANGELOG.md#040---2026-11-15).
- `testdata/`: the Cisco APIC scenarios cover two pods, logical paths,
  vPC (including across two FEXes), parallel links, port-channel
  membership, L3Out (two VRFs sharing a routed port and a prefix) and
  external neighbour identity cases. Each scenario has a provenance
  `manifest.json` file.

---

## [0.11.0] - 2026-11-14

Cisco APIC OSIRIS JSON producer behavior version 0.3.0: configured
policy intent, raw attribute fallback and a corrective security and
completeness baseline. Cisco NX-OS 0.2.1 raw-body redaction fix. One
shared SDK change: the document secret scan now covers the whole
serialized document. A canonical-validation CI gate for golden
documents.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | [0.3.0](osiris/network/cisco/apic/CHANGELOG.md#030---2026-11-14) |
| Cisco IOS-XE OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | [0.2.1](osiris/network/cisco/nxos/CHANGELOG.md#021---2026-11-14) |
| Cisco vManage OSIRIS JSON producer | 0.1.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Cisco APIC 0.3.0)
- **Configured policy intent:** application profiles as
  `logical.application` groups; contracts, subjects and filters as
  resources; EPG and VRF resource anchors; forward relation edges
  (EPG provides/consumes contract, subject -> filter, EPG -> BD,
  BD -> VRF, L3Out -> VRF), resolved by `tDn`, local tenant, then
  tenant `common`. Intent only: no edge states that traffic flows.
- **Raw attribute fallback:** `--include-raw-body` (`--purpose audit`)
  attaches every collected object's redacted attributes to the entity
  that owns it, with size caps and an omitted-object record.
- **Collection:** validated APIC responses, rejected and
  duplicate object counts, unresolved and out-of-scope relation counts,
  and no document for an empty fabric inventory.
- **Security:** complete secret scanning, diagnostics without APIC
  response content, refused redirects, `log-and-redact` rejected.

All resource and group IDs emitted by APIC `0.2.0` are unchanged.

**Breaking** to the APIC CLI (`log-and-redact` rejected,
`--include-raw-body` requires `--purpose audit`, empty inventory fails)
and to the tenant hierarchy (EPG groups nest under their application
group).

### Added
- `testdata/`: Cisco APIC scenarios `lab_fabric` (complete synthetic
  fabric) and `lab_fabric_partial` (failed, malformed and unresolvable
  optional data), synthetic APIC class responses with their expected
  golden documents at both purposes.
- CI: the `Golden documents` workflow validates every golden document
  under `testdata/` with the canonical OSIRIS JSON CLI at the strict
  profile, CLI release pinned to `0.1.0`.
- `scripts/validate_golden.sh`: `OSIRIS_CLI_VERSION` selects an exact
  CLI release.

### Changed
- `pkg/sdk`: the document secret scan (`ScanDocument`, run by
  `DocumentBuilder.Build`) now inspects the OSIRIS JSON document in its
  serialized form.
  Every string value is checked against the value patterns,
  including resource, connection and group `name`, `description` and
  `provider` members, `metadata.scope`, `metadata.coverage` and
  namespaced metadata members, and values held in typed slices,
  structs and raw JSON. Key names are checked at every depth inside
  `properties`, `extensions`, `tags` and namespaced metadata members.
  A sensitive key whose value is exactly `[REDACTED]`
  (`sdk.RedactedValue`), empty or null is treated as already redacted.
  A value that cannot be serialized is reported as a finding. Findings
  are reported in a stable order. A `fail-closed` run can now abort on
  data that previously passed unscanned.
- Cisco APIC: configured policy intent (application profiles,
  contracts, subjects, filters, EPG provide/consume relations) as
  resources and relation edges.
- Cisco APIC: `--include-raw-body` attaches every collected object's
  redacted attributes to its owning entity; `log-and-redact` is
  rejected; diagnostics no longer include APIC response content;
  redirects are refused; malformed class responses and empty fabric
  inventory fail instead of producing a misleading document.
- Cisco NX-OS: the raw body of a sensitive-named command is
  replaced by `[REDACTED]` under `--include-raw-body`.

See the [Cisco APIC 0.3.0 entry](osiris/network/cisco/apic/CHANGELOG.md#030---2026-11-14)
and the [Cisco NX-OS 0.2.1 entry](osiris/network/cisco/nxos/CHANGELOG.md#021---2026-11-14)
for the full list of changes.

---

## [0.10.0] - 2026-11-12

Cisco IOS-XE OSIRIS JSON producer rebuilt for behavior version 0.2.0:
secure transport, a second transport (RESTCONF), source-native
identity, core taxonomy, topology, and an audit-purpose security
posture. One shared SDK fix. No other OSIRIS JSON producer's behavior
version changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.6.0 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | [0.2.0](osiris/network/cisco/iosxe/CHANGELOG.md#020---2026-11-12) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco vManage OSIRIS JSON producer | 0.1.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Cisco IOS-XE 0.2.0)
- **Secure, bounded transport:** SSH host keys are verified against
  `known_hosts` by default (`--insecure` opts out with a warning); no
  password flag; every network phase has a deadline; NETCONF 1.0 and
  1.1 framing with size caps, namespace-aware `rpc-reply` parsing and
  message-id pairing.
- **RESTCONF and NETCONF:** `--transport auto|netconf|restconf` for
  devices that keep NETCONF disabled. Both transports emit the same
  document from the same YANG models.
- **Truthful, partial-tolerant collection:** typed YANG decoding that
  never mistakes a malformed reply for an empty one, and a per-operation
  `coverage` extension plus a `metadata.scope.description` summary of
  what a document is missing and why.
- **Identity and taxonomy:** resource IDs are
  `cisco.iosxe::<chassis-serial>[/...]` and `provider.name` is
  `cisco.iosxe`, so IDs no longer depend on the target address; the
  device is `network.router` or `network.switch` from its own software
  banner; ports are `network.router.port` / `network.switch.port` /
  `network.interface.lag`; VRFs are `network.vrf` groups.
- **Topology:** device-to-port containment, LLDP and CDP merged into one
  link per adjacency (`physical.fiber` only with optical transceiver
  evidence), VLANs, connected subnets, configured static routes, and at
  audit purpose BGP and OSPF sessions.
- **Audit-purpose security posture:** AAA, local accounts, management
  services, DNS, SNMP, syslog, NTP, PKI/IKEv2/IPsec, control-plane
  policy, access lists (`osiris.cisco.acl`) and installed certificates
  (`network.security.certificate`).
  Credential material is never decoded or emitted.
- **Inventory and data minimization:** structured hardware inventory and
  per-port transceivers; CPU, memory and interface counters are no
  longer emitted; `--include-raw-body` requires `--purpose audit` and
  attaches only redacted, size-capped operational replies.

**Breaking** to every already-emitted IOS-XE resource and group ID, to
`provider.name`/`metadata.scope.providers`, to interface, VRF group and
neighbor stub types, to several device and interface properties, and to
the audit-purpose BGP/OSPF representation.

See the [Cisco IOS-XE 0.2.0 entry](osiris/network/cisco/iosxe/CHANGELOG.md#020---2026-11-11)
for the full list of changes.

### Added
- `testdata/`: Cisco IOS-XE scenarios `c8000v`, `C9300_24T` and
  `isr4451`, synthetic NETCONF replies with their expected golden
  documents at both purposes.

### Fixed
- `pkg/sdk`: the `basic_auth` secret-scanning rule now reports a match
  only when the token after `Basic ` is base64 that decodes to printable
  `user-id:password` text (RFC 7617). Prose that merely contains the
  word `Basic`, such as the certificate DN `Cisco Basic Assurance Root
  CA 2099` reported by IOS-XE devices, no longer aborts a fail-closed
  run. Real HTTP Basic credentials, padded or not, are still detected.

---

## [0.9.0] - 2026-11-08

Microsoft Azure OSIRIS JSON producer topology enrichment, collection
fixes and credential redaction (behavior version 0.6.0).
No other OSIRIS JSON producers changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | [0.6.0](osiris/hyperscalers/azure/CHANGELOG.md#060---2026-11-08) |
| Cisco APIC OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco vManage OSIRIS JSON producer | 0.1.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Microsoft Azure 0.6.0)
- **Explicit topology:** VM -> NIC, VM -> disk, NIC -> public IP,
  private endpoint -> Private Link target, load balancer -> backend NIC
  or VMSS, workload -> user-assigned identity, monitored resource ->
  data collection rule, SQL database -> elastic pool and SQL failover
  groups, ExpressRoute gateway <-> circuit with its connection resource,
  Route Server placement, NVA <-> Route Server BGP sessions and route
  table -> next-hop NIC / internal load balancer, plus NSG, ASG, route
  table and NAT gateway associations, all from explicit ARM references
  or a unique in-scope private IP match. Every connection is checked for
  referential integrity and deduplicated before the document is built.
- **Corrected semantics:** VNet -> subnet containment direction, backup,
  snapshot lineage and Application Insights -> workspace as `dataflow`,
  ExpressRoute gateway <-> circuit as `network` with connection
  resources typed by `connectionType`, and no invented `status` /
  `state`: status values are limited to the schema enum and omitted
  where Azure reports none.
- **Collection fixes:** ARM IDs resolved case-insensitively; resource
  fields of flat az list output and of `az resource list` (null
  properties) decoded; Key Vault properties, VM power state and the
  management group chain restored; transient az failures retried.
- **Identity metadata:** `provider.account` is each resource's owning
  subscription (from its ARM ID), `metadata.scope.accounts` holds only
  the exported subscription, and a new `metadata["osiris.azure"]`
  catalog lists the exported and referenced subscriptions and their
  tenants, with names only from authoritative sources.
- **`--include-raw-body`** now attaches the redacted ARM object as
  returned by az. `metadata.scope.name` is the subscription display name
  alone.
- **Security:** Application Insights connection strings stored by the
  Azure portal in resource tags, SAS signatures and other credential
  formats are redacted in tags, properties and raw bodies; ExpressRoute
  circuit service keys are no longer emitted; every attached ARM body,
  including struct-derived fallbacks, is redacted, and bodies that will
  not be emitted are removed before the fail-closed scan.

**Breaking** to several connection types, directions and IDs, to
`status` / `state` of resources Azure reports no state for, and to
identity metadata: `provider.account` is each resource's own owning
subscription and `provider.subscription` / `provider.system` are no
longer emitted; `metadata.scope.accounts` holds the exported
subscription ID and `metadata.scope.subscriptions` has been replaced;
tenant and subscription names move to the `metadata["osiris.azure"]`
subscription catalog; Key Vault no longer duplicates `network_acls` in
extensions.
Resource and group IDs are unchanged; connection IDs change only for
the retyped or redirected connections.

See the [Microsoft Azure 0.6.0 entry](osiris/hyperscalers/azure/CHANGELOG.md#060---2026-11-08)
for the full list of changes.

### Added
- `pkg/sdk`: `Metadata.Extensions` emits producer-specific metadata as
  additional namespaced members (`"osiris.<ns>"`), which OSIRIS JSON
  schema permits on `metadata`; they are not OSIRIS JSON v1.0 fields.
  Unset by default, so no other producer's output changes.
- `testdata/`: shared tree of synthetic fixtures and expected documents
  for every producer (`osiris/<category>/<vendor>/<scenario>/`), with
  the approved test data rules; first scenario Microsoft Azure
  `hub-spoke`, two subscriptions exported as separate documents
  (`<scenario>/<subscription>/`).

### Changed
- `scripts/validate-golden.sh` renamed to `scripts/validate_golden.sh`.
  Expected documents are named `purpose/golden_<purpose>.json`; the
  script still discovers files named `golden.json`.

---

## [0.8.0] - 2026-09-01

Cisco APIC producer resource-model, identity, transport,
partial-coverage and topology-graph overhaul (behavior version 0.2.0,
its first `generatorVersion` bump since the initial release).
No other producer changed.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.5.2 (no change) |
| Cisco APIC OSIRIS JSON producer | [0.2.0](osiris/network/cisco/apic/CHANGELOG.md#020---2026-09-01) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.2.0 (no change) |
| Cisco vManage OSIRIS JSON producer | 0.1.0 (no change) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Cisco APIC 0.2.0)
- **Core taxonomy and spec-form identity:** leaf/spine fabric nodes are
  `network.switch`, the APIC controller is `compute.server` (or
  `compute.vm` for a vAPIC), ACI endpoints are `network.interface`, and
  subnets carry `cidr` plus `gateway_ip`. Resource IDs move from an
  opaque hash to `cisco.apic::<apic-dn>` (OSIRIS-JSON-v1.0 2.1.2
  namespaced-native-ID), so an object's ID no longer depends on the
  controller alias it was collected through. `provider.name` and
  `metadata.scope.providers` become `cisco.apic`.
- **Physical topology graph (the producer emitted zero connections
  before):** `l1PhysIf` enriched by `ethpmPhysIf` becomes
  `network.switch.port` resources wired to their node by `contains`;
  `fabricLink`, LLDP and CDP are merged into one `physical.ethernet`
  connection per link with a `discovered_by` provenance list; an
  off-fabric neighbour gets a minimal `network.switch` stub so the
  connection resolves.
- **Truthful, partial-tolerant collection:** typed `imdata` envelope
  decoding, pagination that advances on source-object count (a malformed
  object can no longer truncate a page), and a criticality-based
  discovery plan (fabric-identity and tenant-model failures abort;
  enrichment failures degrade to a partial document). Every controller
  resource carries a `coverage` extension, and
  `metadata.scope.description` carries a one-line prose summary of what
  was and was not represented.
- **Hardened transport and credential safety:** per-request and overall
  timeouts, SIGINT/SIGTERM cancellation, bounded response bodies,
  classified retry, JSON-built login/logout bodies, `aaaLogout` on exit,
  and an `--insecure` warning. The inline `-p`/`--password` flag is gone
  (`--secrets-file` plus env var plus prompt); `--detail` becomes
  `--purpose documentation|audit` following OSIRIS JSON specification.
- **`--purpose audit`** adds `fvCEp`/`fvIp` endpoints with joined
  `ip_addresses`, endpoint-to-port wiring, and `fvRsPathAtt` EPG path
  attachments as group members. `--help` is single-sourced from the real
  flag set.

**Breaking** to every already-emitted APIC resource `id`, to
`provider.name`/`metadata.scope.providers`, and to the `type` of fabric
nodes, the APIC controller, subnets and endpoints. `--include-raw-body`
is accepted but inert until a later release.

See the [Cisco APIC 0.2.0 entry](osiris/network/cisco/apic/CHANGELOG.md#020---2026-09-01)
for the full list of changes and known limitations.

---

## [0.7.0] - 2026-08-29

First shipped release of the Cisco Catalyst SD-WAN Manager (vManage)
OSIRIS JSON producer (behavior version 0.1.0); the Cisco NX-OS
producer's first behavior-version bump since its initial release a
resource-model, identity, transport and CLI overhaul (0.2.0); and
Microsoft Azure schema-conformance fixes (0.5.2). The shared
`osiris/network/cisco/run` orchestrator is retired (CLI-only change for
Cisco APIC and IOS-XE, no emitted-document change).

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.5.2](osiris/hyperscalers/azure/CHANGELOG.md#052---2026-08-26) |
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (CLI restructure only, no osiris document output change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (CLI restructure only, no osiris document output change) |
| Cisco NX-OS OSIRIS JSON producer | [0.2.0](osiris/network/cisco/nxos/CHANGELOG.md#020---2026-08-29) |
| Cisco vManage OSIRIS JSON producer | [0.1.0](osiris/network/cisco/vmanage/CHANGELOG.md#010---2026-08-09) (initial release) |
| HPE Aruba Networking Central OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Microsoft Azure 0.5.2)
- **Removed the invalid `provider.namespace` field** emitted on every
  resource it was set to the raw ARM namespace (e.g.
  `"Microsoft.Compute"`), which never matched the `osiris.*` pattern the
  schema requires there and failed `validate --profile strict`; per spec
  4.3.5 that field is reserved for `provider.name = "custom"`. The ARM
  namespace is still available as the prefix of `provider.type`.
- **`osiris.azure.*` resource types reclassified** to their
  standard OSIRIS JSON type, per an audit against chapter 7 and Appendix
  C. **Breaking** to the emitted `type` field on those resources;
  resource IDs are unaffected (built from the ARM ID, not the type
  string).

### Highlights (Cisco NX-OS 0.2.0)
- **Core taxonomy instead of custom types:** the switch is
  `network.switch` (not `osiris.cisco.switch.leaf`/`.spine`), physical
  ports are `network.switch.port`, port-channels/loopbacks/SVIs are
  `network.interface`, and VLANs are `network.vlan` resources with
  `network.l2` port-membership connections (previously `topology.groups`
  entries).
- **Stable, spec-form identity:** resource IDs are
  `cisco.nxos::<chassis-serial>[/<sub-resource>]`
  (OSIRIS-JSON-v1.0 2.1.2 namespaced-native-ID), derived from the
  device's own serial, so renaming a target in inventory no longer
  changes any ID. `provider.name` and `metadata.scope.providers` become
  `cisco.nxos`.
- **`--purpose documentation|audit`** replaces the initial `--detail`
  flag, matching every other producer. `audit` adds BGP/OSPF neighbor
  sessions, an `osiris.cisco.aaa` posture resource, and
  chassis/PSU/fan/transceiver detail; `--include-raw-body` (audit-only)
  attaches each command's raw response after a secret-redaction pass.
- **Truthful, isolated collection:** typed NX-API decoding, per-command
  failure isolation (one failed command no longer erases unrelated
  domains), a `coverage` extension recording every command's
  attempted/succeeded/failed status, hardened transport (timeouts,
  bounded bodies, classified retries), and no inline `-p`/`--password`.
- **More topology:** merged LLDP + CDP neighbor discovery, switch
  `contains` connections to its own ports, interface IP / native-VLAN /
  trunk-VLAN properties, and a single-sourced `--help`.

**Breaking** to every already-emitted NX-OS resource ID, several
resource types, `provider.name`, and the `--detail` flag. Field names
for `show vpc brief` / `show vpc peer-keepalive` remain unverified
against a real switch.

### Highlights (Cisco vManage 0.1.0)
- **Full WAN edge site topology:** devices (controllers and WAN edges),
  interfaces, SD-WAN tunnels, OMP control-plane peering, and a
  `physical.room` group per site with geo-coordinates.
- **One document per site:** a single controller login fans out into one
  OSIRIS JSON document per WAN edge site, grouped by device site-id.
- **No inline password:** there is deliberately no `-p`/`--password`
  flag. Host/username/password each fall back through flag, then
  `--secrets-file`, then an interactive prompt a bare
  `osirisjson-producer cisco vmanage` with no flags works end to end.
- **`--include-raw-body`:** opt-in lossless fallback for `--purpose
  audit` runs. Each collected endpoint's raw response body is attached
  to the owning device resource, so any field not yet promoted to a
  typed property is immediately accessible without extra API calls.
- **Single-sourced `--help`:** the flag table shown by `--help` and the
  one shown as a parse-error fallback are generated from the same flag
  registration, so they can never drift apart.

### Cisco APIC / IOS-XE (CLI only, `generatorVersion` stays 0.1.0)
The shared `osiris/network/cisco/run` orchestrator
(`ParseFlags`/`RunConfig`/`RunBatch`/`ProducerFactory`) is retired;
`apic` and `iosxe` each own their `flags.go`/`config.go`/`dispatch.go`
like `nxos`/`vmanage`. `-p`/`--password` is removed in favour of
`--secrets-file` + env var + prompt; `--detail` becomes
`--purpose documentation|audit`; `template --generate` moves under the
subcommand. **No change to emitted documents.**

See the [Cisco vManage 0.1.0 entry](osiris/network/cisco/vmanage/CHANGELOG.md#010---2026-08-09),
the [Cisco NX-OS 0.2.0 entry](osiris/network/cisco/nxos/CHANGELOG.md#020---2026-08-29),
and the [Microsoft Azure 0.5.2 entry](osiris/hyperscalers/azure/CHANGELOG.md#052---2026-08-26)
for the full list of changes and known limitations.

---

## [0.6.4] - 2026-07-23

HPE Aruba Networking Central OSIRIS JSON producer.

| Producer | Behavior version |
|----------|------------------|
| HPE Aruba Networking Central OSIRIS JSON producer | [0.1.0](osiris/network/hpe/arubacentral/CHANGELOG.md#010---2026-07-23) (initial release) |
| Amazon Web Services OSIRIS JSON producer | 0.1.1 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.5.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (HPE Aruba Networking Central 0.1.0)
- **Full site topology:** switches, access points, gateways and their
  interfaces/ports, VLANs, stacks, VSX, WLANs, radios, BSSIDs,
  IAP swarms, unified wired/wireless clients, sites, device
  groups, and device-to-device neighbor adjacency (LLDP/CDP-like).
- **Two credential types:** classic API Gateway OAuth2 and self-service.
- **`--all` flag:** auto-discovers and exports every accessible site
  non-interactively, ideal for automated cron/CI use.
- **Multi-site output:** a run spanning two or more sites (`--all`, a
  `--site` list, or a numeric multi-pick) writes one OSIRIS JSON
  document per site; `-o`/`--output` becomes an organized
  output directory in that case.

See the [HPE Aruba Networking Central 0.1.0 entry](osiris/network/hpe/arubacentral/CHANGELOG.md#010---2026-07-23)
for the full list of resources, properties, fixes and known limitations.

---

## [0.6.3] - 2026-06-24

AWS SSO auto-refresh fix for single and interactive modes.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | [0.1.1](osiris/hyperscalers/aws/CHANGELOG.md#011---2026-06-24) |
| Microsoft Azure OSIRIS JSON producer | 0.5.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Fixed
- **AWS**: single and interactive modes now run the same preflight SSO
  credential check that batch mode runs. When the session is expired,
  the producer automatically triggers `aws sso login` instead of failing
  with a manual re-authentication error.

---

## [0.6.2] - 2026-06-23

Homebrew packaging fix. No producer behavior changes.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.0 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.5.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Fixed
- **Release**: place Homebrew formula in `Formula/` subdirectory to
  satisfy Homebrew 4.x tap trust requirement.

---

## [0.6.1] - 2026-06-22

Security hardening. No producer behavior changes.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | 0.1.0 (no change) |
| Microsoft Azure OSIRIS JSON producer | 0.5.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Fixed
- **AWS**: resolve `aws` CLI path via `exec.LookPath` in
  `initiateSSOLogin`. Fixes
  [CWE-426](https://cwe.mitre.org/data/definitions/426).
- **AWS**: resolve browser launcher (`xdg-open`, `open`, `rundll32`) via
  `exec.LookPath` in `openBrowser`. Fixes
  [CWE-426](https://cwe.mitre.org/data/definitions/426).
- **CI**: pin all GitHub Actions steps to full commit SHAs in
  `release.yml` and `sonarqube.yml`.

---

## [0.6.0] - 2026-06-22

Amazon Web Services OSIRIS JSON producer.

| Producer | Behavior version |
|----------|------------------|
| Amazon Web Services OSIRIS JSON producer | [0.1.0](osiris/hyperscalers/aws/CHANGELOG.md#010---2026-06-22) |
| Microsoft Azure OSIRIS JSON producer | 0.5.1 (no change) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (AWS 0.1.0)
- **Full account topology GA:** 50 distinct resource types across
  compute (EKS, ECS, EC2, Lambda, ASG), data (RDS, DynamoDB,
  ElastiCache, SQS, Kinesis, MSK, DocDB, Neptune, Redshift, OpenSearch,
  MemoryDB), storage (EBS, S3, EFS, FSx), security (KMS, SecretsManager,
  WAFv2, ECR), identity (IAM roles, OIDC/SAML providers), observability
  (CloudWatch, Backup), networking completeness (ELBv2 listeners,
  CloudFront, API Gateway, Direct Connect LAGs, VPC PrivateLink),
  serverless (Step Functions), and event-driven (SNS, EventBridge) on
  top of the full networking foundation.
- **Built-in secret scanner:** fail-closed pre-flight scan on every
  document; sensitive key names and credential value patterns detected
  and either redacted or blocked before any file is written.
- **`metadata.coverage` transparency block:** every file records
  `services_attempted`, `services_succeeded`, and `errors[]` so
  consumers can distinguish empty-because-nothing-there from
  empty-because-error.
- **OSIRIS JSON coreschema validation** successfully tested.
- **`--include-raw-body`:** opt-in lossless fallback for `--purpose
  audit` runs. Full SDK response structs attached under
  `extensions["osiris.aws.sdk"].body` as JSON strings. Any field not yet
  promoted to a typed `properties` entry (VPC DNS attributes, subnet
  map, EKS node group config, etc.) is immediately accessible without
  extra API calls.

---

## [0.5.1] - 2026-06-14

Azure VNet and route-table collection regression fix. No changes to
other producers in this release.

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.5.1](osiris/hyperscalers/azure/CHANGELOG.md#051---2026-06-14) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Azure 0.5.1)
- **Fix** VNet and route-table collection regression
- **`--include-raw-body`** opt-in flag: attaches full ARM response body
  under `extensions["osiris.azure.arm"].body` for `--purpose audit` runs

---

## [0.5.0] - 2026-06-07

Azure Hub and connectivity resource expansion. No changes to other
producers in this release.

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.5.0](osiris/hyperscalers/azure/CHANGELOG.md#050---2026-06-07) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Azure 0.5.0)
- **Azure Bastion** (`osiris.azure.bastion`), **Traffic Manager**
  (`osiris.azure.trafficmanager`), **DNS Private Resolver**
  (`osiris.azure.dns.resolver`), and **DNS Forwarding Ruleset**
  (`osiris.azure.dns.forwardingruleset`): 4 new resource types with full
  connection wiring.
- **Data-quality fixes:** NIC `private_ip` hoisted to `properties`; NSG
  `security_rules` moved from `extensions` to `properties`; ExpressRoute
  gains 3 previously missing fields.
- **Management Group hierarchy:** new `logical.managementgroup` groups
  with full ancestry chain (root-to-leaf); subscription group gains
  `extensions.osiris.azure.management_group_path` (JSON array,
  root-to-leaf display names).
- **MetricAlert collection restored:** criteria unmarshal bug fixed;
  `microsoft.insights/metricalerts` is now fully collected and emitted
  with per-condition `criteria[]` in properties.
- **Transform layer split:** `transform_networking.go` and (compute,
  web, storage, security, identity, observability, recovery, databases,
  containers, integration, groups) extracted from the monolithic
  `transform.go`, covering all 16 networking resource types and 15
  connection types. This refactor align the Microsoft Azure producer
  layout with the Microsoft Azure service-category taxonomy; compute,
  containers, storage, and other domain splits will follow. Residual
  `transform.go` is now few source lines of pure shared helpers. No
  behavior change; identical output for all resource and connection
  types.
- **Bug fixes promoted from [0.4.0]:** Application Gateway
  reclassification, subnet CIDR fallback, Managed Identity IDs in
  properties, VNet peering `allowVirtualNetworkAccess` flag.
- **Additions promoted from [0.4.0]:** VM field depth, Azure Monitor
  Metric Alerts (with criteria), Azure Monitor Action Groups.

---

## [0.4.0] - 2026-04-25

Azure resource and connection coverage expansion. No changes to other
producers in this release.

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.4.0](osiris/hyperscalers/azure/CHANGELOG.md#040---2026-04-25) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights (Azure 0.4.0)
- New resource types discovery: App Service Plan, Web App / Function
  App, ASG, Storage Account, Key Vault, Container Registry, Managed
  Identity, Disk, Snapshot, Recovery Services Vault, Backup Vault, SQL
  Server, SQL DB, PostgreSQL / MySQL Flexible Server, Cosmos DB, Redis,
  AKS cluster + node pool, Container App Environment + Container App,
  ACI Container Group, Service Bus / Event Hubs namespace, APIM, Front
  Door, App Insights, Log Analytics workspace.
- [OSIRIS JSON specification chapter 5.2.3 connection
  subtypes](https://github.com/osirisjson/osiris/blob/main/specification/v1.0/OSIRIS-JSON-v1.0.md#523-standard-connection-types-v10):
- `network.peering`, `network.vpn`, `network.bgp`, `dependency`,
  `dependency.storage`, `dependency.database`.
- Private Endpoint `private_link_service_id` / `group_id` /
  `custom_dns_configs`.
- Cross-subscription gateway-peer stub fix.
- Region slug canonicalization fix.

See the [Azure 0.4.0 entry](osiris/hyperscalers/azure/CHANGELOG.md#040---2026-04-25)
for the full list of resources, properties, edges and out-of-scope notes.

---

## [0.2.1] - 2026-04-06

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.2.1](osiris/hyperscalers/azure/CHANGELOG.md#021---2026-04-06) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco NX-OS OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights
- **Azure**: resolve `az` binary path via `exec.LookPath`. Fixes
  [CWE-426](https://cwe.mitre.org/data/definitions/426).

---

## [0.2.0] - 2026-04-06

Adds the Microsoft Azure producer and aligns Cisco resource taxonomy
with the [OSIRIS JSON
spec](https://github.com/osirisjson/osiris/blob/main/specification/v1.0/OSIRIS-JSON-v1.0.md).

| Producer | Behavior version |
|----------|------------------|
| Microsoft Azure OSIRIS JSON producer | [0.2.0](osiris/hyperscalers/azure/CHANGELOG.md#020---2026-04-06) (initial release) |
| Cisco APIC OSIRIS JSON producer | [0.1.0](osiris/network/cisco/apic/CHANGELOG.md#010---2026-03-21) (in-place changes; constant not bumped) |
| Cisco IOS-XE OSIRIS JSON producer | [0.1.0](osiris/network/cisco/iosxe/CHANGELOG.md#010---2026-03-21) (in-place changes; constant not bumped) |
| Cisco NX-OS OSIRIS JSON producer | [0.1.0](osiris/network/cisco/nxos/CHANGELOG.md#010---2026-03-21) (in-place changes; constant not bumped) |

### Highlights
- **Azure**: new producer - full subscription topology via the Azure
  CLI. See [Azure 0.2.0](osiris/hyperscalers/azure/CHANGELOG.md#020---2026-04-06).
- **Cisco**: resource type taxonomy aligned with the OSIRIS spec across
  APIC, NX-OS and IOS-XE; connection type `network.link` renamed to
  `physical.ethernet`; output filename convention changed to
  `cisco-<type>-<timestamp>-<hostname>.json`. See per-producer entries.
- **pkg/sdk**: `MarshalDocument` now uses `json.Encoder` with
  `SetEscapeHTML(false)` to emit literal `<` `>` instead of `\u003c`
  `\u003e`.
- **cmd/osirisjson-producer-azure**: standalone Azure producer binary.

---

## [0.1.1] - 2026-03-30

| Producer | Behavior version |
|----------|------------------|
| Cisco NX-OS OSIRIS JSON producer | [0.1.0](osiris/network/cisco/nxos/CHANGELOG.md#010---2026-03-21) (factory wiring fix; constant not bumped) |
| Cisco APIC OSIRIS JSON producer | 0.1.0 (no change) |
| Cisco IOS-XE OSIRIS JSON producer | 0.1.0 (no change) |

### Highlights
- **Cisco NX-OS**: wired the producer factory into the CLI dispatcher -
  was returning `not yet implemented` despite the full implementation
  being present since v0.1.0.

---

## [0.1.0] - 2026-03-21

First Cisco producer release and core CLI dispatcher.

| Producer | Behavior version |
|----------|------------------|
| Cisco APIC OSIRIS JSON producer | [0.1.0](osiris/network/cisco/apic/CHANGELOG.md#010---2026-03-21) (initial release) |
| Cisco IOS-XE OSIRIS JSON producer | [0.1.0](osiris/network/cisco/iosxe/CHANGELOG.md#010---2026-03-21) (initial release) |
| Cisco NX-OS OSIRIS JSON producer | [0.1.0](osiris/network/cisco/nxos/CHANGELOG.md#010---2026-03-21) (initial release) |

### Highlights
- **Cisco APIC**: full ACI fabric topology, fault extensions, tenant
  hierarchy.
- **Cisco IOS-XE**: NETCONF/YANG over SSH; device/interfaces/CDP/VRFs;
  BGP/OSPF in detailed mode.
- **Cisco NX-OS**: NX-API CLI; device/interfaces/VLANs/VRFs/vPC/LLDP.
- **Shared Cisco runtime**: CLI flags, batch CSV, TLS, interactive
  password prompt.
- **cmd/osirisjson-producer**: core CLI dispatcher with plugin
  architecture (discovers `osirisjson-producer-<vendor>` binaries on
  `$PATH`, like git/kubectl plugins).
- **cmd/osirisjson-producer-cisco**: standalone Cisco producer binary.

### Module-level changes
- `go.mod`: Go directive updated to 1.25.0.
- `go.mod`: added `golang.org/x/term` v0.40.0, `golang.org/x/crypto`
  v0.48.0.
- Refactored `cmd/osirisjson-producer` from monolithic dispatcher to
  plugin-based `$PATH` discovery (no vendor imports).
- Relocated Cisco packages from `producers/cisco/` to
  `osiris/network/cisco/` (category-based taxonomy).

---

## [0.0.1] - 2026-02-28

Initial SDK release. No producers shipped under this tag.

### Added
- **pkg/sdk**: Go producer SDK implementing
  [OSIRIS-ADG-PR-SDK-1.0](https://github.com/osirisjson/osiris-producers/blob/main/docs/guidelines/v1.0/OSIRIS-PRODUCER-SDK.md)
  - Core types: `Document`, `Metadata`, `Topology`, `Resource`,
    `Connection`, `Group`, `Provider` with JSON schema tags.
  - Constants: `SpecVersion` (`"1.0.0"`), `SchemaURI`.
  - Interfaces: `Producer`, `Context`, `ProducerConfig`, `NewContext`,
    `EnvOrDefault`.
  - Validating factories: `NewResource`, `NewProvider`,
    `NewCustomProvider`, `NewConnection`, `NewGroup`.
  - Identity helpers: `Hash16`, `HashN`, `EncodeComponent`,
    `DeriveHint`, `ConnectionCanonicalKey`, `BuildConnectionID`,
    `GroupCanonicalKey`, `GroupID`.
  - `IDRegistry` with two-phase collision resolution (Hash16 -> Hash24
    -> Hash32 -> `ErrIDCollision`).
  - `DocumentBuilder` with `Build()` enforcing: sorted arrays, duplicate
    ID detection, reference integrity, extension key validation, secret
    scanning per safe failure mode, redaction metadata.
  - Normalization: `NormalizeRFC3339UTC`, `NormalizeToken`,
    `NormalizeMAC`, `NormalizeIP`.
  - Security and redaction: `IsSensitiveKey`, `ScanValue`,
    `ScanProperties`, `ScanDocument` (key-name + value-pattern detection
    per [OSIRIS-ADG-PR-1.0 chapter 3](https://github.com/osirisjson/osiris/blob/main/docs/guidelines/v1.0/OSIRIS-PRODUCER-GUIDELINES.md#3-security-and-redaction-deep-dive)).
  - Schema validators: `ValidateResourceType`, `ValidateConnectionType`,
    `ValidateGroupType`, `ValidateProviderName`, `ValidateNamespace`,
    `ValidateStatus`, `ValidateDirection`.
  - `MarshalDocument`: deterministic JSON (2-space indent, trailing
    newline).
  - `SetStatus`, `SetDirection`: validated setters for enum fields.
- **pkg/testharness**: test utilities for producers.
- **scripts/validate-golden.sh**: CI script for validating golden files
  via `npm install @osirisjson/cli`.
- Go module initialized at `go.osirisjson.org/producers` (stdlib only,
  zero dependencies).
- 90 tests passing (85 sdk + 5 testharness).

### Changed
- Restructured repository: producers organized vendor-first under
  `osiris/` (was root category-based: hyperscalers/, networking/, etc.).
- Removed empty `common/` stubs (replaced by `pkg/sdk/`).
- Updated `.gitignore` for Go.

[Unreleased]: https://github.com/osirisjson/osiris-producers/compare/v0.16.1...HEAD
[0.16.1]: https://github.com/osirisjson/osiris-producers/compare/v0.16.0...v0.16.1
[0.16.0]: https://github.com/osirisjson/osiris-producers/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/osirisjson/osiris-producers/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/osirisjson/osiris-producers/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/osirisjson/osiris-producers/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/osirisjson/osiris-producers/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/osirisjson/osiris-producers/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/osirisjson/osiris-producers/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/osirisjson/osiris-producers/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/osirisjson/osiris-producers/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/osirisjson/osiris-producers/compare/v0.6.4...v0.7.0
[0.6.4]: https://github.com/osirisjson/osiris-producers/compare/v0.6.3...v0.6.4
[0.6.3]: https://github.com/osirisjson/osiris-producers/compare/v0.6.2...v0.6.3
[0.6.2]: https://github.com/osirisjson/osiris-producers/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/osirisjson/osiris-producers/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/osirisjson/osiris-producers/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/osirisjson/osiris-producers/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/osirisjson/osiris-producers/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/osirisjson/osiris-producers/compare/v0.2.1...v0.4.0
[0.2.1]: https://github.com/osirisjson/osiris-producers/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/osirisjson/osiris-producers/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/osirisjson/osiris-producers/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/osirisjson/osiris-producers/releases/tag/v0.1.0
