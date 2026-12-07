# Proposal

## Why

Switch zero-touch provisioning requires the DHCP server to serve a vendor bootscript
(e.g. `bootscript.py`, a few-hundred-line agent the switch fetches over TFTP and
executes). The legacy dnsmasq deployment carries this script inline in its Helm values
(a ConfigMap mounted into the TFTP root). metaldhcp currently delivers TFTP files only
via `tftp.ipxeFiles`, which fetches each file from a URL at pod startup (`wget` into the
shared `/ipxe` volume). There is no way to provide a bootscript's content inline, so
migrating switch provisioning off dnsmasq would require first hosting the script at a
reachable URL — extra moving parts for what is static, version-controlled content.

Allowing the script to be pasted into the chart values (as dnsmasq does) removes that
dependency and lets a region migrate switch provisioning with values alone.

## What Changes

- Add `tftp.bootScripts` to the Helm chart: a map of `filename -> content`. Each entry is
  rendered into a ConfigMap and mounted as an individual file into the tftpd `/ipxe` root
  via `subPath`, so `tftpd` serves it exactly like the baked-in binary.
- Inline scripts coexist, not override: a `subPath` mount lays each file into `/ipxe`
  without hiding the baked-in `snponly.efi` or any `tftp.ipxeFiles`-fetched files. Both
  mechanisms can be set together. When neither is set, behaviour is unchanged.
- No DHCP/plugin logic changes. Serving is still gated by `tftp.enabled`, and which
  client gets which file is still governed by `oob.tftpFiles` (option 60 -> option 67).
  This change only adds an inline delivery path for the file content.

## Capabilities

### Modified Capabilities

- `oob-dhcp-server`: adds an inline-content TFTP file delivery path (ConfigMap-mounted)
  alongside the existing URL-fetch path, without changing DHCP response behaviour.

## Impact

- `chart/metaldhcp/templates/configmap-bootscripts.yaml` (new): render a ConfigMap from
  `.Values.tftp.bootScripts` (one data key per filename) when the map is non-empty.
- `chart/metaldhcp/templates/deployment.yaml`: add a `bootscripts` ConfigMap volume and,
  on the tftpd container, one read-only `subPath` volumeMount per filename at
  `/ipxe/<filename>` (gated on `tftp.bootScripts`). A `checksum/bootscripts` pod
  annotation rolls the pod when the content changes. The existing `tftp.ipxeFiles` init
  container and emptyDir are left unchanged.
- `chart/metaldhcp/values.yaml`: add `tftp.bootScripts: {}` with a commented example.

## Out of Scope

- The switch bootscript content itself and the region values that use it (belongs in the
  consuming config repo, not this chart).
- Determining the switches' option-60 vendor class for `oob.tftpFiles` matching.
- Any change to the DHCP option 60/66/67 selection logic (that is
  `oobsubnet-tftp-arch-select`).
