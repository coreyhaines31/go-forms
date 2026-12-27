package forms

import (
	"errors"
	"testing"
	"time"
)

const formType = "application/x-www-form-urlencoded"

func mustParse(t *testing.T, contentType, body string) Submission {
	t.Helper()
	sub, err := ParseFields(contentType, []byte(body))
	if err != nil {
		t.Fatalf("ParseFields(%q, %q): %v", contentType, body, err)
	}
	return sub
}

func wantRefused(t *testing.T, err error, status int, message string) {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) {
		t.Fatalf("got error %v, want a *Refused", err)
	}
	if r.Status != status || r.Message != message {
		t.Fatalf("got refused %d %q, want %d %q", r.Status, r.Message, status, message)
	}
}

func TestContentTypeParametersAndCaseDoNotChangeHowABodyIsRead(t *testing.T) {
	json := mustParse(t, "Application/JSON; charset=utf-8", `{"a": [1, {"b": null}]}`)
	if want := (Submission{Kind: JSON, Fields: `{"a":[1,{"b":null}]}`}); json != want {
		t.Errorf("got %+v, want %+v", json, want)
	}
	form := mustParse(t, "application/x-www-form-urlencoded;charset=UTF-8", "q=a%26b&q=c&empty")
	if want := (Submission{Kind: Form, Fields: `{"q":"a&b","q":"c","empty":""}`}); form != want {
		t.Errorf("got %+v, want %+v", form, want)
	}
}

func TestJSONIsReencodedInOrderWithRepeatedKeys(t *testing.T) {
	body := "{ \"z\" : \"\\u0041<b>\", \"a\": {\"k\": 1, \"k\": 2.50}, \"z\": [true, false, null, -1e3] }"
	got := mustParse(t, "application/json", body)
	if want := `{"z":"A<b>","a":{"k":1,"k":2.50},"z":[true,false,null,-1e3]}`; got.Fields != want {
		t.Errorf("got %s, want %s", got.Fields, want)
	}
}

func TestAFilledHoneypotTrapsTheSubmissionAndIsNeverKeptInItsFields(t *testing.T) {
	bot := mustParse(t, formType, "email=x%40y.co&_honeypot=http%3A%2F%2Fspam")
	if want := (Submission{Kind: Form, Fields: `{"email":"x@y.co"}`, Trapped: true}); bot != want {
		t.Errorf("bot: got %+v, want %+v", bot, want)
	}
	person := mustParse(t, formType, "_honeypot=&email=x%40y.co&_honeypot=+")
	if want := (Submission{Kind: Form, Fields: `{"email":"x@y.co"}`}); person != want {
		t.Errorf("person: got %+v, want %+v", person, want)
	}
	onlyTrap := mustParse(t, formType, "_honeypot=1")
	if want := (Submission{Kind: Form, Fields: `{}`, Trapped: true}); onlyTrap != want {
		t.Errorf("only trap: got %+v, want %+v", onlyTrap, want)
	}
	_, err := ParseFields(formType, []byte("_honeypot="))
	wantRefused(t, err, 400, "submission has no fields")
	if mustParse(t, formType, "honeypot=1&_Honeypot=1").Trapped {
		t.Error("a field that is only like the honeypot trapped the submission")
	}
}

func TestAJSONHoneypotTrapsAnyValueButNullOrABlankString(t *testing.T) {
	for _, body := range []string{`{"_honeypot": "x", "a": 1}`, `{"a": 1, "_honeypot": 0}`, `{"a": 1, "_honeypot": false}`, `{"a": 1, "_honeypot": [] }`} {
		if got, want := mustParse(t, "application/json", body), (Submission{Kind: JSON, Fields: `{"a":1}`, Trapped: true}); got != want {
			t.Errorf("%s: got %+v, want %+v", body, got, want)
		}
	}
	for _, body := range []string{`{"_honeypot": " ", "a": 1}`, `{"a": 1, "_honeypot": null}`} {
		if got, want := mustParse(t, "application/json", body), (Submission{Kind: JSON, Fields: `{"a":1}`}); got != want {
			t.Errorf("%s: got %+v, want %+v", body, got, want)
		}
	}
	nested := mustParse(t, "application/json", `{"a": {"_honeypot": "x"}}`)
	if want := (Submission{Kind: JSON, Fields: `{"a":{"_honeypot":"x"}}`}); nested != want {
		t.Errorf("nested: got %+v, want %+v", nested, want)
	}
}

