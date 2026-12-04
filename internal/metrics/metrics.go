package metrics

import "sync/atomic"

// Metrics tracks runtime counters using lock-free atomic operations.
type Metrics struct {
	MessagesReceived atomic.Int64
	MicroSummaries   atomic.Int64
	FinalSummaries   atomic.Int64
	AICallsFailed    atomic.Int64
}
