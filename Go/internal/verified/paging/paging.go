// Package paging is the page size of the connectors' and the blob store's lists, proved by
// go2lean (#8913).
package paging

// Limit is a page's size for a request of n: byDefault for none (n under 1), else n, at most
// most.
//
//lean:requires 1 <= byDefault && byDefault <= most
//lean:ensures 1 <= result && result <= most
//lean:ensures (1 <= n && n <= most) ==> result == n
//lean:ensures n <= 0 ==> result == byDefault
//lean:ensures n > most ==> result == most
func Limit(n, byDefault, most int) int {
	if n <= 0 {
		return byDefault
	}
	if n > most {
		return most
	}
	return n
}
