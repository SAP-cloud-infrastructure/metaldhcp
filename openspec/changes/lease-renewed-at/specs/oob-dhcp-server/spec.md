# Spec Delta

## MODIFIED Requirements

### Requirement: DHCPLease CR written per lease
The system SHALL create or update a `DHCPLease` CR (group `dhcp.metal.ironcore.dev`) on
every successful address assignment, recording `macAddress`, `ip`, `subnet`, `gateway`,
`leaseTime`, `clientID`, and `renewedAt`. The system SHALL set `renewedAt` only when the
write is driven by a DHCP REQUEST, not when a static lease is seeded from configuration.

#### Scenario: New lease
- **WHEN** an IP is allocated to a MAC address for the first time
- **THEN** a `DHCPLease` CR named after the normalized MAC is created with the assigned IP, lease time, client ID, and `renewedAt` set to the time of the request

#### Scenario: Re-lease (same MAC)
- **WHEN** a MAC address with an existing `DHCPLease` sends a new request
- **THEN** the server assigns the same IP and patches the existing `DHCPLease` (no duplicate CRs are created), advancing `renewedAt` to the time of the new request

#### Scenario: Static lease seeded from config has no renewedAt
- **WHEN** a static lease CR is created by seeding from configuration and no DHCP REQUEST has yet renewed it
- **THEN** its `DHCPLease` CR has an empty `renewedAt`

#### Scenario: Static lease renewal is observable
- **WHEN** a BMC with a seeded static lease sends a REQUEST
- **THEN** the static lease's `DHCPLease` CR has its `renewedAt` set to that request's time, so an operator can distinguish an actively used static lease from a dormant one

#### Scenario: renewedAt shown in wide output
- **WHEN** an operator runs `kubectl get lease -o wide`
- **THEN** a `Renewed` column follows the `Expires` column and shows each lease's `renewedAt`
