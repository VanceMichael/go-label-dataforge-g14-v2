package worker

import (
	"math"
	"time"
)

func boundedBackoff(attempt int, base, maximum time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if base <= 0 {
		base = time.Second
	}
	if maximum < base {
		maximum = base
	}
	power := math.Pow(2, float64(attempt-1))
	delay := time.Duration(float64(base) * power)
	if delay < 0 || delay > maximum {
		return maximum
	}
	return delay
}
