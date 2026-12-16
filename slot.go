package tui

// Slot hosts a dynamically swappable child Component inside a static layout
// tree, automatically forwarding Render, Focus, Key, Paste, Mouse, and
// Invalidate. When empty (nil), Slot renders zero rows and collapses cleanly.
type Slot struct {
	current Component
	focused bool
}

// NewSlot creates a Slot optionally initialized with an initial child component.
func NewSlot(initial ...Component) *Slot {
	s := &Slot{}
	if len(initial) > 0 {
		s.current = initial[0]
	}
	return s
}

// Active reports whether the Slot currently holds a non-nil component.
func (s *Slot) Active() bool { return s.current != nil }

// Current returns the currently mounted component, or nil.
func (s *Slot) Current() Component { return s.current }

// Set replaces the mounted component, updating focus state on the old and new
// children automatically.
func (s *Slot) Set(comp Component) {
	if s.current == comp {
		return
	}
	if s.current != nil {
		if f, ok := s.current.(Focusable); ok {
			f.SetFocused(false)
		}
	}
	s.current = comp
	if s.current != nil {
		if f, ok := s.current.(Focusable); ok {
			f.SetFocused(s.focused)
		}
	}
}

// Clear removes the current component.
func (s *Slot) Clear() { s.Set(nil) }

func (s *Slot) Children() []Component {
	if s.current == nil {
		return nil
	}
	return []Component{s.current}
}

func (s *Slot) Invalidate() {
	if s.current != nil {
		InvalidateTree(s.current)
	}
}

func (s *Slot) Focused() bool { return s.focused }

func (s *Slot) SetFocused(focused bool) {
	s.focused = focused
	if s.current != nil {
		if f, ok := s.current.(Focusable); ok {
			f.SetFocused(focused)
		}
	}
}

func (s *Slot) HandleKey(e KeyEvent) bool {
	if s.current == nil {
		return false
	}
	if kh, ok := s.current.(KeyHandler); ok {
		return kh.HandleKey(e)
	}
	return false
}

func (s *Slot) HandlePaste(e PasteEvent) bool {
	if s.current == nil {
		return false
	}
	if ph, ok := s.current.(PasteHandler); ok {
		return ph.HandlePaste(e)
	}
	return false
}

func (s *Slot) HandleMouse(e MouseEvent) MouseResult {
	if s.current == nil {
		return MouseResult{}
	}
	if mh, ok := s.current.(MouseHandler); ok {
		return mh.HandleMouse(e)
	}
	return MouseResult{}
}

func (s *Slot) Render(ctx RenderContext, width int) []string {
	if s.current == nil {
		return nil
	}
	return s.current.Render(ctx, width)
}
