//go:build !race

package automations

// raceDetector says the tests run with the race detector, which slows
// them; timing checks allow for it.
const raceDetector = false
