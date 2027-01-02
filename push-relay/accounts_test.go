package main

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type sentMail struct{ to, subject, body string }

type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
}

func (f *fakeMailer) send(to, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMail{to, subject, body})
	return nil
}

func (f *fakeMailer) all() []sentMail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentMail(nil), f.sent...)
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type accountHarness struct {
	*harness
	store  *store
	mailer *fakeMailer
	clock  *testClock
	logs   *syncBuffer
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var testPlans = []plan{{"free", 5}, {"unlimited", 0}}

func newAccountHarness(t *testing.T) *accountHarness {
	t.Helper()
	h := &accountHarness{harness: newHarness(t), mailer: &fakeMailer{}, logs: &syncBuffer{},
		clock: &testClock{t: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)}}
	st, err := openStore(t.TempDir(), testPlans)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.close() })
	h.store = st
	rl := h.relay
	rl.store, rl.mail, rl.now = st, h.mailer, h.clock.now
	rl.perKey = newLimiter(100, 300)
	rl.perSignup = newLimiter(5, 0.1)
	rl.perEmail = newLimiter(3, 0.05)
	rl.publicURL = "https://push.example.com"
	rl.log = log.New(h.logs, "", 0)
	return h
}

type answer struct {
	status int
	body   map[string]any
	header http.Header
	raw    string
}

func (h *accountHarness) call(method, path, key, body string, headers ...string) answer {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.server.URL+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	a := answer{status: resp.StatusCode, header: resp.Header, raw: string(data)}
	if strings.HasPrefix(resp.Header.Get("content-type"), "application/json") {
		if err := json.Unmarshal(data, &a.body); err != nil {
			h.t.Fatalf("%s %s: reply is not JSON: %q", method, path, data)
		}
	}
	return a
}

func (h *accountHarness) push(key string, fields map[string]any) answer {
	h.t.Helper()
	return h.call(http.MethodPost, "/v1/push", key, request(fields))
}

// register makes an account and returns its key and the confirmation link's secret.
func (h *accountHarness) register(email string) (string, string) {
	h.t.Helper()
	a := h.call(http.MethodPost, "/v1/accounts", "", fmt.Sprintf(`{"email":%q,"label":"Office PBX"}`, email))
	if a.status != 201 {
		h.t.Fatalf("register: %d %s", a.status, a.raw)
	}
	h.relay.mails.Wait()
	sent := h.mailer.all()
	return a.body["key"].(string), linkSecret(h.t, sent[len(sent)-1].body)
}

// confirm opens the emailed link's page, then presses its button.
func (h *accountHarness) confirm(secret string) answer {
	h.t.Helper()
	page := h.call(http.MethodGet, "/v1/confirm?t="+secret, "", "")
	if page.status != 200 {
		return page
	}
	if !strings.Contains(page.raw, `<form method="post" action="/v1/confirm">`) || !strings.Contains(page.raw, `value="`+secret+`"`) {
		h.t.Fatalf("the page has no Confirm button: %s", page.raw)
	}
	return h.call(http.MethodPost, "/v1/confirm", "", "t="+secret, "content-type", "application/x-www-form-urlencoded")
}

var linkRe = regexp.MustCompile(`https://push\.example\.com/v1/confirm\?t=([A-Za-z0-9_-]+)`)

func linkSecret(t *testing.T, body string) string {
	t.Helper()
	m := linkRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no confirmation link in %q", body)
	}
	return m[1]
}

func token(i int) string { return fmt.Sprintf("%064x", i+1) }

