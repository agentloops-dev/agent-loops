package fastjson

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFieldsAreThoseOfJSONUnmarshal(t *testing.T) {
	for _, in := range []string{
		`{}`, ` {"a":1,"b":"x\"y","c":{"d":[1,2,{"e":null}]},"d":"é"} `, `{"a":1,"a":2}`,
		`{"a":"` + strings.Repeat("QUJD", 1000) + `"}`,
		`{`, `{"a"}`, `{"a":1,}`, `[1]`, `{"a":1} x`, `null`, ``, `{"a":1}{"b":2}`,
	} {
		var want map[string]json.RawMessage
		wantOK := json.Unmarshal([]byte(in), &want) == nil && want != nil
		got, ok := Fields([]byte(in))
		if ok != wantOK {
			t.Errorf("%.30q: ok %v, want %v", in, ok, wantOK)
			continue
		}
		if !ok {
			continue
		}
		if len(got) != len(want) {
			t.Errorf("%.30q: %d members, want %d", in, len(got), len(want))
		}
		for k, v := range got {
			if string(v) != string(want[k]) {
				t.Errorf("%.30q: %s is %.30s, want %.30s", in, k, v, want[k])
			}
		}
	}
}

func TestValidIsJSONValid(t *testing.T) {
	for _, in := range []string{`{}`, `{"a":[1,2]}`, `"x"`, `1`, `{`, `{"a":1,}`, ``, `{"a":1} 2`, `{"a":"\x"}`, "{\"a\":\"\n\"}"} {
		if got, want := Valid([]byte(in)), json.Valid([]byte(in)); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}
