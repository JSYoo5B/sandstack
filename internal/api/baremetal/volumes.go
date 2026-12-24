package baremetal

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	domain "github.com/JSYoo5B/sandstack/internal/domain/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

// volumeMembers are what the "fields" argument may name.
var volumeMembers = map[string][]string{
	app.VolumeConnectors.Name: {
		"connector_id", "created_at", "extra", "links", "node_uuid", "type", "updated_at", "uuid",
	},
	app.VolumeTargets.Name: {
		"boot_index", "created_at", "extra", "links", "node_uuid", "properties", "updated_at", "uuid",
		"volume_id", "volume_type",
	},
}

// routeVolume serves /volume, and the same below a node, where only the lists
// are allowed.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/volume.py
func (c call) routeVolume(node string) error {
	if len(c.path) == 0 {
		return c.choose(methods{"GET": withoutArguments(func(c call) error { return c.showVolumeLinks(node) })})
	}
	kind := app.VolumeConnectors
	switch {
	case c.caller.Minor < 32 || len(c.path) > 2:
		return abort(http.StatusNotFound)
	case c.path[0] == "targets":
		kind = app.VolumeTargets
	case c.path[0] != "connectors":
		return abort(http.StatusNotFound)
	}
	nested := node != ""
	if len(c.path) == 1 {
		missing := func(call) error { return invalid("Missing mandatory parameter: %s_uuid", kind.Name) }
		return c.choose(methods{
			"GET":  func(c call) error { return c.listVolumes(kind, node) },
			"POST": func(c call) error { return c.createVolume(kind, nested) }, "PATCH": missing, "DELETE": missing,
		})
	}
	uuid := c.path[1]
	identified := func(operate operation) operation {
		return func(c call) error {
			if !uuids.IsLike(uuid) {
				return invalid("Expected UUID for %s_uuid: %s", kind.Name, uuid)
			}
			return operate(c)
		}
	}
	return c.choose(methods{
		"GET":   identified(func(c call) error { return c.showVolume(kind, uuid, nested) }),
		"PATCH": identified(func(c call) error { return c.updateVolume(kind, uuid, nested) }),
		"DELETE": identified(withoutArguments(func(c call) error {
			return c.empty(http.StatusNoContent, c.service.DeleteVolume(c.caller, kind, uuid, nested))
		})),
	})
}

func (c call) showVolumeLinks(node string) error {
	if c.caller.Minor < 32 {
		return notFound("The API is not supported for this version")
	}
	if err := c.service.CheckVolumes(c.caller); err != nil {
		return err
	}
	resource, prefix := "volume", ""
	if node != "" {
		resource, prefix = "nodes", node+"/volume/"
	}
	return c.reply(http.StatusOK, map[string]any{
		"links": c.links(resource, prefix), "connectors": c.links(resource, prefix+"connectors"),
		"targets": c.links(resource, prefix+"targets"),
	})
}

func (c call) renderVolume(kind app.VolumeKind, volume domain.Volume) map[string]any {
	view := app.VolumeAttributes(volume)
	delete(view, "id")
	view["links"] = c.links("volume/"+kind.Name+"s", volume.UUID)
	return view
}

func (c call) listVolumes(kind app.VolumeKind, parent string) error {
	arguments := c.arguments(append([]string{"node", "fields", "detail"}, pageArguments...)...)
	filter := ""
	if node := arguments.uuidOrName("node"); node != nil {
		filter = *node
	}
	page, fields, detail := arguments.page(), arguments.list("fields"), arguments.boolean("detail")
	if arguments.err != nil {
		return arguments.err
	}
	if err := checkListed(fields, volumeMembers[kind.Name]); err != nil {
		return err
	}
	full := detail != nil && *detail
	volumes, err := c.service.Volumes(c.caller, kind, parent, filter, page)
	if err != nil {
		return err
	}
	var extra []pair
	switch {
	case full && len(fields) > 0:
		return invalid("Can't fetch a subset of fields with 'detail' set")
	case full:
		extra = flags(map[string]*bool{"detail": detail})
	case fields == nil:
		fields = kind.Defaults
	}
	views := make([]map[string]any, len(volumes))
	for i, volume := range volumes {
		views[i] = c.renderVolume(kind, volume)
	}
	return c.replyList(kind.Name+"s", "volume/"+kind.Name+"s", views, page, fields, extra...)
}

func (c call) createVolume(kind app.VolumeKind, nested bool) error {
	body, err := c.object(kind.Name)
	if err != nil {
		return err
	}
	volume, err := c.service.CreateVolume(c.caller, kind, body, nested)
	if err != nil {
		return err
	}
	return c.created("volume/"+kind.Name+"s", volume.UUID, c.renderVolume(kind, volume))
}

func (c call) showVolume(kind app.VolumeKind, uuid string, nested bool) error {
	arguments := c.arguments("fields")
	fields := arguments.list("fields")
	if arguments.err != nil {
		return arguments.err
	}
	if err := checkListed(fields, volumeMembers[kind.Name]); err != nil {
		return err
	}
	volume, err := c.service.Volume(c.caller, kind, uuid, nested)
	if err != nil {
		return err
	}
	return c.replyFields(c.renderVolume(kind, volume), fields)
}

func (c call) updateVolume(kind app.VolumeKind, uuid string, nested bool) error {
	patch, err := c.document()
	if err != nil {
		return err
	}
	volume, err := c.service.UpdateVolume(c.caller, kind, uuid, patch, nested)
	if err != nil {
		return err
	}
	return c.reply(http.StatusOK, c.renderVolume(kind, volume))
}
