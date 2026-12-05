package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/api/option"

	"github.com/pies/gmail-cleaner/internal/store"
)

// A sync that continues an interrupted one must survive rate limiting and
// notice a message that was starred in between.
func TestResumeThenTrash(t *testing.T) {
	var limited atomic.Bool
	var gets atomic.Int32
	var trashed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/")
		switch {
		case path == "profile":
			fmt.Fprint(w, `{"emailAddress":"a@b.c","messagesTotal":3,"historyId":"7"}`)
		case path == "history":
			fmt.Fprint(w, `{"historyId":"8","history":[{"messagesAdded":[{"message":{"id":"n1"}}]}]}`)
		case path == "messages" && r.FormValue("q") == "has:attachment":
			fmt.Fprint(w, `{"messages":[{"id":"n1"}]}`)
		case path == "messages" && r.FormValue("labelIds") == "STARRED":
			fmt.Fprint(w, `{"messages":[{"id":"old"}]}`)
		case path == "messages" && r.FormValue("labelIds") != "":
			fmt.Fprint(w, `{}`)
		case path == "messages" && r.FormValue("pageToken") == "":
			fmt.Fprint(w, `{"messages":[{"id":"old"},{"id":"n1"}],"nextPageToken":"p2"}`)
		case path == "messages":
			fmt.Fprint(w, `{"messages":[{"id":"n2"}]}`)
		case path == "messages/batchModify":
			var body struct{ Ids, AddLabelIds []string }
			json.NewDecoder(r.Body).Decode(&body)
			if len(body.AddLabelIds) == 1 && body.AddLabelIds[0] == "TRASH" {
				trashed = append(trashed, body.Ids...)
			}
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(path, "messages/"):
			if limited.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":{"code":403,"message":"Quota exceeded","errors":[{"reason":"rateLimitExceeded"}]}}`)
				return
			}
			gets.Add(1)
			fmt.Fprintf(w, `{"id":%q,"internalDate":"1000","sizeEstimate":10,"labelIds":["INBOX"],"payload":{"headers":[{"name":"From","value":"X <x@y.z>"}]}}`, strings.TrimPrefix(path, "messages/"))
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Upsert([]store.Message{{ID: "old", FromAddr: "x@y.z", Date: time.UnixMilli(1000), Labels: []string{"INBOX", "UNREAD"}, Unread: true}})

	ctx := context.Background()
	c, err := New(ctx, srv.Client(), st, option.WithEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	quiet := func(string, int, int) {}
	if err := c.Sync(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	if gets.Load() != 2 {
		t.Errorf("downloaded %d messages, want only the 2 missing ones", gets.Load())
	}
	if o, _ := st.Overview(); o.Messages != 3 || o.Unread != 0 {
		t.Errorf("overview = %+v", o)
	}
	ids, _, _ := st.Match([]store.Rule{{Kind: "sender", Value: "x@y.z", KeepStarred: true}})
	if len(ids) != 2 {
		t.Fatalf("rule matches %v, want n1 and n2 but not the starred one", ids)
	}
	// The second sync downloads n1 again, which must not lose its attachment.
	for range 2 {
		kept, _, _ := st.Match([]store.Rule{{Kind: "sender", Value: "x@y.z", KeepStarred: true, KeepAttachments: true}})
		if len(kept) != 1 || kept[0] != "n2" {
			t.Fatalf("rule matches %v, want only n2, which has no attachment", kept)
		}
		if err := c.Sync(ctx, quiet); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := c.Trash(ctx, ids, quiet); n != 2 || err != nil || len(trashed) != 2 {
		t.Fatalf("Trash = %d, %v, server got %v", n, err, trashed)
	}
	if o, _ := st.Overview(); o.Messages != 1 {
		t.Errorf("%d messages left, want 1", o.Messages)
	}
}

// Only new and restored messages may be downloaded after a big cleanup.
func TestIncremental(t *testing.T) {
	var got []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/")
		switch {
		case path == "history" && r.FormValue("pageToken") == "":
			fmt.Fprint(w, `{"historyId":"9","nextPageToken":"p2","history":[
				{"labelsAdded":[{"message":{"id":"trashed"},"labelIds":["TRASH"]},{"message":{"id":"back"},"labelIds":["TRASH"]},{"message":{"id":"starred"},"labelIds":["STARRED"]}]},
				{"labelsRemoved":[{"message":{"id":"trashed"},"labelIds":["INBOX"]},{"message":{"id":"read"},"labelIds":["UNREAD"]}]},
				{"messagesAdded":[{"message":{"id":"new"}},{"message":{"id":"newspam"}}]}]}`)
		case path == "history":
			fmt.Fprint(w, `{"historyId":"9","history":[
				{"labelsRemoved":[{"message":{"id":"back"},"labelIds":["TRASH"]}]},
				{"labelsAdded":[{"message":{"id":"newspam"},"labelIds":["SPAM"]},{"message":{"id":"unknown"},"labelIds":["STARRED"]}]},
				{"messagesDeleted":[{"message":{"id":"deleted"}}]}]}`)
		case path == "messages" && r.FormValue("q") == "has:attachment":
			fmt.Fprint(w, `{}`)
		case strings.HasPrefix(path, "messages/"):
			id := strings.TrimPrefix(path, "messages/")
			mu.Lock()
			got = append(got, id)
			mu.Unlock()
			fmt.Fprintf(w, `{"id":%q,"internalDate":"1000","labelIds":["INBOX"],"payload":{"headers":[{"name":"From","value":"x@y.z"}]}}`, id)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var msgs []store.Message
	for _, id := range []string{"trashed", "back", "starred", "read", "deleted", "same"} {
		msgs = append(msgs, store.Message{ID: id, FromAddr: "x@y.z", Labels: []string{"INBOX", "UNREAD", "CATEGORY_UPDATES"}, Unread: true})
	}
	st.Upsert(msgs)
	st.SetMeta("history_id", "5")
	ctx := context.Background()
	c, err := New(ctx, srv.Client(), st, option.WithEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(ctx, func(string, int, int) {}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"back", "new", "unknown"}; !slices.Equal(got, want) {
		t.Errorf("downloaded %v, want %v", got, want)
	}
	ids, _, _ := st.Match([]store.Rule{{Kind: "sender", Value: "x@y.z", KeepStarred: true}})
	slices.Sort(ids)
	if want := []string{"back", "new", "read", "same", "unknown"}; !slices.Equal(ids, want) {
		t.Errorf("rule matches %v, want %v", ids, want)
	}
	if o, _ := st.Overview(); o.Messages != 6 || o.Unread != 2 {
		t.Errorf("overview = %+v, want 6 messages, 2 unread", o)
	}
	if hid, _ := st.Meta("history_id"); hid != "9" {
		t.Errorf("history id = %s", hid)
	}
}
