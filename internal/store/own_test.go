package store

import (
	"path/filepath"
	"testing"
	"time"
)

// The user's own sent mail and drafts are never matched, and "keep labelled" keeps mail with the user's labels.
func TestOwnMailAndLabelsKept(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old := time.Now().AddDate(-1, 0, 0)
	st.Upsert([]Message{
		{ID: "in", FromAddr: "friend@gmail.com", FromDomain: "gmail.com", Date: old, Labels: []string{"INBOX"}},
		{ID: "sent", FromAddr: "me@gmail.com", FromDomain: "gmail.com", Date: old, Labels: []string{"SENT"}},
		{ID: "draft", FromAddr: "me@gmail.com", FromDomain: "gmail.com", Date: old, Labels: []string{"DRAFT"}},
		{ID: "filed", FromAddr: "friend@gmail.com", FromDomain: "gmail.com", Date: old, Labels: []string{"INBOX", "Label_7"}},
	})
	ids, _, err := st.Match([]Rule{{Kind: "domain", Value: "gmail.com", KeepLabelled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "in" {
		t.Errorf("matched %v, want only [in]", ids)
	}
	senders, err := st.Senders(SenderQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range senders {
		if s.Key == "me@gmail.com" {
			t.Errorf("own address listed as a sender: %+v", s)
		}
	}
}
