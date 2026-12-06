# OSIRIS JSON Microsoft Azure producer fixtures

Synthetic Azure Resource Manager (ARM) responses and the OSIRIS JSON
documents the Microsoft Azure producer (`osiris/hyperscalers/azure`) is
expected to emit from them. `TestGolden` in `golden_test.go` serves
every ARM, Resource Graph and Microsoft Graph request the producer
sends from these files over a local HTTPS test server (no Azure access,
no network), runs the full collection and transform pipeline with a
fixed clock and compares the emitted document byte for byte with
`purpose/golden_<purpose>.json`. It also runs each subscription twice
to assert identical output and checks that no credential planted in
the inputs is emitted.

## Layout

The OSIRIS JSON producer emits one document per subscription, so a
scenario has one subdirectory per subscription, each exported and
compared on its own:

```text
<scenario>/<subscription>/
  requests.json                 # maps requests to arm/ files
  arm/<name>.json               # response body as returned by ARM
  purpose/
    golden_documentation.json   # expected document at --purpose documentation
    golden_audit.json           # expected document at --purpose audit,
                                  with --include-raw-body
```

`requests.json` names the exported subscription (`subscription`,
`subscription_name`) and lists the requests that have a response file:
`method`, `path` (compared without case), `query` (the query members
other than `api-version`, for example a `$filter`), `api_version` (the
version the request must carry) and, for a Resource Graph query,
`body_contains` (a fragment of the query). The first matching entry
wins. Any other request answers an empty result (an empty `value` list,
an empty Resource Graph page).

Every response follows the ARM REST API wire shape: list operations
return `{"value": [...]}`, resource members sit under `properties`, and
the generic resource list returns items without `properties` (filled
from one Resource Graph query). Some references spell an ARM ID with a
different case than the resource itself (resource group segment, whole
ID lower case), as Azure does.

## hub-spoke scenario

A hub-and-spoke landing zone: two subscriptions in one tenant
(`LAB-TENANT`), each exported as its own document, `westeurope`, three
resource groups each. Both subscriptions answer the same tenant-wide
inputs (management group entities, the subscription list, the ARM
tenants API), so each document names the other subscription without
reading it.

`hub/` (`LAB-HUB-SUB`, management group `LAB-MG-PLATFORM`):

- a VNet (`192.0.2.0/24`) with NVA, management, private endpoint, DNS
  resolver inbound (delegated), VMSS, `RouteServerSubnet` and
  `GatewaySubnet` subnets, peered to the spoke VNet with gateway
  transit;
- two NVA VMs (OS disks, NICs with IP forwarding, one with a public IP
  and a NIC-level NSG) behind an internal load balancer whose HA ports
  frontend `192.0.2.10` is the next hop of the management route table;
- a VMSS behind a public load balancer (public IP from a public IP
  prefix), with an NSG and an autoscale setting;
- a Route Server (branch-to-branch enabled, public IP) with three BGP
  peers: both NVA NICs (resolved) and an address no NIC holds
  (unresolved);
- an ExpressRoute gateway, circuit and connection;
- a DNS private resolver and forwarding ruleset;
- monitoring: two Log Analytics workspaces, a data collection rule and
  endpoint, diagnostic settings (VNet, NSG, load balancer, public IP,
  Key Vault, Service Bus, Recovery Services vault, workspace), an NSG
  flow log to the storage account, an action group and metric alerts on
  the load balancer, Route Server, storage account and vault;
- a Key Vault, a storage account, an Automation account reached through
  a private endpoint, a Recovery Services vault protecting one NVA, a
  Service Bus namespace, a Stream Analytics job, a Logic App and an API
  connection.

`spoke/` (`LAB-SPOKE-SUB`, management group `LAB-MG-LANDINGZONES`):

- a VNet (`198.51.100.0/24`) with application, private endpoint, App
  Service integration (delegated), data and SQL managed instance
  (delegated) subnets, peered to the hub VNet using the remote gateway;
- a route table whose routes point at the hub load balancer frontend
  `192.0.2.10`, which is not in the spoke document and stays a next-hop
  IP;
- a VM in an application security group, protected by a Recovery
  Services vault, and a SQL Server VM with its SQL virtual machine
  resource;
- an App Service plan with autoscale and a VNet-integrated web app;
- private endpoints to the web app, a Key Vault, a storage account and
  a container registry;
- a SQL managed instance with one database;
- a user-assigned managed identity, a Data Factory, a Log Analytics
  workspace, a Logic App and an API connection;
- an action group and metric alerts on the web app, the managed
  instance, the storage account and the Key Vault.

Each document carries the other side only as references: a
`network.vpc` stub for the peered VNet with the ARM ID, owning
subscription and tenant of the real VNet, and a `reference_only`
catalog entry for the other subscription. Correlating the two documents
is a consumer task; `TestGoldenHubSpokeIdentityContract` only asserts
that each document, produced alone, carries identifiers that match the
other one (stub and resource IDs, the peering connection ID, the root
management group ID) and that no edge crosses the document boundary.

Synthetic additions not present in the reference export, kept for the
checks they enable:

- the ExpressRoute gateway, circuit and connection (gateway <-> circuit
  edge, connection endpoints, circuit service key never emitted);
- planted credentials that must be redacted: a SAS callback URL on the
  hub action group's Logic App receiver, an Application Insights
  connection string in a hub storage account tag, an API connection
  access key and the ExpressRoute service key;
- the subscription catalog cases in the hub: a Key Vault firewall
  subnet in a second tenant's subscription (named by
  the subscription list, its tenant by the ARM tenants API) and a
  storage firewall subnet in a subscription no source names.

The scenario deliberately omit VPN gateways, Azure Firewall, Application
Gateway, AKS, containers, databases other than the SQL managed
instance, and the audit-only per-resource calls other than diagnostic
settings (locks, role assignments, VM extensions, effective routes),
which answer empty.
