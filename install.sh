#!/bin/sh
# Installs Gmail Cleaner from this folder for the current user: the app in ~/.local/bin, with an
# icon and a launcher in the app grid. What `make install` does, without building.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
id=com.ninozaur.gmail-cleaner
share=${XDG_DATA_HOME:-$HOME/.local/share}
bin=$HOME/.local/bin

install -Dm755 "$here/gmail-cleaner" "$bin/gmail-cleaner"
install -Dm644 "$here/assets/icon.svg" "$share/icons/hicolor/scalable/apps/$id.svg"
mkdir -p "$share/applications"
sed "s|@BIN@|$bin/gmail-cleaner|" "$here/assets/$id.desktop" > "$share/applications/$id.desktop"
update-desktop-database "$share/applications" 2>/dev/null || true
gtk-update-icon-cache -f -t "$share/icons/hicolor" 2>/dev/null || true
echo "Installed $bin/gmail-cleaner, with a launcher in the app grid."
