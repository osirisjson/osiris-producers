// native_test.go - Tests for the OSIRIS JSON Microsoft Azure producer
// native acquisition path: ARM wire to Azure CLI shape conversion, az
// command routing, ARM paging and nextLink safety, the hybrid client
// hook and every Microsoft Entra ID token flow.

package azure

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

// testAPIVersion is the api-version used by transport tests.
const testAPIVersion = "2025-07-01"

// nativeTestSub is the synthetic test subscription.
const nativeTestSub = "00000000-0000-1000-8000-000000000001"

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestAZShape(t *testing.T) {
	wire := []json.RawMessage{json.RawMessage(`{
		"id": "/subscriptions/` + nativeTestSub + `/resourceGroups/LAB-RG/providers/Microsoft.Network/networkInterfaces/LAB-NIC01",
		"name": "LAB-NIC01",
		"type": "Microsoft.Network/networkInterfaces",
		"properties": {
			"provisioningState": "Succeeded",
			"name": "ignored, top level wins",
			"enableIPForwarding": true,
			"ipConfigurations": [{
				"id": "/subscriptions/` + nativeTestSub + `/resourceGroups/LAB-RG/providers/Microsoft.Network/networkInterfaces/LAB-NIC01/ipConfigurations/ipconfig1",
				"name": "ipconfig1",
				"properties": {"privateIPAddress": "192.0.2.10", "subnet": {"id": "/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG-NET/providers/Microsoft.Network/virtualNetworks/LAB-VNET/subnets/LAB-SNET"}}
			}],
			"dnsSettings": {"dnsServers": []},
			"big": 12345678901234567890
		}
	}`)}
	got, err := azShape(wire)
	if err != nil {
		t.Fatal(err)
	}
	var m []map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	o := m[0]
	if _, ok := o["properties"]; ok {
		t.Error("properties not hoisted")
	}
	if o["name"] != "LAB-NIC01" || o["provisioningState"] != "Succeeded" || o["resourceGroup"] != "LAB-RG" {
		t.Errorf("top-level members wrong: %v", o)
	}
	ipc := o["ipConfigurations"].([]any)[0].(map[string]any)
	if ipc["privateIPAddress"] != "192.0.2.10" || ipc["resourceGroup"] != "LAB-RG" {
		t.Errorf("sub-resource not flattened: %v", ipc)
	}
	if _, ok := ipc["subnet"].(map[string]any)["resourceGroup"]; ok {
		t.Error("bare reference must not gain resourceGroup")
	}
	if !strings.Contains(string(got), `"big":12345678901234567890`) {
		t.Error("number not preserved verbatim")
	}
}

// TestAZShapeDecodesLikeCLI checks that a wire object, once shaped,
// decodes into the DTOs exactly as the Azure CLI output does.
func TestAZShapeDecodesLikeCLI(t *testing.T) {
	cases := []struct {
		name, wire, cli string
		dest            func() any
	}{
		{
			name: "subnet",
			wire: `{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG-NET/providers/Microsoft.Network/virtualNetworks/LAB-VNET/subnets/LAB-SNET","name":"LAB-SNET",
				"properties":{"provisioningState":"Succeeded","addressPrefix":"192.0.2.0/26",
				"networkSecurityGroup":{"id":"/n"},"routeTable":{"id":"/r"},"natGateway":{"id":"/g"},
				"delegations":[{"id":"/d","name":"del","properties":{"serviceName":"Microsoft.Web/serverFarms"}}],
				"serviceEndpoints":[{"service":"Microsoft.Storage","locations":["westeurope"]}]}}`,
			cli: `{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG-NET/providers/Microsoft.Network/virtualNetworks/LAB-VNET/subnets/LAB-SNET","name":"LAB-SNET",
				"resourceGroup":"LAB-RG-NET","provisioningState":"Succeeded","addressPrefix":"192.0.2.0/26",
				"networkSecurityGroup":{"id":"/n"},"routeTable":{"id":"/r"},"natGateway":{"id":"/g"},
				"delegations":[{"id":"/d","name":"del","serviceName":"Microsoft.Web/serverFarms","resourceGroup":"LAB-RG-NET"}],
				"serviceEndpoints":[{"service":"Microsoft.Storage","locations":["westeurope"]}]}`,
			dest: func() any { return &[]Subnet{} },
		},
		{
			name: "route server",
			wire: `{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG-HUB/providers/Microsoft.Network/virtualHubs/LAB-ARS","name":"LAB-ARS",
				"location":"westeurope","kind":"RouteServer","tags":{"env":"lab"},
				"properties":{"provisioningState":"Succeeded","virtualRouterAsn":65515,"virtualRouterIps":["192.0.2.68","192.0.2.69"],
				"hubRoutingPreference":"ExpressRoute","allowBranchToBranchTraffic":true}}`,
			cli: `{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG-HUB/providers/Microsoft.Network/virtualHubs/LAB-ARS","name":"LAB-ARS",
				"location":"westeurope","kind":"RouteServer","tags":{"env":"lab"},"resourceGroup":"LAB-RG-HUB",
				"provisioningState":"Succeeded","virtualRouterAsn":65515,"virtualRouterIps":["192.0.2.68","192.0.2.69"],
				"hubRoutingPreference":"ExpressRoute","allowBranchToBranchTraffic":true}`,
			dest: func() any { return &[]RouteServer{} },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shaped, err := azShape([]json.RawMessage{json.RawMessage(tc.wire)})
			if err != nil {
				t.Fatal(err)
			}
			fromWire, fromCLI := tc.dest(), tc.dest()
			if err := json.Unmarshal(shaped, fromWire); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte("["+tc.cli+"]"), fromCLI); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(fromWire, fromCLI) {
				t.Errorf("decoded differently:\nwire %+v\ncli  %+v", fromWire, fromCLI)
			}
		})
	}
}

func TestMatchNativeOp(t *testing.T) {
	base := "/subscriptions/" + nativeTestSub
	cases := []struct {
		command, path string
		ok            bool
	}{
		{"network nic list", base + "/providers/Microsoft.Network/networkInterfaces", true},
		{"network routeserver list", base + "/providers/Microsoft.Network/virtualHubs", true},
		{"network vnet list --resource-group LAB-RG-NET", base + "/resourceGroups/LAB-RG-NET/providers/Microsoft.Network/virtualNetworks", true},
		{"network vnet subnet list --vnet-name LAB-VNET --resource-group LAB-RG-NET",
			base + "/resourceGroups/LAB-RG-NET/providers/Microsoft.Network/virtualNetworks/LAB-VNET/subnets", true},
		{"network routeserver peering list --routeserver LAB-ARS --resource-group LAB-RG-HUB",
			base + "/resourceGroups/LAB-RG-HUB/providers/Microsoft.Network/virtualHubs/LAB-ARS/bgpConnections", true},
		{"network private-dns link vnet list --zone-name privatelink.example.com --resource-group LAB-RG-DNS",
			base + "/resourceGroups/LAB-RG-DNS/providers/Microsoft.Network/privateDnsZones/privatelink.example.com/virtualNetworkLinks", true},
		{"network vnet list", "", false},                                               // az form without -g stays on the CLI
		{"network nic list --resource-group LAB-RG", "", false},                        // unexpected flag
		{"network vnet list --resource-group LAB-A --resource-group LAB-B", "", false}, // repeated flag
		{"monitor diagnostic-settings list --resource LAB-KV01", "", false},            // not an ARM ID
		{"monitor diagnostic-settings list --resource " + base + "/resourceGroups/LAB-RG/providers/Microsoft.KeyVault/vaults/LAB-KV01",
			base + "/resourceGroups/LAB-RG/providers/Microsoft.KeyVault/vaults/LAB-KV01/providers/Microsoft.Insights/diagnosticSettings", true},
		{"resource show --ids " + base + "/resourceGroups/LAB-RG/providers/Microsoft.Network/dnsResolvers/LAB-DNSR01",
			base + "/resourceGroups/LAB-RG/providers/Microsoft.Network/dnsResolvers/LAB-DNSR01", true},
		{"resource show --ids " + base + "/resourceGroups/LAB-RG/providers/Microsoft.Storage/storageAccounts/labst01", "", false}, // type not migrated
		{"network nic show-effective-route-table --name LAB-NIC01 --resource-group LAB-RG", "", false},
	}
	for _, tc := range cases {
		_, path, ok := matchNativeOp(tc.command, nativeTestSub)
		if ok != tc.ok || path != tc.path {
			t.Errorf("%q: got (%q, %v), want (%q, %v)", tc.command, path, ok, tc.path, tc.ok)
		}
	}
}

