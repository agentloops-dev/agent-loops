package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestGlobalOptionsValidateAndRender(t *testing.T) {
	for _, args := range [][]string{{"--limit", "101"}, {"-o", "xml"}, {"--filter", "x"}} {
		_, _, err := parse(args)
		if err != nil {
			t.Fatal(err)
		}
		o, _, _ := parse(args)
		if codeOf(checkGlobalFlags(&o)) != exitError {
			t.Errorf("%v accepted", args)
		}
	}
	for _, mode := range []string{"json", "yaml", "id"} {
		var b bytes.Buffer
		records := []struct {
			ID string `json:"id"`
		}{{"abc"}}
		if err := writeRecords(&b, mode, records, []string{"abc"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), "abc") {
			t.Errorf("%s: %q", mode, b.String())
		}
	}
}

func TestFiltersRejectUnknownKey(t *testing.T) {
	if _, err := filterValues([]string{"state=running"}, "query", "archived"); codeOf(err) != exitError || !strings.Contains(err.Error(), "query, archived") {
		t.Fatal(err)
	}
}
