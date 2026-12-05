package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

// categoriesTab lists the inbox categories. A click on a category shows or
// hides its senders.
type categoriesTab struct {
	app     *App
	content fyne.CanvasObject

	query   store.SenderQuery
	cats    []store.SenderStats
	open    map[string]bool
	senders map[string][]store.SenderStats // loaded when a category is opened
	rows    []categoryRow
	table   *rowTable
	detail  *detailPanel
}

type categoryRow struct {
	store.SenderStats
	heading bool
}

func newCategoriesTab(a *App) *categoriesTab {
	t := &categoriesTab{app: a, query: store.SenderQuery{Sort: "count"}, open: map[string]bool{}}
	group := widget.NewRadioGroup([]string{"Sender", "Domain"}, func(s string) { t.query.ByDomain = s == "Domain"; t.reload() })
	group.Horizontal = true
	group.Required = true
	group.SetSelected("Sender")
	sortSel := widget.NewSelect(sortOptions, func(s string) { t.query.Sort = sortKeys[s]; t.reload() })
	sortSel.SetSelected(sortOptions[0])
	filters := container.NewHBox(widget.NewLabel("Click a category to show its senders."), group, sortSel)

	t.detail = newDetailPanel(a, func() { t.table.Refresh() })
	t.table = newRowTable(senderCols, t.cell, t.showSelection, a.addSelected)
	t.table.isHeading = func(row int) bool { return t.rows[row].heading }
	t.table.toggle = func(row int) {
		c := t.rows[row].Category
		t.open[c] = !t.open[c]
		t.rebuild()
	}
	split := container.NewHSplit(t.table, container.NewPadded(t.detail.content))
	split.Offset = 0.68
	t.content = container.NewBorder(container.NewPadded(filters), nil, nil, nil, split)
	return t
}

func (t *categoriesTab) cell(row, col int, l *widget.Label) {
	r := t.rows[row]
	gray := !r.heading && !t.detail.canAdd(r.SenderStats)
	if r.heading {
		l.TextStyle.Bold = true
		arrow := "▸ "
		if t.open[r.Category] {
			arrow = "▾ "
		}
		r.Key = arrow + categoryName(r.Category)
	} else {
		r.Key = "      " + r.Key
	}
	senderCell(r.SenderStats, col, l)
	setGray(l, gray)
}

func categoryName(c string) string {
	if c == "other" {
		return "No category"
	}
	return strings.ToUpper(c[:1]) + c[1:]
}

func (t *categoriesTab) reload() {
	if t.table == nil {
		return // still building widgets
	}
	cats, err := t.app.st.Categories()
	if err != nil {
		t.app.showError(err)
		return
	}
	kind := "sender"
	if t.query.ByDomain {
		kind = "domain"
	}
	t.detail.load(kind)
	t.cats = cats
	t.senders = map[string][]store.SenderStats{}
	t.rows = nil // drops the selection
	t.rebuild()
}

// rebuild lists the rows again after a category was opened or closed. It
// keeps the selection of senders that are still shown.
func (t *categoriesTab) rebuild() {
	type key struct{ category, sender string }
	selected := map[key]bool{}
	for _, r := range pick(t.table, t.rows) {
		selected[key{r.Category, r.Key}] = true
	}
	t.rows = nil
	for _, c := range t.cats {
		t.rows = append(t.rows, categoryRow{c, true})
		if !t.open[c.Category] {
			continue
		}
		if _, ok := t.senders[c.Category]; !ok {
			q := t.query
			q.Category = c.Category
			rows, err := t.app.st.Senders(q)
			if err != nil {
				t.app.showError(err)
				return
			}
			t.senders[c.Category] = rows
		}
		for _, s := range t.senders[c.Category] {
			t.rows = append(t.rows, categoryRow{s, false})
		}
	}
	t.table.reset(len(t.rows))
	for i, r := range t.rows {
		if !r.heading && selected[key{r.Category, r.Key}] {
			t.table.selected[i] = true
		}
	}
	t.table.Refresh()
	t.showSelection()
}

func (t *categoriesTab) showSelection() {
	var sel []store.SenderStats
	for _, r := range pick(t.table, t.rows) {
		sel = append(sel, r.SenderStats)
	}
	t.detail.show(sel)
}
