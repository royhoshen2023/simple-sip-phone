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
  show <id>                    one account, with its phones
  plan <id> <plan>             change its plan (plans: %s)
  until <id> <YYYY-MM-DD|none> its last day on its plan; then it has the plan registrations get
  confirm <id>                 confirm its email by hand (when the relay sends no email)
  suspend <id> | resume <id>   stop, or restart, its pushes
  note <id> <text>             keep a note of your own with it
  newkey <id>                  replace its key, and print the new one; the old one stops working
  create <email> [plan] [label]  make an account by hand, and print its key
  delete <id>                  delete it, its key and its phones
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
	if err := admin(st, cfg.dataDir, cfg.smtpHost != "", args, stdout, time.Now()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

var errUsage = errors.New("unknown command or wrong arguments: relay admin help")

// admin runs one command. emails: the relay sends email, for the notices "show" prints.
func admin(st *store, dataDir string, emails bool, args []string, out io.Writer, now time.Time) error {
	cmd, args := args[0], args[1:]
	if cmd == "list" && len(args) == 0 {
		return adminList(st, out, now)
	}
	if cmd == "backup" && len(args) == 0 {
		return adminBackup(st, dataDir, out, now)
	}
	if cmd == "create" && len(args) >= 1 && len(args) <= 3 {
		email := cleanEmail(args[0])
		if email == "" {
			return fmt.Errorf("%q isn't an email address", args[0])
		}
		planName, label := st.plansNow()[0].name, ""
		if len(args) > 1 {
			planName = args[1]
		}
		if len(args) > 2 {
			label = cleanLabel(args[2])
		}
		id, key, _, err := st.createAccountOnPlan(email, label, planName, now)
		if errors.Is(err, errBadPlan) {
			return fmt.Errorf("no plan %q: plans are %s", planName, planList(st.plansNow()))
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
		return adminShow(st, id, out, now, emails)
	case cmd == "plan" && len(rest) == 1:
		err := st.setPlan(id, rest[0])
		if errors.Is(err, errBadPlan) {
			return fmt.Errorf("no plan %q: plans are %s", rest[0], planList(st.plansNow()))
		}
		return done(err, "plan "+rest[0])
	case cmd == "until" && len(rest) == 1:
		var until time.Time
		if rest[0] != "none" {
			if until, err = time.Parse(dateFormat, rest[0]); err != nil {
				return fmt.Errorf("%q isn't a date like 2027-06-30, or none", rest[0])
			}
		}
		what := "no access date: its plan has no end"
		if !until.IsZero() {
			what = fmt.Sprintf("its plan ends after %s; from %s it has the plan %s", rest[0],
				accessEnd(until).Format(dateFormat), st.plansNow()[0].name)
		}
		return done(st.setAccessUntil(id, until), what)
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

// untilText is an account's access date for the list: "-", the date, or the date and the plan it had.
func untilText(a *account, now time.Time) string {
	if a.accessUntil.IsZero() {
		return "-"
	}
	if a.plan != a.ownPlan {
		return day(a.accessUntil) + " (was " + a.ownPlan + ")"
	}
	return day(a.accessUntil)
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
	fmt.Fprintln(tw, "ID\tEMAIL\tPBX\tPLAN\tUNTIL\tPHONES\tCONFIRMED\tLAST PUSH\tSTATE")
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
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.id, a.email, a.label, a.plan, untilText(a, now), phonesText(a),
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
	if !a.accessUntil.IsZero() {
		verb := "ends"
		if a.plan != a.ownPlan {
			verb = "ended"
		}
		fmt.Fprintf(out, "until      %s: the %s plan %s then, and the %s plan applies\n", day(a.accessUntil), a.ownPlan, verb, a.planAfter)
	}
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
	for _, n := range accountNotices(a, now, emails) {
		fmt.Fprintln(out, "\nnotice: "+n)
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
