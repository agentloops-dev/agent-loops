/-
Proofs of the contracts of package forgenext.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.forgenext.forgenext_gen

open Go2Lean Std.WP

namespace internal.verified.forgenext

theorem PriorityRank.correct : PriorityRank.spec := by
  intro p
  go_verify [PriorityRank]
go_spec PriorityRank.correct

theorem SizeRank.correct : SizeRank.spec := by
  intro i
  go_verify [SizeRank]
go_spec SizeRank.correct

theorem order.correct : order.spec := by
  intro first
  go_verify [order]
go_spec order.correct

theorem Compare.correct : Compare.spec := by
  intro holdA prioA sizeA hasAgeA ageA numA holdB prioB sizeB hasAgeB ageB numB
  go_verify [Compare]
go_spec Compare.correct

/-! ## The order is a total preorder (#9311)

The theorems below are written by hand. They use only `Compare.correct` (the contract of
`Compare`), not its body, so they hold of each function with that contract. `Key` is the
arguments of `Compare` for one item, and `Key.rank` lists them as integers in the order of the
keys. `lex` compares two such lists, the first different place first. -/

/-- The keys of one item: the arguments of `Compare` for it. -/
structure Key where
  hold : Int64
  prio : Int64
  size : Int64
  hasAge : Bool
  age : Int64
  num : Int64

/-- `Compare` of the keys of two items. -/
abbrev Key.compare (a b : Key) : GoM Int64 :=
  Compare a.hold a.prio a.size a.hasAge a.age a.num b.hold b.prio b.size b.hasAge b.age b.num

/-- The keys as integers, in order. No date is after every date; with no date the age is 0. -/
def Key.rank (k : Key) : List Int :=
  [k.hold.toInt, k.prio.toInt, k.size.toInt, if k.hasAge then 0 else 1,
    if k.hasAge then k.age.toInt else 0, k.num.toInt]

theorem Key.rank_length (k : Key) : k.rank.length = 6 := by
  simp [Key.rank]

/-- The lexicographic comparison of two lists of integers: -1, 0 or 1. -/
def lex : List Int → List Int → Int
  | x :: xs, y :: ys => if x < y then -1 else if y < x then 1 else lex xs ys
  | _, _ => 0

theorem lex_refl : ∀ xs : List Int, lex xs xs = 0
  | [] => rfl
  | x :: xs => by simp [lex, lex_refl xs]

theorem lex_antisymm : ∀ xs ys : List Int, lex xs ys = - lex ys xs
  | [], [] | [], _ :: _ | _ :: _, [] => rfl
  | x :: xs, y :: ys => by
    simp only [lex]
    have := lex_antisymm xs ys
    repeat' split
    all_goals omega

theorem lex_trans : ∀ xs ys zs : List Int, xs.length = ys.length → ys.length = zs.length →
    lex xs ys ≤ 0 → lex ys zs ≤ 0 → lex xs zs ≤ 0
  | [], _, _, _, _, _, _ => by simp [lex]
  | _ :: _, [], _, h, _, _, _ => by simp at h
  | _ :: _, _ :: _, [], _, h, _, _ => by simp at h
  | x :: xs, y :: ys, z :: zs, hxy, hyz, h1, h2 => by
    simp only [List.length_cons, Nat.add_right_cancel_iff] at hxy hyz
    have ih := lex_trans xs ys zs hxy hyz
    simp only [lex] at h1 h2 ⊢
    revert h1 h2
    repeat' split
    all_goals intro h1 h2
    all_goals first | omega | exact ih (by omega) (by omega)

theorem lex_lt {x y : Int} (xs ys : List Int) (h : x < y) : lex (x :: xs) (y :: ys) = -1 := by
  simp [lex, h]

theorem lex_gt {x y : Int} (xs ys : List Int) (h : y < x) : lex (x :: xs) (y :: ys) = 1 := by
  simp [lex, Int.not_lt.mpr (Int.le_of_lt h), h]

theorem lex_eq (x : Int) (xs ys : List Int) : lex (x :: xs) (x :: ys) = lex xs ys := by
  simp [lex]

