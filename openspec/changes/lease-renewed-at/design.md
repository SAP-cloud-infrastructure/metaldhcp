# Design

## Context

See proposal.md — Why. The `DHCPLease` CR is written by `applyStaticLease` and `applyLease`
in `plugins/oob/k8s.go` via `controllerutil.CreateOrPatch`. Dynamic leases already re-patch
on every REQUEST because `leaseExpiresAt` moves; static leases set `leaseTime` and
`leaseExpiresAt` to nil, so their CR is a no-op after first create and carries no activity
signal.

## Goals / Non-Goals

**Goals:**
- A per-lease timestamp, queryable via `kubectl`, that reflects the most recent REQUEST.
- Consistent behavior across static and dynamic leases.

**Non-Goals:**
- Reclaiming or expiring static leases (they remain never-reclaimed).
- Any new metrics, events, or controller behavior keyed off `renewedAt`.

## Decisions

- **Write on every REQUEST, not coalesced.** `renewedAt = time.Now()` is set on the DHCP
  REQUEST path in both apply functions. Chosen over a coalesced "only write if older than N"
  scheme because dynamic leases already re-patch on every renew, so writing static leases the
  same way adds no new churn pattern and keeps one code path. The accepted cost is that a
  static CR is now re-patched on each renew (resourceVersion churn; may wake downstream
  watchers).
- **Seeding from config does NOT set `renewedAt`.** `applyStaticLease` takes a `renewed`
  flag: the handler REQUEST path passes `true`, the `seedStaticLeases` publish path passes
  `false` and leaves `renewedAt` untouched (nil on create, preserved on re-seed). Without
  this, a static lease published from config — or re-published on restart/resync — would
  carry a `renewedAt` from seed time, defeating the whole "is it actually in use?" signal.
  `applyLease` (dynamic) is only ever called from the REQUEST path, so it always stamps.
- **Keep `renewedAt` even though it overlaps `leaseExpiresAt` for dynamic leases**
  (`expires = renewedAt + leaseTime`). The field is the *only* activity signal for static
  leases, so defining it uniformly on the shared `LeaseSpec` is simpler than a static-only
  field and gives one column that means the same thing for every lease.
- **`priority=1` printcolumn named `Renewed`, declared after `Expires`.** Shows only in
  `-o wide`, positioned after the existing `Expires` column.

## Risks / Trade-offs

- [Static CRs now re-patched on every renew → extra API writes and watcher wakeups] →
  Accepted; matches existing dynamic behavior and renew cadence is driven by the offered
  lease time, not per-packet.
