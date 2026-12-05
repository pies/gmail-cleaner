package ui

import (
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

// Clicks go through the same mouse events as in the real window.
func TestMultiSelect(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var msgs []store.Message
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		msgs = append(msgs, store.Message{ID: id, FromAddr: id + "@x.y", FromDomain: "x.y", Date: sevenMonthsAgo, Size: int64(100 - i)})
	}
	msgs[1].Labels = []string{store.LabelAttachment}
	st.Upsert(msgs)
	fa := test.NewApp()
	defer fa.Quit()
	a := build(fa, st, t.TempDir())
	a.win.Resize(fyne.NewSize(1200, 800))
	a.tabs.SelectIndex(1)
	a.senders.query.Sort = "size"
	a.senders.reload()

	tab := a.senders.table
	rowHeight := tab.CreateCell().MinSize().Height + tab.Theme().Size("padding")
	click := func(row int, mod fyne.KeyModifier, want string) {
		t.Helper()
		// The header is as tall as a row.
		e := fyne.PointEvent{Position: fyne.NewPos(20, (float32(row)+1.5)*rowHeight)}
		tab.MouseDown(&desktop.MouseEvent{PointEvent: e, Button: desktop.MouseButtonPrimary, Modifier: mod})
		tab.Tapped(&e)
		got := ""
		for _, s := range a.senders.detail.sel {
			got += s.Key[:1]
		}
		if got != want {
			t.Errorf("click on row %d with modifier %d: selected %q, want %q", row, mod, got, want)
		}
	}
	const ctrl, shift = fyne.KeyModifierControl, fyne.KeyModifierShift
	click(1, 0, "b")
	click(3, shift, "bcd")
	click(0, shift, "ab") // the range still starts at b
	click(4, ctrl, "abe")
	click(4, ctrl, "ab")
	click(4, ctrl, "abe")
	click(2, ctrl|shift, "abcde")
	click(2, 0, "c")
	click(2, 0, "c")
	click(2, ctrl, "")
	click(0, 0, "a")
	click(2, shift, "abc")

	a.senders.detail.onAdd()
	if ids, _, _ := st.Match(a.basket.rules); len(a.basket.rules) != 3 || len(ids) != 2 {
		t.Errorf("basket has %v matching %v, want 3 rules that keep b", a.basket.rules, ids)
	}
	if !a.toast.card.Visible() || a.win.Canvas().Overlays().Top() != nil {
		t.Error("adding to the basket should show a message and no dialog")
	}
	// The message must not block the window under it.
	// The layer it is on must not block clicks on the window under it.
	box := a.senders.detail.keepAtt
	test.TapCanvas(a.win.Canvas(), fa.Driver().AbsolutePositionForObject(box).AddXY(15, 15))
	if box.Checked {
		t.Error("the click didn't reach the checkbox")
	}
	a.senders.detail.onAdd()
	if ids, _, _ := st.Match(a.basket.rules); len(a.basket.rules) != 3 || len(ids) != 3 {
		t.Errorf("basket has %v matching %v, want the 3 rules replaced", a.basket.rules, ids)
	}
	a.senders.reload()
	if len(a.senders.detail.sel) != 0 || a.senders.detail.pane.Visible() {
		t.Error("reload kept the selection")
	}
}

