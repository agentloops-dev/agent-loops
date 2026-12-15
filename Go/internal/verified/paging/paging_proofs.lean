/-
Proofs of the contracts in Paging.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.paging.paging_gen

open Go2Lean Std.WP

namespace internal.verified.paging

theorem Limit.correct : Limit.spec := by
  intro n byDefault most
  go_verify [Limit]
go_spec Limit.correct

end internal.verified.paging
