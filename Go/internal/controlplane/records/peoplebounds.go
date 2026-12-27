package records

import (
	"fmt"

	"github.com/agentloops-dev/agent-loops/Go/internal/sizewords"
)

// The people's bounds (#7019, epic #6669). The control plane has one person (#10657): their
// record is never evicted, and a longer name or sign-in over the limit is refused. What the
// control plane itself notes (a removal an older build made, the local owner's key) is never
// refused.

// PersonMostBytes is the largest person record.
const PersonMostBytes = 16 << 10

// PersonLimitError is a write refused at a limit, in the words a person reads.
type PersonLimitError struct {
	Words string
}

func (e *PersonLimitError) Error() string { return e.Words }

// personWithin refuses a person whose record is over PersonMostBytes, unless it says no
// more of them than before.
func (r *Records) personWithin(before, after *Person) error {
	size, err := personSize(after)
	if err != nil {
		return err
	}
	if before != nil {
		if after.IsRemoved() {
			return nil
		}
		had, err := personSaid(before)
		if err != nil {
			return err
		}
		has, err := personSaid(after)
		if err != nil || has <= had {
			return err
		}
	}
	if size > PersonMostBytes {
		return &PersonLimitError{Words: fmt.Sprintf("This person's details are too large to keep: %s, and the most is %s. Remove some of their sign-ins or logins.", sizewords.Int(size), sizewords.Int(PersonMostBytes))}
	}
	return nil
}

// personSaid is the bytes of what a person says of them, without what
// the control plane notes.
func personSaid(p *Person) (int, error) {
	said := Person{Name: p.Name, SignIns: p.SignIns, GitHubLogin: p.GitHubLogin, GitLabLogin: p.GitLabLogin,
		LinearLogin: p.LinearLogin, JiraLogin: p.JiraLogin, ForgejoLogin: p.ForgejoLogin, BitbucketLogin: p.BitbucketLogin,
		AzureDevOpsLogin: p.AzureDevOpsLogin}
	return personSize(&said)
}

func personSize(p *Person) (int, error) {
	data, err := Encode(p)
	return len(data), err
}
