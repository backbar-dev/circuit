//go:build race

package backbar

// raceDetector is true when the tests run under -race, which slows the
// class rule about tenfold.
const raceDetector = true
