package tui

import (
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func newPasteScreen(t *testing.T) *pasteScreen {
	t.Helper()
	screen := &pasteScreen{Screen: tcell.NewSimulationScreen("UTF-8")}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	screen.EnablePaste()
	t.Cleanup(screen.Fini)
	return screen
}

func rawPaste(text string) []tcell.Event {
	events := []tcell.Event{tcell.NewEventPaste(true)}
	for _, r := range text {
		events = append(events, tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
	}
	return append(events, tcell.NewEventPaste(false))
}

// pollEvents keeps the sentinel behind the input even when the adapter drops a CRLF's LF.
func pollEvents(t *testing.T, screen tcell.Screen, events ...tcell.Event) []tcell.Event {
	t.Helper()
	barrier := tcell.NewEventKey(tcell.KeyF12, 0, tcell.ModNone)
	done := make(chan []tcell.Event, 1)
	go func() {
		var received []tcell.Event
		for {
			event := screen.PollEvent()
			if event == nil || event == barrier {
				done <- received
				return
			}
			received = append(received, event)
		}
	}()
	go func() {
		for _, event := range events {
			postScreenEvent(t, screen, event)
		}
		postScreenEvent(t, screen, barrier)
	}()
	return await(t, done)
}

func TestPasteScreenLineEndings(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"LF", "a\nb\n", "a\nb\n"},
		{"CRLF", "a\r\nb\r\n", "a\nb\n"},
		{"CR", "a\rb\r", "a\nb\n"},
		{"consecutive LF", "\n\n\n", "\n\n\n"},
		{"consecutive CR", "\r\r\r", "\n\n\n"},
		{"consecutive CRLF", "\r\n\r\n\r\n", "\n\n\n"},
		{"mixed", "\r\r\n\n\ra\n\rb\r\n\n", "\n\n\n\na\n\nb\n\n"},
		{"literal content", "  ```go\r\n\tvalue := `\\n`\n\r```\r\n\r\n", "  ```go\n\tvalue := `\\n`\n\n```\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := newPasteScreen(t)
			events := rawPaste(tc.input)
			got := pollEvents(t, screen, events...)
			if len(got) < 2 || got[0] != events[0] || got[len(got)-1] != events[len(events)-1] {
				t.Fatal("paste boundaries changed")
			}
			var text strings.Builder
			for _, event := range got[1 : len(got)-1] {
				key := event.(*tcell.EventKey)
				switch key.Key() {
				case tcell.KeyEnter:
					text.WriteByte('\n')
				case tcell.KeyTab:
					text.WriteByte('\t')
				case tcell.KeyRune:
					text.WriteRune(key.Rune())
				default:
					t.Fatalf("unhandled pasted event: %s", key.Name())
				}
			}
			if text.String() != tc.want {
				t.Errorf("normalized = %q, want %q", text.String(), tc.want)
			}
		})
	}
}

func TestPasteScreenPassthrough(t *testing.T) {
	screen := newPasteScreen(t)
	events := []tcell.Event{
		tcell.NewEventKey(tcell.KeyCtrlJ, 0, tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, '\n', tcell.ModNone),
		tcell.NewEventKey(tcell.KeyEnter, '\r', tcell.ModShift|tcell.ModAlt),
		tcell.NewEventKey(tcell.KeyRune, 'r', tcell.ModCtrl),
		tcell.NewEventKey(tcell.KeyTab, '\t', tcell.ModNone),
		tcell.NewEventResize(90, 30),
		tcell.NewEventMouse(2, 3, tcell.Button1, tcell.ModAlt),
		tcell.NewEventFocus(true),
	}
	for _, enabled := range []bool{true, false} {
		input := events
		if !enabled {
			screen.DisablePaste()
			input = append([]tcell.Event{tcell.NewEventPaste(true)}, events...)
			input = append(input, tcell.NewEventPaste(false))
		}
		got := pollEvents(t, screen, input...)
		if len(got) != len(input) {
			t.Fatalf("passthrough events = %d, want %d", len(got), len(input))
		}
		for i := range input {
			if got[i] != input[i] {
				t.Errorf("paste enabled=%v: event %d changed", enabled, i)
			}
		}
	}
}

