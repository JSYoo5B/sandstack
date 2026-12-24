package dns

import "time"

type TransferRequest struct {
	ID              string
	ZoneID          string
	ZoneName        string
	ProjectID       string
	TargetProjectID *string
	Description     *string
	Key             string
	Status          Status
	CreatedAt       time.Time
	UpdatedAt       *time.Time
}

type TransferAccept struct {
	ID        string
	RequestID string
	ZoneID    string
	ProjectID string
	Key       string
	Status    Status
	CreatedAt time.Time
	UpdatedAt *time.Time
}