// staticCred is a fixed bearer token for ARM transport tests.
type staticCred struct{ calls atomic.Int32 }

func (s *staticCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	s.calls.Add(1)
	return azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func testTransport(t *testing.T, srv *httptest.Server) *armTransport {
	t.Helper()
	tr, err := newARMTransport(&staticCred{}, &arm.ClientOptions{ClientOptions: policy.ClientOptions{
		Cloud: cloud.Configuration{
			ActiveDirectoryAuthorityHost: srv.URL,
			Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
				cloud.ResourceManager: {Endpoint: srv.URL, Audience: "https://management.example.com"},
			},
		},
		Transport: srv.Client(),
		Retry:     policy.RetryOptions{MaxRetries: -1},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestARMListPaging(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("missing bearer token")
		}
		if r.URL.Query().Get("api-version") != testAPIVersion {
			t.Errorf("api-version = %q", r.URL.Query().Get("api-version"))
		}
		switch r.URL.Query().Get("page") {
		case "":
			io.WriteString(w, `{"value":[{"id":"/a"},{"id":"/b"}],"nextLink":"`+srv.URL+r.URL.Path+`?api-version=`+testAPIVersion+`&page=2"}`)
		case "2":
			io.WriteString(w, `{"value":[{"id":"/c"}]}`)
		}
	}))
	defer srv.Close()
	items, pages, err := testTransport(t, srv).list(context.Background(), "/subscriptions/00000000-0000-1000-8000-000000000001/providers/Microsoft.Network/networkInterfaces", testAPIVersion)
	if err != nil {
		t.Fatal(err)
	}
	if pages != 2 || len(items) != 3 {
		t.Errorf("pages=%d items=%d, want 2 and 3", pages, len(items))
	}
}

func TestARMListRejectsForeignNextLink(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"value":[{"id":"/a"}],"nextLink":"https://attacker.example.com/next"}`)
	}))
	defer srv.Close()
	_, _, err := testTransport(t, srv).list(context.Background(), "/subscriptions/00000000-0000-1000-8000-000000000001/x", testAPIVersion)
	if err == nil || !strings.Contains(err.Error(), "not the ARM endpoint") {
		t.Fatalf("foreign nextLink accepted: %v", err)
	}
}

func TestARMListNotFound(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"ResourceGroupNotFound","message":"not found"}}`)
	}))
	defer srv.Close()
	_, _, err := testTransport(t, srv).list(context.Background(), "/subscriptions/00000000-0000-1000-8000-000000000001/x", testAPIVersion)
	if !isNotFound(err) {
		t.Fatalf("want 404 error, got %v", err)
	}
}

// TestHybridQueryInto checks that a migrated command is answered from
// ARM (DTOs from the shaped JSON, raw store from the wire JSON), a
// filtered command keeps only matching items, and any other command
// still goes to the Azure CLI.
func TestHybridQueryInto(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/networkInterfaces"):
			io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/Microsoft.Network/networkInterfaces/LAB-NIC01",
				"name":"LAB-NIC01","properties":{"enableIPForwarding":true,"provisioningState":"Succeeded"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/virtualHubs"):
			io.WriteString(w, `{"value":[{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG/providers/Microsoft.Network/virtualHubs/LAB-ARS","name":"LAB-ARS","kind":"RouteServer","properties":{}},
				{"id":"/subscriptions/00000000-0000-1000-8000-000000000001/resourceGroups/LAB-RG/providers/Microsoft.Network/virtualHubs/LAB-VWAN-HUB","name":"LAB-VWAN-HUB","properties":{}}]}`)
		default:
			t.Errorf("unexpected ARM request %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	var azCalls []string
	c := NewClient(nativeTestSub, quietLogger())
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.raw = newRawStore()
	c.azExec = func(args []string) ([]byte, string, error) {
		azCalls = append(azCalls, strings.Join(args, " "))
		return []byte(`[]`), "", nil
	}

	var nics []NetworkInterface
	if err := c.queryInto("network nic list", &nics); err != nil {
		t.Fatal(err)
	}
	if len(nics) != 1 || !nics[0].EnableIPForwarding || nics[0].ResourceGroup != "LAB-RG" || nics[0].ProvisioningState != "Succeeded" {
		t.Errorf("NIC not decoded from shaped JSON: %+v", nics)
	}
	body, ok := c.raw.m[armKey(nics[0].ID)]
	if !ok || !strings.Contains(string(body.body), `"properties"`) {
		t.Errorf("raw store does not hold the ARM wire body: %s", body.body)
	}

	var servers []RouteServer
	if err := c.queryInto("network routeserver list", &servers); err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Name != "LAB-ARS" {
		t.Errorf("route server filter: %+v", servers)
	}

	var namespaces []map[string]any
	if err := c.queryInto("network nic list-effective-nsg --name LAB-NIC01 --resource-group LAB-RG", &namespaces); err != nil {
		t.Fatal(err)
	}
	if len(azCalls) != 1 || !strings.HasPrefix(azCalls[0], "network nic list-effective-nsg") {
		t.Errorf("unmigrated command not sent to the CLI: %v", azCalls)
	}
}

func TestHybridServeREST(t *testing.T) {
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.Query().Get("api-version"))
		io.WriteString(w, `{"value":[{"name":"LAB-ITEM","properties":{"privateIPAddress":"192.0.2.70"}}]}`)
	}))
	defer srv.Close()
	n := newNativeBackend(testTransport(t, srv), quietLogger())
	rg := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/"
	served := []struct{ family, url string }{
		{"rest tenants", "/tenants?api-version=2022-12-01"},
		{"rest resources", "/subscriptions/" + nativeTestSub + "/resources?api-version=2021-04-01&$expand=createdTime,changedTime,provisioningState"},
		{"rest sql databases", rg + "Microsoft.Sql/servers/LAB-SQL/databases?api-version=2023-08-01&$expand=createdTime"},
		{"rest aks agentPools", rg + "Microsoft.ContainerService/managedClusters/LAB-AKS/agentPools?api-version=2024-09-01"},
		{"rest virtualHubs/ipConfigurations", rg + "Microsoft.Network/virtualHubs/LAB-ARS/ipConfigurations?api-version=" + routeServerIPConfigAPIVersion},
	}
	for _, c := range served {
		out, ok, err := n.serveREST([]string{"rest", "--method", "GET", "--url", c.url})
		if err != nil || !ok || !strings.Contains(string(out), `"value":[`) || !strings.Contains(string(out), "192.0.2.70") {
			t.Errorf("%s: ok=%v err=%v out=%s", c.family, ok, err, out)
		}
		if s := n.stats[c.family]; s == nil || s.calls != 1 {
			t.Errorf("%s not counted: %+v", c.family, s)
		}
	}
	for i, p := range paths {
		u, _ := url.Parse(served[i].url)
		if want := u.Path + "?" + u.Query().Get("api-version"); p != want {
			t.Errorf("request %d: %s, want %s (path and api-version kept)", i, p, want)
		}
	}
	for _, args := range [][]string{
		{"rest", "--method", "GET", "--url", "/providers/Microsoft.Management/getEntities?api-version=2020-05-01"},
		{"rest", "--method", "POST", "--url", "/tenants?api-version=2022-12-01"},
		{"rest", "--method", "GET", "--url", "https://management.example.com/tenants?api-version=2022-12-01"},
	} {
		if _, ok, _ := n.serveREST(args); ok {
			t.Errorf("served %v only listed ARM GET paths are migrated", args)
		}
	}
}

