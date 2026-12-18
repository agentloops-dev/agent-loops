package controlplane

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/workspacecommands"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// Tested machine images (#9619, epic #9616; lifecycle and data model approved in #9622,
// gate 1). A person asks for an image of one provider and region; the control plane builds a
// private snapshot in the person's own DigitalOcean account and verifies it on a separate
// machine before New Machine may use it:
//
//  1. builder: a disposable droplet runs only the approved base set-up, removes its own
//     identity and powers off (workspacecommands.ImageBuildScript). It never joins.
//  2. snapshot: the provider snapshots the builder, named agentloops-image-<image id>; the
//     builder is deleted once the snapshot is listed.
//  3. verify: a second machine boots the snapshot with workspacecommands.ImageCheckScript first.
//     The check powers it off on any identity, credential, history, private code or package
//     change it finds (fail closed). The verifier then joins with a new host code and its own
//     host identity, installs Agents and the runtimes, as a warm pool machine does, signed in
//     to nothing; it is deleted after.
//  4. ready: the image is promoted to the policy's ready pointer. Each machine made from it
//     still makes its own identity, joins with new credentials, checks out the current commit
//     of its projects, signs in and runs its own smoke test.
//
// A failed or timed-out build is never used: its snapshot and machines are deleted. The two
// newest passing images are kept; older ones retire. After a passing build, the next refresh
// waits imageCooldown, unless the security floor rose. An image below the floor, or built with
// another set-up, is ineligible at once, and New Machine makes the machine from scratch.
//
// One object a person, provider and region, v1/machine-images/<person>/<provider>/<region>.json:
// the policy with its images and builds. One conditional write changes them together, so a
// promotion and the ready pointer cannot part (#9622 asked for a policy version; the object's
// version is it).

const (
	// store-bounds: kind=document; count=1 a person, provider and region; size=64KiB a record, 20 images and 20 builds, a build's record 90 days after it ended; age=until-deleted; applied=on write and every 30 s pass
	machineImagesPrefix = "v1/machine-images/"
	imagesRecordMost    = 64 << 10
	imagesMost          = 20
	imageBuildsMost     = 20
	imageKeysMost       = 20
	// imagesReadyKept is how many passing images a scope keeps: the newest and one fallback.
	imagesReadyKept = 2
	imageCooldown   = 24 * time.Hour
	imageBuildsKept = 90 * 24 * time.Hour
	// A builder that has not powered off by imageBuildGiveUp failed; a snapshot not listed by
	// imageSnapshotGiveUp failed; a verifier not ready by imageVerifyGiveUp failed.
	imageBuildGiveUp    = 45 * time.Minute
	imageSnapshotGiveUp = 60 * time.Minute
	imageVerifyGiveUp   = 45 * time.Minute
	// A snapshot that cannot be deleted is tried again with a backoff up to a day; after
	// imageCleanupAlarm it shows cleanupFailing.
	imageCleanupMostWait = 24 * time.Hour
	imageCleanupAlarm    = 24 * time.Hour
	// imageOrphanAge: a snapshot or builder named for no image of any record is deleted
	// once it is this old, so a build another pass just began is never taken for one.
	imageOrphanAge      = 2 * time.Hour
	imageInventoryEvery = 24 * time.Hour
	imagesEvery         = 30 * time.Second
	// imageSecurityRevision is the security floor: raise it when the base set-up must change
	// for security, and every older image is ineligible at once.
	imageSecurityRevision = 1
	imageArchitecture     = "x86_64"
	imageBaseOS           = "ubuntu-24-04-x64"
)

type storedImage struct {
	ID               string                 `json:"id"`
	Region           string                 `json:"region"`
	Architecture     string                 `json:"architecture"`
	OS               string                 `json:"os"`
	Fingerprint      string                 `json:"fingerprint"`
	SecurityRevision int                    `json:"securityRevision"`
	State            wire.MachineImageState `json:"state"`
	Generation       int                    `json:"generation"`
	CreatedAt        time.Time              `json:"createdAt"`
	VerifiedAt       *time.Time             `json:"verifiedAt,omitempty"`
	LastUsedAt       *time.Time             `json:"lastUsedAt,omitempty"`
	FailureCode      string                 `json:"failureCode,omitempty"`
	// ProviderImageID is the snapshot's ID in the person's account: never a credential, and
	// never taken from a client. "" once deleted.
	ProviderImageID string     `json:"providerImageId,omitempty"`
	SizeGB          float64    `json:"sizeGB,omitempty"`
	CleanupTries    int        `json:"cleanupTries,omitempty"`
	CleanupNext     *time.Time `json:"cleanupNext,omitempty"`
	CleanupSince    *time.Time `json:"cleanupSince,omitempty"`
}

