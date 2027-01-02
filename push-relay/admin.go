package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const adminHelp = `Manage the relay's accounts. On the machine that runs it:
  docker exec sippush-relay-1 /relay admin <command>

  list                         every account: plan, phones, confirmed, last push
  show <id>                    one account, with its phones and subscriptions
  plan <id> <plan> [phones]    change its plan (plans: %s); phones: let it use that many instead of the plan's
  billing <id>                 its Paddle subscriptions and their latest notifications
  billinglink <id>             print a link to its plans page (it works for 14 days), e.g. for an email
  confirm <id>                 confirm its email by hand (when the relay sends no email)
  suspend <id> | resume <id>   stop, or restart, its pushes
  note <id> <text>             keep a note of your own with it
  newkey <id>                  replace its key, and print the new one; the old one stops working
  create <email> [plan] [label]  make an account by hand, and print its key
  delete <id>                  delete it, its key and its phones (not while it has a live subscription)
  backup                       write a consistent copy of the database to standard output:
                               docker exec sippush-relay-1 /relay admin backup > relay-backup.db
`

// runAdmin runs one admin command against the database the relay uses. The relay can keep running:
// SQLite serializes the writes of the two processes.
func runAdmin(args []string, stdout, stderr io.Writer) int {
	cfg, err := loadAccountConfig()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintf(stdout, adminHelp, planList(cfg.plans))
		return 0
	}
	if cfg.off {
		fmt.Fprintln(stderr, "accounts are off (ACCOUNTS=off)")
		return 1
	}
	st, err := openStore(cfg.dataDir, cfg.plans)
	if err != nil {
		fmt.Fprintf(stderr, "can't open the database in %s: %v\n", cfg.dataDir, err)
		return 1
	}
	defer st.close()
	billingCfg, err := loadBillingConfig(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	env := adminEnv{dataDir: cfg.dataDir, emails: cfg.smtpHost != "", publicURL: cfg.publicURL, billing: billingCfg.on}
	if err := admin(st, env, args, stdout, time.Now()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

var errUsage = errors.New("unknown command or wrong arguments: relay admin help")

// adminEnv is what the admin commands know of the relay's settings. emails: the relay sends email,
// for the notices "show" prints; billing: BILLING is on.
type adminEnv struct {
	dataDir, publicURL string
	emails, billing    bool
}

// admin runs one command.
func admin(st *store, env adminEnv, args []string, out io.Writer, now time.Time) error {
	cmd, args := args[0], args[1:]
	if cmd == "list" && len(args) == 0 {
		return adminList(st, out, now)
	}
	if cmd == "backup" && len(args) == 0 {
		return adminBackup(st, env.dataDir, out, now)
	}
	if cmd == "create" && len(args) >= 1 && len(args) <= 3 {
		email := cleanEmail(args[0])
		if email == "" {
			return fmt.Errorf("%q isn't an email address", args[0])
		}
		planName, label := st.plans[0].name, ""
		if len(args) > 1 {
			planName = args[1]
		}
		if len(args) > 2 {
			label = cleanLabel(args[2])
		}
		id, key, _, err := st.createAccountOnPlan(email, label, planName, now)
		if errors.Is(err, errBadPlan) {
			return fmt.Errorf("no plan %q: plans are %s", planName, planList(st.plans))
		}
		if err != nil {
			return err
		}
		if err := st.setConfirmed(id, now); err != nil {
			return err
		}
		fmt.Fprintf(out, "account %d, plan %s, email confirmed\nkey (shown once): %s\n", id, planName, key)
		fmt.Fprintln(out, "On the module's page, under Push relay account, choose Use a key and paste it.")
		return nil
	}

	if len(args) < 1 {
		return errUsage
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
	if err != nil {
		return fmt.Errorf("%q isn't an account number (relay admin list)", args[0])
	}
	rest := args[1:]
	done := func(err error, what string) error {
		if errors.Is(err, errNoAccount) {
			return fmt.Errorf("no account %d", id)
		}
		if err == nil {
			fmt.Fprintf(out, "account %d: %s\n", id, what)
		}
		return err
	}
	switch {
	case cmd == "show" && len(rest) == 0:
		return adminShow(st, id, out, now, env.emails)
	case cmd == "plan" && (len(rest) == 1 || len(rest) == 2):
		phones := 0
		if len(rest) == 2 {
			if phones, err = strconv.Atoi(rest[1]); err != nil || phones < 1 {
				return fmt.Errorf("%q isn't a number of phones", rest[1])
			}
		}
		err := st.setPlan(id, rest[0], phones)
		if errors.Is(err, errBadPlan) {
			return fmt.Errorf("no plan %q: plans are %s", rest[0], planList(st.plans))
		}
		what := "plan " + rest[0]
		if phones > 0 {
			what += fmt.Sprintf(", %d phones", phones)
		}
		if err := done(err, what); err != nil {
			return err
		}
		if subs, err := st.subscriptionsOf(id); err == nil && len(liveSubscriptions(subs)) > 0 {
			fmt.Fprintf(out, "Note: it has a live subscription (%s): Paddle's next notification about it sets the plan from the subscription again.\n",
				liveSubscriptions(subs)[0].id)
		}
		return nil
	case cmd == "billing" && len(rest) == 0:
		return adminBilling(st, id, out, now)
	case cmd == "billinglink" && len(rest) == 0:
		if !env.billing || env.publicURL == "" {
			return errors.New("billing is off: set BILLING, PUBLIC_URL and the Paddle settings (README.md)")
		}
		if _, err := st.accountByID(id, now); err != nil {
			return done(err, "")
		}
		secret, err := st.newBillingLink(id, now.Add(emailLinkValid))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "account %d: plans page, until %s:\n%s/v1/billing?t=%s\n", id, now.Add(emailLinkValid).UTC().Format("2006-01-02 15:04 UTC"), env.publicURL, secret)
		return nil
	case cmd == "confirm" && len(rest) == 0:
		return done(st.setConfirmed(id, now), "email confirmed")
	case cmd == "suspend" && len(rest) == 0:
		return done(st.setSuspended(id, true), "suspended: its pushes are refused")
	case cmd == "resume" && len(rest) == 0:
		return done(st.setSuspended(id, false), "resumed")
	case cmd == "note" && len(rest) >= 1:
		return done(st.setNote(id, strings.Join(rest, " ")), "note saved")
	case cmd == "newkey" && len(rest) == 0:
		key, err := st.newKey(id, now)
		if err := done(err, "new key (shown once): "+key); err != nil {
			return err
		}
		fmt.Fprintln(out, "The old key stopped working. On the module's page, under Push relay account, choose Use a key and paste it.")
		return nil
	case cmd == "delete" && len(rest) == 0:
		if subs, err := st.subscriptionsOf(id); err != nil {
			return err
		} else if live := liveSubscriptions(subs); len(live) > 0 {
			return fmt.Errorf("account %d has a live subscription (%s): cancel it in Paddle first, or Paddle goes on charging for it", id, live[0].id)
		}
		return done(st.deleteAccount(id), "deleted")
	}
	return errUsage
}

func day(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(dateFormat)
}

func phonesText(a *account) string {
	if a.phoneLimit == 0 {
		return strconv.Itoa(a.phones)
	}
	return fmt.Sprintf("%d/%d", a.phones, a.phoneLimit)
}

func adminList(st *store, out io.Writer, now time.Time) error {
	list, err := st.accounts(now)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no accounts yet")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tEMAIL\tPBX\tPLAN\tPHONES\tCONFIRMED\tLAST PUSH\tSTATE")
	for _, a := range list {
		state := "ok"
		switch {
		case a.suspended:
			state = "suspended"
		case a.confirmed.IsZero() && !now.Before(a.created.Add(confirmWithin)):
			state = "unconfirmed: refused"
		case a.phoneLimit > 0 && a.phones > a.phoneLimit:
			state = "over plan since " + day(a.overSince)
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.id, a.email, a.label, a.plan, phonesText(a),
			day(a.confirmed), day(a.lastUsed), state)
	}
	return tw.Flush()
}

func adminShow(st *store, id int64, out io.Writer, now time.Time, emails bool) error {
	a, err := st.accountByID(id, now)
	if errors.Is(err, errNoAccount) {
		return fmt.Errorf("no account %d", id)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "account %d\nemail      %s\nPBX        %s\nplan       %s\nphones     %s (seen in the last 30 days)\n",
		a.id, a.email, a.label, a.plan, phonesText(a))
	fmt.Fprintf(out, "created    %s\nconfirmed  %s\nlast push  %s\nsuspended  %t\n", day(a.created), day(a.confirmed), day(a.lastUsed), a.suspended)
	if !a.overSince.IsZero() {
		fmt.Fprintf(out, "over plan  since %s; phones beyond it ring until %s\n", day(a.overSince), day(a.overSince.Add(overLimitGrace)))
	}
	if a.note != "" {
		fmt.Fprintf(out, "note       %s\n", a.note)
	}
	phones, err := st.phonesOfAccount(id)
	if err != nil {
		return err
	}
	if len(phones) > 0 {
		fmt.Fprintln(out, "\nphones, in the order the plan counts them (token hashes):")
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "TOKEN\tPROVIDER\tFIRST SEEN\tLAST SEEN")
		for _, p := range phones {
			fmt.Fprintf(tw, "%s…\t%s\t%s\t%s\n", p.token, p.provider, day(p.firstSeen), day(p.lastSeen))
		}
		tw.Flush()
	}
	subs, err := st.subscriptionsOf(id)
	if err != nil {
		return err
	}
	for _, s := range subs {
		fmt.Fprintf(out, "billing    %s\n", subscriptionSummary(s))
	}
	for _, n := range accountNotices(a, now, emails) {
		fmt.Fprintln(out, "\nnotice: "+n)
	}
	return nil
}

