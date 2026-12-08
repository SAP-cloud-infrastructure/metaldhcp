# Tasks

## 1. Config and data model

- [ ] 1.1 Add `Filename string` to `Subnet` in `internal/api/config.go` with yaml tag `filename,omitempty`. Verify: `go build ./...` succeeds.
- [ ] 1.2 Add `Filename string` to `Pool` in `internal/allocator/allocator.go`. Verify: `go build ./...` succeeds.

## 2. Plugin wiring

- [ ] 2.1 In `plugins/oob/k8s.go`, set `pool.Filename` from `subnet.Filename` when constructing Pools from inline Subnet config at bootstrap. Verify: field is non-empty for a subnet that declares `filename` in config.
- [ ] 2.2 In `plugins/oob/plugin.go`, carry the selected pool's `Filename` into an outer-scope local, and in the phase-1 path use it for options 66/67 (stop chain) before the existing global `selectTFTPFile` block. Verify: unit tests cover (a) subnet with `filename` → that file offered regardless of vendor class; (b) subnet without `filename`, global list set → global vendor-class match used; (c) both empty → no options 66/67, chain continues.

## 3. Helm chart

- [ ] 3.1 Add `filename` to the per-subnet example comment in `chart/metaldhcp/values.yaml`. Verify: `helm template` succeeds with and without a per-subnet `filename`.
- [ ] 3.2 Render per-subnet `filename` in `chart/metaldhcp/templates/configmap.yaml` (inside the `subnets` range). Verify: `helm template` with a subnet carrying `filename` emits it under that subnet; absent otherwise. Add/extend a `helm unittest` case.

## 4. Integration smoke test

- [ ] 4.1 In `dev/values.yaml`, give one pool a `filename` override (same vendor class as the global, different file), and add `dev/test-dhcp.py` scenarios: a DISCOVER on the overriding subnet gets the subnet's `filename` (option 67), and a DISCOVER on a subnet without an override gets the global vendor-class filename. Verify: both pass under `make tilt-up`.
