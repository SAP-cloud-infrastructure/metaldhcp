# metaldhcp

A DHCP server for bare-metal out-of-band networks. It is built on the [coredhcp](https://github.com/coredhcp/coredhcp) library — not a fork — and adds a single custom plugin, `oob`, for Kubernetes-native address management.

## The oob plugin

The `oob` plugin handles IPv4 address allocation (DHCPv4 `server4`) and lease persistence:

- **Address pools** come from two sources (mutually exclusive):
  - *Inline subnets* — defined in the plugin config file (`subnets:`), managed by the deployment pipeline or Helm. When present, these are authoritative.
  - *Subnet CRs* — selected by label (`subnetLabels:`), synced into the cluster by a separate operator. Used when no inline subnets are configured.
- **DHCP relay (giaddr)** — when a request arrives via a relay agent (non-zero `giaddr`), the plugin uses `giaddr` for pool selection. Exact-IP assignment within the pool still uses `clientIP`/`requestedIP`.
- **Per-pool boot URL** — each pool can declare a `bootURL`. When set, the server returns it as DHCP option 67 (`BootFileName`) for UEFI HTTP boot or iPXE chain-loading.
- **Static leases** — `staticLeases:` in the config binds a MAC address to a fixed IP and optional hostname, bypassing pool allocation entirely.
- For each successful allocation the plugin writes a `Lease` CR, recording the MAC-to-IP binding, lease expiry, and hostname.
- **MAC vendor lookup** — the server resolves the IEEE OUI prefix of each client MAC to a vendor name (e.g. "Dell", "Hewlett Packard Enterprise", "Lenovo") using an embedded ~500 KB OUI database. The vendor is logged on every DISCOVER, included in Kubernetes Warning events, and stored in the `dhcp.metal.ironcore.dev/vendor` annotation on the `Lease` CR. Visible as the `VENDOR` column in `kubectl get leases -o wide`.

The in-process allocator is seeded from existing `Lease` CRs on startup, so no external IPAM backend is required.

## CRDs

Both resources belong to API group `dhcp.metal.ironcore.dev`, version `v1alpha1`, and are cluster-scoped (like `Node` and `PersistentVolume`):

| Kind | Description |
|------|-------------|
| `Subnet` | Represents an address pool (CIDR, range, gateway, lease time, optional bootURL). |
| `Lease` | Records an active MAC-to-IP binding (MAC, hostname, IP, gateway, lease time, client ID, optional vendor). Created by the oob plugin; `kubectl get leases -o wide` shows the `VENDOR` column. |

CRD manifests are in `config/crd/bases/`.

## Requirements

The following prerequisites are needed to build, run, or develop metaldhcp:

- **Go** 1.21 or later (see `go.mod` for the exact toolchain version)
- **Linux** — DHCP serving requires Linux; the binary compiles on macOS (via a stub in `go.mod`) but cannot bind port 67 and serve DHCP traffic there
- **Kubernetes cluster** — a running cluster (v1.26+) with CRDs installed is required when the `oob` plugin is active; either a kubeconfig or an in-cluster service account must be available
- **Capabilities** — `CAP_NET_BIND_SERVICE` and `CAP_NET_RAW` to bind UDP port 67; in the container image these are granted via `setcap` at build time
- **Docker** (or compatible container runtime) for building and running the container image; the `Dockerfile` and `Dockerfile.dev` are provided at the root
- **kubectl** — to install CRDs (`config/crd/bases/`) and inspect `Subnet` / `Lease` objects
- **Helm 3** — to deploy via the `chart/metaldhcp/` Helm chart
- **make** — to drive the build, code-generation, and test targets (see the `Build` section)
- **controller-gen** and **envtest** — fetched automatically by `make generate` / `make test` via the `hack/` scripts

For the local development environment, additional tools are required:

- **kind** — to run a local Kubernetes cluster
- **Tilt** — to drive the dev loop against the local kind cluster (see [dev/README.md](dev/README.md))

## Build

```sh
make build        # produces bin/metaldhcp
make generate     # regenerate DeepCopy methods (api/...)
make manifests    # regenerate CRD manifests
make test         # generate + manifests + fmt + vet + envtest
```

> **macOS note**: `coredhcp/server` references a Linux-only `sendEthernet` function.
> A temporary `replace` directive in `go.mod` points at `github.com/damyan/coredhcp`,
> which adds a `sendEthernet_darwin.go` stub so the package compiles on macOS.
> Actual DHCP serving still requires Linux. The replace will be removed once a fix
> is merged upstream.

## Run

```sh
# List compiled-in plugins
./bin/metaldhcp -list-plugins

# Start the server
./bin/metaldhcp -config example/config.yaml

# Adjust log verbosity
./bin/metaldhcp -config example/config.yaml -loglevel debug
```

The server requires `CAP_NET_BIND_SERVICE` and `CAP_NET_RAW` to bind port 67. In the container image these capabilities are granted via `setcap` at image build time. Running locally may require `sudo` or the same capabilities.

## Configuration

`example/config.yaml` shows a minimal `server4` setup. The `oob` plugin is configured via a separate file (e.g. `example/oob.yaml`); see the inline comments there for pool source precedence and available fields.

A kubeconfig or in-cluster service account is required when the `oob` plugin is active (it reads/writes Kubernetes objects).

### Pool sources

```yaml
# example/oob.yaml

# Subnet CR label selector — only Subnet CRs carrying ALL listed labels are used as pools.
# Leave empty (the default) to select all Subnet CRs in the namespace.
subnetLabels: []

# Inline pool definitions — when non-empty, these take precedence over Subnet CRs
subnets:
  - cidr: 192.168.10.0/24
    gateway: 192.168.10.1
    rangeStart: 192.168.10.100
    rangeEnd: 192.168.10.200
    leaseTime: 24h
    # bootURL: https://boot-operator.example.com/boot  # UEFI HTTP boot / iPXE chain URL
```

Subnet CRs without the `managed-by: helm` annotation — such as those created by an external operator — are fully supported as pool sources. metaldhcp discovers them at startup, on every incoming DHCP request, and every `resyncInterval` (default: `5m`).

### Static leases

```yaml
staticLeases:
  - mac: "02:aa:bb:cc:dd:03"
    ip: 192.168.10.200
    hostname: bmc-static-01
```

Static leases always return the configured IP regardless of pool or relay hint. The hostname is recorded in the resulting `Lease` CR.

Set `publishStaticLeases: true` (under `oob:` in Helm values) to have metaldhcp create a `Lease` CR for each static lease entry at startup, without waiting for a DHCP request. This is needed when BMCs are statically configured and will never send DHCP requests but still need to be discovered by metal-onboarding-operator.

By default metaldhcp also re-reads all Subnet CRs every 5 minutes (`resyncInterval: 5m`) so that Lease CRs are published for static entries in Subnet CRs that were created or updated after startup — without requiring DHCP traffic or a restart. Set `resyncInterval: "0"` to disable.

## TFTP / PXE boot

When `tftp.enabled` is set in the Helm values, a `tftpd` sidecar runs in the same Pod
as metaldhcp. Because the Pod uses `hostNetwork: true`, both containers share the same
IP, so the DHCP server IP doubles as the TFTP server address. The `nbp` plugin injects
DHCP options 66 (TFTP server name) and 67 (bootfile name) into every response.

The iPXE binary (`snponly.efi`, UEFI network-boot only) is compiled from source during
the Docker build with `DOWNLOAD_PROTO_HTTPS` enabled and DigiCert root CAs embedded,
so it can fetch the boot image over HTTPS from boot-operator. It is baked into the
image at `/ipxe/snponly.efi`. Set `tftp.ipxeFiles` to download different binaries at
Pod startup instead; each entry's `filename` is served from `/ipxe` over TFTP. Pair it
with `oob.tftpFiles` to advertise a per-architecture bootfile (option 67) selected from
the client's vendor class (option 60).

For static, version-controlled content (e.g. a switch zero-touch bootscript), set
`tftp.bootScripts` — a map of `filename` to inline content. Each file is mounted into
`/ipxe` alongside the baked-in binary and served over TFTP, so no external hosting is
needed. Pair with `oob.tftpFiles` the same way to advertise it.

```yaml
tftp:
  enabled: true
  bootScripts:
    bootscript.py: |
      #!/bin/env python
      # ... switch zero-touch provisioning agent ...

oob:
  tftpFiles:
    - vendorClass: "PXEClient:Arch:00000"  # match the booting switch's option 60
      filename: bootscript.py                     # advertised as option 67
```

`vendorClass` is matched as a **substring** of the client's option 60 string, so a short
keyword is enough — no need to enumerate every model suffix. Wrapping the value in
`/pattern/` enables a **Go regex** match instead. First matching entry wins; the entry
with an empty `vendorClass` is a fallback that matches any client.

```yaml
oob:
  tftpFiles:
    # substring: matches any class string that contains "PXEClient:Arch:00007"
    - vendorClass: "PXEClient:Arch:00007"
      filename: ipxe-x64.efi

    # substring: matches any class string that contains "PXEClient:Arch:00014"
    - vendorClass: "PXEClient:Arch:00014"
      filename: ipxe-arm64.efi

    # regex: matches class strings that contain "VendorX" followed by "Model-A" or "Model-B"
    - vendorClass: "/VendorX.*(Model-A|Model-B)/"
      filename: vendorx-boot.efi

    # anchored regex: class string must start with "SwitchVendor"
    - vendorClass: "/^SwitchVendor/"
      filename: switch-boot.py

    # clients matching none of the above fall through to the nbp plugin (snponly.efi)
```

**Firewall requirement**: UDP/69 must be permitted from the OOB subnet to the
LoadBalancer IP. This is a deployment prerequisite and is not enforced by the chart.

## Downstream

A separate metal-onboarding-operator watches `Lease` objects and drives the server onboarding workflow. metaldhcp itself has no onboarding logic.

The `Hostname` field in `Lease` (populated from static lease config or DHCP option 12) is available for downstream consumers such as DNS registration.

## Dev environment

See [dev/README.md](dev/README.md) for the local kind + Tilt setup, DHCP triggering, relay (giaddr) testing, and static lease examples. The Tilt setup renders the Helm chart from `chart/metaldhcp/` with dev overrides from `dev/values.yaml`.

## Contributing

This project is open to feature requests, suggestions, and bug reports via [GitHub issues](https://github.com/SAP-cloud-infrastructure/metaldhcp/issues). Contribution and feedback are encouraged and always welcome. For more information about how to contribute, the project structure, as well as additional contribution information, see our [Contribution Guidelines](CONTRIBUTING.md).

## Code of Conduct

We as members, contributors, and leaders pledge to make participation in our community a harassment-free experience for everyone. By participating in this project, you agree to abide by its [Code of Conduct](https://github.com/SAP/.github/blob/main/CODE_OF_CONDUCT.md) at all times.

## Licensing

Copyright SAP SE or an SAP affiliate company and IronCore contributors. Licensed under the [Apache License 2.0](LICENSE).

[![REUSE status](https://api.reuse.software/badge/github.com/SAP-cloud-infrastructure/metaldhcp)](https://api.reuse.software/info/github.com/SAP-cloud-infrastructure/metaldhcp)