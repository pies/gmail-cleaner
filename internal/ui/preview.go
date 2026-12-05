package ui

import (
	"fmt"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

const previewLimit = 200

// preview lists messages of the selected senders, rules or messages. Those
// the rules don't match come last, in gray.
type preview struct {
	app     *App
	content fyne.CanvasObject

	hint  string // shown when nothing is selected
	rules []store.Rule
	rows  []store.PreviewMessage
	title *widget.Label
	list  *widget.List
}

func newPreview(a *App, hint string) *preview {
	p := &preview{app: a, hint: hint, title: widget.NewLabel(hint)}
	p.title.Wrapping = fyne.TextWrapWord
	p.list = widget.NewList(
		func() int { return len(p.rows) },
		func() fyne.CanvasObject {
			subject, info := widget.NewLabel(""), widget.NewLabel("")
			subject.Truncation = fyne.TextTruncateEllipsis
			info.Truncation = fyne.TextTruncateEllipsis
			info.SizeName = theme.SizeNameCaptionText
			// Labels have padding of their own, so bring the lines together.
			return container.New(layout.NewCustomPaddedVBoxLayout(-1.5*theme.InnerPadding()), subject, info)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			if i >= len(p.rows) {
				return
			}
			c := o.(*fyne.Container)
			subject, info := c.Objects[0].(*widget.Label), c.Objects[1].(*widget.Label)
			m := p.rows[i]
			text := m.Subject
			if text == "" {
				text = "(no subject)"
			}
			subject.SetText(text)
			info.SetText(p.info(m.Message))
			setGray(subject, !m.Matched)
			setGray(info, !m.Matched)
		})
	p.list.OnSelected = func(i widget.ListItemID) { p.list.Unselect(i) } // nothing to select
	p.content = container.NewBorder(p.title, nil, nil, nil, p.list)
	return p
}

func (p *preview) info(m store.Message) string {
	parts := []string{m.Date.Format("2 Jan 2006"), humanBytes(m.Size)}
	for _, l := range []struct{ label, text string }{
		{"UNREAD", "unread"}, {"STARRED", "starred"}, {"IMPORTANT", "important"}, {store.LabelAttachment, "attachment"},
	} {
		if slices.Contains(m.Labels, l.label) {
			parts = append(parts, l.text)
		}
	}
	if len(p.rules) != 1 || p.rules[0].Kind != "sender" {
		parts = append(parts, m.FromAddr)
	}
	return strings.Join(parts, ", ")
}

// show lists messages for rules, or the hint if there are none.
func (p *preview) show(rules []store.Rule) {
	rows, err := p.app.st.Preview(rules, previewLimit)
	if err != nil {
		p.app.showError(err)
		return
	}
	same := slices.Equal(rules, p.rules)
	p.rules, p.rows = rules, rows
	title := p.hint
	if len(rules) > 0 {
		title = "Messages, newest first:"
		if len(rows) == previewLimit {
			title = fmt.Sprintf("First %d messages, newest first:", previewLimit)
		}
		if slices.ContainsFunc(rows, func(m store.PreviewMessage) bool { return !m.Matched }) {
			title = strings.TrimSuffix(title, ":") + " (gray ones are kept):"
		}
	}
	p.title.SetText(title)
	p.list.Refresh()
	if !same {
		p.list.ScrollToTop()
	}
	p.content.Refresh() // the title's height depends on its text
}
