package tui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type transitionRequest struct {
	transitionID, resolutionID string
	result                     chan error
}

func transitionCallback(requests chan<- transitionRequest) func(string, string) error {
	return func(transitionID, resolutionID string) error {
		request := transitionRequest{transitionID, resolutionID, make(chan error, 1)}
		requests <- request
		return <-request.result
	}
}

func transitionTestOptions() []DetailTransition {
	options := []DetailTransition{
		{ID: "11", Name: "Send to review", Status: "Review"},
		{ID: "22", Name: "Custom action", Status: "Waiting"},
		{ID: "33", Name: "Custom action", Status: "Approved"},
		{ID: "44", Name: "Escalate", Status: "Escalated"},
		{
			ID: "55", Name: "Archive", Status: "Archived", ResolutionRequired: true,
			Resolutions: []TransitionResolution{{ID: "r1", Name: "Custom result"}, {ID: "r2", Name: "Custom result"}},
		},
		{ID: "66", Name: "Schedule", Status: "Scheduled", Unavailable: "Required field: deployment window"},
	}
	for i := 0; i < 10; i++ {
		options = append(options, DetailTransition{ID: fmt.Sprintf("extra-%d", i), Name: fmt.Sprintf("Other custom action %d", i)})
	}
	return options
}

func transitionTestView(options []DetailTransition, submit func(string, string) error) DetailView {
	return DetailView{
		Key: "TEST-1", Title: "TEST-1",
		Load: func() (DetailContent, error) {
			return DetailContent{Text: strings.Repeat("details\n", 60), Status: "Open", ReplyTargets: []ReplyTarget{{ID: "root"}}}, nil
		},
		LoadTransitions:  func() ([]DetailTransition, error) { return options, nil },
		SubmitTransition: submit,
		SubmitComment:    func(string) error { return nil },
		SubmitReply:      func(string, string) error { return nil },
	}
}

func openTestTransitions(h *uiHarness, d *detailController, count int) {
	h.t.Helper()
	h.typeText("s")
	h.wait("fresh transition options", func() bool {
		return d.transition != nil && d.transition.list.GetItemCount() == count
	})
}

func assertNoTransitionRequest(t *testing.T, requests <-chan transitionRequest) {
	t.Helper()
	select {
	case request := <-requests:
		request.result <- errors.New("unexpected request")
		t.Errorf("unexpected transition POST: %q, %q", request.transitionID, request.resolutionID)
	default:
	}
}

func assertPendingTransitionGuards(t *testing.T, d *detailController, picker *transitionPicker) {
	t.Helper()
	generation := d.loadID
	d.close()
	d.back()
	d.load()
	d.closeTransitionPicker()
	d.openTicketPrompt()
	d.openComposer()
	d.openReplyPicker()
	d.submitTransition(picker, "33", "")
	if !d.active || d.transition != picker || !picker.submitting || d.loadID != generation || d.composer != nil || d.prompt != nil || d.picker != nil {
		t.Error("pending transition allowed exit, generation change, duplicate, or competing child")
	}
}

func TestDetailTransitionSelectionAndPendingLock(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		t.Run(host, func(t *testing.T) {
			requests := make(chan transitionRequest, 4)
			options := transitionTestOptions()
			view := transitionTestView(options, transitionCallback(requests))
			var loads, optionLoads atomic.Int32
			view.Load = func() (DetailContent, error) {
				return DetailContent{Text: fmt.Sprintf("details %d", loads.Add(1))}, nil
			}
			view.LoadTransitions = func() ([]DetailTransition, error) { optionLoads.Add(1); return options, nil }
			h, d, _ := newHistoryHarness(t, host, view)
			openTestTransitions(h, d, len(options))
			var picker *transitionPicker
			var oldList *tview.List
			h.ui(func() {
				picker, oldList = d.transition, d.transition.list
				for i, option := range options {
					main, secondary := oldList.GetItemText(i)
					if main != option.Name || !strings.Contains(secondary, "ID: "+option.ID) {
						t.Errorf("missing/reordered custom option %d: %q / %q", i, main, secondary)
					}
				}
				// Mutating the backend slice must not change the selected ID.
				options[2].ID = "changed-source"
				d.view.SubmitTransition = func(string, string) error {
					t.Error("callback rebound after open")
					return errors.New("wrong callback")
				}
			})
			h.key(tcell.KeyDown, tcell.ModNone)
			h.key(tcell.KeyDown, tcell.ModNone)
			h.key(tcell.KeyDown, tcell.ModNone)
			h.key(tcell.KeyUp, tcell.ModNone)
			h.key(tcell.KeyEnter, tcell.ModNone)
			request := await(t, requests)
			if request.transitionID != "33" || request.resolutionID != "" {
				t.Errorf("selected %q/%q, want exact duplicate-name ID 33 with no implicit resolution", request.transitionID, request.resolutionID)
			}
			for _, key := range []tcell.Key{tcell.KeyEnter, tcell.KeyEsc, tcell.KeyCtrlC, tcell.KeyCtrlR, tcell.KeyF5, tcell.KeyDown} {
				h.key(key, tcell.ModNone)
			}
			h.typeText("sqcr/v")
			h.paste("s\nq\nc")
			h.ui(func() { assertPendingTransitionGuards(t, d, picker) })
			if loads.Load() != 1 || optionLoads.Load() != 1 {
				t.Error("pending keys performed a read")
			}
			assertNoTransitionRequest(t, requests)
			request.result <- nil
			h.wait("confirmed transition refreshed", func() bool {
				return d.transition == nil && d.text.GetText(false) == "details 2" && d.status.GetText(false) == "Transition applied. "+d.keys
			})
			h.ui(func() {
				oldList.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) { h.app.SetFocus(p) })
				if !d.text.HasFocus() || d.posted != "" || strings.Contains(d.status.GetText(false), "posted") {
					t.Error("transition outcome used comment wording or lost focus")
				}
			})
			assertNoTransitionRequest(t, requests)
		})
	}
}

