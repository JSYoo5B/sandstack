package compute

type volumeOwners interface {
	VolumeProject(volumeID string) (string, bool)
	SnapshotProject(snapshotID string) (string, bool)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L598-L619
func volumeAccess(owners volumeOwners, admin bool, projectID, volumeID string) string {
	if admin {
		if owner, found := owners.VolumeProject(volumeID); found {
			return owner
		}
	}
	return projectID
}

func snapshotAccess(owners volumeOwners, admin bool, projectID, snapshotID string) string {
	if admin {
		if owner, found := owners.SnapshotProject(snapshotID); found {
			return owner
		}
	}
	return projectID
}
