# Proposal

## Why

Static leases carry no `leaseExpiresAt` (they are never reclaimed), so a static `Lease` CR
looks identical whether a BMC is actively renewing against it or the entry is dormant
config for a machine that is gone. Operators have no way to tell, from `kubectl`, whether a
static lease is actually in use.

## What Changes

- Add a `renewedAt` field to `LeaseSpec` recording the time of the most recent successful
  DHCP REQUEST for that lease.
- Set `renewedAt` to the current time on every REQUEST, in both the static and dynamic
  lease write paths, so the timestamp advances on each renewal (matching how dynamic leases
  already re-patch `leaseExpiresAt` on every renew).
- Surface it as a `priority=1` printcolumn named `Renewed`, positioned after `Expires`, so
  it appears in `kubectl get lease -o wide`.

## Capabilities

### New Capabilities

(none)

### Modified Capabilities
- `oob-dhcp-server`: the "DHCPLease CR written per lease" requirement additionally records
  the time of the most recent REQUEST on every lease write.

## Impact

- `api/v1alpha1/lease_types.go`: new `RenewedAt *metav1.Time` field + printcolumn marker.
- Generated: `zz_generated.deepcopy.go`, CRD manifests under `crd/bases/` and
  `config/crd/bases/`, and `docs/api.md`.
- `plugins/oob/k8s.go`: `applyStaticLease` and `applyLease` set `RenewedAt`.
- Helm chart ships the updated CRD (version bump).
- No API removals or breaking changes; the field is optional (`omitempty`).
