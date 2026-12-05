package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/mail"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-sasl"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/encoding/htmlindex"

	"github.com/pies/gmail-cleaner/internal/store"
)

const (
	imapAddr    = "imap.gmail.com:993"
	imapWorkers = 4 // Gmail allows 15 connections
	imapChunk   = 500
	imapIDChunk = 5000

	itemMsgID    imap.FetchItem = "X-GM-MSGID"
	itemThreadID imap.FetchItem = "X-GM-THRID"
	itemLabels   imap.FetchItem = "X-GM-LABELS"
	itemHeaders  imap.FetchItem = "BODY.PEEK[HEADER.FIELDS (FROM SUBJECT LIST-UNSUBSCRIBE)]"
)

// DownloadIMAP stores the headers of every message that is not in the store
// yet. Categories are not available over IMAP; run Sync afterwards.
func DownloadIMAP(ctx context.Context, st *store.Store, email, token string, progress Progress) error {
	dial := func() (*client.Client, error) { return client.DialTLS(imapAddr, nil) }
	return downloadIMAP(ctx, st, email, token, dial, progress)
}

func downloadIMAP(ctx context.Context, st *store.Store, email, token string, dial func() (*client.Client, error), progress Progress) error {
	have, err := st.AllIDs()
	if err != nil {
		return err
	}
	progress("Connecting to Gmail over IMAP", 0, 0)
	first, box, err := openAllMail(ctx, email, token, "", dial)
	if err != nil {
		return err
	}
	defer first.Terminate()

	crit := imap.NewSearchCriteria()
	crit.Uid = new(imap.SeqSet)
	crit.Uid.AddRange(1, 0) // 1:*
	uids, err := first.UidSearch(crit)
	if err != nil {
		return ctxErr(ctx, err)
	}
	var missing []uint32
	checked := 0
	for chunk := range slices.Chunk(uids, imapIDChunk) {
		err := fetchUIDs(first, chunk, []imap.FetchItem{imap.FetchUid, itemMsgID}, func(m *imap.Message) error {
			id, err := gmailID(m, itemMsgID)
			if _, ok := have[id]; !ok {
				missing = append(missing, m.Uid)
			}
			return err
		})
		if err != nil {
			return ctxErr(ctx, err)
		}
		checked += len(chunk)
		progress("Fast download, listing messages", checked, len(uids))
	}
	slices.Sort(missing)
	slices.Reverse(missing) // newest first

	g, gctx := errgroup.WithContext(ctx)
	chunks := make(chan []uint32)
	g.Go(func() error {
		defer close(chunks)
		for chunk := range slices.Chunk(missing, imapChunk) {
			select {
			case chunks <- chunk:
			case <-gctx.Done():
				return gctx.Err()
			}
		}
		return nil
	})
	var mu sync.Mutex
	done := 0
	for i := range min(imapWorkers, (len(missing)+imapChunk-1)/imapChunk) {
		g.Go(func() error {
			c := first
			if i > 0 {
				var err error
				if c, _, err = openAllMail(gctx, email, token, box, dial); err != nil {
					return err
				}
				defer c.Terminate()
			} else {
				defer context.AfterFunc(gctx, func() { c.Terminate() })()
			}
			items := []imap.FetchItem{imap.FetchUid, itemMsgID, itemThreadID, itemLabels, imap.FetchFlags,
				imap.FetchInternalDate, imap.FetchRFC822Size, itemHeaders}
			for chunk := range chunks {
				batch := make([]store.Message, 0, len(chunk))
				err := fetchUIDs(c, chunk, items, func(m *imap.Message) error {
					sm, err := fromIMAP(m)
					if err == nil {
						batch = append(batch, sm)
					}
					return err
				})
				if err != nil {
					return ctxErr(gctx, err)
				}
				if err := st.Upsert(batch); err != nil {
					return err
				}
				mu.Lock()
				done += len(chunk)
				progress("Fast download, headers", done, len(missing))
				mu.Unlock()
			}
			return nil
		})
	}
	return ctxErr(ctx, g.Wait())
}

