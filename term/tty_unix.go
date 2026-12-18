//go:build unix

package term

import (
	"os"
	"os/signal"
	"sync"
	"syscall"

	xterm "golang.org/x/term"
)

// TTY is a real Unix terminal backed by stdin/stdout.
type TTY struct {
	in  *os.File
	out *os.File

	mu        sync.Mutex
	oldState  *xterm.State
	stopCh    chan struct{}
	sigCh     chan os.Signal
	running   bool
	multiplex bool
}

// NewTTY creates a Terminal bound to os.Stdin and os.Stdout.
func NewTTY() *TTY {
	return &TTY{
		in:        os.Stdin,
		out:       os.Stdout,
		multiplex: DetectMultiplexer(),
	}
}

func (t *TTY) Start(onInput func([]byte), onResize func(Size)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running {
		return nil
	}
	fd := int(t.in.Fd())
	if xterm.IsTerminal(fd) {
		state, err := xterm.MakeRaw(fd)
		if err != nil {
			return err
		}
		t.oldState = state
	}
	t.stopCh = make(chan struct{})
	t.sigCh = make(chan os.Signal, 4)
	signal.Notify(t.sigCh, syscall.SIGWINCH)
	t.running = true

	// Resize listener goroutine.
	go func(stopCh <-chan struct{}, sigCh <-chan os.Signal) {
		for {
			select {
			case <-stopCh:
				return
			case <-sigCh:
				if onResize != nil {
					onResize(t.Size())
				}
			}
		}
	}(t.stopCh, t.sigCh)

	// Input reader goroutine.
	go func(stopCh <-chan struct{}) {
		buf := make([]byte, 4096)
		for {
			n, err := t.in.Read(buf)
			select {
			case <-stopCh:
				return
			default:
			}
			if n > 0 && onInput != nil {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				onInput(chunk)
			}
			if err != nil {
				return
			}
		}
	}(t.stopCh)

	return nil
}

func (t *TTY) Stop() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.running {
		return nil
	}
	t.running = false
	close(t.stopCh)
	signal.Stop(t.sigCh)
	if t.oldState != nil {
		err := xterm.Restore(int(t.in.Fd()), t.oldState)
		t.oldState = nil
		return err
	}
	return nil
}

func (t *TTY) Write(p []byte) (int, error) {
	return t.out.Write(p)
}

func (t *TTY) Size() Size {
	fd := int(t.out.Fd())
	if !xterm.IsTerminal(fd) {
		fd = int(t.in.Fd())
	}
	if sz, ok := getWinsize(fd); ok {
		return sz
	}
	w, h, err := xterm.GetSize(fd)
	if err != nil || w <= 0 || h <= 0 {
		return Size{Width: 80, Height: 24}
	}
	return Size{Width: w, Height: h}
}

func (t *TTY) Multiplexer() bool {
	return t.multiplex
}
