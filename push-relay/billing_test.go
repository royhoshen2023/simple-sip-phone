package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testWebhookSecret = "pdl_ntfset_01test_secret"
	testPaddleKey     = "pdl_sdbx_apikey_01test"
)

var (
	billingTestPlans = []plan{{"free", 5}, {"team", 15}, {"business", 50}, {"integrator", 50}, {"unlimited", 0}}
	testPrices       = []planPrice{
		{"team", "month", "pri_team_m"}, {"team", "year", "pri_team_y"},
		{"business", "month", "pri_biz_m"}, {"business", "year", "pri_biz_y"},
		{"integrator", "month", "pri_int_m"},
	}
)

type paddleRequest struct {
	method, path, auth string
	body               map[string]any
}

// fakePaddle answers the four API calls the relay makes.
type fakePaddle struct {
	mu       sync.Mutex
	clock    *testClock
	requests []paddleRequest
	txns     int
	patches  int
	subs     map[string]paddleSubscription // what PATCH changes
	fail     bool
}

func (f *fakePaddle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	f.requests = append(f.requests, paddleRequest{r.Method, r.URL.Path, r.Header.Get("authorization"), body})
	w.Header().Set("content-type", "application/json")
	if f.fail || r.Header.Get("authorization") != "Bearer "+testPaddleKey || r.Header.Get("paddle-version") != "1" {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"type":"api_error","code":"internal_error","detail":"Something went wrong."}}`)
		return
	}
	data := func(v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/prices/"):
		id := strings.TrimPrefix(r.URL.Path, "/prices/")
		amount := map[string]string{"pri_team_m": "900", "pri_team_y": "9000", "pri_biz_m": "2500", "pri_biz_y": "25000", "pri_int_m": "40"}[id]
		cycle, least, most := "month", 1, 1
		if strings.HasSuffix(id, "_y") {
			cycle = "year"
		}
		if id == "pri_int_m" {
			least, most = 50, 10000
		}
		data(map[string]any{"id": id, "status": "active", "billing_cycle": map[string]any{"interval": cycle, "frequency": 1},
			"unit_price": map[string]any{"amount": amount, "currency_code": "USD"}, "quantity": map[string]any{"minimum": least, "maximum": most}})
	case r.Method == http.MethodPost && r.URL.Path == "/transactions":
		f.txns++
		id := fmt.Sprintf("txn_%d", f.txns)
		data(map[string]any{"id": id, "status": "ready", "checkout": map[string]any{"url": "https://www.simplesipphone.app/pay/?_ptxn=" + id}})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/subscriptions/"):
		s, ok := f.subs[strings.TrimPrefix(r.URL.Path, "/subscriptions/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"type":"request_error","code":"not_found","detail":"Subscription not found."}}`)
			return
		}
		if items, ok := body["items"].([]any); ok {
			s.Items = nil
			for _, it := range items {
				m := it.(map[string]any)
				var item paddleItem
				item.Price.ID, item.Quantity = m["price_id"].(string), int(m["quantity"].(float64))
				s.Items = append(s.Items, item)
			}
			s.BillingCycle.Interval = map[bool]string{true: "year", false: "month"}[strings.HasSuffix(s.Items[0].Price.ID, "_y")]
		}
		if v, ok := body["scheduled_change"]; ok && v == nil {
			s.ScheduledChange = nil
		}
		f.patches++
		s.UpdatedAt = f.clock.now().Add(time.Duration(f.patches) * time.Minute)
		s.TransactionID = ""
		f.subs[s.ID] = s
		data(s)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/portal-sessions"):
		data(map[string]any{"id": "cpls_1", "urls": map[string]any{"general": map[string]any{"overview": "https://sandbox-customer-portal.paddle.com/cpl_1?action=overview&token=pga_x"}}})
	default:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"type":"request_error","code":"not_found","detail":"No route."}}`)
	}
}

func (f *fakePaddle) last() paddleRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

func (f *fakePaddle) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

type billingHarness struct {
	*accountHarness
	paddle *fakePaddle
	events int
	client *http.Client
}

func newBillingHarness(t *testing.T) *billingHarness {
	t.Helper()
	h := newAccountHarness(t)
	st, err := openStore(t.TempDir(), billingTestPlans)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.close() })
	h.store, h.relay.store = st, st
	fp := &fakePaddle{clock: h.clock, subs: map[string]paddleSubscription{}}
	srv := httptest.NewServer(fp)
	t.Cleanup(srv.Close)
	cfg := billingConfig{on: true, environment: "sandbox", apiKey: testPaddleKey, webhookSecret: testWebhookSecret, prices: testPrices, perPhone: "integrator"}
	h.relay.billing = newBilling(cfg, srv.URL, srv.Client())
	h.relay.billing.refreshPrices(context.Background(), h.relay.log, billingTestPlans)
	noRedirects := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &billingHarness{accountHarness: h, paddle: fp, client: noRedirects}
}

// account registers and confirms an account, and returns its key.
func (h *billingHarness) account(email string) string {
	h.t.Helper()
	key, secret := h.register(email)
	if a := h.confirm(secret); a.status != 200 {
		h.t.Fatalf("confirm: %d", a.status)
	}
	return key
}

// link asks for a plans-page link as the module's page does, and returns its secret.
func (h *billingHarness) link(key string) string {
	h.t.Helper()
	a := h.call(http.MethodPost, "/v1/account/billing-link", key, "")
	u, _ := a.body["url"].(string)
	if a.status != 200 || !strings.HasPrefix(u, "https://push.example.com/v1/billing?t=") ||
		a.body["expires"] != h.clock.now().Add(24*time.Hour).UTC().Format(time.RFC3339) {
		h.t.Fatalf("billing link: %d %s", a.status, a.raw)
	}
	return strings.TrimPrefix(u, "https://push.example.com/v1/billing?t=")
}

func (h *billingHarness) page(token string) answer {
	h.t.Helper()
	return h.call(http.MethodGet, "/v1/billing?t="+url.QueryEscape(token), "", "")
}

// form posts a plans-page form, without following the redirect.
func (h *billingHarness) form(path string, fields ...string) answer {
	h.t.Helper()
	v := url.Values{}
	for i := 0; i+1 < len(fields); i += 2 {
		v.Set(fields[i], fields[i+1])
	}
	resp, err := h.client.PostForm(h.server.URL+path, v)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, header: resp.Header, raw: string(data)}
}

// checkout presses a plan's button and returns the transaction Paddle made.
func (h *billingHarness) checkout(token, plan, cycle string, extra ...string) string {
	h.t.Helper()
	a := h.form("/v1/billing/checkout", append([]string{"t", token, "plan", plan, "cycle", cycle}, extra...)...)
	loc := a.header.Get("location")
	if a.status != http.StatusSeeOther || !strings.HasPrefix(loc, "https://www.simplesipphone.app/pay/?_ptxn=txn_") {
		h.t.Fatalf("checkout: %d %q %s", a.status, loc, a.raw)
	}
	return strings.TrimPrefix(loc, "https://www.simplesipphone.app/pay/?_ptxn=")
}

func sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d:", ts)
	mac.Write(body)
	return fmt.Sprintf("ts=%d;h1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func (h *billingHarness) deliver(body []byte, signature string) answer {
	h.t.Helper()
	return h.call(http.MethodPost, "/v1/billing/paddle", "", string(body), "paddle-signature", signature, "content-type", "application/json")
}

// notify sends a signed subscription notification, as Paddle does, and returns its event id.
func (h *billingHarness) notify(kind string, s paddleSubscription) (answer, string) {
	h.t.Helper()
	h.events++
	id := fmt.Sprintf("evt_%d", h.events)
	return h.notifyAs(id, kind, s), id
}

func (h *billingHarness) notifyAs(id, kind string, s paddleSubscription) answer {
	h.t.Helper()
	h.paddle.mu.Lock()
	h.paddle.subs[s.ID] = s
	h.paddle.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"event_id": id, "event_type": kind, "occurred_at": h.clock.now(), "notification_id": "ntf_" + id, "data": s})
	a := h.deliver(body, sign(testWebhookSecret, h.clock.now().Unix(), body))
	if a.status != 200 {
		h.t.Fatalf("%s: %d %s", kind, a.status, a.raw)
	}
	return a
}

// sub is a subscription as Paddle would send it, one item, renewing a month after updated.
func sub(id, status, price string, quantity int, txn string, updated time.Time) paddleSubscription {
	s := paddleSubscription{ID: id, Status: status, CustomerID: "ctm_1", TransactionID: txn, UpdatedAt: updated}
	s.BillingCycle.Interval = "month"
	if strings.HasSuffix(price, "_y") {
		s.BillingCycle.Interval = "year"
	}
	var item paddleItem
	item.Price.ID, item.Quantity = price, quantity
	s.Items = []paddleItem{item}
	s.CurrentBillingPeriod = &struct {
		EndsAt time.Time `json:"ends_at"`
	}{updated.AddDate(0, 1, 0)}
	return s
}

func (h *billingHarness) status(key string) answer {
	h.t.Helper()
	a := h.call(http.MethodGet, "/v1/account", key, "")
	if a.status != 200 {
		h.t.Fatalf("account: %d %s", a.status, a.raw)
	}
	return a
}

func (a answer) billing() map[string]any {
	b, _ := a.body["billing"].(map[string]any)
	return b
}

// subscribed makes an account with an active team subscription (sub_1), bought on the plans page.
func (h *billingHarness) subscribed() (string, string) {
	h.t.Helper()
	key := h.account("admin@example.com")
	token := h.link(key)
	txn := h.checkout(token, "team", "month")
	h.notify("subscription.created", sub("sub_1", "active", "pri_team_m", 1, txn, h.clock.now()))
	if a := h.status(key); a.body["plan"] != "team" {
		h.t.Fatalf("not on team: %s", a.raw)
	}
	return key, token
}

func TestPaddleSignature(t *testing.T) {
	body := []byte(`{"event_id":"evt_1"}`)
	now := time.Unix(1_800_000_000, 0)
	good := sign(testWebhookSecret, now.Unix(), body)
	if err := verifyPaddleSignature(good, body, testWebhookSecret, now); err != nil {
		t.Errorf("good signature: %v", err)
	}
	if err := verifyPaddleSignature(good, body, testWebhookSecret, now.Add(4*time.Minute)); err != nil {
		t.Errorf("4 minutes late: %v", err)
	}
	h1 := strings.SplitN(good, ";", 2)[1]
	rotated := fmt.Sprintf("ts=%d;h1=%s;%s", now.Unix(), strings.Repeat("ab", 32), h1)
	if err := verifyPaddleSignature(rotated, body, testWebhookSecret, now); err != nil {
		t.Errorf("while the secret rotates: %v", err)
	}
	for name, c := range map[string]struct {
		header string
		body   []byte
		at     time.Time
	}{
		"wrong secret":    {sign("other", now.Unix(), body), body, now},
		"changed body":    {good, []byte(`{"event_id":"evt_2"}`), now},
		"stale":           {good, body, now.Add(6 * time.Minute)},
		"from the future": {good, body, now.Add(-6 * time.Minute)},
		"empty":           {"", body, now},
		"no h1":           {fmt.Sprintf("ts=%d", now.Unix()), body, now},
		"bad ts":          {"ts=abc;" + h1, body, now},
		"h1 not hex":      {fmt.Sprintf("ts=%d;h1=zz", now.Unix()), body, now},
	} {
		if err := verifyPaddleSignature(c.header, c.body, testWebhookSecret, c.at); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckoutLinksTheSubscriptionAndSetsThePlan(t *testing.T) {
	h := newBillingHarness(t)
	key := h.account("admin@example.com")
	if a := h.status(key); a.billing()["status"] != "none" {
		t.Errorf("before buying: %s", a.raw)
	}
	link := h.link(key)
	page := h.page(link)
	for _, want := range []string{"<h1>Plans and billing</h1>", `PBX &#34;Office PBX&#34;, relay account 1, admin@example.com.`,
		"Plan: Free, for 5 phones.", "Choose a plan", "$9 a month", "$90 a year", "$25 a month", "$0.40 a phone a month",
		`name="phones" min="50" max="10000" value="50"`, `action="/v1/billing/checkout"`, "Paddle.com is the reseller",
		"https://www.simplesipphone.app/pricing/", "<!--email_off-->"} {
		if !strings.Contains(page.raw, want) {
			t.Errorf("plans page lacks %q:\n%s", want, page.raw)
		}
	}
	if strings.Contains(page.raw, "Unlimited") || strings.Contains(page.raw, "Manage payment") {
		t.Errorf("plans page offers what isn't on sale:\n%s", page.raw)
	}
	if csp := page.header.Get("content-security-policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action 'self' https:") {
		t.Errorf("policy %q", csp)
	}

	txn := h.checkout(link, "team", "month")
	req := h.paddle.last()
	items, _ := req.body["items"].([]any)
	custom, _ := req.body["custom_data"].(map[string]any)
	if req.method != "POST" || req.path != "/transactions" || len(items) != 1 || custom["account"] != "1" || req.body["customer_id"] != nil {
		t.Fatalf("transaction request %+v", req)
	}
	if item := items[0].(map[string]any); item["price_id"] != "pri_team_m" || item["quantity"] != 1.0 {
		t.Errorf("item %v", item)
	}

	h.notify("subscription.created", sub("sub_1", "active", "pri_team_m", 1, txn, h.clock.now()))
	a := h.status(key)
	b := a.billing()
	if a.body["plan"] != "team" || a.body["phoneLimit"] != 15.0 || b["status"] != "active" || b["plan"] != "team" ||
		b["interval"] != "month" || b["renews"] != "2027-02-10" {
		t.Fatalf("after subscription.created: %s", a.raw)
	}
	if !strings.Contains(h.logs.String(), "account=1: plan free (5 phones) -> team (15 phones)") {
		t.Errorf("log: %s", h.logs)
	}
	for i := 0; i < 8; i++ {
		if p := h.push(key, map[string]any{"token": token(i)}); p.status != 200 || p.header.Get("relay-notice") != "" {
			t.Errorf("phone %d on team: %d %q", i+1, p.status, p.header.Get("relay-notice"))
		}
	}

	page = h.page(link)
	for _, want := range []string{"Subscription: Team, billed monthly. It renews on 10 February 2027.", "Change plan",
		`action="/v1/billing/change"`, `value="month" disabled>Current plan`, "Manage payment, invoices or cancel", "Changing the plan charges or credits"} {
		if !strings.Contains(page.raw, want) {
			t.Errorf("plans page with a subscription lacks %q:\n%s", want, page.raw)
		}
	}
	if strings.Contains(page.raw, "Keep the subscription") {
		t.Error("Keep the subscription shown for one that renews")
	}
	if a := h.form("/v1/billing/checkout", "t", link, "plan", "business", "cycle", "month"); a.status != 409 || !strings.Contains(a.raw, "Change its plan") {
		t.Errorf("a second checkout: %d %s", a.status, a.raw)
	}
}

