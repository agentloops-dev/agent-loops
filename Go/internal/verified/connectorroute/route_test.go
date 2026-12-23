package connectorroute

import "testing"

func TestRouteAllowed(t *testing.T) {
	t.Parallel()
	source := Source{Organisation: "org", Connection: "app", ID: "repo", Active: true}
	route := Route{
		Organisation: "org", Connection: "app", Source: "repo",
		ProjectOrganisation: "org", Project: "project", Active: true,
	}
	if !RouteAllowed(source, route) {
		t.Fatal("matching active route was refused")
	}
	for _, tc := range []struct {
		name   string
		change func(*Source, *Route)
	}{
		{"foreign route", func(_ *Source, r *Route) { r.Organisation = "other" }},
		{"foreign project", func(_ *Source, r *Route) { r.ProjectOrganisation = "other" }},
		{"inactive route", func(_ *Source, r *Route) { r.Active = false }},
		{"inactive connection", func(s *Source, _ *Route) { s.Active = false }},
		{"wrong connection", func(_ *Source, r *Route) { r.Connection = "other" }},
		{"wrong source", func(_ *Source, r *Route) { r.Source = "other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := source, route
			tc.change(&s, &r)
			if RouteAllowed(s, r) {
				t.Fatal("route was accepted")
			}
		})
	}
}

func TestRecipientAllowed(t *testing.T) {
	t.Parallel()
	recipient := Recipient{Organisation: "org", Project: "project", Machine: "machine", Key: "key", Approved: true}
	if !RecipientAllowed(true, "org", "project", recipient) {
		t.Fatal("approved recipient was refused")
	}
	if RecipientAllowed(false, "org", "project", recipient) ||
		RecipientAllowed(true, "other-org", "project", recipient) ||
		RecipientAllowed(true, "org", "other-project", recipient) {
		t.Fatal("recipient was accepted outside the payload scope")
	}
	recipient.Revoked = true
	if RecipientAllowed(true, "org", "project", recipient) {
		t.Fatal("revoked recipient was accepted")
	}
}
