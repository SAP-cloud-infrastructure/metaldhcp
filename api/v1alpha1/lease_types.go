// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Lease records an IPv4 lease issued by metaldhcp. It is the durable allocation
// ledger (the oob plugin rebuilds its in-memory allocator from these on startup) and
// the event that triggers the onboarding flow in the onboarding operator. metaldhcp
// owns these objects; the object name is the normalized MAC (e.g. "3cecefaabbcc") so
// re-leases patch the same object.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=dl
// +kubebuilder:printcolumn:name="MAC",type=string,JSONPath=`.spec.macAddress`
// +kubebuilder:printcolumn:name="ClientID",type=string,JSONPath=`.spec.clientID`,priority=1
// +kubebuilder:printcolumn:name="IP",type=string,JSONPath=`.spec.ip`
// +kubebuilder:printcolumn:name="Subnet",type=string,JSONPath=`.spec.subnet`
// +kubebuilder:printcolumn:name="Hostname",type=string,JSONPath=`.spec.hostname`
// +kubebuilder:printcolumn:name="Gateway",type=string,JSONPath=`.spec.gateway`,priority=1
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.spec.leaseExpiresAt`
// +kubebuilder:printcolumn:name="Renewed",type=string,JSONPath=`.spec.renewedAt`,priority=1
// +kubebuilder:printcolumn:name="Vendor",type=string,JSONPath=`.metadata.annotations['dhcp\.metal\.ironcore\.dev/vendor']`,priority=1
// +kubebuilder:selectablefield:JSONPath=`.spec.macAddress`
// +kubebuilder:selectablefield:JSONPath=`.spec.ip`
type Lease struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec LeaseSpec `json:"spec,omitempty"`
}

type LeaseSpec struct {
	// +kubebuilder:validation:Required
	MACAddress string `json:"macAddress"`

	// +kubebuilder:validation:Required
	IP string `json:"ip"`

	// Gateway is the pool gateway for the assigned address.
	Gateway string `json:"gateway,omitempty"`

	// Subnet is the pool subnet CIDR for the assigned address (e.g. "10.219.0.96/27").
	Subnet string `json:"subnet,omitempty"`

	// LeaseTime is the lease duration offered for this address. Updated on re-lease.
	LeaseTime *metav1.Duration `json:"leaseTime,omitempty"`

	// ClientID is the DHCPv4 client identifier (option 61) from the request, if present.
	ClientID string `json:"clientID,omitempty"`

	// Hostname is the client hostname, either from option 12 in the request or from a
	// static lease config entry.
	Hostname string `json:"hostname,omitempty"`

	// LeaseExpiresAt is the absolute time at which this lease expires (now + leaseTime at
	// the moment the offer was sent). Updated on every re-lease.
	LeaseExpiresAt *metav1.Time `json:"leaseExpiresAt,omitempty"`

	// RenewedAt is the time of the most recent DHCP REQUEST that wrote this lease. Updated
	// on every re-lease, including static leases (which carry no leaseExpiresAt), so an
	// active lease can be told apart from a dormant one.
	RenewedAt *metav1.Time `json:"renewedAt,omitempty"`
}

// +kubebuilder:object:root=true

type LeaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Lease `json:"items"`
}
