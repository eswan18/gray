package wire

// ListParams are a list's paging and order, as a request gives them: Limit
// rows (0 for the server's default) after skipping Offset, ordered by the
// sort key Sort (empty for the list's default), "asc" or "desc" by Order
// (empty for ascending). Each list has its own sort keys.
type ListParams struct {
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Sort   string `json:"sort"`
	Order  string `json:"order"`
}
