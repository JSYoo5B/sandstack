package volume

import "net/http"

const usedLimitsPolicy = "limits_extension:used_limits"

type limitsBody struct {
	Rate     []struct{}         `json:"rate"`
	Absolute absoluteLimitsBody `json:"absolute"`
}

type absoluteLimitsBody struct {
	MaxTotalVolumes         int `json:"maxTotalVolumes"`
	MaxTotalSnapshots       int `json:"maxTotalSnapshots"`
	MaxTotalVolumeGigabytes int `json:"maxTotalVolumeGigabytes"`
	MaxTotalBackups         int `json:"maxTotalBackups"`
	MaxTotalBackupGigabytes int `json:"maxTotalBackupGigabytes"`

	*usedLimitsBody
}

type usedLimitsBody struct {
	TotalVolumesUsed         int `json:"totalVolumesUsed"`
	TotalGigabytesUsed       int `json:"totalGigabytesUsed"`
	TotalSnapshotsUsed       int `json:"totalSnapshotsUsed"`
	TotalBackupsUsed         int `json:"totalBackupsUsed"`
	TotalBackupGigabytesUsed int `json:"totalBackupGigabytesUsed"`
}

// limitsProject returns the project an administrator names from microversion
// 3.39. The last value of a repeated parameter counts.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/limits.py#L26-L50
func (h handler) limitsProject(r *http.Request, projectID string) string {
	if !volumeVersion(r).AtLeast(3, 39) || !h.isAdmin(r) {
		return projectID
	}
	query := map[string]string{}
	for _, param := range orderedQuery(r.URL.RawQuery) {
		query[param.key] = param.value
	}
	for _, key := range []string{"project_id", "tenant_id"} {
		if value, present := query[key]; present {
			return value
		}
	}
	return projectID
}

func (h handler) showLimits(w http.ResponseWriter, r *http.Request, projectID string) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	limits := h.service.Limits(h.limitsProject(r, projectID))
	absolute := absoluteLimitsBody{
		MaxTotalVolumes:         limits.MaxVolumes,
		MaxTotalSnapshots:       limits.MaxSnapshots,
		MaxTotalVolumeGigabytes: limits.MaxGigabytes,
		MaxTotalBackups:         limits.MaxBackups,
		MaxTotalBackupGigabytes: limits.MaxBackupGigabytes,
	}
	if h.allowed(r, projectID, usedLimitsPolicy) {
		absolute.usedLimitsBody = &usedLimitsBody{
			TotalVolumesUsed:         limits.Usage.Volumes,
			TotalGigabytesUsed:       limits.Usage.Gigabytes,
			TotalSnapshotsUsed:       limits.Usage.Snapshots,
			TotalBackupsUsed:         limits.Usage.Backups,
			TotalBackupGigabytesUsed: limits.Usage.BackupGigabytes,
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Limits limitsBody `json:"limits"`
	}{Limits: limitsBody{Rate: []struct{}{}, Absolute: absolute}})
}