/-- `Compare` returns, and its result is `lex` of the ranks: the contract fixes it. One branch
for each place where the ranks can first differ, each closed by the clause of the contract for
that key. -/
theorem Key.compare_ok (a b : Key) : ∃ r, a.compare b = .ok r ∧ r.toInt = lex a.rank b.rank := by
  obtain ⟨r, hr, h⟩ := GoM.ok_of_triple (Compare.correct a.hold a.prio a.size a.hasAge a.age a.num
    b.hold b.prio b.size b.hasAge b.age b.num) trivial
  refine ⟨r, hr, ?_⟩
  obtain ⟨_, p1, p2, p3, p4, p5, p6, p7, p8, p9, p10, p11, p12, p13⟩ := h
  simp only [Key.rank]
  rcases Int.lt_trichotomy a.hold.toInt b.hold.toInt with h0 | h0 | h0
  · rw [lex_lt _ _ h0]; exact p1 h0
  rotate_left
  · rw [lex_gt _ _ h0]; exact p2 h0
  rw [h0, lex_eq]
  rcases Int.lt_trichotomy a.prio.toInt b.prio.toInt with h1 | h1 | h1
  · rw [lex_lt _ _ h1]; exact p3 ⟨h0, h1⟩
  rotate_left
  · rw [lex_gt _ _ h1]; exact p4 ⟨h0, h1⟩
  rw [h1, lex_eq]
  rcases Int.lt_trichotomy a.size.toInt b.size.toInt with h2 | h2 | h2
  · rw [lex_lt _ _ h2]; exact p5 ⟨⟨h0, h1⟩, h2⟩
  rotate_left
  · rw [lex_gt _ _ h2]; exact p6 ⟨⟨h0, h1⟩, h2⟩
  rw [h2, lex_eq]
  have keys : (a.hold.toInt = b.hold.toInt ∧ a.prio.toInt = b.prio.toInt) ∧
      a.size.toInt = b.size.toInt := ⟨⟨h0, h1⟩, h2⟩
  cases ha : a.hasAge <;> cases hb : b.hasAge <;> simp only [↓reduceIte, Bool.false_eq_true]
  · -- Neither has a date: the age ties, and the number decides.
    rw [lex_eq, lex_eq]
    have ages : ((a.hasAge = true ↔ b.hasAge = true) ∧ (¬ a.hasAge = true ∨ a.age.toInt = b.age.toInt)) :=
      ⟨by simp [ha, hb], Or.inl (by simp [ha])⟩
    rcases Int.lt_trichotomy a.num.toInt b.num.toInt with h5 | h5 | h5
    · rw [lex_lt _ _ h5]; exact p11 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩
    · rw [h5, lex_eq]; exact p13 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩
    · rw [lex_gt _ _ h5]; exact p12 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩
  · -- Only b has a date: b goes first.
    rw [lex_gt _ _ (by decide)]; exact p8 ⟨⟨keys, by simp [ha]⟩, hb⟩
  · -- Only a has a date: a goes first.
    rw [lex_lt _ _ (by decide)]; exact p7 ⟨⟨keys, ha⟩, by simp [hb]⟩
  · -- Both have a date: the earlier goes first, then the number decides.
    rw [lex_eq]
    rcases Int.lt_trichotomy a.age.toInt b.age.toInt with h4 | h4 | h4
    · rw [lex_lt _ _ h4]; exact p9 ⟨⟨⟨keys, ha⟩, hb⟩, h4⟩
    rotate_left
    · rw [lex_gt _ _ h4]; exact p10 ⟨⟨⟨keys, ha⟩, hb⟩, h4⟩
    rw [h4, lex_eq]
    have ages : ((a.hasAge = true ↔ b.hasAge = true) ∧ (¬ a.hasAge = true ∨ a.age.toInt = b.age.toInt)) :=
      ⟨by simp [ha, hb], Or.inr h4⟩
    rcases Int.lt_trichotomy a.num.toInt b.num.toInt with h5 | h5 | h5
    · rw [lex_lt _ _ h5]; exact p11 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩
    · rw [h5, lex_eq]; exact p13 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩
    · rw [lex_gt _ _ h5]; exact p12 ⟨⟨⟨keys, ages.1⟩, ages.2⟩, h5⟩

/-- An item's keys tie with themselves. -/
theorem Compare.refl (k : Key) : ∃ r, k.compare k = .ok r ∧ r.toInt = 0 := by
  obtain ⟨r, hr, h⟩ := k.compare_ok k
  exact ⟨r, hr, h ▸ lex_refl _⟩

