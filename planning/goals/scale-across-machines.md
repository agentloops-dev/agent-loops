---
type: goal
ref: scale-across-machines
---

# Scale development across machines

## Intended outcome

A team can add machines to run more independent work in parallel. It can see
where work runs and which tasks are waiting for capacity.

## Success criteria

- A person can join a second machine to the same control plane and prepare the
  project folder there. The web client shows the machine and its folder.
- When one machine is at its configured capacity, a ready task can start on
  another eligible machine. The tasks can run at the same time in separate
  worktrees.
- The work view shows where each active task runs. When all eligible machines
  are full, it shows that a ready task is waiting for capacity.

## Supporting decisions

- [Product direction: start from a browser](../../docs/explanation/direction.md#from-nothing-to-working)
- [Folders, machines, and worktrees](../../docs/explanation/folders-machines-worktrees.md)
- [Add a machine](../../docs/how-to/add-a-machine.md)
- [Autopilot start rules and limits](../../docs/explanation/autopilot.md)
