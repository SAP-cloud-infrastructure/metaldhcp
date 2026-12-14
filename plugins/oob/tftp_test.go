// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package oob

import (
	"net"

	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/api"
	"github.com/insomniacslk/dhcp/dhcpv4"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	archX64     = "PXEClient:Arch:00007"
	archARM64   = "PXEClient:Arch:00014"
	classX64Ext = "PXEClient:Arch:00007:UNDI:003000"

	// vendorA / vendorAModel simulate a vendor whose class string includes both a
	// short keyword and a longer model suffix — used to test substring and regex matching.
	vendorA      = "VendorA"
	vendorAModel = "VendorA Corp. Model-FX2"
	vendorARegex = "/VendorA.*FX2/"
)

// discoverRelayWithClass is discoverRelay with option 60 (vendor class identifier) set.
func discoverRelayWithClass(mac net.HardwareAddr, giaddr net.IP, classID string) (*dhcpv4.DHCPv4, *dhcpv4.DHCPv4) {
	req, resp := discoverRelay(mac, giaddr)
	req.Options.Update(dhcpv4.OptClassIdentifier(classID))
	return req, resp
}

// compile is a test helper that compiles api.TFTPFile entries via compileTFTPFiles.
func compile(files ...api.TFTPFile) []tftpFile { return compileTFTPFiles(files) }

var _ = Describe("selectTFTPFile", func() {
	It("returns the filename for an exact vendorClass match", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: archX64, Filename: "ipxe-x64.efi"}), archX64)).To(Equal("ipxe-x64.efi"))
	})

	It("returns the filename when vendorClass is contained in the class ID", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: archX64, Filename: "ipxe-x64.efi"}), classX64Ext)).To(Equal("ipxe-x64.efi"))
	})

	It("returns the filename when vendorClass matches a substring (not a prefix)", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: vendorA, Filename: "vendor.py"}), vendorAModel)).To(Equal("vendor.py"))
	})

	It("returns the filename when a /regex/ vendorClass matches", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: vendorARegex, Filename: "vendor.py"}), vendorAModel)).To(Equal("vendor.py"))
	})

	It("does not match when a /regex/ vendorClass does not match", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/VendorA.*FX3/", Filename: "vendor.py"}), vendorAModel)).To(BeEmpty())
	})

	It("matches with an anchored /^prefix/ regex", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/^PXEClient/", Filename: "ipxe-x64.efi"}), classX64Ext)).To(Equal("ipxe-x64.efi"))
	})

	It("does not match an anchored /^prefix/ regex when classID does not start with it", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/^Arch:00007/", Filename: "ipxe-x64.efi"}), classX64Ext)).To(BeEmpty())
	})

	It("falls back to entry with empty vendorClass when a /regex/ does not match", func() {
		Expect(selectTFTPFile(compile(
			api.TFTPFile{VendorClass: "/VendorA.*FX3/", Filename: "vendor.py"},
			api.TFTPFile{Filename: "fallback.efi"},
		), vendorAModel)).To(Equal("fallback.efi"))
	})

	It("treats an invalid /regex/ as a literal substring after logging a warning", func() {
		// "[invalid" is not valid regex; compileTFTPFiles falls back to inner string as substring
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/[invalid/", Filename: "x.efi"}), "[invalid")).To(Equal("x.efi"))
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/[invalid/", Filename: "x.efi"}), "something else")).To(BeEmpty())
	})

	It("treats a value with only a leading slash as a literal substring", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/notrailing", Filename: "x.efi"}), "/notrailing extra")).To(Equal("x.efi"))
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "/notrailing", Filename: "x.efi"}), "notrailing")).To(BeEmpty())
	})

	It("treats a value with only a trailing slash as a literal substring", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "noleading/", Filename: "x.efi"}), "noleading/ extra")).To(Equal("x.efi"))
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: "noleading/", Filename: "x.efi"}), "noleading")).To(BeEmpty())
	})

	It("falls back to the entry with an empty vendorClass when nothing matches", func() {
		Expect(selectTFTPFile(compile(
			api.TFTPFile{VendorClass: archX64, Filename: "ipxe-x64.efi"},
			api.TFTPFile{Filename: "snponly.efi"},
		), archARM64)).To(Equal("snponly.efi"))
	})

	It("returns empty when nothing matches and there is no fallback", func() {
		Expect(selectTFTPFile(compile(api.TFTPFile{VendorClass: archX64, Filename: "ipxe-x64.efi"}), archARM64)).To(BeEmpty())
	})

	It("returns empty for an empty list", func() {
		Expect(selectTFTPFile(nil, classX64Ext)).To(BeEmpty())
	})

	It("uses the first matching entry when multiple entries could match", func() {
		Expect(selectTFTPFile(compile(
			api.TFTPFile{VendorClass: archX64, Filename: "ipxe-x64.efi"},
			api.TFTPFile{VendorClass: "PXEClient:Arch:0000", Filename: "wrong.efi"},
		), classX64Ext)).To(Equal("ipxe-x64.efi"))
	})
})

