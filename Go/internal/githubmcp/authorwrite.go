package githubmcp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// AuthorWriteOperation is the project forge operation the control plane sends to the
// executor of a GitHub App installation (#10701). The executor has the App's key, so it
// asks GitHub whether a pull request's author can write to the repository. A webhook
// says CONTRIBUTOR or NONE for a member whose organisation membership is private.
const AuthorWriteOperation = "github/author-write"

// AuthorWriteRequest is the Request of an AuthorWriteOperation call.
type AuthorWriteRequest struct {
	Hook  string `json:"hook"`
	Login string `json:"login"`
}

// AuthorWriteAnswer is the executor's answer to an AuthorWriteOperation call.
type AuthorWriteAnswer struct {
	Write bool `json:"write"`
}

// CanWrite says whether login can push to the repository with this ID.
type CanWrite func(ctx context.Context, repo int64, login string) (bool, error)

// CanWrite asks GitHub for login's permission on the repository (metadata: read). A 404
// (no such user, or no access) is no.
func (g *RealGitHub) CanWrite(ctx context.Context, repo int64, login string) (bool, error) {
	if repo <= 0 || !validLogin(login) {
		return false, errors.New("give a repository and a GitHub login")
	}
	var answer struct {
		Permission string `json:"permission"`
	}
	path := fmt.Sprintf("repositories/%d/collaborators/%s/permission", repo, url.PathEscape(login))
	if err := g.get(ctx, path, false, &answer); err != nil {
		var refused *GitHubError
		if errors.As(err, &refused) && refused.Kind == NotFound {
			return false, nil
		}
		return false, err
	}
	// GitHub's permission field gives "write" for the maintain role too.
	return answer.Permission == "admin" || answer.Permission == "write", nil
}

const loginRunes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_[]"

func validLogin(login string) bool {
	if login == "" || len(login) > 39+len("[bot]") {
		return false
	}
	for _, r := range login {
		if !strings.ContainsRune(loginRunes, r) {
			return false
		}
	}
	return true
}

const (
	// In memory only: at most 512 answers, each kept 5 minutes; the oldest goes first when full.
	authorWriteMost = 512
	authorWriteFor  = 5 * time.Minute
)

type authorWriteKept struct {
	write bool
	at    time.Time
}

// AuthorWriteCache keeps GitHub's answers for a short time per repository and login, so a
// burst of deliveries asks once (#10701). Errors are not kept.
type AuthorWriteCache struct {
	now  func() time.Time
	mu   sync.Mutex
	kept map[string]authorWriteKept
	one  singleflight.Group
}

// NewAuthorWriteCache keeps answers for five minutes, at most 512 of them. The answer is
// GitHub's for the repository and login, whoever asks, so one cache serves every App.
func NewAuthorWriteCache() *AuthorWriteCache {
	return &AuthorWriteCache{now: time.Now, kept: map[string]authorWriteKept{}}
}

// With is ask behind the cache.
func (c *AuthorWriteCache) With(ask CanWrite) CanWrite {
	return func(ctx context.Context, repo int64, login string) (bool, error) {
		return c.CanWrite(ctx, repo, login, ask)
	}
}

// CanWrite is the kept answer, else ask's; callers at the same time share one ask.
func (c *AuthorWriteCache) CanWrite(ctx context.Context, repo int64, login string, ask CanWrite) (bool, error) {
	key := strconv.FormatInt(repo, 10) + "/" + strings.ToLower(login)
	c.mu.Lock()
	kept, ok := c.kept[key]
	c.mu.Unlock()
	if ok && c.now().Sub(kept.at) < authorWriteFor {
		return kept.write, nil
	}
	value, err, _ := c.one.Do(key, func() (any, error) {
		write, err := ask(ctx, repo, login)
		if err != nil {
			return false, err
		}
		c.keep(key, write)
		return write, nil
	})
	if err != nil {
		return false, err
	}
	return value.(bool), nil
}

func (c *AuthorWriteCache) keep(key string, write bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, ok := c.kept[key]; !ok && len(c.kept) >= authorWriteMost {
		oldest := ""
		for k, v := range c.kept {
			if now.Sub(v.at) >= authorWriteFor {
				delete(c.kept, k)
			} else if oldest == "" || v.at.Before(c.kept[oldest].at) {
				oldest = k
			}
		}
		if len(c.kept) >= authorWriteMost {
			delete(c.kept, oldest)
		}
	}
	c.kept[key] = authorWriteKept{write: write, at: now}
}
