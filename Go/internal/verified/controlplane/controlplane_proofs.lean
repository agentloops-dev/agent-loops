/-
Proofs of the contracts in Controlplane.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.controlplane.controlplane_gen

open Go2Lean Std.WP

namespace internal.verified.controlplane

-- vc8, vc9, vc18 and vc19 (the step that adds a size, and its break) are by hand:
-- `go_auto` times out on them. The size added is at most 1 TB, by the precondition at i.
theorem OverKeep.correct : OverKeep.spec := by
  intro sizes keep quota
  vcgen [OverKeep]
  case vc8 | vc9 | vc18 | vc19 =>
    go_norm
    obtain ⟨-, hall⟩ := (by assumption : _ ∧ ∀ (j : Int), 0 ≤ j ∧ j < (sizes.data.size : Int) →
      0 ≤ sizes.data[j.toNat]!.toInt ∧ sizes.data[j.toNat]!.toInt ≤ 1099511627776)
    have hs := hall i.toInt ⟨by omega, by omega⟩
    go_nowrap <;> (repeat' (first | apply And.intro | intro)) <;>
      (try simp only [or_true, true_or]) <;> omega
  all_goals go_auto
go_spec OverKeep.correct

theorem FanTook.correct : FanTook.spec := by
  intro took items
  go_verify [FanTook]
go_spec FanTook.correct

end internal.verified.controlplane
