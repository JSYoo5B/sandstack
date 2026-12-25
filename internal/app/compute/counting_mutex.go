package compute

import (
	"sync"
	"sync/atomic"
)

// countingMutex counts its write locks. While the count stays the same, what it
// guards has not changed.
type countingMutex struct {
	sync.RWMutex
	count atomic.Uint64
}

func (m *countingMutex) Lock() {
	m.RWMutex.Lock()
	m.count.Add(1)
}

func (m *countingMutex) writes() uint64 { return m.count.Load() }