type storedImageBuild struct {
	ID         string     `json:"id"`
	ImageID    string     `json:"imageId"`
	Generation int        `json:"generation"`
	Stage      string     `json:"stage"`
	StartedAt  time.Time  `json:"startedAt"`
	StageAt    time.Time  `json:"stageAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	ErrorCode  string     `json:"errorCode,omitempty"`
	Builder    string     `json:"builder,omitempty"`
	Verifier   string     `json:"verifier,omitempty"`
}

const (
	stageBuilder  = "builder"
	stageSnapshot = "snapshot"
	stageVerify   = "verify"
	stageDone     = "done"
	stageFail     = "failed"
)

func (b *storedImageBuild) active() bool {
	return b.Stage == stageBuilder || b.Stage == stageSnapshot || b.Stage == stageVerify
}

type storedImages struct {
	Owner                   string             `json:"owner"`
	Provider                string             `json:"provider"`
	Region                  string             `json:"region"`
	Version                 int                `json:"version"`
	DesiredFingerprint      string             `json:"desiredFingerprint"`
	MinimumSecurityRevision int                `json:"minimumSecurityRevision"`
	ReadyImageID            string             `json:"readyImageId,omitempty"`
	CooldownUntil           *time.Time         `json:"cooldownUntil,omitempty"`
	RefreshQueued           bool               `json:"refreshQueued,omitempty"`
	Generation              int                `json:"generation"`
	Images                  []storedImage      `json:"images"`
	Builds                  []storedImageBuild `json:"builds"`
	Keys                    []string           `json:"keys,omitempty"`
	InventoryAt             *time.Time         `json:"inventoryAt,omitempty"`
	UpdatedAt               time.Time          `json:"updatedAt"`
}

// imageFingerprint is what an image is built with, where: a new one makes older images
// ineligible.
func imageFingerprint(region string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{region, imageArchitecture, imageBaseOS,
		workspacecommands.ImageSetupDigest(), strconv.Itoa(imageSecurityRevision)}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func machineImagesKey(person, provider, region string) string {
	return machineImagesPrefix + url.PathEscape(person) + "/" + url.PathEscape(provider) + "/" + url.PathEscape(region) + ".json"
}

func imageID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func imageSnapshotName(id string) string { return workspacecommands.ImageNamePrefix + id }

func (st *storedImages) image(id string) *storedImage {
	for i := range st.Images {
		if st.Images[i].ID == id {
			return &st.Images[i]
		}
	}
	return nil
}

func (st *storedImages) activeBuild() *storedImageBuild {
	for i := range st.Builds {
		if st.Builds[i].active() {
			return &st.Builds[i]
		}
	}
	return nil
}

// eligible: ready, built with the set-up New Machine wants, at or above the floor, here.
func (st *storedImages) eligible(img *storedImage) bool {
	return img != nil && img.State == wire.MachineImageStateReady && img.ProviderImageID != "" &&
		img.Fingerprint == imageFingerprint(st.Region) && img.Region == st.Region &&
		img.Architecture == imageArchitecture && img.SecurityRevision >= st.MinimumSecurityRevision
}

// ready is the image New Machine uses: the one chosen when it is eligible, else the ready
// pointer when it is, else none.
func (st *storedImages) ready(chosen string) (*storedImage, string) {
	if chosen != "" {
		img := st.image(chosen)
		if img == nil || img.State != wire.MachineImageStateReady {
			return nil, "image_unavailable"
		}
		if !st.eligible(img) {
			return nil, "incompatible"
		}
		return img, ""
	}
	img := st.image(st.ReadyImageID)
	if img == nil {
		return nil, "no_image"
	}
	if !st.eligible(img) {
		return nil, "incompatible"
	}
	return img, ""
}

// imageBackend is what images need of the providers and the machine set-up.
type imageBackend interface {
	Image(provider string, args *providers.ImageArgs) (json.RawMessage, error)
	MakeVerifier(person, provider, name, region, providerImage string) (string, error)
	Delete(person, provider, workspace string) error
	Stage(provider, workspace string, madeAt, now time.Time) poolStage
	State(provider, workspace string) string
	Has(provider string) bool
	// May says the person may build and use the provider's tested images.
	May(person, provider string) bool
}

type machineImages struct {
	s       *Service
	backend imageBackend
	now     func() time.Time
	// passing keeps one pass at a time a scope, so two never make two builders.
	passing sync.Mutex
	// kicked, when set, takes the pass a refresh or retire asks for (a test runs it itself).
	kicked func(key string)
}

// kick runs a pass of the scope now, beside the call that changed it.
func (m *machineImages) kick(key string) {
	if m.kicked != nil {
		m.kicked(key)
		return
	}
	go m.pass(context.Background(), key)
}

func (m *machineImages) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *machineImages) read(ctx context.Context, key string) (*storedImages, string, error) {
	object, err := m.s.cfg.Store.Get(ctx, key)
	if err != nil || object == nil {
		return nil, "", err
	}
	var st storedImages
	if json.Unmarshal(object.Data, &st) != nil {
		return nil, object.ETag, nil //nolint:nilerr // an unreadable record reads as none; the next write replaces it
	}
	return &st, object.ETag, nil
}

func (m *machineImages) write(ctx context.Context, key string, st *storedImages, tag string) error {
	when := store.Absent
	if tag != "" {
		when = store.Matching(tag)
	}
	st.prune(m.clock())
	st.Version++
	st.UpdatedAt = m.clock()
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := records.Fits(ctx, m.s.cfg.Store, key, "The machine images", data, imagesRecordMost); err != nil {
		return err
	}
	_, err = m.s.cfg.Store.Put(ctx, key, data, when)
	return err
}

// prune keeps the bounds: builds that ended 90 days ago go, then the oldest ended builds and
// the oldest images with no snapshot left past the caps.
func (st *storedImages) prune(now time.Time) {
	kept := st.Builds[:0]
	for i := range st.Builds {
		if b := &st.Builds[i]; b.FinishedAt == nil || now.Sub(*b.FinishedAt) < imageBuildsKept {
			kept = append(kept, *b)
		}
	}
	st.Builds = kept
	sort.SliceStable(st.Builds, func(i, j int) bool { return st.Builds[i].StartedAt.After(st.Builds[j].StartedAt) })
	for len(st.Builds) > imageBuildsMost {
		cut := len(st.Builds) - 1
		for cut >= 0 && st.Builds[cut].active() {
			cut--
		}
		if cut < 0 {
			break
		}
		st.Builds = append(st.Builds[:cut], st.Builds[cut+1:]...)
	}
	sort.SliceStable(st.Images, func(i, j int) bool { return st.Images[i].CreatedAt.After(st.Images[j].CreatedAt) })
	for len(st.Images) > imagesMost {
		cut := len(st.Images) - 1
		for cut >= 0 && (st.Images[cut].ProviderImageID != "" || st.Images[cut].State == wire.MachineImageStateReady ||
			st.Images[cut].State == wire.MachineImageStateBuilding || st.Images[cut].State == wire.MachineImageStateVerifying) {
			cut--
		}
		if cut < 0 {
			break
		}
		st.Images = append(st.Images[:cut], st.Images[cut+1:]...)
	}
	if len(st.Keys) > imageKeysMost {
		st.Keys = st.Keys[len(st.Keys)-imageKeysMost:]
	}
}

// --- the person's calls ---

func (m *machineImages) allowed(person, provider, region string) error {
	if !m.backend.May(person, provider) {
		return fail(invalidParams, "Tested images are for a DigitalOcean provider you may use.")
	}
	if region == "" || len(region) > 64 || strings.ContainsAny(region, "/ ") {
		return fail(invalidParams, "Choose a region.")
	}
	return nil
}

func newStoredImages(person, provider, region string) *storedImages {
	return &storedImages{Owner: person, Provider: provider, Region: region,
		DesiredFingerprint: imageFingerprint(region), MinimumSecurityRevision: imageSecurityRevision,
		Images: []storedImage{}, Builds: []storedImageBuild{}}
}

func (m *machineImages) list(ctx context.Context, person string, request wire.MachineImagesList) (wire.MachineImages, error) {
	provider, region := string(request.Provider), request.Region
	if err := m.allowed(person, provider, region); err != nil {
		return wire.MachineImages{}, err
	}
	st, _, err := m.read(ctx, machineImagesKey(person, provider, region))
	if err != nil {
		return wire.MachineImages{}, fail(storeUnavailable, "The machine images could not be read: %v", err)
	}
	if st == nil {
		st = newStoredImages(person, provider, region)
	}
	return st.wire(m.clock()), nil
}

// change reads the scope, changes it and writes it, once more when another write came
// between. expected, when given, is the version the person saw.
func (m *machineImages) change(ctx context.Context, person, provider, region string, expected *int64,
	change func(*storedImages) error) (*storedImages, error) {
	key := machineImagesKey(person, provider, region)
	for try := 0; ; try++ {
		st, tag, err := m.read(ctx, key)
		if err != nil {
			return nil, fail(storeUnavailable, "The machine images could not be read: %v", err)
		}
		if st == nil {
			st = newStoredImages(person, provider, region)
		}
		if expected != nil && int64(st.Version) != *expected {
			return nil, fail(changedElsewhere, "The machine images changed. Look again, then try again.")
		}
		if err := change(st); err != nil {
			return nil, err
		}
		if err = m.write(ctx, key, st, tag); err == nil {
			return st, nil
		}
		if !isConflict(err) || try > 0 {
			return nil, err
		}
	}
}

func (m *machineImages) refresh(ctx context.Context, person string, request wire.MachineImagesRefresh) (wire.MachineImages, error) {
	provider, region := string(request.Provider), request.Region
	if err := m.allowed(person, provider, region); err != nil {
		return wire.MachineImages{}, err
	}
	key := deref(request.IdempotencyKey)
	st, err := m.change(ctx, person, provider, region, request.ExpectedVersion, func(st *storedImages) error {
		if key != "" {
			for _, k := range st.Keys {
				if k == key {
					return nil
				}
			}
			st.Keys = append(st.Keys, key)
		}
		st.DesiredFingerprint, st.MinimumSecurityRevision = imageFingerprint(region), imageSecurityRevision
		// A build that runs is the answer; one with another set-up queues one successor.
		if b := st.activeBuild(); b != nil {
			if img := st.image(b.ImageID); img != nil && img.Fingerprint != st.DesiredFingerprint {
				st.RefreshQueued = true
			}
			return nil
		}
		st.RefreshQueued = true
		return nil
	})
	if err != nil {
		return wire.MachineImages{}, err
	}
	m.kick(machineImagesKey(person, provider, region))
	return st.wire(m.clock()), nil
}

func (m *machineImages) retire(ctx context.Context, person string, request wire.MachineImageRetire) (wire.MachineImages, error) {
	provider, region := string(request.Provider), request.Region
	if err := m.allowed(person, provider, region); err != nil {
		return wire.MachineImages{}, err
	}
	st, err := m.change(ctx, person, provider, region, request.ExpectedVersion, func(st *storedImages) error {
		img := st.image(request.ID)
		if img == nil {
			return fail(invalidParams, "There is no such image.")
		}
		if img.State == wire.MachineImageStateBuilding || img.State == wire.MachineImageStateVerifying {
			return fail(invalidParams, "The image is still being built. Wait for it to finish.")
		}
		st.retireImage(img, "", m.clock())
		return nil
	})
	if err != nil {
		return wire.MachineImages{}, err
	}
	m.kick(machineImagesKey(person, provider, region))
	return st.wire(m.clock()), nil
}

// retireImage stops an image's use and queues its snapshot's deletion; the ready pointer moves
// to the newest other eligible image, or to none.
func (st *storedImages) retireImage(img *storedImage, code string, now time.Time) {
	if img.State != wire.MachineImageStateFailed {
		img.State = wire.MachineImageStateRetiring
	}
	if code != "" && img.FailureCode == "" {
		img.FailureCode = code
	}
	if img.ProviderImageID != "" && img.CleanupNext == nil {
		img.CleanupNext = &now
	}
	if st.ReadyImageID == img.ID {
		st.ReadyImageID = ""
		for i := range st.Images {
			if st.eligible(&st.Images[i]) {
				st.ReadyImageID = st.Images[i].ID
				break
			}
		}
	}
}

// --- New Machine's use ---

// testedImage is the image a create uses (#9622: read the ready pointer once, check it and
// pin its ID for the request), or why there is none. It checks that the provider still has
// the snapshot, so a vanished image falls back before the provider is asked to make anything.
func (m *machineImages) testedImage(person, provider, region, chosen string) (string, string, string) {
	if !m.backend.May(person, provider) {
		return "", "", "not_supported"
	}
	ctx := context.Background()
	key := machineImagesKey(person, provider, region)
	st, _, err := m.read(ctx, key)
	if err != nil || st == nil {
		return "", "", "no_image"
	}
	st.MinimumSecurityRevision = max(st.MinimumSecurityRevision, imageSecurityRevision)
	img, reason := st.ready(chosen)
	if img == nil {
		return "", "", reason
	}
	if !m.snapshotListed(provider, img.ProviderImageID) {
		_, _ = m.change(ctx, person, provider, region, nil, func(st *storedImages) error {
			if gone := st.image(img.ID); gone != nil {
				gone.ProviderImageID = ""
				st.retireImage(gone, "image_unavailable", m.clock())
			}
			return nil
		})
		return "", "", "image_unavailable"
	}
	now := m.clock()
	_, _ = m.change(ctx, person, provider, region, nil, func(st *storedImages) error {
		if used := st.image(img.ID); used != nil {
			used.LastUsedAt = &now
		}
		return nil
	})
	return img.ProviderImageID, img.ID, ""
}

func (m *machineImages) snapshotListed(provider, providerImage string) bool {
	inventory, err := m.inventory(provider)
	if err != nil {
		// Unknown is not gone: the create itself says when the provider has no such image.
		return true
	}
	for _, i := range inventory.Images {
		if i.ID == providerImage {
			return true
		}
	}
	return false
}

// --- the passes ---

type imageInventory struct {
	Images []struct {
		ID        string  `json:"id"`
		Name      string  `json:"name"`
		CreatedAt string  `json:"createdAt"`
		SizeGB    float64 `json:"sizeGB"`
	} `json:"images"`
	Builders []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"builders"`
}

