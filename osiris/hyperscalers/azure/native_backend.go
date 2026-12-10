// native_backend.go - Azure Resource Manager acquisition backend of the
// OSIRIS JSON Microsoft Azure producer.
//
// The collectors in client.go describe each read as an Azure CLI
// command line ("network nic list", "keyvault show --name ...") and
// decode the JSON shape the Azure CLI printed for it. The backend
// answers each of those reads with the Azure Resource Manager request
// the Azure CLI sends ([nativeOps]: path and api-version measured with
// az --debug) and converts the ARM reply into that shape, so the
// collectors and transforms are unchanged from the Azure CLI releases
// while no Azure CLI is required or called. A read no native operation
// answers is an error.
//
// The authentication method comes from --auth (default
// OSIRIS_AZURE_AUTH, see native_auth.go). One credential is created per
// process and shared by every subscription of a batch run.

package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
)

// envAuth names the environment variable holding the default
// authentication method of --auth.
const envAuth = "OSIRIS_AZURE_AUTH"

// authMethod is the authentication method of the run (see
// [setAuthMethod]), "" for the default browser sign-in.
var authMethod string

// setAuthMethod selects the authentication method of the run, before
// the first Azure request. An empty method keeps the default.
func setAuthMethod(method string) error {
	m := strings.ToLower(strings.TrimSpace(method))
	if m != "" && !slices.Contains(authMethods, m) {
		return fmt.Errorf("unknown authentication method %q (one of: %s)", method, strings.Join(authMethods, ", "))
	}
	authMethod = m
	return nil
}

// API versions of the migrated network slice. Each top-level list uses
// the api-version the Azure CLI sends for the same command, so a
// paired comparison isolates the change of transport; a version change
// is a separate, reviewed step. The child lists (subnets, peerings,
// BGP connections, DNS links) have not been measured against the CLI
// yet and keep the version validated in the first paired run.
const (
	childNetworkAPIVersion = "2024-05-01"
	childPrivateDNSVersion = "2024-06-01"
)

// nativeOp maps one az command to a native ARM list operation.
type nativeOp struct {
	// words is the az command without flags, e.g. "network nic list".
	words string
	// flags are the flags the az command must carry, no more, no less.
	flags []string
	// path returns the ARM collection path for the subscription and
	// the flag values (already path-escaped).
	path       func(sub string, f map[string]string) string
	apiVersion string
	// keep, when set, selects the items the az command returns.
	keep func(obj map[string]any) bool
	// unshaped marks commands whose az output is the ARM object as
	// returned, "properties" included (no [azShape]).
	unshaped bool
	// further lists the az command reads, in order, after path, their
	// items follow the items of the first list.
	also []nativeList
	// renames are the members the az command prints under its own
	// name (see [keyRename]).
	renames []keyRename
	// nested marks commands from Azure CLI extensions that print the
	// ARM object with "properties" nested and only add the top-level
	// "resourceGroup".
	nested bool
	// nullProperties marks commands whose az output prints
	// "properties": null for an item ARM returns without "properties".
	nullProperties bool
	// prepare, when set, edits a copy of each item
	// before the az shaping, for members the az command prints
	// differently from ARM.
	// The wire body keeps the item as ARM returns it.
	prepare func(obj map[string]any)
	// single marks show commands: path names one resource and the az
	// command prints that object, not an array.
	single bool
	// idFlag names the flag carrying the ARM ID of a resource in the
	// subscription, passed to path as given (see [armIDInSubscription]).
	idFlag string
	// idType, when set, is the resource type the idFlag ID must name,
	// e.g. "Microsoft.Network/dnsResolvers".
	idType string
}

// storageAccountRenames are the Microsoft.Storage/storageAccounts
// members az storage account list prints under other names.
var storageAccountRenames = []keyRename{
	{"", "supportsHttpsTrafficOnly", "enableHttpsTrafficOnly"},
	{"", "isNfsV3Enabled", "enableNfsV3"},
	{"", "networkAcls", "networkRuleSet"},
	{"networkRuleSet.ipRules", "value", "ipAddressOrRange"},
	{"networkRuleSet.virtualNetworkRules", "id", "virtualNetworkResourceId"},
}

// nativeList is one more ARM list an az command reads.
type nativeList struct {
	path       func(sub string, f map[string]string) string
	apiVersion string
}

// providerList returns the subscription-level list of a resource type,
// e.g. providerList("Microsoft.Compute", "virtualMachines").
func providerList(namespace, collection string) func(string, map[string]string) string {
	return subscriptionPath("/providers/" + namespace + "/" + collection)
}

// subscriptionPath returns a subscription-level collection path; rel
// starts after /subscriptions/{id}.
func subscriptionPath(rel string) func(string, map[string]string) string {
	return func(sub string, _ map[string]string) string {
		return "/subscriptions/" + sub + rel
	}
}

