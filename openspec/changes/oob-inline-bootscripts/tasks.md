# Tasks

## 1. Chart values

- [x] 1.1 Add `tftp.bootScripts: {}` to `chart/metaldhcp/values.yaml` with a commented example (one `filename: |` block of inline content) and a note that entries are mounted into the tftpd `/ipxe` root via subPath, coexisting with the baked-in binary and `tftp.ipxeFiles`. Verify: `helm template metaldhcp ./chart/metaldhcp` succeeds with `bootScripts` unset.

## 2. ConfigMap

- [x] 2.1 Add `chart/metaldhcp/templates/configmap-bootscripts.yaml`: when `.Values.tftp.bootScripts` is non-empty, render a `<fullname>-bootscripts` ConfigMap with one data key per filename (`{{ $filename }}: | {{ $content | indent 4 }}`), using the chart's namespace/labels helpers. Verify: `helm template` with two bootScripts entries renders a ConfigMap with both keys; absent when the map is empty.

## 3. Deployment wiring

- [x] 3.1 Add a `bootscripts` volume (ConfigMap `<fullname>-bootscripts`), gated on `and .Values.tftp.enabled .Values.tftp.bootScripts`. Leave the existing `fetch-ipxe` init container and `ipxe-override` emptyDir gated on `tftp.ipxeFiles` only (unchanged). Verify: `helm template` shows the bootscripts volume only when bootScripts is set.
- [x] 3.2 On the tftpd container, range over `.Values.tftp.bootScripts` and add one read-only `subPath` volumeMount per filename at `mountPath: /ipxe/<filename>`, `subPath: <filename>`, so each file is laid into `/ipxe` without overriding the directory. Add a `checksum/bootscripts` pod annotation so a content change rolls the pod. Verify: `helm template` for each combination (ipxeFiles only / bootScripts only / both / neither) renders the subPath mounts only when bootScripts is set, and no emptyDir overrides `/ipxe` in the bootScripts-only case.
- [x] 3.3 Confirm `tftp.enabled` still gates the tftpd container and the whole mechanism. Verify: with `tftp.enabled=false` no bootscripts volume/mount/configmap is emitted.

## 4. Validation

- [x] 4.1 `helm lint ./chart/metaldhcp` passes. Render with a dev values file carrying a small bootScript and confirm (a) the ConfigMap holds the content, (b) the tftpd container subPath-mounts it into `/ipxe`. Verify: rendered manifests match expectations; no YAML errors.
- [x] 4.2 Helm chart unit tests (`chart/metaldhcp/tests/bootscripts_test.yaml`, run via `make chart-test` / `helm unittest` and the Chart CI workflow): assert the bootScripts ConfigMap, the per-file `subPath` mount at `/ipxe/<filename>`, the bootscripts volume, and the `checksum/bootscripts` annotation appear only for the right value combinations, and that no `ipxe-override` emptyDir is created in the bootScripts-only case (baked-in binary not shadowed).
- [x] 4.3 Tilt-dev live test (`dev/test-dhcp.py`): `dev/values.yaml` carries an inline `tftp.bootScripts` entry (marked `nxos-test.ipxe`) with a matching `oob.tftpFiles` vendorClass entry; the baked-in `snponly.efi` stays served. New scenarios `tftp-bootscript` (fetch the inline script over TFTP, assert its marker content) and `tftp-bootscript-select` (DISCOVER with option 60 `Arch:00000` yields option 67 = `nxos-test.ipxe`); the existing `tftp-fetch` still fetches the baked-in `snponly.efi`, proving coexistence. Run with `make tilt-up` then `make tilt-test TESTS=tftp`.
- [x] 4.4 The tftpd serving-from-root behaviour the feature relies on is already covered by Go unit tests (`cmd/tftpd/main_test.go`: `TestReadHandler_ServesFile`); bootScripts adds no Go code, so no new Go tests are needed.
