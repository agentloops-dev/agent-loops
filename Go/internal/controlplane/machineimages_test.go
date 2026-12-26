package controlplane

// Tested machine images (#9619): the lifecycle against a fake provider and set-up. No real
// account is reached; the lane's real-account walk is in the PR.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

type fakeImages struct {
	calls     []string
	builders  map[string]string // id: state
	snapshots map[string]string // provider image id: name
	verifiers map[string]poolStage
	stopped   map[string]bool
	deleted   []string
	refuse    map[string]error // action: error
	next      int
	created   map[string]time.Time
	may       bool
	now       *time.Time
}

func newFakeImages(now *time.Time) *fakeImages {
	return &fakeImages{builders: map[string]string{}, snapshots: map[string]string{}, verifiers: map[string]poolStage{},
		stopped: map[string]bool{}, refuse: map[string]error{}, created: map[string]time.Time{}, may: true, now: now}
}

func (f *fakeImages) Image(_ string, a *providers.ImageArgs) (json.RawMessage, error) {
	f.calls = append(f.calls, a.Action)
	if err := f.refuse[a.Action]; err != nil {
		return nil, err
	}
	answer := func(v any) (json.RawMessage, error) { return json.Marshal(v) }
	switch a.Action {
	case "build":
		f.next++
		id := strconv.Itoa(100 + f.next)
		f.builders[id] = "new"
		return answer(map[string]any{"id": id})
	case "status":
		state, ok := f.builders[a.ID]
		return answer(map[string]any{"exists": ok, "state": state})
	case "snapshot":
		if f.builders[a.ID] != "off" {
			return nil, errors.New("not off")
		}
		f.next++
		id := strconv.Itoa(9000 + f.next)
		f.snapshots[id] = a.Name
		f.created[id] = *f.now
		return answer(map[string]any{"action": "1"})
	case "inventory":
		images, builders := []any{}, []any{}
		for id, name := range f.snapshots {
			images = append(images, map[string]any{"id": id, "name": name, "sizeGB": 2.5,
				"createdAt": f.created[id].Format(time.RFC3339)})
		}
		for id, state := range f.builders {
			builders = append(builders, map[string]any{"id": id, "name": "b", "state": state})
		}
		return answer(map[string]any{"images": images, "builders": builders})
	case "delete_image":
		delete(f.snapshots, a.ID)
		f.deleted = append(f.deleted, "image "+a.ID)
		return answer(map[string]any{"deleted": true})
	case "delete_builder":
		delete(f.builders, a.ID)
		f.deleted = append(f.deleted, "builder "+a.ID)
		return answer(map[string]any{"deleted": true})
	}
	return nil, errors.New("no action " + a.Action)
}

func (f *fakeImages) count(action string) int {
	n := 0
	for _, c := range f.calls {
		if c == action {
			n++
		}
	}
	return n
}

func (f *fakeImages) MakeVerifier(_, _, name, region, image string) (string, error) {
	if _, ok := f.snapshots[image]; !ok || region != "nyc3" || !strings.HasPrefix(name, "image-check-") {
		return "", errors.New("bad verifier")
	}
	id := "v-" + image
	f.verifiers[id] = stageSettingUp
	return id, nil
}

func (f *fakeImages) Delete(_, _, workspace string) error {
	delete(f.verifiers, workspace)
	f.deleted = append(f.deleted, "verifier "+workspace)
	return nil
}

func (f *fakeImages) Stage(_, workspace string, _, _ time.Time) poolStage {
	return f.verifiers[workspace]
}

func (f *fakeImages) State(_, workspace string) string {
	if f.stopped[workspace] {
		return "stopped"
	}
	return "running"
}

func (f *fakeImages) Has(string) bool         { return true }
func (f *fakeImages) May(string, string) bool { return f.may }

func newImagesForTest() (*machineImages, *fakeImages, *time.Time) {
	now := poolNow
	f := newFakeImages(&now)
	s := &Service{cfg: Config{Store: store.NewMemory(), Log: func(string) {}}, stop: make(chan struct{})}
	m := &machineImages{s: s, backend: f, now: func() time.Time { return now }, kicked: func(string) {}}
	return m, f, &now
}

