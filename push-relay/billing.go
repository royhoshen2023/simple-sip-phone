package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Billing: a PBX's owner buys a larger plan on a page the relay serves, opened from the module's page
// in MikoPBX or from the relay's emails, never from the apps. Paddle is the merchant of record: it
// runs the checkout, charges, sends invoices and handles tax, and tells the relay about subscriptions
// with signed webhooks. The relay maps a subscription's price to a plan in PLANS and sets the
// account's plan from it. Without BILLING, none of this runs: plans change with "relay admin plan".

const (
	moduleLinkValid  = 24 * time.Hour      // a plans-page link the module's page asks for
	emailLinkValid   = 14 * 24 * time.Hour // one in the over-limit email, or from "admin billinglink"
	webhookTolerance = 5 * time.Minute     // a webhook's signature timestamp may be this far off
	maxWebhookBody   = 1 << 20
	maxPerPhoneQty   = 10000
	paddleLiveURL    = "https://api.paddle.com"
	paddleSandboxURL = "https://sandbox-api.paddle.com"
	pricingPageURL   = "https://www.simplesipphone.app/pricing/"
)

// planPrice is one entry of PADDLE_PRICES: the Paddle price that buys a plan, monthly or yearly.
type planPrice struct {
	plan, cycle, id string
}

type billingConfig struct {
	on                    bool
	environment           string // sandbox or live
	apiKey, webhookSecret string
	prices                []planPrice
	// perPhone is the plan billed per phone: its subscription's quantity is the account's phone
	// limit, and PLANS gives the least it can be bought for.
	perPhone string
}

func loadBillingConfig(accounts accountConfig) (billingConfig, error) {
	var c billingConfig
	switch strings.ToLower(env("BILLING", "off")) {
	case "off":
		return c, nil
	case "paddle":
	default:
		return c, errors.New(`BILLING must be "paddle", or empty for no billing`)
	}
	c.on = true
	c.environment = strings.ToLower(env("PADDLE_ENVIRONMENT", ""))
	c.apiKey, c.webhookSecret = env("PADDLE_API_KEY", ""), env("PADDLE_WEBHOOK_SECRET", "")
	switch {
	case accounts.off:
		return c, errors.New("BILLING needs accounts: remove ACCOUNTS=off")
	case accounts.publicURL == "":
		return c, errors.New("BILLING needs PUBLIC_URL, the relay's https:// address, for the plans page's links")
	case c.environment != "sandbox" && c.environment != "live":
		return c, errors.New(`PADDLE_ENVIRONMENT must be "sandbox" (Paddle's test system) or "live"`)
	case c.apiKey == "" || c.webhookSecret == "":
		return c, errors.New("BILLING=paddle needs PADDLE_API_KEY and PADDLE_WEBHOOK_SECRET (Paddle -> Developer tools)")
	case strings.HasPrefix(c.apiKey, "pdl_sdbx_") && c.environment == "live",
		strings.HasPrefix(c.apiKey, "pdl_live_") && c.environment == "sandbox":
		return c, errors.New("PADDLE_API_KEY is for the other Paddle environment than PADDLE_ENVIRONMENT")
	}
	var err error
	if c.prices, err = parsePrices(env("PADDLE_PRICES", ""), accounts.plans); err != nil {
		return c, err
	}
	if c.perPhone = env("PER_PHONE_PLAN", ""); c.perPhone != "" {
		p, ok := planByName(accounts.plans, c.perPhone)
		if !ok || p.phones == 0 || !hasPrice(c.prices, c.perPhone) {
			return c, fmt.Errorf("PER_PHONE_PLAN %q must be a plan in PLANS with the least number of phones it's sold for (e.g. integrator:50) and a price in PADDLE_PRICES", c.perPhone)
		}
	}
	return c, nil
}

// parsePrices reads PADDLE_PRICES, e.g. "team:month=pri_01…,team:year=pri_01…".
func parsePrices(s string, plans []plan) ([]planPrice, error) {
	var prices []planPrice
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, id, ok1 := strings.Cut(part, "=")
		name, cycle, ok2 := strings.Cut(strings.TrimSpace(key), ":")
		id = strings.TrimSpace(id)
		_, known := planByName(plans, name)
		switch {
		case !ok1 || !ok2 || !strings.HasPrefix(id, "pri_") || (cycle != "month" && cycle != "year"):
			return nil, fmt.Errorf("PADDLE_PRICES: %q should be plan:month=pri_… or plan:year=pri_…", part)
		case !known:
			return nil, fmt.Errorf("PADDLE_PRICES: %q isn't a plan in PLANS", name)
		case name == plans[0].name:
			return nil, fmt.Errorf("PADDLE_PRICES: %q is the plan accounts get when they register: it can't be sold", name)
		case seen[name+":"+cycle] || seen[id]:
			return nil, fmt.Errorf("PADDLE_PRICES: %q is there twice", part)
		}
		seen[name+":"+cycle], seen[id] = true, true
		prices = append(prices, planPrice{name, cycle, id})
	}
	if len(prices) == 0 {
		return nil, errors.New("BILLING=paddle needs PADDLE_PRICES, e.g. team:month=pri_…,team:year=pri_…")
	}
	return prices, nil
}

func planByName(plans []plan, name string) (plan, bool) {
	for _, p := range plans {
		if p.name == name {
			return p, true
		}
	}
	return plan{}, false
}

