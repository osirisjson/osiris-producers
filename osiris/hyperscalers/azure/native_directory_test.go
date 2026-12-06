// native_directory_test.go - Tests for the native role assignment,
// principal name and management group reads of the OSIRIS JSON
// Microsoft Azure producer hybrid acquisition backend.
package azure

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

const (
	raUser  = "00000000-0000-4000-8000-0000000000a1"
	raGroup = "00000000-0000-4000-8000-0000000000a2"
	raSP    = "00000000-0000-4000-8000-0000000000a3"
	raGone  = "00000000-0000-4000-8000-0000000000a4"
)

// testGraphTransport is a Microsoft Graph transport on srv.
func testGraphTransport(t *testing.T, srv *httptest.Server) *graphTransport {
	t.Helper()
	g, err := newGraphTransport(&staticCred{}, srv.URL, &policy.ClientOptions{
		Transport: srv.Client(),
		Retry:     policy.RetryOptions{MaxRetries: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// roleAssignmentServers fakes ARM (role assignments in two pages, role
// definitions) and Microsoft Graph. graphStatus is the status of every
// Graph response. It records the Graph requests.
func roleAssignmentServers(t *testing.T, graphStatus int, graphReqs *[]string) (arm, graph *httptest.Server) {
	t.Helper()
	sub := "/subscriptions/" + nativeTestSub
	vm := sub + "/resourceGroups/LAB-RG/providers/Microsoft.Compute/virtualMachines/LAB-VM01"
	reader := sub + "/providers/Microsoft.Authorization/roleDefinitions/00000000-0000-4000-8000-0000000000d2"
	custom := "/providers/Microsoft.Management/managementGroups/LAB-MG01/providers/Microsoft.Authorization/roleDefinitions/00000000-0000-4000-8000-0000000000d1"
	ra := func(name, scope, def, principal, ptype string) string {
		return `{"id":"` + scope + `/providers/Microsoft.Authorization/roleAssignments/` + name + `","name":"` + name +
			`","type":"Microsoft.Authorization/roleAssignments","properties":{"scope":"` + scope + `","roleDefinitionId":"` + def +
			`","principalId":"` + principal + `","principalType":"` + ptype + `","condition":null,"createdOn":"2026-01-01T00:00:00.0000000Z"}}`
	}
	var armSrv *httptest.Server
	armSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case sub + "/providers/Microsoft.Authorization/roleAssignments":
			if v := r.URL.Query().Get("api-version"); v != "2022-04-01" {
				t.Errorf("role assignments api-version %q", v)
			}
			if r.URL.Query().Has("$filter") {
				t.Errorf("role assignments filtered: %s", r.URL.RawQuery)
			}
			if r.URL.Query().Get("page") == "" {
				io.WriteString(w, `{"value":[`+ra("ra1", vm, reader, raUser, "User")+`,`+ra("ra2", sub, reader, raGroup, "Group")+
					`],"nextLink":"`+armSrv.URL+r.URL.Path+`?api-version=2022-04-01&page=2"}`)
				return
			}
			io.WriteString(w, `{"value":[`+ra("ra3", sub+"/resourceGroups/LAB-RG", reader, raSP, "ServicePrincipal")+`,`+
				ra("ra4", sub, custom, raGone, "ServicePrincipal")+`]}`)
		case sub + "/providers/Microsoft.Authorization/roleDefinitions":
			if v := r.URL.Query().Get("api-version"); v != "2022-05-01-preview" {
				t.Errorf("role definitions api-version %q", v)
			}
			io.WriteString(w, `{"value":[{"id":"`+reader+`","properties":{"roleName":"LAB-READER"}}]}`)
		default:
			t.Errorf("unexpected ARM request %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	var mu sync.Mutex
	graphSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*graphReqs = append(*graphReqs, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if graphStatus != http.StatusOK {
			w.WriteHeader(graphStatus)
			io.WriteString(w, `{"error":{"code":"Authorization_RequestDenied","message":"denied"}}`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1.0/servicePrincipals" {
			if f := r.URL.Query().Get("$filter"); f != "servicePrincipalNames/any(c:c eq '"+raGone+"')" {
				t.Errorf("service principal filter %q", f)
			}
			io.WriteString(w, `{"value":[]}`)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1.0/servicePrincipals/"+raGone {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"Request_ResourceNotFound","message":"not found"}}`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1.0/directoryObjects/getByIds" {
			t.Errorf("unexpected Graph request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body struct {
			IDs   []string `json:"ids"`
			Types []string `json:"types"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if want := []string{raUser, raGroup, raSP, raGone}; !slices.Equal(body.IDs, want) {
			t.Errorf("getByIds ids %v, want %v", body.IDs, want)
		}
		if !slices.Equal(body.Types, []string{"user", "group", "servicePrincipal", "directoryObjectPartnerReference"}) {
			t.Errorf("getByIds types %v", body.Types)
		}
		io.WriteString(w, `{"value":[`+
			`{"@odata.type":"#microsoft.graph.user","id":"`+raUser+`","displayName":"Lab User","userPrincipalName":"lab.user@example.com"},`+
			`{"@odata.type":"#microsoft.graph.group","id":"`+raGroup+`","displayName":"LAB-GROUP01"},`+
			`{"@odata.type":"#microsoft.graph.servicePrincipal","id":"`+raSP+`","displayName":"LAB-APP01","servicePrincipalNames":["00000000-0000-4000-8000-0000000000b1"]}]}`)
	}))
	return armSrv, graphSrv
}

func TestHybridRoleAssignments(t *testing.T) {
	var graphReqs []string
	armSrv, graphSrv := roleAssignmentServers(t, http.StatusOK, &graphReqs)
	defer armSrv.Close()
	defer graphSrv.Close()

	n := newNativeBackend(testTransport(t, armSrv), quietLogger())
	n.graph = testGraphTransport(t, graphSrv)

	// az output shape: flat members, role and principal names.
	shaped, _, handled, err := n.serve("role assignment list --all", nativeTestSub)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	var out []map[string]any
	if err := json.Unmarshal(shaped, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 {
		t.Fatalf("%d assignments, want 4", len(out))
	}
	first := out[0]
	if _, nested := first["properties"]; nested {
		t.Errorf("properties not hoisted: %v", first)
	}
	if _, has := first["condition"]; has {
		t.Errorf("null condition printed: %v", first)
	}
	want := map[string]any{"principalId": raUser, "principalType": "User", "roleDefinitionName": "LAB-READER",
		"principalName": "lab.user@example.com", "name": "ra1"}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("%s = %v, want %v", k, first[k], v)
		}
	}
	if out[2]["principalName"] != "00000000-0000-4000-8000-0000000000b1" {
		t.Errorf("service principal name = %v, want its first service principal name", out[2]["principalName"])
	}
	if v, has := out[3]["roleDefinitionName"]; !has || v != nil {
		t.Errorf("unmatched role = %v (present %v), want null", v, has)
	}
	if out[3]["principalName"] != "" {
		t.Errorf("unknown principal name = %v, want empty", out[3]["principalName"])
	}

	// Through the collector: service principal display names come from
	// the same lookup, only the principal it did not return is read
	// again (by service principal name, then by object ID) and the
	// Azure CLI is never called.
	graphReqs = nil
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = n
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	vm := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/Microsoft.Compute/virtualMachines/LAB-VM01"
	data := &SubscriptionData{GraphEnvelopes: map[string]*GraphEnvelope{armKey(vm): {armID: vm}}}
	c.collectRoleAssignments(data)
	if want := []string{"POST /v1.0/directoryObjects/getByIds", "GET /v1.0/servicePrincipals", "GET /v1.0/servicePrincipals/" + raGone}; !slices.Equal(graphReqs, want) {
		t.Errorf("Graph requests %v, want %v (the found service principal from the lookup)", graphReqs, want)
	}
	ras := data.GraphEnvelopes[armKey(vm)].RoleAssignments
	if len(ras) != 1 || ras[0].PrincipalName != "lab.user@example.com" || ras[0].RoleName != "LAB-READER" {
		t.Errorf("resource-scoped assignments %+v", ras)
	}
	names := map[string]string{}
	for _, b := range data.BulkRoleAssignments {
		names[b.PrincipalID] = b.PrincipalName
	}
	if names[raSP] != "LAB-APP01" || names[raGroup] != "LAB-GROUP01" || names[raGone] != "" || len(data.BulkRoleAssignments) != 3 {
		t.Errorf("group-scoped principal names %v", names)
	}
}

func TestHybridRoleAssignmentsWithoutGraph(t *testing.T) {
	var graphReqs []string
	armSrv, graphSrv := roleAssignmentServers(t, http.StatusForbidden, &graphReqs)
	defer armSrv.Close()
	defer graphSrv.Close()

	n := newNativeBackend(testTransport(t, armSrv), quietLogger())
	n.graph = testGraphTransport(t, graphSrv)
	shaped, _, _, err := n.serve("role assignment list --all", nativeTestSub)
	if err != nil {
		t.Fatalf("Graph denial failed the command: %v", err)
	}
	if strings.Contains(string(shaped), "principalName") {
		t.Errorf("principal names printed although the lookup failed: %s", shaped)
	}

	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = n
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	data := &SubscriptionData{GraphEnvelopes: map[string]*GraphEnvelope{}}
	c.collectRoleAssignments(data)
	if len(data.BulkRoleAssignments) != 3 {
		t.Fatalf("%d group-scoped assignments, want 3", len(data.BulkRoleAssignments))
	}
	for _, b := range data.BulkRoleAssignments {
		if b.PrincipalName != "" || b.PrincipalID == "" {
			t.Errorf("assignment %+v", b)
		}
	}
	if s := n.stats["graph directoryObjects getByIds"]; s == nil || s.errors["403/Authorization_RequestDenied"] == 0 {
		t.Errorf("Graph denial not counted: %+v", s)
	}
}

// TestPrincipalNamesPagedLookup covers a paged getByIds response with a
// directory object that was not asked for: every page is read and the
// object is left out of the names and of the objects kept for az ad sp
// show.
func TestPrincipalNamesPagedLookup(t *testing.T) {
	const other = "00000000-0000-4000-8000-0000000000a9"
	user := `{"@odata.type":"#microsoft.graph.user","id":"` + raUser + `","userPrincipalName":"lab.user@example.com"}`
	group := `{"@odata.type":"#microsoft.graph.group","id":"` + raGroup + `","displayName":"LAB-GROUP01"}`
	sp := `{"@odata.type":"#microsoft.graph.servicePrincipal","id":"` + raSP + `","servicePrincipalNames":["LAB-APP01"]}`
	extra := `{"@odata.type":"#microsoft.graph.servicePrincipal","id":"` + other + `","servicePrincipalNames":["LAB-APP09"]}`
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("$skiptoken") == "" {
			io.WriteString(w, `{"value":[`+user+`,`+group+`],"@odata.nextLink":"`+srv.URL+`/v1.0/directoryObjects/getByIds?$skiptoken=2"}`)
			return
		}
		io.WriteString(w, `{"value":[`+sp+`,`+extra+`]}`)
	}))
	defer srv.Close()

	n := newNativeBackend(nil, quietLogger())
	n.graph = testGraphTransport(t, srv)
	names, ok := n.principalNames(map[string]bool{raUser: true, raGroup: true, raSP: true, raGone: true})
	if !ok {
		t.Fatal("lookup failed")
	}
	want := map[string]string{raUser: "lab.user@example.com", raGroup: "LAB-GROUP01", raSP: "LAB-APP01"}
	if len(names) != len(want) {
		t.Errorf("names %v, want %v", names, want)
	}
	for id, name := range want {
		if names[id] != name {
			t.Errorf("name of %s = %q, want %q", id, names[id], name)
		}
	}
	if _, kept := n.directoryObjects[other]; kept {
		t.Error("object not asked for kept for az ad sp show")
	}
	if s := n.stats["graph directoryObjects getByIds"]; s == nil || s.items != 3 || s.pages != 2 {
		t.Errorf("lookup stats %+v, want 2 pages and 3 requested objects", s)
	}
}

// TestServicePrincipalByApplicationID covers az ad sp show for an
// identifier that is a service principal name (an application ID), not
// an object ID: the principal found by name is read by its object ID.
func TestServicePrincipalByApplicationID(t *testing.T) {
	const appID = "00000000-0000-4000-8000-0000000000b9"
	const objectID = "00000000-0000-4000-8000-0000000000a9"
	var reqs []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1.0/servicePrincipals":
			if f := r.URL.Query().Get("$filter"); f != "servicePrincipalNames/any(c:c eq '"+appID+"')" {
				t.Errorf("filter %q", f)
			}
			io.WriteString(w, `{"value":[{"id":"`+objectID+`","displayName":"LAB-APP09"}]}`)
		case "/v1.0/servicePrincipals/" + objectID:
			io.WriteString(w, `{"@odata.type":"#microsoft.graph.servicePrincipal","id":"`+objectID+`","displayName":"LAB-APP09"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"Request_ResourceNotFound","message":"not found"}}`)
		}
	}))
	defer srv.Close()

	n := newNativeBackend(nil, quietLogger())
	n.graph = testGraphTransport(t, srv)
	out, handled, err := n.serveTenant("ad sp show --id " + appID)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	var sp struct {
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(out, &sp); err != nil || sp.DisplayName != "LAB-APP09" {
		t.Errorf("service principal %s (err %v)", out, err)
	}
	if want := []string{"GET /v1.0/servicePrincipals", "GET /v1.0/servicePrincipals/" + objectID}; !slices.Equal(reqs, want) {
		t.Errorf("requests %v, want %v", reqs, want)
	}
}

func TestHybridManagementGroupEntities(t *testing.T) {
	var srv *httptest.Server
	var reqs []string
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r.Method)
		if r.URL.Path != "/providers/Microsoft.Management/getEntities" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		if v := r.URL.Query().Get("api-version"); v != "2021-04-01" {
			t.Errorf("api-version %q", v)
		}
		if cc := r.Header.Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("Cache-Control %q", cc)
		}
		if r.URL.Query().Get("$skiptoken") == "" {
			io.WriteString(w, `{"value":[{"id":"/providers/Microsoft.Management/managementGroups/LAB-MG01","type":"Microsoft.Management/managementGroups",`+
				`"name":"LAB-MG01","properties":{"tenantId":"00000000-0000-4000-8000-0000000000c1","displayName":"LAB MG 01",`+
				`"parent":{"id":"/providers/Microsoft.Management/managementGroups/00000000-0000-4000-8000-0000000000c1"},`+
				`"parentNameChain":["00000000-0000-4000-8000-0000000000c1"],"numberOfDescendants":1}}],`+
				`"nextLink":"`+srv.URL+r.URL.Path+`?api-version=2021-04-01&$skiptoken=2"}`)
			return
		}
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`","type":"/subscriptions","name":"`+nativeTestSub+`",`+
			`"properties":{"tenantId":"00000000-0000-4000-8000-0000000000c1","displayName":"LAB-SUB01",`+
			`"parent":{"id":"/providers/Microsoft.Management/managementGroups/LAB-MG01"}}}]}`)
	}))
	defer srv.Close()

	c := NewClient(nativeTestSub, quietLogger())
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	data := &SubscriptionData{}
	c.collectManagementGroupEntities(data)
	if !slices.Equal(reqs, []string{http.MethodPost, http.MethodGet}) {
		t.Errorf("requests %v, want POST then GET for the next page", reqs)
	}
	e := data.ManagementGroupEntities
	if len(e) != 2 {
		t.Fatalf("%d entities, want 2", len(e))
	}
	if e[0].DisplayName != "LAB MG 01" || e[0].TenantID != "00000000-0000-4000-8000-0000000000c1" ||
		!strings.HasSuffix(e[0].Parent.ID, "0000000000c1") || len(e[0].ParentNameChain) != 1 || e[0].NumberOfDescendants != 1 {
		t.Errorf("management group entity %+v", e[0])
	}
	if e[1].Type != "/subscriptions" || e[1].DisplayName != "LAB-SUB01" {
		t.Errorf("subscription entity %+v", e[1])
	}
}

func TestServeTenantLeavesOtherCommands(t *testing.T) {
	n := newNativeBackend(nil, quietLogger())
	for _, cmd := range []string{"ad sp show --id lab-app-name", "account tenant list", "ad sp show --id " + raSP + " --query x"} {
		if _, ok, _ := n.serveTenant(cmd); ok {
			t.Errorf("%q answered natively", cmd)
		}
	}
	var none *nativeBackend
	if _, ok, _ := none.serveTenant("account management-group entities list"); ok {
		t.Error("nil backend answered")
	}
}