func TestRegisterConfirmAndPush(t *testing.T) {
	h := newAccountHarness(t)
	a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"admin@example.com","label":"Office PBX"}`)
	if a.status != 201 {
		t.Fatalf("register: %d %s", a.status, a.raw)
	}
	key, _ := a.body["key"].(string)
	if !strings.HasPrefix(key, "ssr_") || len(key) != 4+43 {
		t.Fatalf("key %q", key)
	}
	if a.body["plan"] != "free" || a.body["phoneLimit"] != 5.0 || a.body["emailSending"] != true || a.body["confirmBy"] != "2027-01-24" {
		t.Errorf("registration answer %s", a.raw)
	}
	h.relay.mails.Wait()
	sent := h.mailer.all()
	if len(sent) != 1 || sent[0].to != "admin@example.com" || !strings.Contains(sent[0].body, `"Office PBX"`) {
		t.Fatalf("emails %+v", sent)
	}
	secret := linkSecret(t, sent[0].body)

	// Not confirmed yet: pushes work, with a notice.
	status := h.call(http.MethodGet, "/v1/account", key, "")
	if status.status != 200 || status.body["confirmed"] != false || status.body["email"] != "admin@example.com" ||
		status.body["label"] != "Office PBX" || status.body["phones"] != 0.0 {
		t.Fatalf("account: %d %s", status.status, status.raw)
	}
	if notices, _ := status.body["notices"].([]any); len(notices) != 1 || !strings.Contains(notices[0].(string), "by 2027-01-24") {
		t.Errorf("notices %v", status.body["notices"])
	}
	if p := h.push(key, nil); p.status != 200 || !strings.Contains(p.header.Get("relay-notice"), "Confirm the relay account") {
		t.Fatalf("push: %d %s notice %q", p.status, p.raw, p.header.Get("relay-notice"))
	}
	if !strings.Contains(h.logs.String(), "account=1 type=call status=200") {
		t.Errorf("log should name the account: %s", h.logs)
	}
	if strings.Contains(h.logs.String(), "admin@example.com") {
		t.Errorf("log has the email: %s", h.logs)
	}

	// Opening the link (as mail scanners do) confirms nothing.
	opened := h.call(http.MethodGet, "/v1/confirm?t="+secret, "", "")
	if opened.status != 200 || !strings.Contains(opened.raw, "Confirm your email") {
		t.Fatalf("link page: %d %s", opened.status, opened.raw)
	}
	// Cloudflare would hide the address behind a script the page can't run.
	if !strings.Contains(opened.raw, "<!--email_off-->Confirm admin@example.com ") ||
		!strings.Contains(opened.header.Get("cache-control"), "no-transform") {
		t.Errorf("the address isn't kept from Cloudflare's obfuscation: %q %s", opened.header.Get("cache-control"), opened.raw)
	}
	if a := h.call(http.MethodGet, "/v1/account", key, ""); a.body["confirmed"] != false {
		t.Fatal("opening the link confirmed the account")
	}
	page := h.confirm(secret)
	if page.status != 200 || !strings.Contains(page.raw, "Email confirmed") || !strings.Contains(page.raw, "admin@example.com") {
		t.Fatalf("confirm: %d %s", page.status, page.raw)
	}
	if again := h.confirm(secret); again.status != 404 {
		t.Errorf("a used link: %d", again.status)
	}
	status = h.call(http.MethodGet, "/v1/account", key, "")
	if status.body["confirmed"] != true || status.body["phones"] != 1.0 || status.body["phoneLimit"] != 5.0 ||
		len(status.body["notices"].([]any)) != 0 {
		t.Errorf("after confirming: %s", status.raw)
	}
	if p := h.push(key, nil); p.status != 200 || p.header.Get("relay-notice") != "" {
		t.Errorf("confirmed push: %d notice %q", p.status, p.header.Get("relay-notice"))
	}
}

func TestLabelIsOptionalAndCleaned(t *testing.T) {
	h := newAccountHarness(t)
	a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"a@example.com","label":"  Main\u0007 office `+strings.Repeat("x", 80)+`"}`)
	if a.status != 201 {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	acct, _ := h.store.accountByKey(a.body["key"].(string), h.clock.now())
	if strings.ContainsRune(acct.label, 7) || len([]rune(acct.label)) != 64 || !strings.HasPrefix(acct.label, "Main office") {
		t.Errorf("label %q", acct.label)
	}
	if b := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"b@example.com"}`); b.status != 201 {
		t.Errorf("without a label: %d", b.status)
	}
}

func TestRegistrationIsValidatedAndLimited(t *testing.T) {
	h := newAccountHarness(t)
	for name, body := range map[string]string{
		"not an address": `{"email":"nobody"}`,
		"display name":   `{"email":"Admin <a@example.com>"}`,
		"no domain dot":  `{"email":"a@localhost"}`,
		"unknown field":  `{"email":"a@example.com","plan":"unlimited"}`,
		"not JSON":       `email=a@example.com`,
	} {
		if a := h.call(http.MethodPost, "/v1/accounts", "", body); a.status != 400 || !strings.HasPrefix(a.body["reason"].(string), "BadRequest") {
			t.Errorf("%s: %d %s", name, a.status, a.raw)
		}
	}
	// Three emails to one address an hour.
	for i := 0; i < 3; i++ {
		if a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"same@example.com"}`, "CF-Connecting-IP", fmt.Sprintf("198.51.100.%d", i)); a.status != 201 {
			t.Fatalf("registration %d: %d", i+1, a.status)
		}
	}
	if a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"SAME@example.com"}`, "CF-Connecting-IP", "198.51.100.9"); a.status != 429 {
		t.Errorf("fourth to one address: %d", a.status)
	}
	// Five registrations from one address at once.
	for i := 0; i < 5; i++ {
		h.call(http.MethodPost, "/v1/accounts", "", fmt.Sprintf(`{"email":"a%d@example.com"}`, i), "CF-Connecting-IP", "203.0.113.5")
	}
	if a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"a9@example.com"}`, "CF-Connecting-IP", "203.0.113.5"); a.status != 429 {
		t.Errorf("sixth from one address: %d", a.status)
	}
}