// subscriptionSummary is one line about a subscription, for the admin command.
func subscriptionSummary(s subscription) string {
	plan := s.plan
	if plan == "" {
		plan = "(price not in PADDLE_PRICES)"
	}
	line := fmt.Sprintf("%s %s: %s, %s, quantity %d, price %s, customer %s", s.id, s.status, plan, s.cycle, s.quantity, s.price, s.customer)
	switch {
	case s.endAction != "":
		line += fmt.Sprintf("; %s on %s", s.endAction, day(s.endAt))
	case !s.periodEnd.IsZero():
		line += "; renews " + day(s.periodEnd)
	}
	return line
}

func adminBilling(st *store, id int64, out io.Writer, now time.Time) error {
	if _, err := st.accountByID(id, now); errors.Is(err, errNoAccount) {
		return fmt.Errorf("no account %d", id)
	} else if err != nil {
		return err
	}
	subs, err := st.subscriptionsOf(id)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		fmt.Fprintf(out, "account %d: no subscriptions\n", id)
		return nil
	}
	fmt.Fprintf(out, "account %d: subscriptions, live first\n", id)
	for _, s := range subs {
		fmt.Fprintln(out, "  "+subscriptionSummary(s))
	}
	events, err := st.billingEventsOf(id, 20)
	if err != nil {
		return err
	}
	if len(events) > 0 {
		fmt.Fprintln(out, "\nlatest notifications from Paddle:")
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  OCCURRED\tEVENT\tSUBSCRIPTION\tID")
		for _, e := range events {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", e.occurred.UTC().Format("2006-01-02 15:04"), e.kind, e.subscription, e.id)
		}
		tw.Flush()
	}
	return nil
}

// adminBackup copies the database next to itself (VACUUM INTO: consistent while the relay writes),
// streams the copy and deletes it. The container's filesystem is read-only apart from the data folder.
func adminBackup(st *store, dataDir string, out io.Writer, now time.Time) error {
	path := filepath.Join(dataDir, fmt.Sprintf("backup-%d.db", now.UnixNano()))
	if err := st.backup(path); err != nil {
		return err
	}
	defer os.Remove(path)
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(out, f)
	return err
}
