// result.go - Collection outcomes for the HPE Aruba Networking Central
// OSIRIS JSON producer.
//
// Every API call made for a site is recorded by endpoint path template
// with a classified outcome, so a snapshot that is structurally valid
// but incomplete is never mistaken for a complete one. A site's
// outcome is:
//
//   - complete: every planned request succeeded (an empty list is a
//     success and a 404 on a per-device detail endpoint whose 404
//     means "not configured" is a success);
//   - partial: the document was published, but at least one planned
//     request failed or was denied, or a record was omitted. A 404 from
//     a device the inventory reports offline is still a failure (its
//     detail is missing from the document) but is classified
//     not_found_device_offline, so the cause is visible;
//   - failed: no trustworthy document exists for the site (a primary
//     inventory failed, or building or writing the document failed);
//     nothing is published for it.
//
// The outcome and a readable summary go into metadata.scope.description
// and a namespaced metadata summary of the document, so every document
// states on its own how complete it is. Neither carries response
// bodies, URLs with queries, credentials or error text from the vendor.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Site outcomes.
const (
	outcomeComplete = "complete"
	outcomePartial  = "partial"
	outcomeFailed   = "failed"
)

// notFoundIsAbsent lists the endpoints whose 404 answer means the
// queried feature is not present on the device, not a failure.
var notFoundIsAbsent = map[string]bool{
	epSwitchVSX:         true,
	epStackMembers:      true,
	epConfigHealthSum:   true,
	epConfigHealthIssue: true,
	epUnmanagedDevice:   true,
	epIsolatedDevices:   true,
	epNeighbors:         true,
}

// endpointOutcome aggregates the calls of one endpoint for one site.
type endpointOutcome struct {
	Endpoint string         `json:"endpoint"`
	Calls    int            `json:"calls"`
	OK       int            `json:"ok"`
	Absent   int            `json:"absent,omitempty"`
	Failed   int            `json:"failed,omitempty"`
	Skipped  int            `json:"skipped,omitempty"`
	Items    int            `json:"items"`
	Errors   map[string]int `json:"errors,omitempty"`
}

// omission records records dropped from the document for a stated
// reason (for example a missing identifier).
type omission struct {
	Family string `json:"family"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// siteResult is the outcome of collecting one site.
type siteResult struct {
	mu        sync.Mutex
	SiteID    string
	SiteName  string
	Outcome   string
	Fatal     string
	endpoints map[string]*endpointOutcome
	omissions map[[2]string]int
}

func newSiteResult(site SiteRef) *siteResult {
	return &siteResult{SiteID: site.ID, SiteName: site.Name, endpoints: map[string]*endpointOutcome{}, omissions: map[[2]string]int{}}
}

func (r *siteResult) ep(tmpl string) *endpointOutcome {
	e := r.endpoints[tmpl]
	if e == nil {
		e = &endpointOutcome{Endpoint: tmpl}
		r.endpoints[tmpl] = e
	}
	return e
}

// record accounts one call of endpoint tmpl that returned items
// records (or err). It returns true when the call produced usable data
// (success, or an absent feature).
func (r *siteResult) record(tmpl string, items int, err error) bool {
	return r.recordAs(tmpl, items, err, "")
}

// recordAs is record with the error class replaced by class when the
// call failed (for example a 404 explained by the device being offline).
func (r *siteResult) recordAs(tmpl string, items int, err error, class string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ep(tmpl)
	e.Calls++
	if err == nil {
		e.OK++
		e.Items += items
		return true
	}
	kind := errorKind(err)
	if kind == kindNotFound && notFoundIsAbsent[tmpl] {
		e.Absent++
		return false
	}
	e.Failed++
	if e.Errors == nil {
		e.Errors = map[string]int{}
	}
	if class == "" {
		class = string(kind)
	}
	e.Errors[class]++
	return false
}

// skip accounts a planned call that was not made because the endpoint
// was found unavailable earlier in the run. absent is true when it was
// found to answer "not present" (404) for every device, which is not
// an incomplete collection.
func (r *siteResult) skip(tmpl string, absent bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.ep(tmpl)
	if absent {
		e.Absent++
		return
	}
	e.Skipped++
}

// omit accounts records dropped from the document.
func (r *siteResult) omit(family, reason string, n int) {
	if n <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.omissions[[2]string{family, reason}] += n
}

// fail marks the site failed with a safe, vendor-content-free reason.
func (r *siteResult) fail(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Fatal = reason
}

// finalize computes the outcome from the recorded calls.
func (r *siteResult) finalize() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.Fatal != "":
		r.Outcome = outcomeFailed
	case r.incompleteLocked():
		r.Outcome = outcomePartial
	default:
		r.Outcome = outcomeComplete
	}
	return r.Outcome
}

func (r *siteResult) incompleteLocked() bool {
	if len(r.omissions) > 0 {
		return true
	}
	for _, e := range r.endpoints {
		if e.Failed > 0 || e.Skipped > 0 {
			return true
		}
	}
	return false
}

// endpointList returns the endpoint outcomes sorted by endpoint.
func (r *siteResult) endpointList() []endpointOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := slices.Sorted(maps.Keys(r.endpoints))
	out := make([]endpointOutcome, 0, len(keys))
	for _, k := range keys {
		e := *r.endpoints[k]
		if e.Errors != nil {
			e.Errors = maps.Clone(e.Errors)
		}
		out = append(out, e)
	}
	return out
}

// omissionList returns the omissions sorted by family and reason.
func (r *siteResult) omissionList() []omission {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := slices.SortedFunc(maps.Keys(r.omissions), func(a, b [2]string) int {
		if c := strings.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return strings.Compare(a[1], b[1])
	})
	out := make([]omission, 0, len(keys))
	for _, k := range keys {
		out = append(out, omission{Family: k[0], Reason: k[1], Count: r.omissions[k]})
	}
	return out
}

// incompleteEndpoints returns the endpoints with failed or skipped
// calls, sorted.
func (r *siteResult) incompleteEndpoints() []string {
	var out []string
	for _, e := range r.endpointList() {
		if e.Failed > 0 || e.Skipped > 0 {
			out = append(out, e.Endpoint)
		}
	}
	return out
}

// description is the readable collection limitation written into
// metadata.scope.description.
func (r *siteResult) description() string {
	var b strings.Builder
	fmt.Fprintf(&b, "HPE Aruba Networking Central site %q (site ID %s). Collection %s", r.SiteName, r.SiteID, r.Outcome)
	if eps := r.incompleteEndpoints(); len(eps) > 0 {
		fmt.Fprintf(&b, "; incomplete endpoints: %s", strings.Join(eps, ", "))
	}
	if om := r.omissionList(); len(om) > 0 {
		parts := make([]string, len(om))
		for i, o := range om {
			parts[i] = fmt.Sprintf("%d %s (%s)", o.Count, o.Family, o.Reason)
		}
		fmt.Fprintf(&b, "; omitted records: %s", strings.Join(parts, ", "))
	}
	b.WriteString(". Connected clients only; configuration intent is not collected.")
	return b.String()
}

// metadataSummary is the namespaced collection summary attached to the
// document metadata. It is optional for OSIRIS JSON consumers: the core
// graph never depends on it.
func (r *siteResult) metadataSummary(sourceID string) map[string]any {
	summary := map[string]any{
		"outcome":   r.Outcome,
		"site_id":   r.SiteID,
		"endpoints": r.endpointList(),
	}
	if om := r.omissionList(); len(om) > 0 {
		summary["omitted"] = om
	}
	if sourceID != "" {
		summary["source_id"] = sourceID
	}
	return map[string]any{"collection": summary}
}
