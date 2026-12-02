package tui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// TransitionResolution is an explicit resolution offered by a workflow action.
type TransitionResolution struct {
	ID, Name string
}

// DetailTransition is a workflow action, including actions unavailable to this UI.
type DetailTransition struct {
	ID, Name, Status   string
	ResolutionRequired bool
	Resolutions        []TransitionResolution
	Unavailable        string
}

type transitionPicker struct {
	view       DetailView
	loadID     uint64
	list       *tview.List
	status     *tview.TextView
	submitting bool
	spent      bool
}

const (
	transitionKeys              = "↑/↓: choose · Enter: apply · Esc/CtrlC: cancel · CtrlR/F5: reload"
	transitionStatusHeight      = 4
	transitionAppliedNotice     = "Transition applied."
	transitionUnconfirmedNotice = "Transition not confirmed (rejected or unknown outcome)."
)

func (d *detailController) transitionPending() bool {
	return d.transition != nil && d.transition.submitting
}

func detailIdentity(view DetailView) string {
	if key := strings.TrimSpace(view.Key); key != "" {
		return key
	}
	return strings.TrimSpace(view.Title)
}

func (d *detailController) currentTransition(p *transitionPicker) bool {
	return p != nil && d.active && d.transition == p && d.loadID == p.loadID &&
		strings.EqualFold(detailIdentity(d.view), detailIdentity(p.view))
}

func (d *detailController) noticePrefix() string {
	if d.transitionNotice != "" {
		return d.transitionNotice + " "
	}
	if d.posted != "" {
		return d.posted + " posted. "
	}
	return ""
}

func (d *detailController) openTransitionPicker() {
	if !d.active || !d.text.HasFocus() || d.transition != nil || d.composer != nil || d.picker != nil || d.prompt != nil {
		return
	}
	p := &transitionPicker{view: d.view, loadID: d.loadID, status: tview.NewTextView().SetWrap(true)}
	d.transition = p
	d.showTransitionList(p, "Choose a transition", nil)
	if p.view.LoadTransitions == nil || p.view.SubmitTransition == nil {
		p.status.SetText("Transitions unavailable: missing load or submit callback; no request sent.\n" + transitionKeys)
		return
	}
	p.status.SetText("Loading fresh transitions... Esc/CtrlC: cancel.")
	d.startWorker(func() {
		options, err := p.view.LoadTransitions()
		options = transitionSnapshot(options)
		d.queueCompletion(func() {
			if !d.currentTransition(p) {
				return
			}
			if err != nil {
				p.status.SetText("Transitions unavailable; no request sent. Esc/CtrlC: cancel.\n" + plainReplyText(err.Error()))
				return
			}
			if len(options) == 0 {
				p.status.SetText("No transitions available; no request sent.\n" + transitionKeys)
				return
			}
			d.showTransitionOptions(p, options)
		})
	})
}

func (d *detailController) showTransitionOptions(p *transitionPicker, options []DetailTransition) {
	list := d.showTransitionList(p, "Choose a transition", func(list *tview.List) {
		for _, option := range options {
			secondary := "ID: " + option.ID + " · Status: " + option.Status
			if option.Unavailable != "" {
				secondary += " · " + option.Unavailable
			}
			list.AddItem(tview.Escape(plainReplyText(option.Name)), tview.Escape(plainReplyText(secondary)), 0, nil)
		}
	})
	list.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if !d.currentTransition(p) || p.list != list || p.spent || index < 0 || index >= len(options) {
			return
		}
		option := options[index]
		if option.Unavailable != "" {
			p.status.SetText("Unavailable; no request sent: " + plainReplyText(option.Unavailable) + "\n" + transitionKeys)
			return
		}
		if option.ResolutionRequired {
			d.showTransitionResolutions(p, option)
			return
		}
		d.submitTransition(p, option.ID, "")
	})
	p.status.SetText(fmt.Sprintf("%d transitions · %s", len(options), transitionKeys))
}

// Each stage gets its own list identity so a detached selection cannot select a
// resolution (or another action) in the replacement stage.
func (d *detailController) showTransitionList(p *transitionPicker, title string, populate func(*tview.List)) *tview.List {
	list := tview.NewList().ShowSecondaryText(true).SetHighlightFullLine(true)
	list.SetBorder(true).SetTitle(tview.Escape(plainReplyText(title)))
	p.list = list
	if populate != nil {
		populate(list)
	}
	list.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if !d.currentTransition(p) || p.list != list || p.submitting {
			return nil
		}
		switch ev.Key() {
		case tcell.KeyEsc, tcell.KeyCtrlC:
			d.closeTransitionPicker()
		case tcell.KeyCtrlR, tcell.KeyF5:
			d.load()
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyEnter:
			return ev
		}
		return nil
	})
	page := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(list, 0, 1, true).AddItem(p.status, transitionStatusHeight, 0, false)
	d.painter.AddPage("transition-picker", page, true, true)
	d.screen.SetFocus(list)
	return list
}

