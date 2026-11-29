// sanitize_test.go - Tests for RedactElements and VerifyNoSecrets:
// replacement under sensitive keys and secret-shaped values at any
// depth (including json.RawMessage payloads), untouched maps keep
// their Go types, identifiers are never rewritten and the final gate
// reports leftovers by path only.

package sdk

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactElementsReplacesNestedSecrets(t *testing.T) {
	// Assembled at run time so the source holds no token literal.
	jwt := strings.Join([]string{"eyJ" + "hbGciOiJIUzI1NiJ9", "eyJ" + "zdWIiOiJ0ZXN0In0", "test"}, ".")
	resources := []Resource{{
		ID:   "res-1",
		Type: "network.switch",
		Name: "Bearer abcdefgh12345678",
		Properties: map[string]any{
			"password": "secret",
			"nested":   []any{map[string]any{"api_key": "changeme", "keep": "value"}},
			"note":     "plain text",
		},
		Extensions: map[string]any{
			"osiris.test": map[string]any{"raw": json.RawMessage(`{"items":[{"token":"test","label":"` + jwt + `"}]}`)},
		},
		Tags: map[string]string{"auth_token": "changeme", "env": "lab"},
	}}
	connections := []Connection{{ID: "conn-1", Properties: map[string]any{"client_secret": "secret"}}}
	groups := []Group{{ID: "grp-1", Description: jwt}}

	n := RedactElements(resources, connections, groups)
	if n != 8 {
		t.Fatalf("replaced %d values, want 8", n)
	}
	doc := &Document{Topology: Topology{Resources: resources, Connections: connections, Groups: groups}}
	if err := VerifyNoSecrets(doc); err != nil {
		t.Fatalf("secrets left after redaction: %v", err)
	}
	data, _ := json.Marshal(doc)
	for _, leaked := range []string{"changeme", jwt, "abcdefgh12345678"} {
		if strings.Contains(string(data), leaked) {
			t.Errorf("serialized document still contains %q", leaked)
		}
	}
	if !strings.Contains(string(data), `"keep":"value"`) || !strings.Contains(string(data), `"note":"plain text"`) {
		t.Errorf("non-secret values were not preserved: %s", data)
	}
	if resources[0].ID != "res-1" || resources[0].Tags["env"] != "lab" {
		t.Errorf("identifier or plain tag rewritten: %+v", resources[0])
	}
}

func TestRedactElementsLeavesCleanMapsTyped(t *testing.T) {
	props := map[string]any{"vlan_id": 10, "members": []string{"a", "b"}}
	resources := []Resource{{ID: "res-1", Properties: props}}
	if n := RedactElements(resources, nil, nil); n != 0 {
		t.Fatalf("replaced %d values in a clean map", n)
	}
	if _, ok := resources[0].Properties["vlan_id"].(int); !ok {
		t.Errorf("clean map lost its Go types: %#v", resources[0].Properties)
	}
}

func TestVerifyNoSecretsRejectsIdentifierSecret(t *testing.T) {
	doc := &Document{Topology: Topology{Resources: []Resource{{ID: "Bearer abcdefgh12345678", Type: "network.switch"}}}}
	RedactElements(doc.Topology.Resources, nil, nil)
	err := VerifyNoSecrets(doc)
	if err == nil {
		t.Fatal("identifier secret was not rejected")
	}
	if strings.Contains(err.Error(), "abcdefgh12345678") {
		t.Errorf("error echoes the secret value: %v", err)
	}
}
