# API Reference

## Packages
- [dhcp.metal.ironcore.dev/v1alpha1](#dhcpmetalironcoredevv1alpha1)


## dhcp.metal.ironcore.dev/v1alpha1


### Resource Types
- [Lease](#lease)
- [LeaseList](#leaselist)
- [Subnet](#subnet)
- [SubnetList](#subnetlist)



#### Lease



Lease records an IPv4 lease issued by metaldhcp. It is the durable allocation
ledger (the oob plugin rebuilds its in-memory allocator from these on startup) and
the event that triggers the onboarding flow in the onboarding operator. metaldhcp
owns these objects; the object name is the normalized MAC (e.g. "3cecefaabbcc") so
re-leases patch the same object.



_Appears in:_
- [LeaseList](#leaselist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dhcp.metal.ironcore.dev/v1alpha1` | | |
| `kind` _string_ | `Lease` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  | Optional: \{\} <br /> |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  | Optional: \{\} <br /> |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[LeaseSpec](#leasespec)_ |  |  |  |


#### LeaseList









| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dhcp.metal.ironcore.dev/v1alpha1` | | |
| `kind` _string_ | `LeaseList` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  | Optional: \{\} <br /> |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  | Optional: \{\} <br /> |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[Lease](#lease) array_ |  |  |  |


#### LeaseSpec







_Appears in:_
- [Lease](#lease)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `macAddress` _string_ |  |  | Required: \{\} <br /> |
| `ip` _string_ |  |  | Required: \{\} <br /> |
| `gateway` _string_ | Gateway is the pool gateway for the assigned address. |  |  |
| `subnet` _string_ | Subnet is the pool subnet CIDR for the assigned address (e.g. "10.219.0.96/27"). |  |  |
| `leaseTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#duration-v1-meta)_ | LeaseTime is the lease duration offered for this address. Updated on re-lease. |  |  |
| `clientID` _string_ | ClientID is the DHCPv4 client identifier (option 61) from the request, if present. |  |  |
| `hostname` _string_ | Hostname is the client hostname, either from option 12 in the request or from a<br />static lease config entry. |  |  |
| `leaseExpiresAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#time-v1-meta)_ | LeaseExpiresAt is the absolute time at which this lease expires (now + leaseTime at<br />the moment the offer was sent). Updated on every re-lease. |  |  |
| `renewedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#time-v1-meta)_ | RenewedAt is the time of the most recent DHCP REQUEST that wrote this lease. Updated<br />on every re-lease, including static leases (which carry no leaseExpiresAt), so an<br />active lease can be told apart from a dormant one. |  |  |


#### StaticLease



StaticLease pins a client to a fixed IP within the subnet, bypassing dynamic allocation.
Exactly one of MAC or ClientId must be set; the admission webhook enforces this.



_Appears in:_
- [SubnetSpec](#subnetspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mac` _string_ | MAC is the hardware address of the client, e.g. "00:11:22:33:44:55".<br />Mutually exclusive with ClientId. |  | Pattern: `^([0-9a-fA-F]\{2\}:)\{5\}[0-9a-fA-F]\{2\}$` <br /> |
| `clientId` _string_ | ClientId is the DHCP client identifier (option 61) that maps to this lease.<br />Either a plain ASCII string (e.g. "FDO284108U1") or a lowercase hex string<br />(e.g. "46444f3238343130385531"); both are accepted and compared after hex-encoding.<br />Mutually exclusive with MAC. |  |  |
| `ip` _string_ | IP is the fixed IPv4 address to offer to this client. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `hostname` _string_ | Hostname is the optional hostname to include in the DHCP offer (option 12). |  |  |


#### Subnet



Subnet defines an IPv4 pool for out-of-band / BMC management ports. Each
instance selects subnets by label, allocates addresses from them, and optionally
filters by MAC allowlist or delays offers to let other instances respond first.



_Appears in:_
- [SubnetList](#subnetlist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dhcp.metal.ironcore.dev/v1alpha1` | | |
| `kind` _string_ | `Subnet` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  | Optional: \{\} <br /> |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  | Optional: \{\} <br /> |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[SubnetSpec](#subnetspec)_ |  |  |  |


#### SubnetList









| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dhcp.metal.ironcore.dev/v1alpha1` | | |
| `kind` _string_ | `SubnetList` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  | Optional: \{\} <br /> |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  | Optional: \{\} <br /> |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[Subnet](#subnet) array_ |  |  |  |


#### SubnetSpec







_Appears in:_
- [Subnet](#subnet)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `cidr` _string_ | CIDR is the IPv4 network from which addresses are allocated, e.g. "10.0.1.0/24". |  | Required: \{\} <br /> |
| `gateway` _string_ | Gateway, when set, is excluded from allocation and offered as the router. |  |  |
| `leaseTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#duration-v1-meta)_ | LeaseTime is the default lease duration for addresses from this subnet. When<br />unset the server-wide lease_time plugin value applies. |  |  |
| `rangeStart` _string_ | RangeStart and RangeEnd optionally narrow allocation to a window within CIDR<br />(inclusive). When unset the whole usable host range is used. |  |  |
| `rangeEnd` _string_ |  |  |  |
| `bootURL` _string_ | BootURL, when set, is sent as the DHCP boot file URL (BootFileName field) in<br />the offer/ack. Used for per-pool UEFI HTTP boot or iPXE chain-loading. |  |  |
| `staticLeases` _[StaticLease](#staticlease) array_ | StaticLeases pins specific MACs to fixed IPs within this subnet, bypassing dynamic allocation. |  |  |
| `dnsServers` _string array_ | DNSServers overrides the global DNS server list (option 6) for clients in this subnet.<br />When empty the global dnsServers value applies. |  |  |
| `domain` _string_ | Domain overrides the global DNS search domain (option 15) for clients in this subnet.<br />When empty the global domain value applies. |  |  |
| `mode` _string_ | Mode selects the MAC filter posture: allowAll serves every MAC (macList ignored),<br />allow serves only MACs in macList (empty => serve nobody), deny serves every MAC<br />except those in macList. | allowAll | Enum: [allowAll allow deny] <br /> |
| `macList` _string array_ | MacList is the MAC set the filter mode operates on. Entries may be colon-, dash-, or<br />separator-free, any case; they are normalized before matching. Ignored when Mode is<br />allowAll. |  | Optional: \{\} <br /> |
| `clientIdList` _string array_ | ClientIdList is the DHCP client-identifier set (option 61) the filter mode operates on.<br />Each entry is either a plain ASCII string (e.g. "FDO284108U1") or a lowercase hex string<br />(e.g. "46444f3238343130385531"); both are accepted and compared after hex-encoding.<br />A client is matched when its MAC is in MacList OR its client ID is in ClientIdList.<br />Ignored when Mode is allowAll. |  | Optional: \{\} <br /> |
| `responseDelay` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.30/#duration-v1-meta)_ | ResponseDelay, when non-zero, delays the DHCP offer by the given duration.<br />Use on catch-all / fallback instances so that instances with a tighter filter<br />can win the race on shared BMC subnets. |  | Optional: \{\} <br /> |


