package store

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Overview struct {
	Messages int
	Bytes    int64
	Unread   int
	Senders  int
	Oldest   time.Time
	Newest   time.Time
}

func (s *Store) Overview() (Overview, error) {
	var o Overview
	var oldest, newest int64
	err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(size),0), COALESCE(SUM(unread),0),
		COUNT(DISTINCT from_addr), COALESCE(MIN(date),0), COALESCE(MAX(date),0) FROM messages`).
		Scan(&o.Messages, &o.Bytes, &o.Unread, &o.Senders, &oldest, &newest)
	o.Oldest, o.Newest = time.UnixMilli(oldest), time.UnixMilli(newest)
	return o, err
}

// Bucket is one bar in a chart.
type Bucket struct {
	Label string
	Count int
	Bytes int64
}

// PerYear returns message counts per calendar year, oldest first.
func (s *Store) PerYear() ([]Bucket, error) {
	return s.buckets(`SELECT strftime('%Y', date/1000, 'unixepoch', 'localtime') AS k, COUNT(*), SUM(size)
		FROM messages GROUP BY k ORDER BY k`)
}

// PerMonth returns message counts per month for the last n months, oldest first.
func (s *Store) PerMonth(n int) ([]Bucket, error) {
	since := time.Now().AddDate(0, -n+1, 0)
	since = time.Date(since.Year(), since.Month(), 1, 0, 0, 0, 0, time.Local)
	got, err := s.buckets(`SELECT strftime('%Y-%m', date/1000, 'unixepoch', 'localtime') AS k, COUNT(*), SUM(size)
		FROM messages WHERE date >= ? GROUP BY k ORDER BY k`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	// Fill months with no mail so the chart has no gaps.
	byKey := map[string]Bucket{}
	for _, b := range got {
		byKey[b.Label] = b
	}
	out := make([]Bucket, 0, n)
	for m := since; len(out) < n; m = m.AddDate(0, 1, 0) {
		k := m.Format("2006-01")
		b := byKey[k]
		b.Label = k
		out = append(out, b)
	}
	return out, nil
}

// PerCategory returns counts per Gmail inbox category, biggest first.
func (s *Store) PerCategory() ([]Bucket, error) {
	return s.buckets(`SELECT category, COUNT(*) AS c, SUM(size) FROM messages GROUP BY category ORDER BY c DESC`)
}

func (s *Store) buckets(q string, args ...any) ([]Bucket, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bucket
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.Label, &b.Count, &b.Bytes); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SenderStats is one row of the senders table.
type SenderStats struct {
	Key       string // address or domain
	Category  string // the category these numbers are for, "" = all
	Name      string // a display name seen for this sender
	Count     int
	Bytes     int64
	Unread    int
	Newest    time.Time
	ListUnsub string // a List-Unsubscribe header seen for this sender
}

type SenderQuery struct {
	ByDomain        bool
	Search          string // substring of address, domain or name
	Category        string // "" = all
	OnlyNewsletters bool   // only senders with List-Unsubscribe
	Sort            string // "count", "size", "unread", "newest", "oldest"
	Limit           int
}

func (s *Store) Senders(q SenderQuery) ([]SenderStats, error) {
	key := "from_addr"
	if q.ByDomain {
		key = "from_domain"
	}
	where := []string{notOwn}
	var args []any
	if q.Search != "" {
		where = append(where, "(from_addr LIKE ? OR from_name LIKE ?)")
		p := "%" + q.Search + "%"
		args = append(args, p, p)
	}
	if q.Category != "" {
		where = append(where, "category = ?")
		args = append(args, q.Category)
	}
	having := ""
	if q.OnlyNewsletters {
		having = "HAVING MAX(list_unsub) != ''"
	}
	order := map[string]string{
		"count":  "c DESC",
		"size":   "b DESC",
		"unread": "u DESC",
		"newest": "n DESC",
		"oldest": "n ASC",
	}[q.Sort]
	if order == "" {
		order = "c DESC"
	}
	if q.Limit <= 0 {
		q.Limit = 5000
	}
	w := "WHERE " + strings.Join(where, " AND ")
	query := fmt.Sprintf(`SELECT %s AS k, MAX(from_name), COUNT(*) AS c, SUM(size) AS b, SUM(unread) AS u,
		MAX(date) AS n, MAX(list_unsub) FROM messages %s GROUP BY k %s ORDER BY %s LIMIT %d`,
		key, w, having, order, q.Limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SenderStats
	for rows.Next() {
		st := SenderStats{Category: q.Category}
		var newest int64
		if err := rows.Scan(&st.Key, &st.Name, &st.Count, &st.Bytes, &st.Unread, &newest, &st.ListUnsub); err != nil {
			return nil, err
		}
		st.Newest = time.UnixMilli(newest)
		out = append(out, st)
	}
	return out, rows.Err()
}

// Categories returns the numbers for each inbox category, biggest first.
// Key and Category are both the category.
func (s *Store) Categories() ([]SenderStats, error) {
	rows, err := s.db.Query(`SELECT category, COUNT(*) AS c, SUM(size), SUM(unread), MAX(date)
		FROM messages GROUP BY category ORDER BY c DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SenderStats
	for rows.Next() {
		var st SenderStats
		var newest int64
		if err := rows.Scan(&st.Key, &st.Count, &st.Bytes, &st.Unread, &newest); err != nil {
			return nil, err
		}
		st.Category = st.Key
		st.Newest = time.UnixMilli(newest)
		out = append(out, st)
	}
	return out, rows.Err()
}