func TestKeylessPushes(t *testing.T) {
	h := newAccountHarness(t)
	if p := h.push("", nil); p.status != 200 || p.header.Get("relay-notice") != "" {
		t.Fatalf("no cut-off date: %d notice %q", p.status, p.header.Get("relay-notice"))
	}
	h.relay.keylessUntil = time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)
	p := h.push("", nil)
	if p.status != 200 || !strings.Contains(p.header.Get("relay-notice"), "from 2027-04-01 it can't wake phones") {
		t.Fatalf("before the cut-off: %d notice %q", p.status, p.header.Get("relay-notice"))
	}
	if !strings.Contains(h.logs.String(), "account=- type=call status=200") {
		t.Errorf("log: %s", h.logs)
	}
	h.clock.advance(81 * 24 * time.Hour) // 2027-04-01 12:00
	calls := len(h.prod.calls)
	if p := h.push("", nil); p.status != 401 || p.body["reason"] != "KeyRequired" || p.header.Get("relay-notice") == "" {
		t.Fatalf("after the cut-off: %d %s", p.status, p.raw)
	}
	if len(h.prod.calls) != calls {
		t.Error("a refused push reached APNs")
	}
	if !strings.Contains(h.logs.String(), "status=401 reason=KeyRequired") {
		t.Errorf("refusal not logged: %s", h.logs)
	}
	key, _ := h.register("a@example.com")
	if p := h.push(key, nil); p.status != 200 {
		t.Errorf("with a key after the cut-off: %d %s", p.status, p.raw)
	}
}

func TestBadKeyIsRefusedEvenWhileKeylessWorks(t *testing.T) {
	h := newAccountHarness(t)
	for _, key := range []string{"ssr_" + strings.Repeat("A", 43), "not-a-key"} {
		if p := h.push(key, nil); p.status != 401 || p.body["reason"] != "BadKey" {
			t.Errorf("key %q: %d %s", key, p.status, p.raw)
		}
		if a := h.call(http.MethodGet, "/v1/account", key, ""); a.status != 401 || a.body["reason"] != "BadKey" {
			t.Errorf("account with key %q: %d", key, a.status)
		}
	}
	if a := h.call(http.MethodGet, "/v1/account", "", ""); a.status != 401 || a.body["reason"] != "KeyRequired" {
		t.Errorf("account without a key: %d %s", a.status, a.raw)
	}
	if len(h.prod.calls) != 0 {
		t.Error("a push with a bad key reached APNs")
	}
}

func TestUnconfirmedAccountStopsAfter14Days(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("a@example.com")
	h.clock.advance(13 * 24 * time.Hour)
	if p := h.push(key, nil); p.status != 200 {
		t.Fatalf("day 13: %d", p.status)
	}
	h.clock.advance(2 * 24 * time.Hour)
	p := h.push(key, nil)
	if p.status != 403 || p.body["reason"] != "EmailNotConfirmed" || !strings.Contains(p.header.Get("relay-notice"), "isn't confirmed") {
		t.Fatalf("day 15: %d %s %q", p.status, p.raw, p.header.Get("relay-notice"))
	}
	// Resend: a new link; the first one stops working.
	if a := h.call(http.MethodPost, "/v1/account/email", key, `{"email":"a@example.com"}`); a.status != 200 || a.body["emailSending"] != true {
		t.Fatalf("resend: %d %s", a.status, a.raw)
	}
	h.relay.mails.Wait()
	sent := h.mailer.all()
	fresh := linkSecret(t, sent[len(sent)-1].body)
	if a := h.confirm(secret); a.status != 404 {
		t.Errorf("the replaced link: %d", a.status)
	}
	if a := h.confirm(fresh); a.status != 200 {
		t.Fatalf("the new link: %d", a.status)
	}
	if p := h.push(key, nil); p.status != 200 {
		t.Errorf("once confirmed: %d", p.status)
	}
}

func TestLinksExpire(t *testing.T) {
	h := newAccountHarness(t)
	_, secret := h.register("a@example.com")
	h.clock.advance(31 * 24 * time.Hour)
	if a := h.confirm(secret); a.status != 404 || !strings.Contains(a.raw, "Resend") {
		t.Errorf("a 31-day-old link: %d", a.status)
	}
}