func hasPrice(prices []planPrice, name string) bool {
	for _, p := range prices {
		if p.plan == name {
			return true
		}
	}
	return false
}

func priceList(prices []planPrice) string {
	var parts []string
	for _, p := range prices {
		parts = append(parts, p.plan+"/"+p.cycle)
	}
	return strings.Join(parts, ", ")
}

// billing is the relay's billing, when it's on.
type billing struct {
	cfg    billingConfig
	paddle *paddleClient

	mu      sync.Mutex
	prices  map[string]paddlePrice // by price id, as Paddle last gave them
	checked bool
}

func newBilling(cfg billingConfig, apiURL string, client *http.Client) *billing {
	if apiURL == "" {
		apiURL = map[string]string{"live": paddleLiveURL, "sandbox": paddleSandboxURL}[cfg.environment]
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &billing{cfg: cfg, paddle: &paddleClient{base: apiURL, key: cfg.apiKey, http: client}, prices: map[string]paddlePrice{}}
}

func (b *billing) byID(id string) (planPrice, bool) {
	for _, p := range b.cfg.prices {
		if p.id == id {
			return p, true
		}
	}
	return planPrice{}, false
}

func (b *billing) price(name, cycle string) (planPrice, bool) {
	for _, p := range b.cfg.prices {
		if p.plan == name && p.cycle == cycle {
			return p, true
		}
	}
	return planPrice{}, false
}

// refreshPrices reads the prices from Paddle, for the amounts the plans page shows. The first time,
// it logs prices that don't match PADDLE_PRICES.
func (b *billing) refreshPrices(ctx context.Context, logger *log.Logger, plans []plan) {
	b.mu.Lock()
	first := !b.checked
	b.checked = true
	b.mu.Unlock()
	for _, p := range b.cfg.prices {
		var pp paddlePrice
		if err := b.paddle.call(ctx, http.MethodGet, "/prices/"+url.PathEscape(p.id), nil, &pp); err != nil {
			logger.Printf("billing: can't read price %s (%s, %s) from Paddle: %v", p.id, p.plan, p.cycle, err)
			continue
		}
		if first {
			for _, problem := range priceProblems(p, pp, plans, b.cfg.perPhone) {
				logger.Printf("billing: price %s (%s, %s): %s", p.id, p.plan, p.cycle, problem)
			}
		}
		b.mu.Lock()
		b.prices[p.id] = pp
		b.mu.Unlock()
	}
}

// missingPrices: Paddle hasn't given some price yet (it was down when the relay started).
func (b *billing) missingPrices() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.prices) < len(b.cfg.prices)
}

func priceProblems(p planPrice, pp paddlePrice, plans []plan, perPhone string) []string {
	var problems []string
	if pp.Status != "active" {
		problems = append(problems, "it isn't active in Paddle")
	}
	if pp.BillingCycle == nil || pp.BillingCycle.Interval != p.cycle || pp.BillingCycle.Frequency != 1 {
		problems = append(problems, "Paddle bills it on another cycle than every "+p.cycle)
	}
	if p.plan == perPhone {
		min, _ := planByName(plans, p.plan)
		if pp.Quantity.Minimum > min.phones || pp.Quantity.Maximum < maxPerPhoneQty {
			problems = append(problems, fmt.Sprintf("its quantity in Paddle (%d to %d) should allow %d (PLANS's number for %s) to %d phones",
				pp.Quantity.Minimum, pp.Quantity.Maximum, min.phones, p.plan, maxPerPhoneQty))
		}
	} else if pp.Quantity.Maximum > 1 {
		problems = append(problems, "set its quantity to 1 to 1 in Paddle, so a checkout can't buy it twice")
	}
	return problems
}

// priceLabel is how the plans page names a price, e.g. "$9 a month", or "" before Paddle answered.
func (b *billing) priceLabel(p planPrice) string {
	b.mu.Lock()
	pp, ok := b.prices[p.id]
	b.mu.Unlock()
	if !ok {
		return ""
	}
	money := formatMoney(pp.UnitPrice.Amount, pp.UnitPrice.Currency)
	if money == "" {
		return ""
	}
	if p.plan == b.cfg.perPhone {
		return money + " a phone a " + p.cycle
	}
	return money + " a " + p.cycle
}

// formatMoney shows Paddle's amount (a string in the currency's smallest unit) like "$9" or "$0.40".
func formatMoney(amount, currency string) string {
	n, err := strconv.ParseInt(amount, 10, 64)
	if err != nil || n < 0 {
		return ""
	}
	var number string
	switch currency {
	case "JPY", "KRW":
		number = strconv.FormatInt(n, 10)
	default:
		number = fmt.Sprintf("%d.%02d", n/100, n%100)
		number = strings.TrimSuffix(number, ".00")
	}
	if symbol, ok := map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "ILS": "₪"}[currency]; ok {
		return symbol + number
	}
	return number + " " + currency
}

// paddleClient calls Paddle's API, version 1.
type paddleClient struct {
	base, key string
	http      *http.Client
}

type paddleError struct {
	status       int
	code, detail string
}

func (e *paddleError) Error() string {
	if e.code == "" {
		return fmt.Sprintf("Paddle answered %d", e.status)
	}
	return fmt.Sprintf("Paddle answered %d %s: %s", e.status, e.code, e.detail)
}