func TestSubscriptionsLinkOnlyThroughTheirCheckout(t *testing.T) {
	h := newBillingHarness(t)
	key1 := h.account("one@example.com")
	key2 := h.account("two@example.com")
	txn := h.checkout(h.link(key2), "business", "year")

	// Bought elsewhere (a Paddle link, the dashboard), or a made-up transaction: no account.
	h.notify("subscription.created", sub("sub_9", "active", "pri_biz_y", 1, "txn_elsewhere", h.clock.now()))
	if !strings.Contains(h.logs.String(), "subscription sub_9 status=active: not linked to an account") {
		t.Errorf("log: %s", h.logs)
	}
	h.notify("subscription.created", sub("sub_2", "active", "pri_biz_y", 1, txn, h.clock.now()))
	if a := h.status(key2); a.body["plan"] != "business" || a.billing()["interval"] != "year" {
		t.Errorf("account 2: %s", a.raw)
	}
	if a := h.status(key1); a.body["plan"] != "free" || a.billing()["status"] != "none" {
		t.Errorf("account 1: %s", a.raw)
	}
	// The same subscription can't move to another account later.
	h.notify("subscription.updated", sub("sub_2", "active", "pri_team_m", 1, "", h.clock.now().Add(time.Minute)))
	if a := h.status(key1); a.body["plan"] != "free" {
		t.Errorf("account 1 after an update: %s", a.raw)
	}
	if a := h.status(key2); a.body["plan"] != "team" {
		t.Errorf("account 2 after an update: %s", a.raw)
	}
}

