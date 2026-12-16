// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package oob

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	metaldhcpv1alpha1 "github.com/SAP-cloud-infrastructure/metaldhcp/api/v1alpha1"
	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/allocator"
	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/api"
	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/helper"
	"github.com/SAP-cloud-infrastructure/metaldhcp/internal/kubernetes"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const annotationManagedBy = "dhcp.metal.ironcore.dev/managed-by"

// allocationError carries a structured event reason alongside the underlying error so
// handler4 can emit the right Kubernetes Event reason without string matching.
type allocationError struct {
	reason string
	err    error
}

func (e *allocationError) Error() string { return e.err.Error() }
func (e *allocationError) Unwrap() error { return e.err }

var (
	globalRecorder record.EventRecorder
	globalPodRef   *corev1.Pod
)

// SetRecorder wires the Kubernetes event recorder used to emit Warning events when a
// DISCOVER/REQUEST cannot be served. Call once from main after InitClient.
func SetRecorder(r record.EventRecorder, pod *corev1.Pod) {
	globalRecorder = r
	globalPodRef = pod
}

type staticEntry struct {
	ip         net.IP
	gateway    string
	bootURL    string
	hostname   string
	dnsServers []net.IP
	domain     string
}

type tftpFile struct {
	vendorClass string
	pattern     *regexp.Regexp // nil when vendorClass is a plain substring
	filename    string
}

type K8sClient struct {
	Client              client.Client
	SubnetLabels        []api.SubnetLabel
	alloc               *allocator.Allocator
	statics             map[string]staticEntry // normalized MAC key -> static binding
	serverIP            net.IP
	dnsServers          []net.IP
	domain              string
	ntpServers          []net.IP
	tftpFiles           []tftpFile
	publishStaticLeases bool
	resyncInterval      time.Duration
}

func NewK8sClient(ctx context.Context, cfg *api.OOBConfig) (*K8sClient, error) {
	grace := api.DefaultReclaimGrace
	if cfg.ReclaimGrace != "" {
		if d, err := time.ParseDuration(cfg.ReclaimGrace); err == nil {
			grace = d
		} else {
			log.Warningf("Ignoring invalid reclaimGrace %q: %v", cfg.ReclaimGrace, err)
		}
	}
	resyncInterval := 5 * time.Minute
	if cfg.ResyncInterval != "" {
		if d, err := time.ParseDuration(cfg.ResyncInterval); err == nil {
			resyncInterval = d
		} else {
			log.Warningf("Ignoring invalid resyncInterval %q: %v", cfg.ResyncInterval, err)
		}
	}
	k := &K8sClient{
		Client:              kubernetes.GetClient(),
		SubnetLabels:        cfg.SubnetLabels,
		alloc:               allocator.New(grace),
		statics:             make(map[string]staticEntry),
		domain:              cfg.Domain,
		tftpFiles:           compileTFTPFiles(cfg.TFTPFiles),
		publishStaticLeases: cfg.PublishStaticLeases,
		resyncInterval:      resyncInterval,
	}
	if cfg.ServerIP != "" {
		if ip := net.ParseIP(cfg.ServerIP); ip != nil {
			k.serverIP = ip.To4()
		} else {
			log.Warningf("Ignoring invalid serverIP %q", cfg.ServerIP)
		}
	}
	for _, s := range cfg.DNSServers {
		if ip := net.ParseIP(s); ip != nil {
			k.dnsServers = append(k.dnsServers, ip)
		}
	}
	for _, s := range cfg.NTPServers {
		if ip := net.ParseIP(s); ip != nil {
			k.ntpServers = append(k.ntpServers, ip)
		}
	}
	if err := k.bootstrapConfigSubnets(ctx, cfg.Subnets); err != nil {
		return nil, fmt.Errorf("failed to bootstrap config subnets: %w", err)
	}
	if err := k.seedFromLeases(ctx); err != nil {
		return nil, fmt.Errorf("failed to seed allocator from Leases: %w", err)
	}
	if _, err := k.oobSubnetPools(ctx); err != nil {
		log.Warningf("Initial subnet sync failed: %v", err)
	}
	if k.resyncInterval > 0 {
		go func() {
			ticker := time.NewTicker(k.resyncInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if _, err := k.oobSubnetPools(ctx); err != nil {
						log.Warningf("Periodic subnet resync failed: %v", err)
					}
				}
			}
		}()
	}
	return k, nil
}

