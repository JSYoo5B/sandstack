package volume

const (
	DefaultQuotaGroups             = 10
	DefaultQuotaPerVolumeGigabytes = -1
	unlimitedQuota                 = -1
)

// QuotaItem is one Cinder quota resource with its limit and usage.
type QuotaItem struct {
	Resource string
	Limit    int
	InUse    int
}

// QuotaResourceNames lists the global, per-volume-type, and group quota
// resources in Cinder's registration order.
func QuotaResourceNames() []string {
	names := []string{
		"volumes", "per_volume_gigabytes", "snapshots", "gigabytes", "backups", "backup_gigabytes",
	}
	for _, volumeType := range fixtureVolumeTypes {
		names = append(names,
			"volumes_"+volumeType.Name, "gigabytes_"+volumeType.Name, "snapshots_"+volumeType.Name)
	}
	return append(names, "groups")
}

// QuotaDefaults returns Cinder's default quota for every resource.
func QuotaDefaults() []QuotaItem {
	defaults := map[string]int{
		"volumes":              DefaultQuotaVolumes,
		"per_volume_gigabytes": DefaultQuotaPerVolumeGigabytes,
		"snapshots":            DefaultQuotaSnapshots,
		"gigabytes":            DefaultQuotaGigabytes,
		"backups":              DefaultQuotaBackups,
		"backup_gigabytes":     DefaultQuotaBackupGigabytes,
		"groups":               DefaultQuotaGroups,
	}
	names := QuotaResourceNames()
	items := make([]QuotaItem, len(names))
	for i, name := range names {
		limit, ok := defaults[name]
		if !ok {
			limit = unlimitedQuota
		}
		items[i] = QuotaItem{Resource: name, Limit: limit}
	}
	return items
}

// Quotas returns the default quotas with the project's usage, counted as
// Limits counts it and split by volume type for the per-type resources.
func (s *Service) Quotas(projectID string) []QuotaItem {
	limits := s.Limits(projectID)
	usage := map[string]int{
		"volumes":          limits.Usage.Volumes,
		"snapshots":        limits.Usage.Snapshots,
		"gigabytes":        limits.Usage.Gigabytes,
		"backups":          limits.Usage.Backups,
		"backup_gigabytes": limits.Usage.BackupGigabytes,
	}
	s.mu.RLock()
	for _, volume := range s.volumes {
		if volume.ProjectID == projectID {
			typeName := VolumeTypeName(volume.TypeID)
			usage["volumes_"+typeName]++
			usage["gigabytes_"+typeName] += volume.Size
		}
	}
	for _, snapshot := range s.snapshots {
		if snapshot.ProjectID == projectID {
			typeName := VolumeTypeName(s.volumes[snapshot.VolumeID].TypeID)
			usage["snapshots_"+typeName]++
			usage["gigabytes_"+typeName] += snapshot.Size
		}
	}
	s.mu.RUnlock()
	items := QuotaDefaults()
	for i := range items {
		items[i].InUse = usage[items[i].Resource]
	}
	return items
}
