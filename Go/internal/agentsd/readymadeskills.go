package agentsd

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
)

// A ready-made skill (#5559), with or without a workflow, is written to
// ~/.agents/skills/<id>/SKILL.md when it is missing, and the digest of what was written is kept
// in madeReadyMadeSkillsPath. A later pin writes its version over a copy the person did not
// edit: one the same as the copy the daemon made, or as an earlier ready-made version. A copy
// the person edited, or a link, stays theirs. A workflow's changed skill makes the workflow
// wait for the person's approval, as a changed workflow does (#5091).

// madeReadyMadeSkillsPath keeps the readyMadeSkillDigest of each skill copy the daemon made, by id.
func madeReadyMadeSkillsPath(home string) string {
	return filepath.Join(home, ".agents", "settings", "ready-made-skills.json")
}

func madeReadyMadeSkills(home string) map[string]string {
	made := map[string]string{}
	if data, err := os.ReadFile(madeReadyMadeSkillsPath(home)); err == nil {
		_ = json.Unmarshal(data, &made)
	}
	return made
}

func markReadyMadeSkillMade(home, id, digest string) {
	made := madeReadyMadeSkills(home)
	if made[id] == digest {
		return
	}
	if _, had := made[id]; !had && keepsReadyMadeID(madeReadyMadeSkillsPath(home), id, len(made)) != nil {
		return
	}
	made[id] = digest
	data, err := json.Marshal(made)
	if err == nil && os.MkdirAll(filepath.Dir(madeReadyMadeSkillsPath(home)), 0o750) == nil {
		// store-bounds: kind=key-value; count=1_000; size=256B an id; age=until-deleted; applied=on write (one more is refused) (#7349)
		_ = store.WriteAtomically(madeReadyMadeSkillsPath(home), data, 0o600)
	}
}

const retiredNewAppSkill = "start-a-new-app"
