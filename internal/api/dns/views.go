package dns

import (
	"bytes"
	"encoding/json"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const timeFormat = "2006-01-02T15:04:05.000000"

type selfLink struct {
	Self string `json:"self"`
}

type zoneLinks struct {
	Self string `json:"self"`
	Zone string `json:"zone"`
}

type listLinks struct {
	Self string `json:"self"`
	Next string `json:"next,omitempty"`
}

type listMetadata struct {
	TotalCount int `json:"total_count"`
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/api_v2/base.py#L32-L50
type collection[V any] struct {
	name     string
	items    []V
	links    listLinks
	metadata *listMetadata
}

func page[V any](name string, items []V, links listLinks) collection[V] {
	return collection[V]{name: name, items: items, links: links}
}

func (c collection[V]) MarshalJSON() ([]byte, error) {
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	body.WriteString(`{"` + c.name + `":`)
	if err := encoder.Encode(c.items); err != nil {
		return nil, err
	}
	body.WriteString(`,"links":`)
	if err := encoder.Encode(c.links); err != nil {
		return nil, err
	}
	if c.metadata != nil {
		body.WriteString(`,"metadata":`)
		if err := encoder.Encode(c.metadata); err != nil {
			return nil, err
		}
	}
	body.WriteByte('}')
	return body.Bytes(), nil
}

type zoneView struct {
	ID            string            `json:"id"`
	PoolID        string            `json:"pool_id"`
	ProjectID     string            `json:"project_id"`
	Name          string            `json:"name"`
	Email         string            `json:"email"`
	Description   *string           `json:"description"`
	TTL           int64             `json:"ttl"`
	Serial        int64             `json:"serial"`
	Shared        bool              `json:"shared"`
	Status        domain.Status     `json:"status"`
	Action        domain.Action     `json:"action"`
	Version       int               `json:"version"`
	Attributes    map[string]string `json:"attributes"`
	Type          domain.ZoneType   `json:"type"`
	Masters       []string          `json:"masters"`
	CreatedAt     string            `json:"created_at"`
	UpdatedAt     *string           `json:"updated_at"`
	TransferredAt *string           `json:"transferred_at"`
	Links         selfLink          `json:"links"`
}

func (c call) viewZone(zone domain.Zone) zoneView {
	masters := make([]string, len(zone.Masters))
	for i, master := range zone.Masters {
		masters[i] = master.String()
	}
	attributes := zone.Attributes
	if attributes == nil {
		attributes = map[string]string{}
	}
	return zoneView{
		ID: zone.ID, PoolID: zone.PoolID, ProjectID: zone.ProjectID, Name: zone.Name, Email: zone.Email,
		Description: zone.Description, TTL: zone.TTL, Serial: zone.Serial, Shared: zone.Shared, Status: zone.Status,
		Action: zone.Action, Version: zone.Version, Attributes: attributes, Type: zone.Type, Masters: masters,
		CreatedAt: zone.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(zone.UpdatedAt),
		TransferredAt: formatTime(zone.TransferredAt),
		Links:         selfLink{Self: c.url("/zones/" + zone.ID)},
	}
}

type recordSetView struct {
	ID          string        `json:"id"`
	ZoneID      string        `json:"zone_id"`
	ProjectID   *string       `json:"project_id"`
	Name        string        `json:"name"`
	ZoneName    string        `json:"zone_name"`
	Type        string        `json:"type"`
	Records     []string      `json:"records"`
	Description *string       `json:"description"`
	TTL         *int64        `json:"ttl"`
	Status      domain.Status `json:"status"`
	Action      domain.Action `json:"action"`
	Version     int           `json:"version"`
	CreatedAt   string        `json:"created_at"`
	UpdatedAt   *string       `json:"updated_at"`
	Links       selfLink      `json:"links"`
}

func (c call) viewRecordSet(set domain.RecordSet) recordSetView {
	records := make([]string, len(set.Records))
	for i, record := range set.Records {
		records[i] = record.Data
	}
	// An administrator without a project can add a record set to a zone.
	var projectID *string
	if set.ProjectID != "" {
		projectID = &set.ProjectID
	}
	return recordSetView{
		ID: set.ID, ZoneID: set.ZoneID, ProjectID: projectID, Name: set.Name, ZoneName: set.ZoneName,
		Type: set.Type, Records: records, Description: set.Description, TTL: set.TTL,
		Status: set.Status(), Action: set.Action(), Version: set.Version,
		CreatedAt: set.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(set.UpdatedAt),
		Links: selfLink{Self: c.url("/zones/" + set.ZoneID + "/recordsets/" + set.ID)},
	}
}

type transferRequestView struct {
	ID          string        `json:"id"`
	ZoneID      string        `json:"zone_id"`
	Description *string       `json:"description"`
	Status      domain.Status `json:"status"`
	ZoneName    string        `json:"zone_name"`
	*transferRequestDetail
	Links selfLink `json:"links"`
}

// transferRequestDetail is left out for a project that only received the
// offer.
type transferRequestDetail struct {
	ProjectID       string  `json:"project_id"`
	TargetProjectID *string `json:"target_project_id"`
	Key             string  `json:"key"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       *string `json:"updated_at"`
}

func (c call) viewTransferRequest(request domain.TransferRequest) transferRequestView {
	view := transferRequestView{
		ID: request.ID, ZoneID: request.ZoneID, Description: request.Description,
		Status: request.Status, ZoneName: request.ZoneName,
		Links: selfLink{Self: c.url("/zones/tasks/transfer_requests/" + request.ID)},
	}
	if c.service.SeesTransferDetail(c.caller, request) {
		view.transferRequestDetail = &transferRequestDetail{
			ProjectID: request.ProjectID, TargetProjectID: request.TargetProjectID, Key: request.Key,
			CreatedAt: request.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(request.UpdatedAt),
		}
	}
	return view
}

type transferAcceptView struct {
	ID        string        `json:"id"`
	RequestID string        `json:"zone_transfer_request_id"`
	ProjectID string        `json:"project_id"`
	Key       string        `json:"key"`
	Status    domain.Status `json:"status"`
	ZoneID    string        `json:"zone_id"`
	CreatedAt string        `json:"created_at"`
	UpdatedAt *string       `json:"updated_at"`
	Links     zoneLinks     `json:"links"`
}

func (c call) viewTransferAccept(accept domain.TransferAccept) transferAcceptView {
	return transferAcceptView{
		ID: accept.ID, RequestID: accept.RequestID, ProjectID: accept.ProjectID, Key: accept.Key,
		Status: accept.Status, ZoneID: accept.ZoneID,
		CreatedAt: accept.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(accept.UpdatedAt),
		Links: zoneLinks{
			Self: c.url("/zones/tasks/transfer_accepts/" + accept.ID), Zone: c.url("/zones/" + accept.ZoneID),
		},
	}
}

type quotasView struct {
	APIExportSize    int64 `json:"api_export_size"`
	RecordSetRecords int64 `json:"recordset_records"`
	ZoneRecords      int64 `json:"zone_records"`
	ZoneRecordSets   int64 `json:"zone_recordsets"`
	Zones            int64 `json:"zones"`
}

func viewQuotas(quotas domain.Quotas) quotasView {
	return quotasView{
		APIExportSize: quotas.APIExportSize, RecordSetRecords: quotas.RecordSetRecords,
		ZoneRecords: quotas.ZoneRecords, ZoneRecordSets: quotas.ZoneRecordSets, Zones: quotas.Zones,
	}
}

// links builds a list's own URL and, when the page is full, the next one.
// Designate only compares the page with the limit, so the last full page
// links to an empty one.
func (c call) links(path string, count int, limit int64, last func() string) listLinks {
	href := func(query parameters) string {
		if len(query) == 0 {
			return c.url(path)
		}
		return c.url(path) + "?" + query.encode()
	}
	links := listLinks{Self: href(c.query)}
	if count > 0 && int64(count) == limit {
		next := append(parameters{}, c.query...)
		next.take("marker")
		links.Next = href(append(next, parameter{name: "marker", value: last()}))
	}
	return links
}

func (c call) url(path string) string { return c.endpointURL(c.request, Path+path) }

func formatTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	text := value.Format(timeFormat)
	return &text
}

func viewAll[T, V any](page app.Page[T], view func(T) V) []V {
	views := make([]V, len(page.Items))
	for i, item := range page.Items {
		views[i] = view(item)
	}
	return views
}
