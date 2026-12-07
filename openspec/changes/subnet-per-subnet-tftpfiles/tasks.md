# Tasks

## 1. Config and data model

- [ ] 1.1 Add `TFTPFiles []TFTPFile` to `Subnet` in `internal/api/config.go` with yaml tag `tftpFiles,omitempty`. Verify: `go build ./...` succeeds.
- [ ] 1.2 Add `TFTPFiles []api.TFTPFile` to `Pool` in `internal/allocator/allocator.go`. Verify: `go build ./...` succeeds.

## 2. Plugin wiring

- [ ] 2.1 In `plugins/oob/k8s.go`, populate `pool.TFTPFiles` from `subnet.TFTPFiles` when constructing Pools from inline Subnet config at bootstrap. Verify: field is non-nil for a subnet that declares `tftpFiles` in config.
- [ ] 2.2 In `plugins/oob/plugin.go`, before calling `selectTFTPFile`, prefer `pool.TFTPFiles` over `k.tftpFiles` when the pool has a non-empty list. Verify: unit tests cover (a) subnet with tftpFiles — pool list used; (b) subnet without tftpFiles — global list used; (c) both empty — no options 66/67 set.

## 3. Helm chart

- [ ] 3.1 Add `tftpFiles` to the per-subnet example comment in `chart/metaldhcp/values.yaml`. Verify: `helm template` succeeds with and without per-subnet `tftpFiles`.
- [ ] 3.2 Add per-subnet `tftpFiles` rendering in `chart/metaldhcp/templates/configmap.yaml` (inside the `subnets` range, same pattern as the global `tftpFiles` block). Verify: `helm template` with a subnet carrying `tftpFiles` renders the entries under the correct subnet.
