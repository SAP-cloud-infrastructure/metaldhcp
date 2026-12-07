# Spec Delta

## ADDED Requirements

### Requirement: Inline TFTP file delivery via chart values
The system SHALL allow TFTP-served files to be provided as inline content through the
Helm chart value `tftp.bootScripts` (a map of filename to content), rendered into a
ConfigMap and mounted as individual files into the tftpd serving root via `subPath` so
they are added without overriding the directory. File selection is still governed by
`oob.tftpFiles`; DHCP response behaviour is unchanged.

#### Scenario: Inline bootscript is served over TFTP
- **WHEN** `tftp.enabled` is true and `tftp.bootScripts` contains `{ "bootscript.py": "<content>" }`
- **THEN** a ConfigMap carries `bootscript.py` with that content
- **AND** the rendered pod mounts `bootscript.py` as a file in the tftpd `/ipxe` root
- **AND** a TFTP read request for `bootscript.py` returns that content

#### Scenario: Inline file coexists with the baked-in binary
- **WHEN** `tftp.bootScripts` contains one inline entry and `tftp.ipxeFiles` is unset
- **THEN** the `/ipxe` directory is not overridden (no emptyDir mount over it)
- **AND** the baked-in `snponly.efi` and the inline file are both retrievable over TFTP

#### Scenario: Inline and URL-fetched files coexist
- **WHEN** both `tftp.ipxeFiles` (one URL entry) and `tftp.bootScripts` (one inline entry) are set
- **THEN** both files are present in the tftpd `/ipxe` root and are independently retrievable

#### Scenario: No inline bootscripts — unchanged behaviour
- **WHEN** `tftp.bootScripts` is empty or unset
- **THEN** no bootscripts ConfigMap, volume, or mount is rendered, and TFTP serving behaves exactly as before

#### Scenario: TFTP disabled
- **WHEN** `tftp.enabled` is false
- **THEN** the bootscripts ConfigMap/volume/mount are not emitted regardless of `tftp.bootScripts`
