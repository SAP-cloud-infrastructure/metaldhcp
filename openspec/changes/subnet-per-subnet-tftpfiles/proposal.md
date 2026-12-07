# Proposal

## Why

`oobsubnet-tftp-arch-select` added a global `oob.tftpFiles` list that maps vendor class
(option 60) prefixes to TFTP bootfile names. This works well when all subnets serve the
same client types (e.g. a pure-server fleet). It breaks down when a single metaldhcp
instance serves both server subnets (option-60 = `PXEClient:Arch:...` → iPXE binary) and
switch subnets (option-60 = `Cisco Systems, Inc.` → `nxos.py`): any `tftpFiles` entry set
globally applies to all subnets, so server subnets would accidentally receive the NX-OS
bootscript and switch subnets would accidentally receive iPXE.

## What Changes

- Add an optional `tftpFiles` field to `Subnet` entries in the Helm inline config
  (`subnets[].tftpFiles`).
- When a subnet carries `tftpFiles`, the oob plugin uses that list instead of the global
  `oob.tftpFiles` for clients in that subnet.
- Subnets without `tftpFiles` continue to use the global list unchanged.
- No breaking changes — `tftpFiles` is optional on the subnet; the global default is
  preserved.

## Capabilities

### New Capabilities

_(none — extends an existing capability)_

### Modified Capabilities

- `oobsubnet-tftp-arch-select`: subnet entries gain an optional `tftpFiles` field that
  overrides the global `oob.tftpFiles` for clients matched to that subnet.

## Impact

- `internal/api/config.go` — add `TFTPFiles []TFTPFile` to `Subnet`
- `internal/allocator/allocator.go` — add `TFTPFiles []api.TFTPFile` to `Pool`
- `plugins/oob/k8s.go` — populate `pool.TFTPFiles` when converting Subnet CRs to Pools;
  also populate from inline `Subnet` config at bootstrap
- `plugins/oob/plugin.go` — when selecting the TFTP file, prefer `pool.TFTPFiles` over
  `k.tftpFiles` when the pool has a non-empty list
- `chart/metaldhcp/templates/configmap.yaml` — render per-subnet `tftpFiles` when present
- `chart/metaldhcp/values.yaml` — document per-subnet `tftpFiles` in the subnet example