func TestPasteScreenCRBoundaries(t *testing.T) {
	screen := newPasteScreen(t)
	start, end := tcell.NewEventPaste(true), tcell.NewEventPaste(false)
	cr := tcell.NewEventKey(tcell.KeyRune, '\r', tcell.ModNone)
	lf := tcell.NewEventKey(tcell.KeyRune, '\n', tcell.ModNone)
	resize := tcell.NewEventResize(80, 24)
	mouse := tcell.NewEventMouse(1, 1, tcell.ButtonNone, tcell.ModNone)
	focus := tcell.NewEventFocus(true)
	tab := tcell.NewEventKey(tcell.KeyRune, '\t', tcell.ModNone)
	letter := tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)
	for _, between := range []tcell.Event{resize, mouse, focus, tab, letter} {
		got := pollEvents(t, screen, start, cr, between, lf, end)
		wantLen := 4
		if _, ok := between.(*tcell.EventKey); ok {
			wantLen++
		}
		if len(got) != wantLen || got[1] != cr || got[2] != between || got[len(got)-1] != end {
			t.Fatalf("CR/intervening %T/LF = %v", between, got)
		}
	}
	got := pollEvents(t, screen, start, cr, end, lf, start, lf, end)
	if len(got) != 7 || got[3] != lf || got[5].(*tcell.EventKey).Key() != tcell.KeyEnter {
		t.Fatal("CR state escaped a paste boundary")
	}
	got = pollEvents(t, screen, start, cr, start, lf, end)
	if len(got) != 5 || got[3].(*tcell.EventKey).Key() != tcell.KeyEnter {
		t.Fatal("new paste did not reset CR state")
	}
}

func TestPasteScreenPastedKeyModifiers(t *testing.T) {
	screen := newPasteScreen(t)
	lf := tcell.NewEventKey(tcell.KeyCtrlJ, '\n', tcell.ModCtrl|tcell.ModAlt)
	enter := tcell.NewEventKey(tcell.KeyEnter, '\r', tcell.ModShift)
	submit := tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone)
	got := pollEvents(t, screen, tcell.NewEventPaste(true), lf, submit, enter, tcell.NewEventPaste(false))
	if len(got) != 5 || got[1].(*tcell.EventKey).Key() != tcell.KeyEnter || got[1].(*tcell.EventKey).Modifiers() != lf.Modifiers() || got[2] != submit || got[3] != enter {
		t.Fatal("paste normalization changed unrelated keys or modifiers")
	}
}

func TestPasteScreenInitFiniReset(t *testing.T) {
	screen := newPasteScreen(t)
	pollEvents(t, screen, tcell.NewEventPaste(true), tcell.NewEventKey(tcell.KeyRune, '\r', tcell.ModNone))
	screen.Fini()
	screen.Fini()
	if event := screen.PollEvent(); event != nil {
		t.Fatalf("finalized PollEvent = %v", event)
	}
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	lf := tcell.NewEventKey(tcell.KeyRune, '\n', tcell.ModNone)
	if got := pollEvents(t, screen, lf); len(got) != 1 || got[0] != lf {
		t.Fatal("Init/Fini retained paste state")
	}
	screen.EnablePaste()
	if got := pollEvents(t, screen, rawPaste("\n")...); len(got) != 3 || got[1].(*tcell.EventKey).Key() != tcell.KeyEnter {
		t.Fatal("reinitialized adapter failed to normalize LF")
	}
}

type lifecycleScreen struct {
	tcell.SimulationScreen
	initErr      error
	polls        chan struct{}
	inits, finis atomic.Int32
	suspends     atomic.Int32
	resumes      atomic.Int32
	paste, mouse atomic.Bool
}

func newLifecycleScreen() *lifecycleScreen {
	return &lifecycleScreen{SimulationScreen: tcell.NewSimulationScreen("UTF-8"), polls: make(chan struct{}, 1)}
}

func (s *lifecycleScreen) Init() error {
	s.inits.Add(1)
	if s.initErr != nil {
		return s.initErr
	}
	return s.SimulationScreen.Init()
}

func (s *lifecycleScreen) PollEvent() tcell.Event {
	s.polls <- struct{}{}
	return s.SimulationScreen.PollEvent()
}

func (s *lifecycleScreen) Fini()                           { s.finis.Add(1); s.SimulationScreen.Fini() }
func (s *lifecycleScreen) EnablePaste()                    { s.paste.Store(true) }
func (s *lifecycleScreen) DisablePaste()                   { s.paste.Store(false) }
func (s *lifecycleScreen) EnableMouse(...tcell.MouseFlags) { s.mouse.Store(true) }
func (s *lifecycleScreen) DisableMouse()                   { s.mouse.Store(false) }
func (s *lifecycleScreen) Suspend() error                  { s.suspends.Add(1); return nil }
func (s *lifecycleScreen) Resume() error                   { s.resumes.Add(1); return nil }

type initFailureTty struct {
	tcell.Tty
	err error
}

