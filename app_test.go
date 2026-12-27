package forms

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// endpoint is a go-forms server on a loopback port, with a fixed clock at the Unix epoch and
// its data file in a temporary directory.
type endpoint struct {
	t    *testing.T
	url  string
	data string
	srv  *Server
}

func testSettings() Settings {
	return Settings{Token: "owner-token", MaxBody: 256}
}

func start(t *testing.T, settings Settings) *endpoint {
	t.Helper()
	if settings.DataPath == "" {
		settings.DataPath = filepath.Join(t.TempDir(), "subs.jsonl")
	}
	if settings.MaxBody == 0 {
		settings.MaxBody = 65536
	}
	srv := New(settings)
	srv.Now = func() time.Time { return time.Unix(0, 0) }
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &endpoint{t: t, url: ts.URL, data: settings.DataPath, srv: srv}
}

type response struct {
	status int
	header http.Header
	body   string
}

func (e *endpoint) do(method, path, contentType, body, token string) response {
	e.t.Helper()
	req, err := http.NewRequest(method, e.url+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: string(data)}
}

func (e *endpoint) postForm(body string) response {
	return e.do("POST", "/submit", formType, body, "")
}

func (e *endpoint) postJSON(body string) response {
	return e.do("POST", "/submit", "application/json", body, "")
}

func (e *endpoint) get(path, token string) response {
	return e.do("GET", path, "", "", token)
}

func (e *endpoint) stored() (string, bool) {
	data, err := os.ReadFile(e.data)
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return string(data), true
}

func (e *endpoint) wantNothingStored() {
	e.t.Helper()
	if _, ok := e.stored(); ok {
		e.t.Fatal("a submission was stored")
	}
}

func wantStatus(t *testing.T, res response, status int) {
	t.Helper()
	if res.status != status {
		t.Fatalf("got status %d (%s), want %d", res.status, res.body, status)
	}
}

func wantHeader(t *testing.T, res response, name, value string) {
	t.Helper()
	if got := res.header.Get(name); got != value {
		t.Fatalf("got %s %q, want %q", name, got, value)
	}
}

const epochOK = `{"ok":true,"received_at":"1970-01-01T00:00:00Z"}`

func TestAFormPostIsAcceptedWith201AndItsTimestamp(t *testing.T) {
	e := start(t, testSettings())
	res := e.postForm("email=ada%40example.com&name=Ada+L")
	wantStatus(t, res, 201)
	wantHeader(t, res, "Content-Type", "application/json")
	if res.body != epochOK {
		t.Fatalf("got %s", res.body)
	}
}

func TestFormAndJSONSubmissionsAreStoredOnePerLineWithATimestamp(t *testing.T) {
	e := start(t, testSettings())
	wantStatus(t, e.postForm("email=ada%40example.com&name=Ada+L"), 201)
	wantStatus(t, e.postJSON(`{ "email": "bob@example.com", "n": 3 }`), 201)
	stored, _ := e.stored()
	want := `{"received_at":"1970-01-01T00:00:00Z","kind":"form","fields":{"email":"ada@example.com","name":"Ada L"}}
{"received_at":"1970-01-01T00:00:00Z","kind":"json","fields":{"email":"bob@example.com","n":3}}
`
	if stored != want {
		t.Fatalf("stored:\n%s\nwant:\n%s", stored, want)
	}
}

func TestTheOwnerListsStoredSubmissionsAsAJSONArray(t *testing.T) {
	e := start(t, testSettings())
	if got := e.get("/submissions", "owner-token").body; got != "[]" {
		t.Fatalf("empty listing: got %s", got)
	}
	wantStatus(t, e.postForm("a=1"), 201)
	wantStatus(t, e.postForm("b=2"), 201)
	res := e.get("/submissions", "owner-token")
	wantStatus(t, res, 200)
	wantHeader(t, res, "Content-Type", "application/json")
	want := `[{"received_at":"1970-01-01T00:00:00Z","kind":"form","fields":{"a":"1"}},{"received_at":"1970-01-01T00:00:00Z","kind":"form","fields":{"b":"2"}}]`
	if res.body != want {
		t.Fatalf("got %s", res.body)
	}
}

func TestListingRefusesAMissingOrWrongTokenAndIsOffWithoutOne(t *testing.T) {
	e := start(t, testSettings())
	wantStatus(t, e.get("/submissions", ""), 401)
	wrong := e.get("/submissions", "owner-tokem")
	wantStatus(t, wrong, 401)
	wantHeader(t, wrong, "WWW-Authenticate", "Bearer")
	wantStatus(t, e.get("/submissions", "owner-token-and-more"), 401)
	req, _ := http.NewRequest("GET", e.url+"/submissions", nil)
	req.Header.Set("Authorization", "Basic owner-token")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("a Basic token: got %v, %v; want 401", res, err)
	}

	off := start(t, Settings{})
	wantStatus(t, off.get("/submissions", ""), 403)
	wantStatus(t, off.get("/submissions", "anything"), 403)
}

