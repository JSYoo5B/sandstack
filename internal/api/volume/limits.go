package volume

import "net/http"

type limitsBody struct {
	Rate     []struct{}         `json:"rate"`
	Absolute absoluteLimitsBody `json:"absolute"`
}

type absoluteLimitsBody struct {
	MaxTotalVolumes          int `json:"maxTotalVolumes"`
	MaxTotalSnapshots        int `json:"maxTotalSnapshots"`
	MaxTotalVolumeGigabytes  int `json:"maxTotalVolumeGigabytes"`
	MaxTotalBackups          int `json:"maxTotalBackups"`
	MaxTotalBackupGigabytes  int `json:"maxTotalBackupGigabytes"`
	TotalVolumesUsed         int `json:"totalVolumesUsed"`
	TotalGigabytesUsed       int `json:"totalGigabytesUsed"`
	TotalSnapshotsUsed       int `json:"totalSnapshotsUsed"`
	TotalBackupsUsed         int `json:"totalBackupsUsed"`
	TotalBackupGigabytesUsed int `json:"totalBackupGigabytesUsed"`
}

func (h handler) showLimits(w http.ResponseWriter, _ *http.Request, projectID string) {
	limits := h.service.Limits(projectID)
	writeJSON(w, http.StatusOK, struct {
		Limits limitsBody `json:"limits"`
	}{Limits: limitsBody{
		Rate: []struct{}{},
		Absolute: absoluteLimitsBody{
			MaxTotalVolumes:          limits.MaxVolumes,
			MaxTotalSnapshots:        limits.MaxSnapshots,
			MaxTotalVolumeGigabytes:  limits.MaxGigabytes,
			MaxTotalBackups:          limits.MaxBackups,
			MaxTotalBackupGigabytes:  limits.MaxBackupGigabytes,
			TotalVolumesUsed:         limits.Usage.Volumes,
			TotalGigabytesUsed:       limits.Usage.Gigabytes,
			TotalSnapshotsUsed:       limits.Usage.Snapshots,
			TotalBackupsUsed:         limits.Usage.Backups,
			TotalBackupGigabytesUsed: limits.Usage.BackupGigabytes,
		},
	}})
}
