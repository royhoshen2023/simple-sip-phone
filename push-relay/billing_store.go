package main

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Billing's part of the database. A subscription is Paddle's; the relay keeps its state as the last
// event (or API answer) told it, and links it to an account only through a checkout the relay made
// for that account.
const billingSchema = `
CREATE TABLE IF NOT EXISTS subscriptions (
	id        TEXT PRIMARY KEY,     -- Paddle's sub_…
	account   INTEGER REFERENCES accounts(id) ON DELETE CASCADE, -- NULL until a checkout links it
	customer  TEXT NOT NULL,        -- Paddle's ctm_…
	status    TEXT NOT NULL,        -- active, trialing, past_due, paused or canceled
	price     TEXT NOT NULL,        -- Paddle's pri_… of its item
	plan      TEXT NOT NULL,        -- the plan PADDLE_PRICES gives that price; '' for none
	cycle     TEXT NOT NULL,        -- month or year
	quantity  INTEGER NOT NULL,     -- phones, for the per-phone plan
	period_end INTEGER,             -- when the period paid for ends (it renews then)
	end_action TEXT NOT NULL DEFAULT '', -- a scheduled change: cancel or pause
	end_at    INTEGER,              -- and when it takes effect
	updated   INTEGER NOT NULL,     -- Paddle's updated_at, in ms: older news is ignored
	created   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS checkouts (
	txn       TEXT PRIMARY KEY,     -- Paddle's txn_…, made by the relay's plans page
	account   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	plan      TEXT NOT NULL,
	created   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS billing_links (
	hash      TEXT PRIMARY KEY,     -- SHA-256 of the link's secret, hex
	account   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	expires   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS billing_events (
	id        TEXT PRIMARY KEY,     -- Paddle's evt_…: each is applied once
	type      TEXT NOT NULL,
	subscription TEXT NOT NULL,
	occurred  INTEGER NOT NULL,
	received  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS subscriptions_account ON subscriptions(account);
CREATE INDEX IF NOT EXISTS billing_links_account ON billing_links(account);
CREATE INDEX IF NOT EXISTS checkouts_account ON checkouts(account);
`

const (
	// A subscription gives its plan while its status is one of these.
	liveStatuses = `('active', 'trialing', 'past_due')`
	// An account unused for a year isn't deleted while it has one of these (a paused one can resume).
	keptStatuses      = `('active', 'trialing', 'past_due', 'paused')`
	checkoutKept      = 30 * 24 * time.Hour
	billingEventsKept = 90 * 24 * time.Hour
)

// subscription is the relay's copy of a Paddle subscription.
type subscription struct {
	id, customer, status    string
	account                 int64 // 0: not linked to an account
	price, plan, cycle      string
	quantity                int
	periodEnd               time.Time
	endAction               string // "cancel" or "pause": a change Paddle will make at endAt
	endAt, updated, created time.Time
}

func (s subscription) live() bool {
	return s.status == "active" || s.status == "trialing" || s.status == "past_due"
}

// billingEvent is a webhook notification, recorded so it's applied once.
type billingEvent struct {
	id, kind string
	occurred time.Time
}

// billingChange is what applying a subscription's news did.
type billingChange struct {
	duplicate bool // the event was applied before
	stale     bool // the relay already had newer news of the subscription
	account   int64
	linked    bool // the subscription belongs to an account (account is set)
	before    string
	after     string // the account's plan after, if it changed; "" if it didn't
}

func nullTime(t time.Time) sql.NullInt64 {
	return sql.NullInt64{Int64: t.Unix(), Valid: !t.IsZero()}
}

