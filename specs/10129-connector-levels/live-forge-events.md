# Live check of GitLab, Forgejo and Bitbucket project events (#10289)

Status: **not run yet** (2026-12-23). The GitLab and Bitbucket accounts ask before use and no
approval came. New agent accounts on agentloops@fastmail.com (Alex's rule, 2026-12-23) stop at
a human check on sign-up: GitLab's puzzle, Atlassian's reCAPTCHA, Codeberg's image CAPTCHA.
Each is handed to a person; #10362 looks for a way past them. The code is ready; #10289 stays open.

Accounts (from `manage_accounts`): gitlab.com `agentstest` (450550ad), Bitbucket Cloud
workspace `agentloops-walk` (8f9c1be7). Forgejo has no account yet: make one on codeberg.org
with the `sign-up` skill.

## What the live run proves

`forgecontract.Live` now does this for every event the server offers, on a real repository:

1. Two polls answer, not fail (the cursor is one per event).
2. The cursor is stored as JSON and read back into a new map, as the daemon does when it
   resumes after a restart; a poll from it answers (`restartedPoll`).

References checked before commit are covered offline by each provider's `events_test.go`;
the live run shows only that real payloads pass the same checks without an error.

## Run

```sh
cd Go
AGENTS_LIVE_GITLAB_TOKEN=… AGENTS_LIVE_GITLAB_PROJECT=group/name \
  scripts/go.sh test -tags live -run ForgeContractLive -v ./internal/gitlabmcp/
AGENTS_LIVE_FORGEJO_URL=https://codeberg.org AGENTS_LIVE_FORGEJO_TOKEN=… AGENTS_LIVE_FORGEJO_REPO=owner/name \
  scripts/go.sh test -tags live -run ForgeContractLive -v ./internal/forgejomcp/
AGENTS_LIVE_BITBUCKET_EMAIL=… AGENTS_LIVE_BITBUCKET_TOKEN=… AGENTS_LIVE_BITBUCKET_REPO=workspace/name \
  scripts/go.sh test -tags live -run ForgeContractLive -v ./internal/bitbucketmcp/
```

Use a token made for the video only; record the run (#1793), blur the token, then revoke it.
