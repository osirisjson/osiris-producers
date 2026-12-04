// native_account.go - Subscription and tenant context for the OSIRIS
// JSON Microsoft Azure producer native acquisition path.
//
// The Azure CLI answers "az account show" and "az account list --all"
// from the subscriptions it cached at "az login", across every tenant
// the account signed in to. The native path builds the same list from
// Azure Resource Manager once per process: the tenants the account
// belongs to (GET /tenants), then the subscriptions visible in each of
// them (GET /subscriptions with a token for that tenant). A tenant
// whose token cannot be obtained without a new interactive sign-in
// (for example one that requires multifactor authentication) is
// skipped and counted in the log, as "az login" skips it.
//
// [subscriptionDirectory] serves the exported subscription context
// (az account show), the subscription catalog (az account list --all)
// and the --all and interactive subscription selection.

package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

// tenantCredential asks cred for tokens of one tenant.
type tenantCredential struct {
	cred   azcore.TokenCredential
	tenant string
}

// GetToken implements azcore.TokenCredential.
func (t tenantCredential) GetToken(ctx context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	opts.TenantID = t.tenant
	return t.cred.GetToken(ctx, opts)
}

// armTenant is one entry of the ARM tenants list.
type armTenant struct {
	TenantID    string `json:"tenantId"`
	DisplayName string `json:"displayName"`
}

// armSubscription is one entry of the ARM subscriptions list.
type armSubscription struct {
	SubscriptionID string            `json:"subscriptionId"`
	DisplayName    string            `json:"displayName"`
	State          string            `json:"state"`
	TenantID       string            `json:"tenantId"`
	Tags           map[string]string `json:"tags"`
}

// subscriptionDirectory is every subscription and tenant the signed-in
// account can see, built once.
type subscriptionDirectory struct {
	once sync.Once
	// forTenant returns the transport for tenant; "" is the
	// credential's own tenant.
	forTenant func(tenant string) (*armTransport, error)

	subs        []armSubscription // first occurrence of each subscription
	tenantNames map[string]string // lower-case tenant ID -> display name
	skipped     int               // tenants without a usable token
	err         error
}

// load builds the directory on first use.
func (d *subscriptionDirectory) load(ctx context.Context, n *nativeBackend) error {
	d.once.Do(func() { d.err = d.build(ctx, n) })
	return d.err
}

func (d *subscriptionDirectory) build(ctx context.Context, n *nativeBackend) error {
	home, err := d.forTenant("")
	if err != nil {
		return err
	}
	tenantItems, pages, err := home.list(ctx, "/tenants", subscriptionsAPIVersion)
	n.record("account tenants", pages, len(tenantItems), err)
	if err != nil {
		return fmt.Errorf("listing tenants: %w", err)
	}
	d.tenantNames = map[string]string{}
	var tenants []armTenant
	for _, it := range tenantItems {
		var t armTenant
		if json.Unmarshal(it, &t) != nil || t.TenantID == "" {
			continue
		}
		tenants = append(tenants, t)
		if name := validTenantName(t.DisplayName, t.TenantID); name != "" {
			d.tenantNames[strings.ToLower(t.TenantID)] = name
		}
	}

	seen := map[string]bool{}
	add := func(items []json.RawMessage) {
		for _, it := range items {
			var s armSubscription
			if json.Unmarshal(it, &s) != nil || s.SubscriptionID == "" {
				continue
			}
			key := strings.ToLower(s.SubscriptionID)
			if seen[key] {
				continue
			}
			seen[key] = true
			d.subs = append(d.subs, s)
		}
	}
	items, pages, err := home.list(ctx, "/subscriptions", subscriptionsAPIVersion)
	n.record("account subscriptions", pages, len(items), err)
	if err != nil {
		return fmt.Errorf("listing subscriptions: %w", err)
	}
	add(items)
	for _, t := range tenants {
		tr, err := d.forTenant(t.TenantID)
		if err == nil {
			items, pages, err = tr.list(ctx, "/subscriptions", subscriptionsAPIVersion)
			n.record("account subscriptions", pages, len(items), err)
		}
		if err != nil {
			d.skipped++
			n.logger.Debug("tenant skipped: no token without a new sign-in", "tenant", t.TenantID, "error", err)
			continue
		}
		add(items)
	}
	if d.skipped > 0 {
		n.logger.Info("tenants skipped while listing subscriptions (sign in to them separately)", "skipped", d.skipped, "tenants", len(tenants))
	}
	return nil
}

// find returns the subscription whose ID or display name is ref, as
// az account show --subscription does. An ambiguous name is an error.
func (d *subscriptionDirectory) find(ref string) (armSubscription, error) {
	ref = strings.TrimSpace(ref)
	for _, s := range d.subs {
		if strings.EqualFold(s.SubscriptionID, ref) {
			return s, nil
		}
	}
	var match []armSubscription
	for _, s := range d.subs {
		if strings.EqualFold(s.DisplayName, ref) {
			match = append(match, s)
		}
	}
	switch len(match) {
	case 1:
		return match[0], nil
	case 0:
		return armSubscription{}, fmt.Errorf("subscription %q not found among the subscriptions the signed-in account can see", ref)
	}
	return armSubscription{}, fmt.Errorf("subscription name %q matches %d subscriptions; use the subscription ID", ref, len(match))
}

// account answers az account show for subscription ref, in the shape
// the Azure CLI prints.
func (n *nativeBackend) account(ref string) (SubscriptionInfo, error) {
	if err := n.dir.load(context.Background(), n); err != nil {
		return SubscriptionInfo{}, fmt.Errorf("native account show: %w", err)
	}
	s, err := n.dir.find(ref)
	if err != nil {
		return SubscriptionInfo{}, fmt.Errorf("native account show: %w", err)
	}
	return SubscriptionInfo{
		SubscriptionID:    s.SubscriptionID,
		DisplayName:       s.DisplayName,
		State:             s.State,
		TenantID:          s.TenantID,
		Tags:              s.Tags,
		TenantDisplayName: n.dir.tenantNames[strings.ToLower(s.TenantID)],
	}, nil
}

// accounts answers az account list --all.
func (n *nativeBackend) accounts() ([]AccessibleSubscription, error) {
	if err := n.dir.load(context.Background(), n); err != nil {
		return nil, fmt.Errorf("native account list: %w", err)
	}
	out := make([]AccessibleSubscription, 0, len(n.dir.subs))
	for _, s := range n.dir.subs {
		out = append(out, AccessibleSubscription{ID: s.SubscriptionID, Name: s.DisplayName, TenantID: s.TenantID})
	}
	return out, nil
}

// subscriptionStates answers the state of every accessible
// subscription, for the --all and interactive selection.
func (n *nativeBackend) subscriptionStates() ([]armSubscription, error) {
	if err := n.dir.load(context.Background(), n); err != nil {
		return nil, fmt.Errorf("native account list: %w", err)
	}
	return append([]armSubscription(nil), n.dir.subs...), nil
}
