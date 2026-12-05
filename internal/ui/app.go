// Package ui is the Fyne desktop interface.
package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/pies/gmail-cleaner/internal/auth"
	"github.com/pies/gmail-cleaner/internal/mail"
	"github.com/pies/gmail-cleaner/internal/store"
)

type App struct {
	fa     fyne.App
	win    fyne.Window
	st     *store.Store
	cfgDir string

	client *mail.Client
	email  string

	status   *widget.Label
	progress *widget.ProgressBar
	stopBtn  *widget.Button
	syncBtn  *widget.Button
	fastBtn  *widget.Button
	toast    *toast
	cancel   context.CancelFunc

	overview   *overviewTab
	senders    *sendersTab
	categories *categoriesTab
	largest    *largestTab
	basket     *basketTab
	tabs       *container.AppTabs
}

// Run opens the main window and blocks until it is closed.
func Run(fa fyne.App, st *store.Store, cfgDir string) {
	build(fa, st, cfgDir).win.ShowAndRun()
}

func build(fa fyne.App, st *store.Store, cfgDir string) *App {
	a := &App{fa: fa, st: st, cfgDir: cfgDir}
	a.win = fa.NewWindow("Gmail Cleaner")
	a.win.Resize(fyne.NewSize(1200, 800))

	a.status = widget.NewLabel("")
	a.progress = widget.NewProgressBar()
	a.progress.Hide()
	a.syncBtn = widget.NewButtonWithIcon("Sync", theme.ViewRefreshIcon(), a.onSync)
	a.fastBtn = widget.NewButtonWithIcon("Fast download", theme.DownloadIcon(), a.onFast)
	logout := widget.NewButtonWithIcon("Log out", theme.LogoutIcon(), a.onLogout)
	a.stopBtn = widget.NewButtonWithIcon("Stop", theme.MediaStopIcon(), func() {
		if a.cancel != nil {
			a.cancel() // a sync continues where it stopped next time
		}
	})
	a.stopBtn.Hide()
	top := container.NewBorder(nil, nil, container.NewHBox(a.syncBtn, a.fastBtn), logout,
		container.NewVBox(a.status, container.NewBorder(nil, nil, nil, a.stopBtn, a.progress)))

	a.basket = newBasketTab(a)
	a.overview = newOverviewTab(a)
	a.senders = newSendersTab(a)
	a.categories = newCategoriesTab(a)
	a.largest = newLargestTab(a)
	a.tabs = container.NewAppTabs(
		container.NewTabItemWithIcon("Overview", theme.InfoIcon(), a.overview.content),
		container.NewTabItemWithIcon("Senders", theme.AccountIcon(), a.senders.content),
		container.NewTabItemWithIcon("Categories", theme.ListIcon(), a.categories.content),
		container.NewTabItemWithIcon("Largest", theme.StorageIcon(), a.largest.content),
		container.NewTabItemWithIcon("Basket", theme.DeleteIcon(), a.basket.content),
	)
	a.toast = newToast()
	a.win.SetContent(container.NewStack(container.NewBorder(container.NewPadded(top), nil, nil, nil, a.tabs), a.toast.content))
	a.win.Canvas().AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyB, Modifier: fyne.KeyModifierControl},
		func(fyne.Shortcut) { a.addSelected() })
	a.win.SetOnClosed(func() {
		if a.cancel != nil {
			a.cancel()
		}
	})

	a.refreshAll()
	a.showLastSync()
	return a
}

// addSelected does what "Add to basket" on the current tab does. It is
// called for Ctrl+B, and for Enter in a list.
func (a *App) addSelected() {
	if a.win.Canvas().Overlays().Top() != nil {
		return // a dialog is open
	}
	var btn *widget.Button
	switch a.tabs.Selected().Content {
	case a.senders.content:
		btn = a.senders.detail.addBtn
	case a.categories.content:
		btn = a.categories.detail.addBtn
	case a.largest.content:
		btn = a.largest.addBtn
	}
	if btn != nil && !btn.Disabled() {
		btn.OnTapped()
	}
}

