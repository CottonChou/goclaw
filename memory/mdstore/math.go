package mdstore

import "math"

// mathLog is a tiny indirection so ftsindex.go can call log() without
// importing the math package itself (keeps the file focused on indexing).
func mathLog(x float64) float64 { return math.Log(x) }
