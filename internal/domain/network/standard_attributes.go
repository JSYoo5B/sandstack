package network

import "time"

// StandardAttributes are the Neutron standard attributes shared by networks,
// subnets, ports, routers, security groups, their rules, and floating IPs.
type StandardAttributes struct {
	StandardAttrID int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
	RevisionNumber int
}

// Revise records one revision of a resource at the given time.
func (a *StandardAttributes) Revise(at time.Time) {
	a.RevisionNumber++
	a.UpdatedAt = at
}
