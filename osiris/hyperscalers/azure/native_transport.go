// native_transport.go - Azure Resource Manager transport for the
// OSIRIS JSON Microsoft Azure producer native (Azure SDK for Go)
// acquisition path.
//
// Requests go through the azcore ARM pipeline (bearer token, retry with
// Retry-After handling for 429 and 5xx, request logging redaction) with
// an explicit api-version per operation. List operations follow every
// nextLink page; a nextLink that leaves the ARM endpoint host is
// rejected so the bearer token is never sent elsewhere.
//
// Responses are kept as the original ARM wire JSON. [azShape] converts
// a wire object into the shape the Azure CLI prints (resource
// "properties" members hoisted to the object, "resourceGroup" taken
// from the ARM ID), which is what the existing DTOs in client.go
// decode. The unconverted wire JSON is what the raw-body store
// captures.

package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// armRequestTimeout bounds one ARM page request, matching the per-call
// deadline of the Azure CLI path.
const armRequestTimeout = 120 * time.Second

// armMaxPages stops a nextLink loop that never ends.
const armMaxPages = 10000

// armTransport issues authenticated ARM requests.
type armTransport struct {
	pipeline runtime.Pipeline
	endpoint *url.URL
}

// newARMTransport builds the ARM pipeline for cred. opts may be nil
// (Azure public cloud, default retry policy).
func newARMTransport(cred azcore.TokenCredential, opts *arm.ClientOptions) (*armTransport, error) {
	if opts == nil {
		opts = &arm.ClientOptions{}
	}
	if opts.Telemetry.ApplicationID == "" {
		opts.Telemetry.ApplicationID = "osirisjson-producer"
	}
	client, err := arm.NewClient("osirisjson-producer-azure", "v"+generatorVersion, cred, opts)
	if err != nil {
		return nil, fmt.Errorf("creating ARM client: %w", err)
	}
	ep, err := url.Parse(client.Endpoint())
	if err != nil {
		return nil, fmt.Errorf("parsing ARM endpoint: %w", err)
	}
	return &armTransport{pipeline: client.Pipeline(), endpoint: ep}, nil
}

// armPage is one page of an ARM list response.
type armPage struct {
	Value    []json.RawMessage `json:"value"`
	NextLink string            `json:"nextLink"`
}

// list returns every item of the ARM collection at path (an ARM
// resource path starting with "/") and the number of pages read.
func (t *armTransport) list(ctx context.Context, path, apiVersion string) ([]json.RawMessage, int, error) {
	next, err := t.resolve(path, apiVersion)
	if err != nil {
		return nil, 0, err
	}
	var items []json.RawMessage
	pages := 0
	for next != "" {
		if pages >= armMaxPages {
			return items, pages, fmt.Errorf("ARM list %s: more than %d pages", path, armMaxPages)
		}
		body, err := t.do(ctx, next)
		if err != nil {
			return items, pages, err
		}
		pages++
		var page armPage
		if err := json.Unmarshal(body, &page); err != nil {
			return items, pages, fmt.Errorf("ARM list %s: decoding page %d: %w", path, pages, err)
		}
		items = append(items, page.Value...)
		next = ""
		if page.NextLink != "" {
			if next, err = t.checkNextLink(page.NextLink); err != nil {
				return items, pages, fmt.Errorf("ARM list %s: %w", path, err)
			}
		}
	}
	return items, pages, nil
}

// get returns the ARM object at path (an ARM resource path starting
// with "/").
func (t *armTransport) get(ctx context.Context, path, apiVersion string) (json.RawMessage, error) {
	u, err := t.resolve(path, apiVersion)
	if err != nil {
		return nil, err
	}
	body, err := t.do(ctx, u)
	if err != nil {
		return nil, err
	}
	body = bytes.TrimSpace(body)
	if !json.Valid(body) || len(body) == 0 || body[0] != '{' {
		return nil, fmt.Errorf("ARM get %s: response is not a JSON object", path)
	}
	return body, nil
}

// resolve builds the absolute request URL for path and apiVersion.
// An api-version already present in path is kept.
func (t *armTransport) resolve(path, apiVersion string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("ARM path %q is not absolute", path)
	}
	u, err := t.endpoint.Parse(path)
	if err != nil {
		return "", fmt.Errorf("ARM path %q: %w", path, err)
	}
	q := u.Query()
	if q.Get("api-version") == "" {
		if apiVersion == "" {
			return "", fmt.Errorf("ARM path %q: no api-version", path)
		}
		q.Set("api-version", apiVersion)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

// checkNextLink accepts a nextLink only on the ARM endpoint host over
// https.
func (t *armTransport) checkNextLink(link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("invalid nextLink: %w", err)
	}
	if !strings.EqualFold(u.Scheme, t.endpoint.Scheme) || !strings.EqualFold(u.Host, t.endpoint.Host) {
		return "", fmt.Errorf("nextLink host %q is not the ARM endpoint", u.Host)
	}
	return u.String(), nil
}

// do performs one GET and returns the response body of a 200 response.
func (t *armTransport) do(ctx context.Context, rawURL string) ([]byte, error) {
	return t.send(ctx, http.MethodGet, rawURL, nil, nil)
}

