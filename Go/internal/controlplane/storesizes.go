package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/storesizes"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// How large this control plane's declared stores are (#6906): measured from the store's listing
// after the hourly sweep, at most once in storeSizesEvery, by whichever copy comes first.
// The walk that fills the folder-store gauges runs then too, not on every hourly sweep (#7690).
// reports/storeSizes reads the last measurement; a read measures nothing. The store is one
// organisation's, so no other's is in it.

const (
	// store-bounds: kind=key-value; count=1; size=128KiB a record; age=until-deleted; applied=on write, each measurement in place of the last
	storeSizesKey       = "v1/store-sizes.json"
	storeSizesMostBytes = 128 << 10
	storeSizesEvery     = 6 * time.Hour
	// Each person's clients' last measurement of each client store (#7204): one record a person, a
	// store's in place of its last; deleted with the person.
	// store-bounds: kind=key-value; count=1 a person; size=64KiB a person; age=90d; applied=on write, and when the person is removed
	clientStoreSizesPrefix    = "v1/client-store-sizes/"
	clientStoreSizesMostBytes = 64 << 10
	clientStoreSizesMostAge   = 90 * 24 * time.Hour
	clientStoreWhyMost        = 200
	// A measurement lists and counts at most storeSizesBatch entries, then waits
	// storeSizesPause, so a large folder store is measured in batches rather than one burst
	// of disk reads beside the requests (#8415). 4,096 entries a quarter second is under
	// 16,384 a second; a store of two million keys takes about two minutes.
	storeSizesBatch = 4096
	storeSizesPause = 250 * time.Millisecond
)

// sizesPace paces one measurement: it counts the entries listed or counted and waits after
// each batch. It stops the measurement when the copy stops or stops serving.
type sizesPace struct {
	s       *Service
	done    int
	stopped bool
}

func (p *sizesPace) pace(n int) bool {
	if p.stopped {
		return false
	}
	p.done += n
	for p.done >= storeSizesBatch {
		p.done -= storeSizesBatch
		if !p.wait() {
			p.stopped = true
			return false
		}
	}
	return true
}

func (p *sizesPace) wait() bool {
	if p.s.sizesWait != nil {
		return p.s.sizesWait(storeSizesPause)
	}
	t := time.NewTimer(storeSizesPause)
	defer t.Stop()
	select {
	case <-p.s.stop:
		return false
	case <-t.C:
		return p.s.phase.now() == phaseServing
	}
}

// storeSizesRecord is storeSizesKey.
type storeSizesRecord struct {
	At     wire.Date                     `json:"at"`
	Stores map[string]storesizes.Measure `json:"stores"`
}

func (s *Service) readStoreSizes(ctx context.Context) (storeSizesRecord, *store.Object, error) {
	var r storeSizesRecord
	object, err := s.cfg.Store.Get(ctx, storeSizesKey)
	if err == nil && object != nil && json.Unmarshal(object.Data, &r) != nil {
		s.log("store: the store sizes do not read, so they are measured again")
		r = storeSizesRecord{}
	}
	return r, object, err
}

// storeSizesFresh reports whether a measurement taken at measured still covers now. A clock
// that went backwards does not: the next sweep measures again.
func storeSizesFresh(now, measured time.Time) bool {
	age := now.Sub(measured)
	return age >= 0 && age < storeSizesEvery
}

