package userconnector

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Destinations of a grant (#10295, specs/10129-connector-levels). A grant that names destinations
// lets a call act only where its arguments say it acts: a Sentry organisation or project, or a
// Better Stack monitor. The leader reads the call's own arguments, not what the tool answers, so
// a read-only grant for one project cannot read another. A call that names no destination, or
// names two that disagree, is refused: the check fails closed.
//
//	sentry:<organisation>            every project of the organisation
//	sentry:<organisation>/<project>  one project
//	betterstack:<monitor id>         one monitor

var (
	sentrySlug    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
	betterstackID = regexp.MustCompile(`^[0-9]{1,32}$`)

	sentryOrganisationKeys = []string{"organizationSlug", "organization_slug", "organization"}
	sentryProjectKeys      = []string{"projectSlug", "project_slug", "project", "projectSlugOrId"}
	betterstackMonitorKeys = []string{"monitor_id", "monitorId", "monitor"}
)

// DestinationValid says whether d is a destination a grant may name.
func DestinationValid(d string) bool {
	kind, rest, _ := strings.Cut(d, ":")
	switch kind {
	case "sentry":
		organisation, project, hasProject := strings.Cut(rest, "/")
		return sentrySlug.MatchString(organisation) && (!hasProject || sentrySlug.MatchString(project))
	case "betterstack":
		return betterstackID.MatchString(rest)
	}
	return false
}

// DestinationsCover says whether the arguments of a call name only destinations that the grant
// names. A grant with none names none, and the connector's own limits apply.
func DestinationsCover(destinations []string, arguments json.RawMessage) bool {
	if len(destinations) == 0 {
		return true
	}
	var args map[string]json.RawMessage
	if len(bytes.TrimSpace(arguments)) > 0 && json.Unmarshal(arguments, &args) != nil {
		return false
	}
	for _, d := range destinations {
		if DestinationValid(d) && destinationCovers(d, args) {
			return true
		}
	}
	return false
}

func destinationCovers(d string, args map[string]json.RawMessage) bool {
	kind, rest, _ := strings.Cut(d, ":")
	switch kind {
	case "sentry":
		organisation, project, hasProject := strings.Cut(rest, "/")
		organisations, ok := argumentValues(args, sentryOrganisationKeys)
		if !ok || len(organisations) != 1 || organisations[0] != organisation {
			return false
		}
		projects, ok := argumentValues(args, sentryProjectKeys)
		if !ok {
			return false
		}
		if !hasProject {
			return true
		}
		return len(projects) == 1 && projects[0] == project
	case "betterstack":
		monitors, ok := argumentValues(args, betterstackMonitorKeys)
		return ok && len(monitors) == 1 && monitors[0] == rest
	}
	return false
}

// argumentValues are the distinct values the arguments give under keys, as strings. ok is false
// when a value is neither a string nor a whole number, as no destination can be read from it.
func argumentValues(args map[string]json.RawMessage, keys []string) (values []string, ok bool) {
	for _, key := range keys {
		raw, present := args[key]
		if !present {
			continue
		}
		var s string
		var n json.Number
		switch {
		case json.Unmarshal(raw, &s) == nil:
		case json.Unmarshal(raw, &n) == nil:
			if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
				return nil, false
			}
			s = n.String()
		default:
			return nil, false
		}
		if s == "" {
			return nil, false
		}
		found := false
		for _, v := range values {
			found = found || v == s
		}
		if !found {
			values = append(values, s)
		}
	}
	return values, true
}
