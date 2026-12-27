package forms

import (
	"bytes"
	"encoding/json"
	"errors"
)

// member is one member of a JSON object, in the order it was sent. Repeated keys are kept.
type member struct {
	key string
	// value is the member's value re-encoded as compact JSON.
	value []byte
}

// str is the member's value when it is a JSON string.
func (m member) str() (string, bool) {
	if len(m.value) == 0 || m.value[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(m.value, &s) != nil {
		return "", false
	}
	return s, true
}

var errNotObject = errors.New("not a JSON object")

// objectMembers parses text as one JSON object and returns its members in order, each value
// re-encoded from its parsed form. It fails with errNotObject when text is valid JSON of
// another type.
func objectMembers(text []byte) ([]member, error) {
	if !json.Valid(text) {
		return nil, errors.New("invalid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') {
		return nil, errNotObject
	}
	var members []member
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := keyTok.(string)
		var value bytes.Buffer
		if err := reencode(dec, &value); err != nil {
			return nil, err
		}
		members = append(members, member{key: key, value: value.Bytes()})
	}
	return members, nil
}

// reencode reads the next JSON value from dec and writes it to out as compact JSON. Object
// members keep their order and repeated keys; numbers keep their text.
func reencode(dec *json.Decoder, out *bytes.Buffer) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		closing := byte(']')
		if t == '{' {
			closing = '}'
		}
		out.WriteByte(byte(t))
		for first := true; dec.More(); first = false {
			if !first {
				out.WriteByte(',')
			}
			if t == '{' {
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				key, _ := keyTok.(string)
				writeString(out, key)
				out.WriteByte(':')
			}
			if err := reencode(dec, out); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
		out.WriteByte(closing)
	case string:
		writeString(out, t)
	case json.Number:
		out.WriteString(t.String())
	case bool:
		if t {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case nil:
		out.WriteString("null")
	}
	return nil
}

// writeString writes s to out as a JSON string. HTML characters are not escaped, since the
// output is only ever served as JSON or CSV.
func writeString(out *bytes.Buffer, s string) {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)           // encoding a string cannot fail
	out.Truncate(out.Len() - 1) // drop the newline Encode adds
}
