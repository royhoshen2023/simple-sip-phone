package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The admin panel: web pages for what "relay admin" does, plus push counts and settings. It has
// its own listener (ADMIN_LISTEN), which only cloudflared reaches, behind Cloudflare Access; each
// request's Access token is checked here too (access.go). Pages are rendered on the server and
// have no JavaScript.

//go:embed panel
var panelFiles embed.FS

type panel struct {
	rl      *relay
	access  *accessVerifier
	dataDir string
	secret  []byte // for the forms' CSRF token; new at each start
	pages   map[string]*template.Template
}

type emailKey struct{}

func newPanel(rl *relay, access *accessVerifier, dataDir string) (*panel, error) {
	p := &panel{rl: rl, access: access, dataDir: dataDir, secret: make([]byte, 32), pages: map[string]*template.Template{}}
	rand.Read(p.secret)
	funcs := template.FuncMap{"date": day}
	for _, name := range []string{"overview", "accounts", "account", "new", "key", "settings"} {
		t, err := template.New("").Funcs(funcs).ParseFS(panelFiles, "panel/layout.html", "panel/"+name+".html")
		if err != nil {
			return nil, err
		}
		p.pages[name] = t
	}
	return p, nil
}

func (p *panel) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.overview)
	mux.HandleFunc("GET /accounts", p.accountList)
	mux.HandleFunc("GET /accounts/{id}", p.accountPage)
	mux.HandleFunc("POST /accounts/{id}", p.accountAction)
	mux.HandleFunc("GET /new", p.newForm)
	mux.HandleFunc("POST /new", p.newAccount)
	mux.HandleFunc("GET /settings", p.settingsPage)
	mux.HandleFunc("POST /settings", p.settingsAction)
	mux.HandleFunc("POST /backup", p.backup)
	mux.HandleFunc("GET /panel.css", p.css)
	return p.guard(mux)
}

// guard lets a request through only with a good Access token, and a POST only from the panel's own
// pages, with their token.
func (p *panel) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("content-security-policy", "default-src 'none'; style-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("cache-control", "no-store, no-transform") // no-transform: Cloudflare leaves the email addresses alone
		h.Set("x-content-type-options", "nosniff")
		// same-origin, not no-referrer: under no-referrer, browsers send "Origin: null" with every POST,
		// and the panel's own forms would be refused.
		h.Set("referrer-policy", "same-origin")
		h.Set("x-frame-options", "DENY")

		email, err := p.access.verify(r.Context(), r.Header.Get(accessHeader))
		if err != nil {
			p.rl.log.Printf("panel: refused %s %s: %v", r.Method, r.URL.Path, err)
			denied(w, err.Error())
			return
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
			if !sameOrigin(r) {
				p.rl.log.Printf("panel: refused %s %s: not from the panel's own page (sec-fetch-site %q, origin %q, host %q)",
					r.Method, r.URL.Path, r.Header.Get("sec-fetch-site"), r.Header.Get("origin"), r.Host)
				denied(w, "This form didn't come from the panel's own page.")
				return
			}
			if !hmac.Equal([]byte(r.PostFormValue("csrf")), []byte(p.csrf(email))) {
				p.rl.log.Printf("panel: refused %s %s: the form's token is missing or old", r.Method, r.URL.Path)
				denied(w, "The form's token is missing or out of date (the relay restarted?). Go back, reload the page and try again.")
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), emailKey{}, email)))
	})
}

func denied(w http.ResponseWriter, why string) {
	w.Header().Set("content-type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, "The SipPhone relay's admin panel opens only through Cloudflare Access, for the addresses in ADMIN_EMAILS.\n\n%s\n", why)
}

// sameOrigin: is this POST from one of the panel's own pages? Browsers say so in Sec-Fetch-Site. An
// older browser without it sends Origin, which must be the panel's own host: cloudflared passes the
// public hostname on as Host, or in X-Forwarded-Host when its route sets another Host header.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("sec-fetch-site"); site != "" {
		return site == "same-origin"
	}
	origin := r.Header.Get("origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host) || strings.EqualFold(u.Host, r.Header.Get("x-forwarded-host"))
}

