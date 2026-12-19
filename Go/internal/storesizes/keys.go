package storesizes

import (
	"context"
	"strings"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/store"
)

// mostKeys is how many keys one store's measurement lists.
const mostKeys = 2_000_000

// part is the part of the store that key counts to: the object, its folder, or its two.
func (p *Place) part(key string) string {
	first, rest, _ := strings.Cut(strings.TrimPrefix(key, p.Prefix), "/")
	switch p.Part {
	case "folder":
		return first
	case "folders":
		second, _, _ := strings.Cut(rest, "/")
		return first + "/" + second
	}
	return key
}

// Pace is told how many keys one listing of a measurement gave, after it and before the next
// (#8415). It can wait there, so a large store is measured in batches; false stops the
// measurement, which then says why it was not measured.
type Pace func(listed int) bool

// stopped is why a measurement that its pace stopped was not measured.
const stopped = "The measurement was stopped."

// Keys measures a family of keys from the store's listing alone: no object is read. A family
// with Walk is listed a folder at a time, so memory holds one folder's keys.
func (r *Row) Keys(ctx context.Context, s store.Store, now time.Time) Measure {
	return r.KeysPaced(ctx, s, now, nil)
}

// KeysPaced is Keys, with pace told of each listing. The listing is of keys and sizes
// (store.ListSizes): a folder store reads no file to hash it, where List reads each file
// that changed. A cancelled ctx stops it as pace does.
func (r *Row) KeysPaced(ctx context.Context, s store.Store, now time.Time, pace Pace) Measure {
	if ctx.Err() != nil {
		return Unmeasured(now, stopped)
	}
	prefixes, err := r.At.prefixes(ctx, s)
	if err != nil {
		return Unmeasured(now, "The store could not be listed.")
	}
	t, listed := newTally(), 0
	for _, prefix := range prefixes {
		if ctx.Err() != nil {
			return Unmeasured(now, stopped)
		}
		keys, err := store.ListSizes(ctx, s, prefix)
		if err != nil {
			return Unmeasured(now, "The store could not be listed.")
		}
		if pace != nil && !pace(len(keys)) {
			return Unmeasured(now, stopped)
		}
		if listed += len(keys); listed > mostKeys {
			return Unmeasured(now, "It has too many records to measure.")
		}
		for _, k := range keys {
			r.At.count(t, k)
		}
	}
	return t.measure(now, r.At.Count != "", r.LimitPer != "" && r.At.Part != "")
}

// prefixes is what a measurement lists: the prefix, or with Walk "folder" Sub in each folder
// under it.
func (p *Place) prefixes(ctx context.Context, s store.Store) ([]string, error) {
	if p.Walk != "folder" {
		return []string{p.Prefix}, nil
	}
	folders, err := store.Folders(ctx, s, p.Prefix)
	if err != nil {
		return nil, err
	}
	prefixes := make([]string, 0, len(folders))
	for _, f := range folders {
		prefixes = append(prefixes, p.Prefix+f+"/"+p.Sub)
	}
	return prefixes, nil
}

// count adds a listed key to t, when it is of the family.
func (p *Place) count(t *tally, k store.Key) {
	// A key on its own is not the family of those that begin with it.
	if !strings.HasSuffix(p.Prefix, "/") && k.Key != p.Prefix {
		return
	}
	if p.OmitPrefix != "" && strings.HasPrefix(k.Key, p.OmitPrefix) {
		return
	}
	n := int64(1)
	if p.Skip != "" && strings.HasSuffix(k.Key, p.Skip) || !strings.Contains(k.Key, p.Only) {
		n = 0
	}
	if k.Size < 0 {
		t.bytesUnknown = true
	}
	t.add(p.part(k.Key), max(k.Size, 0), n)
}
