//go:build unix

package term

import (
	"os"
	"os/signal"
	"syscall"
)

// NotifyTermination registers ch to receive process termination signals
// (SIGTERM, SIGHUP) so the TUI can restore terminal state cleanly before exit.
func NotifyTermination(ch chan<- os.Signal) {
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGHUP)
}

// StopSignals unregisters ch from signal notifications.
func StopSignals(ch chan<- os.Signal) {
	signal.Stop(ch)
}