func TestChangeEmail(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("old@example.com")
	h.confirm(secret)
	if a := h.call(http.MethodPost, "/v1/account/email", key, `{"email":"new@example.com"}`); a.status != 200 {
		t.Fatalf("change: %d %s", a.status, a.raw)
	}
	h.relay.mails.Wait()
	sent := h.mailer.all()
	if last := sent[len(sent)-1]; last.to != "new@example.com" {
		t.Fatalf("link sent to %s", last.to)
	}
	// The account keeps the confirmed old address until the new one is confirmed.
	if a := h.call(http.MethodGet, "/v1/account", key, ""); a.body["email"] != "old@example.com" || a.body["confirmed"] != true {
		t.Errorf("before confirming: %s", a.raw)
	}
	h.confirm(linkSecret(t, sent[len(sent)-1].body))
	if a := h.call(http.MethodGet, "/v1/account", key, ""); a.body["email"] != "new@example.com" || a.body["confirmed"] != true {
		t.Errorf("after confirming: %s", a.raw)
	}
	if a := h.call(http.MethodPost, "/v1/account/email", key, `{"email":"nope"}`); a.status != 400 {
		t.Errorf("bad address: %d", a.status)
	}
}

func TestNewKeyAndDelete(t *testing.T) {
	h := newAccountHarness(t)
	oldKey, _ := h.register("a@example.com")
	a := h.call(http.MethodPost, "/v1/account/key", oldKey, "")
	newKey, _ := a.body["key"].(string)
	if a.status != 200 || !strings.HasPrefix(newKey, "ssr_") || newKey == oldKey {
		t.Fatalf("new key: %d %s", a.status, a.raw)
	}
	if p := h.push(oldKey, nil); p.status != 401 || p.body["reason"] != "BadKey" {
		t.Errorf("old key: %d", p.status)
	}
	if p := h.push(newKey, nil); p.status != 200 {
		t.Errorf("new key: %d", p.status)
	}
	if d := h.call(http.MethodDelete, "/v1/account", newKey, ""); d.status != 200 {
		t.Fatalf("delete: %d", d.status)
	}
	if p := h.push(newKey, nil); p.status != 401 || p.body["reason"] != "BadKey" {
		t.Errorf("after delete: %d", p.status)
	}
	if list, _ := h.store.accounts(h.clock.now()); len(list) != 0 {
		t.Errorf("%d accounts left", len(list))
	}
}

func TestSuspendedAccount(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	h.store.setSuspended(1, true)
	if p := h.push(key, nil); p.status != 403 || p.body["reason"] != "Suspended" {
		t.Errorf("suspended: %d %s", p.status, p.raw)
	}
	h.store.setSuspended(1, false)
	if p := h.push(key, nil); p.status != 200 {
		t.Errorf("resumed: %d", p.status)
	}
}

func TestFreePlanServesFivePhones(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("a@example.com")
	h.confirm(secret)
	for i := 0; i < 5; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 || p.header.Get("relay-notice") != "" {
			t.Fatalf("phone %d: %d %q", i+1, p.status, p.header.Get("relay-notice"))
		}
		h.clock.advance(time.Minute)
	}
	// A sixth phone rings for 14 days, with notices and one email.
	p := h.push(key, map[string]any{"token": token(5)})
	if p.status != 200 || !strings.Contains(p.header.Get("relay-notice"), "6 phones, and the free plan covers 5: from 2027-01-24") {
		t.Fatalf("sixth phone: %d %q", p.status, p.header.Get("relay-notice"))
	}
	h.push(key, map[string]any{"token": token(5), "type": "cancel"})
	h.relay.mails.Wait()
	sent := h.mailer.all()
	if len(sent) != 2 || !strings.Contains(sent[1].body, "6 phones") || !strings.Contains(sent[1].body, "24 January 2027") ||
		!strings.Contains(sent[1].body, "ask\nfor a larger plan: https://www.simplesipphone.app/support/") {
		t.Fatalf("over-limit email: %+v", sent)
	}
	if a, _ := h.store.accountByID(1, h.clock.now()); a.warned.IsZero() {
		t.Error("warned not recorded")
	}
	status := h.call(http.MethodGet, "/v1/account", key, "")
	if status.body["phones"] != 6.0 || status.body["graceUntil"] != "2027-01-24" {
		t.Errorf("account: %s", status.raw)
	}

	// After the grace, only the sixth is refused; the first five keep ringing.
	h.clock.advance(15 * 24 * time.Hour)
	for i := 0; i < 5; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 {
			t.Errorf("phone %d after the grace: %d %s", i+1, p.status, p.raw)
		}
	}
	calls := len(h.prod.calls)
	p = h.push(key, map[string]any{"token": token(5)})
	if p.status != 402 || p.body["reason"] != "PlanLimit" || !strings.Contains(p.header.Get("relay-notice"), "only the first 5 ring") {
		t.Fatalf("sixth after the grace: %d %s %q", p.status, p.raw, p.header.Get("relay-notice"))
	}
	if len(h.prod.calls) != calls {
		t.Error("a PlanLimit push reached APNs")
	}

	// One of the five was removed from its phone: APNs says so, and the sixth takes its place.
	h.prod.answer(410, "Unregistered")
	if p := h.push(key, map[string]any{"token": token(2)}); p.status != 410 {
		t.Fatalf("removed phone: %d", p.status)
	}
	if p := h.push(key, map[string]any{"token": token(5)}); p.status != 200 || p.header.Get("relay-notice") != "" {
		t.Errorf("sixth, now fifth: %d %q", p.status, p.header.Get("relay-notice"))
	}
	if a, _ := h.store.accountByID(1, h.clock.now()); !a.overSince.IsZero() || !a.warned.IsZero() || a.phones != 5 {
		t.Errorf("back within the plan: %+v", a)
	}
}