func subPath(collection string) func(string, map[string]string) string {
	return func(sub string, _ map[string]string) string {
		return "/subscriptions/" + sub + "/providers/Microsoft.Network/" + collection
	}
}

func rgPath(collection string) func(string, map[string]string) string {
	return func(sub string, f map[string]string) string {
		return "/subscriptions/" + sub + "/resourceGroups/" + f["--resource-group"] + "/providers/Microsoft.Network/" + collection
	}
}

func childPath(parentFlag, parent, child string) func(string, map[string]string) string {
	return func(sub string, f map[string]string) string {
		return "/subscriptions/" + sub + "/resourceGroups/" + f["--resource-group"] +
			"/providers/Microsoft.Network/" + parent + "/" + f[parentFlag] + "/" + child
	}
}

// providerChildPath returns the path of the child collection child of
// the parent resource named by parentFlag, under provider and parent
// type parentType in the resource group of --resource-group.
func providerChildPath(provider, parentType, parentFlag, child string) func(string, map[string]string) string {
	return func(sub string, f map[string]string) string {
		return "/subscriptions/" + sub + "/resourceGroups/" + f["--resource-group"] +
			"/providers/" + provider + "/" + parentType + "/" + f[parentFlag] + "/" + child
	}
}

// providerResource returns the path of the resource named by the
// --name flag in the --resource-group flag group.
func providerResource(provider, resourceType string) func(string, map[string]string) string {
	return func(sub string, f map[string]string) string {
		return "/subscriptions/" + sub + "/resourceGroups/" + f["--resource-group"] +
			"/providers/" + provider + "/" + resourceType + "/" + f["--name"]
	}
}

// idPath returns the ARM ID carried by flag, followed by suffix.
func idPath(flag, suffix string) func(string, map[string]string) string {
	return func(_ string, f map[string]string) string {
		return f[flag] + suffix
	}
}

// armIDInSubscription returns id with each segment path-escaped when
// it is the ARM ID of a resource in subscription sub
// (/subscriptions/{sub}/resourceGroups/{g}/providers/{ns}/{type}/{name}
// followed by child type and name pairs) and, when resourceType is
// set, names a resource of that type. Other IDs are left to the az CLI.
func armIDInSubscription(id, sub, resourceType string) (string, bool) {
	if !strings.HasPrefix(id, "/") {
		return "", false
	}
	seg := strings.Split(id[1:], "/")
	if len(seg) < 8 || len(seg)%2 != 0 || !strings.EqualFold(seg[0], "subscriptions") || !strings.EqualFold(seg[1], sub) ||
		!strings.EqualFold(seg[2], "resourceGroups") || !strings.EqualFold(seg[4], "providers") {
		return "", false
	}
	for _, s := range seg {
		if s == "" || s == "." || s == ".." {
			return "", false
		}
	}
	if resourceType != "" && (len(seg) != 8 || !strings.EqualFold(seg[5]+"/"+seg[6], resourceType)) {
		return "", false
	}
	for i := range seg {
		seg[i] = url.PathEscape(seg[i])
	}
	return "/" + strings.Join(seg, "/"), true
}

// renameInnerType moves "properties.type" to
// "properties.typePropertiesType", the name the Azure CLI prints it
// under because the resource type already takes "type".
func renameInnerType(obj map[string]any) {
	if props, ok := obj["properties"].(map[string]any); ok {
		if v, has := props["type"]; has {
			delete(props, "type")
			props["typePropertiesType"] = v
		}
	}
}

// slotShortName keeps the slot part of a "app/slot" name, as the Azure
// CLI prints deployment slots.
func slotShortName(obj map[string]any) {
	if n, ok := obj["name"].(string); ok {
		obj["name"] = n[strings.LastIndex(n, "/")+1:]
	}
}

// API versions of the subscription context lists, as the Azure CLI
// sends them for az group list and az lock list (measured with
// az --debug).
const (
	resourceGroupsAPIVersion = "2024-11-01"
	locksAPIVersion          = "2016-09-01"
)

