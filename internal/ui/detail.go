package ui

import (
	"fmt"
	"regexp"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/store"
)

var ageOptions = []string{"Any age", "Older than 1 month", "Older than 3 months", "Older than 6 months", "Older than 1 year", "Older than 2 years"}
var ageMonths = map[string]int{"Any age": 0, "Older than 1 month": 1, "Older than 3 months": 3, "Older than 6 months": 6, "Older than 1 year": 12, "Older than 2 years": 24}

// detailPanel turns the selected senders or domains into basket rules.
type detailPanel struct {
	app     *App
	content fyne.CanvasObject

	kind       string // "sender" or "domain"
	sel        []store.SenderStats
	usable     map[store.SenderKey]bool // who has messages the settings match
	onSettings func()                   // redraws the list

	selTitle  *widget.Label
	selInfo   *widget.Label
	age       *widget.Select
	keepStar  *widget.Check
	keepAtt   *widget.Check
	keepLabel *widget.Check
	matchInfo *widget.Label
	addBtn    *widget.Button
	gmailBtn  *widget.Button
	unsubBtn  *widget.Button
	preview   *preview
	pane      *fyne.Container
	hint      *widget.Label
}

func newDetailPanel(a *App, onSettings func()) *detailPanel {
	t := &detailPanel{app: a, onSettings: onSettings}
	t.selTitle = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.selTitle.Wrapping = fyne.TextWrapBreak
	t.selInfo = widget.NewLabel("")
	t.selInfo.Wrapping = fyne.TextWrapWord
	t.age = widget.NewSelect(ageOptions, func(string) { t.settingsChanged() })
	t.age.SetSelected("Older than 6 months")
	t.keepStar = widget.NewCheck("Keep starred and important", func(bool) { t.settingsChanged() })
	t.keepStar.SetChecked(true)
	t.keepAtt = widget.NewCheck("Keep with attachments", func(bool) { t.settingsChanged() })
	t.keepAtt.SetChecked(true)
	t.keepLabel = widget.NewCheck("Keep mail with my own labels", func(bool) { t.settingsChanged() })
	t.keepLabel.SetChecked(true)
	t.matchInfo = widget.NewLabel("")
	t.matchInfo.Wrapping = fyne.TextWrapWord
	t.addBtn = widget.NewButtonWithIcon("Add to basket (Ctrl+B)", theme.ContentAddIcon(), t.onAdd)
	t.addBtn.Importance = widget.HighImportance
	t.gmailBtn = widget.NewButtonWithIcon("Show in Gmail", theme.MailComposeIcon(), t.onGmail)
	t.unsubBtn = widget.NewButtonWithIcon("Unsubscribe…", theme.MailForwardIcon(), t.onUnsubscribe)

	t.preview = newPreview(a, "")
	t.pane = container.NewBorder(container.NewVBox(
		t.selTitle, t.selInfo, t.age, t.keepStar, t.keepAtt, t.keepLabel, t.matchInfo, t.addBtn,
		container.NewGridWithColumns(2, t.gmailBtn, t.unsubBtn), widget.NewSeparator(),
	), nil, nil, nil, t.preview.content)
	t.pane.Hide()
	t.hint = widget.NewLabel("Select a sender to see\nwhat you can clean up.\n\nUse Ctrl or Shift to\nselect more than one.")

	t.content = container.NewStack(t.hint, t.pane)
	return t
}

// rules returns one rule for each selected sender or domain.
func (t *detailPanel) rules() []store.Rule {
	rules := make([]store.Rule, len(t.sel))
	for i, s := range t.sel {
		rules[i] = t.rule(s)
	}
	return rules
}

func (t *detailPanel) rule(s store.SenderStats) store.Rule {
	return store.Rule{Kind: t.kind, Value: s.Key, Category: s.Category, OlderThanMonths: ageMonths[t.age.Selected],
		KeepStarred: t.keepStar.Checked, KeepAttachments: t.keepAtt.Checked, KeepLabelled: t.keepLabel.Checked}
}

// load finds out who has messages the settings match. Call it when the
// list is reloaded.
func (t *detailPanel) load(kind string) {
	t.kind = kind
	usable, err := t.app.st.WithMatches(t.rule(store.SenderStats{}))
	if err != nil {
		t.app.showError(err)
		return
	}
	t.usable = usable
}

// canAdd reports whether adding s with the current settings would change
// the basket. The list shows other senders in gray.
func (t *detailPanel) canAdd(s store.SenderStats) bool {
	return t.usable[store.SenderKey{Value: s.Key, Category: s.Category}] && !t.app.basket.has([]store.Rule{t.rule(s)})
}

func (t *detailPanel) settingsChanged() {
	if t.content == nil {
		return // still building widgets
	}
	t.load(t.kind)
	t.updateMatch()
	t.onSettings()
}

