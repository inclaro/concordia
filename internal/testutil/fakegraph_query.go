package testutil

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/diag"
)

var fakeNodeQueryPattern = regexp.MustCompile(
	`^MATCH \(n:(\w+)\) RETURN (count\(n\)|id\(n\), properties\(n\)(?:, n\.name)?|id\(n\), labels\(n\), n\.qualified_name, n\.file_path, n\.start_line)$`)

var fakeQueryPattern = regexp.MustCompile(
	`^MATCH \(a:(\w+)\)-\[r:(\w+)\]->\(b\)(?: WHERE a\.file_path (STARTS WITH|=) '([^']*)')? RETURN (.+)$`)

// fakeIDColumn is the column of the node ID of a node query.
const fakeIDColumn = "id(n)"

// outputBudgetReason is the truncation reason of a page that the output budget cuts.
const outputBudgetReason = "output_budget"

// fakeResult is the columns and all rows of a query, before paging.
type fakeResult struct {
	columns []string
	rows    [][]any
}

// queryReq holds the parsed arguments of one `query_graph` call.
type queryReq struct {
	args   map[string]any
	cypher string
	cursor string
	offset int
}

// pageWindow describes the slice of rows returned for one page.
type pageWindow struct {
	reason string
	offset int
	size   int
}

// nodeQuery is a parsed `MATCH (n:<label>) RETURN <ret>` query.
type nodeQuery struct {
	label string
	ret   string
}

// edgeFilter is the source node label, edge type and optional file-path predicate of an edge query.
type edgeFilter struct {
	label    string
	edgeType string
	op       string
	value    string
}

// countSpec describes a single-column count query response.
type countSpec struct {
	column string
	count  int
}

// query runs a `query_graph` call: a snapshot of all matching rows, cut into
// pages by max_rows, by the output budget and by PageRows. A cut page has
// has_more, truncated and, unless NoCursor is set, a next_cursor.
func (g *FakeGraph) query(args map[string]any) (any, error) {
	req := &queryReq{args: args}
	req.cypher, _ = args["query"].(string)
	req.cursor, _ = args["cursor"].(string)

	if req.cursor == "" {
		g.Queries = append(g.Queries, req.cypher)
	}

	result, err := g.matchRows(req)
	if err != nil {
		return nil, err
	}

	if err := req.parseCursor(); err != nil {
		return nil, err
	}

	window := g.pageWindow(req, &result)

	return g.queryPage(&result, &window), nil
}

// parseCursor sets the row offset from a `query_graph` cursor; no cursor is offset 0.
func (r *queryReq) parseCursor() error {
	if r.cursor == "" {
		return nil
	}

	n, err := strconv.Atoi(strings.TrimPrefix(r.cursor, cursorPrefix))
	if err != nil || !strings.HasPrefix(r.cursor, cursorPrefix) {
		return diag.Fail(diag.OBS001, diag.Detail("query_graph: bad cursor "+r.cursor))
	}

	r.offset = n

	return nil
}

// pageWindow gives the number of rows of a page and the reason for a cut, when
// remaining rows are left: max_rows, then the output budget, then PageRows.
func (g *FakeGraph) pageWindow(req *queryReq, result *fakeResult) pageWindow {
	window := pageWindow{offset: req.offset, size: len(result.rows) - req.offset}

	if limit := intArg(req.args["max_rows"], defaultFakeMaxRows); limit > 0 && limit < window.size {
		window.size, window.reason = limit, "page_limit"
	}

	if g.budgetCuts(req, &window) {
		window.size, window.reason = g.BudgetRows, outputBudgetReason
	}

	if g.PageRows > 0 && g.PageRows < window.size {
		window.size, window.reason = g.PageRows, outputBudgetReason
	}

	return window
}

// budgetCuts tells if the output budget cuts a page of window.size rows.
func (g *FakeGraph) budgetCuts(req *queryReq, window *pageWindow) bool {
	if g.BudgetRows <= 0 || g.BudgetRows >= window.size {
		return false
	}

	return intArg(req.args["max_output_tokens"], 0) < fakeLargeBudget
}

