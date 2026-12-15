# Question and permission card races

This model covers the races around a session's cards (#9309, epic #9304). A card is a permission (`live.Permission`) or a form (`live.Elicitation`, `holdForm`, `showForm`). Two clients answer the cards. The runtime can withdraw its form, and the person can stop the turn. The code is in `Go/internal/agentsd`:

- `turns.go`: `live.Permission` (`:2157`), `permissionLetGo` (`:2211`), `answerAs` (`:2350`), `live.cancel` (`:2375`) and `halt` (`:2434`).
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

The code on `main` is `WakeSetsRunning = FALSE`, `LostFormSkipsHeld = TRUE`, `WithdrawWaitsForShown = TRUE`, `AskMovesIf = FALSE` and `CloseWaitsForShown = FALSE`.

| Switch | `TRUE` | `FALSE` |
| --- | --- | --- |
| `WakeSetsRunning` | Before #6378: the permission's late wake calls `setState(Running)` (#6367) | The wake uses `moveIf(WaitingOnUser, Running)` |
| `LostFormSkipsHeld` | Since #6477: the lost-form path refuses a form that the daemon still holds | Before #6477: a second answer between take and end is taken as a lost form's (#6475) |
| `WithdrawWaitsForShown` | Since #6832: a withdraw before the form is said waits for it (`pe.withdrawn`, `completedEarly`) | Before #6832: the withdraw is lost or goes down before the form is said |
| `AskMovesIf` | The proposed fix of #9724: `Permission` uses `moveIf(Running, WaitingOnUser)` | The code: `setState(WaitingOnUser)` |
| `CloseWaitsForShown` | The proposed fix of #9725: Stop leaves a form that is not said yet to `showForm` | The code: `closeForms` takes it down before `showForm` says it |

## Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | Each variable has a value of its type. |
| `OneAnswer` | For each request id, at most one answer is recorded and at most one is given to the runtime (its call's reply, or a lost form's prompt). |
| `NoStaleAnswer` | An answer to id A never answers request B. This holds because each request gets a new UUID and every lookup is by id. A client that still shows card 1 after the stop sends an answer that is refused, and that answer does not reach request 2. |
| `StoppedStaysStopped` | After the stopped turn has ended, the session stays stopped until a new turn begins. |
| `WithdrawnGone` | After a withdrawn form has ended and the clients have heard every notification, no client shows it. The session does not wait on the person for it. |
| `CardsGone` | After the clients have heard every notification, each card that they show is one the daemon still waits on. This is wider than `WithdrawnGone`: it also covers a stop. |
| `WithdrawEnds` | Every withdrawn form ends and goes down on every client. This uses weak fairness on the daemon's steps, the clients' reads and the runtime's end of a stopped turn. |

## Results

TLC 2.16 ran with one worker on macOS with Java 21. `Progress` takes about 50 s, and each of the other configs takes at most 5 s. A violation stops at its first counterexample, so its count is for the search up to it. `validate-trace.sh` takes about 75 s, including the Go tests.

| Config | Behaviour | Verdict | Distinct states |
| --- | --- | --- | ---: |
| `Fixed` | Both proposed fixes | `TypeOK`, `OneAnswer`, `NoStaleAnswer`, `StoppedStaysStopped`, `WithdrawnGone` and `CardsGone` hold (exit 0) | 383212 |
| `Current` | The code on `main` | `TypeOK`, `OneAnswer` and `NoStaleAnswer` hold (exit 0) | 408458 |
| `Progress` | Both proposed fixes | `WithdrawEnds` holds (exit 0) | 383212 |
| `LateAsk9724` | The code on `main` | `StoppedStaysStopped` is violated (exit 12): #9724 | 101 |
| `StopGhost9725` | The code with the fix of #9724 | `CardsGone` is violated (exit 12): #9725 | 1806 |
| `Stop6367` | Before #6378 | `StoppedStaysStopped` is violated (exit 12): #6367 | 505 |
| `Twice6475` | Before #6477 | `OneAnswer` is violated (exit 12): #6475 | 5136 |
| `Withdraw6832` | Before #6832 | `WithdrawnGone` is violated (exit 12): #6832 | 1868 |

On `main`, `WithdrawnGone` fails only through #9725: the stop drops a withdrawn form before it is said. For this reason `Current` does not check it.

### Defects

The model found two defects in the code on `main`. Each config keeps its counterexample. This PR does not fix the Go code.

- **#9724: a permission asked as Stop comes moves the stopped session back to running.** `Permission` puts the card in `l.pending`, records it, then calls `setState(WaitingOnUser)` with no condition. If Stop and the turn's end come between these steps, the stopped session goes to waiting on you. The card's wake then runs `moveIf(WaitingOnUser, Running)`. The trace is `Ask`, `PermRegister`, `Stop`, `TurnEnd`, `PermShow`.
- **#9725: a form asked as Stop comes stays on every client after the stop.** `closeForms` can run between `showForm`'s register and its broadcast. Each client hears the form go down, then come up. The trace is `Ask`, `FormRegister`, `Stop`, `FormShow`, then the clients' reads.

## Go traces

`Go/internal/agentsd/cardtrace_test.go` drives the real daemon and logs a `TLC row <scenario> [...]` line after each step. Each row has the step (`op`), the session's state, whether the card is live (in `l.pending` or `l.elicitations`), its request record, whether the daemon holds its call (`requests.held`), and the answers in the transcript. Test hooks order the steps. `validate-trace.sh` writes each scenario's rows to `RecordedCardTrace.tla`, and `CardTrace.tla` replays them. Before each row, the runtime, the daemon and the clients can take up to three steps of their own. The row's own step is the action that its `op` names.

| Test | Race | Rows | Rejected by |
| --- | --- | --- | --- |
| `TestCardStopTrace` | A permission card, then Stop. `permissionLetGo` holds the card's wake until the runtime has ended the turn, as in `TestAPermissionCardLetGoAfterTheStopLeavesItStopped`. | `show`, `end`, `move` | `TraceStop6367` at `move` |
| `TestCardTwoAnswersTrace` | Two answers to one form. The first is held in the `formTaken` hook (new, in `answerElicitation`) after it takes the form. The second comes then and is refused. | `show`, `take`, `answer`, `finish` | `TraceTwice6475` at `answer` |
| `TestCardWithdrawTrace` | The runtime withdraws its form before the form is held, as in `TestACompleteBeforeTheFormIsSaidWaitsForIt`. | `withdraw`, `down` | `TraceWithdraw6832` at `down` |

`Trace` (the code on `main`) admits every row of each scenario. Each faulty trace config reaches the row before the race and cannot reach the race's row.

## Scope

The model does not cover these:

- A daemon restart and lost forms after it (#4990). The lost-form path is in the model only as the place where an answer goes when it finds no live form.
- Forms left open after their call returned (`ask_question`, `pe.left`), the hand-off window, and secrets.
- Answers from a parent session (`answer_permission`, #5440), and the control plane's offers and withdraws (#6627).
- Archive (`halt`, `closeForms(true)`).