func TestBadBodiesAreRefused(t *testing.T) {
	cases := []struct {
		contentType, body string
		status            int
		message           string
	}{
		{formType, "a=\xff", 400, "body is not UTF-8"},
		{formType, "a=%ff", 400, "submission is not UTF-8"},
		{formType, "", 400, "submission has no fields"},
		{formType, "&&", 400, "submission has no fields"},
		{"application/json", `{"email": `, 400, "body is not valid JSON"},
		{"application/json", `{"a":1} {"b":2}`, 400, "body is not valid JSON"},
		{"application/json", `["a"]`, 400, "JSON body must be an object"},
		{"application/json", `"a"`, 400, "JSON body must be an object"},
		{"application/json", `{}`, 400, "submission has no fields"},
		{"text/html", "<b>x</b>", 415, "send application/x-www-form-urlencoded or application/json"},
		{"", "a=1", 415, "send application/x-www-form-urlencoded or application/json"},
	}
	for _, c := range cases {
		_, err := ParseFields(c.contentType, []byte(c.body))
		wantRefused(t, err, c.status, c.message)
	}
}

func TestFormValuesAreDecoded(t *testing.T) {
	got := mustParse(t, formType, "name=Ada+L&note=50%25+off&bad=%zz+x&=v&k=")
	if want := `{"name":"Ada L","note":"50% off","bad":"%zz x","":"v","k":""}`; got.Fields != want {
		t.Errorf("got %s, want %s", got.Fields, want)
	}
}

func TestRecordLine(t *testing.T) {
	at := time.Date(2026, 12, 26, 18, 31, 55, 275465427, time.FixedZone("PST", -8*3600))
	got := RecordLine(at, Form, `{"a":"1"}`)
	if want := `{"received_at":"2026-12-27T02:31:55.275465427Z","kind":"form","fields":{"a":"1"}}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := RecordLine(time.Unix(0, 0), JSON, `{}`), `{"received_at":"1970-01-01T00:00:00Z","kind":"json","fields":{}}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestListingSkipsBlankLines(t *testing.T) {
	if got := ListJSON(""); got != "[]" {
		t.Errorf("got %s, want []", got)
	}
	if got := ListJSON("{\"a\":1}\n\n  \r\n{\"b\":2}\r\n"); got != `[{"a":1},{"b":2}]` {
		t.Errorf("got %s", got)
	}
}

func TestAnEmptyTokenNeverMatches(t *testing.T) {
	if TokenMatches("", "") {
		t.Error("an empty token matched")
	}
	if !TokenMatches("abc", "abc") {
		t.Error("the right token did not match")
	}
	if TokenMatches("abc", "ab") || TokenMatches("abc", "abcd") {
		t.Error("a wrong token matched")
	}
}

func TestCSVHasAColumnPerFieldNameInFirstSeenOrderAndQuotesEveryCell(t *testing.T) {
	if got := ListCSV(""); got != "\"received_at\",\"kind\"\r\n" {
		t.Errorf("empty: got %q", got)
	}
	stored := `{"received_at":"T1","kind":"form","fields":{"email":"a@b.co","msg":"say \"hi\",\nthen go","tag":"x","tag":"y"}}

not a stored line
{"received_at":"T2","kind":"json","fields":{"plan":"pro","email":"c@d.co","n":-5,"meta":{"k":[1,null]}}}
{"received_at":"T3","kind":"form","fields":{"name":"é","msg":""}}
{"received_at":"T4","kind":"form","fields":"not an object"}
{"kind":"form","fields":{"skipped":"no time"}}
`
	want := "\"received_at\",\"kind\",\"email\",\"msg\",\"tag\",\"plan\",\"n\",\"meta\",\"name\"\r\n" +
		"\"T1\",\"form\",\"a@b.co\",\"say \"\"hi\"\",\nthen go\",\"x\ny\",\"\",\"\",\"\",\"\"\r\n" +
		"\"T2\",\"json\",\"c@d.co\",\"\",\"\",\"pro\",\"-5\",\"{\"\"k\"\":[1,null]}\",\"\"\r\n" +
		"\"T3\",\"form\",\"\",\"\",\"\",\"\",\"\",\"\",\"é\"\r\n"
	if got := ListCSV(stored); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestCSVKeepsSubmittedTextFromRunningAsASpreadsheetFormula(t *testing.T) {
	stored := `{"received_at":"T1","kind":"form","fields":{"=k":"=HYPERLINK(\"x\")","a":"+1","b":"-x","c":"@SUM(1)","d":"\tq","e":"\rq","f":"a=b"}}`
	want := "\"received_at\",\"kind\",\"'=k\",\"a\",\"b\",\"c\",\"d\",\"e\",\"f\"\r\n" +
		"\"T1\",\"form\",\"'=HYPERLINK(\"\"x\"\")\",\"'+1\",\"'-x\",\"'@SUM(1)\",\"'\tq\",\"'\rq\",\"a=b\"\r\n"
	if got := ListCSV(stored); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}