// queryPage makes the response for the page described by window.
func (g *FakeGraph) queryPage(result *fakeResult, window *pageWindow) map[string]any {
	total := len(result.rows)
	end := min(window.offset+window.size, total)
	rows := result.rows[min(window.offset, total):end]
	more := end < total

	res := map[string]any{
		"columns":        result.columns,
		"rows":           rows,
		"returned":       len(rows),
		totalKey:         total,
		"total_relation": "eq",
		"has_more":       more,
		"truncated":      more,
	}

	if more {
		res["truncation_reason"] = window.reason
		res["next_offset"] = end

		if !g.NoCursor {
			res["next_cursor"] = cursorPrefix + strconv.Itoa(end)
		}
	}

	return res
}

// matchRows gives the columns and all rows of a query that the fake knows: the
// File listing, a node query, an edge query, or the count of an edge query.
func (g *FakeGraph) matchRows(req *queryReq) (fakeResult, error) {
	if req.cypher == fileQuery {
		return g.fileRows(), nil
	}

	if nm := fakeNodeQueryPattern.FindStringSubmatch(req.cypher); nm != nil {
		return g.matchNodes(nodeQuery{label: nm[1], ret: nm[2]})
	}

	m := fakeQueryPattern.FindStringSubmatch(req.cypher)
	if m == nil {
		return fakeResult{}, diag.Fail(diag.OBS001, diag.Detail("fake cannot parse: "+req.cypher))
	}

	filter := edgeFilter{label: m[1], edgeType: m[2], op: m[3], value: m[4]}
	ret := m[5]
	matching := g.matchingEdges(&filter)

	if ret == "count(r)" {
		return countResult(countSpec{column: "COUNT(r)", count: len(matching)}), nil
	}

	return g.edgeRows(matching, strings.Split(ret, ", ")), nil
}

// fileRows lists the file path of each `File` node.
func (g *FakeGraph) fileRows() fakeResult {
	rows := [][]any{}

	for i := range g.Nodes {
		if g.Nodes[i].Label == fileLabel {
			rows = append(rows, []any{g.Nodes[i].Path})
		}
	}

	return fakeResult{columns: []string{"f.file_path"}, rows: rows}
}

// countResult is the result of a count query: no row for a count of 0, as CBM gives it.
func countResult(spec countSpec) fakeResult {
	rows := [][]any{}
	if spec.count > 0 {
		rows = [][]any{{strconv.Itoa(spec.count)}}
	}

	return fakeResult{columns: []string{spec.column}, rows: rows}
}

// edgeRows gives one row for each edge, with the requested columns.
func (g *FakeGraph) edgeRows(edges []FakeEdge, columns []string) fakeResult {
	rows := make([][]any, 0, len(edges))

	for _, e := range edges {
		row := make([]any, len(columns))
		for i, c := range columns {
			row[i] = g.column(e, c)
		}

		rows = append(rows, row)
	}

	return fakeResult{columns: columns, rows: rows}
}

// matchNodes answers `MATCH (n:<label>) RETURN count(n)` and
// `MATCH (n:<label>) RETURN id(n), properties(n)`, with the column `n.name`
// when asked. The properties are a JSON object in a string, as CBM gives them;
// as in CBM, the node property `name` is not in them, only in its own column.
func (g *FakeGraph) matchNodes(query nodeQuery) (fakeResult, error) {
	var matching []FakeNode

	for i := range g.Nodes {
		if g.Nodes[i].Label == query.label {
			matching = append(matching, g.Nodes[i])
		}
	}

	if query.ret == "count(n)" {
		return countResult(countSpec{column: "COUNT(n)", count: len(matching)}), nil
	}

	if strings.HasPrefix(query.ret, "id(n), labels(n)") {
		return g.nodeLabelRows(matching), nil
	}

	return g.nodePropertyRows(matching, query)
}

// nodeLabelRows gives the ID, labels, qualified name, file path and start line of each node.
func (g *FakeGraph) nodeLabelRows(nodes []FakeNode) fakeResult {
	rows := make([][]any, 0, len(nodes))

	for i := range nodes {
		rows = append(rows, []any{
			nodes[i].ID, nodeLabelsJSON(&nodes[i]), g.qualifiedName(&nodes[i]), nodes[i].Path, strconv.Itoa(nodes[i].Line),
		})
	}

	return fakeResult{
		columns: []string{fakeIDColumn, "labels(n)", "n.qualified_name", "n.file_path", "n.start_line"},
		rows:    rows,
	}
}

