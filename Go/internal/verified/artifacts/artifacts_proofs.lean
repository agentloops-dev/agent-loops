/-
Proofs of the contracts in Artifacts.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.artifacts.artifacts_gen

open Go2Lean Std.WP

namespace internal.verified.artifacts

-- `go_verify` does not know that the empty string, `default`, has no bytes.
theorem CutText.correct : CutText.spec := by
  intro text n
  have h0 : (default : GoString).data.size = 0 := rfl
  vcgen [CutText]
  all_goals first
    | (simp_all; done)
    | go_auto
go_spec CutText.correct

end internal.verified.artifacts
