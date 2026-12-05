// Package mail syncs Gmail message headers into the store and moves
// messages to the Trash.
package mail

import (
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/pies/gmail-cleaner/internal/store"
)

const (
	user = "me"
	// Gmail allows 6,000 quota units per minute per user. Stay under it.
	// https://developers.google.com/workspace/gmail/api/reference/quota
	unitsPerSecond = 90
	burstUnits     = 50

	unitsProfile     = 1
	unitsHistory     = 2
	unitsList        = 5
	unitsGet         = 20
	unitsBatchModify = 50

	trashBatch  = 1000 // the most batchModify accepts
	workers     = 4
	flushEvery  = 50
	maxAttempts = 10
	maxBackoff  = 64 * time.Second
)

// Progress reports how far a long operation is. Total is 0 while unknown.
type Progress func(stage string, done, total int)

type Client struct {
	svc     *gmail.Service
	st      *store.Store
	limiter *rate.Limiter
}

func New(ctx context.Context, hc *http.Client, st *store.Store, opts ...option.ClientOption) (*Client, error) {
	svc, err := gmail.NewService(ctx, append(opts, option.WithHTTPClient(hc))...)
	if err != nil {
		return nil, err
	}
	return &Client{svc: svc, st: st, limiter: rate.NewLimiter(unitsPerSecond, burstUnits)}, nil
}

// Email returns the address of the logged-in account.
func (c *Client) Email(ctx context.Context) (string, error) {
	p, err := c.profile(ctx)
	if err != nil {
		return "", err
	}
	return p.EmailAddress, nil
}

func (c *Client) profile(ctx context.Context) (*gmail.Profile, error) {
	var p *gmail.Profile
	err := c.call(ctx, unitsProfile, func() (err error) {
		p, err = c.svc.Users.GetProfile(user).Context(ctx).Do()
		return err
	})
	return p, err
}

// list calls page with each page of message ids, optionally only those with
// a label or matching a Gmail search.
func (c *Client) list(ctx context.Context, label, search string, page func(ids []string)) error {
	req := c.svc.Users.Messages.List(user).MaxResults(500).Fields("messages/id", "nextPageToken")
	if label != "" {
		req.LabelIds(label)
	}
	if search != "" {
		req.Q(search)
	}
	for {
		var resp *gmail.ListMessagesResponse
		err := c.call(ctx, unitsList, func() (err error) {
			resp, err = req.Context(ctx).Do()
			return err
		})
		if err != nil {
			return err
		}
		ids := make([]string, len(resp.Messages))
		for i, m := range resp.Messages {
			ids[i] = m.Id
		}
		page(ids)
		if resp.NextPageToken == "" {
			return nil
		}
		req.PageToken(resp.NextPageToken)
	}
}

// Sync brings the store up to date. It uses Gmail's history when the store
// has a recent history id and does a full listing otherwise.
func (c *Client) Sync(ctx context.Context, progress Progress) error {
	hid, err := c.st.Meta("history_id")
	if err != nil {
		return err
	}
	if hid != "" {
		err := c.incremental(ctx, hid, progress)
		if !isNotFound(err) {
			return err
		}
		// History too old (Gmail keeps about a week): fall back to a full sync.
	}
	return c.full(ctx, progress)
}

func (c *Client) full(ctx context.Context, progress Progress) error {
	// Take the history id first, so changes made while we list are caught
	// by the next incremental sync.
	prof, err := c.profile(ctx)
	if err != nil {
		return err
	}

	have, err := c.st.AllIDs()
	if err != nil {
		return err
	}
	var missing []string
	seen := make(map[string]struct{}, len(have))
	listed := 0
	err = c.list(ctx, "", "", func(ids []string) {
		for _, id := range ids {
			seen[id] = struct{}{}
			if _, ok := have[id]; !ok {
				missing = append(missing, id)
			}
		}
		listed += len(ids)
		progress("Step 1 of 3, listing messages", listed, int(prof.MessagesTotal))
	})
	if err != nil {
		return err
	}

	var gone []string
	for id := range have {
		if _, ok := seen[id]; !ok {
			gone = append(gone, id)
		}
	}
	if err := c.st.Delete(gone); err != nil {
		return err
	}
	if err := c.fetch(ctx, "Step 2 of 3, downloading headers", missing, progress); err != nil {
		return err
	}
	// Messages saved by an earlier, interrupted or old sync may have been
	// starred or read since. No history covers that, so compare the labels.
	// Messages from the IMAP download also get their category here.
	if len(have) > 0 {
		labels := []string{
			"CATEGORY_PERSONAL", "CATEGORY_SOCIAL", "CATEGORY_PROMOTIONS", "CATEGORY_UPDATES", "CATEGORY_FORUMS",
			"STARRED", "IMPORTANT", "UNREAD",
		}
		for i, label := range labels {
			progress("Step 3 of 3, checking categories, stars and unread", i, len(labels))
			if err := c.refreshLabel(ctx, label, label, ""); err != nil {
				return err
			}
		}
	}
	progress("Step 3 of 3, checking attachments", 0, 0)
	return c.finish(ctx, prof.HistoryId)
}