func (p *paddleClient) call(ctx context.Context, method, path string, body, into any) error {
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+p.key)
	req.Header.Set("paddle-version", "1")
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxWebhookBody))
	if err != nil {
		return err
	}
	var envelope struct {
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		} `json:"error"`
	}
	jsonErr := json.Unmarshal(data, &envelope)
	if resp.StatusCode/100 != 2 {
		e := &paddleError{status: resp.StatusCode}
		if envelope.Error != nil {
			e.code, e.detail = envelope.Error.Code, envelope.Error.Detail
		}
		return e
	}
	if jsonErr != nil {
		return fmt.Errorf("Paddle's answer isn't JSON: %v", jsonErr)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(envelope.Data, into)
}

type paddlePrice struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	BillingCycle *struct {
		Interval  string `json:"interval"`
		Frequency int    `json:"frequency"`
	} `json:"billing_cycle"`
	UnitPrice struct {
		Amount   string `json:"amount"`
		Currency string `json:"currency_code"`
	} `json:"unit_price"`
	Quantity struct {
		Minimum int `json:"minimum"`
		Maximum int `json:"maximum"`
	} `json:"quantity"`
}

// paddleSubscription is the part of Paddle's subscription the relay reads, from webhooks and from
// the API's answers.
type paddleSubscription struct {
	ID            string    `json:"id"`
	Status        string    `json:"status"`
	CustomerID    string    `json:"customer_id"`
	TransactionID string    `json:"transaction_id,omitempty"` // subscription.created only
	UpdatedAt     time.Time `json:"updated_at"`
	BillingCycle  struct {
		Interval string `json:"interval"`
	} `json:"billing_cycle"`
	CurrentBillingPeriod *struct {
		EndsAt time.Time `json:"ends_at"`
	} `json:"current_billing_period"`
	ScheduledChange *struct {
		Action      string    `json:"action"`
		EffectiveAt time.Time `json:"effective_at"`
	} `json:"scheduled_change"`
	Items []paddleItem `json:"items"`
}

type paddleItem struct {
	Quantity int `json:"quantity"`
	Price    struct {
		ID string `json:"id"`
	} `json:"price"`
}

// row is the relay's copy of a subscription: its first item whose price is in PADDLE_PRICES gives
// the plan; with none, the plan is "" and the subscription gives no plan.
func (b *billing) row(ps paddleSubscription, fallback time.Time) subscription {
	sub := subscription{id: ps.ID, customer: ps.CustomerID, status: ps.Status, cycle: ps.BillingCycle.Interval, quantity: 1, updated: ps.UpdatedAt}
	if sub.updated.IsZero() {
		sub.updated = fallback
	}
	for i, item := range ps.Items {
		p, ok := b.byID(item.Price.ID)
		if i == 0 || ok {
			sub.price, sub.quantity = item.Price.ID, max(item.Quantity, 1)
		}
		if ok {
			sub.plan, sub.cycle = p.plan, p.cycle
			break
		}
	}
	if ps.CurrentBillingPeriod != nil {
		sub.periodEnd = ps.CurrentBillingPeriod.EndsAt
	}
	if ps.ScheduledChange != nil {
		sub.endAction, sub.endAt = ps.ScheduledChange.Action, ps.ScheduledChange.EffectiveAt
	}
	return sub
}

// applySubscription stores news of a subscription and logs what it changed.
func (rl *relay) applySubscription(ps paddleSubscription, ev *billingEvent, now time.Time) (billingChange, error) {
	fallback := now
	if ev != nil {
		fallback = ev.occurred
	}
	sub := rl.billing.row(ps, fallback)
	ch, err := rl.store.applySubscription(sub, ps.TransactionID, rl.billing.cfg.perPhone, ev, now)
	what := "subscription " + sub.id
	if ev != nil {
		what = ev.kind + " " + ev.id + " " + what
	}
	switch {
	case err != nil:
		rl.log.Printf("billing: %s: storing it failed: %v", what, err)
	case ch.duplicate:
		rl.log.Printf("billing: %s: already applied", what)
	case !ch.linked:
		rl.log.Printf("billing: %s status=%s: not linked to an account (not from the relay's plans page, or its checkout isn't known yet)", what, sub.status)
	default:
		result := "plan unchanged, " + ch.before
		if ch.after != "" {
			result = "plan " + ch.before + " -> " + ch.after
		}
		if ch.stale {
			result = "older than what the relay has; " + result
		}
		if sub.plan == "" && sub.live() {
			result += "; its price " + sub.price + " isn't in PADDLE_PRICES"
		}
		rl.log.Printf("billing: %s status=%s account=%d: %s", what, sub.status, ch.account, result)
	}
	return ch, err
}

// verifyPaddleSignature checks Paddle-Signature ("ts=…;h1=…"): an HMAC-SHA256 of "ts:body" with the
// notification destination's secret. Several h1 come while Paddle rotates the secret.
func verifyPaddleSignature(header string, body []byte, secret string, now time.Time) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "ts":
			ts = v
		case "h1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return errors.New("no ts and h1 in Paddle-Signature")
	}
	if d := now.Sub(time.Unix(sec, 0)); d > webhookTolerance || d < -webhookTolerance {
		return fmt.Errorf("Paddle-Signature's time is %s off the relay's clock", d.Round(time.Second))
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + ":"))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range sigs {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errors.New("Paddle-Signature doesn't match PADDLE_WEBHOOK_SECRET")
}

