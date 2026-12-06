// native_directory.go - Native role assignment, principal name and
// management group reads for the OSIRIS JSON Microsoft Azure producer
// hybrid acquisition backend.
//
// The commands answered here do not map to one ARM list:
//
//   - az role assignment list --all lists the role assignments of the
//     subscription, names each role from the role definitions listed
//     at the subscription scope and names each principal from one
//     Microsoft Graph directoryObjects/getByIds lookup.
//   - az ad sp show --id reads one service principal from Microsoft
//     Graph, answered from the getByIds lookup when it already
//     returned that principal.
//   - az account management-group entities list reads every
//     management group and subscription entity of the tenant with the
//     ARM getEntities query operation.
//
// Each command keeps the Azure CLI output shape, so the existing DTOs
// and transforms read the same values. Microsoft Graph access is
// optional: when the lookup fails, principal names are left out, as
// the Azure CLI does, and the run continues.
package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// API versions of the directory reads, the versions the Azure CLI
// sends for the same commands.
const (
	roleAssignmentsAPIVersion = "2022-04-01"
	roleDefinitionsAPIVersion = "2022-05-01-preview"
	mgEntitiesAPIVersion      = "2021-04-01"
)

// Microsoft Graph endpoint (Azure public cloud) and token scope.
const (
	graphEndpoint   = "https://graph.microsoft.com"
	graphTokenScope = graphEndpoint + "/.default"
)

// graphGetByIdsChunk is the most IDs one getByIds request accepts.
const graphGetByIdsChunk = 1000

// graphObjectTypes are the directory object types a role assignment
// principal can have, the types the Azure CLI asks getByIds for.
var graphObjectTypes = []string{"user", "group", "servicePrincipal", "directoryObjectPartnerReference"}

// raFlatKeys are the role assignment properties the Azure CLI prints at
// the top level of each assignment, in its order.
var raFlatKeys = []string{
	"scope", "roleDefinitionId", "principalId", "principalType", "description", "condition",
	"conditionVersion", "createdOn", "updatedOn", "createdBy", "updatedBy", "delegatedManagedIdentityResourceId",
}

// graphTransport issues authenticated Microsoft Graph v1.0 requests.
type graphTransport struct {
	pipeline runtime.Pipeline
	endpoint *url.URL
}

// newGraphTransport builds the Microsoft Graph pipeline for cred on
// endpoint. opts may be nil (default retry policy).
func newGraphTransport(cred azcore.TokenCredential, endpoint string, opts *policy.ClientOptions) (*graphTransport, error) {
	if opts == nil {
		opts = &policy.ClientOptions{}
	}
	if opts.Telemetry.ApplicationID == "" {
		opts.Telemetry.ApplicationID = "osirisjson-producer"
	}
	setRetryDefaults(opts)
	pl := runtime.PipelineOptions{PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(cred, []string{graphTokenScope}, nil)}}
	client, err := azcore.NewClient("osirisjson-producer-azure", "v"+generatorVersion, pl, opts)
	if err != nil {
		return nil, fmt.Errorf("creating Microsoft Graph client: %w", err)
	}
	ep, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parsing Microsoft Graph endpoint: %w", err)
	}
	return &graphTransport{pipeline: client.Pipeline(), endpoint: ep}, nil
}

// graphPage is one page of a Microsoft Graph collection response.
type graphPage struct {
	Value    []json.RawMessage `json:"value"`
	NextLink string            `json:"@odata.nextLink"`
}

// send performs one request on the v1.0 path rel (or an absolute
// nextLink on the Graph host) and returns the body of a 200 response.
func (g *graphTransport) send(ctx context.Context, method, rel string, body any) ([]byte, error) {
	u, err := g.endpoint.Parse(rel)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, g.endpoint.Scheme) || !strings.EqualFold(u.Host, g.endpoint.Host) {
		return nil, fmt.Errorf("Microsoft Graph URL host %q is not the Graph endpoint", u.Host)
	}
	ctx, cancel := context.WithTimeout(ctx, armCallTimeout)
	defer cancel()
	req, err := runtime.NewRequest(ctx, method, u.String())
	if err != nil {
		return nil, err
	}
	req.Raw().Header.Set("Accept", "application/json")
	if body != nil {
		if err := runtime.MarshalAsJSON(req, body); err != nil {
			return nil, err
		}
	}
	resp, err := g.pipeline.Do(req)
	if err != nil {
		return nil, err
	}
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return nil, runtime.NewResponseError(resp)
	}
	return runtime.Payload(resp)
}

