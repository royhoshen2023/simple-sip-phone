package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure Go: the image stays one static binary
)

// The relay's only state: PBX accounts, their keys, the phones each one pushes to, email
// confirmation links, and billing (billingSchema). Keys, phone push tokens and link secrets are kept
// as SHA-256 hashes only.
const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id        INTEGER PRIMARY KEY,
	email     TEXT NOT NULL,
	label     TEXT NOT NULL DEFAULT '',
	plan      TEXT NOT NULL,
	created   INTEGER NOT NULL,
	confirmed INTEGER,              -- when the email was confirmed; NULL until then
	suspended INTEGER NOT NULL DEFAULT 0,
	note      TEXT NOT NULL DEFAULT '', -- yours, from "admin note"
	over_since INTEGER,             -- when it first had more phones than its plan; NULL while within it
	warned    INTEGER,              -- when the over-limit email went out
	last_used INTEGER,
	phone_limit INTEGER             -- phones it may use, instead of its plan's (a per-phone subscription); NULL: the plan's
);
CREATE TABLE IF NOT EXISTS keys (
	hash      TEXT PRIMARY KEY,     -- SHA-256 of the key, hex
	account   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	created   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS phones (
	account   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	token     TEXT NOT NULL,        -- SHA-256 of the push token, hex
	provider  TEXT NOT NULL,        -- apns, apns.dev or fcm
	first_seen INTEGER NOT NULL,
	last_seen INTEGER NOT NULL,
	PRIMARY KEY (account, token)
);
CREATE TABLE IF NOT EXISTS email_links (
	hash      TEXT PRIMARY KEY,     -- SHA-256 of the link's secret, hex
	account   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	email     TEXT NOT NULL,        -- the address the link confirms
	created   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS keys_account ON keys(account);
CREATE INDEX IF NOT EXISTS links_account ON email_links(account);
`

const (
	keyPrefix      = "ssr_"
	phoneActive    = 30 * 24 * time.Hour  // a phone counts toward the plan while seen this recently
	phoneForgotten = 90 * 24 * time.Hour  // then it's deleted
	overLimitGrace = 14 * 24 * time.Hour  // calls to phones beyond the plan keep ringing this long
	confirmWithin  = 14 * 24 * time.Hour  // an unconfirmed account works this long
	linkValid      = 30 * 24 * time.Hour  // an email link works this long
	accountUnused  = 365 * 24 * time.Hour // accounts unused this long are deleted
)

var (
	errNoAccount = errors.New("no such account")
	errBadPlan   = errors.New("no such plan")
)

// plan is a name from PLANS and how many phones it serves (0: any number).
type plan struct {
	name   string
	phones int
}

// parsePlans reads PLANS, e.g. "free:5,small:10,unlimited:0". The first is the plan new accounts get.
func parsePlans(s string) ([]plan, error) {
	var plans []plan
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, count, ok := strings.Cut(part, ":")
		var phones int
		if _, err := fmt.Sscanf(count, "%d", &phones); !ok || err != nil || phones < 0 || name == "" || seen[name] {
			return nil, fmt.Errorf("PLANS: %q should be name:phones, e.g. free:5 (0 phones: no limit)", part)
		}
		seen[name] = true
		plans = append(plans, plan{name, phones})
	}
	if len(plans) == 0 {
		return nil, errors.New("PLANS needs at least one plan, e.g. free:5,unlimited:0")
	}
	return plans, nil
}

type store struct {
	db    *sql.DB
	plans []plan
	// mu serializes the relay's own writes (the admission check counts, then writes); the admin
	// command runs in another process and waits on SQLite's lock instead.
	mu sync.Mutex
}

// openStore opens (or creates) dir/relay.db.
func openStore(dir string, plans []plan) (*store, error) {
	path := filepath.Join(dir, "relay.db")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)" +
		"&_pragma=temp_store(MEMORY)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, step := range []func() error{
		func() error { _, err := db.Exec(schema); return err },
		func() error { return addColumn(db, "accounts", "phone_limit", "INTEGER") },
		func() error { _, err := db.Exec(billingSchema); return err },
	} {
		if err := step(); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return &store{db: db, plans: plans}, nil
}

// addColumn adds a column that a database made by an earlier version lacks.
func addColumn(db *sql.DB, table, column, kind string) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + kind)
	if err != nil && strings.Contains(err.Error(), "duplicate column") {
		return nil // the admin command and the relay started together
	}
	return err
}

func (s *store) close() error { return s.db.Close() }

func (s *store) plan(name string) (plan, bool) {
	for _, p := range s.plans {
		if p.name == name {
			return p, true
		}
	}
	return plan{}, false
}

// phonesOf is how many phones an account's plan serves (0: any number). A plan that's no longer in
// PLANS serves any number, so removing a plan from the list never stops phones ringing.
func (s *store) phonesOf(name string) int {
	p, _ := s.plan(name)
	return p.phones
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func randomSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// createAccount makes an account on the first plan, with a new key, and the link that confirms its
// email. It returns the account id, the key and the link's secret.
func (s *store) createAccount(email, label string, now time.Time) (int64, string, string, error) {
	return s.createAccountOnPlan(email, label, s.plans[0].name, now)
}

func (s *store) createAccountOnPlan(email, label, planName string, now time.Time) (int64, string, string, error) {
	if _, ok := s.plan(planName); !ok {
		return 0, "", "", errBadPlan
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, "", "", err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO accounts (email, label, plan, created) VALUES (?, ?, ?, ?)`,
		email, label, planName, now.Unix())
	if err != nil {
		return 0, "", "", err
	}
	id, _ := res.LastInsertId()
	key := keyPrefix + randomSecret()
	if _, err := tx.Exec(`INSERT INTO keys (hash, account, created) VALUES (?, ?, ?)`, hash(key), id, now.Unix()); err != nil {
		return 0, "", "", err
	}
	link := randomSecret()
	if _, err := tx.Exec(`INSERT INTO email_links (hash, account, email, created) VALUES (?, ?, ?, ?)`,
		hash(link), id, email, now.Unix()); err != nil {
		return 0, "", "", err
	}
	return id, key, link, tx.Commit()
}