func TestDetailTransitionListScrollsEveryAction(t *testing.T) {
	requests := make(chan transitionRequest, 1)
	options := transitionTestOptions()
	h, d, _ := newHistoryHarness(t, "standalone", transitionTestView(options, transitionCallback(requests)))
	openTestTransitions(h, d, len(options))
	for i := 1; i < len(options); i++ {
		h.key(tcell.KeyDown, tcell.ModNone)
	}
	h.ui(func() {
		if d.transition.list.GetCurrentItem() != len(options)-1 || !strings.Contains(h.screenText(), "Other custom action 9") {
			t.Error("list did not scroll to the last custom workflow action")
		}
	})
	h.key(tcell.KeyUp, tcell.ModNone)
	h.key(tcell.KeyEnter, tcell.ModNone)
	request := await(t, requests)
	if request.transitionID != "extra-8" || request.resolutionID != "" {
		t.Error("scrolled Enter selected the wrong ID")
	}
	request.result <- nil
	h.wait("scrolled action applied", func() bool { return d.transition == nil })
}

func TestDetailTransitionResolutionSelection(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		t.Run(host, func(t *testing.T) {
			requests := make(chan transitionRequest, 2)
			options := transitionTestOptions()[4:5]
			h, d, _ := newHistoryHarness(t, host, transitionTestView(options, transitionCallback(requests)))
			openTestTransitions(h, d, 1)
			var actionList *tview.List
			h.ui(func() {
				actionList = d.transition.list
				options[0].Resolutions[1].ID = "mutated-resolution"
			})
			h.key(tcell.KeyEnter, tcell.ModNone)
			h.ui(func() {
				if d.transition.list.GetItemCount() != 2 || d.transition.list == actionList {
					t.Error("required resolution did not get a separate explicit list")
				}
				actionList.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) { h.app.SetFocus(p) })
				_, secondary := d.transition.list.GetItemText(1)
				if !strings.Contains(secondary, "ID: r2") {
					t.Error("resolution ID not shown or backend slice not copied")
				}
			})
			assertNoTransitionRequest(t, requests)
			h.key(tcell.KeyDown, tcell.ModNone)
			h.key(tcell.KeyUp, tcell.ModNone)
			h.key(tcell.KeyDown, tcell.ModNone)
			h.key(tcell.KeyEnter, tcell.ModNone)
			request := await(t, requests)
			if request.transitionID != "55" || request.resolutionID != "r2" {
				t.Errorf("request = %q/%q; want 55/r2", request.transitionID, request.resolutionID)
			}
			request.result <- nil
			h.wait("resolved transition applied", func() bool { return d.transition == nil && d.settled == nil })
		})
	}
}

func TestDetailTransitionUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		options      []DetailTransition
		load         func() ([]DetailTransition, error)
		nilSubmit    bool
		selectOption bool
	}{
		{name: "nil loader", reason: "missing load or submit callback"},
		{name: "nil submit", reason: "missing load or submit callback", nilSubmit: true, options: []DetailTransition{{ID: "1", Name: "Custom"}}},
		{name: "empty", reason: "No transitions available", load: func() ([]DetailTransition, error) { return nil, nil }},
		{name: "error", reason: "[red]offline", load: func() ([]DetailTransition, error) {
			return transitionTestOptions(), errors.New("\x1b[31m[red]offline\nmore\u202e")
		}},
		{name: "required unsupported field", reason: "Required field: deployment window", options: transitionTestOptions()[5:6], selectOption: true},
		{name: "required no resolution", reason: "no valid choices", options: []DetailTransition{{ID: "1", Name: "Custom", ResolutionRequired: true}}, selectOption: true},
		{name: "required invalid resolutions", reason: "no valid choices", options: []DetailTransition{{ID: "1", Name: "Custom", ResolutionRequired: true, Resolutions: []TransitionResolution{{ID: "bad id"}, {ID: "dup"}, {ID: "dup"}}}}, selectOption: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan transitionRequest, 1)
			view := transitionTestView(tc.options, transitionCallback(requests))
			if tc.load != nil {
				view.LoadTransitions = tc.load
			} else if tc.options == nil {
				view.LoadTransitions = nil
			}
			if tc.nilSubmit {
				view.SubmitTransition = nil
			}
			h, d, _ := newHistoryHarness(t, "standalone", view)
			h.typeText("s")
			if tc.selectOption {
				h.wait("unavailable option still visible", func() bool { return d.transition != nil && d.transition.list.GetItemCount() == len(tc.options) })
				h.key(tcell.KeyEnter, tcell.ModNone)
			}
			h.wait("clear unavailable reason", func() bool {
				return d.transition != nil && strings.Contains(d.transition.status.GetText(false), tc.reason)
			})
			h.key(tcell.KeyEnter, tcell.ModNone)
			assertNoTransitionRequest(t, requests)
			h.key(tcell.KeyCtrlC, tcell.ModNone)
			h.ui(func() {
				if !d.active || d.transition != nil || !d.text.HasFocus() {
					t.Error("unavailable stage could not be safely dismissed")
				}
			})
		})
	}
}

