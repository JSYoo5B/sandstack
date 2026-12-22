package volume

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	volumeTenantAttributePolicy    = "volume_extension:volume_tenant_attribute"
	volumeHostAttributePolicy      = "volume_extension:volume_host_attribute"
	volumeMigrationAttributePolicy = "volume_extension:volume_mig_status_attribute"
)

type volumeHostFields struct {
	Host *string `json:"os-vol-host-attr:host"`
}

type volumeMigrationFields struct {
	MigrationStatus *string `json:"os-vol-mig-status-attr:migstat"`
	NameID          *string `json:"os-vol-mig-status-attr:name_id"`
}

func (h handler) addVolumeAttributes(r *http.Request, body *volumeBody, volume domain.Volume) {
	project := credentialsOf(r).ProjectID
	if h.allowed(r, project, volumeTenantAttributePolicy) {
		body.ProjectID = &volume.ProjectID
	}
	if h.allowed(r, project, volumeHostAttributePolicy) {
		fields := &volumeHostFields{}
		if !volume.Unscheduled {
			host := app.VolumeHost
			fields.Host = &host
		}
		body.volumeHostFields = fields
	}
	if h.allowed(r, project, volumeMigrationAttributePolicy) {
		body.volumeMigrationFields = &volumeMigrationFields{MigrationStatus: optionalText(volume.MigrationStatus)}
	}
}
