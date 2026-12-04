// native_account_test.go - tests for the OSIRIS JSON Microsoft Azure
// producer native subscription and tenant context (native_account.go),
// the subscription context lists (group list, lock list) and token
// requests for other tenants (native_entra.go).
//
// TLS test servers stand in for Azure Resource Manager and Microsoft
// Entra ID. All identifiers are synthetic.

package azure

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

const (
	homeTenant  = "00000000-0000-2000-8000-00000000000a"
	guestTenant = "00000000-0000-2000-8000-00000000000b"
	mfaTenant   = "00000000-0000-2000-8000-00000000000c"
	guestSub    = "00000000-0000-1000-8000-000000000002"
)

// directoryServers returns transports per tenant: the home transport
// lists the tenants and the home subscriptions, the guest tenant lists
// its own subscription and repeats the home one, the MFA tenant has no
// token.
func directoryServers(t *testing.T) func(string) (*armTransport, error) {
	t.Helper()
	home := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tenants":
			io.WriteString(w, `{"value":[{"tenantId":"`+homeTenant+`","displayName":"LAB Home"},`+
				`{"tenantId":"`+guestTenant+`","displayName":"LAB Guest"},{"tenantId":"`+mfaTenant+`","displayName":"`+mfaTenant+`"}]}`)
		case "/subscriptions":
			io.WriteString(w, `{"value":[{"subscriptionId":"`+nativeTestSub+`","displayName":"LAB-SUB01","state":"Enabled","tenantId":"`+homeTenant+`","tags":{"env":"lab"}}]}`)
		default:
			t.Errorf("home: unexpected %s", r.URL)
		}
	}))
	guest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"value":[{"subscriptionId":"`+guestSub+`","displayName":"LAB-SUB02","state":"Disabled","tenantId":"`+guestTenant+`"},`+
			`{"subscriptionId":"`+nativeTestSub+`","displayName":"LAB-SUB01","state":"Enabled","tenantId":"`+homeTenant+`"}]}`)
	}))
	t.Cleanup(home.Close)
	t.Cleanup(guest.Close)
	homeT, guestT := testTransport(t, home), testTransport(t, guest)
	return func(tenant string) (*armTransport, error) {
		switch tenant {
		case "", homeTenant:
			return homeT, nil
		case guestTenant:
			return guestT, nil
		}
		return nil, &AuthError{Method: authBrowser, Code: "interaction_required"}
	}
}

func TestSubscriptionDirectory(t *testing.T) {
	n := newNativeBackend(nil, quietLogger())
	n.dir.forTenant = directoryServers(t)

	subs, err := n.accounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 2 || subs[0].ID != nativeTestSub || subs[1].ID != guestSub || subs[1].TenantID != guestTenant {
		t.Fatalf("accounts (every tenant, each subscription once): %+v", subs)
	}
	if n.dir.skipped != 1 {
		t.Errorf("tenant without a token: skipped=%d, want 1", n.dir.skipped)
	}
	if _, ok := n.dir.tenantNames[strings.ToLower(mfaTenant)]; ok {
		t.Error("a tenant ID is never used as its name")
	}

	for _, ref := range []string{nativeTestSub, strings.ToUpper(nativeTestSub), "LAB-SUB01", "lab-sub01"} {
		acct, err := n.account(ref)
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if acct.SubscriptionID != nativeTestSub || acct.DisplayName != "LAB-SUB01" || acct.TenantID != homeTenant ||
			acct.State != "Enabled" || acct.Tags["env"] != "lab" || acct.TenantDisplayName != "LAB Home" {
			t.Errorf("%s: %+v", ref, acct)
		}
	}
	if _, err := n.account("LAB-MISSING"); err == nil {
		t.Error("unknown subscription accepted")
	}

	targets, err := selectSubscriptions(mustStates(t, n), "")
	if err != nil || len(targets) != 1 || targets[0].SubscriptionID != nativeTestSub || targets[0].SubscriptionName != "LAB-SUB01" {
		t.Errorf("--all keeps enabled subscriptions: %+v %v", targets, err)
	}
	if _, err := selectSubscriptions(mustStates(t, n), guestTenant); err == nil {
		t.Error("tenant filter without enabled subscriptions must fail")
	}
}

func mustStates(t *testing.T, n *nativeBackend) []armSubscription {
	t.Helper()
	s, err := n.subscriptionStates()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSubscriptionDirectoryAmbiguousName(t *testing.T) {
	d := &subscriptionDirectory{subs: []armSubscription{
		{SubscriptionID: nativeTestSub, DisplayName: "LAB-SUB"},
		{SubscriptionID: guestSub, DisplayName: "lab-sub"},
	}}
	if _, err := d.find("LAB-SUB"); err == nil || !strings.Contains(err.Error(), "use the subscription ID") {
		t.Errorf("ambiguous name: %v", err)
	}
	if s, err := d.find(guestSub); err != nil || s.SubscriptionID != guestSub {
		t.Errorf("ID still resolves: %+v %v", s, err)
	}
}

// TestHybridAccountShowByName selects the subscription by display name:
// the client resolves its GUID natively, without az.
func TestHybridAccountShowByName(t *testing.T) {
	forTenant := directoryServers(t)
	home, _ := forTenant("")
	c := NewClient("LAB-SUB01", quietLogger())
	c.native = newNativeBackend(home, quietLogger())
	c.native.dir.forTenant = forTenant
	c.azExec = func(args []string) ([]byte, string, error) {
		t.Errorf("az called: %v", args)
		return nil, "", errors.New("unexpected")
	}
	sub, err := c.fetchSubscription()
	if err != nil {
		t.Fatal(err)
	}
	if sub.SubscriptionID != nativeTestSub || sub.TenantDisplayName != "LAB Home" {
		t.Errorf("subscription %+v", sub)
	}
	if got := c.collectAccessibleSubscriptions(); len(got) != 2 {
		t.Errorf("accessible subscriptions %+v", got)
	}
}

func TestHybridGroupAndLockList(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/resourcegroups") && r.URL.Query().Get("api-version") == resourceGroupsAPIVersion:
			io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG","name":"LAB-RG","location":"westeurope","properties":{"provisioningState":"Succeeded"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/providers/Microsoft.Authorization/locks") && r.URL.Query().Get("api-version") == locksAPIVersion:
			io.WriteString(w, `{"value":[{"id":"/subscriptions/`+nativeTestSub+`/resourceGroups/LAB-RG/providers/Microsoft.Authorization/locks/LAB-LOCK","name":"LAB-LOCK","properties":{"level":"CanNotDelete","notes":"test"}}]}`)
		default:
			t.Errorf("unexpected %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(nativeTestSub, quietLogger())
	c.armSubscriptionID = nativeTestSub
	c.native = newNativeBackend(testTransport(t, srv), quietLogger())

	var rgs []ResourceGroup
	if err := c.queryInto("group list", &rgs); err != nil {
		t.Fatal(err)
	}
	if len(rgs) != 1 || rgs[0].Name != "LAB-RG" || rgs[0].Properties.ProvisioningState != "Succeeded" {
		t.Errorf("group list keeps properties nested as az prints it: %+v", rgs)
	}
	var locks []struct{ ID, Name, Level, Notes string }
	if err := c.queryInto("lock list", &locks); err != nil {
		t.Fatal(err)
	}
	if len(locks) != 1 || locks[0].Level != "CanNotDelete" || locks[0].Notes != "test" {
		t.Errorf("lock list properties hoisted as az prints them: %+v", locks)
	}
}

func TestTokenForOtherTenant(t *testing.T) {
	var paths []string
	_, entra := tokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		io.WriteString(w, `{"access_token":"test","refresh_token":"secret-2","expires_in":3600}`)
	})
	guest := policy.TokenRequestOptions{Scopes: armScope.Scopes, TenantID: guestTenant}

	t.Run("client secret", func(t *testing.T) {
		paths = nil
		c := newClientSecretCredential(homeTenant, "client", "secret")
		e := entra
		e.method, e.tenant = authClientSecret, homeTenant
		c.entra = e
		for _, o := range []policy.TokenRequestOptions{armScope, guest, guest} {
			if _, err := c.GetToken(context.Background(), o); err != nil {
				t.Fatal(err)
			}
		}
		if len(paths) != 2 || !strings.Contains(paths[0], homeTenant) || !strings.Contains(paths[1], guestTenant) {
			t.Errorf("one token per tenant, each from its own endpoint: %v", paths)
		}
	})

	t.Run("saved user sign-in", func(t *testing.T) {
		paths = nil
		store := memoryStore(t)
		if err := store.save(signIn{Tenant: homeTenant, ClientID: azureCLIClientID, RefreshToken: "secret"}); err != nil {
			t.Fatal(err)
		}
		prompted := false
		flow := func(context.Context, entraClient, string, string) (tokenResponse, error) {
			prompted = true
			return tokenResponse{}, errors.New("must not prompt")
		}
		c := newInteractiveCredential(authBrowser, "", "", flow, store, always)
		e := entra
		e.method, e.tenant = authBrowser, homeTenant
		c.entra = e
		if _, err := c.GetToken(context.Background(), guest); err != nil || prompted {
			t.Fatalf("guest tenant token: %v prompted=%v", err, prompted)
		}
		if len(paths) != 1 || !strings.Contains(paths[0], guestTenant) {
			t.Errorf("refresh token redeemed at the guest tenant: %v", paths)
		}
		if si, _ := store.load(); si.Tenant != homeTenant || si.RefreshToken != "secret-2" {
			t.Errorf("saved sign-in keeps the home tenant and the rotated token: %+v", si)
		}
	})

	t.Run("managed identity", func(t *testing.T) {
		m := newManagedIdentityCredential("")
		if _, err := m.GetToken(context.Background(), guest); err == nil {
			t.Error("managed identity token for another tenant")
		}
	})
}

// testToken assembles an unsigned token around claims, tokenIdentity
// never validates, it only reads the claims for display.
func testToken(claims string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"typ":"test"}`)) + "." + enc([]byte(claims)) + ".test"
}

func TestTokenIdentity(t *testing.T) {
	tests := []struct {
		name, claims, who, tenant string
	}{
		{"user upn", `{"upn":"lab-user@example.com","unique_name":"other@example.com","tid":"` + homeTenant + `"}`, "lab-user@example.com", homeTenant},
		{"guest unique name", `{"unique_name":"lab-guest@example.org","tid":"` + guestTenant + `"}`, "lab-guest@example.org", guestTenant},
		{"service principal", `{"appid":"00000000-0000-1000-8000-000000000016","tid":"` + homeTenant + `"}`, "application 00000000-0000-1000-8000-000000000016", homeTenant},
	}
	for _, tt := range tests {
		who, tenant := tokenIdentity(testToken(tt.claims))
		if who != tt.who || tenant != tt.tenant {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tt.name, who, tenant, tt.who, tt.tenant)
		}
	}
	for _, bad := range []string{"", "opaque-token", "a.!!!.b", testToken("not json")} {
		if who, _ := tokenIdentity(bad); who != "" {
			t.Errorf("%q: identity %q from a malformed token", bad, who)
		}
	}
}