func (rl *relay) billingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/account/billing-link", rl.withAccount(rl.handleBillingLink))
	mux.HandleFunc("GET /v1/billing", rl.handleBillingPage)
	mux.HandleFunc("POST /v1/billing/checkout", rl.handleCheckout)
	mux.HandleFunc("POST /v1/billing/change", rl.handleChange)
	mux.HandleFunc("POST /v1/billing/resume", rl.handleResume)
	mux.HandleFunc("POST /v1/billing/portal", rl.handlePortal)
	mux.HandleFunc("POST /v1/billing/paddle", rl.handlePaddleWebhook)
}

// handlePaddleWebhook applies Paddle's subscription.* notifications. It answers 200 once one is
// stored (or needs nothing), and 5xx when storage failed, so Paddle sends it again.
func (rl *relay) handlePaddleWebhook(w http.ResponseWriter, r *http.Request) {
	if rl.billing == nil || rl.store == nil {
		reply(w, http.StatusNotFound, "BillingOff")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: body over 1 MB")
		return
	}
	now := rl.clock()
	if err := verifyPaddleSignature(r.Header.Get("paddle-signature"), body, rl.billing.cfg.webhookSecret, now); err != nil {
		if rl.perClient.allow(rl.clientIP(r)) {
			rl.log.Printf("billing: webhook refused: %v", err)
		}
		reply(w, http.StatusUnauthorized, "BadSignature")
		return
	}
	var ev struct {
		ID         string          `json:"event_id"`
		Type       string          `json:"event_type"`
		OccurredAt time.Time       `json:"occurred_at"`
		Data       json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" || ev.Type == "" {
		reply(w, http.StatusBadRequest, "BadRequest: not a Paddle notification")
		return
	}
	if !strings.HasPrefix(ev.Type, "subscription.") {
		writeJSON(w, http.StatusOK, map[string]any{}) // the relay needs only subscriptions
		return
	}
	var ps paddleSubscription
	if err := json.Unmarshal(ev.Data, &ps); err != nil || ps.ID == "" || ps.Status == "" {
		rl.log.Printf("billing: %s %s: not a subscription: %v", ev.Type, ev.ID, err)
		reply(w, http.StatusBadRequest, "BadRequest: data isn't a subscription")
		return
	}
	if _, err := rl.applySubscription(ps, &billingEvent{id: ev.ID, kind: ev.Type, occurred: ev.OccurredAt}, now); err != nil {
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (rl *relay) baseURL(r *http.Request) string {
	if rl.publicURL != "" {
		return rl.publicURL
	}
	return "https://" + r.Host
}

// billingURL makes a link to an account's plans page, or "" without billing or when it fails.
func (rl *relay) billingURL(base string, id int64, valid time.Duration) string {
	if rl.billing == nil || rl.store == nil {
		return ""
	}
	secret, err := rl.store.newBillingLink(id, rl.clock().Add(valid))
	if err != nil {
		rl.log.Printf("account=%d billing link failed: %v", id, err)
		return ""
	}
	return base + "/v1/billing?t=" + secret
}

// handleBillingLink gives the module's page a link to the account's plans page, valid for a day.
func (rl *relay) handleBillingLink(w http.ResponseWriter, r *http.Request, a *account) {
	if rl.billing == nil {
		reply(w, http.StatusNotFound, "BillingOff")
		return
	}
	if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, maxBody)); err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: body over 8 KB")
		return
	}
	link := rl.billingURL(rl.baseURL(r), a.id, moduleLinkValid)
	if link == "" {
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"url": link, "expires": rl.clock().Add(moduleLinkValid).UTC().Format(time.RFC3339)})
}

// billingSummary is the account's subscription for GET /v1/account, which the module's page shows.
func (rl *relay) billingSummary(a *account) (map[string]any, error) {
	subs, err := rl.store.subscriptionsOf(a.id)
	if err != nil {
		return nil, err
	}
	live := liveSubscriptions(subs)
	if len(live) == 0 {
		return map[string]any{"status": "none"}, nil
	}
	s := live[0]
	out := map[string]any{"status": s.status, "plan": s.plan, "interval": s.cycle}
	if s.plan != "" && s.plan == rl.billing.cfg.perPhone {
		out["phones"] = s.quantity
	}
	switch {
	case s.endAction == "cancel" && !s.endAt.IsZero():
		out["ends"] = s.endAt.UTC().Format(dateFormat)
	case s.endAction == "pause" && !s.endAt.IsZero():
		out["pauses"] = s.endAt.UTC().Format(dateFormat)
	case !s.periodEnd.IsZero():
		out["renews"] = s.periodEnd.UTC().Format(dateFormat)
	}
	if len(live) > 1 {
		out["subscriptions"] = len(live)
	}
	return out, nil
}

// The pages. Like the confirmation page, they load nothing and run no script; every change is a
// POST from a button, with the link's secret in the form.

// billingView is what one page shows.
type billingView struct {
	Title       string
	Lines       []string
	Token       string
	Manage      bool // the Manage payment, invoices or cancel button
	Resume      bool // the Keep the subscription button
	OffersTitle string
	Action      string // where the offers' buttons post: checkout or change
	Offers      []offer
	Confirm     *confirmForm
	Back        bool
	Footer      string
}

