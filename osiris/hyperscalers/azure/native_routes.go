// native_routes.go - Effective route table read of the OSIRIS JSON
// Microsoft Azure producer native acquisition path.
//
// az network nic show-effective-route-table is an ARM action: a POST on
// the network interface effectiveRouteTable path that Azure answers a
// long-running operation (202, then the result from the Location URL).
// It needs the Microsoft.Network/networkInterfaces/effectiveRouteTable/action
// permission and a network interface attached to a running virtual
// machine. The result ({"value": [...]} of routes, no "properties"
// wrapper) is the object the Azure CLI prints, so it is returned as is.

package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// effectiveRoutesAPIVersion is the api-version the Azure CLI sends for
// network nic show-effective-route-table.
const effectiveRoutesAPIVersion = "2022-01-01"

// effectiveRoutesCommand is the az command family answered by
// [nativeBackend.effectiveRoutes].
const effectiveRoutesCommand = "network nic show-effective-route-table"

// effectiveRoutes answers az network nic show-effective-route-table
// --name <nic> --resource-group <group> for subscription sub. handled
// is false for any other command or flag set.
func (n *nativeBackend) effectiveRoutes(command, sub string) (out []byte, handled bool, err error) {
	words, flags, ok := parseAZCommand(command)
	if !ok || words != effectiveRoutesCommand || len(flags) != 2 || flags["--name"] == "" || flags["--resource-group"] == "" {
		return nil, false, nil
	}
	if !isGUID(sub) {
		return nil, true, fmt.Errorf("native %s: subscription %q is not a subscription ID (GUID)", words, sub)
	}
	path := "/subscriptions/" + url.PathEscape(sub) + "/resourceGroups/" + url.PathEscape(flags["--resource-group"]) +
		"/providers/Microsoft.Network/networkInterfaces/" + url.PathEscape(flags["--name"]) + "/effectiveRouteTable"
	body, err := n.arm.postAction(context.Background(), path, effectiveRoutesAPIVersion)
	items := 0
	if err == nil {
		var result struct {
			Value []json.RawMessage `json:"value"`
		}
		if err = json.Unmarshal(body, &result); err != nil {
			err = fmt.Errorf("decoding result: %w", err)
		}
		items = len(result.Value)
	}
	pages := 0
	if err == nil {
		pages = 1
	}
	n.record(words, pages, items, err)
	if err != nil {
		return nil, true, fmt.Errorf("native %s: %w", words, err)
	}
	return body, true, nil
}
