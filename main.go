// Gmail Cleaner: a desktop app to see what fills your Gmail and move
// unwanted mail to the Trash in bulk.
package main

import (
	_ "embed"
	"log"
	"os"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"

	"github.com/pies/gmail-cleaner/internal/store"
	"github.com/pies/gmail-cleaner/internal/ui"
)

//go:embed assets/icon.svg
var icon []byte

func main() {
	cfg, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	cfgDir := filepath.Join(cfg, "gmail-cleaner")
	dataDir := filepath.Join(os.Getenv("HOME"), ".local", "share", "gmail-cleaner")
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		dataDir = filepath.Join(x, "gmail-cleaner")
	}
	for _, d := range []string{cfgDir, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			log.Fatal(err)
		}
	}

	st, err := store.Open(filepath.Join(dataDir, "mail.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()

	// Fyne uses the window title as the X11 window class. StartupWMClass in
	// the launcher must match it for the dock icon to work.
	fa := app.NewWithID("com.ninozaur.gmail-cleaner")
	fa.SetIcon(fyne.NewStaticResource("icon.svg", icon))
	ui.Run(fa, st, cfgDir)
}
