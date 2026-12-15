# Project session admission

This model covers how two hosts get places for new sessions from one project's admission
ledger (#9306, epic #9304). The ledger is `Go/internal/sessionadmission`. The host side is
`Go/internal/agentsd/admissionstarts.go` and `admissionrpc.go`. A host writes a start's intent
file, then asks the ledger to reserve the places. The ledger commits a claim and a receipt,
keeps a pending start for a hold, or refuses the start at the total. A reply can be lost. A
host can crash and restart, and it then asks again with the same token. A person can cancel
a start that waits. Running sessions wake (they take a working place again) and end.

## Run the checks

From the repository root, with the repository's Go toolchain, Java 11 or later and `shasum`
(or `sha256sum`):

```sh
specs/9306-project-admission/model/validate-trace.sh
```

The script downloads the [TLA+ tools release v1.7.1](https://github.com/tlaplus/tlaplus/releases/tag/v1.7.1)
and checks its checksum. Set `TLA2TOOLS_JAR` to use a local copy, and `JAVA` to use a `java`
that is not on `PATH`. `tla/check.sh` runs this script in CI (`.github/workflows/tla.yml`).

## Bounds

- 2 hosts (`A` and `B`) and 1 project. Tokens 1..`NTokens`: odd tokens belong to host A,
  even tokens to host B. A token is one start, and it names one session (the host uses the
  session's ID as the token, `admissionStartID`).
- `NTokens` = 3: tokens 1 and 2 are agents' starts, token 3 is a person's start (`Persons`).
- `Total` = 2 and `MaxReceipts` = 2, so the receipt window can be full.
- `MaxLost` = 2 requests or replies lost, `MaxCrashes` = 1 host crash.
- An agent's first request can wait for a hold (machine capacity or a workflow). A hold
  ends before the retry.
- Retries are not counted. A retry that the ledger refuses changes no state, so the state
  space stays finite with no bound. This replaces the design's "2 retries per token".
- A receipt ages out (`Prune`) only when its host holds no intent for the token. The model
  assumes that a host asks again within the 24-hour window.

## Switches

The code on `main` is `OverrideCountsInTotal = TRUE`, `WorkingWakesWriteReceipts = FALSE`,
`CancelReleasesCommit = FALSE` and `CancelMovesIntentFirst = FALSE`.

| Switch | `TRUE` | `FALSE` |
| --- | --- | --- |
| `OverrideCountsInTotal` | A person's claim counts at the total (#8800) | Before #8800: only agents' claims count (#8784) |
| `WorkingWakesWriteReceipts` | Before #8361: each wake writes a receipt in the window (#8356) | Since #8361: a working receipt does not count |
| `CancelReleasesCommit` | The proposed ledger fix of #9718 | The code: a cancel with no pending start does nothing |
| `CancelMovesIntentFirst` | The proposed host fix of #9718 | The code: the intent is removed after the ledger answers |

## Properties

| Name | Meaning |
| --- | --- |
| `TypeOK` | Each variable has a value of its type. |
| `NoSecondSession` | One token makes at most one claim and at most one session, over every replay and restart. |
| `CancelHolds` | After the ledger accepts a cancel for a token, no session starts for that token. |
| `AgentStartsInTotal` | An agent's start is never admitted with the project at or over its total. |
| `OverrideCounts` | A person's running session has a claim, so the next agent start counts it. |
| `PlacesHeld` | Each claim belongs to a start that its host still holds (an intent or a session), or to a cancel that the host sends again. Else nothing gives the place back. |
| `RetryEnds` | Each start that waits ends: admitted, refused or cancelled. This uses weak fairness on the ledger's steps, the host's answer, restart, retry, a kept cancel's resend and receipt age-out. Lost replies and crashes are bounded, so none occurs after the last of them. |

## Results

TLC 2.16 ran with one worker on macOS with Java 21. `Progress` takes about 25 s and each of
the other configs takes at most 3 s. A violation stops at its first counterexample, so its
count is for the search up to it.

| Config | Behaviour | Verdict | Distinct states |
| --- | --- | --- | ---: |
| `Fixed` | Both fixes of #9718 | `TypeOK`, `NoSecondSession`, `CancelHolds`, `AgentStartsInTotal`, `OverrideCounts`, `PlacesHeld` hold (exit 0) | 163544 |
| `Current` | The code on `main` | `TypeOK`, `NoSecondSession`, `AgentStartsInTotal`, `OverrideCounts` hold (exit 0) | 201751 |
| `Progress` | Both fixes of #9718 | `RetryEnds` holds (exit 0) | 163544 |
| `LostCommit` | The code on `main` | `PlacesHeld` violated (exit 12): #9718 case 1 | 2074 |
| `CancelAfterCommit` | The code on `main` | `CancelHolds` violated (exit 12): #9718 case 2 | 11437 |
| `StaleRetry` | The ledger fix only | `RetryEnds` violated (exit 13): #9718 case 3 | 30801 |
| `Receipts` | Before #8361 | `RetryEnds` violated (exit 13): #8356 | 30330 |
| `NoOverrideCount` | Before #8800 | `AgentStartsInTotal` violated (exit 12): #8784 | 4058 |

### Defects

| Bug | Counterexample | Config |
| --- | --- | --- |
| #9718 (new) A cancel after a commit whose answer was lost keeps the claim | Request, ledger commits, the answer is lost, Cancel, the ledger answers nil and changes nothing, the host removes the intent | `LostCommit` |
| #9718 (new) A start runs after the ledger accepted its cancel | Request, the request is lost, Cancel, the ledger answers nil, the host crashes before it removes the intent, restart, retry, the ledger admits | `CancelAfterCommit` |
| #9718 (new) A start retries for ever after a crash during its cancel | Request with a hold (pending), Cancel, the ledger writes a cancelled receipt, the answer is lost and the host crashes, restart, each retry gets `ErrStale` | `StaleRetry` |
| #8356 (fixed by #8361) Wakes fill the receipt window | A person's session runs, its receipt ages out, its wakes fill the window, an agent's start gets `ErrReceipts` on each retry while wakes refill the window | `Receipts` |
| #8784 (fixed by #8800) A person's sessions do not count at the total | A person's session and an agent's session run, and a second agent's start is admitted at the total | `NoOverrideCount` |

The design (#9304) expected the case of a cancel after a lost commit. TLC also found the
case where the request is lost before the ledger reads it, and the case of a crash during a
cancel of a pending start.

## Check the ledger's records

`TestProjectAdmissionTrace` (`Go/internal/sessionadmission/admissiontrace_test.go`) drives
`Ledger.Apply` for two hosts on one store. It logs the record after each ledger call as a row:
`[op, tok, res, claims, pend, rcpt, window]`. `validate-trace.sh` turns the rows into
`RecordedAdmissionTrace.tla`. `AdmissionTrace.tla` replays them: before each row the hosts can
take up to four steps of their own (ask, ask again, cancel, lose an answer, crash, restart),
then the row's ledger step must give the row's answer and record.

| Row | What the test does | Result |
| ---: | --- | --- |
| 1 | B's agent start waits for machine capacity | `wait` |
| 2 | A person cancels it | `ok`, cancelled receipt |
| 3 | B restarted before it removed the intent, and asks again | `stale` |
| 4 | A's agent start is committed (the test drops the answer) | `admitted` |
| 5 | A asks again with the same token | `admitted` (replay) |
| 6 | The session's wait wakes (working place, new token) | window unchanged |
| 7 | A person's start | `admitted` |
| 8 | B's agent start at the total | `refused` |
| 9 | The first session ends | claim released |
| 10 | A's agent start is committed (the test drops the answer) | `admitted` |
| 11 | A person cancels it | `ok`, the claim stays (#9718) |

| Model | Verdict |
| --- | --- |
| `Trace` (the code on `main`) | Admits all 11 rows |
| `TraceNoOverrideCount` (before #8800) | Admits row 7 and rejects row 8: it admits the start |
| `TraceReceipts` (before #8361) | Admits row 5 and rejects row 6: the wake fills the window |
| `TraceCancelFix` (the ledger fix of #9718) | Admits row 10 and rejects row 11: the claim would go |

## Map to the code

| Model | Source |
| --- | --- |
| `claims`, `pend`, `rcpt` | `Record.Sessions`, `Record.Starts`, `Record.Receipts` (`admission.go`). `rcpt` keeps only receipts that count (a start or a cancel); working receipts do not count. |
| `Window` | `startsInWindow` (`admission.go:482`) |
| `Count` | `len(r.Sessions)` in `waitForPlaces` (`admission.go:363`) |
| `LedgerReserve` | `Ledger.Apply` (`request.go:36`) → `Ledger.Reserve` (`admission.go:288-337`): `Receipt.replay` (`:339-347`), `waitForPlaces`, `keepOrRefuse` (`:382`), `setClaim` (`:404`) |
| `LedgerCancel` | `CancelStart` (`admission.go:458-477`) |
| `Wake` | `Release` of the working place, then `Reserve` with `Working` only, which calls `dropWorkingReceipts` (`:494`) |
| `Release` | `reconcileAdmission` → `Ledger.Release` |
| `Prune`, `PruneWake` | `pruneReceipts` (24-hour `retryWindow`) |
| `Request` | `reserveStart` (`admissionstarts.go:109-182`): intent first, token = `admissionStartID`, `Override` for a person, `Queue` for an agent |
| `Retry` | `retryAdmissionStart` (`:303`) over `admissionPendingStarts` (`:262`) |
| `Cancel`, `Resend`, `kept` | `cancelAdmissionStart` (`admissionrpc.go:150-175`), `keepAdmissionCancel`, `sendAdmissionCancels` (`admissionstarts.go:61`, `:76`) |
| `Answer` | `admissionReserve` and `unreservedStart`: `ErrTotal` removes the intent, and each other error keeps it |
| `Lose` | `ErrNotConnected` or `ErrNoAnswer` (`LinkLost`) |
| `Crash`, `Restart` | The daemon stops and starts again. Files stay. |

The Lean proof of the replay decision (#9307) covers `Receipt.replay` itself.

## Scope

The model leaves out: enrolment and activation (the ledger is active), limits that change,
`ErrOwner` between hosts (each token has one owner), the pending queue's bound (`ErrQueue`),
the working limit (there is none since #8542), conflicting writes (the ledger's step is
atomic; `update` retries ETag conflicts 16 times), a request that reaches the ledger after the
host stopped waiting for it, a lost release, and a session's restart pick-up. A ledger answer
that is an error from the control plane is modelled by the answer that it carries.
