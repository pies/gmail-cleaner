package ui

import (
	"fmt"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/pies/gmail-cleaner/internal/store"
)

// TestScreenshots renders every tab to PNG. Run it with GMAIL_CLEANER_SHOTS=<dir>, and optionally
// GMAIL_CLEANER_DEMO_DB=<db> (without it: a made-up mailbox).
func TestScreenshots(t *testing.T) {
	db, out := os.Getenv("GMAIL_CLEANER_DEMO_DB"), os.Getenv("GMAIL_CLEANER_SHOTS")
	if out == "" {
		t.Skip("set GMAIL_CLEANER_SHOTS")
	}
	if db == "" {
		db = filepath.Join(t.TempDir(), "demo.db")
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if os.Getenv("GMAIL_CLEANER_DEMO_DB") == "" {
		st.Upsert(demoMail())
	}
	fa := test.NewApp()
	defer fa.Quit()
	a := build(fa, st, t.TempDir())
	a.win.Resize(fyne.NewSize(1200, 800))
	shot := func(name string) {
		f, err := os.Create(filepath.Join(out, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, a.win.Canvas().Capture()); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"overview", "senders", "categories", "largest", "basket"} {
		a.tabs.SelectIndex(i)
		if name == "senders" {
			a.senders.table.click(0, 0)
			a.senders.detail.onAdd()
			shot("senders-one")
			a.senders.table.click(2, fyne.KeyModifierShift)
			a.senders.detail.onAdd()
			a.senders.table.click(4, fyne.KeyModifierControl)
		}
		if name == "largest" {
			a.largest.table.click(0, 0)
			a.largest.table.click(4, fyne.KeyModifierShift)
		}
		if name == "categories" {
			tab := a.categories.table
			tab.click(1, 0)
			tab.click(0, 0)
			tab.click(1, 0)
			tab.click(3, fyne.KeyModifierShift)
		}
		if name == "basket" {
			a.basket.rules = []store.Rule{
				{Kind: "sender", Value: "news@shop.example", KeepStarred: true, KeepAttachments: true},
				{Kind: "domain", Value: "travel.example", OlderThanMonths: 12, KeepStarred: true},
			}
			a.basket.reload()
			a.basket.list.Select(1)
		}
		shot(name)
	}
	a.linkDialog("Log in to Google", "Open this link in the browser that has your Gmail account.\nThis window closes when you have logged in.", "https://accounts.google.com/o/oauth2/auth?client_id=demo", "Cancel", nil).Show()
	shot("login")
}

// demoMail is a made-up mailbox: newsletters, shops and notifications on .example domains.
func demoMail() []store.Message {
	type sender struct {
		addr, name, category string
		n, size              int
		unsub                bool
	}
	senders := []sender{
		{"news@shop.example", "Shop Newsletter", "PROMOTIONS", 900, 60_000, true},
		{"deals@travel.example", "Travel Deals", "PROMOTIONS", 640, 80_000, true},
		{"noreply@social.example", "Social Network", "SOCIAL", 820, 25_000, true},
		{"alerts@bank.example", "Your Bank", "UPDATES", 300, 15_000, false},
		{"orders@shop.example", "Shop Orders", "UPDATES", 180, 40_000, false},
		{"digest@forum.example", "Forum Digest", "FORUMS", 520, 30_000, true},
		{"team@app.example", "App Team", "UPDATES", 260, 20_000, true},
		{"photos@cloud.example", "Cloud Photos", "UPDATES", 90, 2_500_000, false},
		{"friend@mail.example", "A Friend", "PRIMARY", 140, 120_000, false},
		{"weekly@news.example", "Weekly News", "PROMOTIONS", 410, 90_000, true},
		{"tickets@travel.example", "Travel Tickets", "UPDATES", 70, 300_000, false},
		{"info@club.example", "Sports Club", "PROMOTIONS", 230, 45_000, true},
	}
	r := rand.New(rand.NewSource(1))
	var out []store.Message
	for _, s := range senders {
		domain := s.addr[strings.IndexByte(s.addr, '@')+1:]
		for i := 0; i < s.n; i++ {
			labels := []string{"CATEGORY_" + s.category}
			if r.Intn(10) < 7 {
				labels = append(labels, "INBOX")
			}
			if r.Intn(40) == 0 {
				labels = append(labels, "STARRED")
			}
			if s.size > 200_000 && r.Intn(2) == 0 {
				labels = append(labels, store.LabelAttachment)
			}
			m := store.Message{
				ID: fmt.Sprintf("%s-%d", s.addr, i), FromAddr: s.addr, FromName: s.name, FromDomain: domain,
				Subject: fmt.Sprintf("%s #%d", s.name, i+1), Size: int64(s.size/2 + r.Intn(s.size)),
				Date:   time.Now().Add(-time.Duration(r.Int63n(int64(6 * 365 * 24 * time.Hour)))),
				Labels: labels, Unread: r.Intn(3) > 0,
			}
			if s.unsub {
				m.ListUnsub = "<https://" + domain + "/unsubscribe>"
			}
			out = append(out, m)
		}
	}
	return out
}