func TestLargerPlanLiftsTheLimit(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("a@example.com")
	h.confirm(secret)
	for i := 0; i < 6; i++ {
		h.push(key, map[string]any{"token": token(i)})
	}
	h.clock.advance(15 * 24 * time.Hour)
	if p := h.push(key, map[string]any{"token": token(5)}); p.status != 402 {
		t.Fatalf("sixth: %d", p.status)
	}
	if err := h.store.setPlan(1, "unlimited", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 || p.header.Get("relay-notice") != "" {
			t.Errorf("phone %d on unlimited: %d %q", i+1, p.status, p.header.Get("relay-notice"))
		}
	}
	if err := h.store.setPlan(1, "huge", 0); err != errBadPlan {
		t.Errorf("unknown plan: %v", err)
	}
}

func TestUnconfirmedAccountsGetNoLimitEmail(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	for i := 0; i < 6; i++ {
		h.push(key, map[string]any{"token": token(i)})
	}
	h.relay.mails.Wait()
	if sent := h.mailer.all(); len(sent) != 1 {
		t.Errorf("%d emails to an unconfirmed address, want only the confirmation", len(sent))
	}
}

func TestPhonesCountFor30Days(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	for i := 0; i < 5; i++ {
		h.push(key, map[string]any{"token": token(i)})
	}
	h.clock.advance(31 * 24 * time.Hour)
	h.store.setConfirmed(1, h.clock.now())
	// The old five no longer count: five new phones fit, with no notice.
	for i := 5; i < 10; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 || p.header.Get("relay-notice") != "" {
			t.Errorf("new phone %d: %d %q", i+1, p.status, p.header.Get("relay-notice"))
		}
	}
	// A phone back after 30 days away joins the end of the queue: it's the sixth now.
	if p := h.push(key, map[string]any{"token": token(0)}); p.status != 200 || !strings.Contains(p.header.Get("relay-notice"), "6 phones") {
		t.Errorf("returning phone: %d %q", p.status, p.header.Get("relay-notice"))
	}
	h.clock.advance(15 * 24 * time.Hour)
	if p := h.push(key, map[string]any{"token": token(0)}); p.status != 402 {
		t.Errorf("returning phone after the grace: %d", p.status)
	}
}

func TestFCMPhonesCountToo(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	android := map[string]any{"provider": "fcm", "token": testFCMToken, "environment": nil, "project": testProject}

	// A relay without Firebase can't wake the phone, so it doesn't count.
	h.relay.fcm = nil
	if p := h.push(key, android); p.status != 503 || p.body["reason"] != "FCMNotConfigured" {
		t.Fatalf("fcm without a service account: %d %s", p.status, p.raw)
	}
	if phones, _ := h.store.phonesOfAccount(1); len(phones) != 0 {
		t.Errorf("a phone the relay can't wake was counted: %+v", phones)
	}

	_, h.relay.fcm = fakeFCM(t)
	if p := h.push(key, android); p.status != 200 {
		t.Fatalf("fcm push: %d %s", p.status, p.raw)
	}
	phones, _ := h.store.phonesOfAccount(1)
	if len(phones) != 1 || phones[0].provider != "fcm" {
		t.Errorf("phones %+v", phones)
	}
}

