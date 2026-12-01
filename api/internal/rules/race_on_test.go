//go:build race

package rules

// raceSlowdown scales the timing bounds in the tests: the race detector
// slows the occurrence search by up to twenty times.
const raceSlowdown = 20
