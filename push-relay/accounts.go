package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Accounts: each PBX that uses the relay registers from the module's page and gets a key, which it
// sends with every push. The relay counts the phones each key pushes to, against the account's plan.
// Pushes without a key are accepted until KEYLESS_UNTIL, then refused.

const dateFormat = "2006-01-02"

func (rl *relay) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/accounts", rl.handleRegister)
	mux.HandleFunc("GET /v1/confirm", rl.handleConfirmPage)
	mux.HandleFunc("POST /v1/confirm", rl.handleConfirm)
	mux.HandleFunc("GET /v1/account", rl.withAccount(rl.handleAccount))
	mux.HandleFunc("POST /v1/account/email", rl.withAccount(rl.handleEmail))
	mux.HandleFunc("POST /v1/account/key", rl.withAccount(rl.handleNewKey))
	mux.HandleFunc("DELETE /v1/account", rl.withAccount(rl.handleDelete))
}

func (rl *relay) clock() time.Time {
	if rl.now != nil {
		return rl.now()
	}
	return time.Now()
}

// bearer is the key in "Authorization: Bearer <key>", or "".
func bearer(r *http.Request) string {
	scheme, key, ok := strings.Cut(strings.TrimSpace(r.Header.Get("authorization")), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return ""
	}
	return strings.TrimSpace(key)
}

// cleanEmail is a plain address (no display name), or "".
func cleanEmail(s string) string {
	s = strings.TrimSpace(s)
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || len(s) > 254 || addr.Name != "" {
		return ""
	}
	at := strings.LastIndex(s, "@")
	if at < 1 || !strings.Contains(s[at+1:], ".") {
		return ""
	}
	return s
}

// cleanLabel is the PBX's name as the module sends it: printable, at most 64 characters.
func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > 64 {
		s = string([]rune(s)[:64])
	}
	return s
}

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: "+jsonError(err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (rl *relay) confirmURL(r *http.Request, secret string) string {
	base := rl.publicURL
	if base == "" {
		base = "https://" + r.Host
	}
	return base + "/v1/confirm?t=" + secret
}

// sendMail sends in the background, so a slow mail service never delays a push or a reply, and
// runs sent (if not nil) once it went out. It says whether an email is on its way: false without SMTP.
func (rl *relay) sendMail(to, subject, body string, sent func()) bool {
	if rl.mail == nil {
		return false
	}
	rl.mails.Add(1)
	go func() {
		defer rl.mails.Done()
		if err := rl.mail.send(to, subject, body); err != nil {
			rl.log.Printf("email failed (%s): %v", subject, err)
			return
		}
		if sent != nil {
			sent()
		}
	}()
	return true
}

func (rl *relay) accountsAvailable(w http.ResponseWriter) bool {
	if rl.store == nil {
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return false
	}
	return true
}

// handleRegister makes an account on the first plan and answers with its key, once.
func (rl *relay) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !rl.accountsAvailable(w) {
		return
	}
	if !rl.perSignup.allow(rl.clientIP(r)) {
		reply(w, http.StatusTooManyRequests, "TooManyRequests")
		return
	}
	var req struct {
		Email string `json:"email"`
		Label string `json:"label"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email := cleanEmail(req.Email)
	if email == "" {
		reply(w, http.StatusBadRequest, "BadRequest: email must be an email address")
		return
	}
	if !rl.perEmail.allow(strings.ToLower(email)) {
		reply(w, http.StatusTooManyRequests, "TooManyRequests")
		return
	}
	label := cleanLabel(req.Label)
	now := rl.clock()
	id, key, link, err := rl.store.createAccount(email, label, now)
	if err != nil {
		rl.log.Printf("registration failed: %v", err)
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	subject, body := confirmEmail(label, rl.confirmURL(r, link))
	sending := rl.sendMail(email, subject, body, nil)
	p := rl.store.plansNow()[0]
	rl.log.Printf("account=%d registered plan=%s email=%t", id, p.name, sending)
	writeJSON(w, http.StatusCreated, map[string]any{
		"account": id, "key": key, "plan": p.name, "phoneLimit": p.phones, "emailSending": sending,
		"confirmBy": now.Add(confirmWithin).UTC().Format(dateFormat),
	})
}

// confirmPage is the page the emailed link opens. Opening it confirms nothing: mail scanners open
// every link in an email. Its button does, with a POST. Cloudflare, in front of the relay, would
// swap the email address in the text for "[email protected]" and a script to decode it, which the
// page's policy blocks: no-transform and the email_off comments keep it out.
func confirmPage(w http.ResponseWriter, status int, title, text, secret string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'")
	w.Header().Set("cache-control", "no-store, no-transform")
	w.Header().Set("referrer-policy", "no-referrer")
	w.WriteHeader(status)
	form := ""
	if secret != "" {
		form = `<form method="post" action="/v1/confirm"><input type="hidden" name="t" value="` + html.EscapeString(secret) +
			`"><button type="submit">Confirm</button></form>`
	}
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title><style>body{font:17px/1.5 system-ui,sans-serif;max-width:32em;margin:12vh auto;padding:0 1.2em;color:#1c1c1e}
h1{font-size:1.4em}button{font:inherit;padding:.5em 1.4em;border:0;border-radius:.5em;background:#007aff;color:#fff;cursor:pointer}</style></head>
<body><h1>%s</h1><p><!--email_off-->%s<!--/email_off--></p>%s<p><a href="https://www.simplesipphone.app/">Simple Sip Phone</a></p></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(text), form)
}