func (tty *initFailureTty) Start() error    { return tty.err }
func (*initFailureTty) NotifyResize(func()) {}
func (*initFailureTty) WindowSize() (tcell.WindowSize, error) {
	return tcell.WindowSize{Width: 80, Height: 24}, nil
}

func TestScreenFluentMethods(t *testing.T) {
	applicationType := reflect.TypeOf((*tview.Application)(nil))
	screenType := reflect.TypeOf((*Screen)(nil))
	for i := 0; i < applicationType.NumMethod(); i++ {
		method := applicationType.Method(i)
		if method.Type.NumOut() != 1 || method.Type.Out(0) != applicationType {
			continue
		}
		forward, ok := screenType.MethodByName(method.Name)
		if !ok || forward.Type.NumOut() != 1 || forward.Type.Out(0) != screenType {
			t.Errorf("%s must return *Screen to retain the adapter startup path", method.Name)
		}
	}
}

func TestScreenFluentStartupPaste(t *testing.T) {
	t.Setenv("TERM", "jira-cli-test-unknown-terminal")
	simulation := tcell.NewSimulationScreen("UTF-8")
	root := tview.NewTextArea()
	frames := make(chan tcell.Screen, 1)
	handled := make(chan string, 1)
	var captured, beforeDraws atomic.Int32
	app := NewScreen().SetAfterDrawFunc(func(screen tcell.Screen) {
		select {
		case frames <- screen:
		default:
		}
	}).SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		captured.Add(1)
		if event.Key() == tcell.KeyF12 {
			handled <- root.GetText()
			return nil
		}
		return event
	}).SetBeforeDrawFunc(func(tcell.Screen) bool {
		beforeDraws.Add(1)
		return false
	}).SetScreen(simulation).EnablePaste(true).SetRoot(root, true).SetFocus(root)
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	t.Cleanup(func() {
		app.Stop()
		if err := await(t, done); err != nil {
			t.Errorf("chained Run: %v", err)
		}
	})
	if _, ok := await(t, frames).(*pasteScreen); !ok {
		t.Error("fluent startup bypassed the paste adapter")
	}
	want := "first\n\n\t```go\n  literal \\n\n```\n"
	for _, event := range rawPaste(want) {
		postScreenEvent(t, simulation, event)
	}
	postScreenEvent(t, simulation, tcell.NewEventKey(tcell.KeyF12, 0, tcell.ModNone))
	if got := await(t, handled); got != want {
		t.Errorf("chained paste = %q, want %q", got, want)
	}
	if captured.Load() != 1 || beforeDraws.Load() == 0 {
		t.Error("hooks were lost or pasted keys reached input capture")
	}
}

func TestScreenFluentStartupInitFailure(t *testing.T) {
	failed := newLifecycleScreen()
	failed.initErr = errors.New("chained initialization failed")
	var drawn atomic.Bool
	app := NewScreen().SetAfterDrawFunc(func(tcell.Screen) {
		drawn.Store(true)
	}).SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		return event
	}).SetScreen(failed).EnablePaste(true).SetRoot(tview.NewBox(), true)
	t.Cleanup(app.Stop)
	done := make(chan error, 1)
	go func() { done <- app.Run() }()
	if err := await(t, done); !errors.Is(err, failed.initErr) {
		t.Errorf("chained Run error = %v, want %v", err, failed.initErr)
	}
	if drawn.Load() || failed.inits.Load() != 1 || failed.finis.Load() != 0 {
		t.Error("chained startup ignored Init failure or finalized an uninitialized screen")
	}
}

func TestScreenTerminfoInitFailure(t *testing.T) {
	t.Setenv("TERM", "xterm")
	t.Setenv("LC_ALL", "C.UTF-8")
	want := errors.New("TTY start failed")
	physical, err := tcell.NewTerminfoScreenFromTty(&initFailureTty{err: want})
	if err != nil {
		t.Fatal(err)
	}
	app := NewScreen().SetScreen(physical)
	if err := app.Paint(tview.NewBox()); !errors.Is(err, want) {
		t.Fatalf("physical screen Init error = %v, want %v", err, want)
	}
	app.Stop()
}