// applySubscription stores a subscription's state and sets its account's plan from the account's
// subscriptions. txn is the checkout that made it (subscription.created only): a subscription is
// linked to the account the relay made that checkout for, and to no other. ev, if not nil, is
// recorded in the same transaction: a second delivery changes nothing.
func (s *store) applySubscription(sub subscription, txn, perPhone string, ev *billingEvent, now time.Time) (billingChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return billingChange{}, err
	}
	defer tx.Rollback()
	var ch billingChange
	if ev != nil {
		res, err := tx.Exec(`INSERT INTO billing_events (id, type, subscription, occurred, received) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (id) DO NOTHING`, ev.id, ev.kind, sub.id, ev.occurred.Unix(), now.Unix())
		if err != nil {
			return ch, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			ch.duplicate = true
			return ch, nil
		}
	}

	var account sql.NullInt64
	var updated int64
	err = tx.QueryRow(`SELECT account, updated FROM subscriptions WHERE id = ?`, sub.id).Scan(&account, &updated)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ch, err
	}
	newlyLinked := false
	if !account.Valid && txn != "" {
		var id int64
		switch err := tx.QueryRow(`SELECT account FROM checkouts WHERE txn = ?`, txn).Scan(&id); {
		case err == nil:
			account, newlyLinked = sql.NullInt64{Int64: id, Valid: true}, true
		case !errors.Is(err, sql.ErrNoRows):
			return ch, err
		}
	}
	ch.account, ch.linked = account.Int64, account.Valid

	// Paddle doesn't promise the order of its notifications: keep the newest state. An older one can
	// still link the subscription (subscription.created, which carries the checkout, may come late).
	if exists && sub.updated.UnixMilli() < updated {
		ch.stale = true
		if !newlyLinked {
			return ch, tx.Commit()
		}
		if _, err := tx.Exec(`UPDATE subscriptions SET account = ? WHERE id = ?`, account, sub.id); err != nil {
			return ch, err
		}
		if err := tx.QueryRow(`SELECT `+subscriptionColumns+` FROM subscriptions WHERE id = ?`, sub.id).Scan(subscriptionFields(&sub)...); err != nil {
			return ch, err
		}
	} else if _, err := tx.Exec(`INSERT INTO subscriptions (id, account, customer, status, price, plan, cycle, quantity, period_end, end_action, end_at, updated, created)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET account = COALESCE(subscriptions.account, excluded.account), customer = excluded.customer,
			status = excluded.status, price = excluded.price, plan = excluded.plan, cycle = excluded.cycle, quantity = excluded.quantity,
			period_end = excluded.period_end, end_action = excluded.end_action, end_at = excluded.end_at, updated = excluded.updated`,
		sub.id, account, sub.customer, sub.status, sub.price, sub.plan, sub.cycle, sub.quantity, nullTime(sub.periodEnd),
		sub.endAction, nullTime(sub.endAt), sub.updated.UnixMilli(), now.Unix()); err != nil {
		return ch, err
	}
	if account.Valid {
		if ch.before, ch.after, err = s.derivePlan(tx, account.Int64, sub.plan, perPhone); err != nil {
			return ch, err
		}
	}
	return ch, tx.Commit()
}

