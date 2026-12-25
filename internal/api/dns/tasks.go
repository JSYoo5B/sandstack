package dns

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const zoneFileType = "text/dns"

type importView struct {
	ID        string        `json:"id"`
	Status    domain.Status `json:"status"`
	Message   *string       `json:"message"`
	ZoneID    *string       `json:"zone_id"`
	ProjectID string        `json:"project_id"`
	CreatedAt string        `json:"created_at"`
	UpdatedAt *string       `json:"updated_at"`
	Version   int           `json:"version"`
	Links     taskLinks     `json:"links"`
}

type exportView struct {
	importView
	Location *string `json:"location"`
}

type taskLinks struct {
	Self   string `json:"self"`
	Zone   string `json:"zone,omitempty"`
	Export string `json:"export,omitempty"`
}

func (c call) viewImport(task domain.Task) importView {
	view := importView{
		ID: task.ID, Status: task.Status, Message: task.Message, ZoneID: task.ZoneID, ProjectID: task.ProjectID,
		CreatedAt: task.CreatedAt.Format(timeFormat), UpdatedAt: formatTime(task.UpdatedAt), Version: task.Version,
		Links: taskLinks{Self: c.url("/zones/tasks/imports/" + task.ID)},
	}
	if task.ZoneID != nil {
		view.Links.Zone = c.url("/zones/" + *task.ZoneID)
	}
	return view
}

func (c call) viewExport(task domain.Task) exportView {
	view := exportView{importView: c.viewImport(task), Location: task.Location}
	view.Links = taskLinks{Self: c.url("/zones/tasks/exports/" + task.ID)}
	if task.Location != nil {
		view.Links.Export = view.Links.Self + "/export"
	}
	return view
}

func (h handler) createImport(c call) error {
	data, err := c.readBody()
	if err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return &app.Error{Kind: app.KindUnknown}
	}
	text, attributes, hasAttributes := string(data), any(nil), false
	switch mediaType, _, _ := strings.Cut(c.request.Header.Get("Content-Type"), ";"); strings.TrimSpace(mediaType) {
	case zoneFileType:
	case "application/json":
		text, attributes, hasAttributes, err = readImport(data)
		if err != nil {
			return err
		}
	default:
		return &app.Error{
			Kind: "unsupported_content_type", Message: "Content-type must be text/dns or application/json",
		}
	}
	task, err := h.service.CreateImport(c.caller, text, attributes, hasAttributes)
	if err != nil {
		return err
	}
	view := c.viewImport(task)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusAccepted, view)
	return nil
}

// readImport reads the JSON form of an import.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/controllers/zones/tasks/imports.py
func readImport(data []byte) (text string, attributes any, hasAttributes bool, err error) {
	body, err := decodeBody(data)
	if len(data) == 0 || err != nil && !errors.Is(err, errEmptyBody) {
		return "", nil, false, &app.Error{Kind: app.KindBadRequest, Message: "Invalid JSON body"}
	}
	object, ok := body.(*app.Object)
	if !ok {
		return "", nil, false, &app.Error{Kind: app.KindUnknown}
	}
	file, ok := object.Get("zonefile")
	if !ok {
		return "", nil, false, &app.Error{
			Kind:    app.KindBadRequest,
			Message: `The "zonefile" field is required when using application/json content type`,
		}
	}
	text, ok = file.(string)
	if !ok {
		return "", nil, false, &app.Error{Kind: app.KindUnknown}
	}
	attributes, hasAttributes = object.Get("attributes")
	return text, attributes, hasAttributes, nil
}

func (h handler) listImports(c call) error {
	return listTasks(c, "imports", h.service.ListImports, c.viewImport,
		func(view importView) string { return view.ID })
}

func (h handler) showImport(c call) error {
	task, err := h.service.GetImport(c.caller, c.path("import_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewImport(task))
	return nil
}

func (h handler) deleteImport(c call) error {
	if err := h.service.DeleteImport(c.caller, c.path("zone_import_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}

func (h handler) createExport(c call) error {
	task, err := h.service.CreateExport(c.caller, c.path("zone_id"))
	if err != nil {
		return err
	}
	view := c.viewExport(task)
	c.Header().Set("Location", view.Links.Self)
	writeJSON(c, http.StatusAccepted, view)
	return nil
}

func (h handler) listExports(c call) error {
	return listTasks(c, "exports", h.service.ListExports, c.viewExport,
		func(view exportView) string { return view.ID })
}

func (h handler) showExport(c call) error {
	task, err := h.service.GetExport(c.caller, c.path("export_id"))
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, c.viewExport(task))
	return nil
}

func (h handler) deleteExport(c call) error {
	if err := h.service.DeleteExport(c.caller, c.path("zone_export_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}

func (h handler) readExport(c call) error {
	file, err := h.service.ReadExport(c.caller, c.path("export_id"))
	if err != nil {
		return err
	}
	c.Header().Set("Content-Type", zoneFileType+"; charset=UTF-8")
	_, _ = c.Write([]byte(file))
	return nil
}

func listTasks[V any](
	c call, name string, find func(app.Caller, app.ListQuery) (app.Page[domain.Task], error),
	view func(domain.Task) V, id func(V) string,
) error {
	query, err := c.listQuery(app.TaskSortKeys, "status", "message", "zone_id")
	if err != nil {
		return err
	}
	found, err := find(c.caller, query)
	if err != nil {
		return err
	}
	views := viewAll(found, view)
	links := c.links("/zones/tasks/"+name, len(views), query.Limit,
		func() string { return id(views[len(views)-1]) })
	response := page(name, views, links)
	response["metadata"] = listMetadata{TotalCount: found.Total}
	writeJSON(c, http.StatusOK, response)
	return nil
}
