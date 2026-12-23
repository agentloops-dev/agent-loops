package userconnector

import (
	"testing"
	"time"
)

func TestDestinationsCoverOnlyWhatTheArgumentsName(t *testing.T) {
	cases := []struct {
		name         string
		destinations []string
		arguments    string
		want         bool
	}{
		{"no destinations", nil, `{"x":1}`, true},
		{"the project", []string{"sentry:acme/web"}, `{"organizationSlug":"acme","projectSlug":"web"}`, true},
		{"another project", []string{"sentry:acme/web"}, `{"organizationSlug":"acme","projectSlug":"api"}`, false},
		{"another organisation", []string{"sentry:acme/web"}, `{"organizationSlug":"evil","projectSlug":"web"}`, false},
		{"no project named", []string{"sentry:acme/web"}, `{"organizationSlug":"acme"}`, false},
		{"two projects that disagree", []string{"sentry:acme/web"}, `{"organizationSlug":"acme","projectSlug":"web","project":"api"}`, false},
		{"the whole organisation", []string{"sentry:acme"}, `{"organizationSlug":"acme","projectSlug":"api"}`, true},
		{"the organisation, no project", []string{"sentry:acme"}, `{"organizationSlug":"acme"}`, true},
		{"another organisation of two", []string{"sentry:acme", "sentry:beta"}, `{"organizationSlug":"beta"}`, true},
		{"no arguments", []string{"sentry:acme"}, ``, false},
		{"not an object", []string{"sentry:acme"}, `[1]`, false},
		{"a monitor", []string{"betterstack:42"}, `{"monitor_id":42}`, true},
		{"a monitor as a string", []string{"betterstack:42"}, `{"monitorId":"42"}`, true},
		{"another monitor", []string{"betterstack:42"}, `{"monitor_id":43}`, false},
		{"a monitor that is not a number", []string{"betterstack:42"}, `{"monitor_id":4.2}`, false},
		{"a Sentry call on a monitor grant", []string{"betterstack:42"}, `{"organizationSlug":"acme"}`, false},
		{"a bad destination", []string{"sentry:"}, `{"organizationSlug":"acme"}`, false},
	}
	for _, c := range cases {
		if got := DestinationsCover(c.destinations, []byte(c.arguments)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAGrantForOneProjectDoesNotAdmitAnotherProject(t *testing.T) {
	f := newFixture(t)
	f.grant.Destinations = []string{"sentry:acme/web"}
	if err := SignGrant(f.owner, &f.grant); err != nil {
		t.Fatal(err)
	}
	admit := func(arguments string) error {
		check, body := f.check(), f.body
		body.Arguments = []byte(arguments)
		check.Now = time.Now()
		_, err := check.Admit(&f.call, &body, f.revision)
		return err
	}
	if err := admit(`{"organizationSlug":"acme","projectSlug":"web"}`); err != nil {
		t.Fatal(err)
	}
	if err := admit(`{"organizationSlug":"acme","projectSlug":"api"}`); !isErr(err, ErrGrant) {
		t.Errorf("another project: %v", err)
	}
}
