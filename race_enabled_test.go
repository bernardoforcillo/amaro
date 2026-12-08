//go:build race

package amaro_test

// raceEnabled reports whether tests run under the race detector, which
// changes allocation behaviour (sync.Pool drops items at random).
const raceEnabled = true
