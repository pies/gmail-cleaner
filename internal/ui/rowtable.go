package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type column struct {
	title string
	width float32
}

// rowTable is a table that selects whole rows. Click selects one row, Ctrl
// adds or removes a row, and Shift selects a range.
type rowTable struct {
	widget.Table

	rows     int
	selected map[int]bool
	anchor   int // where a Shift range starts
	mod      fyne.KeyModifier
	onChange func() // called when the selection changes
	onEnter  func()
	// Optional: heading rows can't be selected. A click calls toggle instead.
	isHeading func(row int) bool
	toggle    func(row int)
}

// newRowTable makes a table. cell fills in the label of one cell.
func newRowTable(cols []column, cell func(row, col int, l *widget.Label), onChange, onEnter func()) *rowTable {
	t := &rowTable{selected: map[int]bool{}, anchor: -1, onChange: onChange, onEnter: onEnter}
	t.Length = func() (int, int) { return t.rows, len(cols) }
	t.CreateCell = func() fyne.CanvasObject {
		l := widget.NewLabel("")
		l.Truncation = fyne.TextTruncateEllipsis
		return container.NewStack(canvas.NewRectangle(theme.Color(theme.ColorNameSelection)), l)
	}
	t.UpdateCell = func(id widget.TableCellID, o fyne.CanvasObject) {
		if id.Row >= t.rows {
			return
		}
		c := o.(*fyne.Container)
		bg, l := c.Objects[0].(*canvas.Rectangle), c.Objects[1].(*widget.Label)
		bg.FillColor = theme.Color(theme.ColorNameSelection)
		bg.Hidden = !t.selected[id.Row]
		bg.Refresh()
		l.Alignment = fyne.TextAlignLeading
		l.TextStyle = fyne.TextStyle{}
		cell(id.Row, id.Col, l)
	}
	t.ShowHeaderRow = true
	t.CreateHeader = func() fyne.CanvasObject {
		return widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	}
	t.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		if id.Col >= 0 {
			o.(*widget.Label).SetText(cols[id.Col].title)
		}
	}
	t.OnSelected = func(id widget.TableCellID) {
		t.UnselectAll() // the table's own one-cell selection is not used
		t.click(id.Row, t.mod)
	}
	t.ExtendBaseWidget(t)
	for i, c := range cols {
		t.SetColumnWidth(i, c.width)
	}
	return t
}

// MouseDown remembers the modifier keys, which Tapped doesn't get.
func (t *rowTable) MouseDown(e *desktop.MouseEvent) {
	t.mod = e.Modifier
	t.Table.MouseDown(e)
}

func (t *rowTable) Tapped(e *fyne.PointEvent) {
	t.Table.Tapped(e)
	t.mod = 0 // Space on the keyboard also selects
}

func (t *rowTable) TypedKey(e *fyne.KeyEvent) {
	if e.Name == fyne.KeyReturn || e.Name == fyne.KeyEnter {
		t.onEnter()
		return
	}
	t.Table.TypedKey(e)
}

func (t *rowTable) click(row int, mod fyne.KeyModifier) {
	if t.isHeading != nil && t.isHeading(row) {
		t.toggle(row)
		return
	}
	ctrl, shift := mod&fyne.KeyModifierControl != 0, mod&fyne.KeyModifierShift != 0
	if !ctrl {
		clear(t.selected)
	}
	switch {
	case shift && t.anchor >= 0:
		for i := min(t.anchor, row); i <= max(t.anchor, row); i++ {
			if t.isHeading == nil || !t.isHeading(i) {
				t.selected[i] = true
			}
		}
	case ctrl && t.selected[row]:
		delete(t.selected, row)
		t.anchor = row
	default:
		t.selected[row] = true
		t.anchor = row
	}
	t.Refresh()
	t.onChange()
}

// reset shows new data with nothing selected.
func (t *rowTable) reset(rows int) {
	t.rows = rows
	clear(t.selected)
	t.anchor = -1
	t.Refresh()
}

// pick returns the selected rows in table order.
func pick[T any](t *rowTable, rows []T) []T {
	var out []T
	for i, r := range rows {
		if t.selected[i] {
			out = append(out, r)
		}
	}
	return out
}

// setGray grays out a cell. The caller sets its text.
func setGray(l *widget.Label, gray bool) {
	want := widget.MediumImportance
	if gray {
		want = widget.LowImportance
	}
	if l.Importance != want {
		l.Importance = want
		l.Refresh()
	}
}