func (m *machineImages) inventory(provider string) (imageInventory, error) {
	var out imageInventory
	raw, err := m.backend.Image(provider, &providers.ImageArgs{Action: "inventory"})
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil {
		return out, errors.New("the provider's image inventory can't be read")
	}
	return out, nil
}

// every runs a pass over every scope each imagesEvery, until the service stops.
func (m *machineImages) every(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.s.stop:
			return
		case <-t.C:
			if m.s.phase.now() == phaseServing {
				m.passAll(context.Background())
			}
		}
	}
}

func (m *machineImages) passAll(ctx context.Context) {
	keys, err := m.s.cfg.Store.List(ctx, machineImagesPrefix)
	if err != nil {
		m.s.log("machine images: " + err.Error())
		return
	}
	for _, k := range keys {
		m.pass(ctx, k.Key)
	}
}

// pass moves one scope on: its build's next step, the clean-up that is due, a queued refresh,
// and once a day the provider's inventory. Provider calls happen outside the write; the write
// is conditional, so a pass that lost a race does nothing and the next one starts again.
func (m *machineImages) pass(ctx context.Context, key string) {
	m.passing.Lock()
	defer m.passing.Unlock()
	st, tag, err := m.read(ctx, key)
	if err != nil || st == nil {
		return
	}
	if !m.backend.Has(st.Provider) {
		// The provider was removed: its images can't be used, and nothing here may reach the
		// account to delete them.
		_ = m.s.cfg.Store.Delete(ctx, key)
		return
	}
	now := m.clock()
	before, _ := json.Marshal(st)
	if b := st.activeBuild(); b != nil {
		m.step(st, b, now)
	}
	m.cleanUp(st, now)
	if st.activeBuild() == nil && st.RefreshQueued && m.mayBuild(st, now) {
		m.begin(st, now)
	}
	if st.InventoryAt == nil || now.Sub(*st.InventoryAt) >= imageInventoryEvery {
		if m.reconcileInventory(ctx, st, now) {
			st.InventoryAt = &now
		}
	}
	after, _ := json.Marshal(st)
	if bytes.Equal(before, after) {
		return
	}
	if err := m.write(ctx, key, st, tag); err != nil && !isConflict(err) {
		m.s.log(fmt.Sprintf("machine images %s/%s: %v", st.Provider, st.Region, err))
	}
}