// getByIDs returns the directory objects with the given IDs, keyed by
// lower-case ID, 1000 IDs per request. Every page of a request repeats
// its body, as the Azure CLI does. An object that was not asked for is
// left out and counted in unrequested.
func (g *graphTransport) getByIDs(ctx context.Context, ids []string) (objects map[string]json.RawMessage, pages, unrequested int, err error) {
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[strings.ToLower(id)] = true
	}
	objects = map[string]json.RawMessage{}
	for start := 0; start < len(ids); start += graphGetByIdsChunk {
		end := min(start+graphGetByIdsChunk, len(ids))
		body := map[string]any{"ids": ids[start:end], "types": graphObjectTypes}
		next := "/v1.0/directoryObjects/getByIds"
		for next != "" {
			if pages >= armMaxPages {
				return objects, pages, unrequested, fmt.Errorf("Microsoft Graph getByIds: more than %d pages", armMaxPages)
			}
			raw, err := g.send(ctx, http.MethodPost, next, body)
			if err != nil {
				return objects, pages, unrequested, err
			}
			pages++
			var page graphPage
			if err := json.Unmarshal(raw, &page); err != nil {
				return objects, pages, unrequested, fmt.Errorf("Microsoft Graph getByIds: decoding page %d: %w", pages, err)
			}
			for _, obj := range page.Value {
				var o struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(obj, &o) != nil || o.ID == "" {
					continue
				}
				key := strings.ToLower(o.ID)
				if !requested[key] {
					unrequested++
					continue
				}
				objects[key] = obj
			}
			next = page.NextLink
		}
	}
	return objects, pages, unrequested, nil
}

// graphObject is the part of a directory object the principal name
// lookup reads.
type graphObject struct {
	ID                    string          `json:"id"`
	ODataType             string          `json:"@odata.type"`
	DisplayName           *string         `json:"displayName"`
	UserPrincipalName     json.RawMessage `json:"userPrincipalName"`
	ServicePrincipalNames json.RawMessage `json:"servicePrincipalNames"`
}

// displayableName is the principal name the Azure CLI prints for a
// directory object: the user principal name of a user, the first
// service principal name of a service principal, the display name of
// anything else.
func (o graphObject) displayableName() string {
	if o.UserPrincipalName != nil {
		var upn string
		_ = json.Unmarshal(o.UserPrincipalName, &upn)
		return upn
	}
	if o.ServicePrincipalNames != nil {
		var names []string
		if json.Unmarshal(o.ServicePrincipalNames, &names) == nil && len(names) > 0 {
			return names[0]
		}
		return ""
	}
	if o.DisplayName != nil {
		return *o.DisplayName
	}
	return ""
}

