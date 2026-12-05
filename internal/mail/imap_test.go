package mail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"

	"github.com/pies/gmail-cleaner/internal/store"
)

const baseID = 1278455344230334865 // a realistic X-GM-MSGID, above 2^53

func apiID(uid int) string { return strconv.FormatUint(baseID+uint64(uid), 16) }

// fakeGmail speaks just enough IMAP for the download. Any command that is
// not read-only fails the test.
type fakeGmail struct {
	t        *testing.T
	n        int // messages have UIDs 1..n
	refuse   bool
	noAll    bool
	dropAt   int32 // close the connection at this header fetch
	hang     bool  // never answer header fetches
	headers  func(uid int) string
	conns    atomic.Int32
	fetches  atomic.Int32
	fetched  atomic.Int32
	hangSeen chan struct{}
}

func (f *fakeGmail) dial() (*client.Client, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	go func() {
		if conn, err := ln.Accept(); err == nil {
			f.serve(conn)
		}
	}()
	f.conns.Add(1)
	return client.Dial(ln.Addr().String())
}

func (f *fakeGmail) serve(conn net.Conn) {
	defer conn.Close()
	w := bufio.NewWriter(conn)
	send := func(s string, a ...any) { fmt.Fprintf(w, s+"\r\n", a...) }
	send("* OK Gimap ready")
	w.Flush()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		tag, cmd, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch {
		case cmd == "CAPABILITY":
			send("* CAPABILITY IMAP4rev1 SASL-IR AUTH=OAUTHBEARER X-GM-EXT-1")
		case strings.HasPrefix(cmd, "AUTHENTICATE OAUTHBEARER"):
			if f.refuse {
				send("+ eyJzdGF0dXMiOiI0MDAiLCJzY2hlbWVzIjoiQmVhcmVyIn0=")
				w.Flush()
				r.ReadString('\n')
				send("%s NO [AUTHENTICATIONFAILED] Invalid credentials", tag)
				w.Flush()
				continue
			}
		case strings.HasPrefix(cmd, "LIST"):
			send(`* LIST (\HasNoChildren) "/" "INBOX"`)
			if !f.noAll {
				send(`* LIST (\All \HasNoChildren) "/" "[Gmail]/Wszystkie"`)
			}
		case cmd == `EXAMINE "[Gmail]/Wszystkie"`:
			send("* %d EXISTS", f.n)
		case strings.HasPrefix(cmd, "UID SEARCH"):
			fmt.Fprint(w, "* SEARCH")
			for i := 1; i <= f.n; i++ {
				fmt.Fprintf(w, " %d", i)
			}
			send("")
		case strings.HasPrefix(cmd, "UID FETCH"):
			full := strings.Contains(cmd, "HEADER")
			if strings.Contains(cmd, "BODY[") {
				f.t.Errorf("BODY without PEEK marks mail as read: %s", cmd)
			}
			if full {
				if f.fetches.Add(1) == f.dropAt {
					return
				}
				if f.hang {
					close(f.hangSeen)
					r.ReadString('\n') // until the client hangs up
					return
				}
			}
			set, err := imap.ParseSeqSet(strings.Fields(cmd)[2])
			if err != nil {
				f.t.Error(err)
				return
			}
			send("* 1 FETCH (FLAGS (\\Seen))") // change made on another device
			for uid := 1; uid <= f.n; uid++ {
				if !set.Contains(uint32(uid)) {
					continue
				}
				if !full {
					send("* %d FETCH (X-GM-MSGID %d UID %d)", uid, baseID+uint64(uid), uid)
					continue
				}
				f.fetched.Add(1)
				h := f.headers(uid)
				send("* %d FETCH (X-GM-THRID 4096 X-GM-MSGID %d X-GM-LABELS (\"\\\\Inbox\" \"\\\\Starred\" \"My label\" Plain) UID %d RFC822.SIZE 12345 INTERNALDATE \"02-Dec-2026 10:00:00 +0000\" FLAGS (\\Flagged) BODY[HEADER.FIELDS (FROM SUBJECT LIST-UNSUBSCRIBE)] {%d}\r\n%s)",
					uid, baseID+uint64(uid), uid, len(h), h)
			}
		default:
			f.t.Errorf("command not allowed: %q", cmd)
			send("%s BAD", tag)
			w.Flush()
			continue
		}
		send("%s OK done", tag)
		w.Flush()
	}
}

