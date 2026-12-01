//go:build !race

package rules

// raceSlowdown is how much the race detector slows the occurrence search,
// up to twenty times. The tests that repeat heavy work do less of it under
// the race detector.
const raceSlowdown = 1
