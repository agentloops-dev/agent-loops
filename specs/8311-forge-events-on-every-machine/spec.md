# Forge events on every machine (#8311)

Status: built in the pull request for #8311, by Claude (Software Engineer), 2026-12-03. Builds on
`specs/4724-event-bus/spec.md` ("The bus", steps 5 and 6).

## What happens now

A forge event (`pr.merged`, `checks.passed`, `issue.closed` and the others) comes from an
MCP server's `events/poll`. agentsd polls only for a subscription that it has itself: a
wait or a workflow trigger in one of its folders (`mcpevents.go`). The bus (#4729) and the
producer leases (#4731) share polls only between machines that **can each poll**:

1. A machine asks `bus/lease` for the poll's lease before each poll. The first machine to
   ask gets it. The others stand by, and the control plane delivers them the events of the
   holder's poll (`BusEvent.poll`, `takeStandbyDelivery`).
2. A machine that has no GitHub sign-in (machine-61 on 2026-12-02, #8238) asks for the
   lease too, gets it when it asks first, and its poll fails with `needsSignIn`. It keeps
   the lease while it backs off (`mcpWaitHolding` renews it), so for about 2.5 minutes no
   machine polls. Then it stops the subscription and ends the wait (P#8241).
3. No other machine polls for that wait at all: the Mac has no wait on that PR, so it has
   no subscription and asks for no lease. The bus has nothing to deliver.
4. A wait with `provider`, `topic` or `subject` hears the bus, but only events that some
   machine already polls for itself. The same gap applies.

So a lane on a cloud machine cannot follow its PR to merge, and a lead cannot follow its
lanes, unless that machine has its own GitHub sign-in.

## The change: a machine that cannot poll asks the others to poll for it

```mermaid
sequenceDiagram
  participant L as machine-61 (no sign-in)
  participant CP as control plane
  participant M as Mac (signed in)
  L->>L: poll fails: needsSignIn
  L->>CP: bus/lease wants [poll, project, server, event, arguments]
  CP->>M: bus/wanted [the polls the person's other machines want]
  M->>CP: bus/lease polls [poll] (takes the lease)
  M->>M: events/poll with its own sign-in
  M->>CP: bus/publish (BusEvent.poll = poll)
  CP->>L: bus/deliver (L stands by on poll)
  L->>L: the wait wakes
```

1. **Relay mode.** When a poll fails with `needsSignIn`, the subscription lets its lease
   go at once and goes into relay mode. In relay mode it does not poll. Each turn
   (30 s), it sends `bus/lease` with `wants`: the poll's key and what the poll is
   (the project, the server's name, the event, the arguments). A want never takes the
   lease. It only stands by on the poll, so the holder's events are delivered here.
2. **The control plane passes the wants on.** It keeps each machine's wants as it keeps
   its stand-bys (10 minutes from the last ask, dropped on release or when the machine
   goes). When the wants of a person change, it sends `bus/wanted` to each of the person's
   other machines that it holds, with the wants of all the other machines. With several
   copies of the control plane, a copy sends the change to the others on the mesh, as it
   does for bus events.
3. **A machine that can poll polls for the others.** On `bus/wanted`, agentsd keeps the
   list and reconciles. For each want, it looks for a folder here of the same project with
   a server of the same name that offers the event. It adds a subscription for that want
   (its id and key are the same as for a wait here with the same arguments, so the two
   share one subscription). That subscription asks for the lease and polls as usual. A
   subscription held only by wants stands by when another machine has the lease, as a
   wait does. Its events go on the bus with their poll, as every polled event does now.
4. **The waiting machine wakes.** The control plane delivers the event to every machine
   that stands by on the poll (`busDeliverTo`), so the wait in relay mode wakes, as for
   any standby delivery.
5. **When no machine can poll.** In relay mode, the lease answer says who holds the poll.
   When no machine holds it for 5 turns in a row (about 2.5 minutes), the subscription
   stops and its waits end with: "github wants a sign-in first, and no other machine of
   yours polls it: sign in to GitHub on this machine, or keep a signed-in machine online."
   When a holder is there, the machine's log says "polled by <machine> for this machine".
   Every 10 turns it tries a poll of its own again, as the sign-in may be back; one that
   works ends relay mode and lets the want go.
6. **Without a control plane, or one older than `events.relay/1`,** nothing changes: the
   subscription retries and stops as P#8241 made it.

The control plane sees what it sees now for a stand-by: a poll's key, and now its
arguments (a repo, a PR number), which are routing data of the same kind as a
subscription's `subject`. It holds no token, and no machine gets another machine's
sign-in (direction principle 6).

## Why this and not the other ways

- **Copy the person's GitHub sign-in to every machine.** Every machine would poll GitHub
  for its own waits: more API calls (memory: reduce API request cost and frequency), and
  a user token on every cloud machine. The bot's key is already copied (#3950); it does
  not help a machine that has no bot or whose copy is not there yet.
- **The control plane polls GitHub, or takes webhooks.** It would need a GitHub token or a
  GitHub App on the control plane (principle 6), and the Mac download's control plane has
  no public address for webhooks. Webhooks stay a later epic (4724, decision 4).
- **Relay (this spec)** uses the leases and the bus that are there. It works for every
  forge and every MCP server with events, not only GitHub. One machine polls each thing,
  which is fewer calls than now.

Decided: relay polls to a signed-in machine of the person, because it moves no secret,
uses the bus and leases that exist, and lowers API calls. Alex can overrule.

## Out of scope

- A folder whose server is not on the waiting machine at all: the wait is refused as now
  (its listing is needed to check the arguments).
- Workflows in relay mode: a workflow still polls itself (#4825 data rules); only waits
  go into relay mode.
- Webhooks.

## Tests

- agentsd: a subscription whose poll says `needsSignIn` lets its lease go, sends a want,
  stands by, and a bus delivery of the poll wakes its wait
  (`TestAWaitWithoutASignInWakesFromAnotherMachinesPoll`).
- agentsd: `bus/wanted` makes a subscription here for a want of a folder of the same
  project, and drops it when the want goes.
- agentsd: in relay mode with no holder for 5 turns, the wait ends with the words above.
- control plane: wants are kept, sent on `bus/wanted` to the other machines of the person
  only, and dropped on release and when the machine goes.
