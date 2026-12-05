package ui

import (
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

type overviewTab struct {
	app     *App
	content fyne.CanvasObject

	stats      *widget.Label
	categories *widget.Label
	byYear     *BarChart
	byMonth    *BarChart
}

func newOverviewTab(a *App) *overviewTab {
	t := &overviewTab{app: a}
	t.stats = widget.NewLabel("")
	t.categories = widget.NewLabel("")
	count := func(v float64) string { return fmt.Sprintf("%.0f", v) }
	t.byYear = NewBarChart(count)
	t.byMonth = NewBarChart(count)
	t.byMonth.LabelEvery = 3

	cards := container.NewGridWithColumns(2,
		widget.NewCard("Mailbox", "", t.stats),
		widget.NewCard("Inbox categories", "", t.categories),
	)
	t.content = container.NewVScroll(container.NewVBox(
		cards,
		widget.NewCard("Messages per year", "", t.byYear),
		widget.NewCard("Messages per month, last 2 years", "", t.byMonth),
	))
	return t
}

func (t *overviewTab) reload() {
	st := t.app.st
	o, err := st.Overview()
	if err != nil {
		t.app.showError(err)
		return
	}
	if o.Messages == 0 {
		t.stats.SetText("No messages yet.")
		t.categories.SetText("")
		t.byYear.SetData(nil, nil)
		t.byMonth.SetData(nil, nil)
		return
	}
	t.stats.SetText(fmt.Sprintf("%s messages, %s\n%s unread (%.0f%%)\n%s senders\nFrom %s to %s\n(Trash and Spam are not counted.)",
		thousands(o.Messages), humanBytes(o.Bytes),
		thousands(o.Unread), 100*float64(o.Unread)/float64(o.Messages),
		thousands(o.Senders),
		o.Oldest.Format("Jan 2006"), o.Newest.Format("Jan 2006")))

	cats, err := st.PerCategory()
	if err != nil {
		t.app.showError(err)
		return
	}
	var txt string
	for _, c := range cats {
		txt += fmt.Sprintf("%-12s %8s   %s\n", c.Label, thousands(c.Count), humanBytes(c.Bytes))
	}
	t.categories.TextStyle = fyne.TextStyle{Monospace: true}
	t.categories.SetText(txt)

	t.setChart(t.byYear, st.PerYear, func(s string) string { return s })
	t.setChart(t.byMonth, func() ([]store.Bucket, error) { return st.PerMonth(24) }, func(s string) string {
		m, err := time.Parse("2006-01", s)
		if err != nil {
			return s
		}
		return m.Format("Jan 06")
	})
	t.content.Refresh() // card heights depend on the new text
}

func (t *overviewTab) setChart(c *BarChart, load func() ([]store.Bucket, error), label func(string) string) {
	b, err := load()
	if err != nil {
		t.app.showError(err)
		return
	}
	labels := make([]string, len(b))
	values := make([]float64, len(b))
	for i, x := range b {
		labels[i] = label(x.Label)
		values[i] = float64(x.Count)
	}
	c.SetData(labels, values)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
