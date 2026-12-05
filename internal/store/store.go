// Package store keeps message headers in a local SQLite database.
package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Message is the header data kept for one Gmail message.
type Message struct {
	ID         string
	ThreadID   string
	FromAddr   string // lower-case e-mail address
	FromName   string
	FromDomain string
	Subject    string
	Date       time.Time // Gmail internalDate
	Size       int64     // sizeEstimate in bytes
	Labels     []string
	Unread     bool
	ListUnsub  string // raw List-Unsubscribe header
}

// LabelAttachment marks messages with attachments. It is not a Gmail label:
// each sync sets it from a Gmail search.
const LabelAttachment = "HAS_ATTACHMENT"

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS messages (
	id          TEXT PRIMARY KEY,
	thread_id   TEXT NOT NULL,
	from_addr   TEXT NOT NULL,
	from_name   TEXT NOT NULL,
	from_domain TEXT NOT NULL,
	subject     TEXT NOT NULL,
	date        INTEGER NOT NULL, -- unix ms
	size        INTEGER NOT NULL,
	labels      TEXT NOT NULL,    -- ",INBOX,UNREAD," so LIKE '%,X,%' works
	unread      INTEGER NOT NULL,
	category    TEXT NOT NULL,
	list_unsub  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_from   ON messages(from_addr);
CREATE INDEX IF NOT EXISTS messages_domain ON messages(from_domain);
CREATE INDEX IF NOT EXISTS messages_date   ON messages(date);
CREATE INDEX IF NOT EXISTS messages_size   ON messages(size);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Meta(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func category(labels []string) string {
	for _, l := range labels {
		if strings.HasPrefix(l, "CATEGORY_") {
			return strings.ToLower(strings.TrimPrefix(l, "CATEGORY_"))
		}
	}
	return "other"
}

// Upsert writes messages in one transaction.
func (s *Store) Upsert(msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`INSERT OR REPLACE INTO messages
		(id, thread_id, from_addr, from_name, from_domain, subject, date, size, labels, unread, category, list_unsub)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, m := range msgs {
		unread := 0
		if m.Unread {
			unread = 1
		}
		labels := "," + strings.Join(m.Labels, ",") + ","
		if _, err := st.Exec(m.ID, m.ThreadID, m.FromAddr, m.FromName, m.FromDomain, m.Subject,
			m.Date.UnixMilli(), m.Size, labels, unread, category(m.Labels), m.ListUnsub); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Delete removes messages from the local database (not from Gmail).
func (s *Store) Delete(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`DELETE FROM messages WHERE id = ?`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, id := range ids {
		if _, err := st.Exec(id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AllIDs returns every stored message id.
func (s *Store) AllIDs() (map[string]struct{}, error) {
	rows, err := s.db.Query(`SELECT id FROM messages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]struct{}{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = struct{}{}
	}
	return ids, rows.Err()
}

// SetLabel makes exactly the messages in with carry label.
func (s *Store) SetLabel(label string, with map[string]struct{}) error {
	rows, err := s.db.Query(`SELECT id, labels FROM messages`)
	if err != nil {
		return err
	}
	defer rows.Close()
	changed := map[string]string{} // id -> new labels
	for rows.Next() {
		var id, labels string
		if err := rows.Scan(&id, &labels); err != nil {
			return err
		}
		_, want := with[id]
		if has := strings.Contains(labels, ","+label+","); has == want {
			continue
		}
		if want {
			changed[id] = labels + label + ","
		} else {
			changed[id] = strings.Replace(labels, ","+label+",", ",", 1)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close() // frees the only connection for the transaction
	return s.setLabels(changed)
}

// ChangeLabels adds (true) or removes (false) labels: message id -> label ->
// added. It returns the ids that are not in the store.
func (s *Store) ChangeLabels(changes map[string]map[string]bool) (missing []string, err error) {
	changed := map[string]string{}
	for id, labels := range changes {
		var old string
		err := s.db.QueryRow(`SELECT labels FROM messages WHERE id = ?`, id).Scan(&old)
		if err == sql.ErrNoRows {
			missing = append(missing, id)
			continue
		} else if err != nil {
			return nil, err
		}
		now := old
		for label, added := range labels {
			if has := strings.Contains(now, ","+label+","); has == added {
				continue
			}
			if added {
				now += label + ","
			} else {
				now = strings.Replace(now, ","+label+",", ",", 1)
			}
		}
		if now != old {
			changed[id] = now
		}
	}
	return missing, s.setLabels(changed)
}

// setLabels writes the labels column (message id -> labels) and what
// depends on it.
func (s *Store) setLabels(changed map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, labels := range changed {
		if _, err := tx.Exec(`UPDATE messages SET labels = ?, unread = ?, category = ? WHERE id = ?`,
			labels, strings.Contains(labels, ",UNREAD,"), category(strings.Split(labels, ",")), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
