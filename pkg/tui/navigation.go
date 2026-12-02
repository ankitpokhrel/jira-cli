package tui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// These prompt strings and the input limit keep ticket navigation explicit and bounded before resolution.
const (
	ticketPromptCaption = "Which ticket would you like to view?"
	ticketPromptKeys    = "Enter: view ticket · Esc/CtrlC: cancel"
	ticketInputLimit    = 2048
	ticketUnavailable   = "Ticket navigation unavailable; no request sent."
)

// detailSnapshot keeps a rendered ticket and its action bindings together without
// retaining primitives or requiring a network read when it is restored.
type detailSnapshot struct {
	view             DetailView
	text             string
	replyTargets     []ReplyTarget
	replyUnavailable string
	status           string
	posted           string
	transitionNotice string
	refreshRequired  bool
	row, col         int
}

// captureSnapshot avoids saving a read that navigation will abandon as permanently
// pending. Scroll and confirmed-post notices still reflect the current UI state.
func (d *detailController) captureSnapshot() detailSnapshot {
	snapshot := detailSnapshot{
		view: d.view, text: d.text.GetText(false), replyTargets: d.replyTargets,
		replyUnavailable: d.replyUnavailable, status: d.status.GetText(false), posted: d.posted,
		transitionNotice: d.transitionNotice, refreshRequired: d.refreshRequired,
	}
	if d.settled != nil {
		snapshot = *d.settled
		if snapshot.posted != d.posted || snapshot.transitionNotice != d.transitionNotice {
			snapshot.posted = d.posted
			snapshot.transitionNotice = d.transitionNotice
			snapshot.status = d.noticePrefix() + "CtrlR/F5: retry loading.\n" + d.keys
		}
	}
	if snapshot.status == "" {
		snapshot.status = "Details not loaded. CtrlR/F5: retry loading.\n" + d.keys
		snapshot.replyUnavailable = "Reply threads unavailable: details not loaded. CtrlR/F5: retry."
	}
	snapshot.replyTargets = append([]ReplyTarget(nil), snapshot.replyTargets...)
	snapshot.row, snapshot.col = d.text.GetScrollOffset()
	return snapshot
}

// applySnapshot transfers an entire ticket on the UI loop without reinterpreting
// its already escaped/rendered text or retaining the history's metadata slice.
func (d *detailController) applySnapshot(snapshot detailSnapshot) {
	d.settled = nil
	d.view = snapshot.view
	d.text.SetTitle(tview.Escape(snapshot.view.Title))
	d.text.SetText(snapshot.text).ScrollTo(snapshot.row, snapshot.col)
	d.replyTargets = append([]ReplyTarget(nil), snapshot.replyTargets...)
	d.replyUnavailable = snapshot.replyUnavailable
	d.posted = snapshot.posted
	d.transitionNotice = snapshot.transitionNotice
	d.refreshRequired = snapshot.refreshRequired
	d.status.SetText(snapshot.status)
}

// back consumes history only from the detail page, never across a child or draft.
func (d *detailController) back() {
	if !d.active || d.prompt != nil || d.picker != nil || d.composer != nil || d.transition != nil {
		return
	}
	if len(d.history) == 0 {
		d.close()
		return
	}
	last := len(d.history) - 1
	snapshot := d.history[last]
	d.history[last] = detailSnapshot{}
	d.history = d.history[:last]
	if last == 0 {
		d.history = nil
	}
	d.loadID++
	d.applySnapshot(snapshot)
	d.screen.SetFocus(d.text)
	if snapshot.refreshRequired {
		d.load()
	}
}

// clearHistory releases descriptors and reply metadata even if a worker outlives
// its host's event loop.
func (d *detailController) clearHistory() {
	d.transition = nil
	d.painter.RemovePage("transition-picker")
	clear(d.history)
	d.history = nil
	d.settled = nil
}

// ticketPrompt owns a single navigation attempt; cancellation and request IDs
// prevent abandoned asynchronous results from replacing the active ticket.
type ticketPrompt struct {
	input     *tview.InputField
	status    *tview.TextView
	pending   bool
	requestID uint64
	cancel    chan struct{}
}

