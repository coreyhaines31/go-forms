// Package forms is a tiny form endpoint: POST /submit stores a form or JSON submission as one
// line of JSON, and GET /submissions lists them for the owner. Submitted content is only ever
// parsed as data and re-encoded as JSON text; it is never run, rendered as HTML, or used as a
// path.
package forms

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// HoneypotField is the hidden spam-trap field. People never see it, so a submission that fills
// it in came from a bot: it is answered as usual but not stored. It is never stored, even when
// empty.
const HoneypotField = "_honeypot"

// Kind is what a submission's body was sent as.
type Kind int

const (
	// Form is an application/x-www-form-urlencoded body.
	Form Kind = iota
	// JSON is an application/json body.
	JSON
)

// String is the kind as it is stored: "form" or "json".
func (k Kind) String() string {
	if k == Form {
		return "form"
	}
	return "json"
}

// Submission is a parsed submission: what it was sent as, its fields object as compact JSON
// text, and whether it filled in [HoneypotField].
type Submission struct {
	Kind    Kind
	Fields  string
	Trapped bool
}

// Refused is why a submission was refused, with the HTTP status it answers.
type Refused struct {
	Status  int
	Message string
}

func (r *Refused) Error() string { return fmt.Sprintf("%d %s", r.Status, r.Message) }

// ParseFields parses the submission in body sent with contentType. Form fields become strings,
// in the order they were sent, repeated keys included. A JSON body must be an object and is
// re-encoded from its parsed form, so its text is never passed through as sent.
// [HoneypotField] is left out of the fields; a value in it other than blanks or null sets
// Trapped. A refused body fails with a *Refused.
func ParseFields(contentType string, body []byte) (Submission, error) {
	var kind Kind
	switch mediaType(contentType) {
	case "application/x-www-form-urlencoded":
		kind = Form
	case "application/json":
		kind = JSON
	default:
		return Submission{}, &Refused{415, "send application/x-www-form-urlencoded or application/json"}
	}
	if !utf8.Valid(body) {
		return Submission{}, &Refused{400, "body is not UTF-8"}
	}
	if kind == Form {
		return formSubmission(string(body))
	}
	return jsonSubmission(body)
}

// RecordLine is one stored line, {"received_at":"...","kind":"form","fields":{...}}, without
// the newline.
func RecordLine(at time.Time, kind Kind, fieldsJSON string) string {
	var out bytes.Buffer
	out.WriteString(`{"received_at":`)
	writeString(&out, formatTime(at))
	out.WriteString(`,"kind":`)
	writeString(&out, kind.String())
	out.WriteString(`,"fields":`)
	out.WriteString(fieldsJSON)
	out.WriteString("}")
	return out.String()
}

// ListJSON joins the stored lines of text into one JSON array, skipping blank lines.
func ListJSON(text string) string {
	var out strings.Builder
	out.WriteString("[")
	first := true
	for _, line := range strings.Split(text, "\n") {
		row := strings.TrimSpace(line)
		if row == "" {
			continue
		}
		if !first {
			out.WriteString(",")
		}
		out.WriteString(row)
		first = false
	}
	out.WriteString("]")
	return out.String()
}

// ListCSV writes the stored lines of text as CSV (RFC 4180, CRLF line ends, every cell
// quoted). The columns are received_at, kind, then each field name in the order it first
// appears. A string value is written as is and any other value as its JSON text; a repeated
// form field's values share one cell, one per line. A field name or string value that starts
// with '=', '+', '-', '@', tab or carriage return gets a leading "'", so a spreadsheet shows it
// instead of running it as a formula. Blank lines and lines that are not a stored submission
// are skipped.
func ListCSV(text string) string {
	var columns []string
	var rows [][]string
	for _, line := range strings.Split(text, "\n") {
		members, err := objectMembers([]byte(strings.TrimSpace(line)))
		if err != nil {
			continue
		}
		at, okAt := first(members, "received_at")
		kind, okKind := first(members, "kind")
		fields, okFields := first(members, "fields")
		if !okAt || !okKind || !okFields {
			continue
		}
		fieldMembers, err := objectMembers(fields.value)
		if err != nil {
			continue
		}
		atText, _ := at.str()
		kindText, _ := kind.str()
		row := []string{atText, kindText}
		for _, f := range fieldMembers {
			key := csvText(f.key)
			col := slices.Index(columns, key)
			if col < 0 {
				col = len(columns)
				columns = append(columns, key)
			}
			for len(row) < col+3 {
				row = append(row, "")
			}
			value := string(f.value)
			if s, ok := f.str(); ok {
				value = csvText(s)
			}
			if row[col+2] != "" {
				row[col+2] += "\n"
			}
			row[col+2] += value
		}
		rows = append(rows, row)
	}
	var out strings.Builder
	out.WriteString(`"received_at","kind"`)
	for _, name := range columns {
		out.WriteString(",")
		writeCSVCell(&out, name)
	}
	out.WriteString("\r\n")
	for _, row := range rows {
		for i := 0; i < len(columns)+2; i++ {
			if i > 0 {
				out.WriteString(",")
			}
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			writeCSVCell(&out, cell)
		}
		out.WriteString("\r\n")
	}
	return out.String()
}

