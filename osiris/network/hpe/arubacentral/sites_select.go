// sites_select.go - Site selection for the HPE Aruba Networking
// Central OSIRIS JSON producer.
//
// Sites are always resolved to their native site ID (scopeId) before
// collection and every later join uses that ID:
//
//   - --site takes comma-separated selectors, each matching a site ID
//     exactly or a site name, a name shared by several sites is
//     ambiguous and must be given as a site ID instead.
//   - --all selects every site of the account.
//   - otherwise the sites are listed on stderr and the user picks a
//     subset by number ("1", "1,3,5", "1-4", "all").
//
// A failed or empty site listing stops the run: collection never falls
// back to an unfiltered, account-wide export.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// siteNativeID returns the native identifier of a site: scopeId, or id
// when scopeId is absent.
func siteNativeID(s Site) string {
	if s.ScopeID != "" {
		return s.ScopeID
	}
	return s.ID
}

// allSiteRefs returns every site with a native ID, in listed order.
func allSiteRefs(sites []Site) []SiteRef {
	out := make([]SiteRef, 0, len(sites))
	for _, s := range sites {
		if id := siteNativeID(s); id != "" {
			out = append(out, SiteRef{ID: id, Name: s.ScopeName})
		}
	}
	return out
}

// resolveSiteSelectors resolves --site selectors (site IDs or names)
// to sites. An unknown selector or a name shared by several sites is
// an error, duplicates are collapsed.
func resolveSiteSelectors(sites []Site, selectors []string) ([]SiteRef, error) {
	byID := map[string]Site{}
	byName := map[string][]Site{}
	for _, s := range sites {
		id := siteNativeID(s)
		if id == "" {
			continue
		}
		byID[id] = s
		byName[s.ScopeName] = append(byName[s.ScopeName], s)
	}
	seen := map[string]bool{}
	var out []SiteRef
	for _, sel := range selectors {
		var s Site
		if hit, ok := byID[sel]; ok {
			s = hit
		} else {
			matches := byName[sel]
			switch len(matches) {
			case 0:
				return nil, fmt.Errorf("unknown site %q: no site has this name or site ID", sel)
			case 1:
				s = matches[0]
			default:
				ids := make([]string, len(matches))
				for i, m := range matches {
					ids[i] = siteNativeID(m)
				}
				return nil, fmt.Errorf("site name %q is ambiguous (site IDs %s); pass the site ID instead", sel, strings.Join(ids, ", "))
			}
		}
		id := siteNativeID(s)
		if !seen[id] {
			seen[id] = true
			out = append(out, SiteRef{ID: id, Name: s.ScopeName})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no sites selected")
	}
	return out, nil
}

// selectSitesInteractive prints a numbered site table to stderr and
// reads the selection from in. Blank input or "all" flag selects every
// site.
func selectSitesInteractive(sites []Site, in io.Reader) ([]SiteRef, error) {
	refs := allSiteRefs(sites)
	if len(refs) == 0 {
		return nil, fmt.Errorf("the account has no sites with a site ID")
	}
	counts := map[string]int{}
	for _, s := range sites {
		if s.DeviceCount != nil {
			counts[siteNativeID(s)] = *s.DeviceCount
		}
	}
	fmt.Fprintf(os.Stderr, "\nSites in this Aruba Central account:\n\n")
	maxName := len("Site name")
	for _, r := range refs {
		maxName = max(maxName, len(r.Name))
	}
	fmt.Fprintf(os.Stderr, "%-4s  %-*s  %s\n", "No", maxName, "Site name", "Devices")
	fmt.Fprintf(os.Stderr, "%-4s  %-*s  %s\n", "----", maxName, strings.Repeat("-", maxName), "-------")
	for i, r := range refs {
		fmt.Fprintf(os.Stderr, "%-4d  %-*s  %d\n", i+1, maxName, r.Name, counts[r.ID])
	}
	fmt.Fprintf(os.Stderr, "\nSelect sites (e.g. 1,3,5 or 1-4 or 'all'; Enter for all): ")
	input, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && (err != io.EOF || input == "") {
		return nil, fmt.Errorf("reading site selection: %w", err)
	}
	input = strings.TrimSpace(input)
	if input == "" || strings.EqualFold(input, "all") {
		return refs, nil
	}
	indices, err := parseSiteSelection(input, len(refs))
	if err != nil {
		return nil, err
	}
	out := make([]SiteRef, len(indices))
	for i, idx := range indices {
		out[i] = refs[idx]
	}
	return out, nil
}

// parseSiteSelection parses an interactive selection string into
// 0-based indices. Supports "all", individual numbers "1,3,5", ranges
// "30-55" and combinations "1,3,30-55".
func parseSiteSelection(input string, count int) ([]int, error) {
	if strings.EqualFold(strings.TrimSpace(input), "all") {
		indices := make([]int, count)
		for i := range indices {
			indices[i] = i
		}
		return indices, nil
	}
	seen := map[int]bool{}
	var indices []int
	add := func(n int) {
		if !seen[n-1] {
			seen[n-1] = true
			indices = append(indices, n-1)
		}
	}
	for p := range strings.SplitSeq(input, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if lo, hi, ok := strings.Cut(p, "-"); ok {
			loNum, errLo := strconv.Atoi(strings.TrimSpace(lo))
			hiNum, errHi := strconv.Atoi(strings.TrimSpace(hi))
			if errLo != nil || errHi != nil || loNum < 1 || hiNum < 1 || loNum > count || hiNum > count {
				return nil, fmt.Errorf("invalid range %q: enter numbers between 1 and %d", p, count)
			}
			if loNum > hiNum {
				return nil, fmt.Errorf("invalid range %q: start must be <= end", p)
			}
			for n := loNum; n <= hiNum; n++ {
				add(n)
			}
			continue
		}
		num, err := strconv.Atoi(p)
		if err != nil || num < 1 || num > count {
			return nil, fmt.Errorf("invalid selection %q: enter numbers between 1 and %d", p, count)
		}
		add(num)
	}
	if len(indices) == 0 {
		return nil, fmt.Errorf("no sites selected")
	}
	return indices, nil
}