// openTicketPrompt keeps navigation exclusive with draft editing and thread
// selection, preserving the current detail page while another ticket is resolved.
func (d *detailController) openTicketPrompt() {
	if !d.active || d.prompt != nil || d.composer != nil || d.picker != nil || d.transition != nil {
		return
	}
	p := &ticketPrompt{
		input:  tview.NewInputField(),
		status: tview.NewTextView().SetText(ticketPromptKeys),
		cancel: make(chan struct{}),
	}
	d.prompt = p
	p.input.SetBorder(true).SetTitle(ticketPromptCaption)
	p.input.SetAcceptanceFunc(func(text string, _ rune) bool {
		if strings.ContainsAny(text, "\r\n") {
			p.status.SetText("Enter a single line; input was not changed.\n" + ticketPromptKeys)
			return false
		}
		if len(text) > ticketInputLimit {
			p.status.SetText(fmt.Sprintf("Ticket input exceeds %d bytes; input was not changed.\n%s", ticketInputLimit, ticketPromptKeys))
			return false
		}
		return true
	})
	p.input.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEsc {
			d.closeTicketPrompt()
			return nil
		}
		if p.pending {
			return nil
		}
		if ev.Key() == tcell.KeyEnter {
			d.submitTicketPrompt()
			return nil
		}
		return ev
	})
	if d.view.OpenTicket == nil {
		p.status.SetText(ticketUnavailable + "\n" + ticketPromptKeys)
	}
	page := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(p.input, 3, 0, true).
		AddItem(p.status, 3, 0, false).
		AddItem(nil, 0, 1, false)
	d.painter.AddPage("ticket-prompt", page, true, true)
	d.screen.SetFocus(p.input)
}

// closeTicketPrompt invalidates pending navigation without closing the details
// or changing the underlying list's selection and scroll position.
func (d *detailController) closeTicketPrompt() {
	if d.prompt == nil {
		return
	}
	close(d.prompt.cancel)
	d.prompt = nil
	d.painter.RemovePage("ticket-prompt")
	d.screen.SetFocus(d.text)
}

// submitTicketPrompt loads a complete candidate before atomically swapping the
// descriptor, title, text, and reply targets on the UI loop. Failed, cancelled,
// or superseded attempts leave the active ticket and its write callbacks intact.
func (d *detailController) submitTicketPrompt() {
	p := d.prompt
	if p == nil || p.pending {
		return
	}
	resolve := d.view.OpenTicket
	if resolve == nil {
		p.status.SetText(ticketUnavailable + "\n" + ticketPromptKeys)
		return
	}
	input := p.input.GetText()
	p.requestID++
	requestID, loadID := p.requestID, d.loadID
	p.pending = true
	p.input.SetDisabled(true)
	p.status.SetText("Loading ticket... Esc/CtrlC: cancel.")
	d.startWorker(func() {
		next, err := resolve(input)
		if err == nil && strings.TrimSpace(next.Title) == "" {
			err = errors.New("ticket resolver returned an empty title")
		}
		if err == nil && next.Load == nil {
			err = errors.New("ticket resolver returned no detail loader")
		}
		var content DetailContent
		if err == nil {
			select {
			case <-p.cancel:
				return
			default:
			}
			content, err = next.Load()
		}
		// Prepare the full snapshot before committing any part of the new ticket.
		text := tview.TranslateANSI(tview.Escape(content.Text))
		targets, unavailable := replySnapshot(content)
		d.queueCompletion(func() {
			if !d.active || d.prompt != p || p.requestID != requestID || d.loadID != loadID {
				return
			}
			if err != nil {
				p.pending = false
				p.input.SetDisabled(false)
				p.status.SetText("Unable to view ticket. Edit and press Enter to retry; Esc/CtrlC: cancel.\n" + err.Error())
				d.screen.SetFocus(p.input)
				return
			}
			d.history = append(d.history, d.captureSnapshot())
			// An older reload may still be running for the previous descriptor.
			d.loadID++
			d.applySnapshot(detailSnapshot{
				view: next, text: text, replyTargets: targets, replyUnavailable: unavailable, status: d.keys,
			})
			d.closeTicketPrompt()
			if content.Status != "" && next.OnStatusChange != nil {
				next.OnStatusChange(content.Status)
			}
		})
	})
}