// nativeOps are the migrated az commands. Each uses the request the
// Azure CLI sends for the same command: path and api-version, preview
// versions included, as measured with az --debug.
var nativeOps = []nativeOp{
	// Compute, storage and identity.
	{words: "vm list", path: providerList("Microsoft.Compute", "virtualMachines"), apiVersion: "2026-04-01"},
	{words: "vmss list", path: providerList("Microsoft.Compute", "virtualMachineScaleSets"), apiVersion: "2024-11-01"},
	{words: "vm availability-set list", path: providerList("Microsoft.Compute", "availabilitySets"), apiVersion: "2025-04-01"},
	{words: "snapshot list", path: providerList("Microsoft.Compute", "snapshots"), apiVersion: "2025-01-02"},
	{words: "storage account list", path: providerList("Microsoft.Storage", "storageAccounts"), apiVersion: "2025-08-01", renames: storageAccountRenames},
	{
		// az keyvault list reads vaults through the generic resource
		// list (no properties) and then the managed HSMs.
		words: "keyvault list", apiVersion: "2015-11-01",
		path: subscriptionPath("/resources?$filter=resourceType%20eq%20%27Microsoft.KeyVault%2Fvaults%27"),
		also: []nativeList{{path: providerList("Microsoft.KeyVault", "managedHSMs"), apiVersion: "2026-02-01"}},
	},
	{
		words: "acr list", path: providerList("Microsoft.ContainerRegistry", "registries"), apiVersion: "2026-03-01-preview",
		renames: []keyRename{{"networkRuleSet.ipRules", "value", "ipAddressOrRange"}},
	},
	{words: "identity list", path: providerList("Microsoft.ManagedIdentity", "userAssignedIdentities"), apiVersion: "2025-05-31-preview"},
	// Databases and containers.
	{words: "sql server list", path: providerList("Microsoft.Sql", "servers"), apiVersion: "2024-11-01-preview"},
	{words: "sql mi list", path: providerList("Microsoft.Sql", "managedInstances"), apiVersion: "2024-11-01-preview"},
	{words: "sql vm list", path: providerList("Microsoft.SqlVirtualMachine", "sqlVirtualMachines"), apiVersion: "2022-08-01-preview"},
	{words: "postgres flexible-server list", path: providerList("Microsoft.DBforPostgreSQL", "flexibleServers"), apiVersion: "2026-04-01-preview"},
	{words: "mysql flexible-server list", path: providerList("Microsoft.DBforMySQL", "flexibleServers"), apiVersion: "2025-06-01-preview"},
	{words: "cosmosdb list", path: providerList("Microsoft.DocumentDB", "databaseAccounts"), apiVersion: "2026-03-15"},
	{words: "redis list", path: providerList("Microsoft.Cache", "redis"), apiVersion: "2024-11-01"},
	{words: "aks list", path: providerList("Microsoft.ContainerService", "managedClusters"), apiVersion: "2026-05-01"},
	{words: "containerapp env list", path: providerList("Microsoft.App", "managedEnvironments"), apiVersion: "2025-07-01", nested: true},
	{words: "containerapp list", path: providerList("Microsoft.App", "containerApps"), apiVersion: "2025-07-01", nested: true},
	{words: "container list", path: providerList("Microsoft.ContainerInstance", "containerGroups"), apiVersion: "2024-05-01-preview"},
	// Web, integration, edge and monitoring.
	{
		// az webapp list drops function apps and sites without a kind,
		// and prints serverFarmId as appServicePlanId.
		words: "webapp list", path: providerList("Microsoft.Web", "sites"), apiVersion: "2025-05-01",
		keep: func(o map[string]any) bool {
			k, ok := o["kind"].(string)
			return ok && !strings.Contains(strings.ToLower(k), "function")
		},
		renames: []keyRename{{"", "serverFarmId", "appServicePlanId"}},
	},
	{words: "appservice plan list", path: subscriptionPath("/providers/Microsoft.Web/serverfarms?detailed=true"), apiVersion: "2025-05-01"},
	{words: "logic workflow list", path: providerList("Microsoft.Logic", "workflows"), apiVersion: "2019-05-01"},
	{words: "apim list", path: providerList("Microsoft.ApiManagement", "service"), apiVersion: "2022-08-01"},
	{words: "servicebus namespace list", path: providerList("Microsoft.ServiceBus", "namespaces"), apiVersion: "2026-01-01"},
	{words: "eventhubs namespace list", path: providerList("Microsoft.EventHub", "namespaces"), apiVersion: "2026-01-01"},
	{words: "afd profile list", path: providerList("Microsoft.Cdn", "profiles"), apiVersion: "2026-09-01-preview"},
	{words: "network application-gateway list", path: subPath("applicationGateways"), apiVersion: "2025-01-01"},
	{words: "network firewall list", path: subPath("azureFirewalls"), apiVersion: "2025-09-01"},
	{words: "network bastion list", path: subPath("bastionHosts"), apiVersion: "2024-01-01"},
	{words: "network dns zone list", path: subPath("dnsZones"), apiVersion: "2023-07-01-preview"},
	{words: "network traffic-manager profile list", path: subPath("trafficmanagerprofiles"), apiVersion: "2024-04-01-preview"},
	{words: "monitor log-analytics workspace list", path: providerList("Microsoft.OperationalInsights", "workspaces"), apiVersion: "2025-02-01"},
	{words: "monitor metrics alert list", path: providerList("Microsoft.Insights", "metricAlerts"), apiVersion: "2018-03-01"},
	{words: "monitor action-group list", path: providerList("Microsoft.Insights", "actionGroups"), apiVersion: "2024-10-01-preview"},
	{words: "monitor data-collection rule list", path: providerList("Microsoft.Insights", "dataCollectionRules"), apiVersion: "2023-03-11"},
	{words: "monitor data-collection endpoint list", path: providerList("Microsoft.Insights", "dataCollectionEndpoints"), apiVersion: "2023-03-11"},
	{words: "backup vault list", path: providerList("Microsoft.RecoveryServices", "vaults"), apiVersion: "2026-05-01"},
	{words: "dataprotection backup-vault list", path: providerList("Microsoft.DataProtection", "backupVaults"), apiVersion: "2026-06-01"},
	{words: "automation account list", path: providerList("Microsoft.Automation", "automationAccounts"), apiVersion: "2021-06-22"},
	{
		// az resource list --resource-type reads the generic resource
		// list, which carries no properties, and prints them as null.
		words: "resource list", flags: []string{"--resource-type"}, apiVersion: "2024-11-01", nullProperties: true,
		path: func(sub string, f map[string]string) string {
			return "/subscriptions/" + sub + "/resources?$filter=resourceType%20eq%20%27" + f["--resource-type"] +
				"%27&$expand=createdTime%2CchangedTime%2CprovisioningState"
		},
	},
	{words: "group list", path: subscriptionPath("/resourcegroups"), apiVersion: resourceGroupsAPIVersion, unshaped: true},
	{words: "lock list", path: subscriptionPath("/providers/Microsoft.Authorization/locks"), apiVersion: locksAPIVersion},
	{words: "network nic list", path: subPath("networkInterfaces"), apiVersion: "2023-11-01"},
	{words: "network nsg list", path: subPath("networkSecurityGroups"), apiVersion: "2022-01-01"},
	{words: "network asg list", path: subPath("applicationSecurityGroups"), apiVersion: "2021-08-01"},
	{words: "network public-ip list", path: subPath("publicIPAddresses"), apiVersion: "2025-07-01"},
	{words: "network public-ip prefix list", path: subPath("publicIPPrefixes"), apiVersion: "2024-07-01"},
	{words: "network lb list", path: subPath("loadBalancers"), apiVersion: "2025-07-01"},
	{words: "network private-endpoint list", path: subPath("privateEndpoints"), apiVersion: "2025-05-01"},
	{words: "network nat gateway list", path: subPath("natGateways"), apiVersion: "2025-07-01"},
	{words: "network express-route list", path: subPath("expressRouteCircuits"), apiVersion: "2022-01-01"},
	{words: "network private-dns zone list", path: subPath("privateDnsZones"), apiVersion: "2018-09-01"},
	{
		words: "network routeserver list", path: subPath("virtualHubs"), apiVersion: "2022-01-01",
		keep: func(o map[string]any) bool {
			k, _ := o["kind"].(string)
			return strings.EqualFold(k, "RouteServer")
		},
	},
	{words: "network vnet list", flags: []string{"--resource-group"}, path: rgPath("virtualNetworks"), apiVersion: "2025-07-01"},
	{words: "network route-table list", flags: []string{"--resource-group"}, path: rgPath("routeTables"), apiVersion: "2025-07-01"},
	{words: "network vnet-gateway list", flags: []string{"--resource-group"}, path: rgPath("virtualNetworkGateways"), apiVersion: "2025-01-01"},
	{words: "network vpn-connection list", flags: []string{"--resource-group"}, path: rgPath("connections"), apiVersion: "2025-01-01"},
	{
		words: "network vnet subnet list", flags: []string{"--resource-group", "--vnet-name"},
		path: childPath("--vnet-name", "virtualNetworks", "subnets"), apiVersion: childNetworkAPIVersion,
	},
	{
		words: "network vnet peering list", flags: []string{"--resource-group", "--vnet-name"},
		path: childPath("--vnet-name", "virtualNetworks", "virtualNetworkPeerings"), apiVersion: childNetworkAPIVersion,
	},
	{
		words: "network express-route peering list", flags: []string{"--circuit-name", "--resource-group"},
		path: childPath("--circuit-name", "expressRouteCircuits", "peerings"), apiVersion: childNetworkAPIVersion,
	},
	{
		words: "network routeserver peering list", flags: []string{"--resource-group", "--routeserver"},
		path: childPath("--routeserver", "virtualHubs", "bgpConnections"), apiVersion: childNetworkAPIVersion,
	},
	{
		words: "network private-dns link vnet list", flags: []string{"--resource-group", "--zone-name"},
		path: childPath("--zone-name", "privateDnsZones", "virtualNetworkLinks"), apiVersion: childPrivateDNSVersion,
	}, // Per-resource child lists.
	{
		words: "sql db list", flags: []string{"--resource-group", "--server"}, apiVersion: "2024-11-01-preview",
		path: providerChildPath("Microsoft.Sql", "servers", "--server", "databases"),
	},
	{
		words: "sql elastic-pool list", flags: []string{"--resource-group", "--server"}, apiVersion: "2024-11-01-preview",
		path: providerChildPath("Microsoft.Sql", "servers", "--server", "elasticPools"),
	},
	{
		words: "sql failover-group list", flags: []string{"--resource-group", "--server"}, apiVersion: "2024-11-01-preview",
		path: providerChildPath("Microsoft.Sql", "servers", "--server", "failoverGroups"),
	},
	{
		words: "sql midb list", flags: []string{"--managed-instance", "--resource-group"}, apiVersion: "2024-11-01-preview",
		path: providerChildPath("Microsoft.Sql", "managedInstances", "--managed-instance", "databases"),
	},
	{
		// az backup item list prints protected items with "properties"
		// nested.
		words: "backup item list", flags: []string{"--resource-group", "--vault-name"}, apiVersion: "2025-02-01", nested: true,
		path: providerChildPath("Microsoft.RecoveryServices", "vaults", "--vault-name", "backupProtectedItems"),
	},
	{
		words: "dataprotection backup-instance list", flags: []string{"--resource-group", "--vault-name"}, apiVersion: "2025-07-01", nested: true,
		path: providerChildPath("Microsoft.DataProtection", "backupVaults", "--vault-name", "backupInstances"),
	},
	{
		words: "aks nodepool list", flags: []string{"--cluster-name", "--resource-group"}, apiVersion: "2026-05-01", prepare: renameInnerType,
		path: providerChildPath("Microsoft.ContainerService", "managedClusters", "--cluster-name", "agentPools"),
	},
	{
		words: "disk list", flags: []string{"--resource-group"}, apiVersion: "2025-01-02",
		path: func(sub string, f map[string]string) string {
			return "/subscriptions/" + sub + "/resourceGroups/" + f["--resource-group"] + "/providers/Microsoft.Compute/disks"
		},
	},
	{
		words: "vm extension list", flags: []string{"--resource-group", "--vm-name"}, apiVersion: "2024-11-01", prepare: renameInnerType,
		path: providerChildPath("Microsoft.Compute", "virtualMachines", "--vm-name", "extensions"),
	},
	{
		words: "webapp deployment slot list", flags: []string{"--name", "--resource-group"}, apiVersion: "2025-05-01", prepare: slotShortName,
		path: providerChildPath("Microsoft.Web", "sites", "--name", "slots"),
	},
	{
		words: "acr replication list", flags: []string{"--registry", "--resource-group"}, apiVersion: "2026-03-01-preview",
		path: providerChildPath("Microsoft.ContainerRegistry", "registries", "--registry", "replications"),
	},

	// Per-resource reads.
	{
		words: "keyvault show", flags: []string{"--name", "--resource-group"}, apiVersion: "2026-02-01",
		path: providerResource("Microsoft.KeyVault", "vaults"), single: true, nested: true,
	},
	{
		words: "resource show", flags: []string{"--ids"}, apiVersion: "2025-05-01",
		idFlag: "--ids", idType: "Microsoft.Network/dnsResolvers", path: idPath("--ids", ""), single: true, nested: true,
	},
	{
		words: "resource show", flags: []string{"--ids"}, apiVersion: "2025-05-01",
		idFlag: "--ids", idType: "Microsoft.Network/dnsForwardingRulesets", path: idPath("--ids", ""), single: true, nested: true,
	},
	{
		words: "monitor diagnostic-settings list", flags: []string{"--resource"}, apiVersion: "2021-05-01-preview",
		idFlag: "--resource", path: idPath("--resource", "/providers/Microsoft.Insights/diagnosticSettings"), unshaped: true,
	},
}

