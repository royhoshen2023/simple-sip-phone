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
  check                        test a backup that comes on standard input, and say what's in it:
                               docker exec -i sippush-relay-1 /relay admin check < relay-backup.db
  restore                      check a backup, then replace every account, key, phone, setting and
                               push count with the backup's; restart the relay afterwards:
                               docker exec -i sippush-relay-1 /relay admin restore < relay-backup.db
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
	if err := admin(st, cfg.dataDir, cfg.smtpHost != "", args, os.Stdin, stdout, time.Now()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

var errUsage = errors.New("unknown command or wrong arguments: relay admin help")

// admin runs one command. emails: the relay sends email, for the notices "show" prints. in: the
// backup for "check" and "restore".
func admin(st *store, dataDir string, emails bool, args []string, in io.Reader, out io.Writer, now time.Time) error {
	cmd, args := args[0], args[1:]
	if cmd == "list" && len(args) == 0 {
		return adminList(st, out, now)
	}
	if cmd == "backup" && len(args) == 0 {
		return adminBackup(st, dataDir, out, now)
	}
	if (cmd == "check" || cmd == "restore") && len(args) == 0 {
		return adminRestore(st, dataDir, in, out, now, cmd == "restore")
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

const (
	beforeRestore    = "before-restore.db" // the database as it was before the last restore
	beforeRestoreAge = 14 * 24 * time.Hour // then it's deleted, like the nightly copies
)

// adminRestore reads a backup from in into the data folder (the container's only writable place),
// checks it and says what's in it. With replace, it then keeps a copy of the database as it is in
// before-restore.db and replaces its contents with the backup's.
func adminRestore(st *store, dataDir string, in io.Reader, out io.Writer, now time.Time, replace bool) error {
	dir := filepath.Join(dataDir, fmt.Sprintf("restore-%d", now.UnixNano()))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "relay.db")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, in)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("reading the backup: %w", err)
	}
	if n == 0 {
		return errors.New("no backup came on standard input: docker exec -i <container> /relay admin check < relay-backup.db (with -i)")
	}
	if err := checkBackupFile(path); err != nil {
		return err
	}
	// Opening it with the schema brings an older backup up to this relay's version.
	backup, err := openStore(dir, st.envPlans)
	if err != nil {
		return fmt.Errorf("the backup can't be opened: %w", err)
	}
	got, err := backup.summary()
	backup.close()
	if err != nil {
		return fmt.Errorf("the backup can't be read: %w", err)
	}
	fmt.Fprintf(out, "The backup: %s.\n", got)
	if !replace {
		fmt.Fprintln(out, "It's a good backup. To put it back: relay admin restore, with the same file.")
		return nil
	}

	if was, err := st.summary(); err == nil {
		fmt.Fprintf(out, "Replacing:  %s.\n", was)
	}
	safety := filepath.Join(dataDir, beforeRestore)
	if err := os.Remove(safety); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := st.backup(safety); err != nil {
		return fmt.Errorf("keeping a copy of the database before the restore: %w", err)
	}
	if err := st.restoreFrom(path); err != nil {
		return fmt.Errorf("the restore failed, and the database is as it was: %w", err)
	}
	fmt.Fprintf(out, "Restored. The database as it was is in %s in the data folder for 14 days.\n", beforeRestore)
	fmt.Fprintln(out, "Restart the relay now, so it uses the backup's saved settings too.")
	return nil
}

// tidyFiles deletes what admin commands leave in the data folder: the copy made before a restore, once
// it's 14 days old, and the files of a backup or restore that was interrupted.
func tidyFiles(dataDir string, now time.Time) error {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		name := e.Name()
		info, err := e.Info()
		if err != nil {
			continue
		}
		age := now.Sub(info.ModTime())
		old := (name == beforeRestore && age > beforeRestoreAge) ||
			((strings.HasPrefix(name, "backup-") || strings.HasPrefix(name, "restore-")) && age > time.Hour)
		if !old {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dataDir, name)); err != nil && first == nil {
			first = err
		}
	}
	return first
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