// nodePropertyRows gives the ID and the properties of each node, and the name when requested.
func (g *FakeGraph) nodePropertyRows(nodes []FakeNode, q nodeQuery) (fakeResult, error) {
	withName := strings.HasSuffix(q.ret, ", n.name")

	columns := []string{fakeIDColumn, "properties(n)"}
	if withName {
		columns = append(columns, "n.name")
	}

	rows := make([][]any, 0, len(nodes))

	for i := range nodes {
		data, err := g.nodePropertiesJSON(&nodes[i])
		if err != nil {
			return fakeResult{}, err
		}

		row := []any{nodes[i].ID, data}
		if withName {
			row = append(row, nodes[i].Props[fakeNameProp])
		}

		rows = append(rows, row)
	}

	return fakeResult{columns: columns, rows: rows}, nil
}

// nodePropertiesJSON gives the value of `properties(n)`: the qualified name, the
// file path and the properties of the node, without `name`, as a JSON object.
func (g *FakeGraph) nodePropertiesJSON(n *FakeNode) (string, error) {
	props := map[string]string{qualifiedNameProp: g.qualifiedName(n), filePathProp: n.Path}
	maps.Copy(props, n.Props)
	delete(props, fakeNameProp)

	data, err := json.Marshal(props)
	if err != nil {
		return "", fmt.Errorf("fake node properties: %w", err)
	}

	return string(data), nil
}

// matchingEdges gives the edges of one type from nodes of one label, optionally
// limited to a source file path (op "=") or path prefix (op "STARTS WITH").
func (g *FakeGraph) matchingEdges(filter *edgeFilter) []FakeEdge {
	var matching []FakeEdge

	for i := range g.Edges {
		if filter.matches(&g.Edges[i]) {
			matching = append(matching, g.Edges[i])
		}
	}

	return matching
}

// matches tells if an edge passes the label, edge type and optional WHERE clause of a query.
func (f *edgeFilter) matches(edge *FakeEdge) bool {
	if edge.From.Label != f.label || edge.Type != f.edgeType {
		return false
	}

	switch f.op {
	case "STARTS WITH":
		return strings.HasPrefix(edge.From.Path, f.value)
	case "=":
		return edge.From.Path == f.value
	default:
		return true
	}
}

// column gives the value of one column of an edge query for an edge.
func (g *FakeGraph) column(edge FakeEdge, col string) string {
	switch col {
	case "id(a)":
		return edge.From.ID
	case "labels(a)":
		return nodeLabelsJSON(edge.From)
	case "id(b)":
		return edge.To.ID
	case "labels(b)":
		return nodeLabelsJSON(edge.To)
	case "properties(r)":
		return propsJSON(edge.Props)
	}

	if name, ok := strings.CutPrefix(col, "a."); ok {
		return g.nodeColumn(edge.From, name)
	}

	if name, ok := strings.CutPrefix(col, "b."); ok {
		return g.nodeColumn(edge.To, name)
	}

	return edge.Props[strings.TrimPrefix(col, "r.")]
}

// nodeColumn gives the value of the column `<node>.<field>` for a node.
func (g *FakeGraph) nodeColumn(n *FakeNode, field string) string {
	switch field {
	case qualifiedNameProp:
		return g.qualifiedName(n)
	case filePathProp:
		return n.Path
	case "start_line":
		return strconv.Itoa(n.Line)
	default:
		return n.Props[field]
	}
}

// propsJSON gives edge properties as a JSON object.
func propsJSON(props map[string]string) string {
	data, err := json.Marshal(props)
	if err != nil {
		return "{}"
	}

	return string(data)
}

// qualifiedName gives the qualified name of a node as CBM does: a project
// prefix, except for the pseudo nodes that start with `__` (`__image__<repo>`,
// `__route__...`, `__env__<name>`, `__chart__...`), which are shared by the whole project.
func (g *FakeGraph) qualifiedName(n *FakeNode) string {
	if strings.HasPrefix(n.QN, "__") {
		return n.QN
	}

	return g.Project + "." + n.QN
}

func nodeLabelsJSON(n *FakeNode) string {
	return `["` + n.Label + `"]`
}
