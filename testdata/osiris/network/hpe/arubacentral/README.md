# OSIRIS JSON HPE Aruba Networking Central producer fixtures

Synthetic New Central API response bodies and the OSIRIS JSON documents
the HPE Aruba Networking Central producer
(`osiris/network/hpe/arubacentral`) is expected to emit from them.
`TestGoldenScenarios` in `golden_test.go` serves these bodies through an
in-memory transport (no listener, no network), collects every site of a
scenario with a fixed clock and compares each site document byte for
byte with `purpose/<site>/golden_<purpose>.json`. The same scenario
replayed with every list in reverse order must produce identical bytes
(raw export excepted: raw items keep the response order). The contract
tests in `golden_test.go`, `contract_test.go` and `export_test.go`
assert the graph semantics independently of the golden bytes.

Every value follows the repository test data rules (see the
[testdata README](../../../../README.md)): serials start with `TST`,
device names with `LAB-`, `TEST-` or `FAKE-`, sites are `MXP`,
`BRANCH-00`, `OFFICE-00` and `FACTORY-00`, addresses come from the
documentation ranges and credentials are placeholders.

## Layout

```text
<scenario>/
  api/<path>.json               # 200 response body of GET <path>
  api/<path>.<code>             # empty file: GET <path> answers HTTP <code>
  purpose/<site>/
    golden_documentation.json   # expected default document
    golden_audit.json           # expected document with --purpose audit flag
    golden_audit_raw.json       # expected document with --purpose audit --include-raw-body flag
```

`<path>` is the full API path, for example
`api/network-monitoring/v1/switches/TST0000001/interfaces.json`. A path
without a fixture answers 404. Query parameters are ignored: every list
fixture is a single complete page (pagination is covered by
`transport_test.go`).

## Scenarios

| Scenario | Sites | Covers |
|---|---|---|
| `lab_campus` | `MXP`, `BRANCH-00`, `OFFICE-00` | Three-member stack (conductor answers for every member, a reused port label on two members, an offline standby with a hardware fault); a VSX pair with two parallel links reported from both ends; a switch neighbor that is a managed AP listed later, an unmanaged neighbor, a self report and a stack row; VLAN port and LAG ranges, `Unassigned`; AP tunnels to the managed gateway (MAC match) and two to one address; gateway uplinks matching and not matching a port; radios and BSSIDs of another site, a radio without number and an invalid BSSID; WLAN native IDs shared with per-AP rows, a WLAN broadcast only in another site and one never broadcast; swarms and device groups with and without a site member; site health by `scopeId`, by `id`, and a foreign record with the same name; clients with and without a valid MAC; config-health unavailable (404) for every device; an empty site |
| `partial_permissions` | `FACTORY-00` | Gateway and client listings denied (403), switch hardware failing (500): a partial site document |
