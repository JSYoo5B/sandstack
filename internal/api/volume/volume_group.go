package volume

import (
	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

type volumeGroupFields struct {
	GroupID *string `json:"group_id"`
}

func describeVolumeGroup(version Version, groupID string) *volumeGroupFields {
	if !version.AtLeast(3, 13) {
		return nil
	}
	return &volumeGroupFields{GroupID: describeNullableText(domain.NullableText{Value: groupID, Valid: groupID != ""})}
}

type volumeServiceFields struct {
	SharedTargets bool    `json:"shared_targets"`
	ServiceUUID   *string `json:"service_uuid"`
}

func describeVolumeService(version Version, volume domain.Volume) *volumeServiceFields {
	if !version.AtLeast(3, 48) {
		return nil
	}
	fields := &volumeServiceFields{}
	if !volume.Unscheduled {
		serviceUUID := app.VolumeServiceUUID
		fields.ServiceUUID = &serviceUUID
	}
	return fields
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