type offer struct {
	Plan, Name, Phones string
	PerPhone           bool
	Min, Max, Value    int
	Buttons            []offerButton
}

type offerButton struct {
	Cycle, Label string
	Current      bool
}

type confirmForm struct {
	Action, Button string
	Fields         map[string]string
}

var billingTemplate = template.Must(template.New("billing").Funcs(template.FuncMap{
	// Cloudflare would rewrite email addresses into a script the page's policy blocks.
	"emailOff": func() template.HTML { return "<!--email_off-->" },
	"emailOn":  func() template.HTML { return "<!--/email_off-->" },
}).Parse(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title><style>body{font:17px/1.5 system-ui,sans-serif;max-width:36em;margin:8vh auto;padding:0 1.2em;color:#1c1c1e}
h1{font-size:1.4em}h2{font-size:1.15em;margin-top:2em}button{font:inherit;padding:.45em 1.1em;border:0;border-radius:.5em;background:#007aff;color:#fff;cursor:pointer}
button[disabled]{background:#c7c7cc;cursor:default}button.plain{background:none;color:#007aff;padding-left:0}
.plan{border-top:1px solid #e5e5ea;padding:.8em 0;display:flex;flex-wrap:wrap;gap:.6em;align-items:center;justify-content:space-between}
.plan input{font:inherit;width:5.5em}.buttons{display:flex;gap:.5em;flex-wrap:wrap}.row{display:flex;gap:1em;flex-wrap:wrap;align-items:center}
.small{font-size:.85em;color:#636366;margin-top:2.5em}</style></head>
<body>{{emailOff}}<h1>{{.Title}}</h1>
{{range .Lines}}<p>{{.}}</p>
{{end}}{{if .Manage}}<div class="row"><form method="post" action="/v1/billing/portal"><input type="hidden" name="t" value="{{$.Token}}"><button type="submit">Manage payment, invoices or cancel</button></form>
{{if .Resume}}<form method="post" action="/v1/billing/resume"><input type="hidden" name="t" value="{{$.Token}}"><button type="submit" class="plain">Keep the subscription</button></form>{{end}}</div>
{{end}}{{if .Offers}}<h2>{{.OffersTitle}}</h2>
{{range .Offers}}<form method="post" action="{{$.Action}}" class="plan"><input type="hidden" name="t" value="{{$.Token}}"><input type="hidden" name="plan" value="{{.Plan}}">
<div><strong>{{.Name}}</strong>: {{.Phones}}{{if .PerPhone}}<br><label>Phones to pay for: <input type="number" name="phones" min="{{.Min}}" max="{{.Max}}" value="{{.Value}}" required></label>{{end}}</div>
<div class="buttons">{{range .Buttons}}<button type="submit" name="cycle" value="{{.Cycle}}"{{if .Current}} disabled{{end}}>{{.Label}}</button>{{end}}</div></form>
{{end}}{{end}}{{with .Confirm}}<form method="post" action="{{.Action}}"><input type="hidden" name="t" value="{{$.Token}}">{{range $k, $v := .Fields}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}<button type="submit">{{.Button}}</button></form>
{{end}}{{if .Back}}<p><a href="/v1/billing?t={{.Token}}">Back to plans and billing</a></p>
{{end}}{{if .Footer}}<p class="small">{{.Footer}} <a href="` + pricingPageURL + `">Pricing and terms</a></p>
{{end}}{{emailOn}}<p><a href="https://www.simplesipphone.app/">Simple Sip Phone</a></p></body></html>
`))

func billingPage(w http.ResponseWriter, status int, v billingView) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	// Its buttons post here, and the relay sends the browser on to Paddle's checkout (on the website)
	// or its customer portal: form-action also covers those redirects.
	w.Header().Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' https:; frame-ancestors 'none'")
	w.Header().Set("cache-control", "no-store, no-transform")
	w.Header().Set("referrer-policy", "no-referrer")
	w.WriteHeader(status)
	if err := billingTemplate.Execute(w, v); err != nil {
		log.Printf("billing page: %v", err)
	}
}

func messagePage(w http.ResponseWriter, status int, title, text, token string) {
	billingPage(w, status, billingView{Title: title, Lines: []string{text}, Token: token, Back: token != ""})
}

const badBillingLinkText = "It's unknown or more than a day old. On the module's page in MikoPBX, choose Plans and billing again, " +
	"or ask the relay's operator for a new link."

// billingAccount finds the account a plans-page link opens. It answers with a page itself when it
// can't.
func (rl *relay) billingAccount(w http.ResponseWriter, r *http.Request) (*account, string, bool) {
	if rl.billing == nil || rl.store == nil {
		messagePage(w, http.StatusNotFound, "No billing here", "This relay doesn't sell plans.", "")
		return nil, "", false
	}
	if !rl.perClient.allow(rl.clientIP(r)) {
		messagePage(w, http.StatusTooManyRequests, "Try again later", "Too many requests from this address. Please wait a minute.", "")
		return nil, "", false
	}
	token := r.URL.Query().Get("t")
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		token = r.PostFormValue("t")
	}
	now := rl.clock()
	id, err := rl.store.billingLinkAccount(token, now)
	var a *account
	if err == nil {
		a, err = rl.store.accountByID(id, now)
	}
	switch {
	case errors.Is(err, errNoAccount):
		messagePage(w, http.StatusNotFound, "This link doesn't work", badBillingLinkText, "")
		return nil, "", false
	case err != nil:
		rl.log.Printf("billing page failed: %v", err)
		messagePage(w, http.StatusServiceUnavailable, "Try again later", "Please open the link again in a few minutes.", "")
		return nil, "", false
	}
	return a, token, true
}

func longDate(t time.Time) string { return t.UTC().Format("2 January 2006") }

func phonesPhrase(n int) string {
	switch n {
	case 0:
		return "any number of phones"
	case 1:
		return "1 phone"
	}
	return fmt.Sprintf("%d phones", n)
}

func title(name string) string {
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

var cycleWords = map[string]string{"month": "monthly", "year": "yearly"}

// subscriptionLine says what the subscription is and does next.
func subscriptionLine(s subscription) string {
	what := "Subscription: " + title(s.plan)
	if s.plan == "" {
		what = "Subscription: price " + s.price
	}
	if words, ok := cycleWords[s.cycle]; ok {
		what += ", billed " + words
	}
	switch {
	case s.status == "past_due":
		return what + ". The last payment didn't go through: update the card with Manage payment, or the plan ends."
	case s.endAction == "cancel" && !s.endAt.IsZero():
		return what + ". It's cancelled and ends on " + longDate(s.endAt) + ", then the account is on the free plan."
	case s.endAction == "pause" && !s.endAt.IsZero():
		return what + ". It pauses on " + longDate(s.endAt) + "."
	case !s.periodEnd.IsZero():
		return what + ". It renews on " + longDate(s.periodEnd) + "."
	}
	return what + "."
}

// handleBillingPage is the plans page: the account, its subscription, and the plans on sale.
func (rl *relay) handleBillingPage(w http.ResponseWriter, r *http.Request) {
	a, token, ok := rl.billingAccount(w, r)
	if !ok {
		return
	}
	subs, err := rl.store.subscriptionsOf(a.id)
	if err != nil {
		rl.log.Printf("account=%d billing page failed: %v", a.id, err)
		messagePage(w, http.StatusServiceUnavailable, "Try again later", "Please open the link again in a few minutes.", "")
		return
	}
	live := liveSubscriptions(subs)
	who := fmt.Sprintf("Relay account %d, %s.", a.id, a.email)
	if a.label != "" {
		who = fmt.Sprintf("PBX %q, relay account %d, %s.", a.label, a.id, a.email)
	}
	v := billingView{Title: "Plans and billing", Token: token, Action: "/v1/billing/checkout", OffersTitle: "Choose a plan",
		Lines: []string{who, fmt.Sprintf("Plan: %s, for %s. Phones that used it in the last 30 days: %d.",
			title(a.plan), phonesPhrase(a.phoneLimit), a.phones)}}
	if a.suspended {
		v.Lines = append(v.Lines, "The relay's operator suspended this account: ask them before you buy a plan.")
	}
	var current *subscription
	if len(live) > 0 {
		current = &live[0]
		v.Lines = append(v.Lines, subscriptionLine(*current))
		if len(live) > 1 {
			v.Lines = append(v.Lines, fmt.Sprintf("This account has %d subscriptions: cancel the one you don't need with Manage payment, invoices or cancel.", len(live)))
		}
		v.Action, v.OffersTitle = "/v1/billing/change", "Change plan"
		v.Resume = current.endAction != "" && !current.endAt.IsZero()
	}
	v.Manage = len(subs) > 0
	v.Offers = rl.offers(a, current)
	free := rl.store.plans[0]
	v.Footer = fmt.Sprintf("Prices are before VAT or sales tax, which Paddle adds where it applies; Paddle may show them in your currency. "+
		"Paddle.com is the reseller of these plans (the merchant of record): it takes the payment, sends the invoices and handles tax and refunds. "+
		"Cancel any time: the plan stays until the end of the period paid for, then the account is on the %s plan (%s).", free.name, phonesPhrase(free.phones))
	if current != nil {
		v.Footer = "Changing the plan charges or credits the difference for the rest of the current period straight away, to the card on file. " + v.Footer
	}
	billingPage(w, http.StatusOK, v)
}

// offers are the plans on sale, in PLANS order, with a button for each billing cycle.
func (rl *relay) offers(a *account, current *subscription) []offer {
	var list []offer
	for _, p := range rl.store.plans {
		if !hasPrice(rl.billing.cfg.prices, p.name) {
			continue
		}
		o := offer{Plan: p.name, Name: title(p.name), Phones: phonesPhrase(p.phones)}
		if p.name == rl.billing.cfg.perPhone {
			o.PerPhone, o.Min, o.Max = true, p.phones, maxPerPhoneQty
			o.Phones = fmt.Sprintf("billed per phone, for %d phones or more", p.phones)
			o.Value = max(p.phones, min(a.phones, maxPerPhoneQty))
			if current != nil && current.plan == p.name {
				o.Value = current.quantity
			}
		}
		for _, cycle := range []string{"month", "year"} {
			pp, ok := rl.billing.price(p.name, cycle)
			if !ok {
				continue
			}
			label := rl.billing.priceLabel(pp)
			if label == "" {
				label = map[string]string{"month": "Monthly", "year": "Yearly"}[cycle]
			}
			b := offerButton{Cycle: cycle, Label: label}
			if current != nil && current.plan == p.name && current.cycle == cycle && !o.PerPhone {
				b.Label, b.Current = "Current plan", true
			}
			o.Buttons = append(o.Buttons, b)
		}
		list = append(list, o)
	}
	return list
}

// choice reads the plan, cycle and phones a plans-page button posted.
func (rl *relay) choice(r *http.Request) (planPrice, int, error) {
	p, ok := rl.billing.price(r.PostFormValue("plan"), r.PostFormValue("cycle"))
	if !ok {
		return p, 0, errors.New("That plan isn't on sale.")
	}
	quantity := 1
	if p.plan == rl.billing.cfg.perPhone {
		least, _ := rl.store.plan(p.plan)
		n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("phones")))
		if err != nil || n < least.phones || n > maxPerPhoneQty {
			return p, 0, fmt.Errorf("Choose from %d to %d phones.", least.phones, maxPerPhoneQty)
		}
		quantity = n
	}
	return p, quantity, nil
}

// handleCheckout starts a Paddle checkout for the chosen plan and sends the browser to it.
func (rl *relay) handleCheckout(w http.ResponseWriter, r *http.Request) {
	a, token, ok := rl.billingAccount(w, r)
	if !ok {
		return
	}
	p, quantity, err := rl.choice(r)
	if err != nil {
		messagePage(w, http.StatusBadRequest, "Choose again", err.Error(), token)
		return
	}
	subs, err := rl.store.subscriptionsOf(a.id)
	if err != nil {
		rl.log.Printf("account=%d checkout failed: %v", a.id, err)
		messagePage(w, http.StatusServiceUnavailable, "Try again later", "Please try again in a few minutes.", token)
		return
	}
	if len(liveSubscriptions(subs)) > 0 {
		messagePage(w, http.StatusConflict, "This PBX has a subscription", "Change its plan on the plans page instead of buying a second one.", token)
		return
	}
	body := map[string]any{
		"items":       []map[string]any{{"price_id": p.id, "quantity": quantity}},
		"custom_data": map[string]string{"account": strconv.FormatInt(a.id, 10)},
	}
	if len(subs) > 0 && subs[0].customer != "" {
		body["customer_id"] = subs[0].customer // the same Paddle customer as before
	}
	var txn struct {
		ID       string `json:"id"`
		Checkout *struct {
			URL string `json:"url"`
		} `json:"checkout"`
	}
	err = rl.billing.paddle.call(r.Context(), http.MethodPost, "/transactions", body, &txn)
	if err == nil && (txn.ID == "" || txn.Checkout == nil || !strings.HasPrefix(txn.Checkout.URL, "https://")) {
		err = errors.New("Paddle gave no checkout link: set the default payment link (Paddle -> Checkout -> Checkout settings)")
	}
	if err != nil {
		rl.log.Printf("account=%d checkout for %s/%s failed: %v", a.id, p.plan, p.cycle, err)
		messagePage(w, http.StatusBadGateway, "Paddle didn't answer", "The checkout couldn't start. Please try again in a few minutes.", token)
		return
	}
	if err := rl.store.saveCheckout(txn.ID, a.id, p.plan, rl.clock()); err != nil {
		rl.log.Printf("account=%d saving checkout %s failed: %v", a.id, txn.ID, err)
		messagePage(w, http.StatusServiceUnavailable, "Try again later", "Please try again in a few minutes.", token)
		return
	}
	rl.log.Printf("account=%d checkout %s for %s/%s quantity=%d", a.id, txn.ID, p.plan, p.cycle, quantity)
	http.Redirect(w, r, txn.Checkout.URL, http.StatusSeeOther)
}

// liveSubscription is the account's subscription that a change applies to, or an answer page.
func (rl *relay) liveSubscription(w http.ResponseWriter, a *account, token string) (subscription, []subscription, bool) {
	subs, err := rl.store.subscriptionsOf(a.id)
	if err != nil {
		rl.log.Printf("account=%d billing failed: %v", a.id, err)
		messagePage(w, http.StatusServiceUnavailable, "Try again later", "Please try again in a few minutes.", token)
		return subscription{}, nil, false
	}
	live := liveSubscriptions(subs)
	if len(live) == 0 {
		messagePage(w, http.StatusConflict, "No subscription", "This PBX has no subscription to change: choose a plan on the plans page.", token)
		return subscription{}, subs, false
	}
	return live[0], subs, true
}

// handleChange changes the subscription's plan, billing cycle or phones, after a confirmation.
func (rl *relay) handleChange(w http.ResponseWriter, r *http.Request) {
	a, token, ok := rl.billingAccount(w, r)
	if !ok {
		return
	}
	p, quantity, err := rl.choice(r)
	if err != nil {
		messagePage(w, http.StatusBadRequest, "Choose again", err.Error(), token)
		return
	}
	sub, _, ok := rl.liveSubscription(w, a, token)
	if !ok {
		return
	}
	if sub.price == p.id && sub.quantity == quantity {
		messagePage(w, http.StatusOK, "Nothing to change", "That's the current plan.", token)
		return
	}
	choice := fmt.Sprintf("%s, billed %s", title(p.plan), cycleWords[p.cycle])
	if p.plan == rl.billing.cfg.perPhone {
		choice += fmt.Sprintf(", for %d phones", quantity)
	}
	if r.PostFormValue("confirm") != "yes" {
		fields := map[string]string{"plan": p.plan, "cycle": p.cycle, "confirm": "yes"}
		if p.plan == rl.billing.cfg.perPhone {
			fields["phones"] = strconv.Itoa(quantity)
		}
		lines := []string{"Change the subscription to " + choice + "?",
			"Paddle charges or credits the difference for the rest of the current period straight away, to the card on file."}
		covers := rl.store.phonesOf(p.plan)
		if p.plan == rl.billing.cfg.perPhone {
			covers = quantity
		}
		if covers > 0 && a.phones > covers {
			lines = append(lines, fmt.Sprintf("%d phones used the relay in the last 30 days: more than the new plan covers.", a.phones))
		}
		if label := rl.billing.priceLabel(p); label != "" {
			lines[0] = "Change the subscription to " + choice + " (" + label + ")?"
		}
		billingPage(w, http.StatusOK, billingView{Title: "Change plan", Lines: lines, Token: token, Back: true,
			Confirm: &confirmForm{Action: "/v1/billing/change", Button: "Change plan", Fields: fields}})
		return
	}
	body := map[string]any{
		"items":                  []map[string]any{{"price_id": p.id, "quantity": quantity}},
		"proration_billing_mode": "prorated_immediately",
	}
	if !rl.patchSubscription(w, r, a, token, sub.id, body, "change to "+p.plan+"/"+p.cycle) {
		return
	}
	messagePage(w, http.StatusOK, "Plan changed", "The subscription is now "+choice+".", token)
}

// handleResume takes back a scheduled cancellation or pause.
func (rl *relay) handleResume(w http.ResponseWriter, r *http.Request) {
	a, token, ok := rl.billingAccount(w, r)
	if !ok {
		return
	}
	sub, _, ok := rl.liveSubscription(w, a, token)
	if !ok {
		return
	}
	if sub.endAction == "" {
		messagePage(w, http.StatusOK, "Nothing to change", "The subscription isn't going to end: it renews as usual.", token)
		return
	}
	if !rl.patchSubscription(w, r, a, token, sub.id, map[string]any{"scheduled_change": nil}, "keep") {
		return
	}
	messagePage(w, http.StatusOK, "Subscription kept", "The subscription renews as usual.", token)
}

// patchSubscription asks Paddle for a change and applies the subscription it answers with; a
// webhook follows with the same news. It answers with a page itself when the change fails.
func (rl *relay) patchSubscription(w http.ResponseWriter, r *http.Request, a *account, token, id string, body any, what string) bool {
	var ps paddleSubscription
	err := rl.billing.paddle.call(r.Context(), http.MethodPatch, "/subscriptions/"+url.PathEscape(id), body, &ps)
	if err != nil {
		rl.log.Printf("account=%d subscription %s: %s failed: %v", a.id, id, what, err)
		text := "Paddle didn't make the change. Please try again in a few minutes, or use Manage payment, invoices or cancel."
		var pe *paddleError
		if errors.As(err, &pe) && pe.status/100 == 4 && pe.detail != "" {
			text = "Paddle didn't make the change: " + pe.detail
		}
		messagePage(w, http.StatusBadGateway, "Not changed", text, token)
		return false
	}
	if ps.ID != id {
		ps.ID = id
	}
	rl.log.Printf("account=%d subscription %s: %s", a.id, id, what)
	if ps.Status != "" {
		rl.applySubscription(ps, nil, rl.clock())
	}
	return true
}

// handlePortal sends the browser to Paddle's customer portal, signed in, for the card, invoices and
// cancelling.
func (rl *relay) handlePortal(w http.ResponseWriter, r *http.Request) {
	a, token, ok := rl.billingAccount(w, r)
	if !ok {
		return
	}
	subs, err := rl.store.subscriptionsOf(a.id)
	if err != nil || len(subs) == 0 || subs[0].customer == "" {
		if err != nil {
			rl.log.Printf("account=%d portal failed: %v", a.id, err)
		}
		messagePage(w, http.StatusConflict, "No subscription yet", "Choose a plan first: Paddle's customer page opens once the account has a subscription.", token)
		return
	}
	customer := subs[0].customer
	var ids []string
	for _, s := range subs {
		if s.customer == customer && len(ids) < 25 {
			ids = append(ids, s.id)
		}
	}
	var session struct {
		URLs struct {
			General struct {
				Overview string `json:"overview"`
			} `json:"general"`
		} `json:"urls"`
	}
	err = rl.billing.paddle.call(r.Context(), http.MethodPost, "/customers/"+url.PathEscape(customer)+"/portal-sessions",
		map[string]any{"subscription_ids": ids}, &session)
	if err == nil && !strings.HasPrefix(session.URLs.General.Overview, "https://") {
		err = errors.New("no portal link in Paddle's answer")
	}
	if err != nil {
		rl.log.Printf("account=%d portal session failed: %v", a.id, err)
		messagePage(w, http.StatusBadGateway, "Paddle didn't answer", "Please try again in a few minutes.", token)
		return
	}
	http.Redirect(w, r, session.URLs.General.Overview, http.StatusSeeOther)
}
