package sessionadmission

import "testing"

func TestReplayOutcome(t *testing.T) {
	t.Parallel()
	const host, session, token = "host", "session", "token"
	for _, tc := range []struct {
		name, receiptHost, receiptSession string
		cancelled, total, working         bool
		claimTotal, claimWorking          string
		want                              int
	}{
		{"both claims match", host, session, false, true, true, token, token, ReplayOK},
		{"wrong host", "other host", session, false, true, true, token, token, ReplayWrongOwner},
		{"wrong session", host, "other session", false, true, true, token, token, ReplayWrongOwner},
		{"cancelled", host, session, true, true, true, token, token, ReplayStale},
		{"stale total token", host, session, false, true, true, "old token", token, ReplayStale},
		{"stale working token", host, session, false, true, true, token, "old token", ReplayStale},
		{"owner before cancellation", "other host", session, true, true, true, token, token, ReplayWrongOwner},
		{"total only", host, session, false, true, false, token, "", ReplayOK},
		{"working only", host, session, false, false, true, "start token", token, ReplayOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ReplayOutcome(tc.receiptHost, tc.receiptSession, tc.cancelled,
				host, session, token, tc.total, tc.working, tc.claimTotal, tc.claimWorking)
			if got != tc.want {
				t.Fatalf("ReplayOutcome = %d, want %d", got, tc.want)
			}
		})
	}
}
