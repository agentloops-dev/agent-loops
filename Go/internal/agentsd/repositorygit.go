package agentsd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// repositoryGitTimeout bounds a Git command that can go over the network.
const repositoryGitTimeout = 5 * time.Minute

// repositoryGit runs git in dir with env, for longer than git's usual deadline: a clone or a push
// goes over the network.
func repositoryGit(dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), repositoryGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("git is not installed on this machine")
		}
		lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
		if msg := strings.TrimSpace(strings.TrimPrefix(lines[len(lines)-1], "fatal: ")); msg != "" {
			return "", errors.New(msg)
		}
		return "", errors.New("git failed")
	}
	return strings.TrimSpace(out.String()), nil
}
