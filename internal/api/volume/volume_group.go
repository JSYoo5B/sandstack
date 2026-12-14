package volume

import app "github.com/JSYoo5B/sandstack/internal/app/volume"

type volumeGroupFields struct {
	GroupID *string `json:"group_id"`
}

func describeVolumeGroup(version Version) *volumeGroupFields {
	if !version.AtLeast(3, 13) {
		return nil
	}
	return &volumeGroupFields{}
}

type volumeServiceFields struct {
	SharedTargets bool   `json:"shared_targets"`
	ServiceUUID   string `json:"service_uuid"`
}

func describeVolumeService(version Version) *volumeServiceFields {
	if !version.AtLeast(3, 48) {
		return nil
	}
	return &volumeServiceFields{ServiceUUID: app.VolumeServiceUUID}
}

type volumeClusterFields struct {
	ClusterName *string `json:"cluster_name"`
}

func describeVolumeCluster(version Version, admin bool) *volumeClusterFields {
	if !admin || !version.AtLeast(3, 61) {
		return nil
	}
	return &volumeClusterFields{}
}

type volumeTypeIDFields struct {
	VolumeTypeID string `json:"volume_type_id"`
}

func describeVolumeTypeID(version Version, typeID string) *volumeTypeIDFields {
	if !version.AtLeast(3, 63) {
		return nil
	}
	return &volumeTypeIDFields{VolumeTypeID: typeID}
}

type volumeQuotaFields struct {
	ConsumesQuota bool `json:"consumes_quota"`
}

func describeVolumeQuota(version Version) *volumeQuotaFields {
	if !version.AtLeast(3, 65) {
		return nil
	}
	return &volumeQuotaFields{ConsumesQuota: true}
}
