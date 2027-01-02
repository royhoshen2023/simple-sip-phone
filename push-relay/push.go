package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxBody = 8192

var (
	tokenRe  = regexp.MustCompile(`^[0-9a-fA-F]{64,200}$`)
	callIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// FCM registration tokens: about 160 characters of letters, digits, ':', '_' and '-', case-sensitive.
	fcmTokenRe = regexp.MustCompile(`^[A-Za-z0-9_:-]{32,1000}$`)
	// Firebase project ids: 6-30 lowercase letters, digits and hyphens, starting with a letter.
	projectRe = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
)

// pushRequest is what ModuleSipPhonePush posts. Caller details travel only inside enc, which
// the PBX encrypted for the phone, so the relay can neither read nor forge them.
type pushRequest struct {
	// "apns" (or missing, as modules before 1.13.0 send) for the iPhone app, "fcm" for Android.
	Provider string `json:"provider"`
	Token    string `json:"token"`
	// APNs only: "production" or "sandbox".
	Environment string `json:"environment"`
	// FCM only: the app's Firebase project id, which the app puts in pn-param.
	Project string `json:"project"`
	Type    string `json:"type"`
	CallID  string `json:"callId"`
	Enc     string `json:"enc"`
}

func (p *pushRequest) isFCM() bool { return p.Provider == "fcm" }

// apnsPayload is the push the phone receives.
type apnsPayload struct {
	Aps    struct{} `json:"aps"`
	V      int      `json:"v"`
	Type   string   `json:"type"`
	CallID string   `json:"callId"`
	Enc    string   `json:"enc"`
}

func (p *pushRequest) validate() error {
	switch {
	case p.Provider != "" && p.Provider != "apns" && p.Provider != "fcm":
		return errors.New(`provider must be "apns" or "fcm"`)
	case p.isFCM() && !fcmTokenRe.MatchString(p.Token):
		return errors.New("token must be the device's FCM registration token")
	case p.isFCM() && !projectRe.MatchString(p.Project):
		return errors.New("project must be the app's Firebase project id")
	case p.isFCM() && p.Environment != "":
		return errors.New("environment is for APNs only")
	case !p.isFCM() && !tokenRe.MatchString(p.Token):
		return errors.New("token must be the device's hex push token")
	case !p.isFCM() && p.Environment != "production" && p.Environment != "sandbox":
		return errors.New(`environment must be "production" or "sandbox"`)
	case !p.isFCM() && p.Project != "":
		return errors.New("project is for FCM only")
	case p.Type != "call" && p.Type != "cancel":
		return errors.New(`type must be "call" or "cancel"`)
	case !callIDRe.MatchString(p.CallID):
		return errors.New("callId must be 1-64 characters of A-Z a-z 0-9 . _ -")
	}
	enc, err := base64.StdEncoding.DecodeString(p.Enc)
	if err != nil || len(enc) < 28 || len(enc) > 1024 { // 12-byte nonce + 16-byte tag at least
		return errors.New("enc must be the base64 AES-GCM box (nonce, ciphertext, tag)")
	}
	return nil
}

type sender interface {
	send(ctx context.Context, environment, deviceToken string, payload []byte) (apnsResult, error)
}

type relay struct {
	apns           sender
	fcm            fcmSender // nil without a Firebase service account: Android phones can't be reached
	perToken       *limiter
	perClient      *limiter // per address: keyless pushes, bad keys and account calls
	perKey         *limiter // per account: pushes with a key
	perSignup      *limiter // registrations per address, and confirmation emails per account
	perEmail       *limiter // emails per address
	clientIPHeader string
	log            *log.Logger

	// Accounts (accounts.go). store is nil when they're off: keys are ignored then.
	store        *store
	mail         mailer    // nil without SMTP: accounts stay unconfirmed until "admin confirm"
	keylessUntil time.Time // zero: pushes without a key are accepted, with no end date yet
	publicURL    string    // for links in emails, e.g. https://push.example.com
	now          func() time.Time
	mails        sync.WaitGroup
}

func (rl *relay) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/push", rl.handlePush)
	mux.HandleFunc("GET /v1/info", rl.handleInfo)
	rl.accountRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/plain")
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/plain")
		io.WriteString(w, "SipPhone push relay. PBXs with the ModuleSipPhonePush module register on the module's page and post to /v1/push.\n")
	})
	return mux
}

