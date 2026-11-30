---
name: Disk is low
on: machine.disk_low
until: machine.disk_ok
match: [volume]
agent: labelled
enabled: false
to:
  labels: [lead]
deliver: steer
end-message: The disk warning ended. Check the free space before you resume builds.
---

Check the volume and level in the event. At `low`, start no heavy builds on
that volume. Remove build output that you own and no longer need. At
`critical`, also stop builds that use that volume.

If you have no other work, use `wait_for_event` for `machine.disk_ok` with
`where: {volume: <volume from the event>}`. You can also wait for
`workflow.completed` with `where: {workflow: disk-is-low, match: "volume=<volume from the event>"}`
to hear when this warning ends for any reason. Check the disk state before you
wait and before you resume builds.