// roleAssignments answers az role assignment list --all for
// subscription sub. It returns the az-shaped assignments and the ARM
// assignments as returned.
func (n *nativeBackend) roleAssignments(sub string) (shaped, wire []byte, err error) {
	const family = "role assignment list"
	ctx := context.Background()
	base := "/subscriptions/" + url.PathEscape(sub) + "/providers/Microsoft.Authorization/"
	items, pages, err := n.arm.list(ctx, base+"roleAssignments", roleAssignmentsAPIVersion)
	var defs []json.RawMessage
	if err == nil {
		var p int
		defs, p, err = n.arm.list(ctx, base+"roleDefinitions", roleDefinitionsAPIVersion)
		pages += p
	}
	n.record(family, pages, len(items), err)
	if err != nil {
		return nil, nil, fmt.Errorf("native %s: %w", family, err)
	}

	roleNames := make(map[string]string, len(defs))
	for _, d := range defs {
		var def struct {
			ID         string `json:"id"`
			Properties struct {
				RoleName string `json:"roleName"`
			} `json:"properties"`
		}
		if json.Unmarshal(d, &def) == nil && def.ID != "" {
			roleNames[def.ID] = def.Properties.RoleName
		}
	}

	out := make([]map[string]any, 0, len(items))
	principals := map[string]bool{}
	for _, it := range items {
		var ra struct {
			ID         any            `json:"id"`
			Name       any            `json:"name"`
			Type       any            `json:"type"`
			Properties map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(it, &ra); err != nil {
			return nil, nil, fmt.Errorf("native %s: decoding assignment: %w", family, err)
		}
		m := map[string]any{}
		for k, v := range map[string]any{"id": ra.ID, "name": ra.Name, "type": ra.Type} {
			if v != nil {
				m[k] = v
			}
		}
		for _, k := range raFlatKeys {
			if v, ok := ra.Properties[k]; ok && v != nil {
				m[k] = v
			}
		}
		// Role definitions are matched by exact ID, an unmatched role
		// is printed as null.
		defID, _ := m["roleDefinitionId"].(string)
		if name, ok := roleNames[defID]; ok {
			m["roleDefinitionName"] = name
		} else {
			m["roleDefinitionName"] = nil
		}
		if id, _ := m["principalId"].(string); id != "" {
			principals[id] = true
		}
		out = append(out, m)
	}

	if names, ok := n.principalNames(principals); ok {
		for _, m := range out {
			id, _ := m["principalId"].(string)
			m["principalName"] = names[strings.ToLower(id)]
		}
	}

	if items == nil {
		items = []json.RawMessage{}
	}
	if wire, err = json.Marshal(items); err != nil {
		return nil, nil, err
	}
	if shaped, err = json.Marshal(out); err != nil {
		return nil, nil, err
	}
	n.logger.Debug("native role assignments", "assignments", len(items), "role_definitions", len(defs),
		"principals", len(principals))
	return shaped, wire, nil
}

// principalNames looks up the principals in Microsoft Graph and returns
// the displayable name of each one found, keyed by lower-case ID
// (absent principals have no entry). ok is false when the lookup failed
// then no name is printed, as the Azure CLI does. The returned objects
// are kept for az ad sp show.
func (n *nativeBackend) principalNames(principals map[string]bool) (map[string]string, bool) {
	const family = "graph directoryObjects getByIds"
	if len(principals) == 0 {
		return map[string]string{}, true
	}
	if n.graph == nil {
		n.record(family, 0, 0, fmt.Errorf("no Microsoft Graph transport"))
		return nil, false
	}
	ids := make([]string, 0, len(principals))
	for id := range principals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	objects, pages, unrequested, err := n.graph.getByIDs(context.Background(), ids)
	n.record(family, pages, len(objects), err)
	if err != nil {
		n.logger.Info("principal names not resolved, Microsoft Graph lookup failed", "error", err)
		return nil, false
	}
	if unrequested > 0 {
		n.logger.Debug("Microsoft Graph getByIds returned objects not asked for, ignored", "principals", len(ids),
			"found", len(objects), "ignored", unrequested)
	}
	names := make(map[string]string, len(objects))
	n.mu.Lock()
	if n.directoryObjects == nil {
		n.directoryObjects = map[string]json.RawMessage{}
	}
	for key, raw := range objects {
		var o graphObject
		if json.Unmarshal(raw, &o) != nil {
			continue
		}
		names[key] = o.displayableName()
		n.directoryObjects[key] = raw
	}
	n.mu.Unlock()
	return names, true
}

// servicePrincipal answers az ad sp show --id: from the getByIds
// lookup when it returned that service principal, from Microsoft Graph
// otherwise. As the Azure CLI does, the identifier is first looked up
// among the service principal names (which hold the application ID),
// then read as an object ID.
func (n *nativeBackend) servicePrincipal(id string) ([]byte, error) {
	const family = "ad sp show"
	n.mu.Lock()
	raw, cached := n.directoryObjects[strings.ToLower(id)]
	n.mu.Unlock()
	if cached {
		var o graphObject
		if json.Unmarshal(raw, &o) == nil && strings.EqualFold(o.ODataType, "#microsoft.graph.servicePrincipal") {
			n.record(family+" (from getByIds)", 0, 1, nil)
			return raw, nil
		}
	}
	if n.graph == nil {
		err := fmt.Errorf("no Microsoft Graph transport")
		n.record(family, 0, 0, err)
		return nil, err
	}
	ctx := context.Background()
	filter := "servicePrincipalNames/any(c:c eq '" + strings.ReplaceAll(id, "'", "''") + "')"
	listed, err := n.graph.send(ctx, http.MethodGet,
		"/v1.0/servicePrincipals?$filter="+strings.ReplaceAll(url.QueryEscape(filter), "+", "%20"), nil)
	var page graphPage
	if err == nil {
		err = json.Unmarshal(listed, &page)
	}
	n.record(family+" (by service principal name)", 1, len(page.Value), err)
	if err != nil {
		return nil, fmt.Errorf("native %s: %w", family, err)
	}
	objectID := id
	if len(page.Value) > 0 {
		var o graphObject
		if json.Unmarshal(page.Value[0], &o) == nil && o.ID != "" {
			objectID = o.ID
		}
	}
	body, err := n.graph.send(ctx, http.MethodGet, "/v1.0/servicePrincipals/"+url.PathEscape(objectID), nil)
	items := 0
	if err == nil {
		items = 1
	}
	n.record(family, 1, items, err)
	if err != nil {
		return nil, fmt.Errorf("native %s: %w", family, err)
	}
	return body, nil
}

// managementGroupEntities answers az account management-group entities
// list: every entity of the getEntities query, az-shaped (properties
// hoisted).
func (n *nativeBackend) managementGroupEntities() ([]byte, error) {
	const family = "account management-group entities list"
	items, pages, err := n.arm.listPost(context.Background(), "/providers/Microsoft.Management/getEntities",
		mgEntitiesAPIVersion, http.Header{"Cache-Control": {"no-cache"}})
	n.record(family, pages, len(items), err)
	if err != nil {
		return nil, fmt.Errorf("native %s: %w", family, err)
	}
	return azShape(items)
}

// serveTenant answers a tenant-scope az command (run without
// --subscription) when it is migrated; handled=false leaves it to the
// Azure CLI.
func (n *nativeBackend) serveTenant(command string) (out []byte, handled bool, err error) {
	if n == nil {
		return nil, false, nil
	}
	words, flags, ok := parseAZCommand(command)
	switch {
	case ok && words == "account management-group entities list" && len(flags) == 0:
		out, err = n.managementGroupEntities()
		return out, true, err
	case ok && words == "ad sp show" && len(flags) == 1 && isGUID(flags["--id"]):
		out, err = n.servicePrincipal(flags["--id"])
		return out, true, err
	}
	n.mu.Lock()
	n.azLeft[words]++
	n.mu.Unlock()
	return nil, false, nil
}
