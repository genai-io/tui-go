//go:build unix

package term

import (
	"os"
	"os/signal"
	"syscall"
)

// SuspendProcess pauses the current process group with SIGTSTP and blocks
// until SIGCONT resumes it.
func SuspendProcess() {
	cont := make(chan os.Signal, 1)
	signal.Notify(cont, syscall.SIGCONT)
	defer signal.Stop(cont)

	_ = syscall.Kill(0, syscall.SIGTSTP)
	<-cont
}