// derivePlan sets an account's plan from its live subscriptions: the one that serves the most
// phones. With none, an account on the plan of the subscription that just ended (changed) goes back
// to the first plan; one whose plan the operator set by hand keeps it.
func (s *store) derivePlan(tx *sql.Tx, id int64, changed, perPhone string) (string, string, error) {
	var cur string
	var curLimit sql.NullInt64
	if err := tx.QueryRow(`SELECT plan, phone_limit FROM accounts WHERE id = ?`, id).Scan(&cur, &curLimit); err != nil {
		return "", "", err
	}
	rows, err := tx.Query(`SELECT plan, quantity FROM subscriptions WHERE account = ? AND plan != '' AND status IN `+liveStatuses+`
		ORDER BY created, id`, id)
	if err != nil {
		return "", "", err
	}
	found, bestPlan, bestPhones := false, "", 0
	for rows.Next() {
		var name string
		var quantity int
		if err := rows.Scan(&name, &quantity); err != nil {
			rows.Close()
			return "", "", err
		}
		if _, ok := s.plan(name); !ok {
			continue
		}
		phones := s.phonesOf(name)
		if name == perPhone {
			phones = quantity
		}
		if !found || morePhones(phones, bestPhones) {
			found, bestPlan, bestPhones = true, name, phones
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	plan, limit := cur, curLimit
	switch {
	case found:
		plan, limit = bestPlan, sql.NullInt64{}
		if bestPlan == perPhone {
			limit = sql.NullInt64{Int64: int64(bestPhones), Valid: true}
		}
	case changed != "" && cur == changed:
		plan, limit = s.plans[0].name, sql.NullInt64{}
	}
	before := planText(cur, curLimit, s)
	if plan == cur && limit == curLimit {
		return before, "", nil
	}
	if _, err := tx.Exec(`UPDATE accounts SET plan = ?, phone_limit = ?, over_since = NULL, warned = NULL WHERE id = ?`, plan, limit, id); err != nil {
		return "", "", err
	}
	return before, planText(plan, limit, s), nil
}

// morePhones: a serves more phones than b (0 is any number).
func morePhones(a, b int) bool {
	if a == 0 || b == 0 {
		return a == 0 && b != 0
	}
	return a > b
}

func planText(name string, limit sql.NullInt64, s *store) string {
	phones := s.phonesOf(name)
	if limit.Valid {
		phones = int(limit.Int64)
	}
	if phones == 0 {
		return name + " (any number of phones)"
	}
	return fmt.Sprintf("%s (%d phones)", name, phones)
}

const subscriptionColumns = `id, COALESCE(account, 0), customer, status, price, plan, cycle, quantity, period_end, end_action, end_at, updated, created`

// subscriptionFields are Scan's targets for subscriptionColumns.
func subscriptionFields(s *subscription) []any {
	return []any{&s.id, &s.account, &s.customer, &s.status, &s.price, &s.plan, &s.cycle, &s.quantity,
		scanTime{&s.periodEnd, false}, &s.endAction, scanTime{&s.endAt, false}, scanTime{&s.updated, true}, scanTime{&s.created, false}}
}

// scanTime scans a nullable unix time (ms: milliseconds) into a time.Time.
type scanTime struct {
	t  *time.Time
	ms bool
}

func (st scanTime) Scan(v any) error {
	var n sql.NullInt64
	if err := n.Scan(v); err != nil {
		return err
	}
	switch {
	case !n.Valid:
		*st.t = time.Time{}
	case st.ms:
		*st.t = time.UnixMilli(n.Int64)
	default:
		*st.t = time.Unix(n.Int64, 0)
	}
	return nil
}

// subscriptionsOf lists an account's subscriptions, live ones first, newest first.
func (s *store) subscriptionsOf(id int64) ([]subscription, error) {
	rows, err := s.db.Query(`SELECT `+subscriptionColumns+` FROM subscriptions WHERE account = ?
		ORDER BY status IN `+liveStatuses+` DESC, updated DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []subscription
	for rows.Next() {
		var sub subscription
		if err := rows.Scan(subscriptionFields(&sub)...); err != nil {
			return nil, err
		}
		list = append(list, sub)
	}
	return list, rows.Err()
}

// liveSubscriptions are an account's active, trialing or past-due subscriptions.
func liveSubscriptions(list []subscription) []subscription {
	var live []subscription
	for _, sub := range list {
		if sub.live() {
			live = append(live, sub)
		}
	}
	return live
}

// saveCheckout remembers a checkout the plans page made, so its subscription links to the account.
func (s *store) saveCheckout(txn string, id int64, plan string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO checkouts (txn, account, plan, created) VALUES (?, ?, ?, ?)`, txn, id, plan, now.Unix())
	return err
}

// newBillingLink makes a secret that opens the account's plans page until expires.
func (s *store) newBillingLink(id int64, expires time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	secret := randomSecret()
	_, err := s.db.Exec(`INSERT INTO billing_links (hash, account, expires) VALUES (?, ?, ?)`, hash(secret), id, expires.Unix())
	return secret, err
}

// billingLinkAccount is the account a plans-page link opens, or errNoAccount for an unknown or
// expired one.
func (s *store) billingLinkAccount(secret string, now time.Time) (int64, error) {
	var id, expires int64
	err := s.db.QueryRow(`SELECT account, expires FROM billing_links WHERE hash = ?`, hash(secret)).Scan(&id, &expires)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !now.Before(time.Unix(expires, 0))) {
		return 0, errNoAccount
	}
	return id, err
}

// billingEventRecord is one received notification, for "admin billing".
type billingEventRecord struct {
	id, kind, subscription string
	occurred, received     time.Time
}

func (s *store) billingEventsOf(id int64, limit int) ([]billingEventRecord, error) {
	rows, err := s.db.Query(`SELECT e.id, e.type, e.subscription, e.occurred, e.received FROM billing_events e
		JOIN subscriptions s ON s.id = e.subscription WHERE s.account = ? ORDER BY e.occurred DESC, e.received DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []billingEventRecord
	for rows.Next() {
		var e billingEventRecord
		var occurred, received int64
		if err := rows.Scan(&e.id, &e.kind, &e.subscription, &occurred, &received); err != nil {
			return nil, err
		}
		e.occurred, e.received = time.Unix(occurred, 0), time.Unix(received, 0)
		list = append(list, e)
	}
	return list, rows.Err()
}