// account is what the relay and the admin command know about an account.
type account struct {
	id         int64
	email      string
	label      string
	note       string
	plan       string
	created    time.Time
	confirmed  time.Time // zero until confirmed
	suspended  bool
	overSince  time.Time // zero while within the plan
	warned     time.Time
	lastUsed   time.Time
	phones     int // seen in the last 30 days
	phoneLimit int // 0: any number
	// Billing (billing.go): paying while a subscription is active, trialing or past due; pastDue
	// while one's last payment failed.
	paying, pastDue bool
}

const accountColumns = `a.id, a.email, a.label, a.note, a.plan, a.created, a.confirmed, a.suspended, a.over_since, a.warned, a.last_used,
	(SELECT COUNT(*) FROM phones p WHERE p.account = a.id AND p.last_seen > ?), a.phone_limit,
	EXISTS (SELECT 1 FROM subscriptions s WHERE s.account = a.id AND s.status IN ` + liveStatuses + `),
	EXISTS (SELECT 1 FROM subscriptions s WHERE s.account = a.id AND s.status = 'past_due')`

func unix(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(v.Int64, 0)
}

func (s *store) scanAccount(row interface{ Scan(...any) error }) (*account, error) {
	var a account
	var created int64
	var confirmed, over, warned, used, limit sql.NullInt64
	if err := row.Scan(&a.id, &a.email, &a.label, &a.note, &a.plan, &created, &confirmed, &a.suspended, &over, &warned, &used, &a.phones,
		&limit, &a.paying, &a.pastDue); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNoAccount
		}
		return nil, err
	}
	a.created, a.confirmed, a.overSince, a.warned, a.lastUsed = time.Unix(created, 0), unix(confirmed), unix(over), unix(warned), unix(used)
	a.phoneLimit = s.phonesOf(a.plan)
	if limit.Valid {
		a.phoneLimit = int(limit.Int64)
	}
	return &a, nil
}

// accountByKey finds the account a key belongs to, or errNoAccount.
func (s *store) accountByKey(key string, now time.Time) (*account, error) {
	if !strings.HasPrefix(key, keyPrefix) {
		return nil, errNoAccount
	}
	return s.scanAccount(s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts a JOIN keys k ON k.account = a.id WHERE k.hash = ?`,
		now.Add(-phoneActive).Unix(), hash(key)))
}

func (s *store) accountByID(id int64, now time.Time) (*account, error) {
	return s.scanAccount(s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts a WHERE a.id = ?`, now.Add(-phoneActive).Unix(), id))
}