func TestTheBearerSchemeIsCaseInsensitive(t *testing.T) {
	e := start(t, testSettings())
	req, _ := http.NewRequest("GET", e.url+"/submissions", nil)
	req.Header.Set("Authorization", "bearer owner-token")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("got %d", res.StatusCode)
	}
}

func TestBadRequestsAreRejectedAndNothingIsStored(t *testing.T) {
	e := start(t, testSettings())
	notJSON := e.postJSON(`{"email": `)
	wantStatus(t, notJSON, 400)
	if notJSON.body != `{"ok":false,"error":"body is not valid JSON"}` {
		t.Fatalf("got %s", notJSON.body)
	}
	wantStatus(t, e.postJSON(`["a"]`), 400)
	wantStatus(t, e.postForm(""), 400)
	wantStatus(t, e.do("POST", "/submit", "text/html", "<b>x</b>", ""), 415)
	wrongMethod := e.get("/submit", "")
	wantStatus(t, wrongMethod, 405)
	wantHeader(t, wrongMethod, "Allow", "POST")
	wantStatus(t, e.do("POST", "/submissions", formType, "a=1", "owner-token"), 405)
	wantStatus(t, e.do("DELETE", "/", "", "", ""), 405)
	wantStatus(t, e.get("/nope", ""), 404)
	e.wantNothingStored()
}

func TestAnOversizedBodyIsRejectedWith413AndNotStored(t *testing.T) {
	e := start(t, testSettings())
	atLimit := "a=" + strings.Repeat("x", 254)
	wantStatus(t, e.postForm(atLimit), 201)
	res := e.postForm(atLimit + "x")
	wantStatus(t, res, 413)
	if res.body != `{"ok":false,"error":"body is larger than 256 bytes"}` {
		t.Fatalf("got %s", res.body)
	}
	if n := strings.Count(e.get("/submissions", "owner-token").body, "received_at"); n != 1 {
		t.Fatalf("got %d stored submissions, want 1", n)
	}
}

func TestABodyWithoutALengthIsStillCutOffAtTheLimit(t *testing.T) {
	e := start(t, testSettings())
	// An io.Reader that is not a *strings.Reader makes the client send the body chunked,
	// with no Content-Length, so only reading it can find it is too large.
	body := io.MultiReader(strings.NewReader("a="), strings.NewReader(strings.Repeat("x", 300)))
	req, _ := http.NewRequest("POST", e.url+"/submit", body)
	req.Header.Set("Content-Type", formType)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 413 {
		t.Fatalf("got %d, want 413", res.StatusCode)
	}
	e.wantNothingStored()
}

func TestAFormPostRedirectsToTheThankYouURLAndAJSONPostDoesNot(t *testing.T) {
	e := start(t, Settings{RedirectURL: "https://example.com/thanks"})
	res := e.postForm("email=ada%40example.com")
	wantStatus(t, res, 303)
	wantHeader(t, res, "Location", "https://example.com/thanks")
	wantStatus(t, e.postJSON(`{"a":1}`), 201)
}

func TestAFilledHoneypotGetsTheNormalSuccessAnswerButNothingIsStored(t *testing.T) {
	e := start(t, testSettings())
	res := e.postForm("email=bot%40spam.co&_honeypot=http%3A%2F%2Fspam")
	wantStatus(t, res, 201)
	if res.body != epochOK {
		t.Fatalf("got %s", res.body)
	}
	wantStatus(t, e.postJSON(`{"email":"bot@spam.co","_honeypot":"x"}`), 201)
	e.wantNothingStored()
	wantStatus(t, e.postForm("email=ada%40example.com&_honeypot="), 201)
	want := `[{"received_at":"1970-01-01T00:00:00Z","kind":"form","fields":{"email":"ada@example.com"}}]`
	if got := e.get("/submissions", "owner-token").body; got != want {
		t.Fatalf("got %s", got)
	}
}

func TestATrappedFormPostStillRedirectsToTheThankYouURL(t *testing.T) {
	e := start(t, Settings{RedirectURL: "/thanks"})
	res := e.postForm("email=bot%40spam.co&_honeypot=1")
	wantStatus(t, res, 303)
	wantHeader(t, res, "Location", "/thanks")
	e.wantNothingStored()
}

