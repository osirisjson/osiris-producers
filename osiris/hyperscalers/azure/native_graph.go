// native_graph.go - Azure Resource Graph queries for the OSIRIS JSON
// Microsoft Azure producer native acquisition path.
//
// The collectors in client.go issue "az graph query -q <KQL> --first N
// [--skip-token T]" and read the Azure CLI output object
// ({"count", "data", "skip_token", "total_records"}). serveGraph
// answers those calls with one POST to the Resource Graph resources
// operation per call, scoped explicitly to the exported subscription,
// and returns the same object, so every caller keeps its own paging
// loop and decoding unchanged.

package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
)

// resourceGraphAPIVersion is the Microsoft.ResourceGraph API version of
// the resources query operation.
const resourceGraphAPIVersion = "2021-03-01"

// resourceGraphPath is the tenant-level Resource Graph query operation.
const resourceGraphPath = "/providers/Microsoft.ResourceGraph/resources"

// graphFamily names Resource Graph queries in the acquisition summary.
const graphFamily = "graph query"

// graphRequest is the Resource Graph query request body.
type graphRequest struct {
	Subscriptions []string     `json:"subscriptions"`
	Query         string       `json:"query"`
	Options       graphOptions `json:"options"`
}

type graphOptions struct {
	Top          int    `json:"$top,omitempty"`
	SkipToken    string `json:"$skipToken,omitempty"`
	ResultFormat string `json:"resultFormat"`
}

// graphResponse is the Resource Graph query response body.
type graphResponse struct {
	TotalRecords    int64           `json:"totalRecords"`
	Count           int64           `json:"count"`
	ResultTruncated string          `json:"resultTruncated"`
	SkipToken       string          `json:"$skipToken"`
	Data            json.RawMessage `json:"data"`
}

// azGraphOutput is the object the Azure CLI prints for az graph query.
type azGraphOutput struct {
	Count        int64           `json:"count"`
	Data         json.RawMessage `json:"data"`
	SkipToken    *string         `json:"skip_token"`
	TotalRecords int64           `json:"total_records"`
}

// parseGraphQuery reads the query, page size and skip token of an
// "graph query" argument list. ok is false for any other command or
// flag, which leaves the call to the Azure CLI.
func parseGraphQuery(args []string) (query string, first int, skipToken string, ok bool) {
	if len(args) < 4 || args[0] != "graph" || args[1] != "query" {
		return "", 0, "", false
	}
	for i := 2; i < len(args); i += 2 {
		if i+1 >= len(args) {
			return "", 0, "", false
		}
		v := args[i+1]
		switch args[i] {
		case "-q", "--graph-query", "--q":
			query = v
		case "--first":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				return "", 0, "", false
			}
			first = n
		case "--skip-token":
			skipToken = v
		default:
			return "", 0, "", false
		}
	}
	if query == "" {
		return "", 0, "", false
	}
	return query, first, skipToken, true
}

// serveGraph answers an az graph query call with one Resource Graph
// request scoped to subscription sub. handled is false when args are
// not a graph query this backend serves.
func (n *nativeBackend) serveGraph(args []string, sub string) ([]byte, bool, error) {
	if n == nil {
		return nil, false, nil
	}
	query, first, skipToken, ok := parseGraphQuery(args)
	if !ok {
		return nil, false, nil
	}
	if !isGUID(sub) {
		return nil, true, fmt.Errorf("native %s: subscription %q is not a subscription ID (GUID)", graphFamily, sub)
	}
	req := graphRequest{
		Subscriptions: []string{sub},
		Query:         query,
		Options:       graphOptions{Top: first, SkipToken: skipToken, ResultFormat: "objectArray"},
	}
	body, err := n.arm.post(context.Background(), resourceGraphPath, resourceGraphAPIVersion, req)
	if err != nil {
		n.record(graphFamily, 0, 0, err)
		return nil, true, fmt.Errorf("native %s: %w", graphFamily, err)
	}
	var resp graphResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		n.record(graphFamily, 1, 0, err)
		return nil, true, fmt.Errorf("native %s: decoding response: %w", graphFamily, err)
	}
	n.record(graphFamily, 1, int(resp.Count), nil)
	if resp.ResultTruncated == "true" && resp.SkipToken == "" {
		n.logger.Warn("Resource Graph result truncated without a skip token, later rows are not returned",
			"count", resp.Count, "total_records", resp.TotalRecords)
	}
	out := azGraphOutput{Count: resp.Count, Data: resp.Data, TotalRecords: resp.TotalRecords}
	if len(out.Data) == 0 || string(out.Data) == "null" {
		out.Data = json.RawMessage("[]")
	}
	if resp.SkipToken != "" {
		out.SkipToken = &resp.SkipToken
	}
	encoded, err := json.Marshal(out)
	return encoded, true, err
}