var _ = Describe("OOB plugin handler4 tftpFiles selection", func() {
	const (
		cidr     = "10.67.0.0/24"
		gateway  = "10.67.0.1"
		serverIP = "10.67.0.254"
	)
	var gi = net.ParseIP(gateway)

	It("sets options 66/67 and stops the chain on a vendorClass match", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP: serverIP,
			Subnets:  []api.Subnet{{CIDR: cidr, Gateway: gateway}},
			TFTPFiles: []api.TFTPFile{
				{VendorClass: archX64, Filename: "ipxe-x64.efi"},
				{Filename: "snponly.efi"},
			},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, classX64Ext)

		out, stop := h(req, resp)
		Expect(stop).To(BeTrue(), "chain must stop so nbp cannot overwrite option 67")
		Expect(out).NotTo(BeNil())
		Expect(dhcpv4.GetString(dhcpv4.OptionBootfileName, out.Options)).To(Equal("ipxe-x64.efi"))
		Expect(dhcpv4.GetString(dhcpv4.OptionTFTPServerName, out.Options)).To(Equal(serverIP))
	})

	It("selects a distinct file per architecture from a multi-arch config", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP: serverIP,
			Subnets:  []api.Subnet{{CIDR: cidr, Gateway: gateway}},
			TFTPFiles: []api.TFTPFile{
				{VendorClass: archX64, Filename: "ipxe-x64.efi"},
				{VendorClass: archARM64, Filename: "ipxe-arm64.efi"},
				{Filename: "snponly.efi"},
			},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, archARM64+":UNDI:003000")

		out, stop := h(req, resp)
		Expect(stop).To(BeTrue())
		Expect(out).NotTo(BeNil())
		Expect(dhcpv4.GetString(dhcpv4.OptionBootfileName, out.Options)).To(Equal("ipxe-arm64.efi"),
			"ARM64 class must select its own file, not the x64 entry or the fallback")
	})

	It("defers to nbp (continues the chain) without setting 66/67 when no entry matches and no fallback", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP:  serverIP,
			Subnets:   []api.Subnet{{CIDR: cidr, Gateway: gateway}},
			TFTPFiles: []api.TFTPFile{{VendorClass: archX64, Filename: "ipxe-x64.efi"}},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, archARM64)

		out, stop := h(req, resp)
		Expect(stop).To(BeFalse(), "no match and no fallback must defer to nbp, not leave the client without a bootfile")
		Expect(out).NotTo(BeNil())
		Expect(out.Options.Get(dhcpv4.OptionBootfileName)).To(BeEmpty())
		Expect(out.Options.Get(dhcpv4.OptionTFTPServerName)).To(BeEmpty())
	})

	It("uses the fallback entry and stops the chain when no vendorClass matches", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP: serverIP,
			Subnets:  []api.Subnet{{CIDR: cidr, Gateway: gateway}},
			TFTPFiles: []api.TFTPFile{
				{VendorClass: archX64, Filename: "ipxe-x64.efi"},
				{Filename: "snponly.efi"},
			},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, archARM64)

		out, stop := h(req, resp)
		Expect(stop).To(BeTrue(), "an explicit fallback entry is a match — oob owns 66/67 and stops the chain")
		Expect(out).NotTo(BeNil())
		Expect(dhcpv4.GetString(dhcpv4.OptionBootfileName, out.Options)).To(Equal("snponly.efi"))
		Expect(dhcpv4.GetString(dhcpv4.OptionTFTPServerName, out.Options)).To(Equal(serverIP))
	})

	It("does not set 66/67 and continues the chain when tftpFiles is empty", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP: serverIP,
			Subnets:  []api.Subnet{{CIDR: cidr, Gateway: gateway}},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, classX64Ext)

		out, stop := h(req, resp)
		Expect(stop).To(BeFalse(), "nbp must run as before when tftpFiles is empty")
		Expect(out).NotTo(BeNil())
		Expect(out.Options.Get(dhcpv4.OptionBootfileName)).To(BeEmpty())
		Expect(out.Options.Get(dhcpv4.OptionTFTPServerName)).To(BeEmpty())
	})

	It("sets options 66/67 and stops the chain on a /regex/ vendorClass match", func(ctx SpecContext) {
		h := buildPlugin(api.OOBConfig{
			ServerIP: serverIP,
			Subnets:  []api.Subnet{{CIDR: cidr, Gateway: gateway}},
			TFTPFiles: []api.TFTPFile{
				{VendorClass: vendorARegex, Filename: "vendor.py"},
				{Filename: "fallback.efi"},
			},
		})

		mac, err := net.ParseMAC(dellMAC)
		Expect(err).NotTo(HaveOccurred())
		deferDeleteLease(mac)
		req, resp := discoverRelayWithClass(mac, gi, vendorAModel)

		out, stop := h(req, resp)
		Expect(stop).To(BeTrue())
		Expect(out).NotTo(BeNil())
		Expect(dhcpv4.GetString(dhcpv4.OptionBootfileName, out.Options)).To(Equal("vendor.py"))
		Expect(dhcpv4.GetString(dhcpv4.OptionTFTPServerName, out.Options)).To(Equal(serverIP))
	})
})
