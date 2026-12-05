package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"ninozaur/gmail-cleaner/internal/store"
)

// TestScreenshots renders every tab to PNG. Run it with
// GMAIL_CLEANER_DEMO_DB=<db> GMAIL_CLEANER_SHOTS=<dir>.
func TestScreenshots(t *testing.T) {
	db, out := os.Getenv("GMAIL_CLEANER_DEMO_DB"), os.Getenv("GMAIL_CLEANER_SHOTS")
	if db == "" || out == "" {
		t.Skip("set GMAIL_CLEANER_DEMO_DB and GMAIL_CLEANER_SHOTS")
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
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
