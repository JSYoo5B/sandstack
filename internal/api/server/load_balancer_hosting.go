package server

import (
	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
)

// amphoraHosting answers what Octavia asks Compute and Image as an
// administrator.
type amphoraHosting struct {
	compute *appcompute.Service
	images  *appimage.Service
}

func (h amphoraHosting) HasComputeFlavor(id string) bool {
	_, err := h.compute.FindFlavor(appcompute.FlavorAccess{Admin: true}, id)
	return err == nil
}

func (h amphoraHosting) HasComputeZone(name string) bool {
	for _, zone := range h.compute.ListAvailabilityZones() {
		if zone.Name == name {
			return true
		}
	}
	return false
}

func (h amphoraHosting) HasImageTag(tag string) bool {
	tagged := h.images.List(appidentity.AdminProjectID, appimage.ListFilter{
		Tags: []string{tag}, Statuses: map[string]struct{}{"active": {}},
	})
	return len(tagged) > 0
}