func setup(t *testing.T, n int) (*fakeGmail, *store.Store, func(context.Context) error) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fakeGmail{t: t, n: n, hangSeen: make(chan struct{}), headers: func(int) string {
		return "From: X <x@y.z>\r\nSubject: hi\r\n\r\n"
	}}
	return f, st, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return downloadIMAP(ctx, st, "me@x.y", "tok", f.dial, func(string, int, int) {})
	}
}

func count(t *testing.T, st *store.Store) int {
	t.Helper()
	ids, err := st.AllIDs()
	if err != nil {
		t.Fatal(err)
	}
	return len(ids)
}

func TestIMAPParsing(t *testing.T) {
	f, st, run := setup(t, 4)
	st.Upsert([]store.Message{{ID: apiID(1), Subject: "kept", Date: time.Now()}}) // from the API
	f.headers = func(uid int) string {
		switch uid {
		case 2:
			return "From: =?ISO-8859-2?Q?Pawe=B3?= <Pawel@Sklep.pl>\r\nSubject: =?UTF-8?B?xbvDs8WCdHk=?=\r\nList-Unsubscribe: <mailto:a@b.c>,\r\n <https://b.c/u>\r\n\r\n"
		case 3:
			return "\r\n" // no headers at all
		default:
			return "From: \xb3\xff bad <bad@x.y>\r\nSubject: =?nonsense?Q?abc?= \xff\r\nbroken line\r\n\r\n"
		}
	}
	if err := run(context.Background()); err != nil {
		t.Fatal(err)
	}
	msgs, err := st.Largest(10)
	if err != nil || len(msgs) != 4 || f.fetched.Load() != 3 {
		t.Fatalf("%d messages, %d fetched, %v", len(msgs), f.fetched.Load(), err)
	}
	byID := map[string]store.Message{}
	for _, m := range msgs {
		byID[m.ID] = m
	}
	if byID[apiID(1)].Subject != "kept" {
		t.Error("a message that was already saved was changed")
	}
	m := byID[apiID(2)]
	if m.ThreadID != "1000" || m.FromName != "Paweł" || m.FromAddr != "pawel@sklep.pl" || m.FromDomain != "sklep.pl" ||
		m.Subject != "Żółty" || m.Size != 12345 || !m.Unread || !strings.Contains(m.ListUnsub, "<https://b.c/u>") ||
		!m.Date.Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("message = %+v", m)
	}
	if got := strings.Join(m.Labels, ","); got != "INBOX,STARRED,UNREAD" {
		t.Errorf("labels = %s", got)
	}
	if got := byID[apiID(4)].FromAddr; got != "bad@x.y" {
		t.Errorf("sender of the broken message = %q", got)
	}
}

func TestIMAPManyMessagesOnSeveralConnections(t *testing.T) {
	f, st, run := setup(t, 6200)
	if err := run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st); n != 6200 || f.fetched.Load() != 6200 || f.conns.Load() != imapWorkers {
		t.Errorf("saved %d, fetched %d, connections %d", n, f.fetched.Load(), f.conns.Load())
	}
}

func TestIMAPDroppedConnectionThenResume(t *testing.T) {
	f, st, run := setup(t, 3000)
	f.dropAt = 5
	if err := run(context.Background()); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want a connection error", err)
	}
	saved := count(t, st)
	f.fetched.Store(0)
	if err := run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st); n != 3000 || int(f.fetched.Load()) != 3000-saved {
		t.Errorf("saved %d; had %d, then fetched %d", n, saved, f.fetched.Load())
	}
}

func TestIMAPCancel(t *testing.T) {
	f, _, run := setup(t, 10)
	f.hang = true
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-f.hangSeen; cancel() }()
	if err := run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestIMAPLoginRefused(t *testing.T) {
	f, _, run := setup(t, 10)
	f.refuse = true
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "IMAP login") {
		t.Errorf("err = %v", err)
	}
}

func TestIMAPAllMailHidden(t *testing.T) {
	f, _, run := setup(t, 10)
	f.noAll = true
	if err := run(context.Background()); err == nil || !strings.Contains(err.Error(), "Show in IMAP") {
		t.Errorf("err = %v", err)
	}
}