func TestSubmittedMarkupIsStoredAsAnEscapedJSONStringNeverAsMarkup(t *testing.T) {
	e := start(t, testSettings())
	res := e.postForm("msg=%3Cscript%3Ealert(%22x%22)%3C%2Fscript%3E")
	wantStatus(t, res, 201)
	wantHeader(t, res, "X-Content-Type-Options", "nosniff")
	listed := e.get("/submissions", "owner-token")
	wantHeader(t, listed, "Content-Type", "application/json")
	if !strings.Contains(listed.body, `"msg":"<script>alert(\"x\")</script>"`) {
		t.Fatalf("got %s", listed.body)
	}
}

func TestTheHealthRouteAnswersOK(t *testing.T) {
	e := start(t, testSettings())
	res := e.get("/", "")
	wantStatus(t, res, 200)
	wantHeader(t, res, "X-Content-Type-Options", "nosniff")
	if res.body != "go-forms ok\n" {
		t.Fatalf("got %q", res.body)
	}
	wantStatus(t, e.do("HEAD", "/", "", "", ""), 200)
}

func TestAnUnwritableDataFileAnswers500(t *testing.T) {
	e := start(t, Settings{Token: "owner-token", DataPath: filepath.Join(t.TempDir(), "missing-dir", "subs.jsonl")})
	res := e.postForm("a=1")
	wantStatus(t, res, 500)
	if res.body != `{"ok":false,"error":"could not store the submission"}` {
		t.Fatalf("got %s", res.body)
	}
}

func TestAnUnreadableDataFileAnswers500(t *testing.T) {
	e := start(t, Settings{Token: "owner-token", DataPath: t.TempDir()})
	wantStatus(t, e.get("/submissions", "owner-token"), 500)
}

func TestConcurrentSubmissionsAreEachStoredOnTheirOwnLine(t *testing.T) {
	e := start(t, testSettings())
	const n = 40
	done := make(chan int, n)
	for i := 0; i < n; i++ {
		go func() {
			res, err := http.Post(e.url+"/submit", formType, strings.NewReader("a="+strings.Repeat("y", 200)))
			if err != nil {
				done <- 0
				return
			}
			res.Body.Close()
			done <- res.StatusCode
		}()
	}
	for i := 0; i < n; i++ {
		if status := <-done; status != 201 {
			t.Fatalf("got status %d", status)
		}
	}
	stored, _ := e.stored()
	lines := strings.Split(strings.TrimSuffix(stored, "\n"), "\n")
	if len(lines) != n {
		t.Fatalf("got %d lines, want %d", len(lines), n)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, `{"received_at":`) || !strings.HasSuffix(line, `"}}`) {
			t.Fatalf("torn line %q", line)
		}
	}
}

func TestTheOwnerExportsStoredSubmissionsAsJSONAndCSVDownloads(t *testing.T) {
	e := start(t, testSettings())
	wantStatus(t, e.postForm("email=ada%40example.com&name=Ada+L"), 201)
	wantStatus(t, e.postJSON(`{"email":"bob@example.com","n":3}`), 201)

	json := e.get("/submissions.json", "owner-token")
	wantStatus(t, json, 200)
	wantHeader(t, json, "Content-Type", "application/json")
	wantHeader(t, json, "Content-Disposition", `attachment; filename="submissions.json"`)
	if listed := e.get("/submissions", "owner-token"); json.body != listed.body {
		t.Fatalf("export %s differs from listing %s", json.body, listed.body)
	}

	csv := e.get("/submissions.csv", "owner-token")
	wantStatus(t, csv, 200)
	wantHeader(t, csv, "Content-Type", "text/csv; charset=utf-8")
	wantHeader(t, csv, "Content-Disposition", `attachment; filename="submissions.csv"`)
	wantHeader(t, csv, "X-Content-Type-Options", "nosniff")
	want := "\"received_at\",\"kind\",\"email\",\"name\",\"n\"\r\n" +
		"\"1970-01-01T00:00:00Z\",\"form\",\"ada@example.com\",\"Ada L\",\"\"\r\n" +
		"\"1970-01-01T00:00:00Z\",\"json\",\"bob@example.com\",\"\",\"3\"\r\n"
	if csv.body != want {
		t.Fatalf("got %q", csv.body)
	}
}

func TestExportsNeedTheListingTokenAndAreOffWithoutOne(t *testing.T) {
	e := start(t, testSettings())
	wantStatus(t, e.postForm("a=1"), 201)
	for _, path := range []string{"/submissions.json", "/submissions.csv"} {
		missing := e.get(path, "")
		wantStatus(t, missing, 401)
		if strings.Contains(missing.body, "received_at") {
			t.Fatalf("%s leaked submissions without a token: %s", path, missing.body)
		}
		wantHeader(t, missing, "Content-Disposition", "")
		wantStatus(t, e.get(path, "owner-tokem"), 401)
	}
	off := start(t, Settings{})
	wantStatus(t, off.get("/submissions.json", ""), 403)
	wantStatus(t, off.get("/submissions.csv", "anything"), 403)
}