func TestNewNativeBackendFromEnv(t *testing.T) {
	defer func(f func(string) string) { envLookup = f }(envLookup)
	for _, mode := range []string{"", "az"} {
		envLookup = func(k string) string {
			if k == envAcquisition {
				return mode
			}
			return ""
		}
		if n, err := newNativeBackendFromEnv(quietLogger()); n != nil || err != nil {
			t.Errorf("mode %q: want nil backend, got %v %v", mode, n, err)
		}
	}
	envLookup = func(k string) string {
		if k == envAcquisition {
			return "sdk-everything"
		}
		return ""
	}
	if _, err := newNativeBackendFromEnv(quietLogger()); err == nil {
		t.Error("unknown acquisition mode accepted")
	}
}

func TestNewNativeCredentialInputs(t *testing.T) {
	defer func(f func(string) string) { envLookup = f }(envLookup)
	envLookup = func(k string) string {
		if k == "AZURE_CLIENT_SECRET" {
			return "changeme"
		}
		return ""
	}
	cases := []struct{ method, want string }{
		{"azurecli", "unknown authentication method"},
		{authClientSecret, "requires AZURE_TENANT_ID, AZURE_CLIENT_ID"},
		{authWorkloadIdentity, "AZURE_FEDERATED_TOKEN_FILE"},
	}
	for _, tc := range cases {
		_, err := newNativeCredential(tc.method)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.method, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "changeme") {
			t.Errorf("error leaks the secret value: %v", err)
		}
	}
	if c, err := newNativeCredential(authManagedIdentity); err != nil || c == nil {
		t.Errorf("managed identity needs no input: %v", err)
	}
}

// tokenServer serves the identity platform endpoints for flow tests.
func tokenServer(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, entraClient) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(h))
	t.Cleanup(srv.Close)
	return srv, entraClient{authority: srv.URL, tenant: "00000000-0000-2000-8000-00000000000a", http: srv.Client()}
}

var armScope = policy.TokenRequestOptions{Scopes: []string{"https://management.example.com/.default"}}

func TestClientSecretCredential(t *testing.T) {
	var calls atomic.Int32
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		r.ParseForm()
		if !strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") || r.Form.Get("grant_type") != "client_credentials" ||
			r.Form.Get("client_secret") != "secret" || r.Form.Get("scope") != armScope.Scopes[0] {
			t.Errorf("bad request %s %v", r.URL.Path, r.Form)
		}
		io.WriteString(w, `{"access_token":"test","expires_in":3600}`)
	})
	c := newClientSecretCredential("t", "client", "secret")
	entra.method = authClientSecret
	c.entra = entra
	for i := 0; i < 2; i++ {
		tok, err := c.GetToken(context.Background(), armScope)
		if err != nil || tok.Token != "test" || time.Until(tok.ExpiresOn) < 50*time.Minute {
			t.Fatalf("token %+v err %v", tok, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("token not cached: %d requests", calls.Load())
	}
}

func TestTokenErrorCarriesCodeNotSecret(t *testing.T) {
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: 1"}`)
	})
	c := newClientSecretCredential("t", "client", "changeme")
	entra.method = authClientSecret
	c.entra = entra
	_, err := c.GetToken(context.Background(), armScope)
	var ae *AuthError
	if !errors.As(err, &ae) || ae.Code != "invalid_client" {
		t.Fatalf("want AuthError invalid_client, got %v", err)
	}
	if strings.Contains(err.Error(), "changeme") || strings.Contains(err.Error(), "Trace ID") {
		t.Errorf("error message: %v", err)
	}
}

func testCertificatePEM(t *testing.T) ([]byte, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "TEST-SPN"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(key)
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})...)
	return out, cert
}

func TestClientCertificateCredential(t *testing.T) {
	pemData, cert := testCertificatePEM(t)
	var endpoint string
	srv, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_assertion_type") != jwtBearerAssertion || r.Form.Get("client_secret") != "" {
			t.Errorf("bad form %v", r.Form)
		}
		parts := strings.Split(r.Form.Get("client_assertion"), ".")
		if len(parts) != 3 {
			t.Fatalf("assertion is not a JWT")
		}
		var header, claims map[string]any
		h, _ := base64.RawURLEncoding.DecodeString(parts[0])
		c, _ := base64.RawURLEncoding.DecodeString(parts[1])
		json.Unmarshal(h, &header)
		json.Unmarshal(c, &claims)
		sum := sha256.Sum256(cert.Raw)
		_, sha1Thumbprint := header["x5t"]
		if header["alg"] != "PS256" || header["x5t#S256"] != base64.RawURLEncoding.EncodeToString(sum[:]) || sha1Thumbprint {
			t.Errorf("header %v", header)
		}
		if claims["aud"] != endpoint || claims["iss"] != "client" || claims["sub"] != "client" {
			t.Errorf("claims %v", claims)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		pss := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
		if err := rsa.VerifyPSS(cert.PublicKey.(*rsa.PublicKey), crypto.SHA256, digest[:], sig, pss); err != nil {
			t.Errorf("signature: %v", err)
		}
		io.WriteString(w, `{"access_token":"test","expires_in":"3600"}`)
	})
	_ = srv
	c, err := newClientCertificateCredential("t", "client", pemData)
	if err != nil {
		t.Fatal(err)
	}
	entra.method = authClientCertificate
	c.entra = entra
	endpoint = entra.endpoint("token")
	if tok, err := c.GetToken(context.Background(), armScope); err != nil || tok.Token != "test" {
		t.Fatalf("token %+v err %v", tok, err)
	}
}

func TestParseCertificatePEMRejects(t *testing.T) {
	pemData, _ := testCertificatePEM(t)
	certOnly := pemData[:strings.Index(string(pemData), "-----BEGIN PRIVATE KEY")]
	if _, _, err := parseCertificatePEM(certOnly); err == nil {
		t.Error("PEM without key accepted")
	}
	enc := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1}})
	if _, _, err := parseCertificatePEM(enc); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Errorf("encrypted key: %v", err)
	}
	other, _ := testCertificatePEM(t)
	keyOnly := pemData[strings.Index(string(pemData), "-----BEGIN PRIVATE KEY"):]
	mismatch := append(append([]byte(nil), other[:strings.Index(string(other), "-----BEGIN PRIVATE KEY")]...), keyOnly...)
	if _, _, err := parseCertificatePEM(mismatch); err == nil {
		t.Error("certificate not matching the key accepted")
	}
}

func TestWorkloadIdentityCredential(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_assertion") != "secret" || r.Form.Get("client_assertion_type") != jwtBearerAssertion {
			t.Errorf("bad form %v", r.Form)
		}
		io.WriteString(w, `{"access_token":"test","expires_in":3600}`)
	})
	c := newWorkloadIdentityCredential("t", "client", file)
	entra.method = authWorkloadIdentity
	c.entra = entra
	if tok, err := c.GetToken(context.Background(), armScope); err != nil || tok.Token != "test" {
		t.Fatalf("token %+v err %v", tok, err)
	}
}

func TestManagedIdentityCredential(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	cases := []struct {
		name, header string
		check        func(r *http.Request) bool
	}{
		{"imds", "", func(r *http.Request) bool {
			return r.Header.Get("Metadata") == "true" && r.URL.Query().Get("api-version") == "2018-02-01"
		}},
		{"app service", "test", func(r *http.Request) bool {
			return r.Header.Get("X-IDENTITY-HEADER") == "test" && r.URL.Query().Get("api-version") == "2019-08-01"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if !tc.check(r) || q.Get("resource") != "https://management.example.com" || q.Get("client_id") != "uami" {
					t.Errorf("bad request %v %v", r.Header, q)
				}
				io.WriteString(w, `{"access_token":"test","expires_on":"`+big.NewInt(exp).String()+`"}`)
			}))
			defer srv.Close()
			m := &managedIdentityCredential{clientID: "uami", endpoint: srv.URL, header: tc.header, http: srv.Client()}
			tok, err := m.GetToken(context.Background(), armScope)
			if err != nil || tok.Token != "test" || tok.ExpiresOn.Unix() != exp {
				t.Fatalf("token %+v err %v", tok, err)
			}
		})
	}
}

