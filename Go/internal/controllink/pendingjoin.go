package controllink

import (
	"fmt"
	"strconv"
	"strings"
)

const JoinRefreshFile = "control-join-refresh"
const JoinDigitsFile = "control-join-digits"

type JoinRefresh struct {
	Setup    string `json:"setup"`
	Original string `json:"original"`
	Marker   string `json:"marker"`
}

// PendingJoinIdentity binds the fresh exchange challenge to a setup and its attempt.
// Attempt zero registers the guest. All other attempts need its registered key.
func PendingJoinIdentity(setup string, attempt int64) string {
	return "j:" + setup + "-" + strconv.FormatInt(attempt, 10)
}

func ParsePendingJoinID(id string) (string, int64, bool) {
	setup, generation, ok := strings.Cut(id, "-")
	attempt, err := strconv.ParseInt(generation, 10, 64)
	return setup, attempt, ok && len(setup) == 8 && IsHostID(setup) && err == nil &&
		attempt >= 0 && attempt <= 9999999999 && strconv.FormatInt(attempt, 10) == generation
}

func PendingJoinMarkerID(id string, attempt int64) string {
	return fmt.Sprintf("agentloops-join-%s-%d", id, attempt)
}

// PendingJoinKey uses the guest key and the control key. Registration also needs
// the first boot's secret, which has a separate, bounded life for this exchange.
func PendingJoinKey(private, peer, secret []byte, identity string) ([]byte, error) {
	shared, err := SharedSecret(private, peer)
	if err != nil {
		return nil, err
	}
	return HKDF(append(shared, secret...), []byte("agents-pending-join-v1"), []byte(identity), 32), nil
}
