package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// BarChart draws vertical bars with labels under them and the largest
// value at the top left.
type BarChart struct {
	widget.BaseWidget
	values []float64
	labels []string
	format func(float64) string
	// LabelEvery shows every n-th label so they don't overlap.
	LabelEvery int
}

func NewBarChart(format func(float64) string) *BarChart {
	c := &BarChart{format: format, LabelEvery: 1}
	c.ExtendBaseWidget(c)
	return c
}

func (c *BarChart) SetData(labels []string, values []float64) {
	c.labels, c.values = labels, values
	c.Refresh()
}

func (c *BarChart) CreateRenderer() fyne.WidgetRenderer {
	r := &barRenderer{chart: c, max: canvas.NewText("", theme.Color(theme.ColorNameForeground))}
	r.max.TextSize = theme.CaptionTextSize()
	r.rebuild()
	return r
}

type barRenderer struct {
	chart  *BarChart
	bars   []*canvas.Rectangle
	labels []*canvas.Text
	max    *canvas.Text
}

func (r *barRenderer) rebuild() {
	c := r.chart
	fg := theme.Color(theme.ColorNameForeground)
	bar := theme.Color(theme.ColorNamePrimary)
	for len(r.bars) < len(c.values) {
		rect := canvas.NewRectangle(bar)
		rect.CornerRadius = 2
		r.bars = append(r.bars, rect)
		t := canvas.NewText("", fg)
		t.TextSize = theme.CaptionTextSize()
		t.Alignment = fyne.TextAlignCenter
		r.labels = append(r.labels, t)
	}
	r.bars, r.labels = r.bars[:len(c.values)], r.labels[:len(c.values)]
	for i := range c.values {
		r.bars[i].FillColor = bar
		r.labels[i].Color = fg
		r.labels[i].Text = ""
		if c.LabelEvery <= 1 || i%c.LabelEvery == 0 || i == len(c.values)-1 {
			r.labels[i].Text = c.labels[i]
		}
	}
	r.max.Color = fg
	r.max.Text = ""
	if m := r.maxValue(); m > 0 {
		r.max.Text = "max " + c.format(m)
	}
}

func (r *barRenderer) maxValue() float64 {
	var m float64
	for _, v := range r.chart.values {
		m = max(m, v)
	}
	return m
}

func (r *barRenderer) Layout(size fyne.Size) {
	n := len(r.chart.values)
	if n == 0 {
		return
	}
	labelH := fyne.MeasureText("0", theme.CaptionTextSize(), fyne.TextStyle{}).Height + 2
	top := labelH
	plotH := size.Height - labelH - top
	slot := size.Width / float32(n)
	gap := max(slot*0.15, 1)
	m := r.maxValue()
	for i, v := range r.chart.values {
		h := float32(0)
		if m > 0 {
			h = plotH * float32(v/m)
		}
		if v > 0 && h < 1 {
			h = 1
		}
		x := float32(i) * slot
		r.bars[i].Move(fyne.NewPos(x+gap/2, top+plotH-h))
		r.bars[i].Resize(fyne.NewSize(slot-gap, h))
		lw := max(slot, fyne.MeasureText(r.labels[i].Text, theme.CaptionTextSize(), fyne.TextStyle{}).Width)
		r.labels[i].Move(fyne.NewPos(x+slot/2-lw/2, top+plotH+2))
		r.labels[i].Resize(fyne.NewSize(lw, labelH))
	}
	r.max.Move(fyne.NewPos(0, 0))
}

func (r *barRenderer) MinSize() fyne.Size { return fyne.NewSize(200, 160) }

func (r *barRenderer) Refresh() {
	r.rebuild()
	r.Layout(r.chart.Size())
	canvas.Refresh(r.chart)
}

func (r *barRenderer) Objects() []fyne.CanvasObject {
	objs := make([]fyne.CanvasObject, 0, 2*len(r.bars)+1)
	for _, b := range r.bars {
		objs = append(objs, b)
	}
	for _, l := range r.labels {
		objs = append(objs, l)
	}
	return append(objs, r.max)
}

func (r *barRenderer) Destroy() {}
