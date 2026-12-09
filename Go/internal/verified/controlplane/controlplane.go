// Package controlplane is the pure logic of package controlplane that go2lean proves (#8913).
// It is apart because go2lean v0.4.0 cannot translate package controlplane.
package controlplane

// OverKeep is how many of the oldest backups go, of backups of these sizes, oldest first:
// those past the newest keep, and those past quota bytes counted from the newest. The newest
// is always kept. A backup's parts are at most the quota, so no size is over 1 TB.
//
//lean:requires keep >= 1 && 0 <= quota && quota <= 1099511627776
//lean:requires forall i int :: (0 <= i && i < len(sizes)) ==> (0 <= sizes[i] && sizes[i] <= 1099511627776)
//lean:ensures 0 <= result && result <= len(sizes)
//lean:ensures len(sizes) >= 1 ==> result < len(sizes)
//lean:ensures len(sizes) - keep <= result
func OverKeep(sizes []int64, keep int, quota int64) int {
	drop := 0
	if len(sizes) > keep {
		drop = len(sizes) - keep
	}
	var bytes int64
	//lean:invariant drop - 1 <= i && i <= len(sizes) - 1 && 0 <= drop && drop <= len(sizes)
	//lean:invariant (len(sizes) >= 1 ==> drop < len(sizes)) && len(sizes) - keep <= drop
	//lean:invariant 0 <= bytes && bytes <= 2199023255552 && (bytes <= quota || bytes <= 1099511627776 || drop == i + 1)
	//lean:invariant i == len(sizes) - 1 ==> bytes == 0
	//lean:decreases i + 1
	for i := len(sizes) - 1; i >= drop; i-- {
		bytes += sizes[i]
		if bytes > quota && i < len(sizes)-1 {
			drop = i + 1
			break
		}
	}
	return drop
}

// FanTook is how many of a machine's page items to skip: the cursor's count, in 0 … the page's
// length. The cursor is the client's, so its count can be anything; a negative one made
// mergeFanPages read before the page's start and panic (#8913).
//
//lean:requires items >= 0
//lean:ensures 0 <= result && result <= items
//lean:ensures (0 <= took && took <= items) ==> result == took
func FanTook(took, items int) int {
	if took < 0 {
		return 0
	}
	if took > items {
		return items
	}
	return took
}
