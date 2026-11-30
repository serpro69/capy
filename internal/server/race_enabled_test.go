//go:build race

package server

// raceEnabled reports a race-detector build, whose instrumentation slows
// CPU-bound tests several times over; timing guards scale their limits by it.
const raceEnabled = true