// parseAZCommand splits an az command into its words and its
// "--flag value" pairs. ok is false for a flag without a value or a
// repeated flag.
func parseAZCommand(command string) (words string, flags map[string]string, ok bool) {
	fields := strings.Fields(command)
	i := 0
	for i < len(fields) && !strings.HasPrefix(fields[i], "-") {
		i++
	}
	words = strings.Join(fields[:i], " ")
	flags = map[string]string{}
	for ; i < len(fields); i += 2 {
		if !strings.HasPrefix(fields[i], "--") || i+1 >= len(fields) {
			return "", nil, false
		}
		if _, dup := flags[fields[i]]; dup {
			return "", nil, false
		}
		flags[fields[i]] = fields[i+1]
	}
	return words, flags, true
}

// matchNativeOp returns the operation answering command and its ARM
// path for subscription sub.
func matchNativeOp(command, sub string) (*nativeOp, string, bool) {
	words, flags, ok := parseAZCommand(command)
	if !ok {
		return nil, "", false
	}
	for i := range nativeOps {
		op := &nativeOps[i]
		if op.words != words || len(op.flags) != len(flags) {
			continue
		}
		escaped := make(map[string]string, len(flags))
		match := true
		for _, f := range op.flags {
			v, has := flags[f]
			if !has {
				match = false
				break
			}
			if f == op.idFlag {
				if escaped[f], match = armIDInSubscription(v, sub, op.idType); !match {
					break
				}
				continue
			}
			escaped[f] = url.PathEscape(v)
		}
		if match {
			return op, op.path(url.PathEscape(sub), escaped), true
		}
	}
	return nil, "", false
}

