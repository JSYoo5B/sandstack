package volume

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	timestampLayout = "2006-01-02T15:04:05.000000"
)

type volumeResponse struct {
	Volume volumeBody `json:"volume"`
}

type volumeBody struct {
	ID                 string            `json:"id"`
	Name               *string           `json:"name"`
	ProjectID          *string           `json:"os-vol-tenant-attr:tenant_id,omitempty"`
	UserID             string            `json:"user_id"`
	Size               int               `json:"size"`
	Status             string            `json:"status"`
	CreatedAt          string            `json:"created_at"`
	UpdatedAt          *string           `json:"updated_at"`
	AvailabilityZone   string            `json:"availability_zone"`
	Description        *string           `json:"description"`
	VolumeType         string            `json:"volume_type"`
	SnapshotID         *string           `json:"snapshot_id"`
	SourceVolumeID     *string           `json:"source_volid"`
	ConsistencyGroupID *string           `json:"consistencygroup_id"`
	Attachments        []attachmentBody  `json:"attachments"`
	Metadata           map[string]string `json:"metadata"`
	ImageMetadata      map[string]string `json:"volume_image_metadata,omitempty"`
	Links              []volumeLink      `json:"links"`
	Bootable           string            `json:"bootable"`
	Encrypted          bool              `json:"encrypted"`
	ReplicationStatus  *string           `json:"replication_status"`
	Multiattach        bool              `json:"multiattach"`
	*volumeGroupFields
	*volumeServiceFields
	*volumeClusterFields
	*volumeTypeIDFields
	*volumeQuotaFields
	*volumeAdminFields
	*volumeProviderFields
	*volumeKeyFields
	*volumeHostFields
	*volumeMigrationFields
}

type volumeLink struct {
	Href string `json:"href"`
	Rel  string `json:"rel"`
}

type attachmentBody struct {
	ID           string  `json:"id"`
	AttachmentID string  `json:"attachment_id"`
	VolumeID     string  `json:"volume_id"`
	ServerID     *string `json:"server_id"`
	Device       *string `json:"device"`
	AttachedAt   *string `json:"attached_at"`
	HostName     *string `json:"host_name"`
}

