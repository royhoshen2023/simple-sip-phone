// SipPhone push relay: holds the app's APNs auth key and Firebase service account key, and forwards
// call pushes from MikoPBX servers running ModuleSipPhonePush to iPhones (APNs) and Android phones
// (FCM), so PBX owners never need either key. See README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type config struct {
	teamID, keyID, keyFile, topic string
	key                           string // APNS_KEY: the .p8 contents, used instead of keyFile
	listen, clientIPHeader        string
	productionURL, sandboxURL     string
	tokenBurst, clientBurst       int
	tokenPerMinute, clientPerMin  float64
	// Firebase: the service account key (JSON or base64 of it) or its file; optional.
	fcmAccount, fcmAccountFile, fcmURL string
	accountBurst                       int
	accountPerMinute                   float64
	accounts                           accountConfig
	panel                              panelConfig
}

// panelConfig: the admin panel, on its own listener behind Cloudflare Access; off without ADMIN_LISTEN.
type panelConfig struct {
	listen, teamURL, audience string
	emails                    []string
}

func loadPanelConfig() (panelConfig, error) {
	c := panelConfig{listen: env("ADMIN_LISTEN", "")}
	if c.listen == "" {
		return c, nil
	}
	team, aud, emails := env("ACCESS_TEAM", ""), env("ACCESS_AUD", ""), env("ADMIN_EMAILS", "")
	var missing []string
	for _, v := range []struct{ name, value string }{{"ACCESS_TEAM", team}, {"ACCESS_AUD", aud}, {"ADMIN_EMAILS", emails}} {
		if v.value == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return c, fmt.Errorf("with ADMIN_LISTEN (the admin panel), set %s too: the panel opens only through Cloudflare Access, "+
			"for the addresses in ADMIN_EMAILS. Or leave ADMIN_LISTEN empty to turn the panel off", strings.Join(missing, ", "))
	}
	if env("ACCOUNTS", "on") == "off" {
		return c, errors.New("the admin panel (ADMIN_LISTEN) needs accounts: remove ACCOUNTS=off, or leave ADMIN_LISTEN empty")
	}
	if _, _, err := net.SplitHostPort(c.listen); err != nil {
		return c, fmt.Errorf("ADMIN_LISTEN %q should be an address like :8091", c.listen)
	}
	if c.listen == env("LISTEN", ":8080") {
		return c, errors.New("ADMIN_LISTEN must be another port than LISTEN: the panel must never be reachable at the push address")
	}
	var err error
	if c.teamURL, err = accessTeamURL(team); err != nil {
		return c, err
	}
	c.audience = aud
	for _, e := range strings.Split(emails, ",") {
		if e = strings.TrimSpace(e); e != "" {
			if !strings.Contains(e, "@") {
				return c, fmt.Errorf("ADMIN_EMAILS: %q isn't an email address", e)
			}
			c.emails = append(c.emails, e)
		}
	}
	return c, nil
}

// accountConfig is all the admin command needs, too: it runs without the push keys.
type accountConfig struct {
	off                                                  bool // ACCOUNTS=off: no database; keys are ignored and every push is keyless
	dataDir                                              string
	plans                                                []plan
	keylessUntil                                         time.Time
	publicURL                                            string
	smtpHost, smtpPort, smtpUser, smtpPassword, mailFrom string
}

func loadAccountConfig() (accountConfig, error) {
	c := accountConfig{
		off:          strings.EqualFold(env("ACCOUNTS", "on"), "off"),
		dataDir:      env("DATA_DIR", "/data"),
		publicURL:    strings.TrimRight(env("PUBLIC_URL", ""), "/"),
		smtpHost:     env("SMTP_HOST", ""),
		smtpPort:     env("SMTP_PORT", "587"),
		smtpUser:     env("SMTP_USER", ""),
		smtpPassword: env("SMTP_PASSWORD", ""),
		mailFrom:     env("MAIL_FROM", ""),
	}
	plans, err := parsePlans(env("PLANS", "free:5,unlimited:0"))
	if err != nil {
		return c, err
	}
	c.plans = plans
	if v := env("KEYLESS_UNTIL", ""); v != "" {
		day, err := time.Parse(dateFormat, v)
		if err != nil {
			return c, errors.New("KEYLESS_UNTIL must be a date like 2027-06-30: pushes without a key are refused from that day (UTC)")
		}
		c.keylessUntil = day
	}
	if c.publicURL != "" && !strings.HasPrefix(c.publicURL, "https://") {
		return c, errors.New("PUBLIC_URL must start with https://, e.g. https://push.example.com")
	}
	if c.smtpHost != "" && (c.mailFrom == "" || c.publicURL == "") {
		return c, errors.New("with SMTP_HOST, set MAIL_FROM (the sender) and PUBLIC_URL (the relay's https:// address, for the links in emails)")
	}
	return c, nil
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func envNumber(name string, fallback float64) (float64, error) {
	v := env(name, "")
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a number >= 0", name)
	}
	return n, nil
}