// escapeFlags returns the flag values path-escaped.
func escapeFlags(f map[string]string) map[string]string {
	out := make(map[string]string, len(f))
	for k, v := range f {
		out[k] = url.PathEscape(v)
	}
	return out
}

// isGUID reports whether s has the 8-4-4-4-12 hexadecimal GUID form.
func isGUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
	}
	return true
}

// nativeStat counts the native calls of one az command family.
type nativeStat struct {
	calls, pages, items, notFound, failed int
	// errors counts the failed calls by ARM status and error code.
	errors map[string]int
}

// armErrorKey names the ARM status and error code of err, "other" for
// an error without an ARM response.
func armErrorKey(err error) string {
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		return fmt.Sprintf("%d/%s", re.StatusCode, re.ErrorCode)
	}
	return "other"
}

// nativeBackend answers migrated az commands from ARM.
type nativeBackend struct {
	arm    *armTransport
	logger *slog.Logger

	// dir is the subscription and tenant context, shared by every
	// backend of a process (see native_account.go).
	dir *subscriptionDirectory

	// graph reads Microsoft Graph (principal names), nil when no Graph
	// transport could be built.
	graph *graphTransport

	mu    sync.Mutex
	stats map[string]*nativeStat
	// unanswered counts the reads no native operation answers, by
	// command family (a collector asking for an unsupported read).
	unanswered map[string]int
	// directoryObjects are the directory objects of the last principal
	// name lookup, by lower-case object ID.
	directoryObjects map[string]json.RawMessage
}

