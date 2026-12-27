// Adapters: every call these tests make into packages mail and jobs goes
// through one function here.
package fixture

import (
	"context"
	"log/slog"
	"net"

	"github.com/backbar-dev/circuit/jobs"
	"github.com/backbar-dev/circuit/mail"
)

// MailKind is the job kind mail.NewQueue registers.
const MailKind = "kit.mail"

// Domain is the demonstration's captured domain.
const Domain = "demo.example.invalid"

// FoldDomain is a captured domain holding the letters s and k, which have
// non-ASCII Unicode case-fold partners (U+017F and U+212A).
const FoldDomain = "desk.test"

// NewCapture builds the capture transport. The design spells it as a
// struct literal, so a bad Domain or Addr can only be refused at Send.
func NewCapture(addr, domain string) (mail.Sender, error) {
	return mail.Capture{Addr: addr, Domain: domain}, nil
}

// Dialer is the dial seam: it is called in place of net.Dialer.DialContext.
type Dialer func(ctx context.Context, network, address string) (net.Conn, error)

// NewCaptureWithDial builds the capture transport with its dial replaced,
// so a test can count dial attempts and present a connection whose remote
// address is public.
func NewCaptureWithDial(addr, domain string, dial Dialer) (mail.Sender, error) {
	return mail.CaptureWithDial(addr, domain, dial), nil
}

// FromEnv is mail.FromEnv.
func FromEnv(log *slog.Logger) (mail.Sender, error) { return mail.FromEnv(log) }

// Kind names the transport FromEnv chose: "smtp", "capture", "log", or ""
// for anything else.
func Kind(s mail.Sender) string {
	switch s.(type) {
	case mail.SMTP, *mail.SMTP:
		return "smtp"
	case mail.Capture, *mail.Capture:
		return "capture"
	case mail.Log, *mail.Log:
		return "log"
	}
	return ""
}

// SMTPOf returns the SMTP settings FromEnv chose, for comparison.
func SMTPOf(s mail.Sender) mail.SMTP {
	switch v := s.(type) {
	case mail.SMTP:
		return v
	case *mail.SMTP:
		return *v
	}
	return mail.SMTP{}
}

// CaptureOf returns the capture settings FromEnv chose.
func CaptureOf(s mail.Sender) (addr, domain string) {
	switch v := s.(type) {
	case mail.Capture:
		return v.Addr, v.Domain
	case *mail.Capture:
		return v.Addr, v.Domain
	}
	return "", ""
}

// Mailer is what mail.NewQueue returns.
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// NewMailer is mail.NewQueue.
func NewMailer(q *jobs.Queue, s mail.Sender) Mailer { return mail.NewQueue(q, s) }

// Ephemeral is the new enqueue option.
func Ephemeral() jobs.Option { return jobs.Ephemeral() }

// Permanent marks a handler error as not worth retrying.
func Permanent(err error) error { return jobs.Permanent(err) }

// TeamHeader is the header the capture transport wrote to tell the listener
// which team sent a message, before teams were removed from Backbar. The
// transport never writes it now.
const TeamHeader = "X-Backbar-Workspace"
