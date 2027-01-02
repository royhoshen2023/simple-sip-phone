package main

import (
	"database/sql"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type panelHarness struct {
	*accountHarness
	access *fakeAccess
	panel  *panel
	server *httptest.Server
	client *http.Client
}

func newPanelHarness(t *testing.T) *panelHarness {
	h := &panelHarness{accountHarness: newAccountHarness(t), access: newFakeAccess(t)}
	dataDir := t.TempDir()
	p, err := newPanel(h.relay, h.access.verifier(h.clock.now), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	h.panel = p
	h.server = httptest.NewServer(p.routes())
	t.Cleanup(h.server.Close)
	h.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return h
}

type page struct {
	status int
	header http.Header
	body   string
}

func (h *panelHarness) do(req *http.Request, token string) page {
	h.t.Helper()
	if token != "" {
		req.Header.Set(accessHeader, token)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return page{resp.StatusCode, resp.Header, string(b)}
}

func (h *panelHarness) token() string {
	return signToken(testKey(0), "kid-1", "RS256", goodClaims(h.clock.now()))
}

func (h *panelHarness) get(path string) page {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, h.server.URL+path, nil)
	return h.do(req, h.token())
}

// post sends a form as the panel's own page does: from its origin, with its token.
func (h *panelHarness) post(path string, form url.Values) page {
	h.t.Helper()
	form.Set("csrf", h.panel.csrf(testAdmin))
	return h.postRaw(path, form, h.server.URL)
}

func (h *panelHarness) postRaw(path string, form url.Values, origin string) page {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.server.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("origin", origin)
	}
	return h.do(req, h.token())
}

func (h *panelHarness) act(id string, action, value string, more ...string) page {
	h.t.Helper()
	form := url.Values{"action": {action}, "value": {value}}
	for i := 0; i+1 < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	return h.post("/accounts/"+id, form)
}

func (h *panelHarness) account(id int64) *account {
	h.t.Helper()
	a, err := h.store.accountByID(id, h.clock.now())
	if err != nil {
		h.t.Fatal(err)
	}
	return a
}

func TestPanelNeedsAccess(t *testing.T) {
	h := newPanelHarness(t)
	req := func() *http.Request { r, _ := http.NewRequest(http.MethodGet, h.server.URL+"/", nil); return r }
	if p := h.do(req(), ""); p.status != 403 || !strings.Contains(p.body, "only through Cloudflare Access") {
		t.Errorf("no token: %d %s", p.status, p.body)
	}
	other := goodClaims(h.clock.now())
	other["email"] = "someone@example.net"
	if p := h.do(req(), signToken(testKey(0), "kid-1", "RS256", other)); p.status != 403 {
		t.Errorf("another address: %d", p.status)
	}
	for _, path := range []string{"/", "/accounts", "/new", "/settings", "/panel.css"} {
		r, _ := http.NewRequest(http.MethodGet, h.server.URL+path, nil)
		if p := h.do(r, ""); p.status != 403 {
			t.Errorf("%s without a token: %d", path, p.status)
		}
	}
	p := h.get("/")
	if p.status != 200 {
		t.Fatalf("a good token: %d %s", p.status, p.body)
	}
	for name, want := range map[string]string{
		"content-security-policy": "default-src 'none'; style-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'",
		"cache-control":           "no-store, no-transform",
		"x-content-type-options":  "nosniff",
		"referrer-policy":         "same-origin",
		"x-frame-options":         "DENY",
	} {
		if got := p.header.Get(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if strings.Contains(p.body, "<script") || strings.Contains(p.body, " style=") || regexp.MustCompile(`\son[a-z]+=`).MatchString(p.body) {
		t.Error("the page has a script, an inline style or an event handler, which the CSP blocks")
	}
	if css := h.get("/panel.css"); css.status != 200 || !strings.HasPrefix(css.header.Get("content-type"), "text/css") {
		t.Errorf("css: %d %s", css.status, css.header.Get("content-type"))
	}
}

// The push listener has no panel.
func TestPanelIsNotOnThePushListener(t *testing.T) {
	h := newPanelHarness(t)
	for _, path := range []string{"/accounts", "/accounts/1", "/new", "/settings", "/panel.css"} {
		if a := h.accountHarness.call(http.MethodGet, path, "", "", accessHeader, h.token()); a.status != 404 {
			t.Errorf("GET %s on the push listener: %d", path, a.status)
		}
	}
	if a := h.accountHarness.call(http.MethodGet, "/", "", "", accessHeader, h.token()); strings.Contains(a.raw, "Overview") {
		t.Error("the push listener's / is the panel")
	}
	if a := h.accountHarness.call(http.MethodPost, "/backup", "", "", accessHeader, h.token()); a.status != 404 && a.status != 405 {
		t.Errorf("POST /backup on the push listener: %d", a.status)
	}
}

func TestPanelForms(t *testing.T) {
	h := newPanelHarness(t)
	h.register("a@example.com")
	form := func() url.Values { return url.Values{"action": {"confirm"}} }
	if p := h.postRaw("/accounts/1", form(), h.server.URL); p.status != 403 || !strings.Contains(p.body, "token") {
		t.Errorf("no CSRF token: %d", p.status)
	}
	f := form()
	f.Set("csrf", h.panel.csrf("someone@example.net"))
	if p := h.postRaw("/accounts/1", f, h.server.URL); p.status != 403 {
		t.Errorf("another address's token: %d", p.status)
	}
	f = form()
	f.Set("csrf", h.panel.csrf(testAdmin))
	for _, origin := range []string{"", "https://evil.example.net", "null"} {
		if p := h.postRaw("/accounts/1", f, origin); p.status != 403 {
			t.Errorf("origin %q: %d", origin, p.status)
		}
	}
	if !h.account(1).confirmed.IsZero() {
		t.Fatal("a refused form changed the account")
	}
	if p := h.postRaw("/accounts/1", f, h.server.URL); p.status != 303 || p.header.Get("location") != "/accounts/1?done=confirm" {
		t.Errorf("the panel's own form: %d %s", p.status, p.header.Get("location"))
	}
	// Browsers say where a request comes from in Sec-Fetch-Site; it wins over Origin.
	for site, want := range map[string]int{"same-origin": 303, "same-site": 403, "cross-site": 403, "none": 403} {
		for _, origin := range []string{"null", h.server.URL} {
			req, _ := http.NewRequest(http.MethodPost, h.server.URL+"/accounts/1", strings.NewReader(f.Encode()))
			req.Header.Set("content-type", "application/x-www-form-urlencoded")
			req.Header.Set("origin", origin)
			req.Header.Set("sec-fetch-site", site)
			if p := h.do(req, h.token()); p.status != want {
				t.Errorf("sec-fetch-site %s, origin %s: %d", site, origin, p.status)
			}
		}
	}
	// A tunnel route with its own Host header: cloudflared passes the public hostname in X-Forwarded-Host.
	req, _ := http.NewRequest(http.MethodPost, h.server.URL+"/accounts/1", strings.NewReader(f.Encode()))
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Host = "relay:8091"
	req.Header.Set("origin", "https://admin.example.com")
	if p := h.do(req, h.token()); p.status != 403 {
		t.Errorf("another host: %d", p.status)
	}
	req, _ = http.NewRequest(http.MethodPost, h.server.URL+"/accounts/1", strings.NewReader(f.Encode()))
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.Host = "relay:8091"
	req.Header.Set("origin", "https://admin.example.com")
	req.Header.Set("x-forwarded-host", "admin.example.com")
	if p := h.do(req, h.token()); p.status != 303 {
		t.Errorf("X-Forwarded-Host: %d", p.status)
	}
	// Changes are POST only.
	if p := h.get("/backup"); p.status != 405 {
		t.Errorf("GET /backup: %d", p.status)
	}
	// A new start makes the old pages' tokens stale.
	old := h.panel.csrf(testAdmin)
	p2, _ := newPanel(h.relay, h.access.verifier(h.clock.now), t.TempDir())
	if p2.csrf(testAdmin) == old {
		t.Error("the CSRF secret is the same after a restart")
	}
}

func TestPanelAccountActions(t *testing.T) {
	h := newPanelHarness(t)
	key, _ := h.register("a@example.com")
	if p := h.push(key, nil); p.status != 200 {
		t.Fatal(p.status)
	}

	if p := h.act("1", "plan", "unlimited"); p.status != 303 || h.account(1).ownPlan != "unlimited" {
		t.Errorf("plan: %d %s", p.status, h.account(1).ownPlan)
	}
	if p := h.act("1", "plan", "gold"); p.status != 422 || !strings.Contains(p.body, "There&#39;s no plan &#34;gold&#34;") {
		t.Errorf("unknown plan: %d", p.status)
	}
	if p := h.act("1", "until", "2027-06-30"); p.status != 303 || !h.account(1).accessUntil.Equal(date("2027-06-30")) {
		t.Errorf("until: %d %v", p.status, h.account(1).accessUntil)
	}
	if p := h.act("1", "until", "30/06/2027"); p.status != 422 {
		t.Errorf("a bad date: %d", p.status)
	}
	if p := h.act("1", "until", ""); p.status != 303 || !h.account(1).accessUntil.IsZero() {
		t.Errorf("no end date: %d", p.status)
	}
	h.act("1", "note", "Invoice\n2027-014\t ")
	if n := h.account(1).note; n != "Invoice 2027-014" {
		t.Errorf("note %q", n)
	}
	h.act("1", "confirm", "")
	if h.account(1).confirmed.IsZero() {
		t.Error("confirm")
	}
	h.act("1", "suspend", "")
	if p := h.push(key, nil); p.status != 403 {
		t.Errorf("a push while suspended: %d", p.status)
	}
	h.act("1", "resume", "")
	if p := h.push(key, nil); p.status != 200 {
		t.Errorf("a push after resuming: %d", p.status)
	}

	// A new key is shown once; the old one stops.
	p := h.act("1", "newkey", "")
	newKey := regexp.MustCompile(`ssr_[A-Za-z0-9_-]{43}`).FindString(p.body)
	if p.status != 200 || newKey == "" || newKey == key {
		t.Fatalf("new key: %d %q", p.status, newKey)
	}
	if a := h.push(key, nil); a.status != 401 || a.body["reason"] != "BadKey" {
		t.Errorf("the old key: %d %s", a.status, a.raw)
	}
	if a := h.push(newKey, nil); a.status != 200 {
		t.Errorf("the new key: %d", a.status)
	}
	if page := h.get("/accounts/1"); strings.Contains(page.body, newKey) {
		t.Error("the account's page shows the key again")
	}

	if p := h.act("1", "delete", "", "confirm", "2"); p.status != 422 {
		t.Errorf("delete with the wrong number: %d", p.status)
	}
	h.account(1)
	if p := h.act("1", "delete", "", "confirm", " 1 "); p.status != 303 || p.header.Get("location") != "/accounts?done=deleted" {
		t.Errorf("delete: %d", p.status)
	}
	if _, err := h.store.accountByID(1, h.clock.now()); err != errNoAccount {
		t.Errorf("after delete: %v", err)
	}

	for path, want := range map[string]int{"/accounts/1": 404, "/accounts/x": 404, "/accounts/-3": 404} {
		if p := h.get(path); p.status != want {
			t.Errorf("GET %s: %d", path, p.status)
		}
	}
	if p := h.act("1", "confirm", ""); p.status != 404 {
		t.Errorf("an action on a deleted account: %d", p.status)
	}
	h.register("b@example.com")
	if p := h.act("2", "rename", ""); p.status != 400 {
		t.Errorf("an unknown action: %d", p.status)
	}
	if logs := h.logs.String(); strings.Contains(logs, "@example.com") {
		t.Errorf("an email address in the log:\n%s", logs)
	}
	if !strings.Contains(h.logs.String(), "panel: account=1 until=2027-06-30") {
		t.Errorf("log:\n%s", h.logs.String())
	}
}

func TestPanelNewAccount(t *testing.T) {
	h := newPanelHarness(t)
	p := h.post("/new", url.Values{"email": {" Office@Example.com "}, "label": {"Example Ltd"}, "plan": {"unlimited"}, "until": {"2027-12-31"}})
	key := regexp.MustCompile(`ssr_[A-Za-z0-9_-]{43}`).FindString(p.body)
	if p.status != 200 || key == "" {
		t.Fatalf("add: %d %s", p.status, p.body)
	}
	a := h.account(1)
	if a.email != "Office@Example.com" || a.label != "Example Ltd" || a.ownPlan != "unlimited" || a.confirmed.IsZero() || !a.accessUntil.Equal(date("2027-12-31")) {
		t.Errorf("the account: %+v", a)
	}
	if push := h.push(key, nil); push.status != 200 {
		t.Errorf("its key: %d", push.status)
	}
	if n := len(h.mailer.all()); n != 0 {
		t.Errorf("emails sent: %d", n)
	}
	if p := h.post("/new", url.Values{"email": {"not an address"}, "plan": {"free"}}); p.status != 422 || !strings.Contains(p.body, "value=\"not an address\"") {
		t.Errorf("a bad address: %d", p.status)
	}
	if p := h.post("/new", url.Values{"email": {"x@example.com"}, "plan": {"gold"}}); p.status != 422 {
		t.Errorf("an unknown plan: %d", p.status)
	}
	if p := h.post("/new", url.Values{"email": {"x@example.com"}, "plan": {"free"}, "until": {"soon"}}); p.status != 422 {
		t.Errorf("a bad date: %d", p.status)
	}
	if list, _ := h.store.accounts(h.clock.now()); len(list) != 1 {
		t.Errorf("accounts: %d", len(list))
	}
}

func TestPanelSettings(t *testing.T) {
	h := newPanelHarness(t)
	h.relay.keylessUntil = date("2027-06-30")
	setting := func(action, value string) page {
		return h.post("/settings", url.Values{"action": {action}, "value": {value}})
	}

	if p := h.get("/settings"); !strings.Contains(p.body, "2027-06-30") || !strings.Contains(p.body, "KEYLESS_UNTIL in .env") {
		t.Errorf("settings page: %s", p.body)
	}
	if p := setting("cutoff", "2027-01-10"); p.status != 303 || p.header.Get("location") != "/settings?done=cutoff" {
		t.Errorf("save cut-off: %d %s", p.status, p.header.Get("location"))
	}
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["keylessUntil"] != "2027-01-10" {
		t.Errorf("info: %s", a.raw)
	}
	if a := h.push("", nil); a.status != 401 {
		t.Errorf("a keyless push after the saved date: %d", a.status)
	}
	if p := setting("cutoff", "tomorrow"); p.status != 422 {
		t.Errorf("a bad date: %d", p.status)
	}
	setting("cutoff-env", "")
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["keylessUntil"] != "2027-06-30" {
		t.Errorf("info after reset: %s", a.raw)
	}

	h.register("a@example.com") // free
	if p := setting("plans", "starter:3, free:5,unlimited:0"); p.status != 303 || p.header.Get("location") != "/settings?done=plans" {
		t.Errorf("save plans: %d %s", p.status, p.body)
	}
	if a := h.call(http.MethodGet, "/v1/info", "", ""); a.body["signupPlan"].(map[string]any)["name"] != "starter" {
		t.Errorf("info after new plans: %s", a.raw)
	}
	if p := setting("plans", "unlimited:0"); p.status != 422 || !strings.Contains(p.body, "1 account(s) are on the free plan") ||
		!strings.Contains(p.body, `value="unlimited:0"`) {
		t.Errorf("dropping a plan in use: %d", p.status)
	}
	for _, bad := range []string{"", "free", "free:-1", "free:5,free:6", "<b>:5"} {
		if p := setting("plans", bad); p.status != 422 {
			t.Errorf("plans %q: %d", bad, p.status)
		}
	}
	if p := setting("plans-env", ""); p.status != 303 || h.store.plansSaved() {
		t.Errorf("plans from .env: %d", p.status)
	}
	if p := setting("other", ""); p.status != 400 {
		t.Errorf("unknown setting: %d", p.status)
	}
}

func TestPanelPages(t *testing.T) {
	h := newPanelHarness(t)
	key, _ := h.register("a@example.com")
	h.store.db.Exec(`UPDATE accounts SET label = '<script>alert(1)</script>', note = '"><img src=x>' WHERE id = 1`)
	for i := 0; i < 7; i++ {
		h.push(key, map[string]any{"token": token(i)})
	}
	h.push("", nil)
	h.register("b@example.com")
	h.store.setPlan(2, "unlimited")
	h.store.setAccessUntil(2, date("2027-01-15"))
	h.store.setSuspended(2, true)

	for _, path := range []string{"/", "/accounts", "/accounts?q=alert", "/accounts?q=%231", "/accounts?state=over", "/accounts?state=ending&plan=unlimited",
		"/accounts?state=look", "/accounts/1", "/accounts/2", "/new", "/settings"} {
		p := h.get(path)
		if p.status != 200 {
			t.Errorf("%s: %d %s", path, p.status, p.body)
			continue
		}
		if strings.Contains(p.body, "<script>") || strings.Contains(p.body, "<img src") {
			t.Errorf("%s: the PBX's name or note isn't escaped", path)
		}
		// The CSP allows only panel.css: an inline style or a script would be refused by the browser.
		if m := regexp.MustCompile(`\sstyle="|<style|<script`).FindString(p.body); m != "" {
			t.Errorf("%s: has %q, which the CSP blocks", path, m)
		}
		// A button outside its form (form="…") must name a form on the same page.
		for _, m := range regexp.MustCompile(`<button[^>]*\sform="([^"]+)"`).FindAllStringSubmatch(p.body, -1) {
			if !strings.Contains(p.body, `<form id="`+m[1]+`"`) {
				t.Errorf("%s: a button submits form %q, which isn't on the page", path, m[1])
			}
		}
	}
	if !strings.Contains(h.get("/accounts/2").body, `form="clear-until"`) {
		t.Error("an account with an access date has no Remove the date button")
	}
	// A browser sends every field of a form, so two with one name would send both values, and the
	// panel would read the first: each form's names must be its own.
	formRE, nameRE := regexp.MustCompile(`(?s)<form.*?</form>`), regexp.MustCompile(`\sname="([^"]+)"`)
	for _, path := range []string{"/accounts/1", "/accounts/2", "/new", "/settings", "/accounts"} {
		for _, form := range formRE.FindAllString(h.get(path).body, -1) {
			seen := map[string]bool{}
			for _, m := range nameRE.FindAllStringSubmatch(form, -1) {
				if seen[m[1]] {
					t.Errorf("%s: a form has two fields named %q:\n%s", path, m[1], form)
				}
				seen[m[1]] = true
			}
		}
	}
	over := h.get("/accounts?state=over").body
	if !strings.Contains(over, "/accounts/1") || strings.Contains(over, `href="/accounts/2"`) {
		t.Error("the over-plan filter")
	}
	ending := h.get("/accounts?state=ending").body
	if !strings.Contains(ending, `href="/accounts/2"`) || strings.Contains(ending, `href="/accounts/1"`) {
		t.Error("the ending filter")
	}
	overview := h.get("/").body
	for _, want := range []string{"&lt;script&gt;", "over its plan", "plan ends 2027-01-15", "suspended", "<svg class=\"chart\""} {
		if !strings.Contains(overview, want) {
			t.Errorf("the overview has no %q", want)
		}
	}
	acct := h.get("/accounts/1").body
	for _, want := range []string{"7/5", "beyond the plan", "iPhone", "a@example.com", "&lt;script&gt;", "&#34;&gt;&lt;img src=x&gt;"} {
		if !strings.Contains(acct, want) {
			t.Errorf("the account page has no %q", want)
		}
	}
}

func TestPanelBackup(t *testing.T) {
	h := newPanelHarness(t)
	h.register("a@example.com")
	p := h.post("/backup", url.Values{})
	if p.status != 200 || !strings.HasPrefix(p.body, "SQLite format 3\x00") ||
		!strings.HasPrefix(p.header.Get("content-disposition"), `attachment; filename="relay-2027-01-10.db"`) {
		t.Fatalf("backup: %d %q", p.status, p.header.Get("content-disposition"))
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	os.WriteFile(path, []byte(p.body), 0o600)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM accounts`).Scan(&n); err != nil || n != 1 {
		t.Errorf("accounts in the backup: %d %v", n, err)
	}
	// The copy next to the database is gone.
	left, _ := filepath.Glob(filepath.Join(h.panel.dataDir, "backup-*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestChart(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	days := []dayCount{{day: now.Add(-24 * time.Hour), delivered: 2, refused: 1, failed: 1}, {day: now, delivered: 0}}
	c := makeChart(days)
	if c.Max != 4 || len(c.Bars) != 2 || c.Width != 20 || c.Plot != 60 {
		t.Fatalf("%+v", c)
	}
	b := c.Bars[0]
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	// The highest day fills the plot exactly, with a 2px gap between its parts.
	if !near(b.YF, 0) || !near(b.YD+b.HD, 60) || !near(b.YR+b.HR+chartGap, b.YD) || !near(b.YF+b.HF+chartGap, b.YR) {
		t.Errorf("stacking: %+v", b)
	}
	if !near(b.HD, 2*b.HR) || !near(b.HR, b.HF) {
		t.Errorf("heights out of proportion: %+v", b)
	}
	// Thin bars centred in their slot; the hover area is the whole slot.
	if !near(b.W, 6) || !near(b.X, 2) || !near(b.HitX, 0) || !near(b.HitW, 10) || !near(c.Bars[1].X, 12) {
		t.Errorf("geometry: %+v %+v", b, c.Bars[1])
	}
	if c.Bars[1].HD != 0 || c.Bars[1].HR != 0 || c.Bars[1].HF != 0 {
		t.Errorf("an empty day: %+v", c.Bars[1])
	}
	// A small part is still visible.
	small := makeChart([]dayCount{{day: now, delivered: 1000, failed: 1}})
	if small.Bars[0].HF < chartMin {
		t.Errorf("a part of 1 in 1001: %v", small.Bars[0].HF)
	}
	// The table view: newest first.
	if len(c.Rows) != 2 || c.Rows[0].Day != "2027-01-10" || c.Rows[1] != (chartRow{"2027-01-09", 2, 1, 1, 4}) {
		t.Errorf("rows: %+v", c.Rows)
	}
	if empty := makeChart(nil); empty.Max != 0 || len(empty.Bars) != 0 || len(empty.Rows) != 0 {
		t.Errorf("empty: %+v", empty)
	}
}