func (a *App) showLastSync() {
	a.updateFast()
	last, _ := a.st.Meta("last_sync")
	if last == "" {
		a.status.SetText("Not synced yet. Click Sync to log in and download your mail headers.")
		return
	}
	t, _ := time.Parse(time.RFC3339, last)
	who := ""
	if e, _ := a.st.Meta("email"); e != "" {
		who = e + ", "
	}
	a.status.SetText(fmt.Sprintf("%slast synced %s", who, t.Local().Format("2 Jan 2006 15:04")))
}

// refreshAll reloads every tab from the local database.
func (a *App) refreshAll() {
	a.overview.reload()
	a.senders.reload()
	a.categories.reload()
	a.largest.reload()
	a.basket.reload()
}

// connect logs in if needed. It must run off the UI goroutine because the
// login waits for the browser.
func (a *App) connect(ctx context.Context) error {
	if a.client != nil {
		return nil
	}
	show, hide := a.loginDialog("Log in to Google")
	hc, err := auth.Client(ctx, a.cfgDir, show)
	hide()
	if err != nil {
		return err
	}
	c, err := mail.New(ctx, hc, a.st)
	if err != nil {
		return err
	}
	email, err := c.Email(ctx)
	if err != nil {
		return err
	}
	if old, _ := a.st.Meta("email"); old != "" && old != email {
		return fmt.Errorf("this database belongs to %s, but you logged in as %s; log out and log in with %s", old, email, old)
	}
	if err := a.st.SetMeta("email", email); err != nil {
		return err
	}
	a.client, a.email = c, email
	return nil
}

