# Question and permission card races

This model covers the races around a session's cards (#9309, epic #9304). A card is a permission (`live.Permission`) or a form (`live.Elicitation`, `holdForm`, `showForm`). Two clients answer the cards. The runtime can withdraw its form, and the person can stop the turn. The code is in `Go/internal/agentsd`:

- `turns.go`: `live.Permission`, `permissionAsk`, `permissionLetGo`, `answerAs`, `live.cancel` (which sets `stopCame`) and `halt`.
- `elicitations.go`: `holdForm` (`:106`), `showForm` (`:139`), `ElicitationComplete` (`:254`), `closeForms` (`:303`), `answerElicitation` (`:423`) and `answerTaken`.
- `requests.go`: `heldForm` (`:641`) and `answerLostForm` (`:649`, refused for a held form at `:683`).
- `methods.go`: the RPCs `permissions/answer` (`:152`) and `elicitations/answer` (`:169`).

The model is next to the session model (`specs/8229-session-status/model`), not part of it, because it needs request ids and clients, and the session model has neither.

## Run the checks

From the repository root, with the repository's Go toolchain, Java 11 or later, and `shasum` (or `sha256sum`):

```sh
specs/9309-card-races/model/validate-trace.sh
```

The script downloads the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1) and checks its checksum. Set `TLA2TOOLS_JAR` to use a local copy, and `JAVA` to use a `java` that is not on `PATH`. `tla/check.sh` runs this script in CI (`.github/workflows/tla.yml`).

## Bounds

- 2 clients (`c1`, `c2`) and 2 request ids. Id 1 is the first card. Id 2 is the next request: the runtime asks it after id 1 has ended or after the stop. Each id is a permission or a form, and the model tries both.
- 1 withdraw of a form by the runtime, 1 Stop, and 1 new turn after the stop.
- Each client answers each card at most once, so a card gets at most 2 answers.
- The runtime ends a stopped turn when it likes, with no `$/cancel_request`. The context of a held call is never done, which is the worst case (`asked` in `Permission` is always true).
- `closeForms` is one step. In the code, an answer can come between its delete and its `endRequest`. That answer finds no live form and a held request, so it is refused, which is the same result.
- A withdraw of a form that an answer has taken is not modelled. In the code it only adds the id to `completedEarly`.

## Switches

The code on `main` is `WakeSetsRunning = FALSE`, `LostFormSkipsHeld = TRUE`, `WithdrawWaitsForShown = TRUE`, `AskMovesIf = TRUE`, `StopAnswersAsk = TRUE` and `CloseWaitsForShown = FALSE`.

| Switch | `TRUE` | `FALSE` |
| --- | --- | --- |
| `WakeSetsRunning` | Before #6378: the permission's late wake calls `setState(Running)` (#6367) | The wake uses `moveIf(WaitingOnUser, Running)` |
| `LostFormSkipsHeld` | Since #6477: the lost-form path refuses a form that the daemon still holds | Before #6477: a second answer between take and end is taken as a lost form's (#6475) |
| `WithdrawWaitsForShown` | Since #6832: a withdraw before the form is said waits for it (`pe.withdrawn`, `completedEarly`) | Before #6832: the withdraw is lost or goes down before the form is said |
| `AskMovesIf` | Since #9724: `Permission` uses `moveIf(Running, WaitingOnUser)` | Before #9724: `setState(WaitingOnUser)` |
| `StopAnswersAsk` | Since #9724: a permission asked after the stop of its turn (`l.stopCame`) gets the stop's answer at once, with no card | Before #9724: the card goes into `l.pending` and stays there until someone answers it |
| `CloseWaitsForShown` | The proposed fix of #9725: Stop leaves a form that is not said yet to `showForm` | The code: `closeForms` takes it down before `showForm` says it |

## Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | Each variable has a value of its type. |
| `OneAnswer` | For each request id, at most one answer is recorded and at most one is given to the runtime (its call's reply, or a lost form's prompt). |
| `NoStaleAnswer` | An answer to id A never answers request B. This holds because each request gets a new UUID and every lookup is by id. A client that still shows card 1 after the stop sends an answer that is refused, and that answer does not reach request 2. |
| `StoppedStaysStopped` | After the stopped turn has ended, the session stays stopped until a new turn begins. |
| `StoppedAsksNothing` | After the stopped turn has ended, no permission waits for an answer. The stop answered the cards asked before it and those asked after it. |
| `WithdrawnGone` | After a withdrawn form has ended and the clients have heard every notification, no client shows it. The session does not wait on the person for it. |
| `CardsGone` | After the clients have heard every notification, each card that they show is one the daemon still waits on. This is wider than `WithdrawnGone`: it also covers a stop. |
| `WithdrawEnds` | Every withdrawn form ends and goes down on every client. This uses weak fairness on the daemon's steps, the clients' reads and the runtime's end of a stopped turn. |

## Results

TLC 2.16 ran with one worker on macOS with Java 21. `Progress` takes about 50 s, and each of the other configs takes at most 5 s. A violation stops at its first counterexample, so its count is for the search up to it. `validate-trace.sh` takes about 75 s, including the Go tests.

