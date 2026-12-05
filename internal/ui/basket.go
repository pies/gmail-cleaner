package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/mail"
	"github.com/pies/gmail-cleaner/internal/store"
)

// basketTab collects rules; nothing touches Gmail until "Move to Trash".
type basketTab struct {
	app     *App
	content fyne.CanvasObject

	rules   []store.Rule
	in      map[store.Rule]bool // the same rules, for has
	counts  []string            // "N messages, size" per rule
	list    *widget.List
	preview *preview
	total   *widget.Label
	trash   *widget.Button
	clear   *widget.Button
}

func newBasketTab(a *App) *basketTab {
	t := &basketTab{app: a}
	if raw, _ := a.st.Meta("basket"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &t.rules)
	}
	t.list = widget.NewList(
		func() int { return len(t.rules) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return container.NewBorder(nil, nil, nil, widget.NewButtonWithIcon("", theme.DeleteIcon(), nil), l)
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			c := o.(*fyne.Container)
			c.Objects[0].(*widget.Label).SetText(fmt.Sprintf("%s  —  %s", t.rules[i], t.counts[i]))
			c.Objects[1].(*widget.Button).OnTapped = func() { t.remove(i) }
		})
	t.preview = newPreview(a, "Select a rule to see its messages.")
	t.list.OnSelected = func(i widget.ListItemID) {
		if i < len(t.rules) {
			t.preview.show([]store.Rule{t.rules[i]})
		}
	}
	t.total = widget.NewLabel("")
	t.trash = widget.NewButtonWithIcon("Move to Trash", theme.DeleteIcon(), t.onTrash)
	t.trash.Importance = widget.DangerImportance
	t.clear = widget.NewButton("Empty basket", func() {
		t.rules = nil
		t.save()
		t.reload()
	})
	note := widget.NewLabel("Messages go to Gmail's Trash, where you can restore them for 30 days.\nRules keep starred messages and attachments only where they say so.")
	note.Wrapping = fyne.TextWrapWord
	bottom := container.NewVBox(widget.NewSeparator(), note, t.total, container.NewHBox(layout.NewSpacer(), t.clear, t.trash))
	split := container.NewHSplit(t.list, container.NewPadded(t.preview.content))
	split.Offset = 0.68
	t.content = container.NewBorder(nil, container.NewPadded(bottom), nil, nil, split)
	return t
}

// add puts rules in the basket. A rule replaces earlier ones for the same
// sender, domain or message, because with both the less careful one would
// win. A rule for one category replaces only a rule for that category.
func (t *basketTab) add(rules []store.Rule) {
	type key struct{ kind, value, category string }
	fresh := map[key]bool{}
	for _, r := range rules {
		fresh[key{r.Kind, r.Value, r.Category}] = true
	}
	t.rules = slices.DeleteFunc(t.rules, func(r store.Rule) bool {
		return fresh[key{r.Kind, r.Value, r.Category}] || fresh[key{r.Kind, r.Value, ""}]
	})
	t.rules = append(t.rules, rules...)
	t.save()
	t.reload()
	ids, b, err := t.app.st.Match(rules)
	if err != nil {
		t.app.showError(err)
		return
	}
	what := fmt.Sprintf("%s rules", thousands(len(rules)))
	if len(rules) == 1 {
		what = rules[0].String()
	}
	t.app.toast.show("Added to basket", fmt.Sprintf("%s\n%s messages, %s", what, thousands(len(ids)), humanBytes(b)))
}

// has reports whether all rules are in the basket already.
func (t *basketTab) has(rules []store.Rule) bool {
	for _, r := range rules {
		if !t.in[r] {
			return false
		}
	}
	return true
}

func (t *basketTab) remove(i int) {
	if i < 0 || i >= len(t.rules) {
		return
	}
	t.rules = append(t.rules[:i], t.rules[i+1:]...)
	t.save()
	t.reload()
}

func (t *basketTab) save() {
	raw, _ := json.Marshal(t.rules)
	if err := t.app.st.SetMeta("basket", string(raw)); err != nil {
		t.app.showError(err)
	}
}

func (t *basketTab) reload() {
	t.in = map[store.Rule]bool{}
	for _, r := range t.rules {
		t.in[r] = true
	}
	t.counts = make([]string, len(t.rules))
	for i, r := range t.rules {
		n, b, err := t.app.st.RuleCount(r)
		if err != nil {
			t.app.showError(err)
			return
		}
		t.counts[i] = fmt.Sprintf("%s messages, %s", thousands(n), humanBytes(b))
	}
	ids, bytes, err := t.app.st.Match(t.rules)
	if err != nil {
		t.app.showError(err)
		return
	}
	t.total.SetText(fmt.Sprintf("In total: %s messages, %s (overlaps counted once)", thousands(len(ids)), humanBytes(bytes)))
	if len(ids) == 0 {
		t.trash.Disable()
		t.trash.SetText("Move to Trash")
	} else {
		t.trash.Enable()
		t.trash.SetText(fmt.Sprintf("Move %s messages to Trash", thousands(len(ids))))
	}
	if len(t.rules) == 0 {
		t.clear.Disable()
	} else {
		t.clear.Enable()
	}
	t.list.UnselectAll() // the rules may have moved
	t.preview.show(nil)
	t.list.Refresh()
	t.content.Refresh() // button widths depend on the new text
	// "Add to basket" and the gray rows depend on what is in the basket.
	t.app.senders.detail.updateMatch()
	t.app.categories.detail.updateMatch()
	t.app.largest.showSelection()
	t.app.senders.table.Refresh()
	t.app.categories.table.Refresh()
	t.app.largest.table.Refresh()
}

func (t *basketTab) onTrash() {
	ids, bytes, err := t.app.st.Match(t.rules)
	if err != nil || len(ids) == 0 {
		t.app.showError(err)
		return
	}
	if t.app.cancel != nil {
		dialog.ShowInformation("Busy", "Wait for the current task to finish.", t.app.win)
		return
	}
	msg := fmt.Sprintf("Move %s messages (%s) to Gmail's Trash?\n\nYou can restore them from the Trash for 30 days.", thousands(len(ids)), humanBytes(bytes))
	dialog.ShowConfirm("Move to Trash", msg, func(ok bool) {
		if !ok {
			return
		}
		var moved int
		t.app.runTask(func(ctx context.Context, p mail.Progress) error {
			if err := t.app.connect(ctx); err != nil {
				return err
			}
			// Bring labels up to date first, so a message starred since
			// the last sync is not trashed by a "keep starred" rule.
			if err := t.app.client.Sync(ctx, p); err != nil {
				return err
			}
			fresh, _, err := t.app.st.Match(t.rules)
			if err != nil {
				return err
			}
			// Only what was confirmed: mail that arrived since, or now matches, waits for the next time.
			confirmed := make(map[string]bool, len(ids))
			for _, id := range ids {
				confirmed[id] = true
			}
			var still []string
			for _, id := range fresh {
				if confirmed[id] {
					still = append(still, id)
				}
			}
			moved, err = t.app.client.Trash(ctx, still, p)
			return err
		}, func(err error) {
			if err == nil {
				t.rules = nil
				t.save()
			}
			t.app.refreshAll()
			if err != nil {
				t.app.showError(fmt.Errorf("moved %d messages, then: %w", moved, err))
				return
			}
			dialog.ShowInformation("Done", fmt.Sprintf("Moved %s messages to the Trash.", thousands(moved)), t.app.win)
		})
	}, t.app.win)
}
