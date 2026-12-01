package pgparse

// Unexported entry points for the tests.
var (
	// ParseWhereUnlimited is ParseWhere without its MaxInputBytes check,
	// so the tests can show the margin beyond the limit.
	ParseWhereUnlimited = func(expr string) (*Node, error) { return parseWhere(expr, whereSuffix) }
	OnNonMainThread     = onNonMainThread
	IsMainThread        = isMainThread
	ThreadStackSize     = threadStackSize
	MainStackLimit      = mainStackLimit
	CheckStackSize      = checkStackSize
)

const MinThreadStack = minThreadStack