func TestScreenInitializationFailure(t *testing.T) {
	t.Setenv("TERM", "jira-cli-test-unknown-terminal")
	app := NewScreen()
	if err := app.Paint(tview.NewBox()); err == nil {
		t.Fatal("expected physical screen creation error")
	}
	failed := newLifecycleScreen()
	failed.initErr = errors.New("screen initialization failed")
	app.SetScreen(failed)
	if err := app.Paint(tview.NewBox()); !errors.Is(err, failed.initErr) {
		t.Fatalf("Run error = %v, want %v", err, failed.initErr)
	}
	app.Stop()
	if failed.inits.Load() != 1 || failed.finis.Load() != 0 {
		t.Fatalf("failed screen Init/Fini = %d/%d", failed.inits.Load(), failed.finis.Load())
	}
	// An error must not leave a stale Stop signal for the next event loop.
	good := newLifecycleScreen()
	app.SetScreen(good)
	done := make(chan error, 1)
	app.SetAfterDrawFunc(func(tcell.Screen) { app.QueueEvent(tcell.NewEventKey(tcell.KeyCtrlC, 0, tcell.ModNone)) })
	go func() { done <- app.Paint(tview.NewBox()) }()
	if err := await(t, done); err != nil {
		t.Fatal(err)
	}
	if good.inits.Load() != 1 || good.finis.Load() != 1 {
		t.Fatalf("recovery Init/Fini = %d/%d", good.inits.Load(), good.finis.Load())
	}
	if err := app.Paint(tview.NewBox()); err == nil {
		t.Fatal("Run reused a finalized supplied screen instead of creating a fresh screen")
	}
}

func TestScreenLifecycle(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			app := NewScreen().EnablePaste(enabled).EnableMouse(enabled)
			stopped := newLifecycleScreen()
			app.SetScreen(stopped)
			app.Stop()
			app.Stop()
			if stopped.inits.Load() != 1 || stopped.finis.Load() != 1 {
				t.Fatal("Stop before Run did not release its screen exactly once")
			}
			first, second := newLifecycleScreen(), newLifecycleScreen()
			app.SetScreen(first).SetScreen(second).SetScreen(nil)
			if first.inits.Load() != 1 || first.finis.Load() != 1 {
				t.Fatal("pre-run replacement did not release its screen exactly once")
			}
			for run := 0; run < 2; run++ {
				if run > 0 {
					app.SetScreen(second)
				}
				frames := make(chan struct{}, 1)
				done := make(chan error, 1)
				app.SetAfterDrawFunc(func(tcell.Screen) {
					select {
					case frames <- struct{}{}:
					default:
					}
				})
				root := tview.NewBox()
				go func() { done <- app.SetRoot(root, true).SetFocus(root).Run() }()
				await(t, frames)
				// The initial draw precedes tview's polling goroutine startup.
				await(t, second.polls)
				if second.paste.Load() != enabled || second.mouse.Load() != enabled {
					t.Error("supplied screen did not receive configured modes")
				}
				app.QueueUpdate(func() {
					if !app.Suspend(func() {}) {
						t.Error("suspend failed")
					}
					app.EnablePaste(!enabled).EnableMouse(!enabled)
				})
				if second.paste.Load() == enabled || second.mouse.Load() == enabled {
					t.Error("live mode changes were lost")
				}
				app.Stop()
				if err := await(t, done); err != nil {
					t.Fatal(err)
				}
				app.Stop()
				if second.inits.Load() != int32(run+1) || second.finis.Load() != int32(run+1) || second.suspends.Load() != int32(run+1) || second.resumes.Load() != int32(run+1) {
					t.Fatal("reuse/suspend duplicated Init/Fini or lost Suspend/Resume")
				}
				app.EnablePaste(enabled).EnableMouse(enabled)
			}
		})
	}
}

func TestScreenRunningReplacement(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			app := NewScreen().EnablePaste(true).EnableMouse(true)
			first, second := newLifecycleScreen(), newLifecycleScreen()
			if fail {
				second.initErr = errors.New("replacement initialization failed")
			}
			app.SetScreen(first)
			frames := make(chan tcell.Screen, 4)
			done := make(chan error, 1)
			app.SetAfterDrawFunc(func(screen tcell.Screen) { frames <- screen })
			go func() { done <- app.Paint(tview.NewBox()) }()
			await(t, frames)
			await(t, first.polls)
			app.QueueUpdate(func() { app.SetScreen(second) })
			if !fail {
				if got := await(t, frames); got.(*pasteScreen).Screen != second || !second.paste.Load() || !second.mouse.Load() {
					t.Error("replacement was not wrapped/configured")
				}
				await(t, second.polls)
				app.Stop()
			}
			if err := await(t, done); !errors.Is(err, second.initErr) {
				t.Errorf("replacement Run error = %v, want %v", err, second.initErr)
			}
			app.Stop()
			wantFinis := int32(1)
			if fail {
				wantFinis = 0
			}
			if first.inits.Load() != 1 || first.finis.Load() != 1 || second.inits.Load() != 1 || second.finis.Load() != wantFinis {
				t.Fatal("replacement duplicated Init/Fini or finalized an uninitialized screen")
			}
		})
	}
}