func TestNotificationsOutOfOrderAndTwice(t *testing.T) {
	h := newBillingHarness(t)
	key := h.account("admin@example.com")
	txn := h.checkout(h.link(key), "team", "month")
	t0 := h.clock.now()

	// An update overtakes subscription.created: stored, then linked when created comes.
	h.notify("subscription.updated", sub("sub_1", "active", "pri_biz_m", 1, "", t0.Add(2*time.Second)))
	if a := h.status(key); a.body["plan"] != "free" {
		t.Errorf("before created: %s", a.raw)
	}
	h.notify("subscription.created", sub("sub_1", "active", "pri_team_m", 1, txn, t0.Add(time.Second)))
	if a := h.status(key); a.body["plan"] != "business" {
		t.Errorf("created after the newer update: %s", a.raw)
	}
	if !strings.Contains(h.logs.String(), "older than what the relay has; plan free (5 phones) -> business (50 phones)") {
		t.Errorf("log: %s", h.logs)
	}

	_, canceled := h.notify("subscription.canceled", sub("sub_1", "canceled", "pri_biz_m", 1, "", t0.Add(5*time.Second)))
	if a := h.status(key); a.body["plan"] != "free" || a.body["phoneLimit"] != 5.0 || a.billing()["status"] != "none" {
		t.Errorf("canceled: %s", a.raw)
	}
	// A late update from before the cancellation changes nothing.
	h.notify("subscription.updated", sub("sub_1", "active", "pri_biz_m", 1, "", t0.Add(3*time.Second)))
	if a := h.status(key); a.body["plan"] != "free" {
		t.Errorf("a late update brought the plan back: %s", a.raw)
	}
	// Paddle sends an event again when it didn't see the answer.
	h.store.setPlan(1, "unlimited", 0)
	h.notifyAs(canceled, "subscription.canceled", sub("sub_1", "canceled", "pri_biz_m", 1, "", t0.Add(5*time.Second)))
	if !strings.Contains(h.logs.String(), "subscription.canceled "+canceled+" subscription sub_1: already applied") {
		t.Errorf("log: %s", h.logs)
	}
	if a := h.status(key); a.body["plan"] != "unlimited" {
		t.Errorf("a repeated event changed the plan: %s", a.raw)
	}
}

