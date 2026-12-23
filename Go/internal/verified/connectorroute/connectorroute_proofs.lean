/-
Proofs of the contracts of package connectorroute.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.connectorroute.connectorroute_gen

open Go2Lean Std.WP

namespace internal.verified.connectorroute

theorem RouteAllowed.correct : RouteAllowed.spec := by
  intro source route
  go_verify [RouteAllowed]
go_spec RouteAllowed.correct

theorem RecipientAllowed.correct : RecipientAllowed.spec := by
  intro hasPayload organisation project recipient
  go_verify [RecipientAllowed]
go_spec RecipientAllowed.correct

end internal.verified.connectorroute
