package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/records"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
	"github.com/agentloops-dev/agent-loops/Go/internal/storesizes"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// How large this control plane's declared stores are (#6906): measured from the store's listing
// after the hourly sweep, at most once in storeSizesEvery, by whichever copy comes first.
// The walk that fills the folder-store gauges runs then too, not on every hourly sweep (#7690).
// Nothing reads the measurement now that Reports ▸ Store sizes is gone (#10666): only its time
// is used, to pace that walk. The store is one organisation's, so no other's is in it.

const (
	// store-bounds: kind=key-value; count=1; size=128KiB a record; age=until-deleted; applied=on write, each measurement in place of the last
	storeSizesKey       = "v1/store-sizes.json"
	storeSizesMostBytes = 128 << 10
	storeSizesEvery     = 6 * time.Hour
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

// clientStoreSizesPrefix is what each person's clients sent of their own stores (#7204), read only
// by Reports ▸ Store sizes, which is gone (#10666).
// store-bounds: not a store: removed with #10666; sweepClientStoreSizes deletes what is left
const clientStoreSizesPrefix = "v1/client-store-sizes/"

// sweepClientStoreSizes deletes, at most most, what clients sent of their stores before #10666.
// full says it stopped at most.
func sweepClientStoreSizes(ctx context.Context, rs *records.Records, _ time.Time, most int) (deleted int, full bool, err error) {
	keys, err := rs.Store.List(ctx, clientStoreSizesPrefix)
	if err != nil {
		return 0, false, err
	}
	for _, k := range keys {
		if deleted >= most {
			return deleted, true, nil
		}
		if err := rs.Store.Delete(ctx, k.Key); err != nil {
			return deleted, false, err
		}
		deleted++
	}
	return deleted, false, nil
}
