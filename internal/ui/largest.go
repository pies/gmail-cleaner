package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

const largestLimit = 1000

type largestTab struct {
	app     *App
	content fyne.CanvasObject

	rows  []store.Message
	table *rowTable
	total *widget.Label

	selInfo  *widget.Label
	addBtn   *widget.Button
	gmailBtn *widget.Button
	preview  *preview
	side     *fyne.Container
}

var largestCols = []column{
	{"Size", 90}, {"Date", 100}, {"From", 240}, {"Subject", 420},
}

func newLargestTab(a *App) *largestTab {
	t := &largestTab{app: a}
	t.total = widget.NewLabel("")
	t.table = newRowTable(largestCols, func(row, col int, l *widget.Label) {
		m := t.rows[row]
		setGray(l, a.basket.has([]store.Rule{{Kind: "message", Value: m.ID}}))
		switch col {
		case 0:
			l.Alignment = fyne.TextAlignTrailing
			l.SetText(humanBytes(m.Size))
		case 1:
			l.SetText(m.Date.Format("2 Jan 2006"))
		case 2:
			l.SetText(m.FromAddr)
		case 3:
			l.SetText(m.Subject)
		}
	}, t.showSelection, a.addSelected)
	t.selInfo = widget.NewLabel("")
	t.selInfo.Wrapping = fyne.TextWrapWord
	t.addBtn = widget.NewButtonWithIcon("Add to basket (Ctrl+B)", theme.ContentAddIcon(), func() {
		a.basket.add(t.rules())
	})
	t.addBtn.Importance = widget.HighImportance
	t.gmailBtn = widget.NewButtonWithIcon("Show in Gmail", theme.MailComposeIcon(), func() {
		if sel := pick(t.table, t.rows); len(sel) == 1 {
			a.gmailSearch(fmt.Sprintf("from:%s larger:%dk", sel[0].FromAddr, max(sel[0].Size/1024-1, 1)))
		}
	})

	t.preview = newPreview(a, "")
	t.side = container.NewBorder(container.NewVBox(t.selInfo, t.addBtn, t.gmailBtn), nil, nil, nil, t.preview.content)
	split := container.NewHSplit(t.table, container.NewPadded(t.side))
	split.Offset = 0.75
	t.content = container.NewBorder(container.NewPadded(t.total), nil, nil, nil, split)
	return t
}

func (t *largestTab) reload() {
	rows, err := t.app.st.Largest(largestLimit)
	if err != nil {
		t.app.showError(err)
		return
	}
	t.rows = rows
	var sum int64
	for _, m := range rows {
		sum += m.Size
	}
	t.total.SetText(fmt.Sprintf("The %s largest messages take %s.", thousands(len(rows)), humanBytes(sum)))
	t.table.reset(len(rows))
	t.showSelection()
}

// rules returns one rule for each selected message.
func (t *largestTab) rules() []store.Rule {
	var rules []store.Rule
	for _, m := range pick(t.table, t.rows) {
		rules = append(rules, store.Rule{Kind: "message", Value: m.ID})
	}
	return rules
}

func (t *largestTab) showSelection() {
	sel := pick(t.table, t.rows)
	t.addBtn.Disable()
	t.gmailBtn.Disable()
	switch len(sel) {
	case 0:
		t.selInfo.SetText("Select a message. Use Ctrl or Shift to select more than one.")
	case 1:
		m := sel[0]
		t.selInfo.SetText(fmt.Sprintf("%s\n\nFrom %s %s\n%s\n%s", m.Subject, m.FromName, m.FromAddr,
			m.Date.Format("2 Jan 2006 15:04"), humanBytes(m.Size)))
		t.addBtn.Enable()
		t.gmailBtn.Enable()
	default:
		var sum int64
		for _, m := range sel {
			sum += m.Size
		}
		t.selInfo.SetText(fmt.Sprintf("%s messages selected, %s", thousands(len(sel)), humanBytes(sum)))
		t.addBtn.Enable()
	}
	if len(sel) > 0 && t.app.basket.has(t.rules()) {
		t.selInfo.SetText(t.selInfo.Text + "\n\nAlready in the basket.")
		t.addBtn.Disable()
	}
	if len(sel) > 1 {
		t.preview.show(t.rules())
	} else {
		t.preview.show(nil) // selInfo says it all
	}
	t.side.Refresh() // label heights depend on the new text
}
