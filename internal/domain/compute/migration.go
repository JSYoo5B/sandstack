package compute

import "time"

const (
	MigrationTypeResize     = "resize"
	MigrationTypeCold       = "migration"
	MigrationTypeLive       = "live-migration"
	MigrationTypeEvacuation = "evacuation"

	MigrationStatusFinished  = "finished"
	MigrationStatusConfirmed = "confirmed"
	MigrationStatusReverted  = "reverted"
	MigrationStatusError     = "error"
)

// Migration is the record Nova keeps for a move of a server between flavors
// or hosts.
type Migration struct {
	ID                  int
	UUID                string
	ServerID            string
	Type                string
	Status              string
	SourceCompute       string
	SourceNode          string
	DestCompute         string
	DestNode            string
	DestHost            string
	OldFlavorInternalID int
	NewFlavorInternalID int
	UserID              string
	ProjectID           string
	CreatedAt           time.Time
	UpdatedAt           *time.Time
}