// runTask runs fn in the background with the progress bar shown and the
// Sync button disabled. done runs on the UI goroutine afterwards.
func (a *App) runTask(fn func(ctx context.Context, p mail.Progress) error, done func(error)) bool {
	if a.cancel != nil {
		dialog.ShowInformation("Busy", "Wait for the current task to finish.", a.win)
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.syncBtn.Disable()
	a.fastBtn.Disable()
	a.progress.SetValue(0)
	a.progress.Show()
	a.stopBtn.Show()

	var last time.Time
	progress := func(stage string, n, total int) {
		if time.Since(last) < 200*time.Millisecond && n != total {
			return
		}
		last = time.Now()
		fyne.Do(func() {
			if total > 0 {
				a.status.SetText(fmt.Sprintf("%s: %d of %d", stage, n, total))
				a.progress.SetValue(float64(n) / float64(total))
			} else {
				a.status.SetText(stage + "…")
			}
		})
	}
	go func() {
		err := fn(ctx, progress)
		fyne.Do(func() {
			a.cancel = nil
			cancel()
			a.syncBtn.Enable()
			a.fastBtn.Enable()
			a.progress.Hide()
			a.stopBtn.Hide()
			a.showLastSync()
			if auth.IsExpired(err) {
				a.client = nil // the next task logs in again
			}
			done(err)
		})
	}()
	return true
}

func (a *App) onSync() {
	a.status.SetText("Connecting…")
	a.runTask(func(ctx context.Context, p mail.Progress) error {
		if err := a.connect(ctx); err != nil {
			return err
		}
		return a.client.Sync(ctx, p)
	}, func(err error) {
		a.refreshAll()
		a.showError(err)
	})
}

// loginDialog returns functions that show a login link and hide it again.
func (a *App) loginDialog(title string) (show func(string), hide func()) {
	var d dialog.Dialog // only used on the UI goroutine
	show = func(u string) {
		fyne.Do(func() {
			d = a.linkDialog(title, "Open this link in the browser that has your Gmail account.\nThis window closes when you have logged in.", u, "Cancel", a.cancelTask)
			d.Show()
		})
	}
	hide = func() {
		fyne.Do(func() {
			if d != nil {
				d.Hide()
			}
		})
	}
	return show, hide
}

// onFast downloads all headers over IMAP, then lets a normal sync fill in
// the rest.
func (a *App) onFast() {
	dialog.ShowConfirm("Fast download", `Downloads all headers over IMAP instead of the slower Gmail API.

Google will ask for full access to your mailbox, because IMAP has no
narrower permission. This login is used only for this download and is
not saved. The app only reads message headers with it.`, func(ok bool) {
		if !ok {
			return
		}
		a.runTask(func(ctx context.Context, p mail.Progress) error {
			if err := a.connect(ctx); err != nil {
				return err
			}
			show, hide := a.loginDialog("Log in for the fast download")
			token, err := auth.IMAPToken(ctx, a.cfgDir, a.email, show)
			hide()
			if err != nil {
				return err
			}
			if err := mail.DownloadIMAP(ctx, a.st, a.email, token, p); err != nil {
				return fmt.Errorf("fast download: %w", err)
			}
			return a.client.Sync(ctx, p)
		}, func(err error) {
			a.refreshAll()
			a.showError(err)
		})
	}, a.win)
}

// updateFast shows the fast download only until the first sync is complete.
func (a *App) updateFast() {
	if hid, _ := a.st.Meta("history_id"); hid == "" {
		a.fastBtn.Show()
	} else {
		a.fastBtn.Hide()
	}
}

func (a *App) onLogout() {
	dialog.ShowConfirm("Log out", "Remove the saved Google login? The downloaded headers stay on this computer.", func(ok bool) {
		if !ok {
			return
		}
		if err := auth.Logout(a.cfgDir); err != nil {
			a.showError(err)
			return
		}
		a.client, a.email = nil, ""
		a.status.SetText("Logged out.")
	}, a.win)
}

func (a *App) showError(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	if errors.Is(err, auth.ErrNoCredentials) {
		a.showSetup()
		return
	}
	if auth.IsExpired(err) {
		dialog.ShowInformation("Login expired", "Google ended the login. Apps in Testing status are logged out after 7 days.\n\nClick Sync to log in again.", a.win)
		return
	}
	dialog.ShowError(err, a.win)
}

func (a *App) showSetup() {
	text := widget.NewRichTextFromMarkdown(fmt.Sprintf(`**One-time Google setup**

1. Open the Google Cloud console and create a project (any name).
2. Enable the **Gmail API** for it.
3. *Google Auth Platform → Branding*: fill in an app name and your e-mail. Audience: **External**, and add your own Gmail address as a **test user**.
4. *Clients → Create client*: type **Desktop app**. Download the JSON.
5. Save it as:

    %s

Then click Sync again.

While the app is in *Testing*, Google asks you to log in again every 7 days.`, filepath.Join(a.cfgDir, "credentials.json")))
	text.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustom("Set up Gmail access", "Close", container.NewVBox(text, a.linkRow("https://console.cloud.google.com/apis/library/gmail.googleapis.com")), a.win)
	d.Resize(fyne.NewSize(620, 460))
	d.Show()
}

// cancelTask stops the running background task, if any.
func (a *App) cancelTask() {
	if a.cancel != nil {
		a.cancel()
	}
}

// linkRow shows a URL with buttons to copy it or open it in the default
// browser, which may not be the one with the right Google account.
func (a *App) linkRow(link string) fyne.CanvasObject {
	e := widget.NewEntry()
	e.SetText(link)
	copyBtn := widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), func() { a.fa.Clipboard().SetContent(link) })
	copyBtn.Importance = widget.HighImportance
	open := widget.NewButton("Open in default browser", func() {
		u, err := url.Parse(link)
		if err == nil {
			err = a.fa.OpenURL(u)
		}
		a.showError(err)
	})
	return container.NewVBox(e, container.NewHBox(copyBtn, open))
}

func (a *App) linkDialog(title, text, link, dismiss string, onDismiss func()) dialog.Dialog {
	var d *dialog.CustomDialog
	btn := widget.NewButton(dismiss, func() {
		d.Hide()
		if onDismiss != nil {
			onDismiss()
		}
	})
	d = dialog.NewCustomWithoutButtons(title, container.NewVBox(widget.NewLabel(text), a.linkRow(link)), a.win)
	d.SetButtons([]fyne.CanvasObject{btn})
	d.Resize(fyne.NewSize(640, 240))
	return d
}

// gmailSearch shows the link to a Gmail search for the logged-in account.
func (a *App) gmailSearch(q string) {
	acct := "0"
	if e, _ := a.st.Meta("email"); e != "" {
		acct = e
	}
	link := "https://mail.google.com/mail/u/" + url.PathEscape(acct) + "/#search/" + url.PathEscape(q)
	a.linkDialog("Show in Gmail", "Open this link in the browser that has your Gmail account.", link, "Close", nil).Show()
}
