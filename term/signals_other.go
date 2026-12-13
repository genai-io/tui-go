//go:build !unix

package term

import (
	"os"
	"os/signal"
)

// NotifyTermination registers ch for OS interrupt notifications on non-Unix platforms.
func NotifyTermination(ch chan<- os.Signal) {
	signal.Notify(ch, os.Interrupt)
}

// StopSignals unregisters ch from signal notifications.
func StopSignals(ch chan<- os.Signal) {
	signal.Stop(ch)
}