// refreshLabel makes exactly the messages Gmail lists for label and search
// carry the label called name in the store.
func (c *Client) refreshLabel(ctx context.Context, name, label, search string) error {
	with := map[string]struct{}{}
	err := c.list(ctx, label, search, func(ids []string) {
		for _, id := range ids {
			with[id] = struct{}{}
		}
	})
	if err != nil {
		return err
	}
	return c.st.SetLabel(name, with)
}

func (c *Client) incremental(ctx context.Context, startHistoryID string, progress Progress) error {
	start, err := strconv.ParseUint(startHistoryID, 10, 64)
	if err != nil {
		return err
	}
	ch := changes{fetch: map[string]bool{}, gone: map[string]bool{}, labels: map[string]map[string]bool{}}
	var latest uint64
	progress("Checking for changes", 0, 0)
	req := c.svc.Users.History.List(user).StartHistoryId(start).MaxResults(500)
	for {
		var resp *gmail.ListHistoryResponse
		err := c.call(ctx, unitsHistory, func() (err error) {
			resp, err = req.Context(ctx).Do()
			return err
		})
		if err != nil {
			return err
		}
		latest = resp.HistoryId
		for _, h := range resp.History {
			ch.add(h)
		}
		if resp.NextPageToken == "" {
			break
		}
		req.PageToken(resp.NextPageToken)
	}
	if err := c.st.Delete(slices.Collect(maps.Keys(ch.gone))); err != nil {
		return err
	}
	for id := range ch.labels {
		if ch.gone[id] || ch.fetch[id] {
			delete(ch.labels, id)
		}
	}
	missing, err := c.st.ChangeLabels(ch.labels)
	if err != nil {
		return err
	}
	ids := slices.AppendSeq(missing, maps.Keys(ch.fetch))
	if err := c.fetch(ctx, "Downloading changes", ids, progress); err != nil {
		return err
	}
	progress("Checking attachments", 0, 0)
	return c.finish(ctx, latest)
}

// changes collects what Gmail's history says happened. Only new and restored
// messages have to be downloaded, which is slow. The rest is known from the
// history itself: moving 30,000 messages to the Trash costs no downloads.
type changes struct {
	fetch  map[string]bool
	gone   map[string]bool            // deleted, or in Trash or Spam
	labels map[string]map[string]bool // message -> label -> added or removed
}

// add applies the next history record. Records come oldest first.
func (ch *changes) add(h *gmail.History) {
	fetch := func(id string) {
		ch.fetch[id] = true
		delete(ch.gone, id)
	}
	gone := func(id string) {
		ch.gone[id] = true
		delete(ch.fetch, id)
	}
	label := func(id string, labels []string, added bool) {
		if ch.labels[id] == nil {
			ch.labels[id] = map[string]bool{}
		}
		for _, l := range labels {
			ch.labels[id][l] = added
		}
	}
	hidden := func(labels []string) bool {
		return slices.Contains(labels, "TRASH") || slices.Contains(labels, "SPAM")
	}
	for _, m := range h.MessagesAdded {
		fetch(m.Message.Id)
	}
	for _, m := range h.LabelsRemoved {
		if hidden(m.LabelIds) {
			fetch(m.Message.Id) // restored, so not in the store any more
		}
		label(m.Message.Id, m.LabelIds, false)
	}
	for _, m := range h.LabelsAdded {
		if hidden(m.LabelIds) {
			gone(m.Message.Id)
		}
		label(m.Message.Id, m.LabelIds, true)
	}
	for _, m := range h.MessagesDeleted {
		gone(m.Message.Id)
	}
}

// finish marks messages with attachments, which message headers don't show,
// and records that the store is up to date.
func (c *Client) finish(ctx context.Context, historyID uint64) error {
	if err := c.refreshLabel(ctx, store.LabelAttachment, "", "has:attachment"); err != nil {
		return err
	}
	if err := c.st.SetMeta("attachments_known", "1"); err != nil {
		return err
	}
	if err := c.st.SetMeta("history_id", strconv.FormatUint(historyID, 10)); err != nil {
		return err
	}
	return c.st.SetMeta("last_sync", time.Now().Format(time.RFC3339))
}