var (
	nativeCredOnce sync.Once
	nativeCred     azcore.TokenCredential
	nativeCredErr  error
	nativeHome     *armTransport
	nativeWho      string // principal the native path signs in as, for the log
	nativeDir      *subscriptionDirectory
	nativeGraph    *graphTransport
)

// newRunBackend returns the backend of the run, signed in with the
// authentication method of the run. The credential and the transports
// are created once per process.
func newRunBackend(logger *slog.Logger) (*nativeBackend, error) {
	nativeCredOnce.Do(func() {
		nativeCred, nativeCredErr = newNativeCredential(authMethod)
	})
	if nativeCredErr != nil {
		return nil, fmt.Errorf("authentication (%s): %w", effectiveAuthMethod(authMethod), nativeCredErr)
	}
	first := nativeHome == nil
	if first {
		t, err := newARMTransport(nativeCred, nil)
		if err != nil {
			return nil, err
		}
		nativeHome = t
		nativeDir = &subscriptionDirectory{forTenant: tenantTransports(nativeCred, t)}
		g, err := newGraphTransport(nativeCred, graphEndpoint, nil)
		if err != nil {
			return nil, err
		}
		nativeGraph = g
		nativeWho = signedInAs(context.Background(), nativeCred)
		logger.Info("signed in to Azure", "auth", effectiveAuthMethod(authMethod), "signed_in_as", nativeWho)
	}
	n := newNativeBackend(nativeHome, logger)
	n.dir = nativeDir
	n.graph = nativeGraph
	return n, nil
}

// tenantTransports returns a transport factory: home for the
// credential own tenant and one cached transport per other tenant.
func tenantTransports(cred azcore.TokenCredential, home *armTransport) func(string) (*armTransport, error) {
	var mu sync.Mutex
	byTenant := map[string]*armTransport{}
	return func(tenant string) (*armTransport, error) {
		if tenant == "" {
			return home, nil
		}
		mu.Lock()
		defer mu.Unlock()
		key := strings.ToLower(tenant)
		if t, ok := byTenant[key]; ok {
			return t, nil
		}
		t, err := newARMTransport(tenantCredential{cred: cred, tenant: tenant}, nil)
		if err != nil {
			return nil, err
		}
		byTenant[key] = t
		return t, nil
	}
}

// effectiveAuthMethod names the sign-in the native path uses, for the
// run log; an unset method is browser sign-in with the saved sign-in.
func effectiveAuthMethod(method string) string {
	m := strings.ToLower(strings.TrimSpace(method))
	if m == "" {
		m = authBrowser
	}
	switch m {
	case authBrowser, authDeviceCode:
		return m + " (user sign-in saved by azure login)"
	}
	return m
}