| Config | Behaviour | Verdict | Distinct states |
| --- | --- | --- | ---: |
| `Fixed` | The code on `main` and the proposed fix of #9725 | `TypeOK`, `OneAnswer`, `NoStaleAnswer`, `StoppedStaysStopped`, `StoppedAsksNothing`, `WithdrawnGone` and `CardsGone` hold (exit 0) | 298890 |
| `Current` | The code on `main` | `TypeOK`, `OneAnswer`, `NoStaleAnswer`, `StoppedStaysStopped` and `StoppedAsksNothing` hold (exit 0) | 258682 |
| `Progress` | The code on `main` and the proposed fix of #9725 | `WithdrawEnds` holds (exit 0) | 298890 |
| `LateAsk9724` | Before #9724 was fixed | `StoppedStaysStopped` is violated (exit 12): #9724 | 101 |
| `StopFirst9724` | Only the `moveIf` part of the fix of #9724 | `StoppedAsksNothing` is violated (exit 12): #9724 | 48 |
| `StopGhost9725` | The code on `main` | `CardsGone` is violated (exit 12): #9725 | 1600 |
| `Stop6367` | Before #6378 | `StoppedStaysStopped` is violated (exit 12): #6367 | 466 |
| `Twice6475` | Before #6477 | `OneAnswer` is violated (exit 12): #6475 | 4385 |
| `Withdraw6832` | Before #6832 | `WithdrawnGone` is violated (exit 12): #6832 | 1662 |

On `main`, `WithdrawnGone` fails only through #9725: the stop drops a withdrawn form before it is said. For this reason `Current` does not check it.

### Defects

The model found two defects. Each config keeps its counterexample. #9724 is fixed in the Go code, and #9725 is open.

- **#9724 (fixed): a permission asked as Stop comes moves the stopped session back to running.** `Permission` put the card in `l.pending`, recorded it, then called `setState(WaitingOnUser)` with no condition. If Stop and the turn's end came between these steps, the stopped session went to waiting on you. The card's wake then ran `moveIf(WaitingOnUser, Running)`. The trace is `Ask`, `PermRegister`, `Stop`, `TurnEnd`, `PermShow` (`LateAsk9724`). The fix has two parts. `Permission` now uses `moveIf(Running, WaitingOnUser)` (`AskMovesIf`). `live.cancel` sets `l.stopCame` for the turn in flight, and a new turn clears it. A permission that finds it set when its card would go into `l.pending` ends at once with the stop's answer, and no card is recorded or said (`StopAnswersAsk`). Without the second part, the trace `Ask`, `Stop`, `PermRegister`, `TurnEnd` leaves a card on a stopped session (`StopFirst9724`).
- **#9725: a form asked as Stop comes stays on every client after the stop.** `closeForms` can run between `showForm`'s register and its broadcast. Each client hears the form go down, then come up. The trace is `Ask`, `FormRegister`, `Stop`, `FormShow`, then the clients' reads.

## Go traces

`Go/internal/agentsd/cardtrace_test.go` drives the real daemon and logs a `TLC row <scenario> [...]` line after each step. Each row has the step (`op`), the session's state, whether the card is live (in `l.pending` or `l.elicitations`), its request record, whether the daemon holds its call (`requests.held`), and the answers in the transcript. Test hooks order the steps. `validate-trace.sh` writes each scenario's rows to `RecordedCardTrace.tla`, and `CardTrace.tla` replays them. Before each row, the runtime, the daemon and the clients can take up to three steps of their own. `TraceLateAsk9724` is the code before #9724 (`AskMovesIf = FALSE`, `StopAnswersAsk = FALSE`). The row's own step is the action that its `op` names.

| Test | Race | Rows | Rejected by |
| --- | --- | --- | --- |
| `TestCardStopTrace` | A permission card, then Stop. `permissionLetGo` holds the card's wake until the runtime has ended the turn, as in `TestAPermissionCardLetGoAfterTheStopLeavesItStopped`. | `show`, `end`, `move` | `TraceStop6367` at `move` |
| `TestCardTwoAnswersTrace` | Two answers to one form. The first is held in the `formTaken` hook (new, in `answerElicitation`) after it takes the form. The second comes then and is refused. | `show`, `take`, `answer`, `finish` | `TraceTwice6475` at `answer` |
| `TestCardWithdrawTrace` | The runtime withdraws its form before the form is held, as in `TestACompleteBeforeTheFormIsSaidWaitsForIt`. | `withdraw`, `down` | `TraceWithdraw6832` at `down` |
| `TestCardLateAskTrace` | Stop and the turn's end come after the permission's card went into `l.pending` and before it is said. `permissionAsk` holds the call at `registered` and at `said`, as in `TestAPermissionSaidAfterTheStopLeavesItStopped`. | `register`, `end`, `show`, `wake`, `move` | `TraceLateAsk9724` at `show` |
| `TestCardStopFirstTrace` | Stop and the turn's end come before the card goes into `l.pending`. `permissionAsk` holds the call at `asked`, as in `TestAPermissionAskedBeforeTheStopGetsNoCard`. | `end`, `refuse` | `TraceLateAsk9724` at `refuse` |

`Trace` (the code on `main`) admits every row of each scenario. Each faulty trace config reaches the row before the race and cannot reach the race's row.

## Scope

The model does not cover these:

- A daemon restart and lost forms after it (#4990). The lost-form path is in the model only as the place where an answer goes when it finds no live form.
- Forms left open after their call returned (`ask_question`, `pe.left`), the hand-off window, and secrets.
- Answers from a parent session (`answer_permission`, #5440), and the control plane's offers and withdraws (#6627).
- Archive (`halt`, `closeForms(true)`).
