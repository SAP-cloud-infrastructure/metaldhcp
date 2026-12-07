# Design

## Context

tftpd serves files from `/ipxe` (`--root=/ipxe`). Today `/ipxe` is an `emptyDir`
populated only when `tftp.ipxeFiles` is set: a `fetch-ipxe` init container runs
`wget -O /ipxe/<filename> <url>` per entry. The baked-in image also ships a default
binary. There is no inline-content path.

The legacy dnsmasq chart solves the same problem with a `bootScripts` map →
`metal-bootscripts` ConfigMap → `subPath` mounts into `/shared/tftpboot/<filename>`.

## Goals

- Provide file content inline via chart values, no external hosting.
- Coexist with the baked-in `/ipxe/snponly.efi` and with `tftp.ipxeFiles` — inline
  scripts are *added* to the `/ipxe` root, not an override of it.
- No behaviour change when `tftp.bootScripts` is empty.

## Decision

Render `.Values.tftp.bootScripts` (map filename→content) into a
`<fullname>-bootscripts` ConfigMap, then mount each entry as an individual file into the
tftpd `/ipxe` root via `subPath`:

```
{{- range $filename, $_ := .Values.tftp.bootScripts }}
- name: bootscripts
  mountPath: /ipxe/{{ $filename }}
  subPath: {{ $filename }}
  readOnly: true
{{- end }}
```

Two mounting options were considered:

- **A — subPath mount each file directly into `/ipxe`** (dnsmasq style). A subPath mount
  overlays an individual file onto the existing directory without hiding its siblings, so
  the baked-in `/ipxe/snponly.efi` and any `ipxeFiles`-fetched files stay visible. Its
  only cost is that subPath mounts don't track ConfigMap updates — a content change needs
  a pod restart, which the `checksum/bootscripts` annotation triggers on `helm upgrade`.
  **Chosen** — coexistence with the baked-in binary is a hard requirement.
- **B — mount the ConfigMap at `/bootscripts` and copy into an `/ipxe` emptyDir in an
  init step.** Rejected: the emptyDir mount *overrides* the whole `/ipxe` directory,
  hiding the baked-in `snponly.efi`. The main image is distroless (no shell) so the
  emptyDir can't be seeded from the baked-in dir. This would force operators to re-supply
  the baked-in binary whenever they add an inline script.

`tftp.ipxeFiles` is unchanged: it keeps its own `fetch-ipxe` init container and
`ipxe-override` emptyDir (gated on `ipxeFiles`). When both are set the emptyDir is mounted
at `/ipxe` and the bootScript subPaths are layered on top of it — a supported nested
mount. (In that case the emptyDir does hide the baked-in binary, but that is the
pre-existing `ipxeFiles` override semantics, not a bootScripts effect.)

## Risks / Trade-offs

- ConfigMap size limit (~1 MiB) — fine for scripts like `bootscript.py` (~KBs).
- subPath mounts don't receive ConfigMap updates: a content edit needs a pod restart. The
  `checksum/bootscripts` pod annotation (sha256 of the rendered ConfigMap) makes a
  `helm upgrade` that changes content roll the pod automatically; a direct `kubectl edit`
  of the ConfigMap still needs a manual restart. Acceptable for static provisioning scripts.
- A bootScript filename that collides with a baked-in or `ipxeFiles` filename: the subPath
  mount wins for that exact name (it overlays that one file); other files are untouched.

## Migration

Purely additive and opt-in. Existing deployments (no `tftp.bootScripts`) are unaffected.
