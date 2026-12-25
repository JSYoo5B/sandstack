package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

// pendingCreation is the unfinished creation of a volume, a snapshot or a
// backup. Cinder's services write their result over whatever status an
// administrator has set meanwhile, so the status alone does not tell that the
// work is still under way.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/manager/create_volume.py#L1328-L1340
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1281-L1327
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L595-L626
type pendingCreation struct {
	work domain.State
	// previous is the status that the source volume of a backup gets back.
	previous domain.State
}

// pendingExtension is an unfinished extension with the quota that Cinder
// reserved for it. A volume has several when an administrator resets its status
// in between. They finish in the order of the requests.
type pendingExtension struct {
	size     int
	increase int
	origin   messageOrigin
}

// pendingReimage is the image of an unfinished re-image and the status that
// the volume gets back.
type pendingReimage struct {
	source   domain.ImageSource
	previous domain.State
}

// takeCreationLocked ends the pending creation of a resource. It returns the
// status that stands for that work, or the current one without such work.
func (s *Service) takeCreationLocked(id string, current domain.State) domain.State {
	pending, found := s.creations[id]
	if !found {
		return current
	}
	delete(s.creations, id)
	return pending.work
}