func TestDetailTransitionValidationAndEscaping(t *testing.T) {
	options := []DetailTransition{
		{ID: "ok[red]", Name: "\x1b[31m[blue]Custom\x1b[0m\nname\u202e", Status: "[green]Status\r\nnext"},
		{ID: "dup", Name: "Duplicate 1"},
		{ID: "dup", Name: "Duplicate 2"},
		{ID: "", Name: "Empty"},
		{ID: "bad id", Name: "Space"},
		{ID: "bad\u202e", Name: "Format"},
		{ID: "bad\x1b", Name: "Control"},
	}
	requests := make(chan transitionRequest, 1)
	h, d, _ := newHistoryHarness(t, "list", transitionTestView(options, transitionCallback(requests)))
	openTestTransitions(h, d, len(options))
	h.ui(func() {
		main, secondary := d.transition.list.GetItemText(0)
		if main != tview.Escape("[blue]Custom name") || secondary != tview.Escape("ID: ok[red] · Status: [green]Status next") {
			t.Errorf("unsafe picker labels: %q / %q", main, secondary)
		}
		if !strings.Contains(h.screenText(), "[blue]Custom name") {
			t.Error("escaped picker label not rendered literally")
		}
		for i := 1; i < len(options); i++ {
			if options[i].Unavailable != "" {
				t.Error("validation mutated backend-owned options")
			}
		}
	})
	for i := 1; i < len(options); i++ {
		h.key(tcell.KeyDown, tcell.ModNone)
		h.key(tcell.KeyEnter, tcell.ModNone)
		h.ui(func() {
			if !strings.Contains(d.transition.status.GetText(false), "ID") || d.transition.spent {
				t.Error("invalid/duplicate option sent a write or hid its reason")
			}
		})
		assertNoTransitionRequest(t, requests)
	}
	h.ui(func() { d.transition.list.SetCurrentItem(0) })
	h.key(tcell.KeyEnter, tcell.ModNone)
	request := await(t, requests)
	if request.transitionID != "ok[red]" {
		t.Error("invalid options hid the legitimate ID or escaped it before POST")
	}
	request.result <- nil
	h.wait("valid option applied", func() bool { return d.transition == nil })
}

func TestDetailTransitionCancelStagesAndContext(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		for _, stage := range []string{"loading", "actions", "resolution"} {
			for _, cancel := range []tcell.Key{tcell.KeyEsc, tcell.KeyCtrlC} {
				t.Run(host+"/"+stage+"/"+tcell.KeyNames[cancel], func(t *testing.T) {
					requests := make(chan transitionRequest, 1)
					release, started := make(chan struct{}), make(chan struct{})
					options := transitionTestOptions()[4:5]
					view := transitionTestView(options, transitionCallback(requests))
					if stage == "loading" {
						view.LoadTransitions = func() ([]DetailTransition, error) { close(started); <-release; return options, nil }
					}
					view.OpenTicket = func(string) (DetailView, error) {
						next := view
						next.Title, next.Key = "NEXT", "NEXT"
						return next, nil
					}
					h, d, table := newHistoryHarness(t, host, view)
					navigateHistory(h, d, "NEXT", "NEXT")
					if table != nil {
						h.ui(func() { table.view.Select(35, 0).SetOffset(30, 1) })
					}
					h.key(tcell.KeyEnd, tcell.ModNone)
					var beforeRow, beforeCol int
					h.ui(func() { beforeRow, beforeCol = d.text.GetScrollOffset() })
					if stage == "loading" {
						h.typeText("s")
						await(t, started)
					} else {
						openTestTransitions(h, d, 1)
						if stage == "resolution" {
							h.key(tcell.KeyEnter, tcell.ModNone)
						}
					}
					h.key(cancel, tcell.ModNone)
					if stage == "loading" {
						close(release)
						awaitDetailWorkers(t, d)
					}
					h.ui(func() {
						row, col := d.text.GetScrollOffset()
						if d.transition != nil || !d.active || !d.text.HasFocus() || len(d.history) != 1 || d.view.Title != "NEXT" || row != beforeRow || col != beforeCol {
							t.Error("transition cancel popped history, reopened a late picker, exited, or changed scroll")
						}
						if table != nil {
							r, c := table.view.GetSelection()
							if r != 35 || c != 0 {
								t.Error("transition cancel changed list selection")
							}
						}
					})
					assertNoTransitionRequest(t, requests)
				})
			}
		}
	}
}

