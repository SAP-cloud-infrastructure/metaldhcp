# Spec Delta

## MODIFIED Requirements

### Requirement: Per-architecture TFTP file selection via vendor class
_Extends the existing requirement with a per-subnet bootfile override._

The system SHALL support an optional `filename` scalar on individual subnet entries in the
Helm inline config (`oob.subnets[].filename`). When a subnet sets `filename`, the system
SHALL offer that bootfile (option 67) to every phase-1 client in that subnet, overriding
the global `oob.tftpFiles` vendor-class selection. Subnets without `filename` continue to
use the global `oob.tftpFiles` selection.

#### Scenario: Per-subnet filename overrides the global vendor-class match
- **WHEN** a DHCP DISCOVER arrives from a client in a subnet that sets `filename: foo.py`
- **AND** the global `oob.tftpFiles` maps the client's vendor class to `nxos.py`
- **THEN** the OFFER sets option 67 to `foo.py` and option 66 to the configured server IP

#### Scenario: Same vendor class, different file per subnet
- **WHEN** two subnets both receive clients sending vendor class `Cisco Systems, Inc.`
- **AND** one subnet sets no `filename` and the other sets `filename: foo.py`
- **THEN** a client in the first subnet is offered the global Cisco match (e.g. `nxos.py`) and a client in the second is offered `foo.py`

#### Scenario: Global tftpFiles used when subnet has no filename
- **WHEN** a DHCP DISCOVER arrives from a client in a subnet with no `filename`
- **AND** the global `oob.tftpFiles` contains a matching entry
- **THEN** the OFFER uses the global vendor-class selection, unchanged

#### Scenario: No options 66/67 when subnet has no filename and the global list is empty
- **WHEN** a subnet has no `filename` and `oob.tftpFiles` is empty
- **THEN** options 66 and 67 are not set (unchanged from prior behaviour)
