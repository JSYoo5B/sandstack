//go:build !unix

package server_test

import (
	"testing"
	"time"
)

var processStarted = time.Now()

// processTime is the wall clock where the CPU time is not at hand.
func processTime(*testing.T) time.Duration { return time.Since(processStarted) }
