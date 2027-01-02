package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// mailer sends the relay's two emails: the link that confirms an account's address, and the warning
// that a PBX has more phones than its plan.
type mailer interface {
	send(to, subject, body string) error
}

// smtpMailer sends through an SMTP service: TLS from the start on port 465, else STARTTLS, which it
// requires. Never plain text.
type smtpMailer struct {
	host, port, user, password string
	from                       mail.Address
	timeout                    time.Duration
	rootCAs                    *x509.CertPool // nil: the system's; tests set their own
}

func newSMTPMailer(host, port, user, password, from string) (*smtpMailer, error) {
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("MAIL_FROM: %v (e.g. \"SipPhone relay <relay@example.com>\")", err)
	}
	if port == "" {
		port = "587"
	}
	return &smtpMailer{host: host, port: port, user: user, password: password, from: *addr, timeout: 15 * time.Second}, nil
}

func (m *smtpMailer) send(to, subject, body string) error {
	msg := message(m.from, to, subject, body, time.Now())
	addr := net.JoinHostPort(m.host, m.port)
	config := &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12, RootCAs: m.rootCAs}
	dialer := &net.Dialer{Timeout: m.timeout}

	var conn net.Conn
	var err error
	if m.port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, config)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(m.timeout))
	c, err := smtp.NewClient(conn, m.host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if m.port != "465" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server doesn't offer STARTTLS")
		}
		if err := c.StartTLS(config); err != nil {
			return err
		}
	}
	if m.user != "" {
		if err := c.Auth(smtp.PlainAuth("", m.user, m.password, m.host)); err != nil {
			return err
		}
	}
	if err := c.Mail(m.from.Address); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// message is a plain-text email. Subjects and bodies are the relay's own English text.
func message(from mail.Address, to, subject, body string, now time.Time) []byte {
	id := make([]byte, 12)
	rand.Read(id)
	domain := from.Address[strings.LastIndex(from.Address, "@")+1:]
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from.String())
	fmt.Fprintf(&b, "To: %s\r\n", to)
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	fmt.Fprintf(&b, "Date: %s\r\n", now.UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", hex.EncodeToString(id), domain)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n\r\n")
	b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))
	return []byte(b.String())
}

func confirmEmail(label, link string) (string, string) {
	pbx := "your PBX"
	if label != "" {
		pbx = "the PBX \"" + label + "\""
	}
	return "Confirm your SipPhone push relay account", fmt.Sprintf(`Hello,

Someone registered %s for the SipPhone push relay with this address. If it was you, confirm it:

%s

The link works for 30 days. Pushes work already; an account that isn't confirmed within 14 days
stops waking phones until it is.

If it wasn't you, ignore this email: nothing else is sent to this address.

SipPhone push relay
https://www.simplesipphone.app/
`, pbx, link)
}

func accessEndingEmail(a *account) (string, string) {
	pbx := "your PBX"
	if a.label != "" {
		pbx = "the PBX \"" + a.label + "\""
	}
	return "Your PBX's SipPhone relay plan ends soon", fmt.Sprintf(`Hello,

The SipPhone push relay serves %s on the %s plan until %s.

From %s it's on the %s plan, which covers %s; phones beyond that ring only while the app
is open. It has %d now. To keep the %s plan, ask for it to be renewed:
https://www.simplesipphone.app/support/

SipPhone push relay
https://www.simplesipphone.app/
`, pbx, a.ownPlan, a.accessUntil.Format("2 January 2006"), accessEnd(a.accessUntil).Format("2 January 2006"),
		a.planAfter, phonesWord(a.afterLimit), a.phones, a.ownPlan)
}

func overLimitEmail(a *account, graceUntil time.Time) (string, string) {
	pbx := "Your PBX"
	if a.label != "" {
		pbx = "The PBX \"" + a.label + "\""
	}
	return "Your PBX has more phones than its SipPhone relay plan", fmt.Sprintf(`Hello,

%s now sends pushes to %d phones, and its plan (%s) covers %d.

All of them keep ringing until %s. After that, only the first %d ring when the app is closed; the
others ring only while the app is open. To keep them all, remove phones you no longer use, or ask
for a larger plan: https://www.simplesipphone.app/support/

SipPhone push relay
https://www.simplesipphone.app/
`, pbx, a.phones, a.plan, a.phoneLimit, graceUntil.UTC().Format("2 January 2006"), a.phoneLimit)
}
