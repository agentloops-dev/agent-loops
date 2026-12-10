/-
Proofs of the contracts in Machinestate.

go2lean made this file. `go2lean gen` adds a proof for each new
function; it does not change the proofs that are here.
-/
import internal.verified.machinestate.machinestate_gen

open Go2Lean Std.WP

namespace internal.verified.machinestate

theorem Power.correct : Power.spec := by
  intro state
  vcgen [Power]
  all_goals first
    | (go_auto; done)
    | (go_norm
       repeat' (first | (subst state; decide) | cases ‹_ ∨ _›)
       done)
go_spec Power.correct

theorem WindowChange.correct : WindowChange.spec := by
  intro previous current
  go_verify [WindowChange]
go_spec WindowChange.correct

theorem PowerAfterLook.correct : PowerAfterLook.spec := by
  intro last key knownKey newRow terminated
  go_verify [PowerAfterLook]
go_spec PowerAfterLook.correct

theorem DeletedOnLook.correct : DeletedOnLook.spec := by
  intro priorList priorRow failedMake terminated gone
  go_verify [DeletedOnLook]
go_spec DeletedOnLook.correct

theorem IgnoreAfterDelete.correct : IgnoreAfterDelete.spec := by
  intro terminated priorTerminated
  go_verify [IgnoreAfterDelete]
go_spec IgnoreAfterDelete.correct

theorem SetupFailed.correct : SetupFailed.spec := by
  intro failed wasFailed sameStart
  go_verify [SetupFailed]
go_spec SetupFailed.correct

theorem SetupReady.correct : SetupReady.spec := by
  intro ready wasReady
  go_verify [SetupReady]
go_spec SetupReady.correct

theorem SetupStuck.correct : SetupStuck.spec := by
  intro stuck sameSilence
  go_verify [SetupStuck]
go_spec SetupStuck.correct

theorem AcceptAttempt.correct : AcceptAttempt.spec := by
  intro current incoming numbered state retry retryNow
  go_verify [AcceptAttempt]
go_spec AcceptAttempt.correct

theorem Transition.correct : Transition.spec := by
  intro state
  go_verify [Transition]
go_spec Transition.correct

theorem ReadyAfterStep.correct : ReadyAfterStep.spec := by
  intro prefixDone state
  go_verify [ReadyAfterStep]
go_spec ReadyAfterStep.correct

theorem RetryTouches.correct : RetryTouches.spec := by
  intro chosen targeted waitsOnChosen atOrAfterChosen doneWarning
  go_verify [RetryTouches]
go_spec RetryTouches.correct

theorem RetryStep.correct : RetryStep.spec := by
  intro chosen scheduled signInWait runnable
  go_verify [RetryStep]
go_spec RetryStep.correct

theorem RetryAllowed.correct : RetryAllowed.spec := by
  intro targeted failed
  go_verify [RetryAllowed]
go_spec RetryAllowed.correct

theorem RetryCandidate.correct : RetryCandidate.spec := by
  intro queued state scheduled wake
  go_verify [RetryCandidate]
go_spec RetryCandidate.correct

theorem ApprovedWithoutPerson.correct : ApprovedWithoutPerson.spec := by
  intro made compare
  go_verify [ApprovedWithoutPerson]
go_spec ApprovedWithoutPerson.correct

theorem MadeAndCompared.correct : MadeAndCompared.spec := by
  intro made compare
  go_verify [MadeAndCompared]
go_spec MadeAndCompared.correct

end internal.verified.machinestate