const badLinkText = "It's unknown, was replaced by a newer one, or is more than 30 days old. On the module's page in MikoPBX, choose Resend for a new one."

func (rl *relay) handleConfirmPage(w http.ResponseWriter, r *http.Request) {
	if rl.store == nil || !rl.perClient.allow(rl.clientIP(r)) {
		confirmPage(w, http.StatusServiceUnavailable, "Try again later", "The relay can't confirm accounts right now.", "")
		return
	}
	secret := r.URL.Query().Get("t")
	email, err := rl.store.linkEmail(secret, rl.clock())
	switch {
	case errors.Is(err, errNoAccount):
		confirmPage(w, http.StatusNotFound, "This link doesn't work", badLinkText, "")
	case err != nil:
		rl.log.Printf("confirmation page failed: %v", err)
		confirmPage(w, http.StatusServiceUnavailable, "Try again later", "Please open the link again in a few minutes.", "")
	default:
		confirmPage(w, http.StatusOK, "Confirm your email",
			"Confirm "+email+" for your PBX's SipPhone push relay account.", secret)
	}
}

func (rl *relay) handleConfirm(w http.ResponseWriter, r *http.Request) {
	if rl.store == nil || !rl.perClient.allow(rl.clientIP(r)) {
		confirmPage(w, http.StatusServiceUnavailable, "Try again later", "The relay can't confirm accounts right now.", "")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	id, email, err := rl.store.confirmLink(r.PostFormValue("t"), rl.clock())
	if errors.Is(err, errNoAccount) {
		confirmPage(w, http.StatusNotFound, "This link doesn't work", badLinkText, "")
		return
	}
	if err != nil {
		rl.log.Printf("confirmation failed: %v", err)
		confirmPage(w, http.StatusServiceUnavailable, "Try again later", "The relay couldn't confirm the address. Please open the link again in a few minutes.", "")
		return
	}
	rl.log.Printf("account=%d confirmed", id)
	confirmPage(w, http.StatusOK, "Email confirmed", email+" is confirmed for the SipPhone push relay. You can close this page.", "")
}

// withAccount runs h for the account whose key the request carries.
func (rl *relay) withAccount(h func(http.ResponseWriter, *http.Request, *account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rl.accountsAvailable(w) {
			return
		}
		if !rl.perClient.allow(rl.clientIP(r)) {
			reply(w, http.StatusTooManyRequests, "TooManyRequests")
			return
		}
		key := bearer(r)
		if key == "" {
			reply(w, http.StatusUnauthorized, "KeyRequired")
			return
		}
		a, err := rl.store.accountByKey(key, rl.clock())
		if errors.Is(err, errNoAccount) {
			reply(w, http.StatusUnauthorized, "BadKey")
			return
		}
		if err != nil {
			rl.log.Printf("account lookup failed: %v", err)
			reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
			return
		}
		h(w, r, a)
	}
}

// accountNotices are what the module's page shows, and what Relay-Notice carries. emails: the
// relay sends email (else its operator confirms accounts by hand).
func accountNotices(a *account, now time.Time, emails bool) []string {
	var notices []string
	if a.suspended {
		notices = append(notices, "This PBX's relay account is suspended: its phones ring only while the app is open.")
	}
	if a.confirmed.IsZero() {
		by := a.created.Add(confirmWithin)
		switch {
		case !emails:
			notices = append(notices, fmt.Sprintf("The relay account isn't confirmed yet. This relay sends no email: ask its operator to confirm it by %s.",
				by.UTC().Format(dateFormat)))
		case now.Before(by):
			notices = append(notices, fmt.Sprintf("Confirm the relay account with the link emailed to %s by %s, or phones stop ringing when the app is closed.",
				a.email, by.UTC().Format(dateFormat)))
		default:
			notices = append(notices, fmt.Sprintf("The relay account isn't confirmed: phones ring only while the app is open. Use the link emailed to %s, or Resend.", a.email))
		}
	}
	if a.phoneLimit > 0 && a.phones > a.phoneLimit && !a.overSince.IsZero() {
		grace := a.overSince.Add(overLimitGrace)
		if now.Before(grace) {
			notices = append(notices, fmt.Sprintf("%d phones, and the %s plan covers %d: from %s only the first %d ring when the app is closed.",
				a.phones, a.plan, a.phoneLimit, grace.UTC().Format(dateFormat), a.phoneLimit))
		} else {
			notices = append(notices, fmt.Sprintf("%d phones, and the %s plan covers %d: only the first %d ring when the app is closed.",
				a.phones, a.plan, a.phoneLimit, a.phoneLimit))
		}
	}
	if a.accessEnding(now) {
		notices = append(notices, fmt.Sprintf("Relay access on the %s plan ends on %s: from %s the %s plan applies, which covers %s.",
			a.ownPlan, a.accessUntil.Format(dateFormat), accessEnd(a.accessUntil).Format(dateFormat), a.planAfter, phonesWord(a.afterLimit)))
	}
	return notices
}

// phonesWord is a plan's phones in words: "5 phones", or "any number of phones".
func phonesWord(limit int) string {
	switch limit {
	case 0:
		return "any number of phones"
	case 1:
		return "1 phone"
	}
	return fmt.Sprintf("%d phones", limit)
}

// remindAccessEnding emails the admins whose access date ends within 14 days, once each. The hourly
// job runs it, so the email goes out even when the PBX has no calls.
func (rl *relay) remindAccessEnding() {
	if rl.store == nil || rl.mail == nil {
		return
	}
	now := rl.clock()
	due, err := rl.store.accessReminders(now)
	if err != nil {
		rl.log.Printf("accounts: finding access dates that end failed: %v", err)
		return
	}
	for _, a := range due {
		// Marked first, so a slow send can't make a second one. If it fails, the module's page still
		// shows the notice.
		if err := rl.store.markAccessWarned(a.id, now); err != nil {
			rl.log.Printf("account=%d access reminder failed: %v", a.id, err)
			continue
		}
		subject, body := accessEndingEmail(a)
		rl.sendMail(a.email, subject, body, nil)
		rl.log.Printf("account=%d access ends %s: reminder emailed", a.id, a.accessUntil.Format(dateFormat))
	}
}

// cutoff is the day pushes without a key stop working (zero: no end date): the one saved in the
// admin panel, else KEYLESS_UNTIL.
func (rl *relay) cutoff() time.Time {
	if rl.store != nil {
		if t, ok := rl.store.savedKeylessUntil(); ok {
			return t
		}
	}
	return rl.keylessUntil
}

func (rl *relay) keylessNotice() string {
	cutoff := rl.cutoff()
	if cutoff.IsZero() {
		return ""
	}
	return fmt.Sprintf("This PBX isn't registered with the SipPhone push relay: from %s it can't wake phones. Register it on the module's page (module 1.14 or later).",
		cutoff.UTC().Format(dateFormat))
}

func (rl *relay) handleAccount(w http.ResponseWriter, r *http.Request, a *account) {
	now := rl.clock()
	notices := accountNotices(a, now, rl.mail != nil)
	if notices == nil {
		notices = []string{} // [] rather than null
	}
	out := map[string]any{
		"account": a.id, "email": a.email, "label": a.label, "plan": a.plan,
		"phones": a.phones, "phoneLimit": a.phoneLimit,
		"confirmed": !a.confirmed.IsZero(), "suspended": a.suspended,
		"notices": notices,
	}
	if a.confirmed.IsZero() {
		out["confirmBy"] = a.created.Add(confirmWithin).UTC().Format(dateFormat)
	}
	if !a.overSince.IsZero() {
		out["graceUntil"] = a.overSince.Add(overLimitGrace).UTC().Format(dateFormat)
	}
	if !a.accessUntil.IsZero() {
		out["accessUntil"] = a.accessUntil.Format(dateFormat)
		out["planAfter"] = a.planAfter
	}
	writeJSON(w, http.StatusOK, out)
}

// handleEmail sends a link that confirms a new address (or the same one again: Resend).
func (rl *relay) handleEmail(w http.ResponseWriter, r *http.Request, a *account) {
	var req struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	email := cleanEmail(req.Email)
	if email == "" {
		reply(w, http.StatusBadRequest, "BadRequest: email must be an email address")
		return
	}
	if !rl.perEmail.allow(strings.ToLower(email)) || !rl.perSignup.allow("account:"+strconv.FormatInt(a.id, 10)) {
		reply(w, http.StatusTooManyRequests, "TooManyRequests")
		return
	}
	link, err := rl.store.newLink(a.id, email, rl.clock())
	if err != nil {
		rl.log.Printf("account=%d new link failed: %v", a.id, err)
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	subject, body := confirmEmail(a.label, rl.confirmURL(r, link))
	sending := rl.sendMail(email, subject, body, nil)
	rl.log.Printf("account=%d new confirmation link, email=%t", a.id, sending)
	writeJSON(w, http.StatusOK, map[string]any{"emailSending": sending})
}

func (rl *relay) handleNewKey(w http.ResponseWriter, r *http.Request, a *account) {
	if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, maxBody)); err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: body over 8 KB")
		return
	}
	key, err := rl.store.newKey(a.id, rl.clock())
	if err != nil {
		rl.log.Printf("account=%d new key failed: %v", a.id, err)
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	rl.log.Printf("account=%d new key", a.id)
	writeJSON(w, http.StatusOK, map[string]any{"key": key})
}

