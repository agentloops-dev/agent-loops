package hostsetup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/redact"
	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/gitremote"
	"github.com/agentloops-dev/agent-loops/Go/internal/procgroup"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// waitForPullWork waits for the host's setup.sh to finish before it reads the repositories.
func waitForPullWork(ctx context.Context, d *Deps) (wire.MachineSetupWork, error) {
	pause := d.Poll
	var retry setupRetry
	for {
		work, err := call[wire.MachineSetupWork](d, wire.CallSetupPullWork.Name, wire.Empty{})
		if err != nil {
			if err := retry.wait(ctx, err, d.retryDelay, func(time.Time, string) {}); err != nil {
				return work, fmt.Errorf("could not read the projects to pull: %w", err)
			}
			continue
		}
		retry = setupRetry{}
		if !on(work.WaitUser) && !on(work.UserFailed) {
			return work, nil
		}
		select {
		case <-ctx.Done():
			return work, ctx.Err()
		case <-time.After(pause):
		}
		pause = min(2*pause, 15*time.Second)
	}
}

func on(value *bool) bool { return value != nil && *value }

func pullProjects(ctx context.Context, o *Options, d *Deps, rep *Reporter, work *wire.MachineSetupWork) (folders, problems []string) {
	if len(work.ProjectIds)+len(work.Clones) == 0 {
		return nil, nil
	}
	known, err := call[[]wire.FolderSummary](d, wire.CallFoldersList.Name, wire.FoldersListRequest{IncludeArchived: true})
	if err != nil {
		return nil, []string{"Could not read the folders on this machine: " + err.Error()}
	}
	repositories := append([]wire.MachineSetupRepository(nil), work.Repositories...)
	for _, address := range work.Clones {
		repositories = append(repositories, wire.MachineSetupRepository{Repository: &wire.ProjectRepository{URL: address}})
	}
	step := wire.MachineSetupStepIDProjects
	for _, project := range repositories {
		if project.Problem != nil {
			problems = append(problems, *project.Problem)
			continue
		}
		folder, err := pullProject(ctx, o.Home, d.retryDelay, rep, project, known)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if err := registerPulledFolder(d, folder, project.ID); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", filepath.Base(folder), err))
			continue
		}
		if !slices.Contains(folders, folder) && !slices.Contains(o.Projects, folder) {
			folders = append(folders, folder)
		}
		rep.Say(step, wire.MachineSetupStateRunning, filepath.Base(folder)+" pulled", "")
	}
	return folders, problems
}

func registerPulledFolder(d *Deps, folder, projectID string) error {
	request := wire.AddFolderRequest{Folder: store.FolderURL(folder)}
	if projectID != "" {
		request.Project = &projectID
	}
	got, err := call[wire.FolderSummary](d, wire.CallFoldersAdd.Name, request)
	if err != nil {
		return err
	}
	if projectID != "" && (got.Project == nil || *got.Project != projectID) {
		return errors.New("could not add this folder to its project")
	}
	if got.Folder.ArchivedAt != nil {
		_, err = call[wire.FolderSummary](d, wire.CallFoldersUnarchive.Name, wire.FolderRequest{Folder: request.Folder})
	}
	return err
}

func pullProject(ctx context.Context, home string, delay time.Duration, rep *Reporter, project wire.MachineSetupRepository, known []wire.FolderSummary) (string, error) {
	if project.Repository == nil || !gitremote.ValidCloneURL(project.Repository.URL) {
		return "", fmt.Errorf("%s has no valid clone address", project.Name)
	}
	remote, _ := gitremote.ParseAddress(project.Repository.URL)
	parent := os.Getenv("AGENTS_CLONE_PARENT")
	if parent == "" {
		parent = home
	} else if strings.HasPrefix(parent, "~/") {
		parent = filepath.Join(home, strings.TrimPrefix(parent, "~/"))
	} else if parent == "~" {
		parent = home
	}
	dest := filepath.Join(parent, remote.FolderName)
	if project.ID != "" {
		for i := range known {
			if f := &known[i]; f.Exists && f.Project != nil && *f.Project == project.ID {
				dest = store.FolderPath(f.Folder.Folder)
				break
			}
		}
	}
	step := wire.MachineSetupStepIDProjects
	retry := setupRetry{wake: rep.retryWake(step)}
	for {
		rep.Say(step, wire.MachineSetupStateRunning, "Pulling "+filepath.Base(dest), "")
		attempt, cancel := retry.attemptContext(ctx)
		err := cloneOrFetch(attempt, dest, remote, project.Repository.Branch)
		cancel()
		if err == nil {
			return dest, nil
		}
		if err := retry.wait(ctx, err, delay, func(next time.Time, words string) {
			rep.retry(step, next, words)
		}); err != nil {
			return "", err
		}
	}
}

