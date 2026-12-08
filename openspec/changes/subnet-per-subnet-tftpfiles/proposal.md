# Proposal

## Why

`oobsubnet-tftp-arch-select` added a global `oob.tftpFiles` list that maps vendor class
(option 60) to a TFTP bootfile name. That distinguishes clients *by vendor* — a Cisco
switch and an x86 server send different option-60 values, so they can be mapped to
different files globally.

It cannot distinguish clients *by subnet* when the vendor is the same. A fleet of Cisco
switches in two regions sends the identical option 60 (`Cisco Systems, Inc.`), yet one
region must boot `nxos.py` and another a different script. Vendor class gives no signal to
tell the subnets apart — only the relay subnet (giaddr) does.

## What Changes

- Add an optional `filename` scalar to `Subnet` entries in the Helm inline config
  (`oob.subnets[].filename`).
- When a subnet sets `filename`, the oob plugin offers that bootfile (option 67) to every
  phase-1 client in that subnet, overriding the global `oob.tftpFiles` vendor-class match.
- Subnets without `filename` fall through to the global `oob.tftpFiles` selection,
  unchanged.
- No breaking changes — `filename` is optional; existing deployments behave identically.

## Capabilities

### New Capabilities

_(none — extends an existing capability)_

### Modified Capabilities

- `oobsubnet-tftp-arch-select`: subnet entries gain an optional `filename` scalar that
  overrides the global vendor-class selection for clients in that subnet.

## Impact

- `internal/api/config.go` — add `Filename string` to `Subnet`
- `internal/allocator/allocator.go` — add `Filename string` to `Pool`
- `plugins/oob/k8s.go` — carry `subnet.Filename` into the `Pool` at bootstrap
- `plugins/oob/plugin.go` — in phase 1, use the selected subnet's `filename` for option 67
  when set, before falling back to the global `selectTFTPFile`
- `chart/metaldhcp/templates/configmap.yaml` — render per-subnet `filename` when present
- `chart/metaldhcp/values.yaml` — document per-subnet `filename` in the subnet example
