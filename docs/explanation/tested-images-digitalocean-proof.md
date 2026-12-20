---
diataxis: explanation
description: Report on building tested machine images on the real DigitalOcean account, with the cause of the failed build and its fix.
---

# Tested machine images on the real DigitalOcean account (#9743)

This is the report for #9743, a step of epic #9616. It is a work in progress: the timing part waits for the fix below to be shipped.

## Result so far (2026-12-20)

- Account `digitalocean-7k8p`, region `sfo2`. Main was at or after `051c04b5cd` on the Mac and the control plane. **Tested machine images** was on. The reconnect gave `image:create`, `image:read` and `image:delete`.
- **The earlier build did not finish.** The catalog held one image (`04c0e1f62b4d190f`) in state `failed`, code `check_failed`, after about 7 minutes. The account held no snapshot. No tested image existed, so no machine was made from one.
- **Cause.** On Ubuntu 24.04, `/var/lib/dbus/machine-id` is a symlink to `/etc/machine-id`. `ImageCheckScript` used `stat -c %Y`, which reads the link itself. The link comes from the image, so it is older than the boot, and the check powered the verifier off. Every build fails this way on this OS.
- **Proof.** A builder made with `ImageBuildScript` and a verifier made from its snapshot (with the power-off replaced by a log line) gave only one failure: `/var/lib/dbus/machine-id is from the image`. Machine ID, SSH host keys and `authorized_keys` all had times after the boot. The package manifest matched.
- **Fix.** `stat -L -c %Y`. The check script changes, so the set-up fingerprint changes and the control plane builds a new image.
- Test droplets and the test snapshot were deleted. Spend for this part: under $0.05.

## Still to do

Ship the fix, build a tested image, make two machines from it, check distinct identities, then measure 20 fresh creates, 20 image creates and 20 warm-pool claims against gate 1 (p50 −30 %, p95 −20 %, no higher failure rate) under the $25 cap.