func TestDetailTransitionChildExclusivityAndLiteralS(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		t.Run(host, func(t *testing.T) {
			var optionLoads atomic.Int32
			view := transitionTestView(transitionTestOptions(), func(string, string) error { t.Error("unexpected POST"); return nil })
			view.LoadTransitions = func() ([]DetailTransition, error) { optionLoads.Add(1); return transitionTestOptions(), nil }
			h, d, _ := newHistoryHarness(t, host, view)
			h.paste("s")
			for _, child := range []string{"c", "r", "/"} {
				h.typeText(child)
				h.ui(func() { d.openTransitionPicker() })
				if child == "r" {
					h.typeText("s")
					h.ui(func() { d.openTransitionPicker() })
					h.key(tcell.KeyEnter, tcell.ModNone)
				}
				h.typeText("s")
				h.paste("s")
				h.ui(func() {
					if d.transition != nil {
						t.Error("s opened a competing child")
					}
					if child == "/" {
						if d.prompt.input.GetText() != "ss" {
							t.Error("s not literal in prompt")
						}
					} else if d.composer.draft.GetText() != "ss" {
						t.Error("typed/pasted s not literal in editor")
					}
				})
				h.key(tcell.KeyEsc, tcell.ModNone)
				if child != "/" {
					h.key(tcell.KeyTab, tcell.ModNone)
					h.key(tcell.KeyEnter, tcell.ModNone)
				}
			}
			if optionLoads.Load() != 0 {
				t.Error("paste/editor shortcuts fetched transitions")
			}
			openTestTransitions(h, d, len(transitionTestOptions()))
			h.ui(func() {
				picker := d.transition
				d.openComposer()
				d.openReplyComposer("root")
				d.openReplyPicker()
				d.openTicketPrompt()
				d.openTransitionPicker()
				if d.transition != picker || d.composer != nil || d.picker != nil || d.prompt != nil {
					t.Error("transition picker allowed a competing child")
				}
			})
		})
	}
}

func TestDetailTransitionFailureRequiresFreshOptions(t *testing.T) {
	requests := make(chan transitionRequest, 3)
	var optionsLoaded atomic.Int32
	view := transitionTestView(transitionTestOptions(), transitionCallback(requests))
	view.LoadTransitions = func() ([]DetailTransition, error) { optionsLoaded.Add(1); return transitionTestOptions(), nil }
	h, d, _ := newHistoryHarness(t, "standalone", view)
	openTestTransitions(h, d, len(transitionTestOptions()))
	h.key(tcell.KeyEnter, tcell.ModNone)
	first := await(t, requests)
	first.result <- errors.New("[red]timeout: unknown result")
	h.wait("uncertain transition", func() bool { return strings.Contains(d.transition.status.GetText(false), "not confirmed") })
	h.key(tcell.KeyEnter, tcell.ModNone)
	h.key(tcell.KeyDown, tcell.ModNone)
	h.key(tcell.KeyEnter, tcell.ModNone)
	h.ui(func() { d.submitTransition(d.transition, "22", "") })
	assertNoTransitionRequest(t, requests)
	h.key(tcell.KeyEsc, tcell.ModNone)
	h.ui(func() {
		if !strings.Contains(d.status.GetText(false), "Transition not confirmed") {
			t.Error("dismissing a failed attempt hid its uncertain outcome")
		}
	})
	openTestTransitions(h, d, len(transitionTestOptions()))
	if optionsLoaded.Load() != 2 {
		t.Error("explicit new attempt reused old options")
	}
	h.key(tcell.KeyDown, tcell.ModNone)
	h.key(tcell.KeyEnter, tcell.ModNone)
	second := await(t, requests)
	if second.transitionID != "22" {
		t.Error("fresh explicit choice selected wrong ID")
	}
	second.result <- nil
	h.wait("new explicit attempt confirmed", func() bool { return d.transition == nil })
}

func TestDetailTransitionStaleOptionsAndSelections(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		for _, operation := range []string{"reload", "navigate", "back", "generation", "descriptor", "close"} {
			for _, loaded := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/loaded=%v", host, operation, loaded), func(t *testing.T) {
					requests := make(chan transitionRequest, 1)
					results := make(chan []DetailTransition, 1)
					started := make(chan struct{}, 1)
					view := transitionTestView(nil, transitionCallback(requests))
					view.LoadTransitions = func() ([]DetailTransition, error) { started <- struct{}{}; return <-results, nil }
					view.OpenTicket = func(input string) (DetailView, error) {
						next := view
						next.Title, next.Key = input, input
						return next, nil
					}
					h, d, _ := newHistoryHarness(t, host, view)
					navigateHistory(h, d, "SECOND", "SECOND")
					h.typeText("s")
					await(t, started)
					if loaded {
						results <- transitionTestOptions()
						h.wait("options before invalidation", func() bool { return d.transition.list.GetItemCount() == len(transitionTestOptions()) })
					}
					var picker *transitionPicker
					var list *tview.List
					h.ui(func() { picker, list = d.transition, d.transition.list })
					switch operation {
					case "reload":
						h.key(tcell.KeyF5, tcell.ModNone)
					case "navigate", "back":
						h.key(tcell.KeyEsc, tcell.ModNone)
						if operation == "navigate" {
							navigateHistory(h, d, "THIRD", "THIRD")
						} else {
							h.key(tcell.KeyEsc, tcell.ModNone)
						}
					case "generation":
						h.ui(func() { d.loadID++ })
					case "descriptor":
						h.ui(func() { d.view.Key = "NEW-IDENTITY" })
					case "close":
						h.ui(d.close)
						if host == "standalone" {
							await(t, h.done)
						}
					}
					if !loaded {
						results <- transitionTestOptions()
						awaitDetailWorkers(t, d)
					}
					assertStale := func() {
						list.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(p tview.Primitive) { h.app.SetFocus(p) })
						d.submitTransition(picker, "11", "")
						if picker.submitting || !loaded && picker.list.GetItemCount() != 0 {
							t.Error("stale completion/selection showed options or applied a transition")
						}
					}
					if operation == "close" && host == "standalone" {
						assertStale()
					} else {
						h.ui(assertStale)
					}
					assertNoTransitionRequest(t, requests)
				})
			}
		}
	}
}

