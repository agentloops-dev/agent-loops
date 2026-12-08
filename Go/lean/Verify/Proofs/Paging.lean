/-
Proofs of the contracts in Paging.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import Verify.Gen.Paging

open Go2Lean Std.WP

namespace Verify.Paging

theorem Limit.correct : Limit.spec := by
  intro n byDefault most
  go_verify [Limit]
go_spec Limit.correct

end Verify.Paging
