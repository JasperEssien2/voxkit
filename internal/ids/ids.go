// Package ids generates process-unique identifiers.
package ids

import (
	"strconv"
	"sync/atomic"
	"time"
)

var lastTimestamp atomic.Int64

// NewTimestampID returns a digits-only, process-unique timestamp ID. When two
// calls observe the same clock value, the latter advances by one nanosecond,
// so IDs are strictly increasing within a process.
func NewTimestampID() string {
	candidate := time.Now().UTC().UnixNano()
	for {
		previous := lastTimestamp.Load()
		if candidate <= previous {
			candidate = previous + 1
		}
		if lastTimestamp.CompareAndSwap(previous, candidate) {
			return strconv.FormatInt(candidate, 10)
		}
	}
}
