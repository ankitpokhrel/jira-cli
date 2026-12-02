package tui

import (
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Screen is a shell screen.
type Screen struct {
	*tview.Application
	screenMu     sync.Mutex
	screen       *pasteScreen
	initErr      error
	running      bool
	pasteEnabled bool
	mouseEnabled bool
}

// NewScreen creates a new screen.
func NewScreen() *Screen {
	return &Screen{Application: tview.NewApplication()}
}

// SetScreen supplies a screen, retaining initialization errors for Run.
func (s *Screen) SetScreen(screen tcell.Screen) *Screen {
	if screen == nil {
		return s
	}
	s.screenMu.Lock()
	if s.screen != nil {
		s.screen.Fini()
	}
	wrapped := &pasteScreen{Screen: screen}
	err := wrapped.Init()
	switch {
	case !s.running:
		s.screen, s.initErr = wrapped, err
	case err == nil:
		s.screen = wrapped
		s.Application.SetScreen(wrapped)
	default:
		s.initErr = err
	}
	running := s.running
	s.screenMu.Unlock()
	if running && err != nil {
		s.QueueEvent(tcell.NewEventError(err))
	}
	return s
}

// EnablePaste configures paste mode, including screens supplied before Run.
func (s *Screen) EnablePaste(enable bool) *Screen {
	s.screenMu.Lock()
	s.pasteEnabled = enable
	s.Application.EnablePaste(enable)
	s.screenMu.Unlock()
	return s
}

// EnableMouse configures mouse mode, including screens supplied before Run.
func (s *Screen) EnableMouse(enable bool) *Screen {
	s.screenMu.Lock()
	s.mouseEnabled = enable
	s.Application.EnableMouse(enable)
	s.screenMu.Unlock()
	return s
}

// SetRoot keeps fluent startup on Screen's initialization path.
func (s *Screen) SetRoot(root tview.Primitive, fullscreen bool) *Screen {
	s.Application.SetRoot(root, fullscreen)
	return s
}

// SetFocus keeps fluent startup on Screen's initialization path.
func (s *Screen) SetFocus(focus tview.Primitive) *Screen {
	s.Application.SetFocus(focus)
	return s
}

// Fluent forwards retain Screen so chains cannot bypass Run's adapter setup.
func (s *Screen) SetInputCapture(capture func(*tcell.EventKey) *tcell.EventKey) *Screen {
	s.Application.SetInputCapture(capture)
	return s
}

func (s *Screen) SetMouseCapture(capture func(*tcell.EventMouse, tview.MouseAction) (*tcell.EventMouse, tview.MouseAction)) *Screen {
	s.Application.SetMouseCapture(capture)
	return s
}

func (s *Screen) SetBeforeDrawFunc(handler func(tcell.Screen) bool) *Screen {
	s.Application.SetBeforeDrawFunc(handler)
	return s
}

func (s *Screen) SetAfterDrawFunc(handler func(tcell.Screen)) *Screen {
	s.Application.SetAfterDrawFunc(handler)
	return s
}

func (s *Screen) ResizeToFullScreen(p tview.Primitive) *Screen {
	s.Application.ResizeToFullScreen(p)
	return s
}

func (s *Screen) Draw() *Screen {
	s.Application.Draw()
	return s
}

func (s *Screen) ForceDraw() *Screen {
	s.Application.ForceDraw()
	return s
}

func (s *Screen) Sync() *Screen {
	s.Application.Sync()
	return s
}

func (s *Screen) QueueUpdate(f func()) *Screen {
	s.Application.QueueUpdate(f)
	return s
}

func (s *Screen) QueueUpdateDraw(f func()) *Screen {
	s.Application.QueueUpdateDraw(f)
	return s
}

func (s *Screen) QueueEvent(event tcell.Event) *Screen {
	s.Application.QueueEvent(event)
	return s
}

// Run installs the paste adapter before tview starts accumulating pasted keys.
func (s *Screen) Run() (err error) {
	s.screenMu.Lock()
	if s.screen == nil {
		screen, err := tcell.NewScreen()
		if err != nil {
			s.screenMu.Unlock()
			return err
		}
		s.screen = &pasteScreen{Screen: screen}
		s.initErr = s.screen.Init()
	}
	if s.initErr != nil {
		err := s.initErr
		s.screen, s.initErr = nil, nil
		s.screenMu.Unlock()
		return err
	}
	// SetScreen ignores Init errors and Run skips mode setup for supplied
	// screens in the pinned tview. Initialize once here, then install it.
	s.Application.SetScreen(s.screen)
	if s.pasteEnabled {
		s.screen.EnablePaste()
	} else {
		s.screen.DisablePaste()
	}
	if s.mouseEnabled {
		s.screen.EnableMouse()
	} else {
		s.screen.DisableMouse()
	}
	s.running = true
	s.screenMu.Unlock()
	defer func() {
		s.screenMu.Lock()
		// tcell.EventError does not unwrap a replacement's Init error.
		if s.initErr != nil {
			err = s.initErr
		}
		s.screen, s.running, s.initErr = nil, false, nil
		s.screenMu.Unlock()
	}()
	return s.Application.Run()
}

// Stop also releases supplied screens when Run has not started.
func (s *Screen) Stop() {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.running {
		s.Application.Stop()
	} else if s.screen != nil {
		s.screen.Fini()
		s.screen, s.initErr = nil, nil
	}
}

// Paint paints UI to the screen.
func (s *Screen) Paint(root tview.Primitive) error {
	return s.SetRoot(root, true).SetFocus(root).Run()
}

// pasteScreen repairs tcell's LF events before the pinned tview discards them
// (application.go's paste accumulator accepts Enter but not CtrlJ).
type pasteScreen struct {
	tcell.Screen
	mu           sync.Mutex
	initialized  bool
	pasteEnabled bool
	pasting      bool
	afterCR      bool
}

func (s *pasteScreen) Init() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.initialized {
		return nil
	}
	s.pasting, s.afterCR = false, false
	if err := s.Screen.Init(); err != nil {
		return err
	}
	s.initialized = true
	return nil
}

func (s *pasteScreen) Fini() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pasting, s.afterCR = false, false
	if s.initialized {
		s.Screen.Fini()
		s.initialized = false
	}
}

func (s *pasteScreen) EnablePaste() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pasteEnabled = true
	s.Screen.EnablePaste()
}

func (s *pasteScreen) DisablePaste() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pasteEnabled, s.pasting, s.afterCR = false, false, false
	s.Screen.DisablePaste()
}

func (s *pasteScreen) PollEvent() tcell.Event {
	for {
		event := s.Screen.PollEvent()
		s.mu.Lock()
		switch ev := event.(type) {
		case *tcell.EventPaste:
			s.pasting, s.afterCR = s.pasteEnabled && ev.Start(), false
		case *tcell.EventKey:
			if s.pasting {
				// Non-key events do not split the pasted character stream.
				afterCR := s.afterCR
				s.afterCR = ev.Key() == tcell.KeyEnter
				if ev.Key() == tcell.KeyCtrlJ {
					if afterCR {
						s.mu.Unlock()
						continue
					}
					event = tcell.NewEventKey(tcell.KeyEnter, '\r', ev.Modifiers())
				}
			}
		}
		s.mu.Unlock()
		return event
	}
}
