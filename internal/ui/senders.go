package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

var sortOptions = []string{"By count", "By size", "By unread", "Newest", "Oldest"}
var sortKeys = map[string]string{"By count": "count", "By size": "size", "By unread": "unread", "Newest": "newest", "Oldest": "oldest"}

var categoryOptions = []string{"All", "personal", "promotions", "social", "updates", "forums", "other"}

type sendersTab struct {
	app     *App
	content fyne.CanvasObject

	query store.SenderQuery
	rows  []store.SenderStats
	table *rowTable
	count *widget.Label

	detail *detailPanel
}

var senderCols = []column{
	{"Sender", 250}, {"Name", 170}, {"Messages", 90}, {"Size", 90}, {"Unread", 70}, {"Last", 110},
}

func newSendersTab(a *App) *sendersTab {
	t := &sendersTab{app: a, query: store.SenderQuery{Sort: "count"}}

	search := widget.NewEntry()
	search.SetPlaceHolder("Search address or name…")
	search.OnChanged = func(s string) { t.query.Search = strings.TrimSpace(s); t.reload() }
	group := widget.NewRadioGroup([]string{"Sender", "Domain"}, func(s string) { t.query.ByDomain = s == "Domain"; t.reload() })
	group.Horizontal = true
	group.Required = true
	group.SetSelected("Sender")
	cat := widget.NewSelect(categoryOptions, func(s string) {
		if s == categoryOptions[0] {
			s = ""
		}
		t.query.Category = s
		t.reload()
	})
	cat.SetSelected(categoryOptions[0])
	sortSel := widget.NewSelect(sortOptions, func(s string) { t.query.Sort = sortKeys[s]; t.reload() })
	sortSel.SetSelected(sortOptions[0])
	news := widget.NewCheck("Newsletters only", func(b bool) { t.query.OnlyNewsletters = b; t.reload() })
	t.count = widget.NewLabel("")

	filters := container.NewBorder(nil, nil, nil, container.NewHBox(group, cat, sortSel, news, t.count), search)

	t.table = newRowTable(senderCols, func(row, col int, l *widget.Label) {
		senderCell(t.rows[row], col, l)
		setGray(l, !t.detail.canAdd(t.rows[row]))
	}, func() { t.detail.show(pick(t.table, t.rows)) }, a.addSelected)

	t.detail = newDetailPanel(a, func() { t.table.Refresh() })
	split := container.NewHSplit(t.table, container.NewPadded(t.detail.content))
	split.Offset = 0.68
	t.content = container.NewBorder(container.NewPadded(filters), nil, nil, nil, split)
	return t
}

func senderCell(r store.SenderStats, col int, l *widget.Label) {
	switch col {
	case 0:
		l.SetText(r.Key)
	case 1:
		l.SetText(r.Name)
	case 2:
		l.Alignment = fyne.TextAlignTrailing
		l.SetText(thousands(r.Count))
	case 3:
		l.Alignment = fyne.TextAlignTrailing
		l.SetText(humanBytes(r.Bytes))
	case 4:
		l.Alignment = fyne.TextAlignTrailing
		l.SetText(fmt.Sprintf("%.0f%%", 100*float64(r.Unread)/float64(r.Count)))
	case 5:
		l.SetText(r.Newest.Format("2 Jan 2006"))
	}
}

func (t *sendersTab) reload() {
	if t.table == nil {
		return // still building widgets
	}
	rows, err := t.app.st.Senders(t.query)
	if err != nil {
		t.app.showError(err)
		return
	}
	t.rows = rows
	t.count.SetText(fmt.Sprintf("%s shown", thousands(len(rows))))
	t.detail.load(t.kind())
	t.table.reset(len(rows))
	t.table.ScrollToTop()
	t.detail.show(nil)
}

func (t *sendersTab) kind() string {
	if t.query.ByDomain {
		return "domain"
	}
	return "sender"
}