func (h handler) describeVolume(r *http.Request, volume domain.Volume) volumeBody {
	attachments := []attachmentBody{}
	for _, attachment := range volume.Attachments {
		if attachment.Status != domain.AttachStatusAttached {
			continue
		}
		body := attachmentBody{
			ID:           attachment.VolumeID,
			AttachmentID: attachment.ID,
			VolumeID:     attachment.VolumeID,
			ServerID:     optionalText(attachment.ServerID),
			Device:       optionalText(attachment.Device),
			AttachedAt:   optionalTimestamp(attachment.AttachedAt),
		}
		if h.isAdmin(r) || slices.Contains(credentialsOf(r).Roles, serviceRole) {
			body.HostName = optionalText(app.AttachedHost(attachment))
		}
		attachments = append(attachments, body)
	}
	metadata := visibleMetadata(volume.Metadata, volume.AdminMetadata)
	resourcePath := projectLinkPath(r) + "/volumes/" + volume.ID
	return volumeBody{
		Multiattach:      volume.Multiattach,
		ID:               volume.ID,
		Name:             describeNullableText(volume.Name),
		Description:      describeNullableText(volume.Description),
		UserID:           volume.UserID,
		Size:             volume.Size,
		Status:           describeVolumeStatus(volume.State),
		CreatedAt:        volume.CreatedAt.UTC().Format(timestampLayout),
		UpdatedAt:        optionalTimestamp(volume.UpdatedAt),
		AvailabilityZone: app.VolumeAvailabilityZone(volume),
		VolumeType:       h.service.VolumeTypeName(volume.TypeID),
		SnapshotID:       optionalText(volume.SnapshotID),
		SourceVolumeID:   optionalText(volume.SourceVolumeID),
		Attachments:      attachments,
		Metadata:         metadata,
		Bootable:         strconv.FormatBool(volume.Bootable),
		Encrypted:        volume.EncryptionKeyID != "",
		Links: []volumeLink{
			{Href: h.endpointURL(r, Path+resourcePath), Rel: "self"},
			{Href: h.endpointURL(r, serviceRoot+resourcePath), Rel: "bookmark"},
		},
		ConsistencyGroupID:  optionalText(h.service.ConsistencyGroupID(volume.GroupID)),
		volumeGroupFields:   describeVolumeGroup(volumeVersion(r), volume.GroupID),
		volumeServiceFields: describeVolumeService(volumeVersion(r), volume),
		volumeClusterFields: describeVolumeCluster(volumeVersion(r), h.isAdmin(r)),
		volumeTypeIDFields:  describeVolumeTypeID(volumeVersion(r), app.EffectiveVolumeTypeID(volume.TypeID)),
		volumeQuotaFields:   describeVolumeQuota(volumeVersion(r)),

		volumeAdminFields:    describeVolumeAdmin(h.isAdmin(r), volume.MigrationStatus),
		volumeProviderFields: describeVolumeProvider(volumeVersion(r), h.isAdmin(r)),
		volumeKeyFields:      describeVolumeKey(volumeVersion(r), volume.EncryptionKeyID),
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L68-L79
func describeVolumeStatus(state domain.State) string {
	switch state {
	case domain.StateManaging:
		return string(domain.StateCreating)
	case domain.StateErrorManaging:
		return string(domain.StateError)
	}
	return string(state)
}

func describeNullableText(text domain.NullableText) *string {
	if !text.Valid {
		return nil
	}
	return &text.Value
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionalTimestamp(value time.Time) *string {
	if value.IsZero() {
		return nil
	}
	stamp := value.UTC().Format(timestampLayout)
	return &stamp
}

type volumeSummaryBody struct {
	ID    string       `json:"id"`
	Name  *string      `json:"name"`
	Links []volumeLink `json:"links"`
}

func (h handler) listVolumes(detail bool) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if refuseUndecodableQuery(w, r) {
			return
		}
		query, err := webob.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "The volume list query is malformed.")
			return
		}
		options, err := parseDetailListQuery(r.URL.RawQuery, "volume", volumeVersion(r), h.isAdmin(r))
		if err != nil {
			writeListQueryFault(w, err)
			return
		}
		if !h.authorize(w, r, projectID, volumeGetAllPolicy) {
			return
		}
		allProjects, err := options.allProjects("volume")
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		options.scopeToProjects("volume", allProjects)
		page, err := h.service.GetListPage(projectID, app.PageOptions{
			Filter: options.filter, AllProjects: allProjects, Marker: options.marker,
			Limit: options.limit, Offset: options.offset, Sort: options.sort,
		})
		if errors.Is(err, app.ErrListUnavailable) {
			writeFault(w, http.StatusServiceUnavailable, "serviceUnavailable", "Volume list is temporarily unavailable.")
			return
		}
		if errors.Is(err, app.ErrInvalidSortKey) {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: Invalid sort key")
			return
		}
		if errors.Is(err, app.ErrVolumeNotFound) {
			writeVolumeNotFound(w, *options.marker)
			return
		}
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list volumes.")
			return
		}
		count, err := h.countVolumes(projectID, options, allProjects)
		if err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to list volumes.")
			return
		}
		path := Path + projectLinkPath(r) + "/volumes"
		if detail {
			path += "/detail"
		}
		volumes := make([]any, len(page.Volumes))
		for i, volume := range page.Volumes {
			if detail {
				volumes[i] = h.describeDetailedVolume(r, volume)
			} else {
				volumes[i] = h.describeVolumeSummary(r, volume)
			}
		}
		next := countedNextMarker(options, page.NextMarker, count, page.Volumes,
			func(item domain.Volume) string { return item.ID })
		writeJSON(w, http.StatusOK, struct {
			Volumes []any        `json:"volumes"`
			Links   []volumeLink `json:"volumes_links,omitempty"`
			Count   *int         `json:"count,omitempty"`
		}{Volumes: volumes, Links: h.detailListLinks(r, query, path, next), Count: count})
	}
}

func (h handler) describeVolumeSummary(r *http.Request, volume domain.Volume) volumeSummaryBody {
	resourcePath := projectLinkPath(r) + "/volumes/" + volume.ID
	return volumeSummaryBody{
		ID:   volume.ID,
		Name: describeNullableText(volume.Name),
		Links: []volumeLink{
			{Href: h.endpointURL(r, Path+resourcePath), Rel: "self"},
			{Href: h.endpointURL(r, serviceRoot+resourcePath), Rel: "bookmark"},
		},
	}
}

func (h handler) showVolume(w http.ResponseWriter, r *http.Request, projectID string) {
	volumeID := pathParam(r, "volumeID")
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy) {
		return
	}
	volume, err := h.service.Get(projectID, volumeID)
	if errors.Is(err, app.ErrDetailUnavailable) {
		writeFault(w, http.StatusServiceUnavailable, "serviceUnavailable", "Volume details are temporarily unavailable.")
		return
	}
	if errors.Is(err, app.ErrVolumeNotFound) {
		writeVolumeNotFound(w, volumeID)
		return
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the volume.")
		return
	}
	writeJSON(w, http.StatusOK, volumeResponse{Volume: h.describeDetailedVolume(r, volume)})
}
