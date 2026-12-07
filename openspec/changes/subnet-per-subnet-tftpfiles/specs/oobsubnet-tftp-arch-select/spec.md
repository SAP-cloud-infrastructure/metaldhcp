# Spec Delta

## MODIFIED Requirements

### Requirement: Per-architecture TFTP file selection via vendor class
_Extends the existing requirement with per-subnet scope._

The system SHALL support an optional `tftpFiles` list on individual subnet entries in
the Helm inline config (`oob.subnets[].tftpFiles`). When a subnet carries a non-empty
`tftpFiles` list, it replaces the global `oob.tftpFiles` for clients matched to that
subnet. Subnets without `tftpFiles` continue to use the global `oob.tftpFiles`.

#### Scenario: Per-subnet tftpFiles used when subnet declares its own list
- **WHEN** a DHCP DISCOVER arrives from a client matched to a subnet that declares
  `tftpFiles: [{vendorClass: "Cisco Systems, Inc.", filename: nxos.py}]`
- **AND** the global `oob.tftpFiles` contains `[{vendorClass: "PXEClient:Arch:00007", filename: ipxe-x64.efi}]`
- **THEN** the OFFER uses the subnet's list — option 67 = `nxos.py` for a Cisco client

#### Scenario: Global tftpFiles used when subnet has no per-subnet list
- **WHEN** a DHCP DISCOVER arrives from a client matched to a subnet with no `tftpFiles`
- **AND** the global `oob.tftpFiles` contains entries
- **THEN** the OFFER uses the global list unchanged

#### Scenario: No options 66/67 when both subnet and global lists are empty
- **WHEN** a subnet has no `tftpFiles` and `oob.tftpFiles` is empty
- **THEN** options 66 and 67 are not set (unchanged from prior behaviour)