/-- Comparing b with a gives the opposite of comparing a with b. -/
theorem Compare.antisymm (a b : Key) {r s : Int64} (hr : a.compare b = .ok r)
    (hs : b.compare a = .ok s) : r.toInt = - s.toInt := by
  obtain ⟨r', hr', h⟩ := a.compare_ok b
  obtain ⟨s', hs', h'⟩ := b.compare_ok a
  rw [hr] at hr'; rw [hs] at hs'
  cases hr'; cases hs'
  rw [h, h', lex_antisymm]

/-- If a goes no later than b, and b no later than c, then a goes no later than c. -/
theorem Compare.trans (a b c : Key) {r s t : Int64} (hr : a.compare b = .ok r)
    (hs : b.compare c = .ok s) (ht : a.compare c = .ok t) (h1 : r.toInt ≤ 0) (h2 : s.toInt ≤ 0) :
    t.toInt ≤ 0 := by
  obtain ⟨r', hr', e1⟩ := a.compare_ok b
  obtain ⟨s', hs', e2⟩ := b.compare_ok c
  obtain ⟨t', ht', e3⟩ := a.compare_ok c
  rw [hr] at hr'; rw [hs] at hs'; rw [ht] at ht'
  cases hr'; cases hs'; cases ht'
  have hab := lex_trans a.rank b.rank c.rank (by simp only [Key.rank_length])
    (by simp only [Key.rank_length])
  rw [← e1, ← e2, ← e3] at hab
  exact hab h1 h2

theorem Admit.correct : Admit.spec := by
  intro incoming snapshotOpenOutside confirmedBlocked
  go_verify [Admit]
go_spec Admit.correct

theorem Keep.correct : Keep.spec := by
  intro admitted forgeOpenBlocker
  go_verify [Keep]
go_spec Keep.correct

/-! ## A blocked candidate is never ready (#9312)

Written by hand, from the contracts of `Admit` and `Keep` only. A candidate stays on the ready
list of Work Next after two checks: `Admit` of the graph's inputs (the open blockers among the
candidates, an open lineage snapshot outside them, and the plan's or the epic tree's word), then
`Keep` of the forge's answer. That these inputs cover every known open blocker is an assumption
on the Go code that makes them (see `Admit` in forgenext.go), not part of this proof. -/

/-- The row stays exactly when no source knows an open blocker. -/
theorem ready_iff_no_known_blocker (incoming : Int64) (outside confirmed forgeOpen : Bool)
    (h : incoming.toInt ≥ 0) :
    ∃ a k, Admit incoming outside confirmed = .ok a ∧ Keep a forgeOpen = .ok k ∧
      (k = true ↔ incoming.toInt = 0 ∧ outside = false ∧ confirmed = false ∧ forgeOpen = false) := by
  obtain ⟨a, ha, pa⟩ := GoM.ok_of_triple (Admit.correct incoming outside confirmed) h
  obtain ⟨k, hk, pk⟩ := GoM.ok_of_triple (Keep.correct a forgeOpen) trivial
  refine ⟨a, k, ha, hk, ?_⟩
  rw [pk, pa]
  simp only [Bool.not_eq_true, and_assoc]

/-- A candidate with a known open blocker, from any source, is left out of the ready list. -/
theorem blocked_not_ready (incoming : Int64) (outside confirmed forgeOpen : Bool) {a k : Bool}
    (h : incoming.toInt ≥ 0)
    (known : incoming.toInt > 0 ∨ outside = true ∨ confirmed = true ∨ forgeOpen = true)
    (ha : Admit incoming outside confirmed = .ok a) (hk : Keep a forgeOpen = .ok k) :
    k = false := by
  obtain ⟨a', k', ha', hk', iff⟩ := ready_iff_no_known_blocker incoming outside confirmed forgeOpen h
  rw [ha] at ha'; cases ha'
  rw [hk] at hk'; cases hk'
  cases hkv : k
  · rfl
  · have := iff.mp hkv
    rcases known with p | p | p | p
    · omega
    · simp [this.2.1] at p
    · simp [this.2.2.1] at p
    · simp [this.2.2.2] at p

end internal.verified.forgenext
