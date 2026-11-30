package volume

type Limits struct {
	MaxVolumes         int
	MaxSnapshots       int
	MaxGigabytes       int
	MaxBackups         int
	MaxBackupGigabytes int
	Usage              Usage
}

type Usage struct {
	Volumes         int
	Gigabytes       int
	Snapshots       int
	Backups         int
	BackupGigabytes int
}
