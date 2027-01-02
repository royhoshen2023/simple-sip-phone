package main

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func date(s string) time.Time {
	t, err := time.Parse(dateFormat, s)
	if err != nil {
		panic(err)
	}
	return t
}

// A database made by the relay before access dates (user_version 0) gets the new columns and tables,
// and keeps its accounts.
func TestMigrationKeepsAnEarlierDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO accounts (email, label, plan, created, confirmed) VALUES ('old@example.com', 'Old PBX', 'unlimited', 1798000000, 1798000000)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := openStore(dir, testPlans)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	st.db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if version != len(migrations) {
		t.Errorf("user_version %d", version)
	}
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	a, err := st.accountByID(1, now)
	if err != nil || a.email != "old@example.com" || a.plan != "unlimited" || !a.accessUntil.IsZero() {
		t.Fatalf("the old account: %+v %v", a, err)
	}
	if err := st.setAccessUntil(1, date("2027-03-31")); err != nil {
		t.Fatal(err)
	}
	if err := st.countPush(1, delivered, now); err != nil {
		t.Fatal(err)
	}
	st.close()

	// Opening it again changes nothing.
	st, err = openStore(dir, testPlans)
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if a, _ := st.accountByID(1, now); !a.accessUntil.Equal(date("2027-03-31")) {
		t.Errorf("access date after reopening: %v", a.accessUntil)
	}
}

func TestAccessDate(t *testing.T) {
	h := newAccountHarness(t) // 2027-01-10 12:00 UTC
	key, secret := h.register("admin@example.com")
	h.confirm(secret)
	if err := h.store.setPlan(1, "unlimited"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 {
			t.Fatalf("phone %d on unlimited: %d", i, p.status)
		}
	}
	if err := h.store.setAccessUntil(1, date("2027-01-31")); err != nil {
		t.Fatal(err)
	}

	// More than 14 days to go: no notice, no email.
	a := h.call(http.MethodGet, "/v1/account", key, "")
	if a.body["plan"] != "unlimited" || a.body["accessUntil"] != "2027-01-31" || a.body["planAfter"] != "free" || len(a.body["notices"].([]any)) != 0 {
		t.Fatalf("before the warning: %s", a.raw)
	}
	h.relay.remindAccessEnding()
	h.relay.mails.Wait()
	if n := len(h.mailer.all()); n != 1 { // the confirmation only
		t.Fatalf("emails before the warning: %d", n)
	}

	// 14 days before the end (the end of 31 January): a notice, and one email.
	h.clock.advance(8 * 24 * time.Hour) // 2027-01-18 12:00
	a = h.call(http.MethodGet, "/v1/account", key, "")
	notices := a.body["notices"].([]any)
	if len(notices) != 1 || !strings.Contains(notices[0].(string), "ends on 2027-01-31: from 2027-02-01 the free plan applies, which covers 5 phones") {
		t.Fatalf("notices: %v", notices)
	}
	if p := h.push(key, map[string]any{"token": token(0)}); !strings.Contains(p.header.Get("relay-notice"), "ends on 2027-01-31") {
		t.Errorf("push notice %q", p.header.Get("relay-notice"))
	}
	h.relay.remindAccessEnding()
	h.relay.remindAccessEnding()
	h.relay.mails.Wait()
	sent := h.mailer.all()
	if len(sent) != 2 || sent[1].to != "admin@example.com" || !strings.Contains(sent[1].body, "until 31 January 2027") ||
		!strings.Contains(sent[1].body, "From 1 February 2027 it's on the free plan, which covers 5 phones") {
		t.Fatalf("reminder: %+v", sent)
	}

	// A new date gets its own reminder.
	if err := h.store.setAccessUntil(1, date("2027-01-25")); err != nil {
		t.Fatal(err)
	}
	h.relay.remindAccessEnding()
	h.relay.mails.Wait()
	if n := len(h.mailer.all()); n != 3 {
		t.Errorf("emails after a new date: %d", n)
	}

	// From the day after: the free plan, with the usual grace for the phones beyond 5.
	h.clock.t = time.Date(2027, 1, 26, 0, 0, 0, 0, time.UTC)
	a = h.call(http.MethodGet, "/v1/account", key, "")
	if a.body["plan"] != "free" || a.body["phoneLimit"] != 5.0 {
		t.Fatalf("after the date: %s", a.raw)
	}
	for i := 0; i < 7; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 {
			t.Errorf("phone %d in the grace: %d", i, p.status)
		}
	}
	h.clock.advance(15 * 24 * time.Hour)
	if p := h.push(key, map[string]any{"token": token(6)}); p.status != 402 {
		t.Errorf("7th phone after the grace: %d", p.status)
	}
	if p := h.push(key, map[string]any{"token": token(0)}); p.status != 200 {
		t.Errorf("1st phone: %d", p.status)
	}

	// No date: its own plan again.
	if err := h.store.setAccessUntil(1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if a := h.call(http.MethodGet, "/v1/account", key, ""); a.body["plan"] != "unlimited" || a.body["accessUntil"] != nil {
		t.Errorf("no date: %s", a.raw)
	}
}