// measureStores measures each store when the last measurement is storeSizesEvery old. Another
// copy that measured at the same time wins: either result is as good. The folder-store gauges
// are counted in the same step, so an hourly sweep that is not due does not walk the folder.
// The listings and the folder count are paced in batches (#8415). A measurement stopped part
// way keeps nothing: the last one stays, and the next sweep measures again.
func (s *Service) measureStores(ctx context.Context, now time.Time) error {
	last, object, err := s.readStoreSizes(ctx)
	if err != nil {
		return err
	}
	if storeSizesFresh(now, last.At.Time()) {
		return nil
	}
	select {
	case <-s.stop:
		return nil
	default:
	}
	if s.phase.now() != phaseServing {
		return nil
	}
	record := storeSizesRecord{Stores: map[string]storesizes.Measure{}}
	pace := &sizesPace{s: s}
	catalogue := storesizes.Catalogue(wire.StoreOwnerControlPlane)
	for i := range catalogue {
		r := &catalogue[i]
		select {
		case <-s.stop:
			return nil
		default:
		}
		if s.phase.now() != phaseServing {
			return nil
		}
		if r.At != nil {
			record.Stores[r.ID] = r.KeysPaced(ctx, s.cfg.Store, now, pace.pace)
		}
		if pace.stopped || ctx.Err() != nil {
			return nil
		}
	}
	// Save the folder checkpoint after the store listings have filled its index.
	if !s.countFolderStore(pace.pace) {
		return nil
	}
	record.At = wire.DateOf(now)
	data, err := records.Encode(record)
	if err != nil {
		return err
	}
	if err := records.Fits(ctx, s.cfg.Store, storeSizesKey, "The store sizes", data, storeSizesMostBytes); err != nil {
		return err
	}
	when := store.Absent
	if object != nil {
		when = store.Matching(object.ETag)
	}
	if _, err := s.cfg.Store.Put(ctx, storeSizesKey, data, when); err != nil && !store.IsConflict(err) {
		return err
	}
	return nil
}

// storeSizes is reports/storeSizes: an admin sees the control plane's stores, and anyone the
// client stores that are declared, with what their own clients sent last (#7204).
func (s *Service) storeSizes(ctx context.Context, q wire.StoreSizesQuery, user string) (wire.StoreSizes, error) {
	rows := storesizes.Catalogue(wire.StoreOwnerClient)
	measured, _, err := s.readClientStoreSizes(ctx, user)
	if err != nil {
		return wire.StoreSizes{}, fail(storeUnavailable, "The store sizes could not be read: %v", err)
	}
	if s.isAdmin(user) {
		rows = append(rows, storesizes.Catalogue(wire.StoreOwnerControlPlane)...)
		last, _, err := s.readStoreSizes(ctx)
		if err != nil {
			return wire.StoreSizes{}, fail(storeUnavailable, "The store sizes could not be read: %v", err)
		}
		for id, m := range last.Stores {
			measured[id] = m
		}
	}
	page, err := storesizes.Page(rows, measured, q, time.Now(), 2*storeSizesEvery)
	if errors.Is(err, storesizes.ErrQuery) {
		return page, fail(invalidParams, "Ask for 1 to %d stores a page.", storesizes.MostPage)
	}
	return page, err
}

// countFolderStore sets the store gauges from one walk of a folder store. A memory or bucket
// store leaves them as they are. measureStores calls it only when a measurement is due, so
// the gauges keep the last count between those measurements (#7690). After a restart they
// stay at zero until the next one: the last count is not kept in the store. It is false
// when pace stopped the count.
func (s *Service) countFolderStore(pace func(int) bool) bool {
	st := s.cfg.Store
	// A store can be wrapped more than once (counted, then the tests' own).
	for range 4 {
		unwrapped, ok := st.(interface{ Unwrap() store.Store })
		if !ok {
			break
		}
		st = unwrapped.Unwrap()
	}
	folder, ok := st.(*store.Folder)
	if !ok {
		return true
	}
	files, size, err := folder.StatsPaced(pace)
	if errors.Is(err, store.ErrStopped) {
		return false
	}
	if err != nil {
		s.log("store: capacity size not read: " + err.Error())
		return true
	}
	s.metrics.setStoreSize(files, size)
	return true
}

func clientStoreSizesKey(user string) string {
	return clientStoreSizesPrefix + strings.ToLower(user) + ".json"
}