// cidrToCRName returns a deterministic Kubernetes object name for a config-bootstrapped
// Subnet CR, e.g. "subnet-10-0-1-0-24" for "10.0.1.0/24".
func cidrToCRName(cidr string) string {
	return "subnet-" + strings.NewReplacer(".", "-", "/", "-").Replace(cidr)
}

// bootstrapConfigSubnets syncs inline config subnets to Subnet CRs at startup.
// Three-way logic per subnet CIDR:
//   - no CR with that CIDR → create one with annotation managed-by: helm
//   - CR with annotation → update from current config values
//   - CR without annotation (external/netbox) → leave unchanged
func (k *K8sClient) bootstrapConfigSubnets(ctx context.Context, subnets []api.Subnet) error {
	if len(subnets) == 0 {
		return nil
	}

	// list all existing CRs to build a CIDR → CR map (handles any naming convention)
	list := &metaldhcpv1alpha1.SubnetList{}
	if err := k.Client.List(ctx, list); err != nil {
		return fmt.Errorf("failed to list Subnets: %w", err)
	}
	byCIDR := make(map[string]*metaldhcpv1alpha1.Subnet, len(list.Items))
	for i := range list.Items {
		byCIDR[list.Items[i].Spec.CIDR] = &list.Items[i]
	}

	for _, s := range subnets {
		if err := k.bootstrapSubnet(ctx, s, byCIDR[s.CIDR]); err != nil {
			return err
		}
		if k.publishStaticLeases && len(s.StaticLeases) > 0 {
			var mask net.IPMask
			if _, cidr, err := net.ParseCIDR(s.CIDR); err == nil {
				mask = cidr.Mask
			}
			var dns []net.IP
			for _, srv := range s.DNSServers {
				if ip := net.ParseIP(srv); ip != nil {
					dns = append(dns, ip)
				}
			}
			k.seedStaticLeases(ctx, s.StaticLeases, mask, s.Gateway, s.BootURL, dns, s.Domain)
		}
	}
	return nil
}

func (k *K8sClient) bootstrapSubnet(ctx context.Context, s api.Subnet, existing *metaldhcpv1alpha1.Subnet) error {
	if existing == nil {
		cr := &metaldhcpv1alpha1.Subnet{
			ObjectMeta: metav1.ObjectMeta{Name: cidrToCRName(s.CIDR)},
		}
		k.applyConfigToCR(s, cr)
		if err := k.Client.Create(ctx, cr); err != nil {
			return fmt.Errorf("failed to bootstrap Subnet for CIDR %s: %w", s.CIDR, err)
		}
		log.Infof("Bootstrapped Subnet %s from config", cr.Name)
		return nil
	}

	if existing.Annotations[annotationManagedBy] != "helm" {
		log.Infof("Skipping Subnet %s (CIDR %s): not managed-by helm", existing.Name, s.CIDR)
		return nil
	}

	patch := client.MergeFrom(existing.DeepCopy())
	k.applyConfigToCR(s, existing)
	if err := k.Client.Patch(ctx, existing, patch); err != nil {
		return fmt.Errorf("failed to update Subnet %s: %w", existing.Name, err)
	}
	log.Infof("Updated Subnet %s from config", existing.Name)
	return nil
}

// applyConfigToCR writes all fields from a config Subnet onto an Subnet CR, including
// the managed-by annotation and any SubnetLabels so the CR is found by oobSubnetPools.
func (k *K8sClient) applyConfigToCR(s api.Subnet, cr *metaldhcpv1alpha1.Subnet) {
	if cr.Labels == nil {
		cr.Labels = make(map[string]string, len(k.SubnetLabels))
	}
	for _, l := range k.SubnetLabels {
		cr.Labels[l.Key] = l.Value
	}
	if cr.Annotations == nil {
		cr.Annotations = make(map[string]string)
	}
	cr.Annotations[annotationManagedBy] = "helm"

	var lt *metav1.Duration
	if s.LeaseTime != "" {
		if d, err := time.ParseDuration(s.LeaseTime); err == nil {
			lt = &metav1.Duration{Duration: d}
		} else {
			log.Warningf("Ignoring invalid leaseTime %q for subnet %s: %v", s.LeaseTime, s.CIDR, err)
		}
	}
	var rd *metav1.Duration
	if s.ResponseDelay != "" {
		if d, err := time.ParseDuration(s.ResponseDelay); err == nil {
			rd = &metav1.Duration{Duration: d}
		} else {
			log.Warningf("Ignoring invalid responseDelay %q for subnet %s: %v", s.ResponseDelay, s.CIDR, err)
		}
	}
	staticLeases := make([]metaldhcpv1alpha1.StaticLease, len(s.StaticLeases))
	for i, sl := range s.StaticLeases {
		staticLeases[i] = metaldhcpv1alpha1.StaticLease{MAC: sl.MAC, ClientId: sl.ClientId, IP: sl.IP, Hostname: sl.Hostname}
	}
	cr.Spec = metaldhcpv1alpha1.SubnetSpec{
		CIDR:          s.CIDR,
		Gateway:       s.Gateway,
		RangeStart:    s.RangeStart,
		RangeEnd:      s.RangeEnd,
		LeaseTime:     lt,
		BootURL:       s.BootURL,
		StaticLeases:  staticLeases,
		DNSServers:    s.DNSServers,
		Domain:        s.Domain,
		Mode:          s.Mode,
		MacList:       s.MacList,
		ClientIdList:  s.ClientIdList,
		ResponseDelay: rd,
	}
}

