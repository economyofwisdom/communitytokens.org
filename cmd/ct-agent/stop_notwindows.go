//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// drainSignal asks run to drain: SIGTERM, which supervisors and service managers send to stop a
// process.
var drainSignal os.Signal = syscall.SIGTERM

// notifyStops sends the stop signals on sigs: SIGTERM, and Ctrl-C (os.Interrupt), which stops at
// once. reset gives them back to the system.
func notifyStops(sigs chan<- os.Signal) (reset func()) {
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	return func() { signal.Stop(sigs) }
}
