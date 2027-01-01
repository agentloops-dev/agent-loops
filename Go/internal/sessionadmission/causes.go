package sessionadmission

import (
	"errors"
	"fmt"
	"strings"
)

// Cause is one reason why project capacity is unavailable (#8225). errors.Is finds
// ErrUnavailable in each, so the callers that wait or retry do not change. Its words
// say the cause and the next step; a person reads them in the start failure, in the
// session's capacity wait and in the places line.
type Cause struct{ Words string }

func (c *Cause) Error() string { return c.Words }

func (c *Cause) Is(target error) bool { return target == ErrUnavailable }

var (
	ErrNotConnected = &Cause{"the control plane is not connected, so this machine cannot confirm the project's capacity"}
	ErrNoAnswer     = &Cause{"the control plane did not answer in time; this machine asks again"}
	ErrNotActive    = &Cause{"waiting for every machine with a folder in this project to connect and enroll"}
	ErrNotEnrolled  = &Cause{"this machine has not enrolled in the project's capacity yet; it enrolls when it connects"}
	ErrEarlierTurn  = &Cause{"an earlier turn of this session is still running"}
	ErrTooLarge     = &Cause{"the project's capacity record is too large"}
	ErrHostFile     = &Cause{"this machine's admission file is too large or cannot be read"}
	ErrConflicts    = &Cause{"too many machines changed the project's capacity at once; this machine tries again"}
	ErrReceipts     = &Cause{"too many starts in the last 24 hours; new starts wait until older ones age out"}
	ErrTooMany      = &Cause{"the project has too many sessions or machines for its capacity record"}
	ErrMismatch     = &Cause{"this machine's record of the session's place does not match the project's; it checks again"}
	ErrInvalid      = &Cause{"the admission request is not valid"}
)

var causes = []*Cause{
	ErrNotConnected, ErrNoAnswer, ErrNotActive, ErrNotEnrolled, ErrEarlierTurn, ErrTooLarge,
	ErrHostFile, ErrConflicts, ErrReceipts, ErrTooMany, ErrMismatch, ErrInvalid,
}

// CauseOf is the cause in an error's words, as a control plane's answer carries them,
// or ErrUnavailable when no cause is known.
func CauseOf(err error) error {
	var cause *Cause
	if errors.As(err, &cause) {
		return cause
	}
	if err == nil {
		return ErrUnavailable
	}
	message := err.Error()
	for _, c := range causes {
		if strings.Contains(message, c.Words) {
			return c
		}
	}
	return ErrUnavailable
}

// Why is what a person reads when project capacity is unavailable: the cause's words,
// or the general words when no cause is known.
func Why(err error) string { return CauseOf(err).Error() }

// LimitReached is the refusal a control plane from before #10769 sends to a start by an agent
// or automation (#8542): the project has Count sessions
// that are not archived, at or over its Limit. This ledger never sends it. errors.Is
// finds ErrTotal in it.
type LimitReached struct{ Limit, Count int }

func (e *LimitReached) Error() string {
	return fmt.Sprintf("the project has %d sessions that are not archived, and its limit is %d (helpers.mostNotArchived). "+
		"Agents and automation start no more sessions until one is archived; a person's start is never refused", e.Count, e.Limit)
}

func (e *LimitReached) Is(target error) bool { return target == ErrTotal }
