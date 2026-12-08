package main

import (
	"net/netip"
	"testing"
)

func TestHomeURLFor(t *testing.T) {
	local := func() string { return "box.local" }
	addr := func(s string) func() (netip.Addr, bool) {
		return func() (netip.Addr, bool) {
			if s == "" {
				return netip.Addr{}, false
			}
			a := netip.MustParseAddr(s)
			return a, !a.IsPrivate()
		}
	}
	for _, c := range []struct {
		name, goos, addr, want string
	}{
		{"linux takes its public address", "linux", "203.0.113.7", "https://203.0.113.7:8791"},
		{"linux takes a private one over its hostname", "linux", "10.0.0.5", "https://10.0.0.5:8791"},
		{"linux brackets IPv6", "linux", "2001:db8::1", "https://[2001:db8::1]:8791"},
		{"linux with no address takes its hostname", "linux", "", "https://box.local:8791"},
		{"a Mac keeps its Bonjour name", "darwin", "203.0.113.7", "https://box.local:8791"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := homeURLFor(c.goos, 8791, local, addr(c.addr)); got != c.want {
				t.Errorf("homeURLFor = %q, want %q", got, c.want)
			}
		})
	}
}
