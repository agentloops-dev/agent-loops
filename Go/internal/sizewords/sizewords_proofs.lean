/-
Proofs of the contracts in Sizewords.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.sizewords.sizewords_gen

open Go2Lean Std.WP

namespace internal.sizewords

-- vc4 and vc5 are proved by hand: `go_auto` times out on the division by a variable.
-- The size is one of four constants, so each case is linear and `omega` proves it.
theorem tenthsOf.correct : tenthsOf.spec := by
  intro n
  vcgen [tenthsOf]
  case vc4 =>
    go_norm
    omega
  case vc5 =>
    go_norm
    have hs : size.toInt = 1024 ∨ size.toInt = 1048576 ∨ size.toInt = 1073741824 ∨
        size.toInt = 1099511627776 := by omega
    rcases hs with hs | hs | hs | hs <;> simp only [hs] at * <;>
      go_nowrap <;> go_tmod <;> (try simp (disch := omega) only [Go2Lean.bmod_of_range] at *) <;>
      (rw [Go2Lean.bmod_of_range] <;> repeat' (first | apply And.intro | intro)) <;> omega
  all_goals go_auto
go_spec tenthsOf.correct

end internal.sizewords