// seedStaticLeases registers static client→IP bindings into the allocator and statics map.
// gateway, bootURL, dnsServers, and domain are passed directly from the parent subnet.
// Already-seen keys are skipped so this is safe to call on every request for CR-based subnets.
// When publishStaticLeases is enabled, a Lease CR is upserted for each new entry so that
// statically-configured BMCs (which never send DHCP packets) are visible to MOO.
func (k *K8sClient) seedStaticLeases(ctx context.Context, leases []api.StaticLease, mask net.IPMask, gateway, bootURL string, dnsServers []net.IP, domain string) {
	for _, sl := range leases {
		ip := net.ParseIP(sl.IP)
		if ip == nil {
			log.Warningf("Skipping static lease with invalid IP %q", sl.IP)
			continue
		}
		entry := staticEntry{ip: ip.To4(), gateway: gateway, bootURL: bootURL, hostname: sl.Hostname, dnsServers: dnsServers, domain: domain}

		if sl.ClientId != "" {
			cidKey := "cid:" + normalizeClientID(sl.ClientId)
			if _, ok := k.statics[cidKey]; ok {
				continue
			}
			k.statics[cidKey] = entry
			log.Infof("Static lease: clientId %s → %s", sl.ClientId, sl.IP)
			if k.publishStaticLeases {
				if err := k.applyStaticLease(ctx, nil, sl.ClientId, ip.To4(), mask, gateway, sl.Hostname, false); err != nil {
					log.Warningf("Failed to publish Lease for clientId %s: %v", sl.ClientId, err)
				}
			}
			continue
		}

		mac, err := net.ParseMAC(sl.MAC)
		if err != nil {
			log.Warningf("Skipping static lease with invalid MAC %q: %v", sl.MAC, err)
			continue
		}
		macKey := helper.NormalizeMAC(mac)
		if _, ok := k.statics[macKey]; ok {
			continue
		}
		k.alloc.Reserve(macKey, ip)
		k.statics[macKey] = entry
		log.Infof("Static lease: MAC %s → %s", sl.MAC, sl.IP)
		if k.publishStaticLeases {
			if err := k.applyStaticLease(ctx, mac, "", ip.To4(), mask, gateway, sl.Hostname, false); err != nil {
				log.Warningf("Failed to publish Lease for MAC %s: %v", sl.MAC, err)
			}
		}
	}
}

// normalizeClientID returns a lowercase hex string suitable for comparison.
// Values that are already valid hex (even length, all hex chars, after stripping a leading "0x")
// are returned as-is. All other values are treated as plain ASCII serials and hex-encoded
// (e.g. "FDO284108U1" → "46444f3238343130385531"). Both forms are accepted in config.
func normalizeClientID(id string) string {
	lowered := strings.TrimPrefix(strings.ToLower(id), "0x")
	if len(lowered)%2 == 0 && len(lowered) > 0 && isAllHex(lowered) {
		return lowered
	}
	return hex.EncodeToString([]byte(id))
}

func isAllHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (k *K8sClient) lookupStaticLease(macKey, clientID string) (staticEntry, bool) {
	if e, ok := k.statics[macKey]; ok {
		return e, true
	}
	if clientID != "" {
		if e, ok := k.statics["cid:"+normalizeClientID(clientID)]; ok {
			return e, true
		}
	}
	return staticEntry{}, false
}