func (s *store) accounts(now time.Time) ([]*account, error) {
	rows, err := s.db.Query(`SELECT `+accountColumns+` FROM accounts a ORDER BY a.id`, now.Add(-phoneActive).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*account
	for rows.Next() {
		a, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// admission is what a push for one phone may do.
type admission struct {
	allowed bool
	// overLimit: the account has more phones than its plan. graceUntil: until when phones beyond
	// the plan still ring. newlyOver: this push put it over, so the admin gets an email.
	overLimit  bool
	graceUntil time.Time
	newlyOver  bool
}

// admit notes that the account pushes to this phone and says whether it may. The plan's first
// phones (by when they were first seen, among those seen in the last 30 days) always ring. Phones
// beyond them ring for 14 days after the account first went over, then get PlanLimit, until the
// plan grows or other phones drop out.
func (s *store) admit(a *account, phoneToken, provider string, now time.Time) (admission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return admission{}, err
	}
	defer tx.Rollback()

	token := hash(phoneToken)
	active := now.Add(-phoneActive).Unix()
	// A phone seen again after 30 days away joins the end of the queue: its old row goes, so the new
	// one sorts after phones first seen in the same second (the plan's order is first_seen, rowid).
	if _, err := tx.Exec(`DELETE FROM phones WHERE account = ? AND token = ? AND last_seen <= ?`, a.id, token, active); err != nil {
		return admission{}, err
	}
	if _, err := tx.Exec(`INSERT INTO phones (account, token, provider, first_seen, last_seen) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (account, token) DO UPDATE SET provider = excluded.provider, last_seen = excluded.last_seen`,
		a.id, token, provider, now.Unix(), now.Unix()); err != nil {
		return admission{}, err
	}
	var count, ahead int
	if err := tx.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN p.first_seen < me.first_seen OR (p.first_seen = me.first_seen AND p.rowid < me.rowid) THEN 1 ELSE 0 END), 0)
		FROM phones p, (SELECT first_seen, rowid FROM phones WHERE account = ? AND token = ?) me
		WHERE p.account = ? AND p.last_seen > ?`, a.id, token, a.id, active).Scan(&count, &ahead); err != nil {
		return admission{}, err
	}
	limit := a.phoneLimit
	var ad admission
	over := limit > 0 && count > limit
	overSince := a.overSince
	switch {
	case !over && !overSince.IsZero():
		overSince = time.Time{}
		if _, err := tx.Exec(`UPDATE accounts SET over_since = NULL, warned = NULL WHERE id = ?`, a.id); err != nil {
			return admission{}, err
		}
	case over && overSince.IsZero():
		overSince = now
		ad.newlyOver = true
		if _, err := tx.Exec(`UPDATE accounts SET over_since = ? WHERE id = ?`, now.Unix(), a.id); err != nil {
			return admission{}, err
		}
	}
	if _, err := tx.Exec(`UPDATE accounts SET last_used = ? WHERE id = ?`, now.Unix(), a.id); err != nil {
		return admission{}, err
	}
	if over {
		ad.overLimit = true
		ad.graceUntil = overSince.Add(overLimitGrace)
	}
	ad.allowed = limit == 0 || ahead < limit || now.Before(ad.graceUntil)
	a.phones, a.overSince = count, overSince
	return ad, tx.Commit()
}

func (s *store) markWarned(id int64, now time.Time) error {
	_, err := s.db.Exec(`UPDATE accounts SET warned = ? WHERE id = ?`, now.Unix(), id)
	return err
}

// linkEmail is the address a link would confirm, or errNoAccount for an unknown or expired link.
func (s *store) linkEmail(secret string, now time.Time) (string, error) {
	var email string
	var created int64
	err := s.db.QueryRow(`SELECT email, created FROM email_links WHERE hash = ?`, hash(secret)).Scan(&email, &created)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && now.Sub(time.Unix(created, 0)) > linkValid) {
		return "", errNoAccount
	}
	return email, err
}

// confirmLink confirms the email a link was sent to. It returns the account, or errNoAccount for an
// unknown or expired link.
func (s *store) confirmLink(secret string, now time.Time) (int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	var id, created int64
	var email string
	err = tx.QueryRow(`SELECT account, email, created FROM email_links WHERE hash = ?`, hash(secret)).Scan(&id, &email, &created)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && now.Sub(time.Unix(created, 0)) > linkValid) {
		return 0, "", errNoAccount
	}
	if err != nil {
		return 0, "", err
	}
	if _, err := tx.Exec(`UPDATE accounts SET email = ?, confirmed = ? WHERE id = ?`, email, now.Unix(), id); err != nil {
		return 0, "", err
	}
	if _, err := tx.Exec(`DELETE FROM email_links WHERE account = ?`, id); err != nil {
		return 0, "", err
	}
	return id, email, tx.Commit()
}

// newLink makes a link that confirms email for the account. The account's email changes only once
// it's confirmed; earlier links stop working.
func (s *store) newLink(id int64, email string, now time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM email_links WHERE account = ?`, id); err != nil {
		return "", err
	}
	link := randomSecret()
	if _, err := tx.Exec(`INSERT INTO email_links (hash, account, email, created) VALUES (?, ?, ?, ?)`,
		hash(link), id, email, now.Unix()); err != nil {
		return "", err
	}
	return link, tx.Commit()
}