// Largest returns the biggest messages.
func (s *Store) Largest(limit int) ([]Message, error) {
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM messages ORDER BY size DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

const messageCols = `id, thread_id, from_addr, from_name, from_domain, subject, date, size, labels, unread, list_unsub`

// scanMessage reads messageCols, and then more.
func scanMessage(rows *sql.Rows, more ...any) (Message, error) {
	var m Message
	var date int64
	var labels string
	err := rows.Scan(append([]any{&m.ID, &m.ThreadID, &m.FromAddr, &m.FromName, &m.FromDomain, &m.Subject,
		&date, &m.Size, &labels, &m.Unread, &m.ListUnsub}, more...)...)
	m.Date = time.UnixMilli(date)
	m.Labels = strings.Split(strings.Trim(labels, ","), ",")
	return m, err
}

// PreviewMessage is a message of a rule's sender, domain or category.
type PreviewMessage struct {
	Message
	Matched bool // false if the rule's age and keep settings leave it out
}

// Preview returns up to limit messages the rules are about: first the
// matched ones, then those the settings leave out, each newest first.
func (s *Store) Preview(rules []Rule, limit int) ([]PreviewMessage, error) {
	var out []PreviewMessage
	for _, r := range rules {
		got, err := s.previewRule(r, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	slices.SortStableFunc(out, func(a, b PreviewMessage) int {
		if a.Matched != b.Matched {
			if a.Matched {
				return -1
			}
			return 1
		}
		return b.Date.Compare(a.Date)
	})
	return out[:min(limit, len(out))], nil
}

func (s *Store) previewRule(r Rule, limit int) ([]PreviewMessage, error) {
	who, whoArgs := r.who()
	settings, args := r.settings()
	matched := strings.Join(append(settings, "1"), " AND ")
	args = append(append(args, whoArgs...), limit)
	rows, err := s.db.Query(`SELECT `+messageCols+`, (`+matched+`) AS matched FROM messages
		WHERE `+strings.Join(who, " AND ")+` ORDER BY matched DESC, date DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PreviewMessage
	for rows.Next() {
		var p PreviewMessage
		if p.Message, err = scanMessage(rows, &p.Matched); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Rule selects messages for the cleanup basket.
type Rule struct {
	Kind            string // "sender", "domain" or "message"
	Value           string // address, domain or message id
	Category        string // only this inbox category, "" = all
	OlderThanMonths int    // 0 = any age
	KeepStarred     bool   // skip starred and important messages
	KeepAttachments bool   // skip messages with attachments
	KeepLabelled    bool   // skip messages with any of the user's own labels
}

func (r Rule) String() string {
	var b strings.Builder
	switch r.Kind {
	case "message":
		b.WriteString("message " + r.Value)
	default:
		b.WriteString("all from " + r.Value)
	}
	if r.Category != "" {
		b.WriteString(", only in " + r.Category)
	}
	if r.OlderThanMonths > 0 {
		fmt.Fprintf(&b, ", older than %d months", r.OlderThanMonths)
	}
	if r.KeepStarred {
		b.WriteString(", keep starred/important")
	}
	if r.KeepAttachments {
		b.WriteString(", keep with attachments")
	}
	if r.KeepLabelled {
		b.WriteString(", keep labelled")
	}
	return b.String()
}

func (r Rule) where() (string, []any) {
	conds, args := r.who()
	c, a := r.settings()
	return strings.Join(append(conds, c...), " AND "), append(args, a...)
}

// who returns the conditions for whose mail it is.
func (r Rule) who() (conds []string, args []any) {
	switch r.Kind {
	case "sender":
		conds = append(conds, "from_addr = ?")
	case "domain":
		conds = append(conds, "from_domain = ?")
	default:
		conds = append(conds, "id = ?")
	}
	args = append(args, r.Value)
	if r.Category != "" {
		conds = append(conds, "category = ?")
		args = append(args, r.Category)
	}
	return conds, args
}

// notOwn leaves out the user's own sent mail and drafts: they are never trashed, and the user's own
// address doesn't show up as a sender.
const notOwn = "labels NOT LIKE '%,SENT,%' AND labels NOT LIKE '%,DRAFT,%'"

// settings returns the conditions that don't depend on whose mail it is.
func (r Rule) settings() (conds []string, args []any) {
	conds = append(conds, notOwn)
	if r.OlderThanMonths > 0 {
		conds = append(conds, "date < ?")
		args = append(args, time.Now().AddDate(0, -r.OlderThanMonths, 0).UnixMilli())
	}
	if r.KeepStarred {
		conds = append(conds, "labels NOT LIKE '%,STARRED,%' AND labels NOT LIKE '%,IMPORTANT,%'")
	}
	if r.KeepAttachments {
		conds = append(conds, "labels NOT LIKE '%,"+LabelAttachment+",%'")
	}
	if r.KeepLabelled {
		conds = append(conds, "labels NOT LIKE '%,Label\\_%' ESCAPE '\\'") // user labels have ids Label_<n>
	}
	return conds, args
}

// SenderKey is a sender or domain, in one category or ("") in all.
type SenderKey struct{ Value, Category string }

// WithMatches returns the senders or domains, depending on r.Kind, that have
// any messages r's age and keep settings match. It ignores r.Value and
// r.Category.
func (s *Store) WithMatches(r Rule) (map[SenderKey]bool, error) {
	col := "from_addr"
	if r.Kind == "domain" {
		col = "from_domain"
	}
	conds, args := r.settings()
	w := ""
	if len(conds) > 0 {
		w = "WHERE " + strings.Join(conds, " AND ")
	}
	rows, err := s.db.Query(fmt.Sprintf(`SELECT DISTINCT %s, category FROM messages %s`, col, w), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[SenderKey]bool{}
	for rows.Next() {
		var k SenderKey
		if err := rows.Scan(&k.Value, &k.Category); err != nil {
			return nil, err
		}
		out[k] = true
		out[SenderKey{Value: k.Value}] = true
	}
	return out, rows.Err()
}

// Match returns the ids of messages matched by any of the rules, and their
// total size. Each message counts once. It runs one query per rule, because
// SQLite limits how many conditions one query can have.
func (s *Store) Match(rules []Rule) (ids []string, bytes int64, err error) {
	seen := map[string]struct{}{}
	for _, r := range rules {
		err := s.matchRule(r, func(id string, size int64) {
			if _, ok := seen[id]; ok {
				return
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
			bytes += size
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return ids, bytes, nil
}

func (s *Store) matchRule(r Rule, each func(id string, size int64)) error {
	w, args := r.where()
	rows, err := s.db.Query(`SELECT id, size FROM messages WHERE `+w, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var size int64
		if err := rows.Scan(&id, &size); err != nil {
			return err
		}
		each(id, size)
	}
	return rows.Err()
}

// RuleCount returns how many messages one rule matches.
func (s *Store) RuleCount(r Rule) (int, int64, error) {
	w, a := r.where()
	var n int
	var b int64
	err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(size),0) FROM messages WHERE `+w, a...).Scan(&n, &b)
	return n, b, err
}
