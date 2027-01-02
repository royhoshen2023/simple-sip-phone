package main

import (
	"context"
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

// The relay's only state: PBX accounts, their keys, the phones each one pushes to, and email
// confirmation links. Keys, phone push tokens and link secrets are kept as SHA-256 hashes only.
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
	last_used INTEGER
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

// migrations bring a database made by an earlier relay up to date: migrations[i] takes
// PRAGMA user_version from i to i+1. The schema above is version 0.
var migrations = []string{
	// 1: access dates, settings saved in the admin panel, and push counts.
	`ALTER TABLE accounts ADD COLUMN access_until INTEGER;  -- its last day on its own plan (UTC midnight); NULL: no end
	ALTER TABLE accounts ADD COLUMN access_warned INTEGER; -- when the email saying it ends went out
	CREATE TABLE settings (
		name  TEXT PRIMARY KEY,  -- plans, keyless_until
		value TEXT NOT NULL
	);
	CREATE TABLE push_counts (
		day       INTEGER NOT NULL, -- days since 1970-01-01, UTC
		account   INTEGER NOT NULL, -- 0: pushes without a key
		delivered INTEGER NOT NULL DEFAULT 0,
		refused   INTEGER NOT NULL DEFAULT 0, -- by the relay: its limits and account rules
		failed    INTEGER NOT NULL DEFAULT 0, -- by Apple or Google, or they couldn't be reached
		PRIMARY KEY (day, account)
	);`,
}

const (
	keyPrefix      = "ssr_"
	phoneActive    = 30 * 24 * time.Hour  // a phone counts toward the plan while seen this recently
	phoneForgotten = 90 * 24 * time.Hour  // then it's deleted
	overLimitGrace = 14 * 24 * time.Hour  // calls to phones beyond the plan keep ringing this long
	confirmWithin  = 14 * 24 * time.Hour  // an unconfirmed account works this long
	linkValid      = 30 * 24 * time.Hour  // an email link works this long
	accountUnused  = 365 * 24 * time.Hour // accounts unused this long are deleted
	accessWarning  = 14 * 24 * time.Hour  // the admin is told this long before an access date ends
	countsKept     = 90                   // days of push counts
	oneDay         = 24 * time.Hour
)

var (
	errNoAccount = errors.New("no such account")
	errBadPlan   = errors.New("no such plan")
)

// planInUseError refuses plans that would drop a plan accounts are on.
type planInUseError struct {
	plan     string
	accounts int
}

func (e *planInUseError) Error() string {
	return fmt.Sprintf("%d account(s) use the plan %q: move them to another plan first", e.accounts, e.plan)
}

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
	db       *sql.DB
	envPlans []plan // PLANS, used unless plans were saved in the admin panel
	// mu serializes the relay's own writes (the admission check counts, then writes); the admin
	// command runs in another process and waits on SQLite's lock instead.
	mu sync.Mutex

	// The settings saved in the admin panel, which win over .env's.
	setMu        sync.RWMutex
	savedPlans   []plan     // nil: PLANS
	savedKeyless *time.Time // nil: KEYLESS_UNTIL; zero: no end date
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
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s := &store{db: db, envPlans: plans}
	if err := s.loadSettings(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// migrate runs the migrations the database hasn't had, in one transaction. A database from a newer
// relay is left as it is.
func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version >= len(migrations) {
		return nil
	}
	for ; version < len(migrations); version++ {
		if _, err := tx.Exec(migrations[version]); err != nil {
			return fmt.Errorf("updating the database to version %d: %w", version+1, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) close() error { return s.db.Close() }

// plansNow are the plans in use: the ones saved in the admin panel, else PLANS. The first is the
// plan registrations get.
func (s *store) plansNow() []plan {
	s.setMu.RLock()
	defer s.setMu.RUnlock()
	if s.savedPlans != nil {
		return s.savedPlans
	}
	return s.envPlans
}

// savedKeylessUntil is the cut-off for pushes without a key saved in the admin panel, if one was.
func (s *store) savedKeylessUntil() (time.Time, bool) {
	s.setMu.RLock()
	defer s.setMu.RUnlock()
	if s.savedKeyless == nil {
		return time.Time{}, false
	}
	return *s.savedKeyless, true
}

func (s *store) plansSaved() bool {
	s.setMu.RLock()
	defer s.setMu.RUnlock()
	return s.savedPlans != nil
}

func (s *store) loadSettings() error {
	rows, err := s.db.Query(`SELECT name, value FROM settings`)
	if err != nil {
		return err
	}
	defer rows.Close()
	s.setMu.Lock()
	defer s.setMu.Unlock()
	s.savedPlans, s.savedKeyless = nil, nil
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return err
		}
		switch name {
		case "plans":
			plans, err := parsePlans(value)
			if err != nil {
				return fmt.Errorf("the plans saved in the admin panel: %w", err)
			}
			s.savedPlans = plans
		case "keyless_until":
			var t time.Time
			if value != "" {
				if t, err = time.Parse(dateFormat, value); err != nil {
					return fmt.Errorf("the cut-off saved in the admin panel: %w", err)
				}
			}
			s.savedKeyless = &t
		}
	}
	return rows.Err()
}

// savePlans saves the plans (nil: use PLANS again). Plans that accounts are on can't be dropped.
func (s *store) savePlans(plans []plan) error {
	next := plans
	if next == nil {
		next = s.envPlans
	}
	inUse, err := s.plansInUse()
	if err != nil {
		return err
	}
	for name, n := range inUse {
		if !hasPlan(next, name) {
			return &planInUseError{name, n}
		}
	}
	if plans == nil {
		_, err = s.db.Exec(`DELETE FROM settings WHERE name = 'plans'`)
	} else {
		_, err = s.db.Exec(`INSERT INTO settings (name, value) VALUES ('plans', ?)
			ON CONFLICT (name) DO UPDATE SET value = excluded.value`, planSpec(plans))
	}
	if err != nil {
		return err
	}
	s.setMu.Lock()
	s.savedPlans = plans
	s.setMu.Unlock()
	return nil
}

// saveKeylessUntil saves the cut-off for pushes without a key: a day, or zero for no end date.
// reset: forget the saved value, and use KEYLESS_UNTIL again.
func (s *store) saveKeylessUntil(t time.Time, reset bool) error {
	var err error
	if reset {
		_, err = s.db.Exec(`DELETE FROM settings WHERE name = 'keyless_until'`)
	} else {
		value := ""
		if !t.IsZero() {
			value = t.UTC().Format(dateFormat)
		}
		_, err = s.db.Exec(`INSERT INTO settings (name, value) VALUES ('keyless_until', ?)
			ON CONFLICT (name) DO UPDATE SET value = excluded.value`, value)
	}
	if err != nil {
		return err
	}
	s.setMu.Lock()
	defer s.setMu.Unlock()
	if reset {
		s.savedKeyless = nil
	} else {
		t := t.UTC()
		s.savedKeyless = &t
	}
	return nil
}

// plansInUse counts the accounts on each plan (their own plan, whatever their access date).
func (s *store) plansInUse() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT plan, COUNT(*) FROM accounts GROUP BY plan`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	inUse := map[string]int{}
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		inUse[name] = n
	}
	return inUse, rows.Err()
}

// planSpec writes plans the way PLANS has them, e.g. "free:5,unlimited:0".
func planSpec(plans []plan) string {
	parts := make([]string, len(plans))
	for i, p := range plans {
		parts[i] = fmt.Sprintf("%s:%d", p.name, p.phones)
	}
	return strings.Join(parts, ",")
}

func hasPlan(plans []plan, name string) bool {
	for _, p := range plans {
		if p.name == name {
			return true
		}
	}
	return false
}

func (s *store) plan(name string) (plan, bool) {
	for _, p := range s.plansNow() {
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
	return s.createAccountOnPlan(email, label, s.plansNow()[0].name, now)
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
	id           int64
	email        string
	label        string
	note         string
	plan         string    // the plan in effect: ownPlan, or after its access date, the registration plan
	ownPlan      string    // the plan it was given
	accessUntil  time.Time // the last day on ownPlan (UTC midnight); zero: no end
	accessWarned time.Time
	planAfter    string // the plan after the access date: the one registrations get
	afterLimit   int    // its phones (0: any number)
	created      time.Time
	confirmed    time.Time // zero until confirmed
	suspended    bool
	overSince    time.Time // zero while within the plan
	warned       time.Time
	lastUsed     time.Time
	phones       int // seen in the last 30 days
	phoneLimit   int // 0: any number
}

const accountColumns = `a.id, a.email, a.label, a.note, a.plan, a.created, a.confirmed, a.suspended, a.over_since, a.warned, a.last_used,
	a.access_until, a.access_warned, (SELECT COUNT(*) FROM phones p WHERE p.account = a.id AND p.last_seen > ?)`

func unix(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(v.Int64, 0)
}

func (s *store) scanAccount(row interface{ Scan(...any) error }, now time.Time) (*account, error) {
	var a account
	var created int64
	var confirmed, over, warned, used, until, accessWarned sql.NullInt64
	if err := row.Scan(&a.id, &a.email, &a.label, &a.note, &a.ownPlan, &created, &confirmed, &a.suspended, &over, &warned, &used,
		&until, &accessWarned, &a.phones); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNoAccount
		}
		return nil, err
	}
	a.created, a.confirmed, a.overSince, a.warned, a.lastUsed = time.Unix(created, 0), unix(confirmed), unix(over), unix(warned), unix(used)
	a.accessUntil, a.accessWarned = unix(until).UTC(), unix(accessWarned)
	a.plan = s.planInEffect(a.ownPlan, a.accessUntil, now)
	a.phoneLimit = s.phonesOf(a.plan)
	after := s.plansNow()[0]
	a.planAfter, a.afterLimit = after.name, after.phones
	return &a, nil
}

// accessEnd is when an access date runs out: the end of its last day.
func accessEnd(until time.Time) time.Time { return until.Add(oneDay) }

// planInEffect is the plan an account's pushes use: its own, until the end of its access date, then
// the plan registrations get.
func (s *store) planInEffect(own string, until, now time.Time) string {
	if !until.IsZero() && !now.Before(accessEnd(until)) {
		return s.plansNow()[0].name
	}
	return own
}

// accessEnding is true while an account's access date ends within 14 days and changes its plan.
func (a *account) accessEnding(now time.Time) bool {
	if a.accessUntil.IsZero() || a.ownPlan == a.planAfter {
		return false
	}
	end := accessEnd(a.accessUntil)
	return now.Before(end) && !now.Before(end.Add(-accessWarning))
}

// accountByKey finds the account a key belongs to, or errNoAccount.
func (s *store) accountByKey(key string, now time.Time) (*account, error) {
	if !strings.HasPrefix(key, keyPrefix) {
		return nil, errNoAccount
	}
	return s.scanAccount(s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts a JOIN keys k ON k.account = a.id WHERE k.hash = ?`,
		now.Add(-phoneActive).Unix(), hash(key)), now)
}