func (rl *relay) handlePush(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	// A PBX with a key is limited per account, so several PBXs behind one address don't share a limit.
	var acct *account
	checks := true
	if key := bearer(r); key != "" && rl.store != nil {
		a, err := rl.store.accountByKey(key, rl.clock())
		switch {
		case errors.Is(err, errNoAccount):
			if !rl.perClient.allow(rl.clientIP(r)) {
				reply(w, http.StatusTooManyRequests, "TooManyRequests")
				rl.count(nil, refused)
				return
			}
			reply(w, http.StatusUnauthorized, "BadKey")
			rl.count(nil, refused)
			return
		case err != nil:
			// Let the call ring: a storage problem shouldn't cost a call.
			rl.log.Printf("account lookup failed, push sent without account checks: %v", err)
			checks = false
		default:
			acct = a
		}
	}
	if acct != nil {
		if !rl.perKey.allow(strconv.FormatInt(acct.id, 10)) {
			reply(w, http.StatusTooManyRequests, "TooManyRequests")
			rl.count(acct, refused)
			return
		}
	} else if !rl.perClient.allow(rl.clientIP(r)) {
		reply(w, http.StatusTooManyRequests, "TooManyRequests")
		rl.count(nil, refused)
		return
	}

	var req pushRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: "+jsonError(err))
		return
	}
	if dec.More() {
		reply(w, http.StatusBadRequest, "BadRequest: one JSON object expected")
		return
	}
	if err := req.validate(); err != nil {
		reply(w, http.StatusBadRequest, "BadRequest: "+err.Error())
		return
	}

	token := req.Token
	if !req.isFCM() {
		token = strings.ToLower(token) // APNs tokens are hex; FCM tokens are case-sensitive
	}
	digest := sha256.Sum256([]byte(token))
	accountID := "-"
	if acct != nil {
		accountID = strconv.FormatInt(acct.id, 10)
	}
	if !rl.perToken.allow(hex.EncodeToString(digest[:])) {
		reply(w, http.StatusTooManyRequests, "TooManyRequests")
		rl.logPush(req, token, accountID, http.StatusTooManyRequests, "TooManyRequests (relay limit)", started)
		rl.count(acct, refused)
		return
	}
	// Before the account checks, so a phone the relay can't wake never counts toward a plan.
	if req.isFCM() && rl.fcm == nil {
		reply(w, http.StatusServiceUnavailable, "FCMNotConfigured")
		rl.logPush(req, token, accountID, http.StatusServiceUnavailable, "FCMNotConfigured (no Firebase service account)", started)
		rl.count(acct, failed)
		return
	}
	if checks {
		if status, reason := rl.checkPush(w, acct, token, req.provider()); status != 0 {
			reply(w, status, reason)
			rl.logPush(req, token, accountID, status, reason, started)
			rl.count(acct, refused)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res apnsResult
	var err error
	if req.isFCM() {
		// FCM data values are strings; the same fields as the iPhone's push.
		res, err = rl.fcm.send(ctx, req.Project, token, map[string]string{
			"v": "1", "type": req.Type, "callId": req.CallID, "enc": req.Enc,
		})
	} else {
		payload, _ := json.Marshal(apnsPayload{V: 1, Type: req.Type, CallID: req.CallID, Enc: req.Enc})
		res, err = rl.apns.send(ctx, req.Environment, token, payload)
	}
	if err != nil {
		service := map[bool]string{false: "APNs", true: "FCM"}[req.isFCM()]
		rl.log.Printf("push provider=%s token=%s… account=%s type=%s %s unreachable: %v", req.provider(), token[:8], accountID, req.Type, service, err)
		reply(w, http.StatusBadGateway, service+"Unreachable")
		rl.count(acct, failed)
		return
	}
	if acct != nil && tokenIsGone(res) {
		// The app was removed or the token replaced: it no longer counts toward the plan.
		if err := rl.store.forgetPhone(acct.id, token); err != nil {
			rl.log.Printf("account=%d forgetting a phone failed: %v", acct.id, err)
		}
	}
	reply(w, res.status, res.reason)
	rl.logPush(req, token, accountID, res.status, res.reason, started)
	if res.status == http.StatusOK {
		rl.count(acct, delivered)
	} else {
		rl.count(acct, failed)
	}
}

// count adds a push to its day's counts (no account: pushes without a key, or with an unknown one).
// A storage problem is only logged: it never costs a call.
func (rl *relay) count(a *account, o outcome) {
	if rl.store == nil {
		return
	}
	var id int64
	if a != nil {
		id = a.id
	}
	if err := rl.store.countPush(id, o, rl.clock()); err != nil {
		rl.log.Printf("counting a push failed: %v", err)
	}
}

// tokenIsGone is true when APNs or FCM (in APNs terms) says the token will never work again.
func tokenIsGone(res apnsResult) bool {
	switch res.reason {
	case "BadDeviceToken", "Unregistered", "DeviceTokenNotForTopic":
		return true
	}
	return res.status == http.StatusGone
}

// handleInfo tells a PBX's module what the relay offers, before it has a key.
func (rl *relay) handleInfo(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{"accounts": rl.store != nil}
	if cutoff := rl.cutoff(); !cutoff.IsZero() {
		info["keylessUntil"] = cutoff.UTC().Format(dateFormat)
	}
	if rl.store != nil {
		p := rl.store.plansNow()[0]
		info["signupPlan"] = map[string]any{"name": p.name, "phoneLimit": p.phones}
	}
	writeJSON(w, http.StatusOK, info)
}

// clientIP is the PBX's address: Cloudflare's CF-Connecting-IP behind the tunnel, else the peer.
func (rl *relay) clientIP(r *http.Request) string {
	if rl.clientIPHeader != "" {
		if ip := strings.TrimSpace(r.Header.Get(rl.clientIPHeader)); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// provider names the push service for the log: apns (production), apns.dev (sandbox) or fcm.
func (p *pushRequest) provider() string {
	switch {
	case p.isFCM():
		return "fcm"
	case p.Environment == "sandbox":
		return "apns.dev"
	}
	return "apns"
}

// logPush records the outcome without caller details, call id, IP or email: the account is a number.
func (rl *relay) logPush(req pushRequest, token, accountID string, status int, reason string, started time.Time) {
	if reason == "" {
		reason = "-"
	}
	rl.log.Printf("push provider=%s token=%s… account=%s type=%s status=%d reason=%s ms=%d",
		req.provider(), token[:8], accountID, req.Type, status, reason, time.Since(started).Milliseconds())
}

// reply answers like APNs does: the status code, and {"reason": …} unless it succeeded.
func reply(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	if reason == "" {
		io.WriteString(w, "{}")
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"reason": reason})
}

func jsonError(err error) string {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return "body over 8 KB"
	}
	return err.Error()
}
