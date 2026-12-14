// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package oob

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/api"
	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/helper"
	"github.com/coredhcp/coredhcp/handler"
	"github.com/coredhcp/coredhcp/logger"
	"github.com/coredhcp/coredhcp/plugins"
	ouipkg "github.com/endobit/oui"
	"github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv6"
	"gopkg.in/yaml.v3"
)

var log = logger.GetLogger("plugins/oob")

// vendorLookup enables IEEE OUI vendor enrichment. Set via EnableVendorLookup before
// the first DHCP request arrives.
var vendorLookup bool

// EnableVendorLookup switches on MAC-to-vendor lookup for log lines, events, and
// Lease annotations. Uses ~500 KB of embedded OUI data; off by default.
func EnableVendorLookup() { vendorLookup = true }

// vendorTag returns " (vendor)" when v is non-empty, "" otherwise.
func vendorTag(v string) string {
	if v == "" {
		return ""
	}
	return " (" + v + ")"
}

var Plugin = plugins.Plugin{
	Name:   "oob",
	Setup4: setup4,
	Setup6: setup6,
}

// args[0] = path to config file
func parseArgs(args ...string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("exactly one argument must be passed to the plugin, got %d", len(args))
	}
	return args[0], nil
}

func loadConfig(args ...string) (*api.OOBConfig, error) {
	path, err := parseArgs(args...)
	if err != nil {
		return nil, fmt.Errorf("invalid configuration: %v", err)
	}

	log.Debugf("Reading config file %s", path)
	configData, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %v", err)
	}

	config := &api.OOBConfig{}
	if err = yaml.Unmarshal(configData, config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %v", err)
	}
	return config, nil
}

func setup4(args ...string) (handler.Handler4, error) {
	oobConfig, err := loadConfig(args...)
	if err != nil {
		return nil, err
	}

	client, err := NewK8sClient(context.Background(), oobConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create k8s client: %w", err)
	}

	log.Print("Loaded oob plugin for DHCPv4.")
	return client.handler4, nil
}

// setup6 registers the plugin for DHCPv6 but OOB allocation is IPv4-only; handler6 is a
// pass-through so a mixed config does not fail to load.
func setup6(args ...string) (handler.Handler6, error) {
	if _, err := loadConfig(args...); err != nil {
		return nil, err
	}
	log.Print("Loaded oob plugin for DHCPv6 (pass-through; IPv4-only allocation).")
	return handler6, nil
}

func handler6(req, resp dhcpv6.DHCPv6) (dhcpv6.DHCPv6, bool) {
	return resp, false
}

