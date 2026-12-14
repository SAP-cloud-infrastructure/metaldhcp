// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package api

import "time"

// DefaultReclaimGrace is the grace period past a dynamic lease's expiry before its address
// may be reclaimed for another client, used when OOBConfig.ReclaimGrace is unset.
const DefaultReclaimGrace = time.Hour

type SubnetLabel struct {
	Key   string `yaml:"key"`
	Value string `yaml:"value"`
}

type StaticLease struct {
	MAC      string `yaml:"mac"`
	ClientId string `yaml:"clientId"`
	IP       string `yaml:"ip"`
	Hostname string `yaml:"hostname,omitempty"`
}

// TFTPFile maps a client vendor class (DHCP option 60) to a bootfile name (option 67).
// VendorClass is matched as a substring of the client's option 60 string. Wrapping it in
// /pattern/ enables a Go regex match instead. An empty VendorClass is a fallback that
// matches any client. First matching entry wins.
//
// Example — multi-arch PXE with substring matching:
//
//	tftpFiles:
//	  - vendorClass: "PXEClient:Arch:00007"   # x86-64 UEFI
//	    filename: ipxe-x64.efi
//	  - vendorClass: "PXEClient:Arch:00014"   # ARM64 UEFI
//	    filename: ipxe-arm64.efi
//	  # clients that match none of the above are passed to the nbp plugin (snponly.efi)
//
// Example — regex to match a specific model range:
//
//	tftpFiles:
//	  - vendorClass: "/VendorX.*(Model-A|Model-B)/"
//	    filename: vendorx-boot.efi
//	  - vendorClass: "/^SwitchVendor/"        # anchored: class must start with this
//	    filename: switch-boot.py
//	  # unmatched clients fall through to nbp
type TFTPFile struct {
	VendorClass string `yaml:"vendorClass,omitempty"`
	Filename    string `yaml:"filename"`
}

// Subnet is an inline pool definition, managed via the deployment pipeline / Helm values. It
// is the config-defined alternative to a synced OOBSubnet CR. At startup, each Subnet is
// bootstrapped to an OOBSubnet CR annotated managed-by: helm; all runtime pool selection then
// uses CRs exclusively.
type Subnet struct {
	CIDR          string        `yaml:"cidr"`
	Gateway       string        `yaml:"gateway"`
	RangeStart    string        `yaml:"rangeStart"`
	RangeEnd      string        `yaml:"rangeEnd"`
	LeaseTime     string        `yaml:"leaseTime"`
	BootURL       string        `yaml:"bootURL"`
	StaticLeases  []StaticLease `yaml:"staticLeases,omitempty"`
	DNSServers    []string      `yaml:"dnsServers,omitempty"`
	Domain        string        `yaml:"domain,omitempty"`
	Mode          string        `yaml:"mode,omitempty"`
	MacList       []string      `yaml:"macList,omitempty"`
	ClientIdList  []string      `yaml:"clientIdList,omitempty"`
	ResponseDelay string        `yaml:"responseDelay,omitempty"` // parsed with time.ParseDuration at bootstrap
}

type OOBConfig struct {
	// ServerIP is the IP address sent as the DHCP server identifier (option 54). It must be
	// reachable by clients and relay agents. When empty, option 54 is not set.
	ServerIP string `yaml:"serverIP,omitempty"`

	// SubnetLabels selects which OOBSubnet CRs count as pools. Ignored when Subnets is set.
	SubnetLabels []SubnetLabel `yaml:"subnetLabels"`

	// Subnets defines pools inline. When non-empty it is authoritative and OOBSubnet CRs are
	// not consulted.
	Subnets []Subnet `yaml:"subnets"`

	// DNSServers is the list of DNS server IPs sent in option 6.
	DNSServers []string `yaml:"dnsServers,omitempty"`

	// Domain is the DNS search domain sent in option 15.
	Domain string `yaml:"domain,omitempty"`

	// NTPServers is the list of NTP server IPs or hostnames sent in option 42.
	NTPServers []string `yaml:"ntpServers,omitempty"`

	// TFTPFiles maps vendor class (option 60) prefixes to bootfile names. When non-empty,
	// the oob plugin sets options 66/67 from the first matching entry (or the fallback entry
	// with no vendorClass) and stops the plugin chain so nbp does not override option 67.
	TFTPFiles []TFTPFile `yaml:"tftpFiles,omitempty"`

	// ReclaimGrace is the grace period past a dynamic lease's expiry before its address may
	// be reclaimed for another client, parsed with time.ParseDuration. Empty uses
	// DefaultReclaimGrace.
	ReclaimGrace string `yaml:"reclaimGrace,omitempty"`

	// PublishStaticLeases controls whether a DHCPLease CR is created for each static lease
	// entry at seed time, without waiting for a DHCP packet. Useful when BMCs are statically
	// configured and will never send DHCP requests but still need to be onboarded via MOO.
	PublishStaticLeases bool `yaml:"publishStaticLeases,omitempty"`

	// ResyncInterval is how often the server re-reads all Subnet CRs to publish Lease CRs for
	// static entries not yet recorded (covers new Subnet CRs and updated static lease lists).
	// Parsed with time.ParseDuration. "0" or empty disables periodic resync.
	// Default when unset: 5m.
	ResyncInterval string `yaml:"resyncInterval,omitempty"`
}
