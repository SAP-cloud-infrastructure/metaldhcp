# Design

## Context

The oob plugin already holds a global `tftpFiles []api.TFTPFile` on `K8sClient`, loaded
from `OOBConfig.TFTPFiles`. When a request arrives, `selectTFTPFile` is called against
this global list. The pool selected for the client (a `*allocator.Pool`) currently carries
no TFTP file information — it only holds the allocation and filter fields.

## Goals / Non-Goals

**Goals:**
- Allow individual subnets to declare their own `tftpFiles` list that takes precedence
  over the global one for clients in that subnet.
- Zero behaviour change when a subnet has no `tftpFiles` (global list applies as before).

**Non-Goals:**
- OOBSubnet CRD changes — this feature targets the Helm inline config path only. The CRD
  path can follow in a separate spec if needed.
- Merging or appending per-subnet and global lists — per-subnet replaces global entirely
  when non-empty.

## Decisions

### 1. Per-subnet replaces global (no merge)

When `subnet.tftpFiles` is non-empty, it is the complete list for that subnet. The global
`oob.tftpFiles` is ignored. This keeps the selection logic simple and predictable: an
operator who sets per-subnet files gets exactly what they configured.

### 2. Pool carries TFTPFiles

`allocator.Pool` is the runtime representation of a subnet. Adding `TFTPFiles` there
keeps the data co-located with the other per-subnet fields (Mode, MacList, etc.) and
avoids a separate lookup at request time.

### 3. Plugin selection: prefer pool, fall back to global

```go
files := k.tftpFiles          // global
if len(pool.TFTPFiles) > 0 {
    files = pool.TFTPFiles    // subnet override
}
if len(files) > 0 {
    filename := selectTFTPFile(files, classID)
    ...
}
```

This requires no change to `selectTFTPFile` itself.

## Data model

```go
// internal/api/config.go — add to Subnet:
TFTPFiles []TFTPFile `yaml:"tftpFiles,omitempty"`

// internal/allocator/allocator.go — add to Pool:
TFTPFiles []api.TFTPFile
```

## Conversion (k8s.go)

In `selectPools` (Subnet CR → Pool), copy the per-subnet `tftpFiles` from the inline
config when seeding pools at bootstrap. The CRD path does not expose `tftpFiles` on
`OOBSubnet.Spec` yet, so the Pool field stays empty for CR-managed subnets and falls
back to the global.

```go
pools = append(pools, allocator.Pool{
    ...
    TFTPFiles: subnet.TFTPFiles,  // from api.Subnet inline config
})
```

## Helm chart

```yaml
# values.yaml example addition to subnets:
subnets:
  - cidr: 10.114.235.0/24
    gateway: 10.114.235.1
    ...
    tftpFiles:
      - vendorClass: "Cisco Systems, Inc."
        filename: nxos.py

# configmap.yaml — per-subnet tftpFiles rendering:
{{- with .tftpFiles }}
tftpFiles:
  {{- range . }}
  - filename: {{ .filename | quote }}
    {{- if .vendorClass }}
    vendorClass: {{ .vendorClass | quote }}
    {{- end }}
  {{- end }}
{{- end }}
```