func TestChangePlanCycleAndPhones(t *testing.T) {
	h := newBillingHarness(t)
	key, token := h.subscribed()
	requests := h.paddle.count()

	a := h.form("/v1/billing/change", "t", token, "plan", "business", "cycle", "year")
	for _, want := range []string{"Change the subscription to Business, billed yearly ($250 a year)?", `name="confirm" value="yes"`,
		`name="cycle" value="year"`, `name="plan" value="business"`, "Back to plans and billing"} {
		if !strings.Contains(a.raw, want) {
			t.Errorf("confirmation lacks %q:\n%s", want, a.raw)
		}
	}
	if h.paddle.count() != requests {
		t.Fatal("the plan changed before it was confirmed")
	}
	a = h.form("/v1/billing/change", "t", token, "plan", "business", "cycle", "year", "confirm", "yes")
	if a.status != 200 || !strings.Contains(a.raw, "The subscription is now Business, billed yearly.") {
		t.Fatalf("change: %d %s", a.status, a.raw)
	}
	req := h.paddle.last()
	item := req.body["items"].([]any)[0].(map[string]any)
	if req.method != "PATCH" || req.path != "/subscriptions/sub_1" || item["price_id"] != "pri_biz_y" || req.body["proration_billing_mode"] != "prorated_immediately" {
		t.Errorf("patch %+v", req)
	}
	if s := h.status(key); s.body["plan"] != "business" || s.billing()["interval"] != "year" {
		t.Errorf("after the change: %s", s.raw)
	}

	// The per-phone plan: its phone count is the subscription's quantity.
	h.form("/v1/billing/change", "t", token, "plan", "integrator", "cycle", "month", "phones", "60", "confirm", "yes")
	if s := h.status(key); s.body["plan"] != "integrator" || s.body["phoneLimit"] != 60.0 || s.billing()["phones"] != 60.0 {
		t.Errorf("integrator: %s", s.raw)
	}
	h.notify("subscription.updated", sub("sub_1", "active", "pri_int_m", 80, "", h.clock.now().Add(time.Hour)))
	if s := h.status(key); s.body["phoneLimit"] != 80.0 {
		t.Errorf("quantity 80: %s", s.raw)
	}
	if page := h.page(token); !strings.Contains(page.raw, `value="80"`) || !strings.Contains(page.raw, "Plan: Integrator, for 80 phones.") {
		t.Errorf("plans page for 80 phones:\n%s", page.raw)
	}

	for _, c := range []struct {
		fields []string
		want   string
	}{
		{[]string{"plan", "integrator", "cycle", "month", "phones", "10"}, "Choose from 50 to 10000 phones."},
		{[]string{"plan", "integrator", "cycle", "month", "phones", "many"}, "Choose from 50 to 10000 phones."},
		{[]string{"plan", "free", "cycle", "month"}, "That plan isn&#39;t on sale."},
		{[]string{"plan", "integrator", "cycle", "year", "phones", "60"}, "That plan isn&#39;t on sale."},
	} {
		if a := h.form("/v1/billing/change", append([]string{"t", token}, c.fields...)...); a.status != 400 || !strings.Contains(a.raw, c.want) {
			t.Errorf("%v: %d %s", c.fields, a.status, a.raw)
		}
	}
	if a := h.form("/v1/billing/change", "t", token, "plan", "integrator", "cycle", "month", "phones", "80", "confirm", "yes"); !strings.Contains(a.raw, "Nothing to change") {
		t.Errorf("the same plan: %s", a.raw)
	}

	// Paddle refuses: the page says why, and nothing changes.
	h.paddle.mu.Lock()
	delete(h.paddle.subs, "sub_1")
	h.paddle.mu.Unlock()
	if a := h.form("/v1/billing/change", "t", token, "plan", "team", "cycle", "month", "confirm", "yes"); a.status != 502 || !strings.Contains(a.raw, "Subscription not found.") {
		t.Errorf("refused change: %d %s", a.status, a.raw)
	}
	if s := h.status(key); s.body["plan"] != "integrator" {
		t.Errorf("after a refused change: %s", s.raw)
	}
}