// ctxErr prefers the cancellation over the "connection closed" it causes.
func ctxErr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// openAllMail logs in and opens All Mail read-only. The folder's name
// depends on the account's language, so it is looked up when box is "".
func openAllMail(ctx context.Context, email, token, box string, dial func() (*client.Client, error)) (_ *client.Client, _ string, err error) {
	c, err := dial()
	if err != nil {
		return nil, "", err
	}
	c.ErrorLog = discardLog{}
	context.AfterFunc(ctx, func() { c.Terminate() })
	defer func() {
		if err != nil {
			c.Terminate()
		}
	}()
	host, portText, _ := net.SplitHostPort(imapAddr)
	port, _ := strconv.Atoi(portText)
	err = c.Authenticate(sasl.NewOAuthBearerClient(&sasl.OAuthBearerOptions{Username: email, Token: token, Host: host, Port: port}))
	if err != nil {
		return nil, "", fmt.Errorf("IMAP login as %s: %w", email, err)
	}
	if box == "" {
		boxes := make(chan *imap.MailboxInfo, 50)
		listed := make(chan error, 1)
		go func() { listed <- c.List("", "*", boxes) }()
		for b := range boxes {
			if slices.ContainsFunc(b.Attributes, func(a string) bool { return strings.EqualFold(a, `\All`) }) {
				box = b.Name
			}
		}
		if err := <-listed; err != nil {
			return nil, "", err
		}
		if box == "" {
			return nil, "", errors.New(`Gmail doesn't show "All Mail" over IMAP: turn on "Show in IMAP" for it in Gmail's settings, under Labels`)
		}
	}
	if _, err := c.Select(box, true); err != nil {
		return nil, "", err
	}
	return c, box, nil
}

type discardLog struct{}

func (discardLog) Printf(string, ...any) {}
func (discardLog) Println(...any)        {}

func fetchUIDs(c *client.Client, uids []uint32, items []imap.FetchItem, each func(*imap.Message) error) error {
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	msgs := make(chan *imap.Message, 100)
	done := make(chan error, 1)
	go func() { done <- c.UidFetch(set, items, msgs) }()
	var firstErr error
	for m := range msgs {
		// Flag updates from other devices arrive as messages without an id.
		if m.Items[itemMsgID] == nil {
			continue
		}
		if err := each(m); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := <-done; err != nil {
		return err
	}
	return firstErr
}

// gmailID turns IMAP's decimal id into the hexadecimal id the API uses.
func gmailID(m *imap.Message, item imap.FetchItem) (string, error) {
	n, err := strconv.ParseUint(fmt.Sprint(m.Items[item]), 10, 64)
	if err != nil {
		return "", fmt.Errorf("bad %s: %w", item, err)
	}
	return strconv.FormatUint(n, 16), nil
}

var imapLabels = map[string]string{
	`\inbox`: "INBOX", `\starred`: "STARRED", `\important`: "IMPORTANT", `\sent`: "SENT", `\draft`: "DRAFT", `\drafts`: "DRAFT",
}

func fromIMAP(m *imap.Message) (store.Message, error) {
	id, err := gmailID(m, itemMsgID)
	if err != nil {
		return store.Message{}, err
	}
	thread, err := gmailID(m, itemThreadID)
	if err != nil {
		return store.Message{}, err
	}
	sm := store.Message{ID: id, ThreadID: thread, Date: m.InternalDate, Size: int64(m.Size)}
	labels, _ := m.Items[itemLabels].([]any)
	for _, l := range labels {
		if name := imapLabels[strings.ToLower(fmt.Sprint(l))]; name != "" {
			sm.Labels = append(sm.Labels, name)
		}
	}
	if slices.Contains(m.Flags, imap.FlaggedFlag) && !slices.Contains(sm.Labels, "STARRED") {
		sm.Labels = append(sm.Labels, "STARRED")
	}
	if !slices.Contains(m.Flags, imap.SeenFlag) {
		sm.Unread = true
		sm.Labels = append(sm.Labels, "UNREAD")
	}
	for _, body := range m.Body {
		raw, err := io.ReadAll(body)
		if err != nil {
			return store.Message{}, err
		}
		// A broken header line must not stop the download; keep what parsed.
		h, _ := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
		sm.FromName, sm.FromAddr = parseFrom(h.Get("From"))
		sm.Subject = decodeHeader(h.Get("Subject"))
		sm.ListUnsub = h.Get("List-Unsubscribe")
	}
	sm.FromName = strings.ToValidUTF8(sm.FromName, "�")
	sm.FromAddr = strings.ToValidUTF8(sm.FromAddr, "�")
	if i := strings.LastIndexByte(sm.FromAddr, '@'); i >= 0 {
		sm.FromDomain = sm.FromAddr[i+1:]
	}
	return sm, nil
}

// IMAP headers are still encoded, often in older charsets like ISO-8859-2.
var wordDecoder = &mime.WordDecoder{CharsetReader: func(charset string, r io.Reader) (io.Reader, error) {
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return nil, err
	}
	return enc.NewDecoder().Reader(r), nil
}}

var addressParser = &mail.AddressParser{WordDecoder: wordDecoder}

func decodeHeader(v string) string {
	if d, err := wordDecoder.DecodeHeader(v); err == nil {
		v = d
	}
	return strings.ToValidUTF8(v, "�")
}