func (d *detailController) showTransitionResolutions(p *transitionPicker, option DetailTransition) {
	counts := make(map[string]int, len(option.Resolutions))
	for _, resolution := range option.Resolutions {
		counts[resolution.ID]++
	}
	valid := false
	for _, resolution := range option.Resolutions {
		if transitionIDReason(resolution.ID, counts) == "" {
			valid = true
		}
	}
	if !valid {
		p.status.SetText("Resolution required but no valid choices are available; no request sent.\n" + transitionKeys)
		return
	}
	list := d.showTransitionList(p, "Choose a resolution for "+option.Name, func(list *tview.List) {
		for _, resolution := range option.Resolutions {
			secondary := "ID: " + resolution.ID
			if reason := transitionIDReason(resolution.ID, counts); reason != "" {
				secondary += " · " + reason
			}
			list.AddItem(tview.Escape(plainReplyText(resolution.Name)), tview.Escape(plainReplyText(secondary)), 0, nil)
		}
	})
	list.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if !d.currentTransition(p) || p.list != list || p.spent || index < 0 || index >= len(option.Resolutions) {
			return
		}
		resolution := option.Resolutions[index]
		if reason := transitionIDReason(resolution.ID, counts); reason != "" {
			p.status.SetText("Resolution unavailable; no request sent: " + reason + "\n" + transitionKeys)
			return
		}
		d.submitTransition(p, option.ID, resolution.ID)
	})
	p.status.SetText("Resolution required; choose explicitly.\n" + transitionKeys)
}

func (d *detailController) closeTransitionPicker() {
	if d.transition == nil || d.transitionPending() {
		return
	}
	d.transition = nil
	d.painter.RemovePage("transition-picker")
	d.screen.SetFocus(d.text)
}

func (d *detailController) submitTransition(p *transitionPicker, transitionID, resolutionID string) {
	if !d.currentTransition(p) || p.spent || p.view.SubmitTransition == nil {
		return
	}
	p.spent, p.submitting = true, true
	// A pre-write read must never become authoritative after the write completes.
	d.loadID++
	p.loadID = d.loadID
	d.settled = nil
	d.replyTargets = nil
	d.replyUnavailable = "Reply threads expired; reload details."
	p.status.SetText("Applying transition... Please wait; all exits and actions are locked until the request completes.")
	d.startWorker(func() {
		err := p.view.SubmitTransition(transitionID, resolutionID)
		d.queueCompletion(func() {
			if !d.currentTransition(p) {
				return
			}
			p.submitting = false
			notice := transitionAppliedNotice
			if err != nil {
				notice = transitionUnconfirmedNotice
			}
			d.invalidateTransitionState(p.view, notice)
			if err != nil {
				p.status.SetText(notice + " Check status before another attempt. Esc/CtrlC: cancel; reopen for fresh options.\n" + plainReplyText(err.Error()))
				return
			}
			d.closeTransitionPicker()
			d.status.SetText(d.noticePrefix() + d.keys)
			d.load()
		})
	})
}

// A missing confirmation can still follow an applied write. Expire every visit
// to the same issue, including settled reads, but leave unrelated frames cached.
func (d *detailController) invalidateTransitionState(view DetailView, notice string) {
	invalid := detailSnapshot{
		view: d.view, transitionNotice: notice, refreshRequired: true,
		replyUnavailable: "Reply threads expired; reload details.",
		status:           notice + " CtrlR/F5: reload; s: fetch fresh options.\n" + d.keys,
	}
	d.applySnapshot(invalid)
	for i := range d.history {
		snapshot := &d.history[i]
		if !strings.EqualFold(detailIdentity(snapshot.view), detailIdentity(view)) {
			continue
		}
		invalid.view, invalid.row, invalid.col = snapshot.view, snapshot.row, snapshot.col
		*snapshot = invalid
	}
}

// Copy both slice levels before annotating malformed options. Invalid and
// ambiguous IDs disable only their own rows; they never hide legitimate actions.
func transitionSnapshot(options []DetailTransition) []DetailTransition {
	options = append([]DetailTransition(nil), options...)
	counts := make(map[string]int, len(options))
	for _, option := range options {
		counts[option.ID]++
	}
	for i := range options {
		option := &options[i]
		option.Resolutions = append([]TransitionResolution(nil), option.Resolutions...)
		if reason := transitionIDReason(option.ID, counts); reason != "" {
			if option.Unavailable != "" {
				option.Unavailable += "; "
			}
			option.Unavailable += reason
		}
	}
	return options
}

func transitionIDReason(id string, counts map[string]int) string {
	if id == "" || strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) {
		return "invalid ID"
	}
	if counts[id] > 1 {
		return "duplicate ID"
	}
	return ""
}
