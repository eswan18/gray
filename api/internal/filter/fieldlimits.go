package filter

// The cost model's assumptions about what a task holds, exported so that
// TestFieldLimitsAgree (internal/dbtest) can hold them to the server's
// limits in Go and to the database's constraints (migration 0008). This
// package may import neither of those, so that test is what keeps the
// three from drifting apart.
const (
	// BytesPerChar is the factor the model sizes text by: the most bytes a
	// character takes in UTF-8, the database's encoding. The server's
	// limits and the database's constraints count characters; columnBytes
	// and labelBytes are those counts times BytesPerChar.
	BytesPerChar = 4
	// LabelsPerTask is the most labels the model assumes a task has.
	LabelsPerTask = labelsCount
	// LabelBytes is the most bytes the model assumes one label's name has.
	LabelBytes = labelBytes
)

// ColumnBytes is the most bytes the model assumes a value of column of
// api.tasks has, and false for a column it does not size by the server's
// limits (a fixed-size column).
func ColumnBytes(column string) (int64, bool) {
	n, ok := columnBytes[column]
	return n, ok
}
