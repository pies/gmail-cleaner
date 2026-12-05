package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const toastTime = 4 * time.Second

// toast is a short message in the bottom right corner. It goes away by
// itself and lets clicks through.
type toast struct {
	content fyne.CanvasObject // lies over the whole window

	card  *fyne.Container
	bg    *canvas.Rectangle
	title *widget.Label
	text  *widget.Label
	shown int // counts messages, so an old timer doesn't hide a new one
}

func newToast() *toast {
	t := &toast{bg: canvas.NewRectangle(nil), text: widget.NewLabel("")}
	t.title = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.bg.StrokeWidth = 1
	t.bg.CornerRadius = 6
	t.card = container.NewStack(t.bg, container.NewPadded(container.NewVBox(t.title, t.text)))
	t.card.Hide()
	t.content = container.NewPadded(container.NewVBox(layout.NewSpacer(), container.NewHBox(layout.NewSpacer(), t.card)))
	return t
}

// show replaces the current message. It must run on the UI goroutine.
func (t *toast) show(title, text string) {
	t.bg.FillColor = theme.Color(theme.ColorNameOverlayBackground)
	t.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	t.title.SetText(title)
	t.text.SetText(text)
	t.card.Show()
	t.content.Refresh() // the card's size depends on the new text
	t.shown++
	n := t.shown
	time.AfterFunc(toastTime, func() {
		fyne.Do(func() {
			if t.shown == n {
				t.card.Hide()
			}
		})
	})
}
