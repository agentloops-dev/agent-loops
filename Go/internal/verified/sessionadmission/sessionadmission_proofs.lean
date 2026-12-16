/-
Proofs of the contracts of package sessionadmission.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.sessionadmission.sessionadmission_gen

open Go2Lean Std.WP

namespace internal.verified.sessionadmission

theorem ReplayOutcome.correct : ReplayOutcome.spec := by
  intro receiptHost receiptSession cancelled host session token total working claimTotal claimWorking
  go_verify [ReplayOutcome]
go_spec ReplayOutcome.correct

end internal.verified.sessionadmission
