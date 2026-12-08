# Design

## Context

The oob plugin holds a global `tftpFiles []api.TFTPFile` on `K8sClient`, loaded from
`OOBConfig.TFTPFiles`. In phase 1 the handler calls `selectTFTPFile(k.tftpFiles, classID)`
to pick option 67 by vendor class. The `*allocator.Pool` selected for a client carries the
subnet's allocation and filter fields but no TFTP information. The handler's option-67
block runs in outer scope, after the branch where `pool` is selected, so per-subnet values
are carried out through outer-scope locals (as `subnetDNS`, `responseDelay`, and
`subnetMask` already are).

## Goals / Non-Goals

**Goals:**
- Let a subnet force a single bootfile for all its phase-1 clients, overriding the global
  vendor-class selection.
- Zero behaviour change when a subnet sets no `filename`.

**Non-Goals:**
- Per-vendor-class selection *within* a subnet. If a subnet needs that, distinct vendor
  classes already distinguish clients via the global `oob.tftpFiles` list — the per-subnet
  override is specifically for the same-vendor-different-subnet case.
- OOBSubnet CRD changes — this targets the Helm inline config path only; the CRD field can
  follow separately. CR-managed subnets keep an empty `filename` and use the global list.
- Delivering the file content — `tftp.bootScripts` / `tftp.ipxeFiles` already place files
  in `/ipxe`. This change only decides which one a subnet's clients are told to boot.

## Decisions

### 1. Scalar `filename`, not a per-subnet list

A subnet override is a single bootfile for that subnet, so a scalar is the right shape —
not a second `tftpFiles` list. The switch subnets this targets are vendor-homogeneous, so
there is nothing for a per-subnet list to disambiguate. The global `oob.tftpFiles` list
remains the mechanism for distinguishing *different* vendors.

### 2. Pool carries `Filename`

`allocator.Pool` is the runtime representation of a subnet. Adding `Filename` keeps it with
the other per-subnet fields (Mode, MacList, …) and avoids a separate lookup at request
time.

### 3. Precedence: subnet filename, then global vendor-class match

In phase 1, carry the selected pool's `Filename` into an outer-scope local. Then:

```go
switch {
case subnetBootFile != "":
    // subnet override: unconditional for this subnet
    resp.Options.Update(dhcpv4.OptTFTPServerName(k.serverIP.String()))
    resp.Options.Update(dhcpv4.OptBootFileName(subnetBootFile))
    return resp, true
case len(k.tftpFiles) > 0:
    // existing global vendor-class selection, unchanged
    filename := selectTFTPFile(k.tftpFiles, classID)
    ...
    return resp, true
}
return resp, false
```

`selectTFTPFile` itself is unchanged. The subnet override is unconditional — it does not
consult option 60 — because the intent is "every client in this subnet boots this file."

## Data model

```go
// internal/api/config.go — add to Subnet:
Filename string `yaml:"filename,omitempty"`

// internal/allocator/allocator.go — add to Pool:
Filename string
```

## Helm chart

```yaml
# values.yaml — subnet example:
subnets:
  - cidr: 10.114.236.0/24
    gateway: 10.114.236.1
    mode: allow
    filename: foo.py        # overrides the global oob.tftpFiles selection for this subnet

# configmap.yaml — per-subnet filename rendering (inside the subnets range):
{{- if .filename }}
filename: {{ .filename | quote }}
{{- end }}
```
