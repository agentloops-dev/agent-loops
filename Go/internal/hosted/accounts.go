package hosted

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/signin"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// Where things are in the service's store:
//
//	hosted/v1/accounts/<id>.json   an account: who signed up, and when
//	hosted/v1/<provider>/<subject>.json  a sign-in's account, written once (one account
//	                               each): github/<id>, apple/<sub> or google/<sub> (#3386)
//	hosted/v1/keys/control.sealed  this service's own key, for its session key
//	hosted/v1/allow/<login>.json   a GitHub login that may sign up (#2152, signup.go)
//	hosted/v1/invites/<code>.json  an invite link, and who used it
//	hosted/v1/waiting/<who>.json   a sign-in on the waitlist: its place's key below
//	hosted/v1/waitlist/<place>.json  the waitlist, in order of its keys
//	hosted/v1/blocked/<who>.json   a sign-in that may not sign up
//	hosted/v1/emails/<mark>.json   a verified email's account, one each (#3388)
//	hosted/v1/blocked/email/<mark>.json  an email that may not sign up
//
// <who> is a GitHub user's id, as before #3386, or apple/<sub> or google/<sub>. <mark> is
// an email's keyed hash (emailMark), never the address.
//	hosted/v1/stripe/<event>.json  a Stripe event acted on, so once (#2225, billing.go)
//	accounts/<id>/v1/…             the account's control plane's store, its sealed key too
const (
	hostedPrefix   = "hosted/"
	accountsPrefix = "accounts/"
)

// Account is one sign-up: the sign-in it is for, and its control plane's id.
type Account struct {
	ID string `json:"id"`
	// Who signed up: their control plane's first person signs in with it too (#3386).
	SignIn SignIn `json:"signIn"`
	// The keyed hash of the email the provider verified (#3388), for one account per
	// email and blocks by email; "" when there was none.
	EmailMark string    `json:"emailMark,omitempty"`
	Created   time.Time `json:"created"`
	// The plan whose limits hold (spec 1003 FR-020): "" is free.
	Plan string `json:"plan,omitempty"`
	// The last day (UTC, "2006-01-02") the account was used (#6785): a sign-in, a client or a
	// machine's socket, or the day a paid plan ended. "" on a record from before it: the
	// idle sweep writes the day it first sees the record.
	LastUsed string `json:"lastUsed,omitempty"`
	// Set by the operator, or by the idle sweep (Idle): the control plane is stopped and
	// refuses every request.
	Suspended *Suspension `json:"suspended,omitempty"`
	// When its name's certificate was first allowed (FR-008), so it counts once.
	Certificate *time.Time `json:"certificate,omitempty"`
	// Its Stripe customer and subscription (#2225, FR-035): no card data.
	StripeCustomer     string `json:"stripe_customer,omitempty"`
	StripeSubscription string `json:"stripe_subscription,omitempty"`
}

// Suspension is why and when the operator suspended an account, or the idle sweep paused it.
// An idle pause is a suspension so that a copy of the service from before #6785 refuses the
// account too.
type Suspension struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// The service paused it for idle (#6785), not the operator: the owner's sign-in lifts it.
	Idle bool `json:"idle,omitempty"`
	// When an idle pause becomes a delete.
	Deletes *time.Time `json:"deletes,omitempty"`
}

// SignIn is who signed in (#3386): a provider (apple, google or github) and its subject,
// which never changes, as the control plane keys a person's sign-in. GitHub's subject is
// its numeric id, and Login its login when they signed in, for the page and the allowlist;
// Apple and Google give no login, and none is asked for. Created is when a GitHub account
// was made, for the minimum age (#2152); it is not kept. Email is the address the
// provider verified (#3388), in lower case, or "": it is not kept either, only its mark.
type SignIn struct {
	Provider string    `json:"provider"`
	Subject  string    `json:"subject"`
	Login    string    `json:"login,omitempty"`
	Created  time.Time `json:"-"`
	Email    string    `json:"-"`
}

// gitHubSignIn is a GitHub user's sign-in.
func gitHubSignIn(id int64, login string) SignIn {
	return SignIn{Provider: signin.GitHub, Subject: strconv.FormatInt(id, 10), Login: login}
}

// who is the sign-in in a key: a GitHub user's id alone, as before #3386, so their
// records are where they were; <provider>/<subject> for the others.
func (si *SignIn) who() string {
	if si.Provider == signin.GitHub {
		return si.Subject
	}
	return si.Provider + "/" + si.Subject
}

// String is the sign-in as the operator's tool says it: provider:subject.
func (si SignIn) String() string { return si.Provider + ":" + si.Subject }

// Shown is the sign-in as the account page says it: "GitHub as ana", or "Apple".
func (si SignIn) Shown() string { //nolint:gocritic // the account page's template calls it on a SignIn value
	if si.Login != "" {
		return signin.Title(si.Provider) + " as " + si.Login
	}
	return signin.Title(si.Provider)
}