func cloneOrFetch(ctx context.Context, dest string, remote gitremote.Remote, branch string) error {
	parentPath, name := filepath.Dir(dest), filepath.Base(dest)
	if !filepath.IsLocal(name) || name == "." {
		return errors.New("invalid project folder name")
	}
	// The parent is the host's configured clone directory or a folder already in its catalog.
	//nolint:gosec // G703: the directory is chosen on this host and the repository contributes one base name.
	if err := os.MkdirAll(parentPath, 0o700); err != nil {
		return err
	}
	parent, err := os.OpenRoot(parentPath)
	if err != nil {
		return err
	}
	defer parent.Close()
	if _, err := parent.Lstat(name); err == nil {
		return fetchProject(ctx, dest, remote, branch)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return stageProjectClone(ctx, parent, name, remote, branch)
}

func fetchProject(ctx context.Context, dest string, remote gitremote.Remote, branch string) error {
	prefix := exec.CommandContext(ctx, "git", "rev-parse", "--show-prefix")
	prefix.Dir = dest
	top, prefixErr := prefix.Output()
	config := exec.CommandContext(ctx, "git", "config", "--local", "--get", "remote.origin.url")
	config.Dir = dest
	raw, err := config.Output()
	existing, ok := gitremote.ParseAddress(strings.TrimSpace(string(raw)))
	if prefixErr != nil || strings.TrimSpace(string(top)) != "" || err != nil || !ok || existing.Host != remote.Host || existing.Path != remote.Path {
		return fmt.Errorf("%s already exists and is not a clone of %s/%s", dest, remote.Host, remote.Path)
	}
	if err := pullGit(ctx, dest, remote, "fetch", "--", "origin"); err != nil {
		return err
	}
	if branch != "" {
		return pullGit(ctx, dest, remote, "switch", "--", branch)
	}
	return nil
}

func stageProjectClone(ctx context.Context, parent *os.Root, name string, remote gitremote.Remote, branch string) error {
	// The installer lock covers this staging folder, which can remain after an interrupted clone.
	stage := name + ".agent-loops-pull"
	marker := filepath.Join(stage, "pull-in-progress")
	staged := filepath.Join(stage, "repository")
	if err := prepareCloneStage(parent, stage, marker, staged); err != nil {
		return err
	}
	defer func() {
		_ = parent.RemoveAll(staged)
		_ = parent.Remove(marker)
		_ = parent.Remove(stage)
	}()
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "--branch="+branch)
	}
	args = append(args, "--", remote.URL, staged)
	if err := pullGit(ctx, parent.Name(), remote, args...); err != nil {
		return err
	}
	if _, err := parent.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s appeared while Git ran", filepath.Join(parent.Name(), name))
	}
	return parent.Rename(staged, name)
}

func prepareCloneStage(parent *os.Root, stage, marker, staged string) error {
	err := parent.Mkdir(stage, 0o700)
	if errors.Is(err, os.ErrExist) {
		info, statErr := parent.Lstat(stage)
		if statErr != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a pull staging directory", stage)
		}
		mark, statErr := parent.Lstat(marker)
		if statErr != nil || !mark.Mode().IsRegular() {
			return fmt.Errorf("%s already exists", stage)
		}
		return parent.RemoveAll(staged)
	}
	if err != nil {
		return err
	}
	// store-bounds: not a store: an empty marker in the one staging directory for this checkout.
	if err := parent.WriteFile(marker, nil, 0o600); err != nil {
		_ = parent.Remove(stage)
		return err
	}
	return nil
}

// Use the machine's Git configuration, including credentials set up by setup.sh.
func pullGit(ctx context.Context, dir string, remote gitremote.Remote, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // G702: direct Git invocation; URL is validated and positional values follow --.
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.WaitDelay = 2 * time.Second
	procgroup.Own(cmd)
	defer procgroup.End(cmd)
	if _, err := cmd.Output(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("this machine does not have Git installed")
		}
		var failed *exec.ExitError
		words := ""
		if errors.As(err, &failed) {
			words = string(failed.Stderr)
		}
		why := errors.New(gitremote.CloneFailure(remote, redact.Text(cloneURLUser.ReplaceAllString(words, "${1}"))))
		if cloneNetworkError(words) {
			return projectNetworkError{why}
		}
		return why
	}
	return nil
}

var cloneHTTPRetry = regexp.MustCompile(`(?i)\breturned error: (408|429|500|502|503|504)\b`)

var cloneURLUser = regexp.MustCompile(`(?i)((?:https?|ssh)://)[^/\s'"<>]+@`)

type projectNetworkError struct{ error }

func cloneNetworkError(words string) bool {
	low := strings.ToLower(words)
	for _, permanent := range []string{"authentication failed", "repository not found", "permission denied", "host key verification failed", "could not read username", "could not read password", "returned error: 401", "returned error: 403", "returned error: 404"} {
		if strings.Contains(low, permanent) {
			return false
		}
	}
	return setupNetworkError(errors.New(words)) || cloneHTTPRetry.MatchString(words) ||
		strings.Contains(low, "early eof") || strings.Contains(low, "rpc failed") ||
		strings.Contains(low, "failed to connect") || strings.Contains(low, "operation timed out")
}