func TestAccessDateNeedsAConfirmedAddressAndAnotherPlan(t *testing.T) {
	h := newAccountHarness(t)
	h.register("a@example.com") // unconfirmed
	_, secret := h.register("b@example.com")
	h.confirm(secret)
	h.store.setPlan(1, "unlimited")
	h.store.setAccessUntil(1, date("2027-01-15"))
	h.store.setAccessUntil(2, date("2027-01-15")) // free: the date changes nothing
	h.relay.remindAccessEnding()
	h.relay.mails.Wait()
	if n := len(h.mailer.all()); n != 2 { // the two confirmations
		t.Errorf("emails: %d", n)
	}
	b, _ := h.store.accountByID(2, h.clock.now())
	if b.accessEnding(h.clock.now()) || len(accountNotices(b, h.clock.now(), true)) != 0 {
		t.Error("a date on the free plan shouldn't warn")
	}
}

func TestAdminUntil(t *testing.T) {
	h := newAccountHarness(t)
	h.register("a@example.com")
	h.store.setPlan(1, "unlimited")
	var out strings.Builder
	if err := admin(h.store, t.TempDir(), true, []string{"until", "1", "2027-03-31"}, &out, h.clock.now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "from 2027-04-01 it has the plan free") {
		t.Errorf("until: %s", out.String())
	}
	out.Reset()
	admin(h.store, t.TempDir(), true, []string{"list"}, &out, h.clock.now())
	if !strings.Contains(out.String(), "UNTIL") || !strings.Contains(out.String(), "2027-03-31") {
		t.Errorf("list: %s", out.String())
	}
	out.Reset()
	admin(h.store, t.TempDir(), true, []string{"show", "1"}, &out, time.Date(2027, 4, 2, 0, 0, 0, 0, time.UTC))
	if !strings.Contains(out.String(), "the unlimited plan ended then, and the free plan applies") || !strings.Contains(out.String(), "plan       free") {
		t.Errorf("show after the date: %s", out.String())
	}
	for _, bad := range [][]string{{"until", "1", "31/03/2027"}, {"until", "9", "none"}} {
		if err := admin(h.store, t.TempDir(), true, bad, &out, h.clock.now()); err == nil {
			t.Errorf("%v should fail", bad)
		}
	}
	if err := admin(h.store, t.TempDir(), true, []string{"until", "1", "none"}, &out, h.clock.now()); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.store.accountByID(1, h.clock.now()); !a.accessUntil.IsZero() {
		t.Error("until none kept the date")
	}
}

func TestTidyKeepsAccountsWithAccessToCome(t *testing.T) {
	h := newAccountHarness(t)
	h.register("a@example.com")
	h.register("b@example.com")
	h.store.setPlan(1, "unlimited")
	h.store.setAccessUntil(1, date("2029-01-01"))
	h.store.countPush(1, delivered, h.clock.now())
	later := h.clock.now().Add(400 * 24 * time.Hour)
	if err := h.store.tidy(later); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.accountByID(1, later); err != nil {
		t.Errorf("an account with access to come was deleted: %v", err)
	}
	if _, err := h.store.accountByID(2, later); !errors.Is(err, errNoAccount) {
		t.Errorf("an unused account stayed: %v", err)
	}
	if days, _ := h.store.pushDays(-1, 400, later); sumTotal(days) != 0 {
		t.Error("push counts older than 90 days stayed")
	}
}

func sumTotal(days []dayCount) (n int) {
	for _, d := range days {
		n += d.total()
	}
	return n
}

