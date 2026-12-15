// Package sessionadmission contains proved project admission decisions.
package sessionadmission

const (
	ReplayOK         = 0
	ReplayWrongOwner = 1
	ReplayStale      = 2
)

// ReplayOutcome checks the receipt owner before checking cancellation and claim tokens.
//
//lean:ensures result == 0 || result == 1 || result == 2
//lean:ensures (result == 0) == (receiptHost == host && receiptSession == session && !cancelled && (!total || claimTotal == token) && (!working || claimWorking == token))
//lean:ensures (result == 1) == (receiptHost != host || receiptSession != session)
//lean:ensures result == 2 ==> (cancelled || (total && claimTotal != token) || (working && claimWorking != token))
func ReplayOutcome(receiptHost, receiptSession string, cancelled bool,
	host, session, token string, total, working bool, claimTotal, claimWorking string) int {
	if receiptHost != host || receiptSession != session {
		return ReplayWrongOwner
	}
	if cancelled || total && claimTotal != token || working && claimWorking != token {
		return ReplayStale
	}
	return ReplayOK
}