func (rl *relay) handleDelete(w http.ResponseWriter, r *http.Request, a *account) {
	if err := rl.store.deleteAccount(a.id); err != nil {
		rl.log.Printf("account=%d delete failed: %v", a.id, err)
		reply(w, http.StatusServiceUnavailable, "AccountsUnavailable")
		return
	}
	rl.log.Printf("account=%d deleted by its PBX", a.id)
	writeJSON(w, http.StatusOK, map[string]any{})
}

// checkPush applies the account rules to a validated push. It returns 0 to go on, or the status
// and reason to refuse it with. Notices for the module go in the Relay-Notice header either way.
func (rl *relay) checkPush(w http.ResponseWriter, a *account, token, provider string) (int, string) {
	now := rl.clock()
	if a == nil {
		cutoff := rl.cutoff()
		if cutoff.IsZero() {
			return 0, ""
		}
		w.Header().Set("relay-notice", rl.keylessNotice())
		if !now.Before(cutoff) {
			return http.StatusUnauthorized, "KeyRequired"
		}
		return 0, ""
	}
	if a.suspended {
		w.Header().Set("relay-notice", strings.Join(accountNotices(a, now, rl.mail != nil), " "))
		return http.StatusForbidden, "Suspended"
	}
	if a.confirmed.IsZero() && !now.Before(a.created.Add(confirmWithin)) {
		w.Header().Set("relay-notice", strings.Join(accountNotices(a, now, rl.mail != nil), " "))
		return http.StatusForbidden, "EmailNotConfirmed"
	}
	ad, err := rl.store.admit(a, token, provider, now)
	if err != nil {
		// Let the call ring: a storage problem shouldn't cost a call.
		rl.log.Printf("account=%d phone count failed: %v", a.id, err)
		return 0, ""
	}
	if ad.newlyOver && !a.confirmed.IsZero() {
		subject, body := overLimitEmail(a, ad.graceUntil)
		id := a.id
		rl.sendMail(a.email, subject, body, func() { rl.store.markWarned(id, rl.clock()) })
	}
	if notices := accountNotices(a, now, rl.mail != nil); len(notices) > 0 {
		w.Header().Set("relay-notice", strings.Join(notices, " "))
	}
	if !ad.allowed {
		return http.StatusPaymentRequired, "PlanLimit"
	}
	return 0, ""
}
