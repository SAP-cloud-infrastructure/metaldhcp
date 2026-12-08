# Tasks

## 1. API type

- [x] 1.1 Add `RenewedAt *metav1.Time \`json:"renewedAt,omitempty"\`` to `LeaseSpec` in `api/v1alpha1/lease_types.go`, after `LeaseExpiresAt`
- [x] 1.2 Add printcolumn marker after the `Expires` column: `// +kubebuilder:printcolumn:name="Renewed",type=string,JSONPath=`.spec.renewedAt`,priority=1`

## 2. Write logic

- [x] 2.1 In `applyStaticLease` (`plugins/oob/k8s.go`), set `lease.Spec.RenewedAt` to the current time — only on the DHCP REQUEST path (new `renewed bool` param; seed/publish callers pass `false` so a config-seeded static lease keeps an empty `renewedAt`)
- [x] 2.2 In `applyLease` (`plugins/oob/k8s.go`), set `lease.Spec.RenewedAt` to the current time inside the mutate closure (dynamic leases are only written from the REQUEST path)

## 3. Generate & sync

- [x] 3.1 Run `make generate` (updates `zz_generated.deepcopy.go`)
- [x] 3.2 Run `make manifests` (updates `config/crd/bases/dhcp.metal.ironcore.dev_leases.yaml`)
- [x] 3.3 Copy the regenerated Lease CRD into the chart: `cp config/crd/bases/dhcp.metal.ironcore.dev_leases.yaml chart/metaldhcp/crds/` (chart CRDs are kept in sync manually; `publish-chart.yml` copies `chart/metaldhcp/crds/*.yaml` into templates)
- [x] 3.4 Run `make docs` to regenerate `docs/api.md` (auto-generated — do not hand-edit)

## 4. Go unit tests

- [x] 4.1 Extend `plugins/oob/static_lease_test.go` or `plugins/oob/plugin_test.go` to assert `RenewedAt` is set on a static lease REQUEST
- [x] 4.2 Add/extend a dynamic-lease assertion that `RenewedAt` is set on REQUEST

## 5. Tilt DHCP test

- [x] 5.1 Extend `check_lease` in `t_lease_record` (`dev/test-dhcp.py`) to also read `.spec.renewedAt` via kubectl jsonpath and assert it is non-empty — the Lenovo (static) case proves static-lease activity is now observable
- [x] 5.2 Add `t_renewed_at` scenario (`renewed-at`): add a static lease (random MAC, IP outside the dynamic range) to the Subnet CR, DISCOVER to publish it, assert `renewedAt` is empty (with `kubectl get -o wide` output), then REQUEST from that MAC and assert it is set (with output); restores the Subnet CR and deletes the Lease on cleanup

## 6. Verification

- [x] 6.1 Run `make test`
- [x] 6.2 Run `make chart-lint` and `make chart-test` (regression guard; no new chart-unittest case — CRD printcolumns aren't rendered by helm-unittest)
- [x] 6.3 Run `make tilt-test` against the Tilt kind cluster (33 passed, incl. `renewed-at` lifecycle)
- [x] 6.4 Run `openspec validate lease-renewed-at --strict`