func TestSavedCutoff(t *testing.T) {
	h := newAccountHarness(t) // 2027-01-10
	h.relay.keylessUntil = date("2027-06-30")
	if err := h.store.saveKeylessUntil(date("2027-01-10"), false); err != nil {
		t.Fatal(err)
	}
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["keylessUntil"] != "2027-01-10" {
		t.Errorf("info: %s", a.raw)
	}
	if p := h.push("", nil); p.status != 401 || p.body["reason"] != "KeyRequired" {
		t.Errorf("keyless push after the saved cut-off: %d %s", p.status, p.raw)
	}
	// Saved as no date: keyless pushes work, whatever KEYLESS_UNTIL says.
	h.store.saveKeylessUntil(time.Time{}, false)
	if p := h.push("", nil); p.status != 200 || p.header.Get("relay-notice") != "" {
		t.Errorf("no date: %d %q", p.status, p.header.Get("relay-notice"))
	}
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["keylessUntil"] != nil {
		t.Errorf("info with no date: %s", a.raw)
	}
	// Reset: KEYLESS_UNTIL again.
	h.store.saveKeylessUntil(time.Time{}, true)
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["keylessUntil"] != "2027-06-30" {
		t.Errorf("info after reset: %s", a.raw)
	}
}

func TestSavedPlans(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir, testPlans)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	st.createAccount("a@example.com", "", now) // free
	plans, _ := parsePlans("basic:3,free:5,unlimited:0")
	if err := st.savePlans(plans); err != nil {
		t.Fatal(err)
	}
	if st.plansNow()[0].name != "basic" {
		t.Errorf("registrations get %q", st.plansNow()[0].name)
	}
	id, _, _, _ := st.createAccount("b@example.com", "", now)
	if a, _ := st.accountByID(id, now); a.plan != "basic" || a.phoneLimit != 3 {
		t.Errorf("new account: %+v", a)
	}
	// free and basic are in use: they can't be dropped.
	without, _ := parsePlans("unlimited:0")
	var inUse *planInUseError
	if err := st.savePlans(without); !errors.As(err, &inUse) {
		t.Errorf("dropping plans in use: %v", err)
	}
	st.close()

	// Saved plans survive a restart.
	st, err = openStore(dir, testPlans)
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if !st.plansSaved() || planList(st.plansNow()) != planList(plans) {
		t.Errorf("after a restart: %s", planList(st.plansNow()))
	}
	// Back to PLANS, which has no basic: refused while an account is on it.
	if err := st.savePlans(nil); !errors.As(err, &inUse) || inUse.plan != "basic" {
		t.Errorf("reset with basic in use: %v", err)
	}
	st.setPlan(id, "free")
	if err := st.savePlans(nil); err != nil || st.plansSaved() {
		t.Errorf("reset: %v", err)
	}
}

func TestPushCounts(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("a@example.com")
	h.confirm(secret)
	h.push(key, nil)                            // delivered
	h.push("", nil)                             // delivered, without a key
	h.push("ssr_"+strings.Repeat("x", 43), nil) // refused: unknown key
	h.prod.answer(400, "BadDeviceToken")
	h.push(key, nil) // failed
	h.clock.advance(24 * time.Hour)
	h.push(key, map[string]any{"token": token(1)}) // delivered, the next day

	days, err := h.store.pushDays(1, 7, h.clock.now())
	if err != nil || len(days) != 7 {
		t.Fatalf("%v %v", days, err)
	}
	yesterday, today := days[5], days[6]
	if yesterday.delivered != 1 || yesterday.failed != 1 || yesterday.refused != 0 || today.delivered != 1 {
		t.Errorf("account 1: %+v %+v", yesterday, today)
	}
	if !today.day.Equal(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("today is %v", today.day)
	}
	keyless, _ := h.store.pushDays(0, 7, h.clock.now())
	if keyless[5].delivered != 1 || keyless[5].refused != 1 {
		t.Errorf("without a key: %+v", keyless[5])
	}
	if all, _ := h.store.pushDays(-1, 7, h.clock.now()); sumTotal(all) != 5 {
		t.Errorf("all: %d", sumTotal(all))
	}
	week, _ := h.store.pushesByAccount(7, h.clock.now())
	if week[1].total() != 3 || week[0].total() != 2 {
		t.Errorf("by account: %+v", week)
	}
	byProvider, _ := h.store.phonesByProvider(h.clock.now())
	if byProvider["apns"] != 1 { // the first phone's token was reported gone, so it was forgotten
		t.Errorf("phones by provider: %v", byProvider)
	}
	// Deleting the account deletes its counts.
	h.store.deleteAccount(1)
	if days, _ := h.store.pushDays(1, 7, h.clock.now()); sumTotal(days) != 0 {
		t.Error("counts stayed after deleting the account")
	}
}