func memoryStore(t *testing.T) *signInStore {
	t.Helper()
	return &signInStore{path: filepath.Join(t.TempDir(), "azure", "signin.json")}
}

func always() bool { return true }

func TestDeviceCodeSignIn(t *testing.T) {
	var polls, refreshes atomic.Int32
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_id") != azureCLIClientID {
			t.Errorf("client_id = %q, want the Azure CLI public client", r.Form.Get("client_id"))
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/devicecode"):
			if !strings.Contains(r.Form.Get("scope"), "offline_access") {
				t.Errorf("no offline_access scope")
			}
			io.WriteString(w, `{"device_code":"test","message":"go to example.com and enter TEST","interval":0,"expires_in":60}`)
		case r.Form.Get("grant_type") == "refresh_token":
			refreshes.Add(1)
			io.WriteString(w, `{"access_token":"test-2","refresh_token":"secret-2","expires_in":3600}`)
		case polls.Add(1) == 1:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"authorization_pending"}`)
		default:
			io.WriteString(w, `{"access_token":"test","refresh_token":"secret","expires_in":3600}`)
		}
	})
	var prompted string
	c := newInteractiveCredential(authDeviceCode, "", "", deviceCodeFlow(func(m string) { prompted = m }, time.Millisecond), nil, always)
	entra.method, entra.tenant = authDeviceCode, "organizations"
	c.entra = entra
	tok, err := c.GetToken(context.Background(), armScope)
	if err != nil || tok.Token != "test" || prompted == "" || polls.Load() != 2 {
		t.Fatalf("token %+v err %v prompted %q polls %d", tok, err, prompted, polls.Load())
	}
	// Another scope reuses the refresh token instead of prompting.
	prompted = ""
	tok, err = c.GetToken(context.Background(), policy.TokenRequestOptions{Scopes: []string{"https://graph.example.com/.default"}})
	if err != nil || tok.Token != "test-2" || prompted != "" || refreshes.Load() != 1 {
		t.Fatalf("refresh: token %+v err %v prompted %q", tok, err, prompted)
	}
}

func TestDeviceCodeDenied(t *testing.T) {
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/devicecode") {
			io.WriteString(w, `{"device_code":"test","message":"m","interval":0}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"access_denied","error_description":"denied"}`)
	})
	c := newInteractiveCredential(authDeviceCode, "", "", deviceCodeFlow(func(string) {}, time.Millisecond), nil, always)
	entra.method = authDeviceCode
	c.entra = entra
	_, err := c.GetToken(context.Background(), armScope)
	var ae *AuthError
	if !errors.As(err, &ae) || ae.Code != "access_denied" {
		t.Fatalf("want access_denied, got %v", err)
	}
}

// TestBrowserSignIn drives the authorization code flow: the fake
// browser follows the authorize URL to the loopback redirect, and the
// token request must carry the code, the redirect and a PKCE verifier
// matching the challenge.
func TestBrowserSignIn(t *testing.T) {
	var challenge string
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		verifier := r.Form.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "test" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != challenge ||
			!strings.HasPrefix(r.Form.Get("redirect_uri"), "http://localhost:") {
			t.Errorf("bad token request %v", r.Form)
		}
		io.WriteString(w, `{"access_token":"test","refresh_token":"secret","expires_in":3600}`)
	})
	defer func(f func(string) error) { openURL = f }(openURL)
	openURL = func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		if !strings.HasSuffix(u.Path, "/oauth2/v2.0/authorize") || q.Get("code_challenge_method") != "S256" ||
			q.Get("client_id") != azureCLIClientID || q.Get("response_type") != "code" {
			t.Errorf("bad authorize URL %s", raw)
		}
		challenge = q.Get("code_challenge")
		go func() {
			cb := q.Get("redirect_uri") + "/?code=test&state=" + url.QueryEscape(q.Get("state"))
			cb = strings.Replace(cb, "localhost", "127.0.0.1", 1)
			if resp, err := http.Get(cb); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	store := memoryStore(t)
	c := newInteractiveCredential(authBrowser, "", "", browserFlow, store, always)
	entra.method = authBrowser
	c.entra = entra
	tok, err := c.GetToken(context.Background(), armScope)
	if err != nil || tok.Token != "test" {
		t.Fatalf("token %+v err %v", tok, err)
	}
	si, err := store.load()
	if err != nil || si.RefreshToken != "secret" || si.ClientID != azureCLIClientID || si.Tenant != entra.tenant {
		t.Fatalf("sign-in not saved: %+v %v", si, err)
	}
}

func TestBrowserSignInStateMismatch(t *testing.T) {
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("token endpoint must not be called")
	})
	defer func(f func(string) error) { openURL = f }(openURL)
	openURL = func(raw string) error {
		u, _ := url.Parse(raw)
		go func() {
			cb := strings.Replace(u.Query().Get("redirect_uri"), "localhost", "127.0.0.1", 1) + "/?code=test&state=forged"
			if resp, err := http.Get(cb); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	c := newInteractiveCredential(authBrowser, "", "", browserFlow, nil, always)
	entra.method = authBrowser
	c.entra = entra
	if _, err := c.GetToken(context.Background(), armScope); err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("forged state accepted: %v", err)
	}
}

// TestSavedSignInIsReused checks that a later run redeems the saved
// refresh token without prompting, stores the rotated one and that an
// unattended run without a valid sign-in fails instead of waiting.
func TestSavedSignInIsReused(t *testing.T) {
	store := memoryStore(t)
	if err := store.save(signIn{Tenant: "00000000-0000-2000-8000-00000000000a", ClientID: azureCLIClientID, RefreshToken: "secret"}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(store.path)
		if info.Mode().Perm() != 0o600 {
			t.Errorf("sign-in file mode %o, want 600", info.Mode().Perm())
		}
	}
	valid := true
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if !strings.Contains(r.URL.Path, "/00000000-0000-2000-8000-00000000000a/") {
			t.Errorf("saved tenant not used: %s", r.URL.Path)
		}
		if r.Form.Get("grant_type") != "refresh_token" || !valid {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		io.WriteString(w, `{"access_token":"test","refresh_token":"secret-2","expires_in":3600}`)
	})
	flowCalled := false
	flow := func(context.Context, entraClient, string, string) (tokenResponse, error) {
		flowCalled = true
		return tokenResponse{}, errors.New("must not prompt")
	}
	c := newInteractiveCredential(authBrowser, "", "", flow, store, func() bool { return false })
	if c.entra.tenant != "00000000-0000-2000-8000-00000000000a" {
		t.Fatalf("tenant from sign-in file not used: %q", c.entra.tenant)
	}
	entra.method, entra.tenant = authBrowser, c.entra.tenant
	c.entra = entra
	if tok, err := c.GetToken(context.Background(), armScope); err != nil || tok.Token != "test" || flowCalled {
		t.Fatalf("token %+v err %v prompted %v", tok, err, flowCalled)
	}
	if si, _ := store.load(); si.RefreshToken != "secret-2" {
		t.Errorf("rotated refresh token not saved: %+v", si)
	}

	valid = false
	c2 := newInteractiveCredential(authBrowser, "", "", flow, store, func() bool { return false })
	c2.entra = entra
	_, err := c2.GetToken(context.Background(), armScope)
	var ae *AuthError
	if !errors.As(err, &ae) || ae.Code != "not_signed_in" || flowCalled {
		t.Fatalf("unattended run without sign-in: %v prompted %v", err, flowCalled)
	}
}

func TestSignInStoreRejectsOpenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	store := memoryStore(t)
	if err := store.save(signIn{ClientID: azureCLIClientID, RefreshToken: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.load(); err == nil || !strings.Contains(err.Error(), "other users") {
		t.Fatalf("world-readable sign-in accepted: %v", err)
	}
	if err := store.remove(); err != nil {
		t.Fatal(err)
	}
	if err := store.remove(); err != nil {
		t.Fatalf("removing a missing sign-in: %v", err)
	}
}

// TestHybridUsesResolvedSubscriptionID checks that a subscription given
// by display name (as az accepts) is replaced by the GUID from az
// account show in native ARM paths, and that a non-GUID is never sent.
func TestHybridUsesResolvedSubscriptionID(t *testing.T) {
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		io.WriteString(w, `{"value":[]}`)
	}))
	defer srv.Close()
	c := NewClient("LAB-SUB-NAME", quietLogger())
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())

	var nics []NetworkInterface
	if err := c.queryInto("network nic list", &nics); err == nil || !strings.Contains(err.Error(), "not a subscription ID") {
		t.Fatalf("display name sent to ARM: err=%v paths=%v", err, paths)
	}
	if len(paths) != 0 {
		t.Fatalf("ARM called with a display name: %v", paths)
	}

	c.armSubscriptionID = nativeTestSub
	if err := c.queryInto("network nic list", &nics); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || !strings.HasPrefix(paths[0], "/subscriptions/"+nativeTestSub+"/") {
		t.Fatalf("resolved GUID not used: %v", paths)
	}
}

func TestIsGUID(t *testing.T) {
	for s, want := range map[string]bool{
		nativeTestSub:                          true,
		"LAB-SUB-NAME":                         false,
		"00000000-0000-1000-8000":              false,
		"0000000g-0000-1000-8000-000000000001": false,
	} {
		if isGUID(s) != want {
			t.Errorf("isGUID(%q) = %v", s, !want)
		}
	}
}

// TestNativeOpsHaveAPIVersions checks that every migrated command pins
// a dated ARM api-version.
func TestNativeOpsHaveAPIVersions(t *testing.T) {
	for _, op := range nativeOps {
		v := op.apiVersion
		if _, err := time.Parse("2006-01-02", strings.TrimSuffix(v, "-preview")); err != nil {
			t.Errorf("%s: api-version %q is not a dated version", op.words, v)
		}
	}
}

func TestEffectiveAuthMethod(t *testing.T) {
	for in, want := range map[string]string{
		"":                 "browser (user sign-in saved by azure login)",
		"device-code":      "device-code (user sign-in saved by azure login)",
		" Client-Secret ":  "client-secret",
		"managed-identity": "managed-identity",
	} {
		if got := effectiveAuthMethod(in); got != want {
			t.Errorf("effectiveAuthMethod(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestInteractiveSignInIgnoresServicePrincipalEnv: service principal
// variables left in the environment must not change the client or the
// tenant of browser and device code sign-in.
func TestInteractiveSignInIgnoresServicePrincipalEnv(t *testing.T) {
	defer func(f func(string) string) { envLookup = f }(envLookup)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	spn := map[string]string{
		"AZURE_TENANT_ID":     "00000000-0000-1000-8000-000000000014",
		"AZURE_CLIENT_ID":     "00000000-0000-1000-8000-000000000015",
		"AZURE_CLIENT_SECRET": "changeme",
	}
	envLookup = func(k string) string { return spn[k] }
	for _, m := range []string{"", authBrowser, authDeviceCode} {
		cred, err := newNativeCredential(m)
		if err != nil {
			t.Fatalf("%q: %v", m, err)
		}
		ic, ok := cred.(*interactiveCredential)
		if !ok {
			t.Fatalf("%q: got %T", m, cred)
		}
		if ic.clientID != azureCLIClientID {
			t.Errorf("%q: client %q, want the Azure CLI client", m, ic.clientID)
		}
		if strings.Contains(ic.entra.authority, spn["AZURE_TENANT_ID"]) || ic.entra.tenant == spn["AZURE_TENANT_ID"] {
			t.Errorf("%q: service principal tenant used for user sign-in", m)
		}
	}
	spn[envInteractiveClient] = "00000000-0000-1000-8000-000000000016"
	cred, err := newNativeCredential(authBrowser)
	if err != nil {
		t.Fatal(err)
	}
	if got := cred.(*interactiveCredential).clientID; got != spn[envInteractiveClient] {
		t.Errorf("override client %q, want %q", got, spn[envInteractiveClient])
	}
}

// TestHybridComputeStorageRequests checks that each migrated top-level
// list of batch 1 sends the request the Azure CLI sends (path and
// api-version), and that az keyvault list reads vaults, then managed
// HSMs.
func TestHybridComputeStorageRequests(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := r.URL.Path + "?api-version=" + r.URL.Query().Get("api-version")
		if f := r.URL.Query().Get("$filter"); f != "" {
			req += "&$filter=" + f
		}
		got = append(got, req)
		name := "LAB-" + strings.ToUpper(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/X/y/`+name+`","name":"`+name+`","properties":{"provisioningState":"Succeeded"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	sub := "/subscriptions/" + nativeTestSub
	tests := []struct {
		command string
		want    []string
		items   int
	}{
		{"vm list", []string{sub + "/providers/Microsoft.Compute/virtualMachines?api-version=2026-04-01"}, 1},
		{"vmss list", []string{sub + "/providers/Microsoft.Compute/virtualMachineScaleSets?api-version=2024-11-01"}, 1},
		{"vm availability-set list", []string{sub + "/providers/Microsoft.Compute/availabilitySets?api-version=2025-04-01"}, 1},
		{"snapshot list", []string{sub + "/providers/Microsoft.Compute/snapshots?api-version=2025-01-02"}, 1},
		{"storage account list", []string{sub + "/providers/Microsoft.Storage/storageAccounts?api-version=2025-08-01"}, 1},
		{"keyvault list", []string{
			sub + "/resources?api-version=2015-11-01&$filter=resourceType eq 'Microsoft.KeyVault/vaults'",
			sub + "/providers/Microsoft.KeyVault/managedHSMs?api-version=2026-02-01",
		}, 2},
		{"acr list", []string{sub + "/providers/Microsoft.ContainerRegistry/registries?api-version=2026-03-01-preview"}, 1},
		{"identity list", []string{sub + "/providers/Microsoft.ManagedIdentity/userAssignedIdentities?api-version=2025-05-31-preview"}, 1},
	}
	for _, tt := range tests {
		got = nil
		var items []map[string]any
		if err := c.queryInto(tt.command, &items); err != nil {
			t.Fatalf("%s: %v", tt.command, err)
		}
		if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
			t.Errorf("%s requests:\n%s\nwant:\n%s", tt.command, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
		if len(items) != tt.items || items[0]["provisioningState"] != "Succeeded" || items[0]["resourceGroup"] != "LAB-RG" {
			t.Errorf("%s: az-shaped items %v", tt.command, items)
		}
		if s := c.native.stats[tt.command]; s == nil || s.calls != 1 || s.items != tt.items || s.pages != len(tt.want) {
			t.Errorf("%s stats %+v", tt.command, s)
		}
	}
}

// TestStorageAccountRenames shapes an ARM storage account the way az
// storage account list prints it, so the existing DTO decodes it.
func TestStorageAccountRenames(t *testing.T) {
	wire := json.RawMessage(`{"id":"/subscriptions/` + nativeTestSub + `/resourceGroups/LAB-RG/providers/Microsoft.Storage/storageAccounts/labstorage01","name":"labstorage01",
	"properties":{"supportsHttpsTrafficOnly":true,"isNfsV3Enabled":true,"isSftpEnabled":true,"isLocalUserEnabled":true,
	"networkAcls":{"defaultAction":"Deny","bypass":"AzureServices",
	"ipRules":[{"value":"192.0.2.10","action":"Allow"}],
	"virtualNetworkRules":[{"id":"/subscriptions/` + nativeTestSub + `/resourceGroups/LAB-RG/providers/Microsoft.Network/virtualNetworks/LAB-VNET/subnets/LAB-SNET","action":"Allow","state":"Succeeded"}]}}}`)
	shaped, err := azShapeRenamed([]json.RawMessage{wire}, storageAccountRenames)
	if err != nil {
		t.Fatal(err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(shaped, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"supportsHttpsTrafficOnly", "networkAcls", "isNfsV3Enabled"} {
		if _, ok := raw[0][k]; ok {
			t.Errorf("ARM name %q left in az-shaped output", k)
		}
	}
	nrs, _ := raw[0]["networkRuleSet"].(map[string]any)
	ip := nrs["ipRules"].([]any)[0].(map[string]any)
	vnet := nrs["virtualNetworkRules"].([]any)[0].(map[string]any)
	if ip["ipAddressOrRange"] != "192.0.2.10" || ip["value"] != nil || vnet["virtualNetworkResourceId"] == nil || vnet["id"] != nil {
		t.Errorf("nested renames: ip %v vnet %v", ip, vnet)
	}
	if raw[0]["enableNfsV3"] != true || raw[0]["isSftpEnabled"] != true || raw[0]["isLocalUserEnabled"] != true {
		t.Errorf("az renames only isNfsV3Enabled, keeps isSftpEnabled and isLocalUserEnabled: %v", raw[0])
	}

	var sa []StorageAccount
	if err := json.Unmarshal(shaped, &sa); err != nil {
		t.Fatal(err)
	}
	if !sa[0].EnableHTTPSTrafficOnly || sa[0].NetworkRuleSet == nil || sa[0].NetworkRuleSet.DefaultAction != "Deny" ||
		sa[0].NetworkRuleSet.Bypass != "AzureServices" || len(sa[0].NetworkRuleSet.VirtualNetworkRules) != 1 ||
		sa[0].NetworkRuleSet.VirtualNetworkRules[0].ID == "" {
		t.Errorf("DTO decode: %+v %+v", sa[0], sa[0].NetworkRuleSet)
	}
}

// TestHybridDataContainerRequests checks the requests of the migrated
// database and container lists, and that the Container Apps commands
// (an Azure CLI extension) keep "properties" nested and only gain the
// top-level "resourceGroup".
func TestHybridDataContainerRequests(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+"?api-version="+r.URL.Query().Get("api-version"))
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/X/y/LAB-ITEM","name":"LAB-ITEM","properties":{"provisioningState":"Succeeded"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	p := "/subscriptions/" + nativeTestSub + "/providers/"
	tests := []struct {
		command, want string
		nested        bool
	}{
		{"sql server list", p + "Microsoft.Sql/servers?api-version=2024-11-01-preview", false},
		{"sql mi list", p + "Microsoft.Sql/managedInstances?api-version=2024-11-01-preview", false},
		{"sql vm list", p + "Microsoft.SqlVirtualMachine/sqlVirtualMachines?api-version=2022-08-01-preview", false},
		{"postgres flexible-server list", p + "Microsoft.DBforPostgreSQL/flexibleServers?api-version=2026-04-01-preview", false},
		{"mysql flexible-server list", p + "Microsoft.DBforMySQL/flexibleServers?api-version=2025-06-01-preview", false},
		{"cosmosdb list", p + "Microsoft.DocumentDB/databaseAccounts?api-version=2026-03-15", false},
		{"redis list", p + "Microsoft.Cache/redis?api-version=2024-11-01", false},
		{"aks list", p + "Microsoft.ContainerService/managedClusters?api-version=2026-05-01", false},
		{"containerapp env list", p + "Microsoft.App/managedEnvironments?api-version=2025-07-01", true},
		{"containerapp list", p + "Microsoft.App/containerApps?api-version=2025-07-01", true},
		{"container list", p + "Microsoft.ContainerInstance/containerGroups?api-version=2024-05-01-preview", false},
	}
	for _, tt := range tests {
		got = nil
		var items []map[string]any
		if err := c.queryInto(tt.command, &items); err != nil {
			t.Fatalf("%s: %v", tt.command, err)
		}
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s requests %v, want %s", tt.command, got, tt.want)
		}
		_, hasProps := items[0]["properties"]
		if len(items) != 1 || items[0]["resourceGroup"] != "LAB-RG" || hasProps != tt.nested ||
			(!tt.nested && items[0]["provisioningState"] != "Succeeded") {
			t.Errorf("%s shape (nested=%v): %v", tt.command, tt.nested, items)
		}
	}
}

func TestHybridWebMonitorRequests(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RequestURI())
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/X/y/LAB-ITEM","name":"LAB-ITEM","kind":"app","properties":{"provisioningState":"Succeeded"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	s := "/subscriptions/" + nativeTestSub
	p := s + "/providers/"
	tests := []struct{ command, want string }{
		{"webapp list", p + "Microsoft.Web/sites?api-version=2025-05-01"},
		{"appservice plan list", p + "Microsoft.Web/serverfarms?api-version=2025-05-01&detailed=true"},
		{"logic workflow list", p + "Microsoft.Logic/workflows?api-version=2019-05-01"},
		{"apim list", p + "Microsoft.ApiManagement/service?api-version=2022-08-01"},
		{"servicebus namespace list", p + "Microsoft.ServiceBus/namespaces?api-version=2026-01-01"},
		{"eventhubs namespace list", p + "Microsoft.EventHub/namespaces?api-version=2026-01-01"},
		{"afd profile list", p + "Microsoft.Cdn/profiles?api-version=2026-09-01-preview"},
		{"network application-gateway list", p + "Microsoft.Network/applicationGateways?api-version=2025-01-01"},
		{"network firewall list", p + "Microsoft.Network/azureFirewalls?api-version=2025-09-01"},
		{"network bastion list", p + "Microsoft.Network/bastionHosts?api-version=2024-01-01"},
		{"network dns zone list", p + "Microsoft.Network/dnsZones?api-version=2023-07-01-preview"},
		{"network traffic-manager profile list", p + "Microsoft.Network/trafficmanagerprofiles?api-version=2024-04-01-preview"},
		{"monitor log-analytics workspace list", p + "Microsoft.OperationalInsights/workspaces?api-version=2025-02-01"},
		{"monitor metrics alert list", p + "Microsoft.Insights/metricAlerts?api-version=2018-03-01"},
		{"monitor action-group list", p + "Microsoft.Insights/actionGroups?api-version=2024-10-01-preview"},
		{"monitor data-collection rule list", p + "Microsoft.Insights/dataCollectionRules?api-version=2023-03-11"},
		{"monitor data-collection endpoint list", p + "Microsoft.Insights/dataCollectionEndpoints?api-version=2023-03-11"},
		{"backup vault list", p + "Microsoft.RecoveryServices/vaults?api-version=2026-05-01"},
		{"dataprotection backup-vault list", p + "Microsoft.DataProtection/backupVaults?api-version=2026-06-01"},
		{"automation account list", p + "Microsoft.Automation/automationAccounts?api-version=2021-06-22"},
		{"resource list --resource-type Microsoft.Web/connections",
			s + "/resources?%24expand=createdTime%2CchangedTime%2CprovisioningState&%24filter=resourceType+eq+%27Microsoft.Web%2Fconnections%27&api-version=2024-11-01"},
	}
	for _, tt := range tests {
		got = nil
		var items []map[string]any
		if err := c.queryInto(tt.command, &items); err != nil {
			t.Fatalf("%s: %v", tt.command, err)
		}
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s requests %v, want %s", tt.command, got, tt.want)
		}
		if len(items) != 1 || items[0]["resourceGroup"] != "LAB-RG" || items[0]["provisioningState"] != "Succeeded" {
			t.Errorf("%s shape: %v", tt.command, items)
		}
	}
}

func TestResourceListLeavesPropertiesToGraphBackfill(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+
			`/resourceGroups/LAB-RG/providers/Microsoft.Insights/components/LAB-AI","name":"LAB-AI",`+
			`"type":"Microsoft.Insights/components","kind":"web","provisioningState":"Succeeded"}]}`)
	}))
	defer srv.Close()
	n := newNativeBackend(testTransport(t, srv), quietLogger())
	shaped, wire, handled, err := n.serve("resource list --resource-type Microsoft.Insights/components", nativeTestSub)
	if err != nil || !handled {
		t.Fatalf("serve: handled=%v err=%v", handled, err)
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(shaped, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || string(raw[0]["properties"]) != "null" {
		t.Fatalf("az output must print properties as null: %s", shaped)
	}
	var items []ApplicationInsights
	if err := json.Unmarshal(shaped, &items); err != nil {
		t.Fatal(err)
	}
	if items[0].Properties != nil {
		t.Errorf("properties decoded from top-level members, the Resource Graph backfill would skip the item: %+v", *items[0].Properties)
	}
	if strings.Contains(string(wire), `"properties"`) {
		t.Errorf("wire body must stay as ARM returns it: %s", wire)
	}
}

func TestWebappListKeepsWebAppsOnly(t *testing.T) {
	site := func(name, kind string) string {
		k := ""
		if kind != "" {
			k = `,"kind":"` + kind + `"`
		}
		return `{"id":"/subscriptions/` + nativeTestSub + `/resourceGroups/LAB-RG/providers/Microsoft.Web/sites/` + name +
			`","name":"` + name + `"` + k + `,"properties":{"serverFarmId":"/subscriptions/` + nativeTestSub +
			`/resourceGroups/LAB-RG/providers/Microsoft.Web/serverfarms/LAB-ASP"}}`
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"value":[`+site("LAB-WEB", "app,linux")+`,`+site("LAB-FUNC", "functionapp,linux")+
			`,`+site("LAB-NOKIND", "")+`,`+site("LAB-API", "api")+`]}`)
	}))
	defer srv.Close()
	n := newNativeBackend(testTransport(t, srv), quietLogger())
	shaped, wire, handled, err := n.serve("webapp list", nativeTestSub)
	if err != nil || !handled {
		t.Fatalf("serve: handled=%v err=%v", handled, err)
	}
	var items []map[string]any
	if err := json.Unmarshal(shaped, &items); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, it := range items {
		names = append(names, it["name"].(string))
		if _, has := it["serverFarmId"]; has || it["appServicePlanId"] == nil {
			t.Errorf("%v: serverFarmId not printed as appServicePlanId: %v", it["name"], it)
		}
	}
	if strings.Join(names, ",") != "LAB-WEB,LAB-API" {
		t.Errorf("kept %v, want LAB-WEB,LAB-API", names)
	}
	if strings.Contains(string(wire), "LAB-FUNC") || !strings.Contains(string(wire), `"serverFarmId"`) {
		t.Errorf("wire body must hold the kept sites as ARM returns them: %s", wire)
	}
}

func TestHybridChildListRequests(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RequestURI())
		io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/X/y/LAB-P/z/LAB-ITEM","name":"LAB-ITEM","properties":{"provisioningState":"Succeeded"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}
	g := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/"
	tests := []struct {
		command, want string
		nested        bool
	}{
		{"sql db list --resource-group LAB-RG --server LAB-SQL01", g + "Microsoft.Sql/servers/LAB-SQL01/databases?api-version=2024-11-01-preview", false},
		{"sql elastic-pool list --server LAB-SQL01 --resource-group LAB-RG", g + "Microsoft.Sql/servers/LAB-SQL01/elasticPools?api-version=2024-11-01-preview", false},
		{"sql failover-group list --server LAB-SQL01 --resource-group LAB-RG", g + "Microsoft.Sql/servers/LAB-SQL01/failoverGroups?api-version=2024-11-01-preview", false},
		{"sql midb list --managed-instance LAB-MI01 --resource-group LAB-RG", g + "Microsoft.Sql/managedInstances/LAB-MI01/databases?api-version=2024-11-01-preview", false},
		{"backup item list --vault-name LAB-RSV01 --resource-group LAB-RG", g + "Microsoft.RecoveryServices/vaults/LAB-RSV01/backupProtectedItems?api-version=2025-02-01", true},
		{"dataprotection backup-instance list --vault-name LAB-BV01 --resource-group LAB-RG", g + "Microsoft.DataProtection/backupVaults/LAB-BV01/backupInstances?api-version=2025-07-01", true},
		{"aks nodepool list --cluster-name LAB-AKS01 --resource-group LAB-RG", g + "Microsoft.ContainerService/managedClusters/LAB-AKS01/agentPools?api-version=2026-05-01", false},
		{"disk list --resource-group LAB-RG", g + "Microsoft.Compute/disks?api-version=2025-01-02", false},
		{"vm extension list --resource-group LAB-RG --vm-name LAB-VM01", g + "Microsoft.Compute/virtualMachines/LAB-VM01/extensions?api-version=2024-11-01", false},
		{"webapp deployment slot list --name LAB-WEB01 --resource-group LAB-RG", g + "Microsoft.Web/sites/LAB-WEB01/slots?api-version=2025-05-01", false},
		{"acr replication list --registry labacr01 --resource-group LAB-RG", g + "Microsoft.ContainerRegistry/registries/labacr01/replications?api-version=2026-03-01-preview", false},
	}
	for _, tt := range tests {
		got = nil
		var items []map[string]any
		if err := c.queryInto(tt.command, &items); err != nil {
			t.Fatalf("%s: %v", tt.command, err)
		}
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s requests %v, want %s", tt.command, got, tt.want)
		}
		_, hoisted := items[0]["provisioningState"]
		if len(items) != 1 || items[0]["resourceGroup"] != "LAB-RG" || hoisted == tt.nested {
			t.Errorf("%s shape (nested %v): %v", tt.command, tt.nested, items)
		}
	}
}

func TestChildListAzShapes(t *testing.T) {
	g := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/"
	vm := g + "Microsoft.Compute/virtualMachines/LAB-VM01"
	bodies := map[string]string{
		"/extensions": `{"value":[{"id":"` + vm + `/extensions/AzureMonitorLinuxAgent","name":"AzureMonitorLinuxAgent",` +
			`"type":"Microsoft.Compute/virtualMachines/extensions","properties":{"publisher":"Microsoft.Azure.Monitor",` +
			`"type":"AzureMonitorLinuxAgent","typeHandlerVersion":"1.33"}}]}`,
		"/slots": `{"value":[{"id":"` + g + `Microsoft.Web/sites/LAB-WEB01/slots/staging","name":"LAB-WEB01/staging",` +
			`"type":"Microsoft.Web/sites/slots","properties":{"serverFarmId":"` + g + `Microsoft.Web/serverfarms/LAB-ASP01"}}]}`,
		"/backupProtectedItems": `{"value":[{"id":"` + g + `Microsoft.RecoveryServices/vaults/LAB-RSV01/backupFabrics/Azure/protectionContainers/c/protectedItems/vm;LAB-VM01",` +
			`"name":"vm;LAB-VM01","properties":{"protectedItemType":"Microsoft.Compute/virtualMachines","sourceResourceId":"` + vm + `"}}]}`,
	}
	var wires []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for suffix, body := range bodies {
			if strings.HasSuffix(r.URL.Path, suffix) {
				io.WriteString(w, body)
				return
			}
		}
		t.Errorf("unexpected request %s", r.URL.Path)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	n := c.native

	var exts []VMExtension
	if err := c.queryInto("vm extension list --resource-group LAB-RG --vm-name LAB-VM01", &exts); err != nil {
		t.Fatal(err)
	}
	if len(exts) != 1 || exts[0].ExtType != "AzureMonitorLinuxAgent" || exts[0].Publisher != "Microsoft.Azure.Monitor" {
		t.Errorf("extension type must be printed as typePropertiesType: %+v", exts)
	}
	var slots []AppServiceSlot
	if err := c.queryInto("webapp deployment slot list --name LAB-WEB01 --resource-group LAB-RG", &slots); err != nil {
		t.Fatal(err)
	}
	if len(slots) != 1 || slots[0].Name != "staging" {
		t.Errorf("slot name must be the slot part, as az prints it: %+v", slots)
	}
	var items []BackupProtectedItem
	if err := c.queryInto("backup item list --vault-name LAB-RSV01 --resource-group LAB-RG", &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].SourceResourceID() != vm {
		t.Errorf("backup item properties must stay nested: %+v", items)
	}
	for _, cmd := range []string{
		"vm extension list --resource-group LAB-RG --vm-name LAB-VM01",
		"webapp deployment slot list --name LAB-WEB01 --resource-group LAB-RG",
	} {
		_, wire, _, err := n.serve(cmd, nativeTestSub)
		if err != nil {
			t.Fatal(err)
		}
		wires = append(wires, string(wire))
	}
	if !strings.Contains(wires[0], `"type":"AzureMonitorLinuxAgent"`) || strings.Contains(wires[0], "typePropertiesType") {
		t.Errorf("wire body must keep the extension as ARM returns it: %s", wires[0])
	}
	if !strings.Contains(wires[1], `"name":"LAB-WEB01/staging"`) {
		t.Errorf("wire body must keep the slot name as ARM returns it: %s", wires[1])
	}
}

func TestArmIDInSubscription(t *testing.T) {
	g := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/"
	resolver := g + "Microsoft.Network/dnsResolvers/LAB-DNSR01"
	cases := []struct {
		id, resourceType, want string
		ok                     bool
	}{
		{resolver, "", resolver, true},
		{resolver, "microsoft.network/DNSRESOLVERS", resolver, true},
		{resolver, "Microsoft.Network/dnsForwardingRulesets", "", false},
		{resolver + "/inboundEndpoints/LAB-IN01", "", resolver + "/inboundEndpoints/LAB-IN01", true},
		{resolver + "/inboundEndpoints/LAB-IN01", "Microsoft.Network/dnsResolvers", "", false},
		{g + "Microsoft.Web/sites/LAB WEB01", "", g + "Microsoft.Web/sites/LAB%20WEB01", true},
		{"/subscriptions/00000000-0000-4000-8000-000000000099/resourceGroups/LAB-RG/providers/Microsoft.Network/dnsResolvers/LAB-DNSR01", "", "", false},
		{g + "Microsoft.Network/dnsResolvers/..", "", "", false},
		{g + "Microsoft.Network/dnsResolvers/LAB-DNSR01/", "", "", false},
		{g + "Microsoft.Network/dnsResolvers", "", "", false},
		{"LAB-KV01", "", "", false},
	}
	for _, tc := range cases {
		got, ok := armIDInSubscription(tc.id, nativeTestSub, tc.resourceType)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%q (%q): got (%q, %v), want (%q, %v)", tc.id, tc.resourceType, got, ok, tc.want, tc.ok)
		}
	}
}

func TestHybridPerResourceReads(t *testing.T) {
	g := "/subscriptions/" + nativeTestSub + "/resourceGroups/LAB-RG/providers/"
	kv := g + "Microsoft.KeyVault/vaults/LAB-KV01"
	resolver := g + "Microsoft.Network/dnsResolvers/LAB-DNSR01"
	vnet := g + "Microsoft.Network/virtualNetworks/LAB-VNET01"
	ws := g + "Microsoft.OperationalInsights/workspaces/LAB-LA01"
	bodies := map[string]string{
		kv: `{"id":"` + kv + `","name":"LAB-KV01","type":"Microsoft.KeyVault/vaults","location":"westeurope",` +
			`"properties":{"vaultUri":"https://lab-kv01.vault.example.com/","sku":{"family":"A","name":"standard"},"enableSoftDelete":true}}`,
		resolver: `{"id":"` + resolver + `","name":"LAB-DNSR01","type":"Microsoft.Network/dnsResolvers",` +
			`"properties":{"virtualNetwork":{"id":"` + vnet + `"},"provisioningState":"Succeeded"}}`,
		kv + "/providers/Microsoft.Insights/diagnosticSettings": `{"value":[{"id":"` + kv +
			`/providers/microsoft.insights/diagnosticSettings/LAB-DIAG01","name":"LAB-DIAG01","properties":{"workspaceId":"` + ws + `"}}]}`,
	}
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RequestURI())
		body, ok := bodies[r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())
	c.raw = newRawStore()
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", io.EOF
	}

	vaults := []KeyVault{{ID: kv, Name: "LAB-KV01", ResourceGroup: "LAB-RG"}}
	c.enrichKVWithShow(vaults)
	if want := kv + "?api-version=2026-02-01"; len(got) != 1 || got[0] != want {
		t.Errorf("keyvault show requests %v, want %s", got, want)
	}
	if p := vaults[0].Properties; p == nil || p.VaultURI != "https://lab-kv01.vault.example.com/" {
		t.Errorf("keyvault show properties not decoded: %+v", p)
	}
	if body, _ := c.raw.get(kv); !strings.Contains(string(body), `"properties":{`) || strings.Contains(string(body), `"resourceGroup"`) {
		t.Errorf("raw body must be the ARM object as returned: %s", body)
	}
	shaped, _, _, err := c.native.serve("keyvault show --name LAB-KV01 --resource-group LAB-RG", nativeTestSub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(shaped), "{") || !strings.Contains(string(shaped), `"properties":{`) ||
		!strings.Contains(string(shaped), `"resourceGroup":"LAB-RG"`) {
		t.Errorf("keyvault show prints one object with properties nested and resourceGroup: %s", shaped)
	}

	got = nil
	var full DNSPrivateResolver
	if err := c.queryInto("resource show --ids "+resolver, &full); err != nil {
		t.Fatal(err)
	}
	if want := resolver + "?api-version=2025-05-01"; len(got) != 1 || got[0] != want {
		t.Errorf("resource show requests %v, want %s", got, want)
	}
	if full.ResourceGroup != "LAB-RG" || full.Properties == nil || full.Properties.VirtualNetwork == nil || full.Properties.VirtualNetwork.ID != vnet {
		t.Errorf("resource show must decode as one nested object: %+v", full)
	}

	got = nil
	data := &SubscriptionData{GraphEnvelopes: map[string]*GraphEnvelope{armKey(kv): {armID: kv}}}
	c.collectDiagnosticSettings(data)
	if want := kv + "/providers/Microsoft.Insights/diagnosticSettings?api-version=2021-05-01-preview"; len(got) != 1 || got[0] != want {
		t.Errorf("diagnostic settings requests %v, want %s", got, want)
	}
	d := data.GraphEnvelopes[armKey(kv)].DiagSettings
	if len(d) != 1 || d[0].Name != "LAB-DIAG01" || d[0].WorkspaceID != ws {
		t.Errorf("diagnostic setting not decoded from the ARM list: %+v", d)
	}
}

func TestNativeSummaryNamesErrorCodes(t *testing.T) {
	var log strings.Builder
	n := newNativeBackend(nil, slog.New(slog.NewTextHandler(&log, nil)))
	unsupported := &azcore.ResponseError{StatusCode: http.StatusBadRequest, ErrorCode: "ResourceTypeNotSupported"}
	n.record("monitor diagnostic-settings list", 0, 0, unsupported)
	n.record("monitor diagnostic-settings list", 0, 0, unsupported)
	n.record("monitor diagnostic-settings list", 1, 1, nil)
	n.logSummary(time.Now())
	if !strings.Contains(log.String(), `failed=2 errors="400/ResourceTypeNotSupported=2"`) {
		t.Errorf("summary must name the error codes: %s", log.String())
	}
}

// TestARMRetriesThrottling covers the retry budget: a request throttled
// four times (more than the azcore default of three retries) succeeds,
// and the throttling budget matches the Azure SDK.
func TestARMRetriesThrottling(t *testing.T) {
	tries := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		if tries <= 4 {
			w.Header().Set("retry-after-ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"code":"SubscriptionRequestsThrottled","message":"throttled"}}`)
			return
		}
		io.WriteString(w, `{"value":[]}`)
	}))
	defer srv.Close()
	opts := &arm.ClientOptions{ClientOptions: policy.ClientOptions{
		Cloud: cloud.Configuration{
			ActiveDirectoryAuthorityHost: srv.URL,
			Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
				cloud.ResourceManager: {Endpoint: srv.URL, Audience: "https://management.example.com"},
			},
		},
		Transport: srv.Client(),
	}}
	tr, err := newARMTransport(&staticCred{}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if r := opts.Retry; r.MaxRetries != 10 || r.MaxRetryDelay != 120*time.Second || r.TryTimeout != armRequestTimeout {
		t.Errorf("retry options %+v", r)
	}
	if _, _, err := tr.list(context.Background(), "/subscriptions/"+nativeTestSub+"/resourceGroups", "2024-11-01"); err != nil {
		t.Fatalf("throttled list failed: %v", err)
	}
	if tries != 5 {
		t.Errorf("%d tries, want 5", tries)
	}
}