// seedFromLeases rebuilds in-memory allocator state from the durable Lease ledger so that
// re-leases survive a server restart. It enforces one Lease per IP: when two leases record
// the same address it keeps the one with the later expiry and deletes the other.
func (k *K8sClient) seedFromLeases(ctx context.Context) error {
	leases := &metaldhcpv1alpha1.LeaseList{}
	if err := k.Client.List(ctx, leases); err != nil {
		return err
	}

	// Resolve duplicate-IP conflicts before seeding: index by IP, keeping the later-expiring
	// lease and marking the other for deletion so the allocator is never asked to double-map.
	chosen := make(map[string]int, len(leases.Items)) // IP string -> index of kept lease
	var losers []int
	for i := range leases.Items {
		ip := net.ParseIP(leases.Items[i].Spec.IP)
		if ip == nil {
			continue
		}
		key := ip.String()
		j, ok := chosen[key]
		if !ok {
			chosen[key] = i
			continue
		}
		if leaseDedupPriority(&leases.Items[i]).After(leaseDedupPriority(&leases.Items[j])) {
			losers = append(losers, j)
			chosen[key] = i
		} else {
			losers = append(losers, i)
		}
	}

	seeded := 0
	for _, i := range chosen {
		l := &leases.Items[i]
		if l.Spec.MACAddress == "" {
			continue // clientId-only static lease; allocator state is restored from Subnet CRs
		}
		mac, err := net.ParseMAC(l.Spec.MACAddress)
		if err != nil {
			log.Warningf("Skipping Lease %s with invalid MAC %q: %v", l.Name, l.Spec.MACAddress, err)
			continue
		}
		ip := net.ParseIP(l.Spec.IP)
		var expires time.Time
		if l.Spec.LeaseExpiresAt != nil {
			expires = l.Spec.LeaseExpiresAt.Time
		}
		if k.alloc.Restore(helper.NormalizeMAC(mac), ip, expires) {
			seeded++
		}
	}
	for _, i := range losers {
		l := &leases.Items[i]
		log.Warningf("Deleting duplicate Lease %s: IP %s is claimed by a lease with a later expiry", l.Name, l.Spec.IP)
		if err := k.Client.Delete(ctx, l); err != nil && !apierrors.IsNotFound(err) {
			log.Warningf("Failed to delete duplicate Lease %s: %v", l.Name, err)
		}
	}
	log.Infof("Seeded allocator from %d Leases (%d duplicate(s) removed)", seeded, len(losers))
	return nil
}

// leaseDedupPriority ranks a lease for duplicate-IP resolution: a lease with no recorded
// expiry is treated as live (far future) so it is kept over a dated, possibly stale one.
func leaseDedupPriority(l *metaldhcpv1alpha1.Lease) time.Time {
	if l.Spec.LeaseExpiresAt != nil {
		return l.Spec.LeaseExpiresAt.Time
	}
	return time.Unix(1<<62, 0)
}

// leaseObjectName returns the Kubernetes object name for a Lease given its IP address.
// All leases — dynamic and static — use the same IP-based naming so that a static CR is
// updated in place if the BMC later sends a live DHCP packet.
func leaseObjectName(ip net.IP) string {
	return strings.ReplaceAll(ip.String(), ".", "-")
}

