package compute

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	migrationTypeMicroversion        = 23
	migrationPagingMicroversion      = 59
	migrationUserProjectMicroversion = 80
)

func dateTimeRule() schemaRule {
	return func(value pyValue, path []string) *schemaError {
		if value.kind != pyString {
			return nil
		}
		if _, fault := parseServerCheckpoint("", value.text); fault != "" {
			return invalid(value, path, "%s is not a 'date-time'", value.repr())
		}
		return nil
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/migrations.py#L20-L58
func migrationListQuery(version microversion) schema {
	names := []string{"hidden", "host", "instance_uuid", "source_compute", "status", "migration_type",
		"limit", "marker", "changes-since"}
	properties := []property{
		{"hidden", multiParam(stringParameter)},
		{"host", multiParam(stringParameter)},
		{"instance_uuid", multiParam(stringParameter)},
		{"source_compute", multiParam(stringParameter)},
		{"status", multiParam(stringParameter)},
		{"migration_type", multiParam(stringParameter)},
		{"limit", singleParam(nonNegativeIntegerParameter)},
		{"marker", singleParam(stringParameter)},
		{"changes-since", singleParam(schema{typeRule("string"), dateTimeRule()})},
	}
	if version.atLeast(changesBeforeMicroversion) {
		names = append(names, "changes-before")
		properties = append(properties, property{"changes-before", singleParam(schema{typeRule("string"), dateTimeRule()})})
	}
	if version.atLeast(migrationUserProjectMicroversion) {
		names = append(names, "user_id", "project_id")
		properties = append(properties,
			property{"user_id", singleParam(stringParameter)},
			property{"project_id", singleParam(stringParameter)})
	}
	return schema{propertiesRule(properties...), closedRule(names...)}
}

type migrationBody struct {
	CreatedAt         string  `json:"created_at"`
	DestCompute       *string `json:"dest_compute"`
	DestHost          *string `json:"dest_host"`
	DestNode          *string `json:"dest_node"`
	ID                int     `json:"id"`
	InstanceUUID      string  `json:"instance_uuid"`
	NewInstanceTypeID *int    `json:"new_instance_type_id"`
	OldInstanceTypeID *int    `json:"old_instance_type_id"`
	SourceCompute     *string `json:"source_compute"`
	SourceNode        *string `json:"source_node"`
	Status            string  `json:"status"`
	UpdatedAt         *string `json:"updated_at"`
	MigrationType     string  `json:"migration_type,omitempty"`
	UUID              string  `json:"uuid,omitempty"`
	UserID            *string `json:"user_id,omitempty"`
	ProjectID         *string `json:"project_id,omitempty"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L40-L106
func describeMigration(migration domaincompute.Migration, version microversion, host bool) migrationBody {
	body := migrationBody{
		CreatedAt:    migration.CreatedAt.UTC().Format(actionTimeLayout),
		ID:           migration.ID,
		InstanceUUID: migration.ServerID,
		Status:       migration.Status,
	}
	if migration.Type != domaincompute.MigrationTypeEvacuation {
		body.NewInstanceTypeID = &migration.NewFlavorInternalID
		body.OldInstanceTypeID = &migration.OldFlavorInternalID
	}
	if migration.UpdatedAt != nil {
		updated := migration.UpdatedAt.UTC().Format(actionTimeLayout)
		body.UpdatedAt = &updated
	}
	if host {
		body.DestCompute = nullable(migration.DestCompute)
		body.DestHost = nullable(migration.DestHost)
		body.DestNode = nullable(migration.DestNode)
		body.SourceCompute = nullable(migration.SourceCompute)
		body.SourceNode = nullable(migration.SourceNode)
	}
	if version.atLeast(migrationTypeMicroversion) {
		body.MigrationType = migration.Type
	}
	if version.atLeast(migrationPagingMicroversion) {
		body.UUID = migration.UUID
	}
	if version.atLeast(migrationUserProjectMicroversion) {
		body.UserID = &migration.UserID
		body.ProjectID = &migration.ProjectID
	}
	return body
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L108-L250
func (h handler) listMigrations(w http.ResponseWriter, r *http.Request, scope requestScope) {
	paged := scope.version.atLeast(migrationPagingMicroversion)
	if paged {
		if fault := checkQuerySchema(r, migrationListQuery(scope.version)); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	own := policy.Target{"project_id": scope.projectID, "user_id": scope.userID}
	if !h.authorize(w, scope, "os_compute_api:os-migrations:index", own) {
		return
	}
	query := webob.Query(r.URL.RawQuery)
	last := func(key string) *string {
		if values := query[key]; len(values) > 0 {
			return &values[len(values)-1]
		}
		return nil
	}
	// Nova strips the parameters outside its schema before the handler reads them.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/migrations.py#L20-L32
	var userID, projectID *string
	if scope.version.atLeast(migrationUserProjectMicroversion) {
		userID, projectID = last("user_id"), last("project_id")
	}
	if (projectID == nil || *projectID == "" || *projectID != scope.projectID) &&
		!h.authorize(w, scope, "os_compute_api:os-migrations:index:all_projects", own) {
		return
	}
	host := h.policy.Authorize("os_compute_api:os-migrations:index:host", scope.credentials, own) == nil
	filter := appcompute.MigrationFilter{
		Status: last("status"), Host: last("host"), SourceCompute: last("source_compute"),
		Type: last("migration_type"), ServerID: last("instance_uuid"),
		UserID: userID, ProjectID: projectID,
	}
	limit := maxServerListLimit
	if paged {
		var fault string
		if filter.Since, filter.Before, fault = parseMigrationChanges(query, scope.version); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
		if value := last("limit"); value != nil {
			limit, _ = parseServerListLimit(*value)
		}
		filter.Sorted = true
		filter.Limit = &limit
		filter.Marker = last("marker")
	}
	// Nova compares the text with a boolean column. Databases agree only on 0 and 1.
	//
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3404-L3406
	hidden := last("hidden")
	if hidden != nil && *hidden != "0" && *hidden != "1" {
		writeFault(w, http.StatusBadRequest, "badRequest", "The migration list supports only 0 and 1 as the hidden filter.")
		return
	}
	migrations, err := h.service.ListMigrations(filter)
	if errors.Is(err, appcompute.ErrMigrationMarkerNotFound) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Marker "+*filter.Marker+" could not be found.")
		return
	}
	if hidden != nil && *hidden == "1" {
		migrations = nil
	}
	response := struct {
		Migrations []migrationBody `json:"migrations"`
		Links      []resourceLink  `json:"migrations_links,omitempty"`
	}{Migrations: make([]migrationBody, len(migrations))}
	for i, migration := range migrations {
		response.Migrations[i] = describeMigration(migration, scope.version, host)
	}
	if paged && limit > 0 && len(migrations) == limit {
		response.Links = h.migrationListLinks(r, scope.pathProject, migrations[limit-1].UUID)
	}
	writeJSON(w, http.StatusOK, response)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L126-L157
func parseMigrationChanges(query url.Values, version microversion) (*time.Time, *time.Time, string) {
	var since, before *time.Time
	if query.Has("changes-since") {
		parsed, _ := parseServerChangesSince(query.Get("changes-since"))
		since = &parsed
	}
	if version.atLeast(changesBeforeMicroversion) && query.Has("changes-before") {
		parsed, _ := parseServerCheckpoint("changes-before", query.Get("changes-before"))
		before = &parsed
		if changesOutOfOrder(since, before) {
			return nil, nil, "The value of changes-since must be less than or equal to changes-before."
		}
	}
	return since, before, ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/migrations.py#L18-L27
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
func (h handler) migrationListLinks(r *http.Request, pathProject, marker string) []resourceLink {
	query := nextLinkQuery(webob.Query(r.URL.RawQuery), marker, slices.Collect(maps.Keys(webob.Query(r.URL.RawQuery)))...)
	href := h.endpointURL(r, Path+computeProjectPath(pathProject)+"/os-migrations") + "?" + query.Encode()
	return []resourceLink{{Rel: "next", Href: href}}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L120-L148
func (h handler) listServerMigrations(w http.ResponseWriter, r *http.Request, scope requestScope) {
	_, ok := h.serverMigrationScope(w, r, scope, "os_compute_api:servers:migrations:index")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Migrations []migrationBody `json:"migrations"`
	}{Migrations: []migrationBody{}})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L150-L191
func (h handler) showServerMigration(w http.ResponseWriter, r *http.Request, scope requestScope) {
	_, ok := h.serverMigrationScope(w, r, scope, "os_compute_api:servers:migrations:show")
	if !ok {
		return
	}
	serverID := pathParam(r, "serverID")
	id := pathParam(r, "migrationID")
	migration, err := h.service.FindServerMigration(serverID, id)
	if err != nil {
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"In-progress live migration "+id+" is not found for server "+serverID+".")
		return
	}
	if migration.Type == domaincompute.MigrationTypeLive {
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Live migration "+id+" for server "+serverID+" is not in progress.")
		return
	}
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Migration "+id+" for server "+serverID+" is not live-migration.")
}

func nullable(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (h handler) serverMigrationScope(
	w http.ResponseWriter, r *http.Request, scope requestScope, rule string,
) (requestScope, bool) {
	if !scope.version.atLeast(migrationTypeMicroversion) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
		return scope, false
	}
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return scope, false
	}
	owner, found := h.service.Owner(pathParam(r, "serverID"))
	if !found || owner.ProjectID != scope.projectID {
		writeServerNotFound(w, r)
		return scope, false
	}
	return scope, true
}