func TestDetailTransitionConfirmedWithFailedReload(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		t.Run(host, func(t *testing.T) {
			requests := make(chan transitionRequest, 2)
			oldRead, oldStarted := make(chan DetailContent, 1), make(chan struct{})
			var loads atomic.Int32
			statuses := make(chan string, 4)
			view := transitionTestView(transitionTestOptions(), transitionCallback(requests))
			view.OnStatusChange = func(status string) { statuses <- status }
			view.Load = func() (DetailContent, error) {
				switch loads.Add(1) {
				case 1:
					return DetailContent{Text: "old details", Status: "Old", ReplyTargets: []ReplyTarget{{ID: "old-root"}}}, nil
				case 2:
					close(oldStarted)
					return <-oldRead, nil
				default:
					return DetailContent{Status: "Must not report"}, errors.New("refresh offline")
				}
			}
			h, d, _ := newHistoryHarness(t, host, view)
			if await(t, statuses) != "Old" {
				t.Error("initial canonical status not reported")
			}
			h.key(tcell.KeyF5, tcell.ModNone)
			await(t, oldStarted)
			openTestTransitions(h, d, len(transitionTestOptions()))
			h.key(tcell.KeyEnter, tcell.ModNone)
			request := await(t, requests)
			request.result <- nil
			h.wait("confirmed write distinct from failed read", func() bool {
				return strings.Contains(d.status.GetText(false), "Transition applied. Reload failed (do not reapply): refresh offline")
			})
			oldRead <- DetailContent{Text: "late prewrite details", Status: "Late", ReplyTargets: []ReplyTarget{{ID: "late-root"}}}
			awaitDetailWorkers(t, d)
			h.ui(func() {
				if d.transition != nil || d.settled != nil || !d.refreshRequired || len(d.replyTargets) != 0 || d.text.GetText(false) != "" {
					t.Error("confirmed write retained prewrite text, settled snapshot, reply choices, or child")
				}
				if !strings.Contains(d.captureSnapshot().status, "Transition applied.") {
					t.Error("failed reload lost confirmed notice")
				}
			})
			h.key(tcell.KeyF5, tcell.ModNone)
			h.wait("read-only retry failed", func() bool { return d.settled == nil && loads.Load() == 4 })
			assertNoTransitionRequest(t, requests)
			select {
			case status := <-statuses:
				t.Errorf("failed/stale read reported status %q", status)
			default:
			}
		})
	}
}

func assertTransitionHistoryBack(t *testing.T, h *uiHarness, d *detailController, title string, depth int, reads, statuses <-chan string) {
	t.Helper()
	h.key(tcell.KeyEsc, tcell.ModNone)
	h.wait("Back loaded only invalidated issue", func() bool { return d.view.Title == title && d.settled == nil })
	if strings.Contains(title, "A") {
		if await(t, reads) != title || await(t, statuses) != title+" after" {
			t.Error("same-key history frame restored pretransition state or wrong callback")
		}
		h.ui(func() {
			if d.text.GetText(false) != title+" after" || !strings.HasPrefix(d.status.GetText(false), "Transition applied.") {
				t.Error("same-key Back displayed stale content or lost confirmed notice")
			}
		})
	} else {
		h.ui(func() {
			if d.text.GetText(false) != title+" before" || d.status.GetText(false) != d.keys {
				t.Error("unrelated cached frame was changed")
			}
		})
	}
	h.ui(func() {
		if len(d.history) != depth {
			t.Error("history was cleared or rewound by write")
		}
	})
	select {
	case read := <-reads:
		t.Errorf("unexpected fetch of cached frame %q", read)
	default:
	}
	select {
	case status := <-statuses:
		t.Errorf("cached Back or failed read reported status %q", status)
	default:
	}
}