func loadConfig() (config, error) {
	c := config{
		teamID:         strings.ToUpper(env("APNS_TEAM_ID", "XPW47L5J64")),
		keyID:          strings.ToUpper(env("APNS_KEY_ID", "")),
		key:            env("APNS_KEY", ""),
		keyFile:        env("APNS_KEY_FILE", "/run/secrets/apns_key"),
		topic:          env("APNS_TOPIC", "com.royhoshen2023.sipphone.voip"),
		listen:         env("LISTEN", ":8080"),
		clientIPHeader: env("CLIENT_IP_HEADER", ""),
		productionURL:  strings.TrimRight(env("APNS_PRODUCTION_URL", "https://api.push.apple.com"), "/"),
		sandboxURL:     strings.TrimRight(env("APNS_SANDBOX_URL", "https://api.sandbox.push.apple.com"), "/"),
		fcmAccount:     env("FCM_SERVICE_ACCOUNT", ""),
		fcmAccountFile: env("FCM_SERVICE_ACCOUNT_FILE", "/run/secrets/fcm_service_account"),
		fcmURL:         strings.TrimRight(env("FCM_URL", "https://fcm.googleapis.com"), "/"),
	}
	if c.keyID == "" {
		return c, errors.New("APNS_KEY_ID is not set: put the key's 10-character ID in .env next to the compose file, " +
			"or in the compose file's environment section")
	}
	if len(c.teamID) != 10 || len(c.keyID) != 10 {
		return c, errors.New("APNS_TEAM_ID and APNS_KEY_ID must be 10 characters each")
	}
	if !strings.HasSuffix(c.topic, ".voip") {
		return c, errors.New("APNS_TOPIC must be the app's bundle ID followed by .voip")
	}
	limits := []struct {
		name     string
		fallback float64
		target   *float64
	}{
		{"TOKEN_PER_MINUTE", 20, &c.tokenPerMinute},
		{"CLIENT_PER_MINUTE", 300, &c.clientPerMin},
	}
	for _, l := range limits {
		n, err := envNumber(l.name, l.fallback)
		if err != nil {
			return c, err
		}
		*l.target = n
	}
	tokenBurst, err := envNumber("TOKEN_BURST", 10)
	if err != nil {
		return c, err
	}
	clientBurst, err := envNumber("CLIENT_BURST", 100)
	if err != nil {
		return c, err
	}
	c.tokenBurst, c.clientBurst = int(tokenBurst), int(clientBurst)
	accountBurst, err := envNumber("ACCOUNT_BURST", 100)
	if err != nil {
		return c, err
	}
	if c.accountPerMinute, err = envNumber("ACCOUNT_PER_MINUTE", 300); err != nil {
		return c, err
	}
	c.accountBurst = int(accountBurst)
	if c.accounts, err = loadAccountConfig(); err != nil {
		return c, err
	}
	c.panel, err = loadPanelConfig()
	return c, err
}

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the relay on LISTEN answers, for Docker's HEALTHCHECK")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: relay [-healthcheck] | relay admin <command> (relay admin help)")
	}
	flag.Parse()
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)

	if *healthcheck {
		os.Exit(runHealthcheck(env("LISTEN", ":8080")))
	}
	if flag.Arg(0) == "admin" {
		os.Exit(runAdmin(flag.Args()[1:], os.Stdout, os.Stderr))
	}
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}

	cfg, err := loadConfig()
	if err != nil {
		logger.Fatal(err)
	}
	key, err := loadKey(cfg.key, cfg.keyFile)
	if err != nil {
		logger.Fatal(err)
	}

	account, fcmKey, err := loadServiceAccount(cfg.fcmAccount, cfg.fcmAccountFile)
	if err != nil {
		logger.Fatal(err)
	}

	rl := &relay{
		apns: newAPNSClient(newTokenSigner(cfg.teamID, cfg.keyID, key), cfg.topic,
			cfg.productionURL, cfg.sandboxURL, nil),
		perToken:       newLimiter(cfg.tokenBurst, cfg.tokenPerMinute),
		perClient:      newLimiter(cfg.clientBurst, cfg.clientPerMin),
		perKey:         newLimiter(cfg.accountBurst, cfg.accountPerMinute),
		perSignup:      newLimiter(signupBurst, signupPerMinute),
		perEmail:       newLimiter(emailBurst, emailPerMinute),
		clientIPHeader: cfg.clientIPHeader,
		log:            logger,
		keylessUntil:   cfg.accounts.keylessUntil,
		publicURL:      cfg.accounts.publicURL,
	}
	accounts := "accounts off (ACCOUNTS=off): keys are ignored"
	if !cfg.accounts.off {
		st, err := openStore(cfg.accounts.dataDir, cfg.accounts.plans)
		if err != nil {
			logger.Fatalf("accounts: can't open the database in %s (%v). Mount a writable volume there "+
				"(docker-compose.yml does), or set ACCOUNTS=off to run without accounts.", cfg.accounts.dataDir, err)
		}
		defer st.close()
		rl.store = st
		accounts = "accounts in " + cfg.accounts.dataDir + ", plans " + planList(st.plansNow())
		if st.plansSaved() {
			accounts += " (saved in the admin panel)"
		}
		if cfg.accounts.smtpHost != "" {
			m, err := newSMTPMailer(cfg.accounts.smtpHost, cfg.accounts.smtpPort, cfg.accounts.smtpUser,
				cfg.accounts.smtpPassword, cfg.accounts.mailFrom)
			if err != nil {
				logger.Fatal(err)
			}
			rl.mail = m
			accounts += ", email via " + cfg.accounts.smtpHost
		} else {
			accounts += ", no email (no SMTP_HOST): confirm accounts with \"relay admin confirm\""
		}
	}
	keyless := "pushes without a key: accepted"
	if cutoff := rl.cutoff(); !cutoff.IsZero() {
		keyless = "pushes without a key: accepted until " + cutoff.Format(dateFormat) + ", refused from then"
	}
	android := "Android off (no FCM_SERVICE_ACCOUNT)"
	if account != nil {
		rl.fcm = newFCMClient(account, fcmKey, cfg.fcmURL, nil)
		android = "Firebase project " + account.ProjectID
	}
	go func() {
		for tick := range time.Tick(time.Minute) {
			for _, l := range []*limiter{rl.perToken, rl.perClient, rl.perKey, rl.perSignup, rl.perEmail} {
				l.sweep()
			}
			if rl.store != nil && tick.Minute() == 0 {
				if err := rl.store.tidy(time.Now()); err != nil {
					logger.Printf("accounts: tidying up failed: %v", err)
				}
				if err := tidyFiles(cfg.accounts.dataDir, time.Now()); err != nil {
					logger.Printf("accounts: tidying up the data folder failed: %v", err)
				}
				rl.remindAccessEnding()
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.listen,
		Handler:           rl.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          logger,
	}
	var adminSrv *http.Server
	if cfg.panel.listen != "" {
		pn, err := newPanel(rl, newAccessVerifier(cfg.panel.teamURL, cfg.panel.audience, cfg.panel.emails), cfg.accounts.dataDir)
		if err != nil {
			logger.Fatal(err)
		}
		adminSrv = &http.Server{
			Addr:              cfg.panel.listen,
			Handler:           pn.routes(),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      60 * time.Second, // a backup download
			IdleTimeout:       2 * time.Minute,
			ErrorLog:          logger,
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if adminSrv != nil {
			adminSrv.Shutdown(shutdown)
		}
		srv.Shutdown(shutdown)
	}()

	logger.Printf("SipPhone push relay on %s: topic %s, team %s, key %s; %s", cfg.listen, cfg.topic, cfg.teamID, cfg.keyID, android)
	logger.Printf("%s; %s", accounts, keyless)
	if adminSrv != nil {
		n := len(cfg.panel.emails)
		logger.Printf("admin panel on %s, through Cloudflare Access (%s) for %d address%s", cfg.panel.listen,
			strings.TrimPrefix(cfg.panel.teamURL, "https://"), n, map[bool]string{true: "", false: "es"}[n == 1])
		go func() {
			if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Fatalf("admin panel: %v", err)
			}
		}()
	}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Fatal(err)
	}
	rl.mails.Wait()
	logger.Print("stopped")
}

// Registrations per address and confirmation emails per account: 5 at once, then 6 an hour.
// Emails per address: 3 at once, then 3 an hour.
const (
	signupBurst, signupPerMinute = 5, 0.1
	emailBurst, emailPerMinute   = 3, 0.05
)

func planList(plans []plan) string {
	var parts []string
	for _, p := range plans {
		if p.phones == 0 {
			parts = append(parts, p.name+" (any number of phones)")
		} else {
			parts = append(parts, fmt.Sprintf("%s (%d phones)", p.name, p.phones))
		}
	}
	return strings.Join(parts, ", ")
}

func runHealthcheck(listen string) int {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthz:", resp.Status)
		return 1
	}
	return 0
}
