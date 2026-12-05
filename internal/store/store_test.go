package store

import (
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now()
	msgs := []Message{
		{ID: "a1", FromAddr: "news@shop.com", FromDomain: "shop.com", Date: now.AddDate(0, -13, 0), Size: 100, Labels: []string{"CATEGORY_PROMOTIONS", "UNREAD"}, Unread: true, ListUnsub: "<mailto:u@shop.com>, <https://shop.com/u>"},
		{ID: "a2", FromAddr: "news@shop.com", FromDomain: "shop.com", Date: now.AddDate(0, -2, 0), Size: 200, Labels: []string{"CATEGORY_PROMOTIONS", LabelAttachment}, ListUnsub: "<https://shop.com/u>"},
		{ID: "a3", FromAddr: "news@shop.com", FromDomain: "shop.com", Date: now.AddDate(0, -20, 0), Size: 300, Labels: []string{"CATEGORY_PROMOTIONS", "STARRED"}},
		{ID: "b1", FromAddr: "orders@shop.com", FromDomain: "shop.com", Date: now.AddDate(0, -1, 0), Size: 5000, Labels: []string{"INBOX"}},
		{ID: "c1", FromAddr: "friend@mail.org", FromDomain: "mail.org", Date: now, Size: 50, Labels: []string{"INBOX", "UNREAD"}, Unread: true},
	}
	if err := s.Upsert(msgs); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOverview(t *testing.T) {
	s := testStore(t)
	o, err := s.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if o.Messages != 5 || o.Bytes != 5650 || o.Unread != 2 || o.Senders != 3 {
		t.Fatalf("overview = %+v", o)
	}
	months, err := s.PerMonth(24)
	if err != nil {
		t.Fatal(err)
	}
	if len(months) != 24 {
		t.Fatalf("PerMonth gave %d buckets", len(months))
	}
	total := 0
	for _, m := range months {
		total += m.Count
	}
	if total != 5 {
		t.Fatalf("PerMonth counted %d messages, want 5", total)
	}
}

func TestSenders(t *testing.T) {
	s := testStore(t)
	rows, err := s.Senders(SenderQuery{Sort: "count"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Key != "news@shop.com" || rows[0].Count != 3 || rows[0].Unread != 1 {
		t.Fatalf("senders = %+v", rows)
	}
	rows, _ = s.Senders(SenderQuery{ByDomain: true, Sort: "size"})
	if len(rows) != 2 || rows[0].Key != "shop.com" || rows[0].Bytes != 5600 {
		t.Fatalf("domains = %+v", rows)
	}
	rows, _ = s.Senders(SenderQuery{OnlyNewsletters: true})
	if len(rows) != 1 || rows[0].Key != "news@shop.com" {
		t.Fatalf("newsletters = %+v", rows)
	}
	rows, _ = s.Senders(SenderQuery{Category: "promotions"})
	if len(rows) != 1 {
		t.Fatalf("promotions = %+v", rows)
	}
}

func TestCategories(t *testing.T) {
	rows, err := testStore(t).Categories()
	if err != nil || len(rows) != 2 || rows[0].Key != "promotions" || rows[0].Count != 3 || rows[0].Unread != 1 || rows[1].Key != "other" {
		t.Fatalf("categories = %+v, %v", rows, err)
	}
}

func TestWithMatches(t *testing.T) {
	s := testStore(t)
	got, err := s.WithMatches(Rule{Kind: "sender", OlderThanMonths: 12, KeepStarred: true})
	if err != nil || len(got) != 2 || !got[SenderKey{"news@shop.com", ""}] || !got[SenderKey{"news@shop.com", "promotions"}] {
		t.Errorf("senders = %v, %v", got, err)
	}
	got, err = s.WithMatches(Rule{Kind: "domain"})
	if err != nil || len(got) != 5 || !got[SenderKey{"shop.com", "other"}] {
		t.Errorf("domains = %v, %v", got, err)
	}
}

func TestPreview(t *testing.T) {
	s := testStore(t)
	check := func(limit int, want string, rules ...Rule) {
		t.Helper()
		rows, err := s.Preview(rules, limit)
		got := ""
		for _, m := range rows {
			got += m.ID
			if !m.Matched {
				got += "-"
			}
			got += " "
		}
		if err != nil || got != want {
			t.Errorf("%v: got %q (%v), want %q", rules, got, err, want)
		}
	}
	news := Rule{Kind: "sender", Value: "news@shop.com"}
	check(9, "a2 a1 a3 ", news)
	news.KeepStarred, news.OlderThanMonths = true, 12
	check(9, "a1 a2- a3- ", news)
	check(9, "c1 b1 a1 a2- a3- ", news, Rule{Kind: "message", Value: "b1"}, Rule{Kind: "sender", Value: "friend@mail.org"})
	check(2, "c1 a1 ", news, Rule{Kind: "sender", Value: "friend@mail.org"})
	check(9, "b1 ", Rule{Kind: "domain", Value: "shop.com", Category: "other"})
	check(9, "")
}

func TestRules(t *testing.T) {
	s := testStore(t)
	cases := []struct {
		rule Rule
		want int
	}{
		{Rule{Kind: "sender", Value: "news@shop.com"}, 3},
		{Rule{Kind: "sender", Value: "news@shop.com", KeepStarred: true}, 2},
		{Rule{Kind: "sender", Value: "news@shop.com", OlderThanMonths: 12}, 2},
		{Rule{Kind: "sender", Value: "news@shop.com", OlderThanMonths: 12, KeepStarred: true}, 1},
		{Rule{Kind: "sender", Value: "news@shop.com", KeepAttachments: true}, 2},
		{Rule{Kind: "sender", Value: "news@shop.com", KeepStarred: true, KeepAttachments: true}, 1},
		{Rule{Kind: "domain", Value: "shop.com"}, 4},
		{Rule{Kind: "domain", Value: "shop.com", Category: "promotions"}, 3},
		{Rule{Kind: "domain", Value: "shop.com", Category: "other"}, 1},
		{Rule{Kind: "message", Value: "c1"}, 1},
	}
	for _, c := range cases {
		n, _, err := s.RuleCount(c.rule)
		if err != nil || n != c.want {
			t.Errorf("%s: got %d (%v), want %d", c.rule, n, err, c.want)
		}
	}
	// Overlapping rules count each message once.
	ids, bytes, err := s.Match([]Rule{{Kind: "domain", Value: "shop.com"}, {Kind: "message", Value: "b1"}})
	if err != nil || len(ids) != 4 || bytes != 5600 {
		t.Fatalf("Match = %v, %d, %v", ids, bytes, err)
	}
	// Selecting many rows makes many rules.
	many := []Rule{{Kind: "message", Value: "b1"}}
	for range 5000 {
		many = append(many, Rule{Kind: "message", Value: "c1"})
	}
	if ids, _, err := s.Match(many); err != nil || len(ids) != 2 {
		t.Fatalf("Match with many rules = %v, %v", ids, err)
	}
	if err := s.Delete([]string{"a1", "a2"}); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := s.RuleCount(Rule{Kind: "sender", Value: "news@shop.com"}); n != 1 {
		t.Fatalf("after delete: %d", n)
	}
}

func TestSetLabel(t *testing.T) {
	s := testStore(t)
	// c1 gains the category; a1 and a2 lose it, and so does the starred a3.
	if err := s.SetLabel("CATEGORY_PROMOTIONS", map[string]struct{}{"c1": {}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Senders(SenderQuery{Category: "promotions"})
	if err != nil || len(rows) != 1 || rows[0].Key != "friend@mail.org" || rows[0].Unread != 1 {
		t.Fatalf("promotions = %+v, %v", rows, err)
	}
	if err := s.SetLabel("UNREAD", map[string]struct{}{"a2": {}}); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.Overview(); o.Unread != 1 {
		t.Errorf("unread = %d, want 1", o.Unread)
	}
	if n, _, _ := s.RuleCount(Rule{Kind: "sender", Value: "news@shop.com", KeepStarred: true}); n != 2 {
		t.Errorf("the star on a3 was lost: rule matches %d, want 2", n)
	}
}