// mayBuild: no passing image of the wanted set-up in its cooldown, or the floor rose.
func (m *machineImages) mayBuild(st *storedImages, now time.Time) bool {
	if st.CooldownUntil == nil || !now.Before(*st.CooldownUntil) {
		return true
	}
	return !st.eligible(st.image(st.ReadyImageID))
}

// begin starts a build: the image and build records, then the builder.
func (m *machineImages) begin(st *storedImages, now time.Time) {
	st.RefreshQueued = false
	st.Generation++
	st.DesiredFingerprint = imageFingerprint(st.Region)
	img := storedImage{ID: imageID(), Region: st.Region, Architecture: imageArchitecture, OS: imageBaseOS,
		Fingerprint: st.DesiredFingerprint, SecurityRevision: imageSecurityRevision,
		State: wire.MachineImageStateBuilding, Generation: st.Generation, CreatedAt: now}
	build := storedImageBuild{ID: imageID(), ImageID: img.ID, Generation: st.Generation, Stage: stageBuilder,
		StartedAt: now, StageAt: now}
	raw, err := m.backend.Image(st.Provider, &providers.ImageArgs{Action: "build", Name: imageSnapshotName(img.ID),
		Region: st.Region, Base: imageBaseOS, Fingerprint: img.Fingerprint})
	var made struct {
		ID string `json:"id"`
	}
	if err == nil && (json.Unmarshal(raw, &made) != nil || made.ID == "") {
		err = errors.New("no builder ID")
	}
	st.Images = append([]storedImage{img}, st.Images...)
	st.Builds = append([]storedImageBuild{build}, st.Builds...)
	if err != nil {
		m.s.log(fmt.Sprintf("machine images %s/%s: build: %v", st.Provider, st.Region, err))
		m.failBuild(st, &st.Builds[0], "builder_failed", now)
		return
	}
	st.Builds[0].Builder = made.ID
}