// newNativeBackend returns a backend on transport t whose directory
// uses t for every tenant (tests replace dir.forTenant).
func newNativeBackend(t *armTransport, logger *slog.Logger) *nativeBackend {
	return &nativeBackend{arm: t, logger: logger, stats: map[string]*nativeStat{}, unanswered: map[string]int{},
		dir: &subscriptionDirectory{forTenant: func(string) (*armTransport, error) { return t, nil }}}
}

// serve answers command when it is migrated. It returns the az-shaped
// JSON array for the DTOs, the ARM wire JSON array for raw capture and
// handled=true; handled=false leaves the command to the Azure CLI.
func (n *nativeBackend) serve(command, sub string) (shaped, wire []byte, handled bool, err error) {
	if n == nil {
		return nil, nil, false, nil
	}
	if strings.Join(strings.Fields(command), " ") == "role assignment list --all" {
		if !isGUID(sub) {
			return nil, nil, true, fmt.Errorf("native role assignment list: subscription %q is not a subscription ID (GUID)", sub)
		}
		shaped, wire, err = n.roleAssignments(sub)
		return shaped, wire, true, err
	}
	if out, handled, err := n.effectiveRoutes(command, sub); handled {
		return out, out, true, err
	}
	op, path, ok := matchNativeOp(command, sub)
	if ok && !isGUID(sub) {
		return nil, nil, true, fmt.Errorf("native %s: subscription %q is not a subscription ID (GUID)", op.words, sub)
	}
	if !ok {
		return nil, nil, false, nil
	}
	var items []json.RawMessage
	var pages int
	if op.single {
		var obj json.RawMessage
		if obj, err = n.arm.get(context.Background(), path, op.apiVersion); err == nil {
			items, pages = []json.RawMessage{obj}, 1
		}
	} else {
		items, pages, err = n.arm.list(context.Background(), path, op.apiVersion)
	}
	if err == nil {
		_, f, _ := parseAZCommand(command)
		for _, l := range op.also {
			more, p, lerr := n.arm.list(context.Background(), l.path(url.PathEscape(sub), escapeFlags(f)), l.apiVersion)
			items, pages, err = append(items, more...), pages+p, lerr
			if err != nil {
				break
			}
		}
	}
	n.record(op.words, pages, len(items), err)
	if err != nil {
		return nil, nil, true, fmt.Errorf("native %s: %w", op.words, err)
	}
	if op.keep != nil {
		kept := items[:0]
		for _, it := range items {
			var o map[string]any
			if json.Unmarshal(it, &o) == nil && op.keep(o) {
				kept = append(kept, it)
			}
		}
		items = kept
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	if wire, err = json.Marshal(items); err != nil {
		return nil, nil, true, err
	}
	if op.prepare != nil {
		if items, err = prepareItems(items, op.prepare); err != nil {
			return nil, nil, true, fmt.Errorf("native %s: shaping: %w", op.words, err)
		}
	}
	if op.unshaped {
		shaped = wire
	} else if op.nested {
		if shaped, err = withResourceGroup(items); err != nil {
			return nil, nil, true, fmt.Errorf("native %s: shaping: %w", op.words, err)
		}
	} else {
		in := items
		if op.nullProperties {
			if in, err = withNullProperties(items); err != nil {
				return nil, nil, true, fmt.Errorf("native %s: shaping: %w", op.words, err)
			}
		}
		if shaped, err = azShapeRenamed(in, op.renames); err != nil {
			return nil, nil, true, fmt.Errorf("native %s: shaping: %w", op.words, err)
		}
	}
	n.logger.Debug("native ARM list", "command", op.words, "path", path, "api_version", op.apiVersion,
		"pages", pages, "items", len(items))
	if op.single {
		return firstElement(shaped), firstElement(wire), true, nil
	}
	return shaped, wire, true, nil
}

// firstElement returns the only element of a one-element JSON array.
func firstElement(array []byte) []byte {
	var items []json.RawMessage
	if json.Unmarshal(array, &items) != nil || len(items) != 1 {
		return array
	}
	return items[0]
}

// prepareItems returns copies of items edited by fn. Numbers are
// preserved verbatim.
func prepareItems(items []json.RawMessage, fn func(map[string]any)) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(items))
	for i, it := range items {
		dec := json.NewDecoder(bytes.NewReader(it))
		dec.UseNumber()
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			return nil, err
		}
		fn(m)
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(m); err != nil {
			return nil, err
		}
		out[i] = bytes.TrimSpace(buf.Bytes())
	}
	return out, nil
}

// withNullProperties returns copies of items with "properties": null
// added where the item has no "properties" member. The items themselves
// are left unchanged.
func withNullProperties(items []json.RawMessage) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(items))
	for i, it := range items {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(it, &m); err != nil {
			return nil, err
		}
		if _, has := m["properties"]; has {
			out[i] = it
			continue
		}
		m["properties"] = json.RawMessage("null")
		b, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		out[i] = b
	}
	return out, nil
}