const imagesKey = "v1/machine-images/alex/do/nyc3.json"

func refreshImages(t *testing.T, m *machineImages) wire.MachineImages {
	t.Helper()
	got, err := m.refresh(context.Background(), "alex", wire.MachineImagesRefresh{Provider: "do", Region: "nyc3"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func listImages(t *testing.T, m *machineImages) wire.MachineImages {
	t.Helper()
	got, err := m.list(context.Background(), "alex", wire.MachineImagesList{Provider: "do", Region: "nyc3"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// buildToReady takes a refresh through builder, snapshot and verify to a ready image.
func buildToReady(t *testing.T, m *machineImages, f *fakeImages, now *time.Time) string {
	t.Helper()
	m.pass(context.Background(), imagesKey) // begins: the builder
	var builder string
	for id, state := range f.builders {
		if state == "new" {
			builder = id
		}
	}
	if builder == "" {
		t.Fatalf("no builder was made: %v", f.calls)
	}
	m.pass(context.Background(), imagesKey)
	if got := listImages(t, m); got.Builds[0].Stage != stageBuilder {
		t.Fatalf("a builder still on stays in the builder stage: %+v", got.Builds[0])
	}
	f.builders[builder] = "off"
	*now = now.Add(time.Minute)
	m.pass(context.Background(), imagesKey) // snapshot
	m.pass(context.Background(), imagesKey) // listed: verifier
	if _, still := f.builders[builder]; still {
		t.Fatal("the builder was kept after its snapshot was listed")
	}
	list := listImages(t, m)
	if list.Images[0].State != wire.MachineImageStateVerifying || list.Images[0].Eligible {
		t.Fatalf("a candidate in verification is not used: %+v", list.Images[0])
	}
	var verifier string
	for id := range f.verifiers {
		verifier = id
	}
	f.verifiers[verifier] = stageReady
	m.pass(context.Background(), imagesKey)
	if _, still := f.verifiers[verifier]; still {
		t.Fatal("the verifier was kept after it passed")
	}
	list = listImages(t, m)
	if list.Images[0].State != wire.MachineImageStateReady || !list.Images[0].Eligible ||
		deref(list.Policy.ReadyImageId) != list.Images[0].ID || list.Policy.CooldownUntil == nil {
		t.Fatalf("a passing candidate becomes the ready image with a cooldown: %+v %+v", list.Images[0], list.Policy)
	}
	return list.Images[0].ID
}

// #9622: build, snapshot, verify on a separate machine, then publish; New Machine uses it.
func TestImageBuildVerifiesBeforeItPublishes(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	id := buildToReady(t, m, f, now)
	image, catalog, reason := m.testedImage("alex", "do", "nyc3", "")
	if reason != "" || catalog != id || image == "" {
		t.Fatalf("New Machine uses the ready image: %q %q %q", image, catalog, reason)
	}
	if got := listImages(t, m); got.Images[0].LastUsedAt == nil {
		t.Fatal("a use is kept")
	}
	if _, _, reason := m.testedImage("alex", "do", "sfo3", ""); reason != "no_image" {
		t.Fatalf("another region has none: %q", reason)
	}
}

// Concurrent and repeated refreshes return the build that runs; the cooldown queues one more.
func TestImageRefreshIsOneBuildAndRespectsCooldown(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	key := "k1"
	for range 3 {
		if _, err := m.refresh(context.Background(), "alex", wire.MachineImagesRefresh{Provider: "do", Region: "nyc3",
			IdempotencyKey: &key}); err != nil {
			t.Fatal(err)
		}
	}
	m.pass(context.Background(), imagesKey)
	refreshImages(t, m)
	m.pass(context.Background(), imagesKey)
	if builds := f.count("build"); builds != 1 {
		t.Fatalf("one build at a time: %v", f.calls)
	}
	f.calls = nil
	for id := range f.builders {
		f.builders[id] = "off"
	}
	m.pass(context.Background(), imagesKey)
	m.pass(context.Background(), imagesKey)
	for id := range f.verifiers {
		f.verifiers[id] = stageReady
	}
	m.pass(context.Background(), imagesKey)
	refreshImages(t, m)
	m.pass(context.Background(), imagesKey)
	if f.count("build") != 0 {
		t.Fatalf("a refresh in the cooldown builds nothing yet: %v", f.calls)
	}
	if got := listImages(t, m); got.Policy.RefreshQueued == nil {
		t.Fatal("it is queued")
	}
	*now = now.Add(imageCooldown + time.Minute)
	m.pass(context.Background(), imagesKey)
	if f.count("build") != 1 {
		t.Fatalf("after the cooldown the queued build starts: %v", f.calls)
	}
}

// The check powers the verifier off: the candidate fails closed, its snapshot and machines go,
// and the previous passing image stays in use.
func TestImageCheckFailureNeverPublishes(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	first := buildToReady(t, m, f, now)
	*now = now.Add(imageCooldown + time.Minute)
	refreshImages(t, m)
	m.pass(context.Background(), imagesKey)
	for id := range f.builders {
		f.builders[id] = "off"
	}
	m.pass(context.Background(), imagesKey)
	m.pass(context.Background(), imagesKey)
	for id := range f.verifiers {
		f.stopped[id] = true
	}
	m.pass(context.Background(), imagesKey)
	list := listImages(t, m)
	if list.Images[0].State != wire.MachineImageStateFailed || deref(list.Images[0].FailureCode) != "check_failed" ||
		list.Builds[0].Stage != stageFail {
		t.Fatalf("the candidate failed: %+v %+v", list.Images[0], list.Builds[0])
	}
	if deref(list.Policy.ReadyImageId) != first {
		t.Fatal("the previous image stays ready")
	}
	if len(f.verifiers) != 0 || len(f.snapshots) != 1 {
		t.Fatalf("the verifier and the failed snapshot are deleted: %v %v", f.verifiers, f.snapshots)
	}
	if _, catalog, _ := m.testedImage("alex", "do", "nyc3", ""); catalog != first {
		t.Fatal("New Machine keeps the passing image")
	}
}

// A builder that never powers off times out; nothing is snapshotted and it is deleted.
func TestImageBuildTimesOut(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	m.pass(context.Background(), imagesKey)
	*now = now.Add(imageBuildGiveUp + time.Minute)
	m.pass(context.Background(), imagesKey)
	list := listImages(t, m)
	if list.Builds[0].Stage != stageFail || deref(list.Builds[0].ErrorCode) != "build_timeout" || len(f.builders) != 0 ||
		f.count("snapshot") != 0 {
		t.Fatalf("timed out: %+v %v %v", list.Builds[0], f.builders, f.calls)
	}
}

// Two passing images are kept; the third retires the oldest and deletes its snapshot.
func TestImageRetentionKeepsTwo(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	ids := make([]string, 0, 3)
	for range 3 {
		refreshImages(t, m)
		ids = append(ids, buildToReady(t, m, f, now))
		*now = now.Add(imageCooldown + time.Minute)
	}
	m.pass(context.Background(), imagesKey)
	ready := 0
	for _, img := range listImages(t, m).Images {
		if img.State == wire.MachineImageStateReady {
			ready++
		}
		if img.ID == ids[0] && img.State != wire.MachineImageStateRetiring {
			t.Fatalf("the oldest retires: %+v", img)
		}
	}
	if ready != 2 || len(f.snapshots) != 2 {
		t.Fatalf("two passing images are kept: %d, %v", ready, f.snapshots)
	}
}

// An image the provider no longer has: tested says so, and the image retires.
func TestTestedImageThatVanishedFallsBack(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	id := buildToReady(t, m, f, now)
	for image := range f.snapshots {
		delete(f.snapshots, image)
	}
	if _, _, reason := m.testedImage("alex", "do", "nyc3", id); reason != "image_unavailable" {
		t.Fatalf("a vanished image is unavailable: %q", reason)
	}
	list := listImages(t, m)
	if list.Images[0].State != wire.MachineImageStateRetiring || list.Policy.ReadyImageId != nil {
		t.Fatalf("it retires: %+v %+v", list.Images[0], list.Policy)
	}
}

// An image of another set-up or below the security floor is ineligible at once.
func TestImageOfOtherSetupIsIneligible(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	buildToReady(t, m, f, now)
	st, tag, err := m.read(context.Background(), imagesKey)
	if err != nil {
		t.Fatal(err)
	}
	st.Images[0].Fingerprint = strings.Repeat("0", 64)
	if err := m.write(context.Background(), imagesKey, st, tag); err != nil {
		t.Fatal(err)
	}
	if _, _, reason := m.testedImage("alex", "do", "nyc3", ""); reason != "incompatible" {
		t.Fatalf("another set-up is incompatible: %q", reason)
	}
	st, tag, _ = m.read(context.Background(), imagesKey)
	st.Images[0].Fingerprint, st.Images[0].SecurityRevision = imageFingerprint("nyc3"), imageSecurityRevision-1
	if err := m.write(context.Background(), imagesKey, st, tag); err != nil {
		t.Fatal(err)
	}
	if _, _, reason := m.testedImage("alex", "do", "nyc3", ""); reason != "incompatible" {
		t.Fatalf("below the floor is incompatible: %q", reason)
	}
	if !m.mayBuild(st, *now) {
		t.Fatal("an ineligible ready image skips the cooldown")
	}
}

// A snapshot or builder that no record knows is deleted by the daily inventory, once old.
func TestImageInventoryDeletesOrphans(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	id := buildToReady(t, m, f, now)
	f.snapshots["777"] = "agentloops-image-0000000000000000"
	f.created["777"] = now.Add(-3 * time.Hour)
	f.snapshots["778"] = "agentloops-image-1111111111111111"
	f.builders["555"] = "off"
	*now = now.Add(imageInventoryEvery + time.Minute)
	f.created["778"] = *now
	m.pass(context.Background(), imagesKey)
	if _, ok := f.snapshots["777"]; ok {
		t.Fatal("an old orphan snapshot is deleted")
	}
	if _, ok := f.snapshots["778"]; !ok {
		t.Fatal("a new one may be another pass's: it stays")
	}
	if _, ok := f.builders["555"]; ok {
		t.Fatal("a builder no build runs on is deleted")
	}
	if _, catalog, _ := m.testedImage("alex", "do", "nyc3", ""); catalog != id {
		t.Fatal("the known image stays")
	}
}

// A snapshot that cannot be deleted is tried again with a backoff, and shows after a day.
func TestImageCleanupRetries(t *testing.T) {
	t.Parallel()
	m, f, now := newImagesForTest()
	refreshImages(t, m)
	id := buildToReady(t, m, f, now)
	f.refuse["delete_image"] = errors.New("refused")
	if _, err := m.change(context.Background(), "alex", "do", "nyc3", nil, func(st *storedImages) error {
		st.retireImage(st.image(id), "", *now)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		*now = now.Add(2 * time.Hour)
		m.pass(context.Background(), imagesKey)
	}
	list := listImages(t, m)
	if list.Images[0].CleanupFailing == nil || len(f.snapshots) != 1 {
		t.Fatalf("a failing clean-up shows: %+v", list.Images[0])
	}
	delete(f.refuse, "delete_image")
	*now = now.Add(imageCleanupMostWait)
	m.pass(context.Background(), imagesKey)
	if len(f.snapshots) != 0 || listImages(t, m).Images[0].CleanupFailing != nil {
		t.Fatal("it is deleted once the provider lets it")
	}
}

// A person who may not use the provider gets nothing, and a stale version is refused.
func TestImageCallsAreScoped(t *testing.T) {
	t.Parallel()
	m, f, _ := newImagesForTest()
	got := refreshImages(t, m)
	old := got.Policy.Version - 1
	if _, err := m.refresh(context.Background(), "alex", wire.MachineImagesRefresh{Provider: "do", Region: "nyc3",
		ExpectedVersion: &old}); err == nil {
		t.Fatal("a stale version is refused")
	}
	f.may = false
	if _, err := m.list(context.Background(), "alex", wire.MachineImagesList{Provider: "do", Region: "nyc3"}); err == nil {
		t.Fatal("a provider the person may not use is refused")
	}
	if _, _, reason := m.testedImage("alex", "do", "nyc3", ""); reason != "not_supported" {
		t.Fatalf("no image for them: %q", reason)
	}
}
