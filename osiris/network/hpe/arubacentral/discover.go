// discover.go - Cluster auto-detection for the HPE Aruba Networking
// Central OSIRIS JSON producer.
//
// New Central has no "which cluster hosts my account" endpoint. When
// neither --cluster nor --base-url is given, every published cluster is
// probed concurrently with the access token on a cheap authenticated
// endpoint and every answer is classified (accepted, rejected,
// rate limited, other error). Exactly one accepting cluster is used.
// More than one accepting cluster is ambiguous and stops the run with
// guidance to pass --cluster and no accepting cluster reports how
// each probe ended. Probes never follow redirects and are canceled
// once all have answered or the run is canceled. An explicit --cluster
// is always preferred: it avoids sending the token to every cluster.
//
// OSIRIS JSON Producer for HPE Aruba Networking Central introduction:
// [OSIRIS-JSON-HPE-ARUBA-NETWORKING]: https://docs.osirisjson.org/osiris-producers/network/hpe
// [OSIRIS-JSON-SPEC]: https://osirisjson.org/en/specification

package arubacentral

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// defaultProbeTimeout bounds one cluster probe.
const defaultProbeTimeout = 6 * time.Second

// probePath is a cheap authenticated endpoint used only to test
// whether a cluster accepts the token.
const probePath = "/network-monitoring/v1/switches?limit=1"

// Probe results.
const (
	probeAccepted    = "accepted"
	probeRejected    = "rejected"
	probeRateLimited = "rate_limited"
	probeError       = "error"
)

// clusterCandidate pairs a cluster short code with its base URL.
type clusterCandidate struct {
	cluster string
	baseURL string
}

// candidateClusters returns every customer-facing cluster, sorted by
// short code. "internal" is HPE-internal and excluded.
func candidateClusters() []clusterCandidate {
	candidates := make([]clusterCandidate, 0, len(clusterBaseURLs))
	for cluster, u := range clusterBaseURLs {
		if cluster == "internal" {
			continue
		}
		candidates = append(candidates, clusterCandidate{cluster: cluster, baseURL: u})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].cluster < candidates[j].cluster })
	return candidates
}

// DetectCluster probes every known cluster with accessToken and returns
// the short code and base URL of the single one that accepts it.
func DetectCluster(ctx context.Context, accessToken string) (string, string, error) {
	return detectClusterAmong(ctx, candidateClusters(), accessToken, defaultProbeTimeout)
}

// detectClusterAmong implements DetectCluster over an explicit
// candidate list and timeout.
func detectClusterAmong(ctx context.Context, candidates []clusterCandidate, accessToken string, probeTimeout time.Duration) (string, string, error) {
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("no candidate clusters to probe")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		c       clusterCandidate
		outcome string
	}
	probeClient := &http.Client{Timeout: probeTimeout, CheckRedirect: noRedirect}
	results := make(chan result, len(candidates))
	for _, c := range candidates {
		go func(c clusterCandidate) {
			results <- result{c: c, outcome: probeCluster(ctx, probeClient, c.baseURL, accessToken)}
		}(c)
	}
	var accepted []clusterCandidate
	byOutcome := map[string][]string{}
	for range candidates {
		r := <-results
		if r.outcome == probeAccepted {
			accepted = append(accepted, r.c)
		}
		byOutcome[r.outcome] = append(byOutcome[r.outcome], r.c.cluster)
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	switch len(accepted) {
	case 1:
		return accepted[0].cluster, accepted[0].baseURL, nil
	case 0:
		var parts []string
		for _, o := range []string{probeRejected, probeRateLimited, probeError} {
			if names := byOutcome[o]; len(names) > 0 {
				sort.Strings(names)
				parts = append(parts, fmt.Sprintf("%s: %s", o, strings.Join(names, ",")))
			}
		}
		return "", "", fmt.Errorf("the access token was not accepted by any known cluster (%s); verify the credentials or pass --cluster/--base-url", strings.Join(parts, "; "))
	default:
		names := make([]string, len(accepted))
		for i, a := range accepted {
			names[i] = a.cluster
		}
		sort.Strings(names)
		return "", "", fmt.Errorf("the access token was accepted by several clusters (%s); pass --cluster explicitly", strings.Join(names, ", "))
	}
}

// probeCluster classifies one cluster's answer to the probe request.
func probeCluster(ctx context.Context, client *http.Client, baseURL, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+probePath, nil)
	if err != nil {
		return probeError
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return probeError
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return probeAccepted
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return probeRejected
	case resp.StatusCode == http.StatusTooManyRequests:
		return probeRateLimited
	default:
		return probeError
	}
}