// listPost returns every item of a read-only ARM query operation that
// is invoked with POST (no body) and pages with nextLink, and the
// number of pages read. Later pages are read with GET, as the Azure
// SDKs do, header is sent with every request.
func (t *armTransport) listPost(ctx context.Context, path, apiVersion string, header http.Header) ([]json.RawMessage, int, error) {
	u, err := t.resolve(path, apiVersion)
	if err != nil {
		return nil, 0, err
	}
	var items []json.RawMessage
	method, next, pages := http.MethodPost, u, 0
	for next != "" {
		if pages >= armMaxPages {
			return items, pages, fmt.Errorf("ARM query %s: more than %d pages", path, armMaxPages)
		}
		body, err := t.send(ctx, method, next, nil, header)
		if err != nil {
			return items, pages, err
		}
		pages++
		var page armPage
		if err := json.Unmarshal(body, &page); err != nil {
			return items, pages, fmt.Errorf("ARM query %s: decoding page %d: %w", path, pages, err)
		}
		items = append(items, page.Value...)
		method, next = http.MethodGet, ""
		if page.NextLink != "" {
			if next, err = t.checkNextLink(page.NextLink); err != nil {
				return items, pages, fmt.Errorf("ARM query %s: %w", path, err)
			}
		}
	}
	return items, pages, nil
}

// post sends body as JSON to the ARM path with apiVersion and returns
// the response body of a 200 response. It is used for read-only query
// operations (Resource Graph), never to change a resource.
func (t *armTransport) post(ctx context.Context, path, apiVersion string, body any) ([]byte, error) {
	u, err := t.resolve(path, apiVersion)
	if err != nil {
		return nil, err
	}
	return t.send(ctx, http.MethodPost, u, body, nil)
}

func (t *armTransport) send(ctx context.Context, method, rawURL string, body any, header http.Header) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, armRequestTimeout)
	defer cancel()
	req, err := runtime.NewRequest(ctx, method, rawURL)
	if err != nil {
		return nil, err
	}
	req.Raw().Header.Set("Accept", "application/json")
	for k, v := range header {
		req.Raw().Header[k] = v
	}
	if body != nil {
		if err := runtime.MarshalAsJSON(req, body); err != nil {
			return nil, err
		}
	}
	resp, err := t.pipeline.Do(req)
	if err != nil {
		return nil, err
	}
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return nil, runtime.NewResponseError(resp)
	}
	return runtime.Payload(resp)
}

// isNotFound reports whether err is an ARM 404 response.
func isNotFound(err error) bool {
	var re *azcore.ResponseError
	return errors.As(err, &re) && re.StatusCode == http.StatusNotFound
}

// azShape converts ARM wire objects into the Azure CLI output shape:
// at every level, the members of a "properties" object are moved into
// the enclosing object (members already present there are kept) and
// an object that carried "properties" or is a top-level item gains
// "resourceGroup" from the resourceGroups segment of its ARM ID when
// it has none. Numbers are preserved verbatim.
func azShape(items []json.RawMessage) ([]byte, error) {
	return azShapeRenamed(items, nil)
}

// keyRename is one member the Azure CLI prints under another name than
// ARM: at Parent (dot-separated members below the hoisted object,
// arrays crossed implicitly, "" is the object itself) the member From
// is renamed To. The Azure SDK for Python model behind the az command
// defines these names.
type keyRename struct {
	Parent, From, To string
}

// azShapeRenamed is [azShape] followed by renames, applied in order.
func azShapeRenamed(items []json.RawMessage, renames []keyRename) ([]byte, error) {
	out := make([]any, 0, len(items))
	for _, it := range items {
		dec := json.NewDecoder(bytes.NewReader(it))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		v = flattenARM(v, true)
		for _, r := range renames {
			renameAt(v, r.Parent, r.From, r.To)
		}
		out = append(out, v)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

func flattenARM(v any, top bool) any {
	switch x := v.(type) {
	case map[string]any:
		hoisted := false
		if props, ok := x["properties"].(map[string]any); ok {
			delete(x, "properties")
			for k, pv := range props {
				if _, exists := x[k]; !exists {
					x[k] = pv
				}
			}
			hoisted = true
		}
		if top || hoisted {
			if _, has := x["resourceGroup"]; !has {
				if id, ok := x["id"].(string); ok {
					if rg := armResourceGroup(id); rg != "" {
						x["resourceGroup"] = rg
					}
				}
			}
		}
		for k, child := range x {
			x[k] = flattenARM(child, false)
		}
		return x
	case []any:
		for i := range x {
			x[i] = flattenARM(x[i], false)
		}
		return x
	}
	return v
}

// withResourceGroup returns items as a JSON array with "resourceGroup"
// added to each top-level object, taken from its ARM ID, the shape of
// Azure CLI extensions that print the ARM object otherwise unchanged.
func withResourceGroup(items []json.RawMessage) ([]byte, error) {
	out := make([]any, 0, len(items))
	for _, it := range items {
		dec := json.NewDecoder(bytes.NewReader(it))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if m, ok := v.(map[string]any); ok {
			if _, has := m["resourceGroup"]; !has {
				if id, ok := m["id"].(string); ok {
					if rg := armResourceGroup(id); rg != "" {
						m["resourceGroup"] = rg
					}
				}
			}
		}
		out = append(out, v)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}

// renameAt renames member from to in every object reached by the
// dot-separated parent path below v, arrays on the way are crossed.
// A member already named to is kept.
func renameAt(v any, parent, from, to string) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			renameAt(e, parent, from, to)
		}
	case map[string]any:
		if parent != "" {
			head, rest, _ := strings.Cut(parent, ".")
			if child, ok := x[head]; ok {
				renameAt(child, rest, from, to)
			}
			return
		}
		if val, ok := x[from]; ok {
			if _, taken := x[to]; !taken {
				x[to] = val
			}
			delete(x, from)
		}
	}
}

// armResourceGroup returns the resource group name of an ARM ID as
// written in the ID, or "" when the ID has no resourceGroups segment.
func armResourceGroup(id string) string {
	parts := strings.Split(id, "/")
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "resourceGroups") {
			return parts[i+1]
		}
	}
	return ""
}