func TestPastDueKeepsThePlanAndCancelEndsIt(t *testing.T) {
	h := newBillingHarness(t)
	key, token := h.subscribed()
	h.notify("subscription.past_due", sub("sub_1", "past_due", "pri_team_m", 1, "", h.clock.now().Add(time.Minute)))
	a := h.status(key)
	notices, _ := a.body["notices"].([]any)
	if a.body["plan"] != "team" || a.billing()["status"] != "past_due" || len(notices) != 1 || !strings.Contains(notices[0].(string), "didn't go through") {
		t.Errorf("past due: %s", a.raw)
	}
	if p := h.push(key, nil); !strings.Contains(p.header.Get("relay-notice"), "update the card") {
		t.Errorf("push notice %q", p.header.Get("relay-notice"))
	}
	if page := h.page(token); !strings.Contains(page.raw, "The last payment didn&#39;t go through") {
		t.Errorf("plans page:\n%s", page.raw)
	}
	h.notify("subscription.canceled", sub("sub_1", "canceled", "pri_team_m", 1, "", h.clock.now().Add(2*time.Minute)))
	if a := h.status(key); a.body["plan"] != "free" || a.body["phoneLimit"] != 5.0 || len(a.body["notices"].([]any)) != 0 {
		t.Errorf("canceled: %s", a.raw)
	}
	page := h.page(token)
	if !strings.Contains(page.raw, "Choose a plan") || !strings.Contains(page.raw, "Manage payment") {
		t.Errorf("after cancelling, the page should offer plans and the invoices:\n%s", page.raw)
	}
	// A new checkout goes to the same Paddle customer.
	h.checkout(token, "team", "year")
	if req := h.paddle.last(); req.body["customer_id"] != "ctm_1" {
		t.Errorf("second checkout %+v", req.body)
	}
}

func TestThePlanTheOperatorSetStays(t *testing.T) {
	h := newBillingHarness(t)
	key, _ := h.subscribed()
	h.store.setPlan(1, "unlimited", 0) // a deal made by email
	h.notify("subscription.canceled", sub("sub_1", "canceled", "pri_team_m", 1, "", h.clock.now().Add(time.Minute)))
	if a := h.status(key); a.body["plan"] != "unlimited" {
		t.Errorf("the operator's plan was replaced: %s", a.raw)
	}
	// A subscription whose price isn't in PADDLE_PRICES gives no plan.
	h.notify("subscription.updated", sub("sub_1", "active", "pri_other", 1, "", h.clock.now().Add(2*time.Minute)))
	if a := h.status(key); a.body["plan"] != "unlimited" {
		t.Errorf("unknown price: %s", a.raw)
	}
	if !strings.Contains(h.logs.String(), "its price pri_other isn't in PADDLE_PRICES") {
		t.Errorf("log: %s", h.logs)
	}
}

func TestScheduledCancellationAndKeep(t *testing.T) {
	h := newBillingHarness(t)
	key, token := h.subscribed()
	s := sub("sub_1", "active", "pri_team_m", 1, "", h.clock.now().Add(time.Minute))
	s.ScheduledChange = &struct {
		Action      string    `json:"action"`
		EffectiveAt time.Time `json:"effective_at"`
	}{"cancel", time.Date(2027, 2, 10, 12, 0, 0, 0, time.UTC)}
	h.notify("subscription.updated", s)
	if a := h.status(key); a.body["plan"] != "team" || a.billing()["ends"] != "2027-02-10" || a.billing()["renews"] != nil {
		t.Errorf("cancelled at the period's end: %s", a.raw)
	}
	page := h.page(token)
	if !strings.Contains(page.raw, "It&#39;s cancelled and ends on 10 February 2027") || !strings.Contains(page.raw, "Keep the subscription") {
		t.Errorf("plans page:\n%s", page.raw)
	}
	a := h.form("/v1/billing/resume", "t", token)
	if a.status != 200 || !strings.Contains(a.raw, "renews as usual") {
		t.Fatalf("keep: %d %s", a.status, a.raw)
	}
	if req := h.paddle.last(); req.method != "PATCH" || len(req.body) != 1 || req.body["scheduled_change"] != nil {
		t.Errorf("keep request %+v", req)
	}
	if a := h.status(key); a.billing()["ends"] != nil || a.billing()["renews"] != "2027-02-10" {
		t.Errorf("kept: %s", a.raw)
	}
	if a := h.form("/v1/billing/resume", "t", token); !strings.Contains(a.raw, "Nothing to change") {
		t.Errorf("keep twice: %s", a.raw)
	}
}

func TestCustomerPortal(t *testing.T) {
	h := newBillingHarness(t)
	other := h.account("free@example.com")
	if a := h.form("/v1/billing/portal", "t", h.link(other)); a.status != 409 || !strings.Contains(a.raw, "Choose a plan first") {
		t.Errorf("portal without a subscription: %d %s", a.status, a.raw)
	}
	_, token := h.subscribed()
	a := h.form("/v1/billing/portal", "t", token)
	if a.status != http.StatusSeeOther || !strings.HasPrefix(a.header.Get("location"), "https://sandbox-customer-portal.paddle.com/") {
		t.Fatalf("portal: %d %q", a.status, a.header.Get("location"))
	}
	req := h.paddle.last()
	ids, _ := req.body["subscription_ids"].([]any)
	if req.path != "/customers/ctm_1/portal-sessions" || len(ids) != 1 || ids[0] != "sub_1" {
		t.Errorf("portal request %+v", req)
	}
	h.paddle.mu.Lock()
	h.paddle.fail = true
	h.paddle.mu.Unlock()
	if a := h.form("/v1/billing/portal", "t", token); a.status != 502 {
		t.Errorf("portal while Paddle fails: %d", a.status)
	}
}

