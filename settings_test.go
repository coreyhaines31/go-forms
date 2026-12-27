package forms

import (
	"errors"
	"testing"
)

func envOf(pairs ...string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		for i := 0; i+1 < len(pairs); i += 2 {
			if pairs[i] == name {
				return pairs[i+1], true
			}
		}
		return "", false
	}
}

func TestSettingsDefaultToLoopbackPort8080And64KiBAndNoListing(t *testing.T) {
	settings, listen, err := SettingsFrom(envOf())
	if err != nil {
		t.Fatal(err)
	}
	if settings != DefaultSettings() {
		t.Errorf("got %+v, want the defaults", settings)
	}
	if NoticeOn(settings) {
		t.Error("the notice is on by default")
	}
	if settings.Token != "" || settings.MaxBody != 65536 || settings.DataPath != "submissions.jsonl" {
		t.Errorf("got %+v", settings)
	}
	if listen != (Listen{AllInterfaces: false, Port: 8080}) || listen.Addr() != "127.0.0.1:8080" {
		t.Errorf("got %+v", listen)
	}
}

func TestSettingsAreReadFromFORMSVariables(t *testing.T) {
	settings, listen, err := SettingsFrom(envOf(
		"FORMS_TOKEN", "t", "FORMS_DATA", "/data/s.jsonl", "FORMS_REDIRECT_URL", "/thanks",
		"FORMS_MAX_BODY", "1024", "FORMS_PORT", "9000", "FORMS_HOST", "0.0.0.0",
	))
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{Token: "t", DataPath: "/data/s.jsonl", RedirectURL: "/thanks", MaxBody: 1024}
	if settings != want {
		t.Errorf("got %+v, want %+v", settings, want)
	}
	if listen != (Listen{AllInterfaces: true, Port: 9000}) || listen.Addr() != "0.0.0.0:9000" {
		t.Errorf("got %+v", listen)
	}
	_, local, err := SettingsFrom(envOf("FORMS_HOST", "localhost", "FORMS_REDIRECT_URL", ""))
	if err != nil || local.AllInterfaces {
		t.Errorf("localhost: got %+v, %v", local, err)
	}
}

func TestUnsafeOrMalformedSettingsAreRefused(t *testing.T) {
	bad := [][2]string{
		{"FORMS_REDIRECT_URL", "javascript:alert(1)"}, {"FORMS_REDIRECT_URL", "https://a.co/\r\nSet-Cookie: x"},
		{"FORMS_REDIRECT_URL", "ftp://a.co/thanks"}, {"FORMS_REDIRECT_URL", "/thanks\n"},
		{"FORMS_PORT", "0"}, {"FORMS_PORT", "65536"}, {"FORMS_PORT", "-1"}, {"FORMS_PORT", "80a"},
		{"FORMS_MAX_BODY", "lots"}, {"FORMS_MAX_BODY", "0"}, {"FORMS_MAX_BODY", "-5"}, {"FORMS_MAX_BODY", "99999999999999999999"},
		{"FORMS_HOST", "10.0.0.1"}, {"FORMS_HOST", "::"}, {"FORMS_DATA", ""},
		{"FORMS_POSTSHIBA_KEY", "k"}, {"FORMS_NOTIFY_FROM", "forms@x.co"},
	}
	for _, b := range bad {
		_, _, err := SettingsFrom(envOf(b[0], b[1]))
		var setting *BadSetting
		want := b[0]
		if b[0] == "FORMS_POSTSHIBA_KEY" || b[0] == "FORMS_NOTIFY_FROM" {
			want = "FORMS_NOTIFY_TO"
		}
		if !errors.As(err, &setting) || setting.Name != want {
			t.Errorf("%s=%q: got %v, want a BadSetting for %s", b[0], b[1], err, want)
		}
	}
	_, _, err := SettingsFrom(envOf("FORMS_NOTIFY_TO", "a@x.co"))
	if err == nil || err.Error() != "FORMS_POSTSHIBA_KEY must be set too, to send the email notice" {
		t.Errorf("FORMS_NOTIFY_TO alone: got %v", err)
	}
}

func TestTheEmailNoticeIsReadFromFORMSPOSTSHIBAKEYAndFORMSNOTIFYVariables(t *testing.T) {
	settings, _, err := SettingsFrom(envOf(
		"FORMS_POSTSHIBA_KEY", " ps-key\n", "FORMS_NOTIFY_TO", "a@x.co, b@x.co", "FORMS_NOTIFY_FROM", "forms@x.co",
	))
	if err != nil {
		t.Fatal(err)
	}
	if settings.PostShibaKey != "ps-key" || settings.NotifyTo != "a@x.co, b@x.co" || settings.NotifyFrom != "forms@x.co" {
		t.Errorf("got %+v", settings)
	}
	if !NoticeOn(settings) {
		t.Error("the notice is off")
	}
	off, _, err := SettingsFrom(envOf("FORMS_POSTSHIBA_KEY", "", "FORMS_NOTIFY_TO", " "))
	if err != nil || NoticeOn(off) {
		t.Errorf("blank settings: got %+v, %v", off, err)
	}
}