// step moves the build that runs on by one stage, or fails it.
func (m *machineImages) step(st *storedImages, b *storedImageBuild, now time.Time) {
	img := st.image(b.ImageID)
	if img == nil {
		m.failBuild(st, b, "builder_failed", now)
		return
	}
	switch b.Stage {
	case stageBuilder:
		m.stepBuilder(st, b, img, now)
	case stageSnapshot:
		m.stepSnapshot(st, b, img, now)
	case stageVerify:
		m.stepVerify(st, b, img, now)
	}
}

// stepBuilder snapshots the builder once it has powered itself off.
func (m *machineImages) stepBuilder(st *storedImages, b *storedImageBuild, img *storedImage, now time.Time) {
	raw, err := m.backend.Image(st.Provider, &providers.ImageArgs{Action: "status", ID: b.Builder})
	var state struct {
		Exists bool   `json:"exists"`
		State  string `json:"state"`
	}
	switch {
	case err != nil:
		// The provider out of reach is no failure yet.
	case json.Unmarshal(raw, &state) != nil || !state.Exists:
		m.failBuild(st, b, "builder_failed", now)
		return
	case state.State == "off":
		if _, err := m.backend.Image(st.Provider, &providers.ImageArgs{Action: "snapshot", ID: b.Builder,
			Name: imageSnapshotName(img.ID)}); err != nil {
			m.s.log(fmt.Sprintf("machine images %s/%s: snapshot: %v", st.Provider, st.Region, err))
			m.failBuild(st, b, "snapshot_failed", now)
			return
		}
		b.Stage, b.StageAt = stageSnapshot, now
		return
	}
	if now.Sub(b.StageAt) > imageBuildGiveUp {
		m.failBuild(st, b, "build_timeout", now)
	}
}