// fetch downloads headers for ids and stores them. Messages that are now
// in Trash or Spam, or no longer exist, are removed from the store.
func (c *Client) fetch(ctx context.Context, stage string, ids []string, progress Progress) error {
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan string)
	type res struct {
		msg  *store.Message
		gone string
		err  error
	}
	results := make(chan res, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for id := range jobs {
				m, err := c.get(ctx, id)
				switch {
				case isNotFound(err):
					results <- res{gone: id}
				case err != nil:
					results <- res{err: err}
				case m == nil:
					results <- res{gone: id}
				default:
					results <- res{msg: m}
				}
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, id := range ids {
			select {
			case jobs <- id:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(results) }()

	var batch []store.Message
	var gone []string
	var firstErr error
	done := 0
	flush := func() error {
		if err := c.st.Upsert(batch); err != nil {
			return err
		}
		if err := c.st.Delete(gone); err != nil {
			return err
		}
		batch, gone = batch[:0], gone[:0]
		return nil
	}
	for r := range results {
		switch {
		case r.err != nil:
			if firstErr == nil {
				firstErr = r.err
				cancel()
			}
			continue
		case r.msg != nil:
			batch = append(batch, *r.msg)
		default:
			gone = append(gone, r.gone)
		}
		done++
		if done%flushEvery == 0 {
			if err := flush(); err != nil && firstErr == nil {
				firstErr = err
				cancel()
			}
		}
		progress(stage, done, len(ids))
	}
	if err := flush(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// get fetches one message's headers. It returns nil for Trash and Spam.
func (c *Client) get(ctx context.Context, id string) (*store.Message, error) {
	var gm *gmail.Message
	err := c.call(ctx, unitsGet, func() error {
		var err error
		gm, err = c.svc.Users.Messages.Get(user, id).Format("metadata").
			MetadataHeaders("From", "Subject", "List-Unsubscribe").
			Fields("id", "threadId", "labelIds", "sizeEstimate", "internalDate", "payload/headers").
			Context(ctx).Do()
		return err
	})
	if err != nil {
		return nil, err
	}
	m := &store.Message{
		ID:       gm.Id,
		ThreadID: gm.ThreadId,
		Date:     time.UnixMilli(gm.InternalDate),
		Size:     gm.SizeEstimate,
		Labels:   gm.LabelIds,
	}
	for _, l := range gm.LabelIds {
		switch l {
		case "TRASH", "SPAM":
			return nil, nil
		case "UNREAD":
			m.Unread = true
		}
	}
	if gm.Payload != nil {
		for _, h := range gm.Payload.Headers {
			switch strings.ToLower(h.Name) {
			case "from":
				m.FromName, m.FromAddr = parseFrom(h.Value)
			case "subject":
				m.Subject = h.Value
			case "list-unsubscribe":
				m.ListUnsub = h.Value
			}
		}
	}
	if i := strings.LastIndexByte(m.FromAddr, '@'); i >= 0 {
		m.FromDomain = m.FromAddr[i+1:]
	}
	return m, nil
}

func parseFrom(v string) (name, addr string) {
	if a, err := addressParser.Parse(v); err == nil {
		return a.Name, strings.ToLower(a.Address)
	}
	// Broken headers: take what is inside <...> or the whole value.
	if i, j := strings.LastIndexByte(v, '<'), strings.LastIndexByte(v, '>'); i >= 0 && j > i {
		return strings.Trim(strings.TrimSpace(v[:i]), `"`), strings.ToLower(v[i+1 : j])
	}
	return "", strings.ToLower(strings.TrimSpace(v))
}

// Trash moves messages to Gmail's Trash (recoverable for 30 days) and
// removes them from the store. It returns how many were moved.
func (c *Client) Trash(ctx context.Context, ids []string, progress Progress) (int, error) {
	moved := 0
	for batch := range slices.Chunk(ids, trashBatch) {
		err := c.call(ctx, unitsBatchModify, func() error {
			return c.svc.Users.Messages.BatchModify(user, &gmail.BatchModifyMessagesRequest{
				Ids: batch, AddLabelIds: []string{"TRASH"},
			}).Context(ctx).Do()
		})
		if err != nil {
			return moved, err
		}
		moved += len(batch)
		if err := c.st.Delete(batch); err != nil {
			return moved, err
		}
		progress("Moving to Trash", moved, len(ids))
	}
	return moved, nil
}

// call runs fn when the quota allows its cost in units, and retries
// rate-limit and server errors with backoff.
func (c *Client) call(ctx context.Context, units int, fn func() error) error {
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		if err := c.limiter.WaitN(ctx, units); err != nil {
			return err
		}
		err := fn()
		if err == nil || attempt == maxAttempts || !retryable(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff + rand.N(time.Second)):
		}
		backoff = min(2*backoff, maxBackoff)
	}
}

func retryable(err error) bool {
	var ge *googleapi.Error
	if !errors.As(err, &ge) {
		return false
	}
	if ge.Code == 429 || ge.Code >= 500 {
		return true
	}
	if ge.Code == 403 {
		for _, e := range ge.Errors {
			if strings.Contains(e.Reason, "RateLimitExceeded") || strings.Contains(e.Reason, "rateLimitExceeded") {
				return true
			}
		}
	}
	return false
}

func isNotFound(err error) bool {
	var ge *googleapi.Error
	return errors.As(err, &ge) && ge.Code == http.StatusNotFound
}