// show offers what can be done with the selected senders or domains.
func (t *detailPanel) show(sel []store.SenderStats) {
	t.sel = sel
	if len(t.sel) == 0 {
		t.pane.Hide()
		t.hint.Show()
		return
	}
	s := t.sel[0]
	title := s.Key
	if s.Name != "" && t.kind == "sender" {
		title = s.Name + "\n" + s.Key
	}
	t.gmailBtn.Enable()
	t.unsubBtn.Enable()
	if unsubTarget(s.ListUnsub) == "" {
		t.unsubBtn.Disable()
	}
	if len(t.sel) > 1 {
		title = fmt.Sprintf("%s %ss selected", thousands(len(t.sel)), t.kind)
		for _, x := range t.sel[1:] {
			s.Count += x.Count
			s.Bytes += x.Bytes
			s.Unread += x.Unread
			if x.Newest.After(s.Newest) {
				s.Newest = x.Newest
			}
		}
		t.gmailBtn.Disable()
		t.unsubBtn.Disable()
	}
	t.selTitle.SetText(title)
	t.selInfo.SetText(fmt.Sprintf("%s messages, %s, %s unread\nlast on %s",
		thousands(s.Count), humanBytes(s.Bytes), thousands(s.Unread), s.Newest.Format("2 Jan 2006")))
	t.hint.Hide()
	t.pane.Show()
	t.updateMatch()
}

func (t *detailPanel) updateMatch() {
	if len(t.sel) == 0 {
		return
	}
	rules := t.rules()
	ids, b, err := t.app.st.Match(rules)
	if err != nil {
		t.app.showError(err)
		return
	}
	text := fmt.Sprintf("%s messages, %s", thousands(len(ids)), humanBytes(b))
	if known, _ := t.app.st.Meta("attachments_known"); known == "" && t.keepAtt.Checked {
		text += "\nClick Sync to find out which messages have attachments."
	}
	inBasket := t.app.basket.has(rules)
	if inBasket {
		text += "\nAlready in the basket."
	}
	t.matchInfo.SetText(text)
	if len(ids) == 0 || inBasket {
		t.addBtn.Disable()
	} else {
		t.addBtn.Enable()
	}
	t.preview.show(rules)
	t.pane.Refresh() // label heights depend on the new text
}

func (t *detailPanel) onAdd() {
	if len(t.sel) == 0 {
		return
	}
	if t.kind == "domain" {
		for _, s := range t.sel {
			if sharedDomains[strings.ToLower(s.Key)] {
				msg := fmt.Sprintf("%s is a mail service many people use. This rule covers mail from everyone with an address there, friends and family included.\n\nAdd it anyway?", s.Key)
				dialog.ShowConfirm("Shared mail domain", msg, func(ok bool) {
					if ok {
						t.app.basket.add(t.rules())
					}
				}, t.app.win)
				return
			}
		}
	}
	t.app.basket.add(t.rules())
}

// sharedDomains are free mail services: a domain rule for one of them covers people, not one sender.
var sharedDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"msn.com": true, "yahoo.com": true, "icloud.com": true, "me.com": true, "mac.com": true, "aol.com": true,
	"proton.me": true, "protonmail.com": true, "gmx.com": true, "gmx.de": true, "gmx.net": true, "web.de": true,
	"mail.ru": true, "yandex.ru": true, "wp.pl": true, "o2.pl": true, "onet.pl": true, "interia.pl": true,
	"poczta.fm": true, "op.pl": true, "tlen.pl": true, "zoho.com": true, "fastmail.com": true,
}

func (t *detailPanel) onGmail() {
	if len(t.sel) != 1 {
		return
	}
	q := "from:" + t.sel[0].Key
	if m := ageMonths[t.age.Selected]; m > 0 {
		q += fmt.Sprintf(" older_than:%dm", m)
	}
	t.app.gmailSearch(q)
}

func (t *detailPanel) onUnsubscribe() {
	if len(t.sel) != 1 {
		return
	}
	t.app.linkDialog("Unsubscribe", "The sender's unsubscribe link:", unsubTarget(t.sel[0].ListUnsub), "Close", nil).Show()
}

var angleRe = regexp.MustCompile(`<([^>]+)>`)

// unsubTarget picks the link from a List-Unsubscribe header, preferring
// https over mailto.
func unsubTarget(h string) string {
	var mailto string
	for _, m := range angleRe.FindAllStringSubmatch(h, -1) {
		v := strings.TrimSpace(m[1])
		switch {
		case strings.HasPrefix(v, "https://"), strings.HasPrefix(v, "http://"):
			return v
		case strings.HasPrefix(v, "mailto:") && mailto == "":
			mailto = v
		}
	}
	return mailto
}