// restRoutes are the ARM GET paths that az rest calls read, by the
// family they are counted under. A path outside them is left to the
// Azure CLI.
var restRoutes = []struct {
	family string
	match  func(segments []string) bool
}{
	{"rest tenants", func(p []string) bool { return len(p) == 1 && strings.EqualFold(p[0], "tenants") }},
	{"rest resources", func(p []string) bool {
		return len(p) == 3 && strings.EqualFold(p[0], "subscriptions") && strings.EqualFold(p[2], "resources")
	}},
	{"rest sql databases", providerChild("microsoft.sql", "servers", "databases")},
	{"rest aks agentPools", providerChild("microsoft.containerservice", "managedclusters", "agentpools")},
	{"rest virtualHubs/ipConfigurations", providerChild("microsoft.network", "virtualhubs", "ipconfigurations")},
}

// providerChild matches
// /subscriptions/{s}/resourceGroups/{g}/providers/{ns}/{parent}/{name}/{child}.
func providerChild(ns, parent, child string) func([]string) bool {
	return func(p []string) bool {
		return len(p) == 9 && strings.EqualFold(p[0], "subscriptions") && strings.EqualFold(p[2], "resourcegroups") &&
			strings.EqualFold(p[4], "providers") && strings.EqualFold(p[5], ns) &&
			strings.EqualFold(p[6], parent) && strings.EqualFold(p[8], child)
	}
}

// serveREST answers an "az rest --method GET --url <ARM path>" call for
// a path in [restRoutes], returning the merged {"value": [...]} body of
// every page (so the caller's own nextLink loop ends after one call).
func (n *nativeBackend) serveREST(args []string) ([]byte, bool, error) {
	if n == nil || len(args) != 5 || args[0] != "rest" || args[1] != "--method" ||
		!strings.EqualFold(args[2], "GET") || args[3] != "--url" {
		return nil, false, nil
	}
	u, err := url.Parse(args[4])
	if err != nil || u.IsAbs() || !strings.HasPrefix(u.Path, "/") {
		return nil, false, nil
	}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	family := ""
	for _, r := range restRoutes {
		if r.match(segments) {
			family = r.family
			break
		}
	}
	if family == "" {
		return nil, false, nil
	}
	items, pages, err := n.arm.list(context.Background(), args[4], "")
	n.record(family, pages, len(items), err)
	if err != nil {
		return nil, true, fmt.Errorf("native %s: %w", family, err)
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	out, err := json.Marshal(map[string]any{"value": items})
	return out, true, err
}

func (n *nativeBackend) record(family string, pages, items int, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	s, ok := n.stats[family]
	if !ok {
		s = &nativeStat{}
		n.stats[family] = s
	}
	s.calls++
	s.pages += pages
	s.items += items
	switch {
	case err != nil && isNotFound(err):
		s.notFound++
	case err != nil:
		s.failed++
	}
	if err != nil {
		if s.errors == nil {
			s.errors = map[string]int{}
		}
		s.errors[armErrorKey(err)]++
	}
}

// countUnanswered records a read no native operation answers.
func (n *nativeBackend) countUnanswered(command string) {
	if n == nil {
		return
	}
	words, _, _ := parseAZCommand(command)
	if words == "" {
		words = strings.Fields(command + " ?")[0]
	}
	n.mu.Lock()
	n.unanswered[words]++
	n.mu.Unlock()
}

// logSummary writes one line per command family and a summary line.
// Reads no native operation answered are listed as a warning.
func (n *nativeBackend) logSummary(start time.Time) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	families := make([]string, 0, len(n.stats))
	for f := range n.stats {
		families = append(families, f)
	}
	sort.Strings(families)
	for _, f := range families {
		s := n.stats[f]
		attrs := []any{"command", f, "calls", s.calls, "pages", s.pages,
			"items", s.items, "not_found", s.notFound, "failed", s.failed}
		if len(s.errors) > 0 {
			keys := make([]string, 0, len(s.errors))
			for k, c := range s.errors {
				keys = append(keys, fmt.Sprintf("%s=%d", k, c))
			}
			sort.Strings(keys)
			attrs = append(attrs, "errors", strings.Join(keys, " "))
		}
		n.logger.Info("Azure acquisition", attrs...)
	}
	left := make([]string, 0, len(n.unanswered))
	for f, c := range n.unanswered {
		left = append(left, fmt.Sprintf("%s=%d", f, c))
	}
	sort.Strings(left)
	n.logger.Info("Azure acquisition summary", "families", len(families),
		slog.Duration("elapsed", time.Since(start).Round(time.Millisecond)))
	if len(left) > 0 {
		n.logger.Warn("reads without a native operation, not collected", "families", strings.Join(left, " "))
	}
}
