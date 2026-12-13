//go:build !unix

package term

// SuspendProcess is a no-op on non-Unix platforms.
func SuspendProcess() {}
