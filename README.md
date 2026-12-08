# Gmail Cleaner

A Linux desktop app (Go + Fyne) that shows what fills your Gmail and moves unwanted mail to the Trash in bulk.

![Senders: one sender selected, with the rule's settings and its messages](docs/senders.png)

- **Overview:** totals, unread share, inbox categories, messages per year and per month.
- **Senders:** every sender or domain with message count, size, unread share and last date. Filter by category or newsletters. Click, Ctrl-click or Shift-click to select one or more. Pick an age ("older than 6 months"), add to basket (or press Ctrl+B, or Enter in the list), open the sender in Gmail, or follow its unsubscribe link.
- **Categories:** the Gmail inbox categories. Click one to show its senders. Rules made here, or with a category filter in Senders, match only the mail in that category.
- **Largest:** the 1,000 biggest messages, selected the same way.
- **Examples:** selecting senders, domains, several large messages or a basket rule lists up to 200 of their messages with subject, date and size. Messages the settings would keep are gray.
- **Basket:** the rules you collected. Nothing changes in Gmail until you click *Move to Trash* and confirm. Messages stay in Gmail's Trash for 30 days. Sender and domain rules start at *older than 6 months* and keep starred and important messages, messages with attachments and messages with your own labels. Your own sent mail and drafts are never moved. A domain rule for a mail service many people use (gmail.com, outlook.com…) asks first. *Move to Trash* moves only the messages it showed you, after a fresh sync. Adding a sender again replaces its earlier rule.

Only headers are downloaded (From, Subject, List-Unsubscribe, date, size, labels). Message bodies are never read. Everything is stored locally in `~/.local/share/gmail-cleaner/mail.db`. The app can't delete mail permanently: it uses the `gmail.modify` scope, which allows only moving to the Trash.

## Install

Download `gmail-cleaner-linux-x86_64.tar.gz` (or `gmail-cleaner-linux-aarch64.tar.gz` for ARM) from
[Releases](https://github.com/pies/gmail-cleaner/releases/latest), unpack it, and run `./install.sh` in
the unpacked folder. The app goes to `~/.local/bin`, with a launcher in the app grid. It runs on Linux
with glibc 2.35 or later (Ubuntu 22.04, Debian 12, Fedora 36 and newer).

## One-time Google setup

1. In the [Google Cloud console](https://console.cloud.google.com/), create a project and enable the **Gmail API**.
2. *Google Auth Platform → Branding*: give the app a name and your e-mail. *Audience*: **External**, and add your Gmail address as a **test user**.
3. *Clients → Create client*: type **Desktop app**. Download the JSON to `~/.config/gmail-cleaner/credentials.json`.
4. Run the app and click **Sync**. The app shows a login link: copy it into the browser that has your Gmail account (it must be on this computer). The token is saved to `~/.config/gmail-cleaner/token.json`.

Google warns that the app is unverified. That is expected for your own app: continue anyway. While the app is in *Testing* status, the login expires after 7 days, and the next Sync asks you to log in again.

## Build

Or build it yourself. You need Go 1.27 or later ([go.dev/dl](https://go.dev/dl/)), a C compiler and the X11, Wayland and OpenGL headers Fyne uses:

```sh
sudo apt install gcc libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev   # Debian, Ubuntu
sudo dnf install gcc libXcursor-devel libXrandr-devel mesa-libGL-devel \
  libXi-devel libXinerama-devel libXxf86vm-devel libxkbcommon-devel wayland-devel   # Fedora
sudo pacman -S gcc libxcursor libxrandr libxinerama libxi mesa libxkbcommon wayland   # Arch
```

Then:

```sh
git clone https://github.com/pies/gmail-cleaner
cd gmail-cleaner
make install    # the app in ~/.local/bin, with an icon and a launcher; or: make build
```

## Sync

**Fast download** (shown until the first sync is complete) fetches all headers over IMAP, which has no per-message quota. Google only offers IMAP with full mailbox access, so it uses a separate login that is never saved. The mailbox is opened read-only.

The first sync lists every message and downloads headers at about 4.5 messages a second, the most Gmail's per-user quota allows: roughly 40 minutes per 10,000 messages. *Stop* ends it, and the next Sync continues; saved headers are not downloaded again. Later syncs use Gmail's history and download only new and restored messages. Other changes, such as mail moved to the Trash, need no download. If the history is too old (about a week), the app does a full listing again, but downloads only messages it doesn't have yet.

Headers don't show attachments, so each sync also asks Gmail for the messages that match `has:attachment`.

Before moving anything to the Trash, the app syncs again. That way a message you starred since the last sync is still protected.

## Development

`make test` runs the tests. Screenshots of every tab, from a made-up mailbox:

```
GMAIL_CLEANER_SHOTS=/some/dir go test ./internal/ui -run Screenshots
```

Add `GMAIL_CLEANER_DEMO_DB=/path/to/mail.db` to use another database instead.

## License

MIT, see [LICENSE](LICENSE).
