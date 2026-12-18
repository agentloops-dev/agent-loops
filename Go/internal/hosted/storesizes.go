package hosted

import (
	"context"
	"os"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/storesizes"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// StoreSizes measures the service's own stores for the operator. It uses listing metadata.
func (a Admin) StoreSizes(ctx context.Context, backupParent string) (wire.StoreSizes, error) {
	now := a.now()
	rows := storesizes.Catalogue(storesizes.OwnerHosted)
	measured := make(map[string]storesizes.Measure, len(rows))
	for i := range rows {
		row := &rows[i]
		if err := ctx.Err(); err != nil {
			return wire.StoreSizes{}, err
		}
		switch {
		case row.ID == "hosted.backups":
			measured[row.ID] = backupSize(ctx, backupParent, now)
		case row.At != nil:
			measured[row.ID] = row.Keys(ctx, a.Store, now)
		}
	}
	if err := ctx.Err(); err != nil {
		return wire.StoreSizes{}, err
	}
	return storesizes.Page(rows, measured, wire.StoreSizesQuery{}, now, 0)
}

func backupSize(ctx context.Context, parent string, now time.Time) storesizes.Measure {
	if parent == "" {
		return storesizes.Unmeasured(now, "Supply the parent directory of the backups.")
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return storesizes.Unmeasured(now, "The backups could not be listed.")
	}
	var bytes, count int64
	for _, entry := range entries {
		if ctx.Err() != nil {
			return storesizes.Unmeasured(now, "The measurement was stopped.")
		}
		if !entry.IsDir() {
			continue
		}
		copies := backupCopies(parent, entry.Name())
		if len(copies) == 0 {
			continue
		}
		count++
		for _, copy := range copies {
			bytes += copy.bytes
		}
	}
	return storesizes.Measure{At: wire.DateOf(now), Bytes: &bytes, Records: &count}
}