// stepSnapshot waits for the snapshot to be listed, deletes the builder and boots the verifier.
func (m *machineImages) stepSnapshot(st *storedImages, b *storedImageBuild, img *storedImage, now time.Time) {
	if inventory, err := m.inventory(st.Provider); err == nil {
		for _, i := range inventory.Images {
			if i.Name != imageSnapshotName(img.ID) {
				continue
			}
			img.ProviderImageID, img.SizeGB = i.ID, i.SizeGB
			m.deleteBuilder(st.Provider, b)
			workspace, err := m.backend.MakeVerifier(st.Owner, st.Provider, "image-check-"+img.ID[:8], st.Region, i.ID)
			if err != nil {
				m.s.log(fmt.Sprintf("machine images %s/%s: verifier: %v", st.Provider, st.Region, err))
				m.failBuild(st, b, "verify_failed", now)
				return
			}
			b.Verifier, b.Stage, b.StageAt = workspace, stageVerify, now
			img.State = wire.MachineImageStateVerifying
			return
		}
	}
	if now.Sub(b.StageAt) > imageSnapshotGiveUp {
		m.failBuild(st, b, "snapshot_timeout", now)
	}
}

// stepVerify promotes the candidate once its verifier has set itself up. The check powers the
// verifier off when it finds anything (fail closed).
func (m *machineImages) stepVerify(st *storedImages, b *storedImageBuild, img *storedImage, now time.Time) {
	if state := m.backend.State(st.Provider, b.Verifier); state == "stopped" || state == "stopping" {
		m.failBuild(st, b, "check_failed", now)
		return
	}
	switch m.backend.Stage(st.Provider, b.Verifier, b.StageAt, now) {
	case stageReady:
		m.promote(st, b, img, now)
	case stageFailed:
		m.failBuild(st, b, "verify_failed", now)
	case stageSettingUp:
		if now.Sub(b.StageAt) > imageVerifyGiveUp {
			m.failBuild(st, b, "verify_timeout", now)
		}
	}
}

func (m *machineImages) deleteBuilder(provider string, b *storedImageBuild) {
	if b.Builder == "" {
		return
	}
	if _, err := m.backend.Image(provider, &providers.ImageArgs{Action: "delete_builder", ID: b.Builder}); err != nil {
		// The daily inventory finds it again by its tag.
		m.s.log(fmt.Sprintf("machine images %s: builder %s stays until the next inventory: %v", provider, b.Builder, err))
		return
	}
	b.Builder = ""
}

func (m *machineImages) deleteVerifier(st *storedImages, b *storedImageBuild) {
	if b.Verifier == "" {
		return
	}
	if err := m.backend.Delete(st.Owner, st.Provider, b.Verifier); err != nil {
		m.s.log(fmt.Sprintf("machine images %s: verifier %s: %v", st.Provider, b.Verifier, err))
		return
	}
	b.Verifier = ""
}