func TestDetailTransitionHistoryInvalidatesEverySameKeyVisit(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		for _, failReload := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failReload=%v", host, failReload), func(t *testing.T) {
				var applied atomic.Bool
				reads, statuses := make(chan string, 16), make(chan string, 16)
				var makeView func(string) DetailView
				makeView = func(title string) DetailView {
					key := title
					if strings.Contains(title, "A") {
						key = " AbC-1 "
						if title == "ALIAS" {
							key = "abc-1"
						}
					}
					view := transitionTestView(transitionTestOptions(), func(string, string) error { applied.Store(true); return nil })
					view.Key, view.Title = key, title
					view.Load = func() (DetailContent, error) {
						reads <- title
						if failReload && title == "ALIAS" && applied.Load() {
							return DetailContent{}, errors.New("reload failed")
						}
						state := "before"
						if applied.Load() {
							state = "after"
						}
						return DetailContent{Text: title + " " + state, Status: state}, nil
					}
					view.OnStatusChange = func(status string) { statuses <- title + " " + status }
					view.OpenTicket = func(input string) (DetailView, error) { return makeView(input), nil }
					return view
				}
				h, d, _ := newHistoryHarness(t, host, makeView("A"))
				for _, title := range []string{"A", "B", "A2", "B2", "ALIAS"} {
					if title != "A" {
						navigateHistory(h, d, title, title)
					}
					if await(t, reads) != title || await(t, statuses) != title+" before" {
						t.Error("fresh navigation did not report the correct descriptor's status")
					}
				}
				openTestTransitions(h, d, len(transitionTestOptions()))
				h.key(tcell.KeyEnter, tcell.ModNone)
				if await(t, reads) != "ALIAS" {
					t.Error("write did not refresh its own descriptor")
				}
				h.wait("postwrite read settled", func() bool { return d.transition == nil && d.settled == nil })
				if !failReload && await(t, statuses) != "ALIAS after" {
					t.Error("postwrite fresh status missing")
				}
				for depth, title := range []string{"B2", "A2", "B", "A"} {
					assertTransitionHistoryBack(t, h, d, title, 3-depth, reads, statuses)
				}
			})
		}
	}
}

type transitionDetailRead struct {
	title  string
	result chan replyLoadResult
}

func awaitTransitionDetailRead(t *testing.T, reads <-chan transitionDetailRead, title string) transitionDetailRead {
	t.Helper()
	read := await(t, reads)
	if read.title != title {
		t.Fatalf("read descriptor = %q, want %q", read.title, title)
	}
	return read
}

func unknownTransitionContent(title, status string) DetailContent {
	return DetailContent{Text: title + " " + status, Status: status, ReplyTargets: []ReplyTarget{{ID: "root-" + status}}}
}

func assertUnknownTransitionSnapshot(t *testing.T, snapshot detailSnapshot) {
	t.Helper()
	if !snapshot.refreshRequired || snapshot.text != "" || len(snapshot.replyTargets) != 0 || snapshot.posted != "" || snapshot.replyUnavailable == "" {
		t.Error("unconfirmed write retained reusable prewrite content or reply targets")
	}
	if !strings.Contains(snapshot.transitionNotice, "Transition not confirmed") || !strings.Contains(snapshot.status, "Transition not confirmed") || strings.Contains(snapshot.status+snapshot.transitionNotice, "Transition applied.") {
		t.Errorf("unconfirmed notice = %q; status = %q", snapshot.transitionNotice, snapshot.status)
	}
}

func assertNoTransitionReadOrStatus(t *testing.T, reads <-chan transitionDetailRead, statuses <-chan string) {
	t.Helper()
	select {
	case read := <-reads:
		read.result <- replyLoadResult{err: errors.New("unexpected read")}
		t.Errorf("unexpected detail fetch: %s", read.title)
	default:
	}
	select {
	case status := <-statuses:
		t.Errorf("noncanonical or cached read reported status %q", status)
	default:
	}
}

func seedUnknownTransitionHistory(t *testing.T, h *uiHarness, d *detailController, statuses <-chan string) detailSnapshot {
	t.Helper()
	var unrelated detailSnapshot
	for _, title := range []string{"A-first", "B", "A-return"} {
		if title != "A-first" {
			navigateHistory(h, d, title, title)
		}
		if got := await(t, statuses); got != title+" Before" {
			t.Errorf("fresh status = %q", got)
		}
		h.ui(func() {
			if title == "B" {
				unrelated = d.captureSnapshot()
				return
			}
			d.transitionNotice = "Transition applied."
			d.status.SetText("Transition applied. " + d.keys)
		})
	}
	return unrelated
}

func assertUnknownTransitionHistory(t *testing.T, d *detailController, unrelated detailSnapshot) {
	t.Helper()
	assertUnknownTransitionSnapshot(t, d.captureSnapshot())
	assertUnknownTransitionSnapshot(t, d.history[0])
	if d.settled != nil || d.history[1].text != unrelated.text || d.history[1].status != unrelated.status || d.history[1].refreshRequired {
		t.Error("unconfirmed write kept settled state or invalidated unrelated history")
	}
}

