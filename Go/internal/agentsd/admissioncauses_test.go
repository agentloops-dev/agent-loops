package agentsd

import (
	"context"
	"errors"
	"testing"

	"github.com/agentloops-dev/agent-loops/Go/internal/sessionadmission"
)

// A control plane that says no gives its cause, not "project capacity is unavailable" (#8225).
func TestAdmissionAskSaysTheCause(t *testing.T) {
	t.Parallel()
	expired, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	<-expired.Done()
	if got := admissionAskFailed(expired, expired.Err()); got != sessionadmission.ErrNoAnswer {
		t.Errorf("no answer in time: %v", got)
	}
	said := errors.New("-32094 " + sessionadmission.ErrNotActive.Words)
	if got := admissionAskFailed(t.Context(), said); got != sessionadmission.ErrNotActive {
		t.Errorf("the control plane's cause: %v", got)
	}
	if got := admissionAskFailed(t.Context(), errors.New("-32603 internal error")); !errors.Is(got, sessionadmission.ErrUnavailable) {
		t.Errorf("an unknown cause: %v", got)
	}
}
