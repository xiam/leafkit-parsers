//go:build race

package parsertest

// raceEnabled skips the memory check: the race detector makes the scan of
// the generated input many times slower and changes heap figures.
const raceEnabled = true
