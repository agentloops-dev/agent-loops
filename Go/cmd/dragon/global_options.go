package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

func checkGlobalFlags(o *options) error {
	if o.limit < 1 || o.limit > 100 {
		return &exit{code: exitError, msg: "--limit must be between 1 and 100"}
	}
	if o.output != "" && !oneOf(o.output, outputs) {
		return &exit{code: exitError, msg: "--output must be table, json, yaml or id"}
	}
	if o.json && o.output != "" && o.output != "json" {
		return &exit{code: exitError, msg: "--json and --output disagree"}
	}
	if o.json {
		o.output = "json"
	}
	for _, f := range o.filters {
		if !strings.Contains(f, "=") {
			return &exit{code: exitError, msg: "--filter needs key=value"}
		}
	}
	return nil
}

func oneOf(v string, choices []string) bool {
	for _, c := range choices {
		if c == v {
			return true
		}
	}
	return false
}

func filterValues(filters []string, keys ...string) (map[string]string, error) {
	values := make(map[string]string)
	for _, f := range filters {
		key, value, ok := strings.Cut(f, "=")
		if !ok || !oneOf(key, keys) {
			return nil, &exit{code: exitError, msg: fmt.Sprintf("Unknown --filter key %q. Keys: %s", key, strings.Join(keys, ", "))}
		}
		values[key] = value
	}
	return values, nil
}

func writeRecords(out io.Writer, mode string, records any, ids []string) error {
	switch mode {
	case "json":
		return json.NewEncoder(out).Encode(records)
	case "yaml":
		b, err := json.Marshal(records) // use wire JSON names before YAML conversion
		if err != nil {
			return err
		}
		var value any
		if err := json.Unmarshal(b, &value); err != nil {
			return err
		}
		y, err := yaml.Marshal(value)
		if err != nil {
			return err
		}
		_, err = out.Write(y)
		return err
	case "id":
		for _, id := range ids {
			if _, err := fmt.Fprintln(out, id); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}