// readClientStoreSizes is what user's clients sent last, by store; empty when they sent nothing.
// One that does not read is as none: the next send writes it again.
func (s *Service) readClientStoreSizes(ctx context.Context, user string) (map[string]storesizes.Measure, *store.Object, error) {
	out := map[string]storesizes.Measure{}
	object, err := s.cfg.Store.Get(ctx, clientStoreSizesKey(user))
	if err != nil {
		return out, nil, err
	}
	if object != nil && json.Unmarshal(object.Data, &out) != nil || out == nil {
		out = map[string]storesizes.Measure{}
	}
	return out, object, nil
}

// sendStoreSizes is reports/sendStoreSizes (#7204): a client's measurement of its own stores, kept
// for the caller alone, each store's in place of its last. A store not declared for clients is
// refused, so the record has at most one measurement for each, and one older than 90 days goes.
func (s *Service) sendStoreSizes(ctx context.Context, user string, sent wire.ClientStoreSizes, now time.Time) error {
	if user == "" {
		return fail(notPermitted, "Only a person's client sends its store sizes.")
	}
	declared, err := checkClientStoreSizes(sent)
	if err != nil {
		return err
	}
	kept, object, err := s.readClientStoreSizes(ctx, user)
	if err != nil {
		return fail(storeUnavailable, "The store sizes could not be read: %v", err)
	}
	for id, m := range kept {
		if !declared[id] || now.Sub(m.At.Time()) > clientStoreSizesMostAge {
			delete(kept, id)
		}
	}
	for _, c := range sent.Stores {
		m := storesizes.Measure{At: wire.DateOf(now), Bytes: c.Bytes, Records: c.Records,
			LargestBytes: c.LargestBytes, LargestRecords: c.LargestRecords}
		if c.Why != nil {
			m = storesizes.Unmeasured(now, *c.Why)
		}
		kept[c.ID] = m
	}
	data, err := records.Encode(kept)
	if err != nil {
		return err
	}
	key := clientStoreSizesKey(user)
	if err := records.Fits(ctx, s.cfg.Store, key, "Your store sizes", data, clientStoreSizesMostBytes); err != nil {
		return err
	}
	// Only the person's own clients write it: two at once each keep a measurement as good.
	when := store.Absent
	if object != nil {
		when = store.Matching(object.ETag)
	}
	if _, err := s.cfg.Store.Put(ctx, key, data, when); err != nil && !store.IsConflict(err) {
		return fail(storeUnavailable, "The store sizes could not be kept: %v", err)
	}
	return nil
}

// checkClientStoreSizes refuses a send that is not a measurement of client stores; else it is the
// client stores declared.
func checkClientStoreSizes(sent wire.ClientStoreSizes) (map[string]bool, error) {
	if len(sent.Stores) > storesizes.MostPage {
		return nil, fail(invalidParams, "Send at most %d stores.", storesizes.MostPage)
	}
	declared := map[string]bool{}
	catalogue := storesizes.Catalogue(wire.StoreOwnerClient)
	for i := range catalogue {
		r := &catalogue[i]
		declared[r.ID] = true
	}
	for _, c := range sent.Stores {
		if !declared[c.ID] {
			return nil, fail(invalidParams, "%q is not a client store.", c.ID)
		}
		if slices.ContainsFunc([]*int64{c.Bytes, c.Records, c.LargestBytes, c.LargestRecords}, func(n *int64) bool { return n != nil && *n < 0 }) {
			return nil, fail(invalidParams, "A size or count of %s is less than 0.", c.ID)
		}
		if c.Why != nil && utf8.RuneCountInString(*c.Why) > clientStoreWhyMost {
			return nil, fail(invalidParams, "Say why %s is not measured in at most %d characters.", c.ID, clientStoreWhyMost)
		}
		if c.Why == nil && c.Bytes == nil && c.Records == nil {
			return nil, fail(invalidParams, "Send a size, a count or why %s is not measured.", c.ID)
		}
	}
	return declared, nil
}
