//go:build windows

package main

import (
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/windows"
)

// ctrlBreak is Ctrl-Break (CTRL_BREAK_EVENT), the one console event a supervisor can send to a
// ct-agent it started in a process group of its own, and the drain request on Windows.
type ctrlBreak struct{}

func (ctrlBreak) String() string { return "Ctrl-Break" }
func (ctrlBreak) Signal()        {}

var drainSignal os.Signal = ctrlBreak{}

var setConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

// notifyStops sends the stop signals on sigs. Go delivers Ctrl-C and Ctrl-Break alike as
// os.Interrupt, so a console control handler of the agent's own, which Windows calls before Go's,
// takes Ctrl-Break and sends drainSignal. Ctrl-C (os.Interrupt) and closing the console, logging
// off and shutting down (syscall.SIGTERM) stop at once. reset gives them back to the system: the
// handler then passes Ctrl-Break on to Go's.
func notifyStops(sigs chan<- os.Signal) (reset func()) {
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	var off atomic.Bool
	handler := syscall.NewCallback(func(ctrl uint32) uintptr {
		if ctrl != windows.CTRL_BREAK_EVENT || off.Load() {
			return 0 // Go's handler takes it
		}
		select {
		case sigs <- drainSignal:
		default: // two are waiting already
		}
		return 1
	})
	_, _, _ = setConsoleCtrlHandler.Call(handler, 1) // without it, Ctrl-Break stops at once as Ctrl-C does
	return func() {
		off.Store(true)
		signal.Stop(sigs)
	}
}
