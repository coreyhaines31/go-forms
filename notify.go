package forms

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// PostShibaEmailsURL is PostShiba's endpoint that composes and queues one email.
const PostShibaEmailsURL = "https://app.postshiba.com/api/v1/emails"

// NoticeOn reports whether settings turn the email notice on.
func NoticeOn(settings Settings) bool {
	return settings.PostShibaKey != "" && settings.NotifyTo != ""
}

// NoticeJSON is the JSON body for PostShiba's POST /api/v1/emails: a plain-text email that
// lists each field of the submission received at, one "name: value" per line.
func NoticeJSON(settings Settings, at time.Time, kind Kind, fieldsJSON string) string {
	label := "form"
	if kind == JSON {
		label = "JSON"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "A new %s submission arrived at %s.\n\n", label, formatTime(at))
	if members, err := objectMembers([]byte(fieldsJSON)); err == nil {
		for _, m := range members {
			value, ok := m.str()
			if !ok {
				value = string(m.value)
			}
			text.WriteString(m.key + ": " + value + "\n")
		}
	}
	var out bytes.Buffer
	out.WriteString(`{"to":`)
	writeString(&out, settings.NotifyTo)
	if settings.NotifyFrom != "" {
		out.WriteString(`,"from":`)
		writeString(&out, settings.NotifyFrom)
	}
	out.WriteString(`,"subject":"New form submission","text":`)
	writeString(&out, text.String())
	out.WriteString("}")
	return out.String()
}

// noticeClient gives up on PostShiba after 5 seconds to connect or answer, and 10 in all. It
// does not follow redirects.
func noticeClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = 5 * time.Second
	transport.IdleConnTimeout = 5 * time.Second
	return &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// sendNotice sends the email notice for a stored submission when the settings turn it on. The
// submission is already stored, so a failed send changes nothing for the sender: it is logged,
// without the key or the submission, and not retried.
func (s *Server) sendNotice(at time.Time, kind Kind, fieldsJSON string) {
	if !NoticeOn(s.settings) {
		return
	}
	if !validHeaderValue(s.settings.PostShibaKey) {
		s.logNotice("FORMS_POSTSHIBA_KEY is not a valid header value")
		return
	}
	body := NoticeJSON(s.settings, at, kind, fieldsJSON)
	req, err := http.NewRequest(http.MethodPost, s.NotifyURL, strings.NewReader(body))
	if err != nil {
		s.logNotice(err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.settings.PostShibaKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := s.Client.Do(req)
	if err != nil {
		s.logNotice(err.Error())
		return
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		s.logNotice(fmt.Sprintf("PostShiba answered %d", res.StatusCode))
	}
}

func (s *Server) logNotice(failure string) {
	fmt.Fprintf(s.Log, "go-forms: email notice not sent: %s\n", failure)
}

// validHeaderValue reports whether v can be sent as an HTTP header value: no control
// characters other than tab.
func validHeaderValue(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}