// promote: the candidate passed. It becomes the ready pointer, the cooldown starts, and passing
// images past imagesReadyKept retire.
func (m *machineImages) promote(st *storedImages, b *storedImageBuild, img *storedImage, now time.Time) {
	m.deleteVerifier(st, b)
	b.Stage, b.FinishedAt = stageDone, &now
	img.State, img.VerifiedAt = wire.MachineImageStateReady, &now
	cooldown := now.Add(imageCooldown)
	st.ReadyImageID, st.CooldownUntil = img.ID, &cooldown
	ready := 0
	for i := range st.Images {
		other := &st.Images[i]
		if other.State != wire.MachineImageStateReady {
			continue
		}
		if ready++; ready > imagesReadyKept || other.Generation < img.Generation && !st.eligible(other) {
			st.retireImage(other, "superseded", now)
		}
	}
}

// failBuild: the candidate is never used. Its machines are deleted and its snapshot queued for
// deletion.
func (m *machineImages) failBuild(st *storedImages, b *storedImageBuild, code string, now time.Time) {
	m.deleteBuilder(st.Provider, b)
	m.deleteVerifier(st, b)
	b.Stage, b.ErrorCode, b.FinishedAt = stageFail, code, &now
	if img := st.image(b.ImageID); img != nil {
		img.State, img.FailureCode = wire.MachineImageStateFailed, code
		if img.ProviderImageID != "" {
			img.CleanupNext = &now
		}
	}
}

// cleanUp deletes the snapshots of failed and retired images, with a backoff.
func (m *machineImages) cleanUp(st *storedImages, now time.Time) {
	for i := range st.Images {
		img := &st.Images[i]
		if img.ProviderImageID == "" || img.CleanupNext == nil || now.Before(*img.CleanupNext) ||
			(img.State != wire.MachineImageStateFailed && img.State != wire.MachineImageStateRetiring) {
			continue
		}
		if _, err := m.backend.Image(st.Provider, &providers.ImageArgs{Action: "delete_image", ID: img.ProviderImageID}); err == nil {
			img.ProviderImageID, img.CleanupNext, img.CleanupSince, img.CleanupTries = "", nil, nil, 0
			continue
		}
		img.CleanupTries++
		if img.CleanupSince == nil {
			img.CleanupSince = &now
		}
		wait := min(time.Minute<<min(img.CleanupTries, 11), imageCleanupMostWait)
		next := now.Add(wait)
		img.CleanupNext = &next
	}
}

// reconcileInventory deletes snapshots and builders that this account has under the image
// names but no record of any scope knows: what a crash left behind.
func (m *machineImages) reconcileInventory(ctx context.Context, st *storedImages, now time.Time) bool {
	inventory, err := m.inventory(st.Provider)
	if err != nil {
		return false
	}
	known, building := map[string]bool{}, map[string]bool{}
	keys, err := m.s.cfg.Store.List(ctx, machineImagesPrefix)
	if err != nil {
		return false
	}
	for _, k := range keys {
		other := st
		if k.Key != machineImagesKey(st.Owner, st.Provider, st.Region) {
			if other, _, err = m.read(ctx, k.Key); err != nil {
				return false
			}
		}
		if other == nil || other.Provider != st.Provider {
			continue
		}
		for i := range other.Images {
			known[imageSnapshotName(other.Images[i].ID)] = true
		}
		if b := other.activeBuild(); b != nil && b.Builder != "" {
			building[b.Builder] = true
		}
	}
	for _, i := range inventory.Images {
		created, err := time.Parse(time.RFC3339, i.CreatedAt)
		if known[i.Name] || err != nil || now.Sub(created) < imageOrphanAge {
			continue
		}
		if _, err := m.backend.Image(st.Provider, &providers.ImageArgs{Action: "delete_image", ID: i.ID}); err == nil {
			m.s.log(fmt.Sprintf("machine images %s: deleted %s, which no record knows", st.Provider, i.Name))
		}
	}
	for _, b := range inventory.Builders {
		// A builder that no build runs on: of a build that ended, or of no record.
		if !building[b.ID] {
			_, _ = m.backend.Image(st.Provider, &providers.ImageArgs{Action: "delete_builder", ID: b.ID})
		}
	}
	return true
}

// --- the wire ---