// newKey replaces an account's keys with a new one.
func (s *store) newKey(id int64, now time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if res, err := tx.Exec(`DELETE FROM keys WHERE account = ?`, id); err != nil {
		return "", err
	} else if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if tx.QueryRow(`SELECT COUNT(*) FROM accounts WHERE id = ?`, id).Scan(&exists); exists == 0 {
			return "", errNoAccount
		}
	}
	key := keyPrefix + randomSecret()
	if _, err := tx.Exec(`INSERT INTO keys (hash, account, created) VALUES (?, ?, ?)`, hash(key), id, now.Unix()); err != nil {
		return "", err
	}
	return key, tx.Commit()
}

func (s *store) update(id int64, query string, args ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(query, append(args, id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoAccount
	}
	return nil
}

// forgetPhone stops counting a phone whose token no longer works.
func (s *store) forgetPhone(id int64, phoneToken string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM phones WHERE account = ? AND token = ?`, id, hash(phoneToken))
	return err
}

func (s *store) setNote(id int64, note string) error {
	return s.update(id, `UPDATE accounts SET note = ? WHERE id = ?`, note)
}

// backup writes a consistent copy of the database to path, which must not exist.
func (s *store) backup(path string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, path)
	return err
}

// setPlan changes an account's plan. phones > 0 lets it use that many phones instead of the plan's
// number; 0 keeps the plan's.
func (s *store) setPlan(id int64, name string, phones int) error {
	if _, ok := s.plan(name); !ok {
		return errBadPlan
	}
	limit := sql.NullInt64{Int64: int64(phones), Valid: phones > 0}
	// A new plan starts its own count: an earlier over-limit grace no longer applies.
	return s.update(id, `UPDATE accounts SET plan = ?, phone_limit = ?, over_since = NULL, warned = NULL WHERE id = ?`, name, limit)
}

func (s *store) setConfirmed(id int64, now time.Time) error {
	return s.update(id, `UPDATE accounts SET confirmed = ? WHERE id = ?`, now.Unix())
}

func (s *store) setSuspended(id int64, suspended bool) error {
	return s.update(id, `UPDATE accounts SET suspended = ? WHERE id = ?`, suspended)
}

func (s *store) deleteAccount(id int64) error {
	return s.update(id, `DELETE FROM accounts WHERE id = ?`)
}

// phoneRecord is one phone of an account, for the admin command.
type phoneRecord struct {
	token               string // the hash's first 12 characters
	provider            string
	firstSeen, lastSeen time.Time
}

func (s *store) phonesOfAccount(id int64) ([]phoneRecord, error) {
	rows, err := s.db.Query(`SELECT substr(token, 1, 12), provider, first_seen, last_seen FROM phones WHERE account = ? ORDER BY first_seen, rowid`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []phoneRecord
	for rows.Next() {
		var p phoneRecord
		var first, last int64
		if err := rows.Scan(&p.token, &p.provider, &first, &last); err != nil {
			return nil, err
		}
		p.firstSeen, p.lastSeen = time.Unix(first, 0), time.Unix(last, 0)
		list = append(list, p)
	}
	return list, rows.Err()
}

// tidy deletes what's no longer needed: phones unseen for 90 days, old links, checkouts and billing
// events, and accounts unused for a year, unless they pay.
func (s *store) tidy(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{`DELETE FROM phones WHERE last_seen < ?`, now.Add(-phoneForgotten).Unix()},
		{`DELETE FROM email_links WHERE created < ?`, now.Add(-linkValid).Unix()},
		{`DELETE FROM billing_links WHERE expires < ?`, now.Unix()},
		{`DELETE FROM checkouts WHERE created < ?`, now.Add(-checkoutKept).Unix()},
		{`DELETE FROM billing_events WHERE received < ?`, now.Add(-billingEventsKept).Unix()},
		{`DELETE FROM subscriptions WHERE account IS NULL AND created < ?`, now.Add(-checkoutKept).Unix()},
		{`DELETE FROM accounts WHERE COALESCE(last_used, created) < ? AND NOT EXISTS
			(SELECT 1 FROM subscriptions s WHERE s.account = accounts.id AND s.status IN ` + keptStatuses + `)`, now.Add(-accountUnused).Unix()},
	} {
		if _, err := s.db.Exec(q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}