func TestDetailTransitionUnknownOutcomeInvalidatesSameKeyHistory(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		t.Run(host, func(t *testing.T) {
			reads, statuses := make(chan transitionDetailRead, 8), make(chan string, 8)
			writes := make(chan transitionRequest, 2)
			var manualReads, applied atomic.Bool
			submit := transitionCallback(writes)
			var makeView func(string) DetailView
			makeView = func(title string) DetailView {
				view := transitionTestView(transitionTestOptions(), func(id, resolution string) error {
					applied.Store(true)
					return submit(id, resolution)
				})
				view.Title, view.Key = title, title
				if strings.HasPrefix(title, "A") {
					view.Key = " AbC-1 "
					if title == "A-return" {
						view.Key = "abc-1"
					}
				}
				view.Load = func() (DetailContent, error) {
					if !manualReads.Load() {
						return unknownTransitionContent(title, "Before"), nil
					}
					read := transitionDetailRead{title: title, result: make(chan replyLoadResult, 1)}
					reads <- read
					result := <-read.result
					return result.content, result.err
				}
				view.OnStatusChange = func(status string) { statuses <- title + " " + status }
				view.OpenTicket = func(input string) (DetailView, error) { return makeView(input), nil }
				return view
			}
			h, d, _ := newHistoryHarness(t, host, makeView("A-first"))
			unrelated := seedUnknownTransitionHistory(t, h, d, statuses)
			manualReads.Store(true)
			h.key(tcell.KeyF5, tcell.ModNone)
			oldRead := awaitTransitionDetailRead(t, reads, "A-return")
			h.ui(func() {
				if d.settled == nil || d.settled.text != "A-return Before" {
					t.Error("test did not retain the prewrite settled reload snapshot")
				}
			})
			openTestTransitions(h, d, len(transitionTestOptions()))
			h.key(tcell.KeyEnter, tcell.ModNone)
			write := await(t, writes)
			write.result <- errors.New("response lost after Jira applied the write")
			h.wait("unconfirmed submitted outcome", func() bool { return d.transition != nil && d.transition.spent && !d.transition.submitting })
			h.ui(func() { assertUnknownTransitionHistory(t, d, unrelated) })
			oldRead.result <- replyLoadResult{content: unknownTransitionContent("A-return", "Before")}
			awaitDetailWorkers(t, d)
			h.key(tcell.KeyEnter, tcell.ModNone)
			assertNoTransitionRequest(t, writes)
			assertNoTransitionReadOrStatus(t, reads, statuses)
			h.key(tcell.KeyCtrlC, tcell.ModNone)
			h.typeText("/C")
			h.key(tcell.KeyEnter, tcell.ModNone)
			otherRead := awaitTransitionDetailRead(t, reads, "C")
			otherRead.result <- replyLoadResult{content: unknownTransitionContent("C", "Current")}
			h.wait("other ticket loaded", func() bool { return d.prompt == nil && d.view.Title == "C" })
			if await(t, statuses) != "C Current" {
				t.Error("navigation did not report its own canonical status")
			}
			h.key(tcell.KeyEsc, tcell.ModNone)
			failedRead := awaitTransitionDetailRead(t, reads, "A-return")
			h.ui(func() { assertUnknownTransitionSnapshot(t, d.captureSnapshot()) })
			failedRead.result <- replyLoadResult{content: DetailContent{Status: "Must not report"}, err: errors.New("refresh offline")}
			h.wait("uncertainty survives failed refresh", func() bool { return d.settled == nil && strings.Contains(d.status.GetText(false), "Reload failed") })
			h.ui(func() {
				assertUnknownTransitionHistory(t, d, unrelated)
				if strings.Contains(d.status.GetText(false), "do not reapply") {
					t.Error("unknown outcome used confirmed-write reload wording")
				}
			})
			assertNoTransitionReadOrStatus(t, reads, statuses)
			h.key(tcell.KeyF5, tcell.ModNone)
			fresh := awaitTransitionDetailRead(t, reads, "A-return")
			fresh.result <- replyLoadResult{content: unknownTransitionContent("A-return", "Done")}
			h.wait("current A canonically refreshed", func() bool { return d.settled == nil && d.text.GetText(false) == "A-return Done" })
			if await(t, statuses) != "A-return Done" {
				t.Error("current A did not report its fresh canonical status")
			}
			h.key(tcell.KeyEsc, tcell.ModNone)
			assertHistorySnapshot(t, h, d, unrelated, 1)
			assertNoTransitionReadOrStatus(t, reads, statuses)
			h.key(tcell.KeyEsc, tcell.ModNone)
			prior := awaitTransitionDetailRead(t, reads, "A-first")
			h.ui(func() { assertUnknownTransitionSnapshot(t, d.captureSnapshot()) })
			prior.result <- replyLoadResult{content: unknownTransitionContent("A-first", "Done")}
			h.wait("prior A canonically refreshed", func() bool { return d.settled == nil && d.text.GetText(false) == "A-first Done" })
			if await(t, statuses) != "A-first Done" || !applied.Load() {
				t.Error("prior A did not read the applied server state")
			}
			assertNoTransitionRequest(t, writes)
			assertNoTransitionReadOrStatus(t, reads, statuses)
		})
	}
}

