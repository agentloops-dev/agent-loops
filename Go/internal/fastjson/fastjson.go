// Package fastjson reads the lines of a send's parts without encoding/json's scanner (#7280).
//
// A part of a send is a line of about 5 MB, nearly all of it one base64 string. encoding/json
// scans a byte of it at about 100 MB/s, and the control plane scanned each part nine times (the
// line, "is it a part", the call, the signed copy), so one part cost it 0.4 s of a CPU and the
// four a machine has in flight kept a small VM's one CPU busy. The scanner of
// go-json-experiment/json (jsontext) reads the same bytes about ten times faster.
package fastjson

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/go-json-experiment/json/jsontext"
)

// Lines of this size and over are read here; a small one costs less to read as it always was.
const Large = 64 << 10

// options match encoding/json: it takes a repeated name and invalid UTF-8 in a string.
var options = jsontext.AllowDuplicateNames(true)

// Valid says b is one JSON value, as json.Valid does.
// The options permit the same input as encoding/json.
func Valid(b []byte) bool {
	return jsontext.Value(b).IsValid(options, jsontext.AllowInvalidUTF8(true))
}

// Fields reads the members of a JSON object, each value as it is in b (not a copy of it);
// false when b is not one object.
func Fields(b []byte) (map[string]json.RawMessage, bool) {
	d := jsontext.NewDecoder(bytes.NewBuffer(b), options, jsontext.AllowInvalidUTF8(true))
	if t, err := d.ReadToken(); err != nil || t.Kind() != '{' {
		return nil, false
	}
	out := map[string]json.RawMessage{}
	for d.PeekKind() != '}' {
		if d.PeekKind() != '"' {
			return nil, false
		}
		rawName, err := d.ReadValue()
		if err != nil {
			return nil, false
		}
		var name string
		if json.Unmarshal(rawName, &name) != nil {
			return nil, false
		}
		v, err := d.ReadValue()
		if err != nil {
			return nil, false
		}
		end := int(d.InputOffset())
		out[name] = json.RawMessage(b[end-len(v) : end])
	}
	if _, err := d.ReadToken(); err != nil {
		return nil, false
	}
	// Nothing but space may follow, as json.Unmarshal says.
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, false
	}
	return out, true
}

// Unquote is the string that the JSON string raw says; false when raw is not one.
func Unquote(raw json.RawMessage) (string, bool) {
	b, err := jsontext.AppendUnquote(nil, jsontext.Value(raw))
	return string(b), err == nil
}
