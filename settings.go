package forms

import (
	"math"
	"net"
	"strconv"
	"strings"
)

// Settings is how the endpoint behaves. The go-forms command fills it from FORMS_* environment
// variables.
type Settings struct {
	// Token is the bearer token that unlocks GET /submissions. Empty turns listing off.
	Token string
	// RedirectURL is where a browser form post is sent after it is stored (303 See Other).
	// Empty answers JSON.
	RedirectURL string
	// DataPath is the JSON Lines file that holds submissions, one per line.
	DataPath string
	// MaxBody is the largest request body accepted, in bytes; a larger one gets 413.
	MaxBody int64
	// PostShibaKey is the PostShiba API key that sends the email notice. Empty, or no
	// NotifyTo, turns it off.
	PostShibaKey string
	// NotifyTo is who gets the email notice: one address, or several separated by commas.
	NotifyTo string
	// NotifyFrom is the notice's sender, on a domain verified in PostShiba. Empty lets
	// PostShiba pick hello@ your domain.
	NotifyFrom string
}

// DefaultSettings are the settings with nothing configured: listing off, no redirect,
// submissions.jsonl and a 64 KiB body limit.
func DefaultSettings() Settings {
	return Settings{DataPath: "submissions.jsonl", MaxBody: 65536}
}

// Listen is where to serve: FORMS_HOST (127.0.0.1 or 0.0.0.0) and FORMS_PORT.
type Listen struct {
	AllInterfaces bool
	Port          int
}

// Host is the address to listen on: 0.0.0.0 for every interface, else 127.0.0.1.
func (l Listen) Host() string {
	if l.AllInterfaces {
		return "0.0.0.0"
	}
	return "127.0.0.1"
}

// Addr is host:port, ready for net.Listen.
func (l Listen) Addr() string {
	return net.JoinHostPort(l.Host(), strconv.Itoa(l.Port))
}

// BadSetting is why a setting from the environment was refused.
type BadSetting struct {
	Name   string
	Reason string
}

func (b *BadSetting) Error() string { return b.Name + " " + b.Reason }

// SettingsFrom reads the settings named by lookup, such as os.LookupEnv. Unset variables keep
// their defaults: loopback, port 8080, a 64 KiB body limit, listing off. An unsafe or malformed
// value fails with a *BadSetting.
func SettingsFrom(lookup func(name string) (string, bool)) (Settings, Listen, error) {
	settings := DefaultSettings()
	listen := Listen{Port: 8080}
	bad := func(name, reason string) (Settings, Listen, error) {
		return Settings{}, Listen{}, &BadSetting{name, reason}
	}
	if v, ok := lookup("FORMS_TOKEN"); ok {
		settings.Token = v
	}
	if v, ok := lookup("FORMS_DATA"); ok {
		if v == "" {
			return bad("FORMS_DATA", "must not be empty")
		}
		settings.DataPath = v
	}
	if v, ok := lookup("FORMS_REDIRECT_URL"); ok {
		web := strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "/")
		if v != "" && (!web || strings.ContainsAny(v, "\r\n")) {
			return bad("FORMS_REDIRECT_URL", "must start with https://, http:// or /")
		}
		settings.RedirectURL = v
	}
	if v, ok := lookup("FORMS_MAX_BODY"); ok {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 || n > math.MaxInt64 {
			return bad("FORMS_MAX_BODY", "must be a positive number of bytes")
		}
		settings.MaxBody = int64(n)
	}
	if v, ok := lookup("FORMS_POSTSHIBA_KEY"); ok {
		settings.PostShibaKey = strings.TrimSpace(v)
	}
	if v, ok := lookup("FORMS_NOTIFY_TO"); ok {
		settings.NotifyTo = strings.TrimSpace(v)
	}
	if v, ok := lookup("FORMS_NOTIFY_FROM"); ok {
		settings.NotifyFrom = strings.TrimSpace(v)
	}
	if (settings.PostShibaKey == "") != (settings.NotifyTo == "") {
		missing := "FORMS_POSTSHIBA_KEY"
		if settings.NotifyTo == "" {
			missing = "FORMS_NOTIFY_TO"
		}
		return bad(missing, "must be set too, to send the email notice")
	}
	if settings.NotifyFrom != "" && settings.NotifyTo == "" {
		return bad("FORMS_NOTIFY_TO", "must be set too, to send the email notice")
	}
	if v, ok := lookup("FORMS_PORT"); ok {
		n, err := strconv.ParseUint(v, 10, 16)
		if err != nil || n == 0 {
			return bad("FORMS_PORT", "must be 1 to 65535")
		}
		listen.Port = int(n)
	}
	if v, ok := lookup("FORMS_HOST"); ok {
		switch v {
		case "127.0.0.1", "localhost":
			listen.AllInterfaces = false
		case "0.0.0.0":
			listen.AllInterfaces = true
		default:
			return bad("FORMS_HOST", "must be 127.0.0.1 or 0.0.0.0")
		}
	}
	return settings, listen, nil
}
