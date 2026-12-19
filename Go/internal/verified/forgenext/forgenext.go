// Package forgenext contains the proved order of forge/next (#5689, #9311): the comparison of two
// items' keys, and the priority and size ranks that make those keys.
package forgenext

// PriorityRank is the rank of a priority, the first first: urgent, high, medium, none or any
// other word, low, lowest.
//
//lean:ensures 0 <= result && result <= 5
//lean:ensures (result == 0) == (p == "urgent")
//lean:ensures (result == 1) == (p == "high")
//lean:ensures (result == 2) == (p == "medium")
//lean:ensures (result == 4) == (p == "low")
//lean:ensures (result == 5) == (p == "lowest")
//lean:ensures (result == 3) == (p != "urgent" && p != "high" && p != "medium" && p != "low" && p != "lowest")
func PriorityRank(p string) int {
	switch p {
	case "urgent":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 4
	case "lowest":
		return 5
	}
	return 3
}

// SizeCount is the number of sizes of the points rubric (#4532), XS to XL.
const SizeCount = 5

// SizeRank is the rank of a size, given as its index in XS, S, M, L, XL (-1 for none): the
// index itself, and SizeCount, after every size, for none or an index out of range.
//
//lean:ensures 0 <= i && i < 5 ==> result == i
//lean:ensures i < 0 || i >= 5 ==> result == 5
func SizeRank(i int) int {
	if i < 0 || i >= SizeCount {
		return SizeCount
	}
	return i
}

// Compare orders the keys of two items, a and b: -1 if a goes first, 1 if b goes first, and 0
// if every key is the same. The keys, in order (#5689, #7034):
//   - hold, the lower first (0 is not on hold, 1 is on hold);
//   - prio, the PriorityRank, the lower first;
//   - size, the SizeRank, the lower first;
//   - the age: an item with a date (hasAge) before one with none, then the lower age (the
//     earlier date) first; two items with no date tie on the age;
//   - num, the issue number, the lower first.
//
//lean:ensures result == -1 || result == 0 || result == 1
//lean:ensures holdA < holdB ==> result == -1
//lean:ensures holdA > holdB ==> result == 1
//lean:ensures holdA == holdB && prioA < prioB ==> result == -1
//lean:ensures holdA == holdB && prioA > prioB ==> result == 1
//lean:ensures holdA == holdB && prioA == prioB && sizeA < sizeB ==> result == -1
//lean:ensures holdA == holdB && prioA == prioB && sizeA > sizeB ==> result == 1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA && !hasAgeB ==> result == -1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && !hasAgeA && hasAgeB ==> result == 1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA && hasAgeB && ageA < ageB ==> result == -1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA && hasAgeB && ageA > ageB ==> result == 1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA == hasAgeB && (!hasAgeA || ageA == ageB) && numA < numB ==> result == -1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA == hasAgeB && (!hasAgeA || ageA == ageB) && numA > numB ==> result == 1
//lean:ensures holdA == holdB && prioA == prioB && sizeA == sizeB && hasAgeA == hasAgeB && (!hasAgeA || ageA == ageB) && numA == numB ==> result == 0
func Compare(holdA, prioA, sizeA int, hasAgeA bool, ageA, numA int,
	holdB, prioB, sizeB int, hasAgeB bool, ageB, numB int) int {
	if holdA != holdB {
		return order(holdA < holdB)
	}
	if prioA != prioB {
		return order(prioA < prioB)
	}
	if sizeA != sizeB {
		return order(sizeA < sizeB)
	}
	if hasAgeA != hasAgeB {
		return order(hasAgeA)
	}
	if hasAgeA && ageA != ageB {
		return order(ageA < ageB)
	}
	if numA != numB {
		return order(numA < numB)
	}
	return 0
}

// order is -1 when a goes first, else 1.
//
//lean:ensures first ==> result == -1
//lean:ensures !first ==> result == 1
func order(first bool) int {
	if first {
		return -1
	}
	return 1
}

// Admit says whether a candidate goes on the ready list of Work Next (#9312): only when no
// known open blocker holds it. The inputs, which the proof takes as given (not proved):
//   - incoming is the number of the candidate's open blockers that are candidates too (the
//     lineage graph's blocked-by links among the candidates);
//   - snapshotOpenOutside is true when a blocker that is not a candidate has an open lineage
//     snapshot;
//   - confirmedBlocked is true when the epic's plan or the epic tree knows an open blocker, also
//     one that the local graph does not have.
//
// Together they cover every open blocker that lineage, the plan or the epic tree knows. A
// blocker that only the forge knows is dropped later by Keep; one that no source knows is out of
// scope.
//
//lean:requires incoming >= 0
//lean:ensures result == (incoming == 0 && !snapshotOpenOutside && !confirmedBlocked)
func Admit(incoming int, snapshotOpenOutside, confirmedBlocked bool) bool {
	if incoming != 0 {
		return false
	}
	if snapshotOpenOutside {
		return false
	}
	return !confirmedBlocked
}

// Keep says whether an admitted row stays on the ready list after the forge's own check of its
// blockers (#8276, #8299): forgeOpenBlocker is the forge's answer for that row, true when the
// forge says one of its blockers is open now.
//
//lean:ensures result == (admitted && !forgeOpenBlocker)
func Keep(admitted, forgeOpenBlocker bool) bool {
	if !admitted {
		return false
	}
	return !forgeOpenBlocker
}