func (s *store) accountByID(id int64, now time.Time) (*account, error) {
	return s.scanAccount(s.db.QueryRow(`SELECT `+accountColumns+` FROM accounts a WHERE a.id = ?`, now.Add(-phoneActive).Unix(), id), now)
}

func (s *store) accounts(now time.Time) ([]*account, error) {
	rows, err := s.db.Query(`SELECT `+accountColumns+` FROM accounts a ORDER BY a.id`, now.Add(-phoneActive).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*account
	for rows.Next() {
		a, err := s.scanAccount(rows, now)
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
	limit := s.phonesOf(a.plan)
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

// checkBackupFile says whether the file at path is a whole relay database this relay can use, before
// anything opens it with the schema (which would add the tables a wrong file lacks).
func checkBackupFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	head := make([]byte, 16)
	_, err = f.Read(head)
	f.Close()
	if err != nil || string(head) != "SQLite format 3\x00" {
		return errors.New("this isn't a relay backup: it isn't a SQLite database (make one with relay admin backup)")
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath())
	if err != nil {
		return err
	}
	defer db.Close()
	damaged := func(err error) error { return fmt.Errorf("the backup is damaged (%v): use another one", err) }
	var tables int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'accounts'`).Scan(&tables); err != nil {
		return damaged(err)
	}
	if tables == 0 {
		return errors.New("this isn't a relay backup: it has no accounts table")
	}
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return damaged(err)
	}
	if version > len(migrations) {
		return fmt.Errorf("the backup is from a newer relay (database version %d, this relay's is %d): update the relay first", version, len(migrations))
	}
	var result string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		return damaged(err)
	}
	if result != "ok" {
		return damaged(errors.New(result))
	}
	return nil
}

// dbSummary is what "admin check" and "admin restore" say about a database.
type dbSummary struct {
	accounts, confirmed, phones, settings int
	lastPush                              time.Time // zero: none
	countsTo                              time.Time // the last day with push counts; zero: none
}

func (d dbSummary) String() string {
	s := fmt.Sprintf("%d account(s), %d confirmed; %d phone(s); last push %s; %d saved setting(s)",
		d.accounts, d.confirmed, d.phones, day(d.lastPush), d.settings)
	if !d.countsTo.IsZero() {
		s += "; push counts to " + day(d.countsTo)
	}
	return s
}

func (s *store) summary() (dbSummary, error) {
	var d dbSummary
	var last, counts sql.NullInt64
	if err := s.db.QueryRow(`SELECT count(*), count(confirmed), max(last_used) FROM accounts`).Scan(&d.accounts, &d.confirmed, &last); err != nil {
		return d, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM phones`).Scan(&d.phones); err != nil {
		return d, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM settings`).Scan(&d.settings); err != nil {
		return d, err
	}
	if err := s.db.QueryRow(`SELECT max(day) FROM push_counts`).Scan(&counts); err != nil {
		return d, err
	}
	if last.Valid {
		d.lastPush = time.Unix(last.Int64, 0).UTC()
	}
	if counts.Valid {
		d.countsTo = time.Unix(counts.Int64*86400, 0).UTC()
	}
	return d, nil
}

// restoreFrom replaces every row of every table with the rows of the database at path, which
// checkBackupFile has passed and openStore has brought to this relay's schema. It's one transaction:
// a failure leaves the database as it was. The relay may keep running (SQLite's lock serializes it with
// this), but it reads the saved settings only when it starts.
func (s *store) restoreFrom(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, `ATTACH DATABASE ? AS backup`, path); err != nil {
		return err
	}
	defer c.ExecContext(ctx, `DETACH DATABASE backup`)

	names := func(q string, args ...any) ([]string, error) {
		rows, err := c.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return nil, err
			}
			out = append(out, n)
		}
		return out, rows.Err()
	}
	quote := func(n string) string { return `"` + strings.ReplaceAll(n, `"`, `""`) + `"` }
	tables, err := names(`SELECT name FROM main.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return err
	}
	copies := make([]string, 0, len(tables))
	for _, t := range tables {
		cols, err := names(`SELECT name FROM pragma_table_info(?, 'main')`, t)
		if err != nil {
			return err
		}
		for i, col := range cols {
			cols[i] = quote(col)
		}
		list := strings.Join(cols, ", ")
		copies = append(copies, fmt.Sprintf(`INSERT INTO main.%s (%s) SELECT %s FROM backup.%s`, quote(t), list, list, quote(t)))
	}

	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Rows go in table by table, so a phone may come before its account: the check waits for the commit.
	if _, err := tx.Exec(`PRAGMA defer_foreign_keys = ON`); err != nil {
		return err
	}
	for _, t := range tables {
		if _, err := tx.Exec(`DELETE FROM main.` + quote(t)); err != nil {
			return err
		}
	}
	for i, q := range copies {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("copying %s: %w", tables[i], err)
		}
	}
	return tx.Commit()
}

func (s *store) setPlan(id int64, name string) error {
	if _, ok := s.plan(name); !ok {
		return errBadPlan
	}
	// A new plan starts its own count: an earlier over-limit grace no longer applies.
	return s.update(id, `UPDATE accounts SET plan = ?, over_since = NULL, warned = NULL WHERE id = ?`, name)
}

func (s *store) setConfirmed(id int64, now time.Time) error {
	return s.update(id, `UPDATE accounts SET confirmed = ? WHERE id = ?`, now.Unix())
}

func (s *store) setSuspended(id int64, suspended bool) error {
	return s.update(id, `UPDATE accounts SET suspended = ? WHERE id = ?`, suspended)
}

func (s *store) deleteAccount(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM accounts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNoAccount
	}
	if _, err := tx.Exec(`DELETE FROM push_counts WHERE account = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// setAccessUntil sets an account's last day on its own plan (zero: no end). A new date gets its own
// reminder email.
func (s *store) setAccessUntil(id int64, until time.Time) error {
	var v any
	if !until.IsZero() {
		y, m, d := until.UTC().Date()
		v = time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix()
	}
	return s.update(id, `UPDATE accounts SET access_until = ?, access_warned = NULL WHERE id = ?`, v)
}

func (s *store) markAccessWarned(id int64, now time.Time) error {
	_, err := s.db.Exec(`UPDATE accounts SET access_warned = ? WHERE id = ?`, now.Unix(), id)
	return err
}

// accessReminders are the confirmed accounts whose access date ends within 14 days, changing their
// plan, and whose admin hasn't been told yet.
func (s *store) accessReminders(now time.Time) ([]*account, error) {
	list, err := s.accounts(now)
	if err != nil {
		return nil, err
	}
	var due []*account
	for _, a := range list {
		if a.accessEnding(now) && a.accessWarned.IsZero() && !a.confirmed.IsZero() && !a.suspended {
			due = append(due, a)
		}
	}
	return due, nil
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

// tidy deletes what's no longer needed: phones unseen for 90 days, old links, and accounts unused for
// a year.
func (s *store) tidy(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range []struct {
		sql string
		arg int64
	}{
		{`DELETE FROM phones WHERE last_seen < ?`, now.Add(-phoneForgotten).Unix()},
		{`DELETE FROM email_links WHERE created < ?`, now.Add(-linkValid).Unix()},
		// An account with access still to come stays, however long it's unused.
		{`DELETE FROM accounts WHERE MAX(COALESCE(last_used, created), COALESCE(access_until, 0)) < ?`, now.Add(-accountUnused).Unix()},
		{`DELETE FROM push_counts WHERE day < ?`, dayNumber(now) - countsKept},
	} {
		if _, err := s.db.Exec(q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}

// outcome is how a push ended, for the counts.
type outcome int

const (
	delivered outcome = iota // Apple or Google accepted it
	refused                  // the relay refused it: its limits, a bad key, the account's rules
	failed                   // Apple or Google refused it, or couldn't be reached
)

func dayNumber(t time.Time) int64 { return t.Unix() / 86400 }

// countPush adds one push to its day's counts. account 0: a push without a key.
func (s *store) countPush(account int64, o outcome, now time.Time) error {
	col := [...]string{"delivered", "refused", "failed"}[o]
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO push_counts (day, account, `+col+`) VALUES (?, ?, 1)
		ON CONFLICT (day, account) DO UPDATE SET `+col+` = `+col+` + 1`, dayNumber(now), account)
	return err
}

// dayCount is one day's pushes.
type dayCount struct {
	day                        time.Time
	delivered, refused, failed int
}

func (c dayCount) total() int { return c.delivered + c.refused + c.failed }

// pushDays are the last days' counts, oldest first, one per day. account: one account, 0 the pushes
// without a key, or -1 all of them.
func (s *store) pushDays(account int64, days int, now time.Time) ([]dayCount, error) {
	today := dayNumber(now)
	first := today - int64(days) + 1
	q := `SELECT day, SUM(delivered), SUM(refused), SUM(failed) FROM push_counts WHERE day >= ?`
	args := []any{first}
	if account >= 0 {
		q += ` AND account = ?`
		args = append(args, account)
	}
	rows, err := s.db.Query(q+` GROUP BY day`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byDay := map[int64]dayCount{}
	for rows.Next() {
		var d int64
		var c dayCount
		if err := rows.Scan(&d, &c.delivered, &c.refused, &c.failed); err != nil {
			return nil, err
		}
		byDay[d] = c
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	list := make([]dayCount, 0, days)
	for d := first; d <= today; d++ {
		c := byDay[d]
		c.day = time.Unix(d*86400, 0).UTC()
		list = append(list, c)
	}
	return list, nil
}

// pushesByAccount are each account's pushes over the last days (all outcomes).
func (s *store) pushesByAccount(days int, now time.Time) (map[int64]dayCount, error) {
	rows, err := s.db.Query(`SELECT account, SUM(delivered), SUM(refused), SUM(failed) FROM push_counts WHERE day > ? GROUP BY account`,
		dayNumber(now)-int64(days))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]dayCount{}
	for rows.Next() {
		var id int64
		var c dayCount
		if err := rows.Scan(&id, &c.delivered, &c.refused, &c.failed); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

// phonesByProvider counts the phones seen in the last 30 days, by apns, apns.dev and fcm.
func (s *store) phonesByProvider(now time.Time) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT provider, COUNT(*) FROM phones WHERE last_seen > ? GROUP BY provider`, now.Add(-phoneActive).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var provider string
		var n int
		if err := rows.Scan(&provider, &n); err != nil {
			return nil, err
		}
		out[provider] = n
	}
	return out, rows.Err()
}