// deleteLeaseByIP removes the Lease named after the given IP, treating an already-absent
// object as success.
func (k *K8sClient) deleteLeaseByIP(ctx context.Context, ip net.IP) error {
	lease := &metaldhcpv1alpha1.Lease{ObjectMeta: metav1.ObjectMeta{Name: leaseObjectName(ip)}}
	if err := k.Client.Delete(ctx, lease); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// getIP selects the pool matching poolHint and allocates an address for mac.
// requested + exactIP come from the client's own address hints (clientIP / requestedIP)
// and are decoupled from poolHint so that relayed packets can use giaddr for pool
// selection while still honoring the client's existing lease.
func (k *K8sClient) getIP(ctx context.Context, poolHint net.IP, mac net.HardwareAddr, requested net.IP, exactIP bool) (net.IP, string, string, time.Duration, error) {
	pool, err := k.selectPool(ctx, poolHint)
	if err != nil {
		return nil, "", "", 0, err
	}

	leaseIP, evicted, err := k.alloc.Allocate(*pool, helper.NormalizeMAC(mac), requested, exactIP)
	if err != nil {
		return nil, "", "", 0, &allocationError{reason: "PoolExhausted", err: fmt.Errorf("allocation failed in pool %s: %w", pool.CIDR, err)}
	}
	if evicted != "" {
		// An expired dynamic lease was reclaimed to free this address; drop its stale CR so
		// the ledger keeps one Lease per IP and a restart does not re-seed it.
		if derr := k.deleteLeaseByIP(ctx, leaseIP); derr != nil {
			log.Warningf("Failed to delete reclaimed Lease %s: %v", evicted, derr)
		} else {
			log.Infof("Reclaimed expired lease %s: freed %s for MAC %s", evicted, leaseIP, mac)
		}
	}
	return leaseIP, pool.Gateway, pool.BootURL, pool.LeaseTime, nil
}

// selectPool returns the pool whose CIDR contains ipaddr from labeled Subnet CRs.
// When ipaddr carries no hint (0.0.0.0) it falls back to the sole pool, erroring if
// the choice is ambiguous.
func (k *K8sClient) selectPool(ctx context.Context, ipaddr net.IP) (*allocator.Pool, error) {
	pools, err := k.oobSubnetPools(ctx)
	if err != nil {
		return nil, err
	}
	if len(pools) == 0 {
		return nil, &allocationError{reason: "NoPoolFound", err: fmt.Errorf("no Subnets found")}
	}

	if ipaddr == nil || ipaddr.IsUnspecified() {
		if len(pools) == 1 {
			return &pools[0], nil
		}
		return nil, &allocationError{reason: "NoPoolFound", err: fmt.Errorf("cannot select pool without an address hint: %d candidates", len(pools))}
	}

	for i := range pools {
		if helper.CheckIPInCIDR(ipaddr, pools[i].CIDR, log) {
			return &pools[i], nil
		}
	}
	return nil, &allocationError{reason: "NoPoolFound", err: fmt.Errorf("no pool CIDR contains %s", ipaddr)}
}

func (k *K8sClient) oobSubnetPools(ctx context.Context) ([]allocator.Pool, error) {
	labels := make(map[string]string, len(k.SubnetLabels))
	for _, l := range k.SubnetLabels {
		labels[l.Key] = l.Value
	}

	list := &metaldhcpv1alpha1.SubnetList{}
	if err := k.Client.List(ctx, list, client.MatchingLabels(labels)); err != nil {
		return nil, fmt.Errorf("failed to list Subnets: %w", err)
	}

	pools := make([]allocator.Pool, 0, len(list.Items))
	for _, s := range list.Items {
		var lt time.Duration
		if s.Spec.LeaseTime != nil {
			lt = s.Spec.LeaseTime.Duration
		}
		var rd time.Duration
		if s.Spec.ResponseDelay != nil {
			rd = s.Spec.ResponseDelay.Duration
		}
		var dns []net.IP
		for _, srv := range s.Spec.DNSServers {
			if ip := net.ParseIP(srv); ip != nil {
				dns = append(dns, ip)
			}
		}
		pools = append(pools, allocator.Pool{
			CIDR:          s.Spec.CIDR,
			Gateway:       s.Spec.Gateway,
			RangeStart:    s.Spec.RangeStart,
			RangeEnd:      s.Spec.RangeEnd,
			BootURL:       s.Spec.BootURL,
			LeaseTime:     lt,
			DNSServers:    dns,
			Domain:        s.Spec.Domain,
			Mode:          s.Spec.Mode,
			MacList:       s.Spec.MacList,
			ClientIdList:  s.Spec.ClientIdList,
			ResponseDelay: rd,
		})
		if len(s.Spec.StaticLeases) > 0 {
			leases := make([]api.StaticLease, len(s.Spec.StaticLeases))
			for i, sl := range s.Spec.StaticLeases {
				leases[i] = api.StaticLease{MAC: sl.MAC, ClientId: sl.ClientId, IP: sl.IP, Hostname: sl.Hostname}
			}
			var mask net.IPMask
			if _, cidr, err := net.ParseCIDR(s.Spec.CIDR); err == nil {
				mask = cidr.Mask
			}
			k.seedStaticLeases(ctx, leases, mask, s.Spec.Gateway, s.Spec.BootURL, dns, s.Spec.Domain)
		}
	}
	return pools, nil
}

// applyStaticLease upserts a Lease CR for a static lease entry. When mac is non-nil it is
// stored in MACAddress; for clientId-only entries MACAddress is left empty. leaseTime is
// always zero so the CR carries no expiry and is never reclaimed. renewed reports whether
// this write is driven by a DHCP REQUEST (true) rather than seeding from config (false):
// only a REQUEST stamps renewedAt, so a seeded-but-never-contacted static lease keeps an
// empty renewedAt and can be told apart from one in active use.
func (k *K8sClient) applyStaticLease(ctx context.Context, mac net.HardwareAddr, clientID string, ip net.IP, mask net.IPMask, gateway, hostname string, renewed bool) error {
	var macStr string
	if mac != nil {
		macStr = mac.String()
	}
	mutate := func(lease *metaldhcpv1alpha1.Lease) {
		lease.Spec.MACAddress = macStr
		lease.Spec.IP = ip.String()
		lease.Spec.Gateway = gateway
		if mask != nil {
			lease.Spec.Subnet = (&net.IPNet{IP: ip.Mask(mask), Mask: mask}).String()
		}
		lease.Spec.ClientID = clientID
		lease.Spec.Hostname = hostname
		lease.Spec.LeaseTime = nil
		lease.Spec.LeaseExpiresAt = nil
		if renewed {
			now := metav1.Now()
			lease.Spec.RenewedAt = &now
		}
	}
	lease := &metaldhcpv1alpha1.Lease{ObjectMeta: metav1.ObjectMeta{Name: leaseObjectName(ip)}}
	result, err := controllerutil.CreateOrPatch(ctx, k.Client, lease, func() error {
		mutate(lease)
		return nil
	})
	if err != nil {
		return err
	}
	log.Infof("Static Lease %s %s (IP %s)", lease.Name, result, ip)
	return nil
}

// applyLease upserts the Lease for a dynamic allocation. The object is named after the
// assigned IP so that a static CR is patched in place if a BMC later sends a live DHCP packet.
// vendor is stored as an annotation when vendor-lookup is enabled and non-empty.
func (k *K8sClient) applyLease(ctx context.Context, mac net.HardwareAddr, ip net.IP, mask net.IPMask, gateway, clientID, hostname, vendor string, leaseTime time.Duration) error {
	mutate := func(lease *metaldhcpv1alpha1.Lease) {
		lease.Spec.MACAddress = mac.String()
		lease.Spec.IP = ip.String()
		lease.Spec.Gateway = gateway
		lease.Spec.Subnet = (&net.IPNet{IP: ip.Mask(mask), Mask: mask}).String()
		lease.Spec.ClientID = clientID
		lease.Spec.Hostname = hostname
		if leaseTime > 0 {
			lease.Spec.LeaseTime = &metav1.Duration{Duration: leaseTime}
			expires := metav1.NewTime(time.Now().Add(leaseTime))
			lease.Spec.LeaseExpiresAt = &expires
		}
		now := metav1.Now()
		lease.Spec.RenewedAt = &now
		if vendor != "" {
			if lease.Annotations == nil {
				lease.Annotations = make(map[string]string)
			}
			lease.Annotations["dhcp.metal.ironcore.dev/vendor"] = vendor
		}
	}

	newLease := func() *metaldhcpv1alpha1.Lease {
		return &metaldhcpv1alpha1.Lease{
			ObjectMeta: metav1.ObjectMeta{
				Name: leaseObjectName(ip),
			},
		}
	}

	lease := newLease()
	result, err := controllerutil.CreateOrPatch(ctx, k.Client, lease, func() error {
		mutate(lease)
		return nil
	})
	if apierrors.IsAlreadyExists(err) {
		lease = newLease()
		result, err = controllerutil.CreateOrPatch(ctx, k.Client, lease, func() error {
			mutate(lease)
			return nil
		})
	}
	if err != nil {
		return err
	}

	ones, _ := mask.Size()
	log.Infof("Lease %s %s (MAC %s, IP %s/%d)", lease.Name, result, mac, ip, ones)
	return nil
}

// emitEvent fires a Warning Kubernetes event on the metaldhcp Pod when a DHCP request
// cannot be served. It is a no-op when no recorder has been wired (e.g. in tests that
// don't test events).
func (k *K8sClient) emitEvent(mac net.HardwareAddr, giaddr net.IP, vendor string, err error) {
	if globalRecorder == nil || globalPodRef == nil {
		return
	}
	reason := "AllocationFailed"
	var ae *allocationError
	if errors.As(err, &ae) {
		reason = ae.reason
	}
	globalRecorder.Eventf(globalPodRef, corev1.EventTypeWarning, reason,
		"unmatched DHCP request: MAC %s%s giaddr %s: %v", mac, vendorTag(vendor), giaddr, err)
}