func TestBillingLinks(t *testing.T) {
	h := newBillingHarness(t)
	key := h.account("admin@example.com")
	token := h.link(key)
	if a := h.page("nope<script>"); a.status != 404 || strings.Contains(a.raw, "<script>") || !strings.Contains(a.raw, "This link doesn&#39;t work") {
		t.Errorf("unknown link: %d %s", a.status, a.raw)
	}
	if a := h.form("/v1/billing/checkout", "t", "nope", "plan", "team", "cycle", "month"); a.status != 404 {
		t.Errorf("checkout with an unknown link: %d", a.status)
	}
	h.clock.advance(23 * time.Hour)
	if a := h.page(token); a.status != 200 {
		t.Errorf("after 23 hours: %d", a.status)
	}
	h.clock.advance(time.Hour)
	if a := h.page(token); a.status != 404 {
		t.Errorf("after a day: %d", a.status)
	}
	token = h.link(key)
	if a := h.call(http.MethodDelete, "/v1/account", key, ""); a.status != 200 {
		t.Fatalf("delete: %d", a.status)
	}
	if a := h.page(token); a.status != 404 {
		t.Errorf("link of a deleted account: %d", a.status)
	}
	var links int
	h.store.db.QueryRow(`SELECT COUNT(*) FROM billing_links`).Scan(&links)
	if links != 0 {
		t.Errorf("%d links left after deleting the account", links)
	}
}

func TestPayingAccountsAreKept(t *testing.T) {
	h := newBillingHarness(t)
	key, _ := h.subscribed()
	if a := h.call(http.MethodDelete, "/v1/account", key, ""); a.status != 409 || a.body["reason"] != "ActiveSubscription" {
		t.Errorf("delete while paying: %d %s", a.status, a.raw)
	}
	h.account("free@example.com")
	h.clock.advance(400 * 24 * time.Hour)
	if err := h.store.tidy(h.clock.now()); err != nil {
		t.Fatal(err)
	}
	list, _ := h.store.accounts(h.clock.now())
	if len(list) != 1 || list[0].email != "admin@example.com" {
		t.Errorf("after a year unused: %+v", list)
	}
	h.notify("subscription.canceled", sub("sub_1", "canceled", "pri_team_m", 1, "", h.clock.now()))
	if a := h.call(http.MethodDelete, "/v1/account", key, ""); a.status != 200 {
		t.Errorf("delete after cancelling: %d %s", a.status, a.raw)
	}
}

func TestOverLimitEmailLinksToThePlansPage(t *testing.T) {
	h := newBillingHarness(t)
	key := h.account("admin@example.com")
	for i := 0; i < 6; i++ {
		h.push(key, map[string]any{"token": token(i)})
	}
	h.relay.mails.Wait()
	sent := h.mailer.all()
	m := regexp.MustCompile(`choose\na larger plan \(this link works for 14 days\):\n\nhttps://push\.example\.com/v1/billing\?t=([A-Za-z0-9_-]+)\n\nSipPhone`).FindStringSubmatch(sent[len(sent)-1].body)
	if m == nil {
		t.Fatalf("over-limit email:\n%s", sent[len(sent)-1].body)
	}
	h.clock.advance(13 * 24 * time.Hour)
	if a := h.page(m[1]); a.status != 200 || !strings.Contains(a.raw, "Phones that used it in the last 30 days: 6.") {
		t.Errorf("the email's link: %d %s", a.status, a.raw)
	}
}

func TestWebhookRefusals(t *testing.T) {
	h := newBillingHarness(t)
	body := []byte(`{"event_id":"evt_1","event_type":"subscription.created","occurred_at":"2027-01-10T12:00:00Z","data":{"id":"sub_1","status":"active"}}`)
	if a := h.deliver(body, sign("wrong", h.clock.now().Unix(), body)); a.status != 401 || a.body["reason"] != "BadSignature" {
		t.Errorf("bad signature: %d %s", a.status, a.raw)
	}
	if !strings.Contains(h.logs.String(), "webhook refused: Paddle-Signature doesn't match") {
		t.Errorf("log: %s", h.logs)
	}
	other := []byte(`{"event_id":"evt_2","event_type":"transaction.completed","occurred_at":"2027-01-10T12:00:00Z","data":{"id":"txn_1"}}`)
	if a := h.deliver(other, sign(testWebhookSecret, h.clock.now().Unix(), other)); a.status != 200 {
		t.Errorf("another event: %d", a.status)
	}
	for _, bad := range [][]byte{[]byte(`not json`), []byte(`{"event_type":"subscription.created","data":{}}`),
		[]byte(`{"event_id":"evt_3","event_type":"subscription.created","data":{"id":5}}`)} {
		if a := h.deliver(bad, sign(testWebhookSecret, h.clock.now().Unix(), bad)); a.status != 400 {
			t.Errorf("%s: %d", bad, a.status)
		}
	}
	h.store.db.Close()
	if a := h.deliver(body, sign(testWebhookSecret, h.clock.now().Unix(), body)); a.status != 503 {
		t.Errorf("storage down: %d (Paddle should send it again)", a.status)
	}
}

func TestBillingOff(t *testing.T) {
	h := newAccountHarness(t)
	key, _ := h.register("a@example.com")
	if a := h.call(http.MethodPost, "/v1/account/billing-link", key, ""); a.status != 404 || a.body["reason"] != "BillingOff" {
		t.Errorf("billing link: %d %s", a.status, a.raw)
	}
	if a := h.call(http.MethodGet, "/v1/billing?t=x", "", ""); a.status != 404 || !strings.Contains(a.raw, "This relay doesn&#39;t sell plans.") {
		t.Errorf("plans page: %d %s", a.status, a.raw)
	}
	if a := h.call(http.MethodPost, "/v1/billing/paddle", "", "{}"); a.status != 404 {
		t.Errorf("webhook: %d", a.status)
	}
	if a := h.call(http.MethodGet, "/v1/account", key, ""); a.body["billing"] != nil {
		t.Errorf("account: %s", a.raw)
	}
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["billing"] != nil {
		t.Errorf("info: %s", a.raw)
	}
	b := newBillingHarness(t)
	if a := b.call(http.MethodGet, "/v1/info", "", ""); a.body["billing"] != true {
		t.Errorf("info with billing: %s", a.raw)
	}
}

