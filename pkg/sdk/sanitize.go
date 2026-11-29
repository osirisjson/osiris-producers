// sanitize.go - Secret replacement for OSIRIS JSON documents.
// Complements the scanner in redact.go: where ScanDocument only
// reports findings, RedactElements replaces them in place with
// RedactedValue so a producer running in log-and-redact mode never
// serializes a detected secret, and VerifyNoSecrets proves that
// nothing detectable is left once the document is published.
//
// Replacement uses the same rules as the scanner: inside the
// producer-defined members of a resource, connection or group
// (properties, extensions, tags) a value under a sensitive key is
// replaced at any depth, and every string whose content matches a
// secret value pattern is replaced wherever it appears in those
// members and in name and description. Values are inspected in their
// JSON form, so typed slices, structs and json.RawMessage payloads
// are covered exactly as they will be serialized.
//
// For the OSIRIS JSON Producer SDK reference see [OSIRIS-ADG-PR-SDK-1.0].
//
// [OSIRIS-ADG-PR-SDK-1.0]: https://github.com/osirisjson/osiris-producers/blob/main/docs/guidelines/v1.0/OSIRIS-PRODUCER-SDK.md

package sdk

import (
	"fmt"
	"maps"
	"strings"
)

// RedactElements replaces every detected secret in the OSIRIS JSON
// Producer defined members (name, description, properties, extensions
// and tags) of resources, connections and groups with RedactedValue,
// in place, and returns the number of replaced values. A members map
// that holds no secret is left untouched, so its Go values keep their
// types, a map that held one is replaced by its redacted JSON form.
// Identifiers, types and provider fields are not rewritten: a secret
// there is left for [VerifyNoSecrets] to reject, because changing an
// identifier would silently break references.
func RedactElements(resources []Resource, connections []Connection, groups []Group) int {
	var n int
	for i := range resources {
		r := &resources[i]
		r.Name = redactString(r.Name, &n)
		r.Description = redactString(r.Description, &n)
		r.Properties = redactMembers(r.Properties, &n)
		r.Extensions = redactMembers(r.Extensions, &n)
		r.Tags = redactTags(r.Tags, &n)
	}
	for i := range connections {
		c := &connections[i]
		c.Name = redactString(c.Name, &n)
		c.Description = redactString(c.Description, &n)
		c.Properties = redactMembers(c.Properties, &n)
		c.Extensions = redactMembers(c.Extensions, &n)
		c.Tags = redactTags(c.Tags, &n)
	}
	for i := range groups {
		g := &groups[i]
		g.Name = redactString(g.Name, &n)
		g.Description = redactString(g.Description, &n)
		g.Properties = redactMembers(g.Properties, &n)
		g.Extensions = redactMembers(g.Extensions, &n)
		g.Tags = redactTags(g.Tags, &n)
	}
	return n
}

// VerifyNoSecrets scans the published document and returns an error
// naming every remaining finding by path and rule, never by value. It
// is the final gate a producer runs after [RedactElements] so that a
// document marked redacted can never carry a detectable secret.
func VerifyNoSecrets(doc *Document) error {
	findings := ScanDocument(doc)
	if len(findings) == 0 {
		return nil
	}
	paths := make([]string, len(findings))
	for i, f := range findings {
		paths[i] = f.Path + " (" + f.Rule + ")"
	}
	return fmt.Errorf("secret scanning detected %d finding(s) left after redaction: %s", len(findings), strings.Join(paths, "; "))
}

// redactString returns RedactedValue when s matches a secret value
// pattern, otherwise s.
func redactString(s string, n *int) string {
	if s != "" && ScanValue(s) != "" {
		*n++
		return RedactedValue
	}
	return s
}

// redactMembers redacts a properties or extensions map. The map is
// returned unchanged when it holds no secret. A map that cannot be
// converted to its JSON form is returned unchanged too: the final
// scan reports it as unscannable and rejects the document.
func redactMembers(m map[string]any, n *int) map[string]any {
	if len(m) == 0 {
		return m
	}
	tree, err := jsonTree(m)
	if err != nil {
		return m
	}
	var count int
	out, ok := redactTree(tree, &count).(map[string]any)
	if !ok || count == 0 {
		return m
	}
	*n += count
	return out
}

// redactTags redacts a tags map: a value under a sensitive key and a
// secret-shaped value are both replaced.
func redactTags(m map[string]string, n *int) map[string]string {
	if len(m) == 0 {
		return m
	}
	var out map[string]string
	for k, v := range m {
		redact := (IsSensitiveKey(k) && v != "" && v != RedactedValue) || (v != "" && ScanValue(v) != "")
		if !redact {
			continue
		}
		if out == nil {
			out = maps.Clone(m)
		}
		out[k] = RedactedValue
		*n++
	}
	if out == nil {
		return m
	}
	return out
}

// redactTree returns a copy of a decoded JSON value with every value
// under a sensitive key and every secret-shaped string replaced by
// RedactedValue. A value under a sensitive key that is already
// redacted (null, empty or RedactedValue) is kept as is.
func redactTree(v any, n *int) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if IsSensitiveKey(k) {
				if isRedacted(val) {
					out[k] = val
					continue
				}
				out[k] = RedactedValue
				*n++
				continue
			}
			out[k] = redactTree(val, n)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = redactTree(val, n)
		}
		return out
	case string:
		return redactString(t, n)
	}
	return v
}