// valid says a sign-in can be a key: a provider this service knows, and a subject of
// letters, digits, dots, hyphens and underscores (Apple's is 000123.abc….0123; GitHub's
// is digits).
func (si *SignIn) valid() bool {
	if si.Provider != signin.Apple && si.Provider != signin.Google && si.Provider != signin.GitHub {
		return false
	}
	if si.Subject == "" || len(si.Subject) > 255 || si.Subject[0] == '.' {
		return false
	}
	for i := 0; i < len(si.Subject); i++ {
		c := si.Subject[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
		if si.Provider == signin.GitHub && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// oldGitHubSignIn is the sign-in of a GitHub id in an invite or waitlist record from
// before #3386; none for no id.
func oldGitHubSignIn(id int64) SignIn {
	if id <= 0 {
		return SignIn{}
	}
	return gitHubSignIn(id, "")
}

type accounts struct {
	store store.Store
	now   func() time.Time
}

// A free account is paused after 90 days with no use, and deleted with its links 90 days after
// that (#6785, idleaccounts.go). A paid account stays while it is paid: the one exception to
// the 90-day rule left (#7094), and its clock starts on the day its plan ends.
const (
	// store-bounds: kind=document; count=100; size=8KiB a record; age=until-deleted; applied=on sign-up (refused), on write (refused), on Delete Account, and the hourly sweep pauses a free one 90 days idle and deletes it 90 days later
	accountsFolder = hostedPrefix + "v1/accounts/"
	// store-bounds: kind=key-value; count=100; size=128B a record; age=until-deleted; applied=on sign-up, one an account at most, and on Delete Account or its account's idle delete
	emailsFolder = hostedPrefix + "v1/emails/"
	// accountRecordMost is the largest account record. The reason for a suspension is its only
	// part with no limit of its own.
	accountRecordMost = 8 << 10
)

func accountKey(id string) string { return accountsFolder + id + ".json" }
// signInKey is a sign-in's link to its account: hosted/v1/github/<id>.json for a GitHub
// user, as before #3386.
func signInKey(si *SignIn) string {
	return hostedPrefix + "v1/" + si.Provider + "/" + si.Subject + ".json"
}
func emailKey(mark string) string { return emailsFolder + mark + ".json" }
func accountStore(st store.Store, id string) *store.Prefixed {
	return store.NewPrefixed(st, accountsPrefix+id+"/")
}

// bySignIn is the account a sign-in signed up with, or nil.
func (a *accounts) bySignIn(ctx context.Context, user *SignIn) (*Account, error) {
	if !user.valid() {
		return nil, nil
	}
	o, err := a.store.Get(ctx, signInKey(user))
	if err != nil || o == nil {
		return nil, err
	}
	var link struct {
		Account string `json:"account"`
	}
	if err := json.Unmarshal(o.Data, &link); err != nil {
		return nil, err
	}
	return a.get(ctx, link.Account)
}

// byEmail is the account an email's mark signed up with, or nil.
func (a *accounts) byEmail(ctx context.Context, mark string) (*Account, error) {
	if mark == "" {
		return nil, nil
	}
	o, err := a.store.Get(ctx, emailKey(mark))
	if err != nil || o == nil {
		return nil, err
	}
	var link struct {
		Account string `json:"account"`
	}
	if err := json.Unmarshal(o.Data, &link); err != nil {
		return nil, err
	}
	return a.get(ctx, link.Account)
}

func (a *accounts) get(ctx context.Context, id string) (*Account, error) {
	if !validID(id) {
		return nil, nil
	}
	o, err := a.store.Get(ctx, accountKey(id))
	if err != nil || o == nil {
		return nil, err
	}
	var acc Account
	if err := json.Unmarshal(o.Data, &acc); err != nil {
		return nil, err
	}
	return &acc, nil
}

// make is a sign-up with no email: makeMarked with none.
func (a *accounts) make(ctx context.Context, user *SignIn) (*Account, bool, error) {
	return a.makeMarked(ctx, user, "")
}

// makeMarked is a sign-up: the sign-in's link first, then the email's (mark, when not ""), each
// written only if absent, so a person gets one account however many times they sign up at
// once, and an email one however many providers it signs up with (#3388). It says whether
// it was made.
func (a *accounts) makeMarked(ctx context.Context, signIn *SignIn, mark string) (*Account, bool, error) {
	if !signIn.valid() {
		return nil, false, fmt.Errorf("%s is not a sign-in", *signIn)
	}
	user := *signIn
	user.Email = ""
	id, err := a.freeID(ctx)
	if err != nil {
		return nil, false, err
	}
	now := a.now().UTC()
	acc := Account{ID: id, SignIn: user, EmailMark: mark, Created: now, LastUsed: dayOf(now)}
	link, _ := json.Marshal(map[string]string{"account": acc.ID})
	if _, err := a.store.Put(ctx, signInKey(&user), link, store.Absent); err != nil {
		if store.IsConflict(err) {
			existing, err := a.bySignIn(ctx, &user)
			return existing, false, err
		}
		return nil, false, err
	}
	if mark != "" {
		if _, err := a.store.Put(ctx, emailKey(mark), link, store.Absent); err != nil {
			// Another sign-in with the same email made its account first: that one is theirs.
			_ = a.store.Delete(ctx, signInKey(&user))
			if store.IsConflict(err) {
				existing, err := a.byEmail(ctx, mark)
				return existing, false, err
			}
			return nil, false, err
		}
	}
	data, _ := json.MarshalIndent(acc, "", "  ")
	if _, err := a.store.Put(ctx, accountKey(acc.ID), data, store.Absent); err != nil {
		return nil, false, err
	}
	return &acc, true, nil
}

// freeID is a new account's id: never one a deleted account's tombstone still holds, whose
// address answers gone (#6785).
func (a *accounts) freeID(ctx context.Context) (string, error) {
	for range 5 {
		id := newID()
		o, err := a.store.Get(ctx, goneKey(id))
		if err != nil {
			return "", err
		}
		if o == nil {
			return id, nil
		}
	}
	return "", errors.New("no free id for the account")
}

// update changes an account's record by f, again on a conflict, and gives it back as
// written; nil when there is no account.
func (a *accounts) update(ctx context.Context, id string, f func(*Account)) (*Account, error) {
	for range 5 {
		o, err := a.store.Get(ctx, accountKey(id))
		if err != nil || o == nil {
			return nil, err
		}
		var acc Account
		if err := json.Unmarshal(o.Data, &acc); err != nil {
			return nil, err
		}
		f(&acc)
		data, _ := json.MarshalIndent(acc, "", "  ")
		// One that is over already may still change, when it does not grow.
		if len(data) > accountRecordMost && len(data) > len(o.Data) {
			return nil, fmt.Errorf("the account's record would be %d bytes, and the most is %d", len(data), accountRecordMost)
		}
		if _, err := a.store.Put(ctx, accountKey(id), data, store.Matching(o.ETag)); err != nil {
			if store.IsConflict(err) {
				continue
			}
			return nil, err
		}
		return &acc, nil
	}
	return nil, fmt.Errorf("account %s kept changing", id)
}

// all is every account, in order of id.
func (a *accounts) all(ctx context.Context) ([]Account, error) {
	keys, err := a.store.List(ctx, accountsFolder)
	if err != nil {
		return nil, err
	}
	var list []Account
	for _, k := range keys {
		id := strings.TrimSuffix(strings.TrimPrefix(k.Key, accountsFolder), ".json")
		if acc, err := a.get(ctx, id); err != nil {
			return nil, err
		} else if acc != nil {
			list = append(list, *acc)
		}
	}
	return list, nil
}

// count is how many accounts there are.
func (a *accounts) count(ctx context.Context) (int, error) {
	keys, err := a.store.List(ctx, accountsFolder)
	return len(keys), err
}

// remove deletes the account: its control plane's whole store, the invites its sign-in
// used, its email's link, then the account, then the sign-in's link, so a stop part way is finished by
// deleting again.
func (a *accounts) remove(ctx context.Context, acc *Account) error {
	if _, err := store.DeleteAll(ctx, accountStore(a.store, acc.ID)); err != nil {
		return fmt.Errorf("its store: %w", err)
	}
	if err := a.removeInvites(ctx, &acc.SignIn); err != nil {
		return fmt.Errorf("its invites: %w", err)
	}
	if err := a.store.Delete(ctx, usageKey(acc.ID)); err != nil {
		return err
	}
	if mark := acc.EmailMark; mark != "" {
		if other, err := a.byEmail(ctx, mark); err != nil {
			return err
		} else if other == nil || other.ID == acc.ID {
			if err := a.store.Delete(ctx, emailKey(mark)); err != nil {
				return err
			}
		}
	}
	if err := a.store.Delete(ctx, accountKey(acc.ID)); err != nil {
		return err
	}
	return a.store.Delete(ctx, signInKey(&acc.SignIn))
}

// removeInvites deletes each invite that user used (#3672), so no record keeps who they
// were. The sign-up gate refuses a deleted invite as used, so nobody can use it again.
func (a *accounts) removeInvites(ctx context.Context, user *SignIn) error {
	keys, err := a.store.List(ctx, invitesFolder)
	if err != nil {
		return err
	}
	for _, k := range keys {
		o, err := a.store.Get(ctx, k.Key)
		if err != nil {
			return err
		}
		var rec Invite
		if o == nil || json.Unmarshal(o.Data, &rec) != nil || !rec.Used.was(user) {
			continue
		}
		if err := a.store.Delete(ctx, k.Key); err != nil {
			return err
		}
	}
	return nil
}

// was says whether user used the invite: by their sign-in, or by their GitHub id before
// #3386.
func (u *Used) was(user *SignIn) bool {
	if u == nil {
		return false
	}
	by := oldGitHubSignIn(u.GitHub)
	if u.By != nil {
		by = *u.By
	}
	return by.Provider != "" && by.Provider == user.Provider && by.Subject == user.Subject
}

// An account's id is its control plane's host name: ten lower-case letters and digits,
// random, so it says nothing of who signed up.
const idLetters = "abcdefghijklmnopqrstuvwxyz0123456789"

func newID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = idLetters[int(b[i])%len(idLetters)]
	}
	// A name starts with a letter.
	b[0] = idLetters[int(b[0])%26]
	return string(b)
}

func validID(id string) bool {
	if len(id) != 10 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
