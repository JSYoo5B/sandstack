package loadbalancer

// Hosting tells what the cloud that would run the amphorae offers. Octavia
// looks these up when a flavor or an availability zone names them.
type Hosting interface {
	HasComputeFlavor(id string) bool
	HasComputeZone(name string) bool
	// HasImageTag reports whether an active image carries the tag.
	HasImageTag(tag string) bool
}