func TestDetailTransitionUnknownOutcomePendingInitialReadAndExit(t *testing.T) {
	for _, host := range []string{"list", "standalone"} {
		for _, exit := range []tcell.Key{tcell.KeyRune, tcell.KeyCtrlC} {
			t.Run(host+"/"+tcell.NewEventKey(exit, 'q', tcell.ModNone).Name(), func(t *testing.T) {
				reads := make(chan chan replyLoadResult, 1)
				var writes, statuses atomic.Int32
				view := transitionTestView(transitionTestOptions(), func(string, string) error { writes.Add(1); return errors.New("unconfirmed write") })
				view.Load = func() (DetailContent, error) {
					result := make(chan replyLoadResult, 1)
					reads <- result
					read := <-result
					return read.content, read.err
				}
				view.OnStatusChange = func(string) { statuses.Add(1) }
				var h *uiHarness
				var d *detailController
				if host == "standalone" {
					direct := newDirectDetailHarness(t, view)
					h, d = direct.uiHarness, direct.detail
				} else {
					list := newDetailHarness(t, detailOption(view))
					list.typeText("v")
					h = list.uiHarness
					h.ui(func() { d = list.table.detail })
				}
				oldRead := await(t, reads)
				h.ui(func() {
					if d.settled == nil {
						t.Error("test did not start with a pending initial settled snapshot")
					}
					d.transitionNotice = "Transition applied."
				})
				openTestTransitions(h, d, len(transitionTestOptions()))
				h.key(tcell.KeyEnter, tcell.ModNone)
				h.wait("initial-read write outcome unknown", func() bool { return d.transition.spent && !d.transition.submitting })
				h.key(tcell.KeyCtrlC, tcell.ModNone)
				h.ui(func() {
					assertUnknownTransitionSnapshot(t, d.captureSnapshot())
					if d.settled != nil || !d.active || d.transition != nil {
						t.Error("unknown outcome retained settled state or blocked child cancellation")
					}
				})
				if host == "list" && exit == tcell.KeyRune {
					h.typeText("q")
				} else {
					h.app.QueueEvent(tcell.NewEventKey(exit, 'q', tcell.ModNone))
					await(t, h.done)
				}
				oldRead <- replyLoadResult{content: unknownTransitionContent("old", "Before")}
				awaitDetailWorkers(t, d)
				if d.active || writes.Load() != 1 || statuses.Load() != 0 {
					t.Error("q/CtrlC did not exit after error, retried the write, or reported an expired read")
				}
			})
		}
	}
}

func TestDetailTransitionGenericTitleIdentityFallback(t *testing.T) {
	d := newStandaloneDetail(NewScreen(), DetailView{Title: "Generic"})
	d.transitionNotice = "Transition applied."
	d.history = []detailSnapshot{
		{view: DetailView{Title: "gENERIC"}, text: "stale"},
		{view: DetailView{Title: "Other"}, text: "cached"},
		{view: DetailView{Key: "unrelated", Title: "Generic"}, text: "cached key"},
	}
	d.invalidateTransitionState(d.view, d.transitionNotice)
	if d.history[0].text != "" || !d.history[0].refreshRequired || d.history[1].text != "cached" || d.history[1].refreshRequired || d.history[2].text != "cached key" {
		t.Error("generic fallback did not invalidate only matching identities")
	}
}

func TestDetailStatusChangeSkipsEmptyFreshStatus(t *testing.T) {
	var statuses atomic.Int32
	view := transitionTestView(nil, nil)
	view.Load = func() (DetailContent, error) { return DetailContent{Text: "empty status"}, nil }
	view.OnStatusChange = func(string) { statuses.Add(1) }
	h, d, _ := newHistoryHarness(t, "standalone", view)
	h.key(tcell.KeyF5, tcell.ModNone)
	h.wait("empty-status read settled", func() bool { return d.settled == nil })
	if statuses.Load() != 0 {
		t.Error("empty status notified host")
	}
}

func TestTableUpdateCellPreservesContext(t *testing.T) {
	h := newDetailHarness(t)
	h.ui(func() { h.table.view.Select(35, 0).SetOffset(30, 1) })
	h.ui(func() {
		table := h.table
		cell := table.view.GetCell(35, 1)
		cell.SetStyle(tcell.StyleDefault.Foreground(tcell.ColorRed).Bold(true)).SetAlign(tview.AlignRight).SetReference("reference")
		before := *cell
		r, c := table.view.GetSelection()
		top, left := table.view.GetOffset()
		table.UpdateCell(35, 1, "updated status")
		if table.data[35][1] != "updated status" || cell.Text != pad("updated status", table.colPad) || table.view.GetCell(35, 1) != cell {
			t.Error("UpdateCell did not update data and existing rendered cell")
		}
		before.SetText(cell.Text)
		if !reflect.DeepEqual(before, *cell) {
			t.Error("UpdateCell replaced cell style or metadata")
		}
		for _, index := range [][2]int{{-1, 0}, {0, -1}, {61, 0}, {35, 2}, {100, 100}} {
			table.UpdateCell(index[0], index[1], "invalid")
		}
		newR, newC := table.view.GetSelection()
		newTop, newLeft := table.view.GetOffset()
		if newR != r || newC != c || newTop != top || newLeft != left || table.view.GetRowCount() != 61 || table.view.GetColumnCount() != 2 {
			t.Error("UpdateCell reset context or overran table bounds")
		}
		header := table.view.GetCell(0, 1)
		style := header.Style
		table.UpdateCell(0, 1, "NEW HEADER")
		if header.Text != " NEW HEADER" || table.data[0][1] != "NEW HEADER" || !header.NotSelectable || header.Style != style {
			t.Error("header update lost style or data")
		}
		table.data[2] = table.data[2][:1]
		table.UpdateCell(2, 1, "short row")
		(&Table{}).UpdateCell(0, 0, "empty")
	})
}