func TestPerKeyLimitIsSeparateFromTheAddress(t *testing.T) {
	h := newAccountHarness(t)
	h.relay.perClient = newLimiter(1, 1)
	h.relay.perKey = newLimiter(2, 1)
	keyA, _ := h.register("a@example.com")
	keyB, _ := h.register("b@example.com")
	// Two PBXs behind one address: each has its own limit.
	for _, key := range []string{keyA, keyA, keyB, keyB} {
		if p := h.push(key, map[string]any{"token": token(len(key))}); p.status != 200 {
			t.Fatalf("push: %d %s", p.status, p.raw)
		}
	}
	if p := h.push(keyA, nil); p.status != 429 {
		t.Errorf("third from A: %d", p.status)
	}
}

func TestInfo(t *testing.T) {
	h := newAccountHarness(t)
	h.relay.keylessUntil = time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)
	a := h.call(http.MethodGet, "/v1/info", "", "")
	plan, _ := a.body["signupPlan"].(map[string]any)
	if a.status != 200 || a.body["accounts"] != true || a.body["keylessUntil"] != "2027-04-01" || plan["name"] != "free" || plan["phoneLimit"] != 5.0 {
		t.Errorf("info: %s", a.raw)
	}
	plain := newHarness(t)
	resp, err := http.Get(plain.server.URL + "/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.TrimSpace(string(body)) != `{"accounts":false}` {
		t.Errorf("info without accounts: %s", body)
	}
}