func (st *storedImages) wire(now time.Time) wire.MachineImages {
	out := wire.MachineImages{Images: []wire.MachineImage{}, Builds: []wire.MachineImageBuild{},
		UpdatedAt: optionalDate(st.UpdatedAt)}
	for i := range st.Images {
		img := &st.Images[i]
		w := wire.MachineImage{ID: img.ID, Provider: wire.ProviderID(st.Provider), Region: img.Region,
			Architecture: optional(img.Architecture), Os: optional(img.OS), SetupFingerprint: optional(img.Fingerprint),
			SecurityRevision: new(int64(img.SecurityRevision)), State: img.State, Generation: int64(img.Generation),
			CreatedAt: wire.DateOf(img.CreatedAt), Eligible: st.eligible(img), FailureCode: optional(img.FailureCode)}
		if img.VerifiedAt != nil {
			w.VerifiedAt = new(wire.DateOf(*img.VerifiedAt))
		}
		if img.LastUsedAt != nil {
			w.LastUsedAt = new(wire.DateOf(*img.LastUsedAt))
		}
		if img.SizeGB > 0 {
			w.SizeGB = new(img.SizeGB)
		}
		if img.CleanupSince != nil && now.Sub(*img.CleanupSince) > imageCleanupAlarm {
			w.CleanupFailing = new(true)
		}
		out.Images = append(out.Images, w)
	}
	for i := range st.Builds {
		b := &st.Builds[i]
		w := wire.MachineImageBuild{ID: b.ID, ImageId: b.ImageID, Generation: int64(b.Generation),
			Stage: b.Stage, StartedAt: wire.DateOf(b.StartedAt), ErrorCode: optional(b.ErrorCode)}
		if b.FinishedAt != nil {
			w.FinishedAt = new(wire.DateOf(*b.FinishedAt))
		}
		out.Builds = append(out.Builds, w)
	}
	out.Policy = wire.MachineImagePolicy{Version: int64(st.Version), DesiredFingerprint: imageFingerprint(st.Region),
		MinimumSecurityRevision: int64(max(st.MinimumSecurityRevision, imageSecurityRevision)),
		ReadyImageId:            optional(st.ReadyImageID), RefreshQueued: optionalTrue(st.RefreshQueued)}
	if st.CooldownUntil != nil {
		out.Policy.CooldownUntil = new(wire.DateOf(*st.CooldownUntil))
	}
	return out
}

func optionalDate(t time.Time) *wire.Date {
	if t.IsZero() {
		return nil
	}
	return new(wire.DateOf(t))
}

func optionalTrue(b bool) *bool {
	if !b {
		return nil
	}
	return &b
}

// --- the ties to the rest of the control plane ---

type imagesBackend struct{ s *Service }

func (b imagesBackend) Image(provider string, args *providers.ImageArgs) (json.RawMessage, error) {
	return b.s.providers.Image(provider, args)
}

func (b imagesBackend) MakeVerifier(person, provider, name, region, providerImage string) (string, error) {
	return b.s.providers.ImageVerifierMake(person, provider, name, region, providerImage)
}

func (b imagesBackend) Delete(person, provider, workspace string) error {
	return b.s.providers.PoolDelete(person, provider, workspace)
}

// Stage is a warm pool machine's: create to projects done, with no sign-in and no smoke, as a
// verifier holds nothing of the person's.
func (b imagesBackend) Stage(provider, workspace string, madeAt, now time.Time) poolStage {
	return poolsBackend(b).Stage(provider, workspace, madeAt, now)
}

func (b imagesBackend) State(provider, workspace string) string {
	return b.s.providers.ListedState(provider, workspace)
}

func (b imagesBackend) Has(provider string) bool { return b.s.providers.HasProvider(provider) }

func (b imagesBackend) May(person, provider string) bool {
	return b.s.providers.MayMakeImages(person, provider)
}

// startImages starts the image passes, on a control plane that has providers.
func (s *Service) startImages() {
	if s.providers == nil {
		return
	}
	s.images = &machineImages{s: s, backend: imagesBackend{s}}
	go s.images.every(imagesEvery)
}

// imagesMethod is machineImages/list, machineImages/refresh and machineImages/retire.
func (m *Methods) imagesMethod(ctx context.Context, method string, params json.RawMessage, from Caller) (any, error) {
	if m.s.images == nil {
		return nil, m.s.providersOff()
	}
	switch method {
	case wire.CallMachineImagesList.Name:
		request, err := require[wire.MachineImagesList](params, "MachineImagesList")
		if err != nil {
			return nil, err
		}
		return m.s.images.list(ctx, from.Person, request)
	case wire.CallMachineImagesRefresh.Name:
		request, err := require[wire.MachineImagesRefresh](params, "MachineImagesRefresh")
		if err != nil {
			return nil, err
		}
		return m.s.images.refresh(ctx, from.Person, request)
	default:
		request, err := require[wire.MachineImageRetire](params, "MachineImageRetire")
		if err != nil {
			return nil, err
		}
		return m.s.images.retire(ctx, from.Person, request)
	}
}
