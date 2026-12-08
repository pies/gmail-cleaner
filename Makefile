# Needs: Go, gcc, and Fyne's X11/GL headers:
#   sudo apt install gcc libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev
build:
	go build -o gmail-cleaner .

test:
	go test ./...

ID := com.ninozaur.gmail-cleaner
SHARE := $(HOME)/.local/share

# Install for the current user: binary, icon and launcher.
install: build
	install -Dm755 gmail-cleaner $(HOME)/.local/bin/gmail-cleaner
	install -Dm644 assets/icon.svg $(SHARE)/icons/hicolor/scalable/apps/$(ID).svg
	install -d $(SHARE)/applications
	sed 's|@BIN@|$(HOME)/.local/bin/gmail-cleaner|' assets/$(ID).desktop > $(SHARE)/applications/$(ID).desktop
	-update-desktop-database $(SHARE)/applications
	-gtk-update-icon-cache -f -t $(SHARE)/icons/hicolor

.PHONY: build test install