func TestWithoutAccountsKeysAreIgnored(t *testing.T) {
	h := newHarness(t)
	if status, reason := h.post(request(nil), "authorization", "Bearer ssr_whatever"); status != 200 {
		t.Errorf("accounts off: %d %q", status, reason)
	}
	resp, _ := http.Post(h.server.URL+"/v1/accounts", "application/json", strings.NewReader(`{"email":"a@example.com"}`))
	if resp.StatusCode != 503 {
		t.Errorf("register with accounts off: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestTidy(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("used@example.com")
	h.confirm(secret)
	h.register("unused@example.com")
	h.push(key, map[string]any{"token": token(1)})
	h.clock.advance(100 * 24 * time.Hour)
	h.push(key, map[string]any{"token": token(2)})
	if err := h.store.tidy(h.clock.now()); err != nil {
		t.Fatal(err)
	}
	phones, _ := h.store.phonesOfAccount(1)
	if len(phones) != 1 {
		t.Errorf("%d phones after 100 days, want the one seen today", len(phones))
	}
	var links int
	h.store.db.QueryRow(`SELECT COUNT(*) FROM email_links`).Scan(&links)
	if links != 0 {
		t.Errorf("%d old links left", links)
	}
	h.clock.advance(300 * 24 * time.Hour)
	h.store.tidy(h.clock.now())
	list, _ := h.store.accounts(h.clock.now())
	if len(list) != 1 || list[0].email != "used@example.com" {
		t.Errorf("accounts after a year: %+v", list)
	}
}

func TestStoreKeepsOnlyHashes(t *testing.T) {
	h := newAccountHarness(t)
	key, secret := h.register("a@example.com")
	h.push(key, nil)
	var dump strings.Builder
	for _, q := range []string{`SELECT hash FROM keys`, `SELECT token FROM phones`, `SELECT hash FROM email_links`} {
		rows, _ := h.store.db.Query(q)
		for rows.Next() {
			var v string
			rows.Scan(&v)
			dump.WriteString(v + "\n")
		}
		rows.Close()
	}
	for _, secretValue := range []string{key, strings.TrimPrefix(key, "ssr_"), testToken, secret} {
		if strings.Contains(dump.String(), secretValue) {
			t.Errorf("the database holds %q in the clear", secretValue)
		}
	}
}

func TestParsePlans(t *testing.T) {
	plans, err := parsePlans(" free:5, small:10 ,unlimited:0")
	if err != nil || len(plans) != 3 || plans[0] != (plan{"free", 5}) || plans[2] != (plan{"unlimited", 0}) {
		t.Errorf("%v %v", plans, err)
	}
	for _, bad := range []string{"", "free", "free:-1", "free:x", ":5", "free:5,free:6"} {
		if _, err := parsePlans(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLoadAccountConfig(t *testing.T) {
	t.Setenv("KEYLESS_UNTIL", "2027-06-30")
	t.Setenv("PLANS", "")
	c, err := loadAccountConfig()
	if err != nil || !c.keylessUntil.Equal(time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC)) || len(c.plans) != 2 || c.plans[0] != (plan{"free", 5}) {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("KEYLESS_UNTIL", "30/06/2027")
	if _, err := loadAccountConfig(); err == nil {
		t.Error("a bad date was accepted")
	}
	t.Setenv("KEYLESS_UNTIL", "")
	t.Setenv("SMTP_HOST", "smtp.example.com")
	if _, err := loadAccountConfig(); err == nil {
		t.Error("SMTP without MAIL_FROM and PUBLIC_URL was accepted")
	}
	t.Setenv("MAIL_FROM", "SipPhone relay <relay@example.com>")
	t.Setenv("PUBLIC_URL", "http://push.example.com")
	if _, err := loadAccountConfig(); err == nil {
		t.Error("an http:// PUBLIC_URL was accepted")
	}
	t.Setenv("PUBLIC_URL", "https://push.example.com/")
	if c, err := loadAccountConfig(); err != nil || c.publicURL != "https://push.example.com" {
		t.Errorf("%+v %v", c, err)
	}
}

func TestAdminCommands(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	h.push(key, nil)
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := admin(h.store, adminEnv{dataDir: dir, emails: true}, args, &out, h.clock.now()); err != nil {
			t.Fatalf("admin %v: %v", args, err)
		}
		return out.String()
	}
	fails := func(args ...string) {
		t.Helper()
		if err := admin(h.store, adminEnv{dataDir: dir, emails: true}, args, io.Discard, h.clock.now()); err == nil {
			t.Errorf("admin %v should fail", args)
		}
	}
	if out := run("list"); !strings.Contains(out, "a@example.com") || !strings.Contains(out, "Office PBX") || !strings.Contains(out, "1/5") {
		t.Errorf("list:\n%s", out)
	}
	run("confirm", "1")
	run("note", "1", "paid", "by", "invoice")
	run("plan", "1", "unlimited")
	out := run("show", "#1")
	for _, want := range []string{"plan       unlimited", "note       paid by invoice", "apns", "confirmed  2027-01-10"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	fails("plan", "1", "huge")
	fails("show", "99")
	fails("show", "x")
	fails("frobnicate")

	run("suspend", "1")
	if p := h.push(key, nil); p.status != 403 {
		t.Errorf("suspended: %d", p.status)
	}
	run("resume", "1")
	out = run("newkey", "1")
	newKey := regexp.MustCompile(`ssr_[A-Za-z0-9_-]{43}`).FindString(out)
	if p := h.push(newKey, nil); newKey == "" || p.status != 200 {
		t.Errorf("newkey %q: %d", out, p.status)
	}

	out = run("create", "review@example.com", "unlimited", "App Review")
	reviewKey := regexp.MustCompile(`ssr_[A-Za-z0-9_-]{43}`).FindString(out)
	if a := h.call(http.MethodGet, "/v1/account", reviewKey, ""); a.body["plan"] != "unlimited" || a.body["confirmed"] != true || a.body["label"] != "App Review" {
		t.Errorf("created: %s", a.raw)
	}
	fails("create", "not-an-email")
	fails("create", "x@example.com", "huge")

	var backup bytes.Buffer
	if err := admin(h.store, adminEnv{dataDir: dir, emails: true}, []string{"backup"}, &backup, h.clock.now()); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(backup.Bytes(), []byte("SQLite format 3\x00")) {
		t.Error("backup isn't a SQLite database")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "backup-*")); len(left) != 0 {
		t.Errorf("backup left %v", left)
	}
	copyDir := t.TempDir()
	os.WriteFile(filepath.Join(copyDir, "relay.db"), backup.Bytes(), 0o600)
	restored, err := openStore(copyDir, testPlans)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := restored.accounts(h.clock.now()); len(list) != 2 {
		t.Errorf("the backup has %d accounts", len(list))
	}
	restored.close()

	run("delete", "1")
	if p := h.push(newKey, nil); p.status != 401 {
		t.Errorf("deleted: %d", p.status)
	}
	fails("delete", "1")
}

func TestMessageFormat(t *testing.T) {
	from := mail.Address{Name: "SipPhone relay", Address: "relay@example.com"}
	msg := string(message(from, "a@example.com", "Hello", "line one\nline two\n", time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)))
	for _, want := range []string{"From: \"SipPhone relay\" <relay@example.com>\r\n", "To: a@example.com\r\n", "Subject: Hello\r\n",
		"Date: Sat, 02 Jan 2027 03:04:05 +0000\r\n", "@example.com>\r\n", "Auto-Submitted: auto-generated\r\n\r\nline one\r\nline two\r\n"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(strings.ReplaceAll(msg, "\r\n", ""), "\n") {
		t.Error("a bare newline in the message")
	}
}

// fakeSMTP is just enough of a mail server for net/smtp: STARTTLS (if offered), AUTH PLAIN, one message.
type fakeSMTP struct {
	addr     string
	certPool *x509.CertPool
	mu       sync.Mutex
	got      []string // commands, then the message
}

func newFakeSMTP(t *testing.T, offerTLS bool) *fakeSMTP {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeSMTP{addr: ln.Addr().String(), certPool: pool}
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		say := func(s string) { rw.WriteString(s + "\r\n"); rw.Flush() }
		say("220 localhost ready")
		secure := false
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			f.mu.Lock()
			f.got = append(f.got, line)
			f.mu.Unlock()
			cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
			switch {
			case cmd == "EHLO":
				if offerTLS && !secure {
					say("250-localhost\r\n250 STARTTLS")
				} else {
					say("250-localhost\r\n250 AUTH PLAIN")
				}
			case cmd == "STARTTLS":
				say("220 go ahead")
				tconn := tls.Server(conn, tlsConfig)
				if tconn.Handshake() != nil {
					return
				}
				conn, secure = tconn, true
				rw = bufio.NewReadWriter(bufio.NewReader(tconn), bufio.NewWriter(tconn))
			case cmd == "AUTH":
				say("235 ok")
			case cmd == "MAIL" || cmd == "RCPT":
				say("250 ok")
			case cmd == "DATA":
				say("354 go on")
				var msg strings.Builder
				for {
					l, err := rw.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					msg.WriteString(l)
				}
				f.mu.Lock()
				f.got = append(f.got, msg.String())
				f.mu.Unlock()
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("502 no")
			}
		}
	}()
	return f
}

func TestSMTPUsesSTARTTLSAndSends(t *testing.T) {
	srv := newFakeSMTP(t, true)
	_, port, _ := net.SplitHostPort(srv.addr)
	m, err := newSMTPMailer("localhost", port, "user", "secret", "SipPhone relay <relay@example.com>")
	if err != nil {
		t.Fatal(err)
	}
	m.rootCAs = srv.certPool
	if err := m.send("admin@example.com", "Confirm", "Hello\n"); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	all := strings.Join(srv.got, "\n")
	for _, want := range []string{"STARTTLS", "AUTH PLAIN", "MAIL FROM:<relay@example.com>", "RCPT TO:<admin@example.com>", "Subject: Confirm", "Hello\r\n"} {
		if !strings.Contains(all, want) {
			t.Errorf("the server didn't get %q:\n%s", want, all)
		}
	}
	if i, j := strings.Index(all, "STARTTLS"), strings.Index(all, "AUTH"); j < i {
		t.Error("the password went out before TLS")
	}
}

func TestSMTPRefusesPlainText(t *testing.T) {
	srv := newFakeSMTP(t, false)
	_, port, _ := net.SplitHostPort(srv.addr)
	m, _ := newSMTPMailer("localhost", port, "user", "secret", "relay@example.com")
	if err := m.send("admin@example.com", "Confirm", "Hello\n"); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("got %v, want a refusal to send without TLS", err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, line := range srv.got {
		if strings.HasPrefix(line, "AUTH") || strings.HasPrefix(line, "MAIL") {
			t.Errorf("sent %q without TLS", line)
		}
	}
}

func TestStorageErrorsDontCostCalls(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	h.relay.keylessUntil = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) // already past
	h.store.db.Close()
	if p := h.push(key, nil); p.status != 200 {
		t.Errorf("with a key and a broken database: %d %s", p.status, p.raw)
	}
	if !strings.Contains(h.logs.String(), "push sent without account checks") {
		t.Errorf("not logged: %s", h.logs)
	}
	if a := h.call(http.MethodPost, "/v1/confirm", "", "t=whatever", "content-type", "application/x-www-form-urlencoded"); a.status != 503 {
		t.Errorf("confirm with a broken database: %d", a.status)
	}
}

func TestUnknownLinkIsRefused(t *testing.T) {
	h := newAccountHarness(t)
	if a := h.call(http.MethodPost, "/v1/confirm", "", "t=nope", "content-type", "application/x-www-form-urlencoded"); a.status != 404 {
		t.Errorf("unknown link: %d", a.status)
	}
	if a := h.call(http.MethodGet, "/v1/confirm?t=<script>", "", ""); a.status != 404 || strings.Contains(a.raw, "<script>") {
		t.Errorf("unknown link page: %d %s", a.status, a.raw)
	}
}

func TestNoticeWithoutEmail(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	h.relay.mail = nil
	p := h.push(key, nil)
	if notice := p.header.Get("relay-notice"); !strings.Contains(notice, "sends no email: ask its operator to confirm it by 2027-01-24") {
		t.Errorf("notice %q", notice)
	}
	if a := h.call(http.MethodPost, "/v1/accounts", "", `{"email":"b@example.com"}`); a.body["emailSending"] != false {
		t.Errorf("without SMTP: %s", a.raw)
	}
}