func (k *K8sClient) handler4(req, resp *dhcpv4.DHCPv4) (*dhcpv4.DHCPv4, bool) {
	if req == nil {
		log.Error("Received nil IPv4 request")
		return nil, true
	}

	mac := req.ClientHWAddr
	clientIP := req.ClientIPAddr
	requestedIP := dhcpv4.GetIP(dhcpv4.OptionRequestedIPAddress, req.Options)
	giaddr := req.GatewayIPAddr

	var vendor string
	if vendorLookup {
		vendor = ouipkg.VendorFromMAC(mac)
	}
	classID := req.ClassIdentifier()
	var classTag string
	if classID != "" {
		classTag = " class=" + classID
	}
	log.Infof("→ %s mac=%s%s%s giaddr=%s ciaddr=%s", req.MessageType(), mac, vendorTag(vendor), classTag, giaddr, clientIP)

	// poolHint selects which subnet pool to allocate from.
	// allocHint + exactIP control whether a specific address is honored.
	var poolHint, allocHint net.IP
	var exactIP bool

	if giaddr != nil && !giaddr.IsUnspecified() {
		// Relayed packet: giaddr is on the client's subnet — use it for pool selection.
		// The client's own address hints still drive exact-IP allocation within that pool.
		poolHint = giaddr
		if resp.ServerIPAddr != nil && !resp.ServerIPAddr.IsUnspecified() && poolHint.Equal(resp.ServerIPAddr) {
			// giaddr points back at the DHCP server itself — relay agent misconfigured.
			err := &allocationError{
				reason: "RelayMisconfigured",
				err:    fmt.Errorf("giaddr %s equals server address; relay agent misconfigured", giaddr),
			}
			log.Infof("← DROP %s mac=%s%s%s: %s", req.MessageType(), mac, vendorTag(vendor), classTag, err)
			k.emitEvent(mac, giaddr, vendor, err)
			return nil, true
		}
		switch {
		case clientIP != nil && !clientIP.IsUnspecified():
			exactIP = true
			allocHint = clientIP
		case requestedIP != nil && !requestedIP.IsUnspecified():
			exactIP = true
			allocHint = requestedIP
		}
	} else {
		// Direct packet (giaddr=0.0.0.0): relay agent required.
		err := &allocationError{
			reason: "NoRelayAddress",
			err:    fmt.Errorf("no relay agent (giaddr=0.0.0.0); configure a relay agent for this subnet"),
		}
		log.Infof("← DROP %s mac=%s%s%s: %s", req.MessageType(), mac, vendorTag(vendor), classTag, err)
		k.emitEvent(mac, giaddr, vendor, err)
		return nil, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	macKey := helper.NormalizeMAC(mac)
	clientID := clientIdentifier(req)

	var leaseIP net.IP
	var gateway, bootURL, hostname string
	var poolLeaseTime time.Duration
	var subnetDNS []net.IP
	var subnetDomain string
	var responseDelay time.Duration
	var subnetMask net.IPMask
	var isStaticLease bool

	if entry, ok := k.lookupStaticLease(macKey, clientID); ok {
		isStaticLease = true
		leaseIP, gateway, bootURL, hostname = entry.ip, entry.gateway, entry.bootURL, entry.hostname
		subnetDNS, subnetDomain = entry.dnsServers, entry.domain
		// Static already in memory from a prior request; call selectPool only for the mask.
		if p, err := k.selectPool(ctx, poolHint); err == nil {
			subnetMask = cidrMask(p.CIDR)
		}
		ones, _ := subnetMask.Size()
		log.Debugf("Static lease for MAC %s → %s/%d", mac, leaseIP, ones)
	} else {
		// Select pool once: used for the MAC filter and later for DNS/domain/responseDelay.
		pool, poolErr := k.selectPool(ctx, poolHint)
		if poolErr != nil {
			log.Infof("← DROP %s mac=%s%s%s: %s", req.MessageType(), mac, vendorTag(vendor), classTag, poolErr)
			k.emitEvent(mac, giaddr, vendor, poolErr)
			return nil, true
		}
		subnetMask = cidrMask(pool.CIDR)

		// selectPool/oobSubnetPools may have seeded CR-based static leases; re-check before
		// the MAC filter so statically configured MACs always bypass the allowlist.
		if entry, ok := k.lookupStaticLease(macKey, clientID); ok {
			isStaticLease = true
			leaseIP, gateway, bootURL, hostname = entry.ip, entry.gateway, entry.bootURL, entry.hostname
			subnetDNS, subnetDomain = entry.dnsServers, entry.domain
		} else {
			// MAC/clientId filter by mode. macList entries are normalized before matching.
			// A client is matched when its MAC is in macList OR its clientId is in clientIdList.
			switch pool.Mode {
			case "allow":
				macMatch := slices.ContainsFunc(pool.MacList, func(m string) bool { return helper.NormalizeMACString(m) == macKey })
				cidMatch := clientID != "" && slices.ContainsFunc(pool.ClientIdList, func(configured string) bool {
					return normalizeClientID(clientID) == normalizeClientID(configured)
				})
				if !macMatch && !cidMatch {
					log.Infof("← DROP %s mac=%s clientId=%s: not in macList/clientIdList for subnet %s (allow)", req.MessageType(), mac, clientIDForLog(clientID), pool.CIDR)
					return nil, true
				}
			case "deny":
				macMatch := slices.ContainsFunc(pool.MacList, func(m string) bool { return helper.NormalizeMACString(m) == macKey })
				cidMatch := clientID != "" && slices.ContainsFunc(pool.ClientIdList, func(configured string) bool {
					return normalizeClientID(clientID) == normalizeClientID(configured)
				})
				if macMatch || cidMatch {
					log.Infof("← DROP %s mac=%s clientId=%s: in macList/clientIdList for subnet %s (deny)", req.MessageType(), mac, clientIDForLog(clientID), pool.CIDR)
					return nil, true
				}
			}

			responseDelay = pool.ResponseDelay

			log.Debugf("Allocating for MAC %s (pool hint %s, alloc hint %s, exact %t)",
				mac, poolHint, allocHint, exactIP)
			var err error
			leaseIP, gateway, bootURL, poolLeaseTime, err = k.getIP(ctx, poolHint, mac, allocHint, exactIP)
			if err != nil {
				log.Infof("← DROP %s mac=%s%s: %s", req.MessageType(), mac, vendorTag(vendor), err)
				k.emitEvent(mac, giaddr, vendor, err)
				return nil, true
			}
			hostname = requestHostname(req)
			// getIP may have seeded additional CR-based statics; re-check so their hostname,
			// gateway, and bootURL are used even on the first request.
			if entry, ok := k.lookupStaticLease(macKey, clientID); ok {
				subnetDNS, subnetDomain = entry.dnsServers, entry.domain
				poolLeaseTime = 0
				responseDelay = 0 // static leases bypass pool delays
			} else {
				subnetDNS, subnetDomain = pool.DNSServers, pool.Domain
			}
		}
	}

	leaseTime := resp.IPAddressLeaseTime(0)
	if poolLeaseTime > 0 {
		leaseTime = poolLeaseTime
		resp.Options.Update(dhcpv4.OptIPAddressLeaseTime(poolLeaseTime))
	}

	resp.YourIPAddr = leaseIP
	if subnetMask != nil {
		resp.Options.Update(dhcpv4.OptSubnetMask(subnetMask))
	}
	if k.serverIP != nil {
		resp.Options.Update(dhcpv4.OptServerIdentifier(k.serverIP))
	}
	if gw := net.ParseIP(gateway); gw != nil {
		resp.Options.Update(dhcpv4.OptRouter(gw))
	}
	effectiveDNS := subnetDNS
	if len(effectiveDNS) == 0 {
		effectiveDNS = k.dnsServers
	}
	if len(effectiveDNS) > 0 {
		resp.Options.Update(dhcpv4.OptDNS(effectiveDNS...))
	}
	effectiveDomain := subnetDomain
	if effectiveDomain == "" {
		effectiveDomain = k.domain
	}
	if effectiveDomain != "" {
		resp.Options.Update(dhcpv4.OptDomainName(effectiveDomain))
	}
	if len(k.ntpServers) > 0 {
		resp.Options.Update(dhcpv4.OptNTPServers(k.ntpServers...))
	}
	log.Debugf("  dns=%v domain=%q ntp=%v", effectiveDNS, effectiveDomain, k.ntpServers)
	if hostname != "" {
		resp.Options.Update(dhcpv4.OptHostName(hostname))
	}
	if req.MessageType() == dhcpv4.MessageTypeRequest {
		if isStaticLease {
			if err := k.applyStaticLease(ctx, mac, clientID, leaseIP, subnetMask, gateway, hostname, true); err != nil {
				log.Errorf("Failed to record static Lease for MAC %s: %s", mac, err)
			}
		} else {
			if err := k.applyLease(ctx, mac, leaseIP, subnetMask, gateway, clientID, hostname, vendor, leaseTime); err != nil {
				log.Errorf("Failed to record Lease for MAC %s: %s", mac, err)
			}
		}
	}

	if responseDelay > 0 {
		time.Sleep(responseDelay)
	}

	// iPXE phase 2: snponly.efi sends option 175 (iPXE encapsulated options) —
	// this is the reliable iPXE marker. option 60 stays "PXEClient:Arch:00007:UNDI:003010"
	// so checking classIdentifier for "iPXE" does not work. Respond with the
	// boot-operator chain URL using the iPXE ${uuid} template variable (substituted
	// client-side by iPXE from its SMBIOS UUID) and stop the chain so nbp cannot
	// overwrite option 67 with the TFTP filename, which would cause an infinite boot loop.
	if len(req.Options.Get(dhcpv4.GenericOptionCode(175))) > 0 {
		if bootURL != "" {
			chainURL := bootURL + "/ipxe/${uuid}"
			resp.BootFileName = chainURL
			resp.Options.Update(dhcpv4.OptBootFileName(chainURL))
			log.Infof("← OFFER %s mac=%s yiaddr=%s chainURL=%q (iPXE phase)", req.MessageType(), mac, leaseIP, chainURL)
		} else {
			log.Infof("← OFFER %s mac=%s yiaddr=%s (iPXE phase, no bootURL)", req.MessageType(), mac, leaseIP)
		}
		return resp, true // stop chain; nbp must not run for iPXE phase
	}

	// tftpFiles configured: oob owns options 66/67 for phase 1 when it can resolve a file.
	// Select a bootfile by matching option 60 (vendor class) prefix, else the fallback entry.
	// On a hit, set options 66/67 and stop the chain. On no match and no fallback, defer to
	// nbp (do NOT stop the chain) so a non-matching client still gets a bootfile downstream.
	if len(k.tftpFiles) > 0 {
		filename := selectTFTPFile(k.tftpFiles, classID)
		if filename != "" {
			if k.serverIP != nil {
				resp.Options.Update(dhcpv4.OptTFTPServerName(k.serverIP.String()))
			}
			resp.Options.Update(dhcpv4.OptBootFileName(filename))
			log.Infof("← OFFER %s mac=%s yiaddr=%s tftp=%q class=%q", req.MessageType(), mac, leaseIP, filename, classID)
			return resp, true // stop chain; oob owns 66/67 for this client
		}
		log.Infof("← OFFER %s mac=%s yiaddr=%s: no tftpFiles match for class=%q, deferring to nbp", req.MessageType(), mac, leaseIP, classID)
	}

	// Phase 1 (PXEClient) or plain DHCP: nbp handles TFTP options (66/67) downstream.
	// Do NOT set resp.BootFileName here — nbp only sets option 67, not the BOOTP file
	// field, so setting it to an HTTP URL would cause PXE ROMs that prefer the BOOTP
	// file field over option 67 to see a non-TFTP path and reject the OFFER.
	log.Infof("← OFFER %s mac=%s yiaddr=%s bootURL=%q", req.MessageType(), mac, leaseIP, bootURL)
	return resp, false
}

// compileTFTPFiles pre-compiles vendorClass patterns. A value wrapped in /…/ is treated as a
// regex; anything else is a plain substring.
func compileTFTPFiles(files []api.TFTPFile) []tftpFile {
	out := make([]tftpFile, 0, len(files))
	for _, f := range files {
		tf := tftpFile{vendorClass: f.VendorClass, filename: f.Filename}
		if strings.HasPrefix(f.VendorClass, "/") && strings.HasSuffix(f.VendorClass, "/") && len(f.VendorClass) > 1 {
			pattern := f.VendorClass[1 : len(f.VendorClass)-1]
			re, err := regexp.Compile(pattern)
			if err != nil {
				log.Warningf("tftpFiles: invalid regex %q: %v — treated as literal", f.VendorClass, err)
				tf.vendorClass = pattern // fall back to inner string as literal substring
			} else {
				tf.pattern = re
			}
		}
		out = append(out, tf)
	}
	return out
}

// selectTFTPFile returns the bootfile name for classID (DHCP option 60). It returns the
// first entry whose non-empty vendorClass matches classID (regex if wrapped in /…/, otherwise
// substring); failing that, the first entry with an empty vendorClass (the fallback).
// It returns "" when neither matches.
func selectTFTPFile(files []tftpFile, classID string) string {
	for _, f := range files {
		if f.vendorClass == "" {
			continue
		}
		if f.pattern != nil {
			if f.pattern.MatchString(classID) {
				return f.filename
			}
		} else if strings.Contains(classID, f.vendorClass) {
			return f.filename
		}
	}
	for _, f := range files {
		if f.vendorClass == "" {
			return f.filename
		}
	}
	return ""
}

// clientIDForLog decodes a hex-encoded client-id to a human-readable string.
// If the bytes are printable ASCII it returns the ASCII string; otherwise returns the hex as-is.
func clientIDForLog(hexClientID string) string {
	if hexClientID == "" {
		return ""
	}
	b, err := hex.DecodeString(hexClientID)
	if err != nil {
		return hexClientID
	}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return hexClientID
		}
	}
	return string(b)
}

// clientIdentifier returns the DHCPv4 client identifier (option 61) as a hex string, or "" when
// absent. The first byte of option 61 is a type tag (0x00 = opaque, 0x01 = hardware/MAC); it is
// stripped before returning, matching how dnsmasq and most DHCP servers expose the identifier.
func clientIdentifier(req *dhcpv4.DHCPv4) string {
	raw := req.Options.Get(dhcpv4.OptionClientIdentifier)
	if len(raw) < 2 {
		return ""
	}
	return hex.EncodeToString(raw[1:])
}

// requestHostname returns the hostname from option 12 in the request, or "" when absent.
func requestHostname(req *dhcpv4.DHCPv4) string {
	return req.HostName()
}

// cidrMask parses cidr and returns its subnet mask, or nil on error.
func cidrMask(cidr string) net.IPMask {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil
	}
	return ipNet.Mask
}