func TestCheckoutFailures(t *testing.T) {
	h := newBillingHarness(t)
	token := h.link(h.account("admin@example.com"))
	h.paddle.mu.Lock()
	h.paddle.fail = true
	h.paddle.mu.Unlock()
	if a := h.form("/v1/billing/checkout", "t", token, "plan", "team", "cycle", "month"); a.status != 502 || !strings.Contains(a.raw, "The checkout couldn&#39;t start") {
		t.Errorf("Paddle down: %d %s", a.status, a.raw)
	}
	if !strings.Contains(h.logs.String(), "checkout for team/month failed: Paddle answered 500 internal_error") {
		t.Errorf("log: %s", h.logs)
	}
	var n int
	h.store.db.QueryRow(`SELECT COUNT(*) FROM checkouts`).Scan(&n)
	if n != 0 {
		t.Errorf("%d checkouts saved", n)
	}
}

func TestLoadBillingConfig(t *testing.T) {
	accounts := accountConfig{plans: billingTestPlans, publicURL: "https://push.example.com"}
	set := func(vars map[string]string) {
		for _, name := range []string{"BILLING", "PADDLE_ENVIRONMENT", "PADDLE_API_KEY", "PADDLE_WEBHOOK_SECRET", "PADDLE_PRICES", "PER_PHONE_PLAN"} {
			t.Setenv(name, vars[name])
		}
	}
	good := map[string]string{"BILLING": "paddle", "PADDLE_ENVIRONMENT": "sandbox", "PADDLE_API_KEY": testPaddleKey,
		"PADDLE_WEBHOOK_SECRET": testWebhookSecret, "PADDLE_PRICES": "team:month=pri_a, team:year=pri_b,integrator:month=pri_c", "PER_PHONE_PLAN": "integrator"}
	set(good)
	c, err := loadBillingConfig(accounts)
	if err != nil || !c.on || len(c.prices) != 3 || c.prices[1] != (planPrice{"team", "year", "pri_b"}) || c.perPhone != "integrator" {
		t.Fatalf("%+v %v", c, err)
	}
	set(nil)
	if c, err := loadBillingConfig(accounts); err != nil || c.on {
		t.Errorf("off: %+v %v", c, err)
	}
	for name, change := range map[string]map[string]string{
		"unknown billing":  {"BILLING": "stripe"},
		"no environment":   {"PADDLE_ENVIRONMENT": ""},
		"bad environment":  {"PADDLE_ENVIRONMENT": "production"},
		"no key":           {"PADDLE_API_KEY": ""},
		"no secret":        {"PADDLE_WEBHOOK_SECRET": ""},
		"sandbox key live": {"PADDLE_ENVIRONMENT": "live"},
		"no prices":        {"PADDLE_PRICES": ""},
		"free on sale":     {"PADDLE_PRICES": "free:month=pri_a"},
		"unknown plan":     {"PADDLE_PRICES": "huge:month=pri_a"},
		"bad cycle":        {"PADDLE_PRICES": "team:week=pri_a"},
		"not a price":      {"PADDLE_PRICES": "team:month=prod_a"},
		"twice":            {"PADDLE_PRICES": "team:month=pri_a,team:month=pri_b"},
		"same price":       {"PADDLE_PRICES": "team:month=pri_a,business:month=pri_a"},
		"per-phone unsold": {"PER_PHONE_PLAN": "business"},
		"per-phone any":    {"PER_PHONE_PLAN": "unlimited", "PADDLE_PRICES": "unlimited:month=pri_a"},
	} {
		vars := map[string]string{}
		for k, v := range good {
			vars[k] = v
		}
		for k, v := range change {
			vars[k] = v
		}
		set(vars)
		if _, err := loadBillingConfig(accounts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	set(good)
	if _, err := loadBillingConfig(accountConfig{plans: billingTestPlans}); err == nil {
		t.Error("accepted without PUBLIC_URL")
	}
	if _, err := loadBillingConfig(accountConfig{plans: billingTestPlans, publicURL: "https://x.example", off: true}); err == nil {
		t.Error("accepted with accounts off")
	}
}

func TestPricesAndMoney(t *testing.T) {
	for _, c := range []struct{ amount, currency, want string }{
		{"900", "USD", "$9"}, {"40", "USD", "$0.40"}, {"2550", "EUR", "€25.50"}, {"1200", "ILS", "₪12"},
		{"1000", "JPY", "1000 JPY"}, {"12", "CHF", "0.12 CHF"}, {"x", "USD", ""}, {"-5", "USD", ""},
	} {
		if got := formatMoney(c.amount, c.currency); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.amount, c.currency, got, c.want)
		}
	}
	var pp paddlePrice
	json.Unmarshal([]byte(`{"status":"archived","billing_cycle":{"interval":"year","frequency":1},"quantity":{"minimum":1,"maximum":100}}`), &pp)
	if problems := priceProblems(planPrice{"team", "month", "pri_a"}, pp, billingTestPlans, "integrator"); len(problems) != 3 {
		t.Errorf("problems %q", problems)
	}
	json.Unmarshal([]byte(`{"status":"active","billing_cycle":{"interval":"month","frequency":1},"quantity":{"minimum":1,"maximum":100}}`), &pp)
	if problems := priceProblems(planPrice{"integrator", "month", "pri_c"}, pp, billingTestPlans, "integrator"); len(problems) != 1 || !strings.Contains(problems[0], "should allow 50 (PLANS's number for integrator) to 10000") {
		t.Errorf("per-phone problems %q", problems)
	}
}