// first is the first member named key.
func first(members []member, key string) (member, bool) {
	for _, m := range members {
		if m.key == key {
			return m, true
		}
	}
	return member{}, false
}

func writeCSVCell(out *strings.Builder, cell string) {
	out.WriteString(`"`)
	out.WriteString(strings.ReplaceAll(cell, `"`, `""`))
	out.WriteString(`"`)
}

// csvText is submitted text with a leading "'" when a spreadsheet would read it as a formula.
func csvText(text string) string {
	if text != "" && strings.IndexByte("=+-@\t\r", text[0]) >= 0 {
		return "'" + text
	}
	return text
}

// TokenMatches reports whether given is the configured token, compared in constant time. An
// empty token never matches.
func TokenMatches(expected, given string) bool {
	return expected != "" && subtle.ConstantTimeCompare([]byte(expected), []byte(given)) == 1
}

// formatTime is at in RFC 3339 with as many fractional digits as it needs, in UTC.
func formatTime(at time.Time) string {
	return at.UTC().Format(time.RFC3339Nano)
}

// mediaType is the media type of a Content-Type value: lowercase, without parameters such as
// charset.
func mediaType(contentType string) string {
	if mt, _, err := mime.ParseMediaType(contentType); err == nil {
		return mt
	}
	end, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(end))
}

func formSubmission(text string) (Submission, error) {
	var out bytes.Buffer
	out.WriteString("{")
	count := 0
	trapped := false
	valid := true
	for _, part := range strings.Split(text, "&") {
		if part == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(part, "=")
		key, value := unescape(rawKey), unescape(rawValue)
		if key == HoneypotField {
			if strings.TrimSpace(value) != "" {
				trapped = true
			}
			continue
		}
		if !utf8.ValidString(key) || !utf8.ValidString(value) {
			valid = false
		}
		if count > 0 {
			out.WriteString(",")
		}
		writeString(&out, key)
		out.WriteString(":")
		writeString(&out, value)
		count++
	}
	out.WriteString("}")
	if count == 0 && !trapped {
		return Submission{}, &Refused{400, "submission has no fields"}
	}
	if !valid {
		return Submission{}, &Refused{400, "submission is not UTF-8"}
	}
	return Submission{Kind: Form, Fields: out.String(), Trapped: trapped}, nil
}

// unescape decodes one form-encoded key or value. Text that is not valid percent-encoding is
// kept as sent, with '+' still read as a space.
func unescape(s string) string {
	if v, err := url.QueryUnescape(s); err == nil {
		return v
	}
	return strings.ReplaceAll(s, "+", " ")
}

func jsonSubmission(body []byte) (Submission, error) {
	members, err := objectMembers(body)
	if errors.Is(err, errNotObject) {
		return Submission{}, &Refused{400, "JSON body must be an object"}
	}
	if err != nil {
		return Submission{}, &Refused{400, "body is not valid JSON"}
	}
	var out bytes.Buffer
	out.WriteString("{")
	count := 0
	trapped := false
	for _, m := range members {
		if m.key == HoneypotField {
			blank := string(m.value) == "null"
			if s, ok := m.str(); ok {
				blank = strings.TrimSpace(s) == ""
			}
			if !blank {
				trapped = true
			}
			continue
		}
		if count > 0 {
			out.WriteString(",")
		}
		writeString(&out, m.key)
		out.WriteString(":")
		out.Write(m.value)
		count++
	}
	out.WriteString("}")
	if count == 0 && !trapped {
		return Submission{}, &Refused{400, "submission has no fields"}
	}
	return Submission{Kind: JSON, Fields: out.String(), Trapped: trapped}, nil
}