func TestCategoriesTab(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	msg := func(id, from, category string) store.Message {
		return store.Message{ID: id, FromAddr: from, Date: sevenMonthsAgo, Size: 1, Labels: []string{"CATEGORY_" + category}}
	}
	st.Upsert([]store.Message{
		msg("1", "a@x.y", "PROMOTIONS"), msg("2", "a@x.y", "PROMOTIONS"), msg("3", "b@x.y", "PROMOTIONS"),
		msg("4", "a@x.y", "UPDATES"), msg("5", "c@x.y", "UPDATES"),
	})
	fa := test.NewApp()
	defer fa.Quit()
	a := build(fa, st, t.TempDir())
	tab := a.categories
	expect := func(step string, rows, selected int) {
		t.Helper()
		if len(tab.rows) != rows || len(tab.detail.sel) != selected {
			t.Fatalf("%s: %d rows, %d selected, want %d and %d", step, len(tab.rows), len(tab.detail.sel), rows, selected)
		}
	}
	expect("start", 2, 0)
	tab.table.click(1, 0)
	expect("open updates", 4, 0)
	tab.table.click(2, 0)
	expect("select a sender in updates", 4, 1)
	tab.table.click(0, 0)
	expect("open promotions", 6, 1)
	if s := tab.detail.sel[0]; s.Category != "updates" {
		t.Fatalf("the selection moved to %+v", s)
	}
	tab.detail.onAdd()
	if ids, _, _ := st.Match(a.basket.rules); len(ids) != 1 {
		t.Fatalf("the rule matches %v, want only the message in updates", ids)
	}
	tab.table.click(1, 0)
	tab.table.click(4, fyne.KeyModifierShift)
	expect("select across the updates heading", 6, 3)
	tab.table.click(0, 0)
	expect("close promotions", 4, 1)
}

func TestAddButton(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Upsert([]store.Message{
		{ID: "1", FromAddr: "a@x.y", Date: sevenMonthsAgo, Size: 2, Labels: []string{"STARRED"}},
		{ID: "2", FromAddr: "b@x.y", Date: sevenMonthsAgo, Size: 1},
	})
	fa := test.NewApp()
	defer fa.Quit()
	a := build(fa, st, t.TempDir())
	a.senders.query.Sort = "size"
	a.senders.reload()
	d := a.senders.detail
	expect := func(step string, enabled bool) {
		t.Helper()
		if d.addBtn.Disabled() == enabled {
			t.Errorf("%s: enabled = %v, want %v", step, !enabled, enabled)
		}
	}
	gray := func(step string, want ...bool) {
		t.Helper()
		for i, w := range want {
			c := a.senders.table.CreateCell()
			a.senders.table.UpdateCell(widget.TableCellID{Row: i}, c)
			if got := c.(*fyne.Container).Objects[1].(*widget.Label).Importance == widget.LowImportance; got != w {
				t.Errorf("%s: row %d gray = %v, want %v", step, i, got, w)
			}
		}
	}
	gray("start", true, false)
	a.senders.table.click(0, 0)
	expect("only a starred message", false)
	d.keepStar.SetChecked(false)
	expect("starred included", true)
	gray("starred included", false, false)
	d.onAdd()
	expect("added", false)
	gray("added", true, false)
	d.keepAtt.SetChecked(false)
	expect("other settings", true)
	d.keepAtt.SetChecked(true)
	expect("same settings again", false)
	a.senders.table.click(1, fyne.KeyModifierControl)
	expect("one of two in the basket", true)
	a.senders.table.click(0, 0)
	a.basket.remove(0)
	expect("removed from the basket", true)
	gray("removed from the basket", false, false)
	d.age.SetSelected("Older than 1 year")
	gray("older than a year", true, true)
	d.age.SetSelected("Any age")

	enter := &fyne.KeyEvent{Name: fyne.KeyReturn}
	a.senders.table.TypedKey(enter)
	if len(a.basket.rules) != 0 {
		t.Error("Enter worked for a tab that isn't shown")
	}
	a.tabs.SelectIndex(1)
	a.senders.table.TypedKey(enter)
	if len(a.basket.rules) != 1 {
		t.Error("Enter didn't add the selected sender")
	}
	expect("added with Enter", false)
	a.basket.remove(0)
	a.linkDialog("", "", "", "", nil).Show()
	a.addSelected()
	if len(a.basket.rules) != 0 {
		t.Error("the shortcut worked behind a dialog")
	}

	l := a.largest
	l.table.click(0, 0)
	if l.addBtn.Disabled() {
		t.Error("largest: disabled for a message that is not in the basket")
	}
	test.Tap(l.addBtn)
	if !l.addBtn.Disabled() || len(a.basket.rules) != 1 {
		t.Error("largest: still enabled after adding")
	}
}

// The detail panel starts at "Older than 6 months".
var sevenMonthsAgo = time.Now().AddDate(0, -7, 0)