func (p *panel) csrf(email string) string {
	m := hmac.New(sha256.New, p.secret)
	m.Write([]byte(email))
	return hex.EncodeToString(m.Sum(nil))
}

func signedIn(r *http.Request) string {
	email, _ := r.Context().Value(emailKey{}).(string)
	return email
}

// view is what every page gets.
type view struct {
	Title, Nav, Email, CSRF, Done, Error string
	Data                                 any
}

func (p *panel) render(w http.ResponseWriter, r *http.Request, status int, name string, v view) {
	v.Email = signedIn(r)
	v.CSRF = p.csrf(v.Email)
	if v.Done == "" {
		v.Done = doneText[r.URL.Query().Get("done")]
	}
	var buf bytes.Buffer
	if err := p.pages[name].ExecuteTemplate(&buf, "layout", v); err != nil {
		p.rl.log.Printf("panel: page %s failed: %v", name, err)
		http.Error(w, "The page couldn't be made: see the relay's log.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// The messages after a change: the page is loaded again with ?done=<code>.
var doneText = map[string]string{
	"plan":    "Plan changed.",
	"until":   "Access date saved.",
	"note":    "Note saved.",
	"confirm": "Email confirmed.",
	"suspend": "Suspended: its pushes are refused until you resume them.",
	"resume":  "Resumed.",
	"deleted": "Account deleted.",
	"cutoff":  "Saved.",
	"plans":   "Plans saved.",
}

func (p *panel) failed(w http.ResponseWriter, what string, err error) {
	p.rl.log.Printf("panel: %s failed: %v", what, err)
	http.Error(w, "The relay's database answered with an error: see the relay's log.", http.StatusInternalServerError)
}

func (p *panel) css(w http.ResponseWriter, r *http.Request) {
	b, err := panelFiles.ReadFile("panel/panel.css")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("content-type", "text/css; charset=utf-8")
	w.Write(b)
}

// Views: exported copies of the store's records, for the templates.

type accountView struct {
	ID                                                   int64
	Email, Label, Note, Plan, OwnPlan, PlanAfter         string
	Created, Confirmed, OverSince, LastUsed, AccessUntil time.Time
	Suspended                                            bool
}

func viewOf(a *account) accountView {
	return accountView{a.id, a.email, a.label, a.note, a.plan, a.ownPlan, a.planAfter,
		a.created, a.confirmed, a.overSince, a.lastUsed, a.accessUntil, a.suspended}
}

type countView struct{ Delivered, Refused, Failed, Total int }

func countOf(c dayCount) countView { return countView{c.delivered, c.refused, c.failed, c.total()} }

func sumDays(days []dayCount) countView {
	var c dayCount
	for _, d := range days {
		c.delivered += d.delivered
		c.refused += d.refused
		c.failed += d.failed
	}
	return countOf(c)
}

type planView struct {
	Name             string
	Phones, Accounts int
}

type tag struct{ Text, Kind string }

// tags say what state an account is in.
func tags(a *account, now time.Time) []tag {
	var t []tag
	if a.suspended {
		t = append(t, tag{"suspended", "bad"})
	}
	if a.confirmed.IsZero() {
		if by := a.created.Add(confirmWithin); now.Before(by) {
			t = append(t, tag{"confirm by " + day(by), "warn"})
		} else {
			t = append(t, tag{"not confirmed: refused", "bad"})
		}
	}
	if a.phoneLimit > 0 && a.phones > a.phoneLimit {
		t = append(t, tag{"over its plan", "warn"})
	}
	if a.accessEnding(now) {
		t = append(t, tag{"plan ends " + day(a.accessUntil), "warn"})
	}
	if a.plan != a.ownPlan {
		t = append(t, tag{a.ownPlan + " ended " + day(a.accessUntil), "info"})
	}
	if len(t) == 0 {
		t = append(t, tag{"ok", "ok"})
	}
	return t
}

func needsLook(t []tag) bool {
	for _, x := range t {
		if x.Kind == "warn" || x.Kind == "bad" {
			return true
		}
	}
	return false
}

type row struct {
	A      accountView
	Tags   []tag
	Phones string
	Until  string
	Week   countView
	a      *account
}

func (p *panel) rows(now time.Time) ([]row, error) {
	list, err := p.rl.store.accounts(now)
	if err != nil {
		return nil, err
	}
	week, err := p.rl.store.pushesByAccount(7, now)
	if err != nil {
		return nil, err
	}
	rows := make([]row, len(list))
	for i, a := range list {
		until := ""
		if !a.accessUntil.IsZero() && a.plan == a.ownPlan && a.ownPlan != a.planAfter {
			until = day(a.accessUntil)
		}
		rows[i] = row{viewOf(a), tags(a, now), phonesText(a), until, countOf(week[a.id]), a}
	}
	return rows, nil
}

// chart is a bar chart of daily pushes, drawn in SVG by the template, with the same numbers as a
// table under it. The SVG is stretched to the card's width and 160px high (panel.css), so a viewBox
// unit is 160/Plot pixels high.
type chart struct {
	Bars               []bar
	Rows               []chartRow // newest first, for the table view
	Width, Plot        int
	Max                int
	First, Last, Label string
}

type bar struct {
	X, W, YD, HD, YR, HR, YF, HF float64
	HitX, HitW                   float64 // the hover area: the day's whole slot
	Title                        string
}

type chartRow struct {
	Day                               string
	Delivered, Refused, Failed, Total int
}

const (
	chartStep = 10.0 // viewBox units per day
	chartBar  = 6.0  // the bar: 60% of the slot, the rest is air
	chartPlot = 60.0 // viewBox height
	chartGap  = 0.75 // 2px at 160px high: the surface gap between stacked parts
	chartMin  = 0.4  // a part above zero is never thinner than about 1px
)

func makeChart(days []dayCount) chart {
	c := chart{Width: int(chartStep) * len(days), Plot: int(chartPlot)}
	for _, d := range days {
		c.Max = max(c.Max, d.total())
	}
	// Room for the two gaps, so the highest day reaches the top exactly.
	scale := (chartPlot - 2*chartGap) / float64(max(c.Max, 1))
	height := func(n int) float64 {
		if n == 0 {
			return 0
		}
		return max(float64(n)*scale, chartMin)
	}
	total := 0
	for i, d := range days {
		b := bar{X: float64(i)*chartStep + (chartStep-chartBar)/2, W: chartBar, HitX: float64(i) * chartStep, HitW: chartStep,
			HD: height(d.delivered), HR: height(d.refused), HF: height(d.failed)}
		// Stacked from the baseline: delivered, then refused by the relay, then by Apple or Google,
		// each a gap above the part below it.
		top := chartPlot
		place := func(h float64) float64 {
			if h == 0 {
				return top
			}
			if top < chartPlot {
				top -= chartGap
			}
			top -= h
			return top
		}
		b.YD = place(b.HD)
		b.YR = place(b.HR)
		b.YF = place(b.HF)
		b.Title = fmt.Sprintf("%s: %d delivered, %d refused by the relay, %d by Apple or Google", day(d.day), d.delivered, d.refused, d.failed)
		c.Bars = append(c.Bars, b)
		total += d.total()
	}
	for i := len(days) - 1; i >= 0; i-- {
		d := days[i]
		c.Rows = append(c.Rows, chartRow{day(d.day), d.delivered, d.refused, d.failed, d.total()})
	}
	if len(days) > 0 {
		c.First, c.Last = day(days[0].day), day(days[len(days)-1].day)
	}
	c.Label = fmt.Sprintf("%d pushes from %s to %s", total, c.First, c.Last)
	return c
}

// Pages

func (p *panel) cutoffSource() string {
	if _, ok := p.rl.store.savedKeylessUntil(); ok {
		return "saved here"
	}
	if p.rl.keylessUntil.IsZero() {
		return "KEYLESS_UNTIL isn't set in .env"
	}
	return "KEYLESS_UNTIL in .env"
}

func (p *panel) overview(w http.ResponseWriter, r *http.Request) {
	now := p.rl.clock()
	st := p.rl.store
	rows, err := p.rows(now)
	if err != nil {
		p.failed(w, "overview", err)
		return
	}
	month, err := st.pushDays(-1, 30, now)
	if err != nil {
		p.failed(w, "overview", err)
		return
	}
	keyless, err := st.pushDays(0, 7, now)
	if err != nil {
		p.failed(w, "overview", err)
		return
	}
	providers, err := st.phonesByProvider(now)
	if err != nil {
		p.failed(w, "overview", err)
		return
	}
	d := struct {
		Accounts int
		ByPlan   []struct {
			Name            string
			Limit, Accounts int
		}
		Unconfirmed, Over, Ending, Suspended int
		Phones, IPhones, Androids            int
		Today, Week, Month                   countView
		Chart                                chart
		KeylessWeek                          int
		Cutoff, CutoffSource                 string
		Attention                            []row
	}{Accounts: len(rows), Chart: makeChart(month), CutoffSource: p.cutoffSource()}
	byPlan := map[string]int{}
	for _, x := range rows {
		a := x.a
		byPlan[a.plan]++
		if a.confirmed.IsZero() {
			d.Unconfirmed++
		}
		if a.phoneLimit > 0 && a.phones > a.phoneLimit {
			d.Over++
		}
		if a.accessEnding(now) {
			d.Ending++
		}
		if a.suspended {
			d.Suspended++
		}
		if needsLook(x.Tags) {
			d.Attention = append(d.Attention, x)
		}
	}
	for _, pl := range st.plansNow() {
		d.ByPlan = append(d.ByPlan, struct {
			Name            string
			Limit, Accounts int
		}{pl.name, pl.phones, byPlan[pl.name]})
		delete(byPlan, pl.name)
	}
	for name, n := range byPlan { // plans no longer in the list
		d.ByPlan = append(d.ByPlan, struct {
			Name            string
			Limit, Accounts int
		}{name, 0, n})
	}
	d.IPhones = providers["apns"] + providers["apns.dev"]
	d.Androids = providers["fcm"]
	d.Phones = d.IPhones + d.Androids
	d.Today = countOf(month[len(month)-1])
	d.Week = sumDays(month[len(month)-7:])
	d.Month = sumDays(month)
	d.KeylessWeek = sumDays(keyless).Total
	if c := p.rl.cutoff(); !c.IsZero() {
		d.Cutoff = day(c)
	}
	p.render(w, r, http.StatusOK, "overview", view{Title: "Overview", Nav: "overview", Data: d})
}

type option struct{ Value, Text string }

var stateOptions = []option{
	{"", "any"}, {"look", "needs a look"}, {"unconfirmed", "not confirmed"}, {"over", "over its plan"},
	{"ending", "plan ends within 14 days"}, {"ended", "plan ended"}, {"suspended", "suspended"},
}

func matchesState(x row, state string, now time.Time) bool {
	a := x.a
	switch state {
	case "look":
		return needsLook(x.Tags)
	case "unconfirmed":
		return a.confirmed.IsZero()
	case "over":
		return a.phoneLimit > 0 && a.phones > a.phoneLimit
	case "ending":
		return a.accessEnding(now)
	case "ended":
		return a.plan != a.ownPlan
	case "suspended":
		return a.suspended
	}
	return true
}

func (p *panel) accountList(w http.ResponseWriter, r *http.Request) {
	now := p.rl.clock()
	rows, err := p.rows(now)
	if err != nil {
		p.failed(w, "accounts", err)
		return
	}
	q := r.URL.Query()
	d := struct {
		Q, Plan, State string
		Plans          []string
		States         []option
		Rows           []row
		Total          int
	}{Q: strings.TrimSpace(q.Get("q")), Plan: q.Get("plan"), State: q.Get("state"), States: stateOptions, Total: len(rows)}
	for _, pl := range p.rl.store.plansNow() {
		d.Plans = append(d.Plans, pl.name)
	}
	needle := strings.ToLower(strings.TrimPrefix(d.Q, "#"))
	for _, x := range rows {
		if needle != "" && strconv.FormatInt(x.a.id, 10) != needle &&
			!strings.Contains(strings.ToLower(x.a.email), needle) && !strings.Contains(strings.ToLower(x.a.label), needle) {
			continue
		}
		if d.Plan != "" && x.a.plan != d.Plan {
			continue
		}
		if !matchesState(x, d.State, now) {
			continue
		}
		d.Rows = append(d.Rows, x)
	}
	p.render(w, r, http.StatusOK, "accounts", view{Title: "Accounts", Nav: "accounts", Data: d})
}

func (p *panel) accountID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

type phoneView struct {
	Token, Kind, Counted string
	First, Last          time.Time
}

func (p *panel) accountPage(w http.ResponseWriter, r *http.Request) {
	p.showAccount(w, r, http.StatusOK, "")
}

func (p *panel) showAccount(w http.ResponseWriter, r *http.Request, status int, problem string) {
	id, ok := p.accountID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	now := p.rl.clock()
	st := p.rl.store
	a, err := st.accountByID(id, now)
	if errors.Is(err, errNoAccount) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		p.failed(w, "account", err)
		return
	}
	phones, err := st.phonesOfAccount(id)
	if err != nil {
		p.failed(w, "account", err)
		return
	}
	days, err := st.pushDays(id, 30, now)
	if err != nil {
		p.failed(w, "account", err)
		return
	}
	d := struct {
		A                      accountView
		Tags                   []tag
		Notices                []string
		Plans                  []planView
		Phones                 []phoneView
		PhonesText, UntilValue string
		GraceUntil             time.Time
		OnSignupPlan           bool
		Chart                  chart
		Month                  countView
	}{A: viewOf(a), Tags: tags(a, now), Notices: accountNotices(a, now, p.rl.mail != nil), PhonesText: phonesText(a),
		GraceUntil: a.overSince.Add(overLimitGrace), OnSignupPlan: a.ownPlan == a.planAfter, Chart: makeChart(days), Month: sumDays(days)}
	if !a.accessUntil.IsZero() {
		d.UntilValue = day(a.accessUntil)
	}
	for _, pl := range st.plansNow() {
		d.Plans = append(d.Plans, planView{Name: pl.name, Phones: pl.phones})
	}
	if !hasPlan(st.plansNow(), a.ownPlan) {
		d.Plans = append(d.Plans, planView{Name: a.ownPlan})
	}
	active, counted := now.Add(-phoneActive), 0
	for _, ph := range phones {
		v := phoneView{Token: ph.token, First: ph.firstSeen, Last: ph.lastSeen, Kind: map[string]string{
			"apns": "iPhone", "apns.dev": "iPhone (Xcode build)", "fcm": "Android"}[ph.provider]}
		switch {
		case !ph.lastSeen.After(active):
			v.Counted = "no: no push for 30 days"
		case a.phoneLimit == 0 || counted < a.phoneLimit:
			v.Counted = "yes"
			counted++
		default:
			v.Counted = "beyond the plan"
		}
		d.Phones = append(d.Phones, v)
	}
	title := fmt.Sprintf("#%d %s", a.id, a.label)
	p.render(w, r, status, "account", view{Title: title, Nav: "accounts", Error: problem, Data: d})
}

func (p *panel) accountAction(w http.ResponseWriter, r *http.Request) {
	id, ok := p.accountID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	st := p.rl.store
	now := p.rl.clock()
	action, value := r.PostFormValue("action"), strings.TrimSpace(r.PostFormValue("value"))
	var err error
	logged := action
	switch action {
	case "plan":
		err = st.setPlan(id, value)
		logged = "plan=" + value
		if errors.Is(err, errBadPlan) {
			p.showAccount(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("There's no plan %q.", value))
			return
		}
	case "until":
		var until time.Time
		if value != "" {
			if until, err = time.Parse(dateFormat, value); err != nil {
				p.showAccount(w, r, http.StatusUnprocessableEntity, "The date should look like 2027-06-30.")
				return
			}
		}
		err = st.setAccessUntil(id, until)
		logged = "until=" + day(until)
	case "note":
		err = st.setNote(id, cleanNote(value))
	case "confirm":
		err = st.setConfirmed(id, now)
	case "suspend", "resume":
		err = st.setSuspended(id, action == "suspend")
	case "newkey":
		var key string
		key, err = st.newKey(id, now)
		if err == nil {
			p.rl.log.Printf("panel: account=%d new key", id)
			p.render(w, r, http.StatusOK, "key", view{Title: "New key", Nav: "accounts",
				Data: struct {
					Heading, Key string
					ID           int64
				}{"New key", key, id}})
			return
		}
	case "delete":
		if strings.TrimSpace(r.PostFormValue("confirm")) != strconv.FormatInt(id, 10) {
			p.showAccount(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("To delete it, type its number, %d, in the box.", id))
			return
		}
		err = st.deleteAccount(id)
		if err == nil {
			p.rl.log.Printf("panel: account=%d deleted", id)
			http.Redirect(w, r, "/accounts?done=deleted", http.StatusSeeOther)
			return
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if errors.Is(err, errNoAccount) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		p.failed(w, "account "+action, err)
		return
	}
	p.rl.log.Printf("panel: account=%d %s", id, logged)
	http.Redirect(w, r, fmt.Sprintf("/accounts/%d?done=%s", id, action), http.StatusSeeOther)
}

// cleanNote keeps a note to one line of at most 500 characters.
func cleanNote(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(strings.TrimSpace(s)); len(r) > 500 {
		s = string(r[:500])
	}
	return strings.TrimSpace(s)
}

type newData struct {
	Email, Label, Plan, Until string
	Plans                     []planView
}

func (p *panel) newData(email, label, planName, until string) newData {
	d := newData{Email: email, Label: label, Plan: planName, Until: until}
	for _, pl := range p.rl.store.plansNow() {
		d.Plans = append(d.Plans, planView{Name: pl.name, Phones: pl.phones})
	}
	if d.Plan == "" {
		d.Plan = d.Plans[0].Name
	}
	return d
}

func (p *panel) newForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, http.StatusOK, "new", view{Title: "Add an account", Nav: "new", Data: p.newData("", "", "", "")})
}

func (p *panel) newAccount(w http.ResponseWriter, r *http.Request) {
	st := p.rl.store
	now := p.rl.clock()
	rawEmail, label := strings.TrimSpace(r.PostFormValue("email")), cleanLabel(r.PostFormValue("label"))
	planName, rawUntil := r.PostFormValue("plan"), strings.TrimSpace(r.PostFormValue("until"))
	again := func(problem string) {
		p.render(w, r, http.StatusUnprocessableEntity, "new", view{Title: "Add an account", Nav: "new", Error: problem,
			Data: p.newData(rawEmail, label, planName, rawUntil)})
	}
	email := cleanEmail(rawEmail)
	if email == "" {
		again("That isn't an email address.")
		return
	}
	var until time.Time
	if rawUntil != "" {
		var err error
		if until, err = time.Parse(dateFormat, rawUntil); err != nil {
			again("The date should look like 2027-06-30.")
			return
		}
	}
	id, key, _, err := st.createAccountOnPlan(email, label, planName, now)
	if errors.Is(err, errBadPlan) {
		again(fmt.Sprintf("There's no plan %q.", planName))
		return
	}
	if err == nil {
		err = st.setConfirmed(id, now)
	}
	if err == nil && !until.IsZero() {
		err = st.setAccessUntil(id, until)
	}
	if err != nil {
		p.failed(w, "adding an account", err)
		return
	}
	p.rl.log.Printf("panel: account=%d created plan=%s until=%s", id, planName, day(until))
	p.render(w, r, http.StatusOK, "key", view{Title: "Account added", Nav: "new", Done: "Account added, with its email confirmed.",
		Data: struct {
			Heading, Key string
			ID           int64
		}{"Account added", key, id}})
}

type settingsData struct {
	Cutoff, CutoffSource, EnvCutoff string
	CutoffSaved                     bool
	KeylessWeek                     int
	Plans                           []planView
	Spec, EnvSpec, PlansSource      string
	PlansSaved                      bool
}

func (p *panel) settingsData(now time.Time, spec string) (settingsData, error) {
	st := p.rl.store
	keyless, err := st.pushDays(0, 7, now)
	if err != nil {
		return settingsData{}, err
	}
	inUse, err := st.plansInUse()
	if err != nil {
		return settingsData{}, err
	}
	_, saved := st.savedKeylessUntil()
	d := settingsData{CutoffSource: p.cutoffSource(), CutoffSaved: saved, KeylessWeek: sumDays(keyless).Total,
		EnvSpec: planSpec(st.envPlans), PlansSaved: st.plansSaved(), Spec: spec}
	if c := p.rl.cutoff(); !c.IsZero() {
		d.Cutoff = day(c)
	}
	if !p.rl.keylessUntil.IsZero() {
		d.EnvCutoff = day(p.rl.keylessUntil)
	}
	for _, pl := range st.plansNow() {
		d.Plans = append(d.Plans, planView{pl.name, pl.phones, inUse[pl.name]})
	}
	if d.Spec == "" {
		d.Spec = planSpec(st.plansNow())
	}
	d.PlansSource = "PLANS in .env"
	if d.PlansSaved {
		d.PlansSource = "saved here"
	}
	return d, nil
}

func (p *panel) settingsPage(w http.ResponseWriter, r *http.Request) {
	p.showSettings(w, r, http.StatusOK, "", "")
}

func (p *panel) showSettings(w http.ResponseWriter, r *http.Request, status int, problem, spec string) {
	d, err := p.settingsData(p.rl.clock(), spec)
	if err != nil {
		p.failed(w, "settings", err)
		return
	}
	p.render(w, r, status, "settings", view{Title: "Settings", Nav: "settings", Error: problem, Data: d})
}

func (p *panel) settingsAction(w http.ResponseWriter, r *http.Request) {
	st := p.rl.store
	action, value := r.PostFormValue("action"), strings.TrimSpace(r.PostFormValue("value"))
	var err error
	var inUse *planInUseError
	switch action {
	case "cutoff":
		var t time.Time
		if value != "" {
			if t, err = time.Parse(dateFormat, value); err != nil {
				p.showSettings(w, r, http.StatusUnprocessableEntity, "The date should look like 2027-06-30.", "")
				return
			}
		}
		err = st.saveKeylessUntil(t, false)
		p.rl.log.Printf("panel: cut-off for pushes without a key saved: %s", day(t))
	case "cutoff-env":
		err = st.saveKeylessUntil(time.Time{}, true)
		p.rl.log.Printf("panel: cut-off for pushes without a key: KEYLESS_UNTIL again")
	case "plans", "plans-env":
		var plans []plan // nil: PLANS again
		if action == "plans" {
			if plans, err = parsePlans(value); err != nil {
				p.showSettings(w, r, http.StatusUnprocessableEntity, strings.Replace(err.Error(), "PLANS", "Plans", 1), value)
				return
			}
			if problem := badPlanNames(plans); problem != "" {
				p.showSettings(w, r, http.StatusUnprocessableEntity, problem, value)
				return
			}
		}
		err = st.savePlans(plans)
		if errors.As(err, &inUse) {
			p.showSettings(w, r, http.StatusUnprocessableEntity, fmt.Sprintf("%d account(s) are on the %s plan: move them to another plan first.",
				inUse.accounts, inUse.plan), value)
			return
		}
		if err == nil {
			p.rl.log.Printf("panel: plans saved: %s", planSpec(st.plansNow()))
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		p.failed(w, "settings", err)
		return
	}
	done := "cutoff"
	if strings.HasPrefix(action, "plans") {
		done = "plans"
	}
	http.Redirect(w, r, "/settings?done="+done, http.StatusSeeOther)
}

// badPlanNames keeps plan names to letters, digits, - and _, so they read well everywhere.
func badPlanNames(plans []plan) string {
	for _, pl := range plans {
		if len(pl.name) > 32 {
			return fmt.Sprintf("The plan name %q is longer than 32 characters.", pl.name)
		}
		for _, c := range pl.name {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return fmt.Sprintf("The plan name %q has a character other than letters, digits, - and _.", pl.name)
			}
		}
	}
	return ""
}

func (p *panel) backup(w http.ResponseWriter, r *http.Request) {
	now := p.rl.clock()
	var buf bytes.Buffer
	if err := adminBackup(p.rl.store, p.dataDir, &buf, now); err != nil {
		p.failed(w, "backup", err)
		return
	}
	w.Header().Set("content-type", "application/vnd.sqlite3")
	w.Header().Set("content-disposition", fmt.Sprintf(`attachment; filename="relay-%s.db"`, day(now)))
	w.Header().Set("content-length", strconv.Itoa(buf.Len()))
	w.Write(buf.Bytes())
	p.rl.log.Printf("panel: backup downloaded (%d bytes)", buf.Len())
}