func TestAdminBillingCommands(t *testing.T) {
	h := newBillingHarness(t)
	key, _ := h.subscribed()
	env := adminEnv{dataDir: t.TempDir(), emails: true, publicURL: "https://push.example.com", billing: true}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := admin(h.store, env, args, &out, h.clock.now()); err != nil {
			t.Fatalf("admin %v: %v", args, err)
		}
		return out.String()
	}
	if out := run("billing", "1"); !strings.Contains(out, "sub_1 active: team, month, quantity 1, price pri_team_m, customer ctm_1; renews 2027-02-10") ||
		!strings.Contains(out, "subscription.created") {
		t.Errorf("billing:\n%s", out)
	}
	if out := run("show", "1"); !strings.Contains(out, "billing    sub_1 active") {
		t.Errorf("show:\n%s", out)
	}
	if out := run("plan", "1", "integrator", "80"); !strings.Contains(out, "plan integrator, 80 phones") || !strings.Contains(out, "Note: it has a live subscription (sub_1)") {
		t.Errorf("plan:\n%s", out)
	}
	if a := h.status(key); a.body["phoneLimit"] != 80.0 {
		t.Errorf("plan with phones: %s", a.raw)
	}
	if err := admin(h.store, env, []string{"delete", "1"}, io.Discard, h.clock.now()); err == nil || !strings.Contains(err.Error(), "cancel it in Paddle first") {
		t.Errorf("delete while paying: %v", err)
	}
	if err := admin(h.store, env, []string{"plan", "1", "team", "0"}, io.Discard, h.clock.now()); err == nil {
		t.Error("0 phones accepted")
	}
	out := run("billinglink", "1")
	m := regexp.MustCompile(`https://push\.example\.com/v1/billing\?t=([A-Za-z0-9_-]+)`).FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "until 2027-01-24 12:00 UTC") {
		t.Fatalf("billinglink:\n%s", out)
	}
	if a := h.page(m[1]); a.status != 200 {
		t.Errorf("the admin's link: %d", a.status)
	}
	if out := run("billing", "#1"); !strings.Contains(out, "sub_1") {
		t.Errorf("billing #1:\n%s", out)
	}
	if err := admin(h.store, adminEnv{dataDir: env.dataDir}, []string{"billinglink", "1"}, io.Discard, h.clock.now()); err == nil {
		t.Error("billinglink with billing off")
	}
	h.account("other@example.com")
	if out := run("billing", "2"); !strings.Contains(out, "account 2: no subscriptions") {
		t.Errorf("billing of a free account:\n%s", out)
	}
	if err := admin(h.store, env, []string{"billing", "9"}, io.Discard, h.clock.now()); err == nil {
		t.Error("billing of no account")
	}
}

func TestOlderDatabaseGetsThePhoneLimit(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+dir+"/relay.db")
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(schema, "	last_used INTEGER,\n	phone_limit INTEGER             -- phones it may use, instead of its plan's (a per-phone subscription); NULL: the plan's\n", "	last_used INTEGER\n", 1)
	if old == schema {
		t.Fatal("the test's copy of the old schema is out of date")
	}
	if _, err := db.Exec(old); err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO accounts (email, plan, created) VALUES ('a@example.com', 'free', 1)`)
	db.Close()
	st, err := openStore(dir, billingTestPlans)
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if err := st.setPlan(1, "integrator", 70); err != nil {
		t.Fatal(err)
	}
	if a, err := st.accountByID(1, time.Unix(2, 0)); err != nil || a.phoneLimit != 70 {
		t.Errorf("%+v %v", a, err)
	}
}

func TestTwoSubscriptionsGiveTheLargerPlan(t *testing.T) {
	h := newBillingHarness(t)
	key := h.account("admin@example.com")
	token := h.link(key)
	if a := h.form("/v1/billing/change", "t", token, "plan", "team", "cycle", "month", "confirm", "yes"); a.status != 409 || !strings.Contains(a.raw, "no subscription to change") {
		t.Errorf("change without a subscription: %d %s", a.status, a.raw)
	}
	// Two checkouts opened in two tabs, both paid.
	first, second := h.checkout(token, "business", "month"), h.checkout(token, "team", "month")
	h.notify("subscription.created", sub("sub_1", "active", "pri_biz_m", 1, first, h.clock.now()))
	h.notify("subscription.created", sub("sub_2", "active", "pri_team_m", 1, second, h.clock.now().Add(time.Second)))
	a := h.status(key)
	if a.body["plan"] != "business" || a.billing()["subscriptions"] != 2.0 {
		t.Errorf("two subscriptions: %s", a.raw)
	}
	if page := h.page(token); !strings.Contains(page.raw, "This account has 2 subscriptions") {
		t.Errorf("plans page:\n%s", page.raw)
	}
	h.notify("subscription.canceled", sub("sub_1", "canceled", "pri_biz_m", 1, "", h.clock.now().Add(time.Minute)))
	if a := h.status(key); a.body["plan"] != "team" {
		t.Errorf("after cancelling the larger one: %s", a.raw)
	}
	for _, c := range []struct {
		a, b int
		want bool
	}{{10, 5, true}, {5, 10, false}, {0, 50, true}, {50, 0, false}, {0, 0, false}, {5, 5, false}} {
		if morePhones(c.a, c.b) != c.want {
			t.Errorf("morePhones(%d, %d) != %t", c.a, c.b, c.want)
		}
	}
}
