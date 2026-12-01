package filter

// ParseRebuilt parses SQL that Parse rebuilt: it removes the COLLATE "C"
// clauses Parse adds, which a user may not write, and parses the rest as
// Parse does, adding them back. Rebuilding is idempotent when
// ParseRebuilt(e.SQL()).SQL() is e.SQL().
func ParseRebuilt(sql string) (Expr, error) { return parseRebuilt(sql) }
