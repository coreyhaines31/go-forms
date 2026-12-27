package forms

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePostShiba is a loopback stand-in for PostShiba's API that records what it was sent.
type fakePostShiba struct {
	url    string
	status int

	mu       sync.Mutex
	requests []sentEmail
}

type sentEmail struct {
	method, path, auth, contentType, body string
}

func startPostShiba(t *testing.T, status int) *fakePostShiba {
	f := &fakePostShiba{status: status}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, sentEmail{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)})
		f.mu.Unlock()
		w.WriteHeader(f.status)
		io.WriteString(w, `{"queued":true}`)
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL + "/api/v1/emails"
	return f
}

func (f *fakePostShiba) sent() []sentEmail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentEmail(nil), f.requests...)
}

func emailSettings() Settings {
	return Settings{Token: "owner-token", PostShibaKey: "ps-test-key", NotifyTo: "owner@example.com"}
}

// startWithEmail starts an endpoint whose notices go to notifyURL and whose log is returned.
func startWithEmail(t *testing.T, settings Settings, notifyURL string) (*endpoint, *lockedLog) {
	e := start(t, settings)
	log := &lockedLog{}
	e.srv.NotifyURL = notifyURL
	e.srv.Log = log
	return e, log
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestTheNoticeIsAPlainTextEmailListingEachField(t *testing.T) {
	at := time.Unix(0, 0)
	fields := `{"email":"ada@example.com","msg":"say \"hi\"\nbye","n":3,"tags":["a"]}`
	want := `{"to":"owner@example.com","subject":"New form submission","text":"A new JSON submission arrived at 1970-01-01T00:00:00Z.\n\nemail: ada@example.com\nmsg: say \"hi\"\nbye\nn: 3\ntags: [\"a\"]\n"}`
	if got := NoticeJSON(emailSettings(), at, JSON, fields); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	from := Settings{NotifyTo: "a@x.co, b@x.co", NotifyFrom: "forms@mail.example.com"}
	want = `{"to":"a@x.co, b@x.co","from":"forms@mail.example.com","subject":"New form submission","text":"A new form submission arrived at 1970-01-01T00:00:00Z.\n\na: 1\n"}`
	if got := NoticeJSON(from, at, Form, `{"a":"1"}`); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestAStoredSubmissionSendsOneNoticeToPostShibaWithTheAPIKey(t *testing.T) {
	ps := startPostShiba(t, 201)
	e, log := startWithEmail(t, emailSettings(), ps.url)
	wantStatus(t, e.postForm("email=ada%40example.com&_honeypot="), 201)
	sent := ps.sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d notices, want 1", len(sent))
	}
	want := sentEmail{
		method:      "POST",
		path:        "/api/v1/emails",
		auth:        "Bearer ps-test-key",
		contentType: "application/json",
		body:        NoticeJSON(emailSettings(), time.Unix(0, 0), Form, `{"email":"ada@example.com"}`),
	}
	if sent[0] != want {
		t.Fatalf("sent %+v\nwant %+v", sent[0], want)
	}
	if got := log.String(); got != "" {
		t.Fatalf("logged %q", got)
	}
}

func TestNoNoticeIsSentWhenEmailIsOffForATrappedSubmissionOrForARefusedOne(t *testing.T) {
	ps := startPostShiba(t, 201)
	off, _ := startWithEmail(t, testSettings(), ps.url)
	wantStatus(t, off.postForm("email=ada%40example.com"), 201)
	keyOnly, _ := startWithEmail(t, Settings{PostShibaKey: "ps-test-key"}, ps.url)
	wantStatus(t, keyOnly.postForm("email=ada%40example.com"), 201)
	on, _ := startWithEmail(t, emailSettings(), ps.url)
	wantStatus(t, on.postForm("email=bot%40spam.co&_honeypot=x"), 201)
	wantStatus(t, on.postForm(""), 400)
	if n := len(ps.sent()); n != 0 {
		t.Fatalf("sent %d notices, want 0", n)
	}
}

func TestAFailedNoticeDoesNotChangeTheAnswerOrLoseTheSubmission(t *testing.T) {
	refusing := startPostShiba(t, 401)
	e, log := startWithEmail(t, emailSettings(), refusing.url)
	res := e.postForm("a=1")
	wantStatus(t, res, 201)
	if res.body != epochOK {
		t.Fatalf("got %s", res.body)
	}
	if n := len(refusing.sent()); n != 1 {
		t.Fatalf("sent %d notices, want 1", n)
	}
	if got := log.String(); got != "go-forms: email notice not sent: PostShiba answered 401\n" {
		t.Fatalf("logged %q", got)
	}

	// A server that is gone: the send fails to connect.
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	e, log = startWithEmail(t, emailSettings(), gone.URL+"/api/v1/emails")
	wantStatus(t, e.postForm("b=2"), 201)
	if stored, _ := e.stored(); !strings.Contains(stored, `"fields":{"b":"2"}`) {
		t.Fatalf("stored %q", stored)
	}
	logged := log.String()
	if !strings.HasPrefix(logged, "go-forms: email notice not sent: ") || strings.Count(logged, "\n") != 1 {
		t.Fatalf("logged %q", logged)
	}
	if strings.Contains(logged, "ps-test-key") || strings.Contains(logged, "b=2") || strings.Contains(logged, `"b"`) {
		t.Fatalf("logged the key or the submission: %q", logged)
	}
}

func TestANoticeKeyThatIsNotAHeaderValueIsNotSent(t *testing.T) {
	ps := startPostShiba(t, 201)
	settings := emailSettings()
	settings.PostShibaKey = "ps\x00key"
	e, log := startWithEmail(t, settings, ps.url)
	wantStatus(t, e.postForm("a=1"), 201)
	if n := len(ps.sent()); n != 0 {
		t.Fatalf("sent %d notices, want 0", n)
	}
	if got := log.String(); got != "go-forms: email notice not sent: FORMS_POSTSHIBA_KEY is not a valid header value\n" {
		t.Fatalf("logged %q", got)
	}
}

func TestTheDefaultNoticeGoesToPostShibaAndStopsAtRedirects(t *testing.T) {
	srv := New(emailSettings())
	if srv.NotifyURL != "https://app.postshiba.com/api/v1/emails" {
		t.Fatalf("got %s", srv.NotifyURL)
	}
	if srv.Client.Timeout != 10*time.Second {
		t.Fatalf("got timeout %s", srv.Client.Timeout)
	}
	redirecting := startPostShiba(t, 302)
	e, log := startWithEmail(t, emailSettings(), redirecting.url)
	wantStatus(t, e.postForm("a=1"), 201)
	if got := log.String(); got != "go-forms: email notice not sent: PostShiba answered 302\n" {
		t.Fatalf("logged %q", got)
	}
}
