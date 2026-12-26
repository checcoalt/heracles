package api

import "math"

// clampInt32 narrows an int to the wire's int32, saturating at either bound
// instead of wrapping.
func clampInt32(n int) int32 {
	switch {
	case n > math.MaxInt32:
		return math.MaxInt32
	case n < math.MinInt32:
		return math.MinInt32
	}
	return int32(n) // #nosec G115 -- bounded just above.
}

// clampToInt64 narrows a number of bytes to the wire's int64, saturating instead of wrapping.
func clampToInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}
