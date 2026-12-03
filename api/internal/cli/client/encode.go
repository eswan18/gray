package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/eswan18/gray/api/wire"
)

// jsonBody encodes v, a wire request type, as the request's body: exactly
// the members the type encodes, and nothing else, since the server refuses
// any member its type does not have. The create types and CompleteRequest
// leave an absent optional member out (omitzero), and a patch leaves out
// what it does not set and sends null for what it clears, so the body needs
// no further change. <, > and & are written as they are.
func jsonBody(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("client: encoding the request: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// listQuery is a list's paging and order as a query string: limit and
// offset when above 0, sort and order when not empty. Nothing else, and no
// parameter with an empty value.
func listQuery(lp wire.ListParams) url.Values {
	q := url.Values{}
	if lp.Limit > 0 {
		q.Set("limit", strconv.Itoa(lp.Limit))
	}
	if lp.Offset > 0 {
		q.Set("offset", strconv.Itoa(lp.Offset))
	}
	if lp.Sort != "" {
		q.Set("sort", lp.Sort)
	}
	if lp.Order != "" {
		q.Set("order", lp.Order)
	}
	return q
}

// taskQuery is GET /tasks's query string: listQuery's, and where, filter_id
// and project_id when given. An empty where is left out, which the server
// reads as it reads an empty one: the default list.
func taskQuery(p wire.TaskListParams) url.Values {
	q := listQuery(p.ListParams)
	if p.Where != nil && *p.Where != "" {
		q.Set("where", *p.Where)
	}
	if p.FilterID != nil {
		q.Set("filter_id", p.FilterID.String())
	}
	if p.ProjectID != nil {
		q.Set("project_id", p.ProjectID.String())
	}
	return q
}

// refSegment is a task reference as one escaped path segment. A reference
// that would make no segment at all ("", "." or "..") is refused unsent:
// the path would name another route, or be rewritten on the way.
func refSegment(ref string) (string, error) {
	switch ref {
	case "", ".", "..":
		return "", fmt.Errorf("client: %q is not a task reference", ref)
	}
	return url.PathEscape(ref), nil
}
