// Package dns serves the Designate v2 API.
package dns

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const (
	// CatalogPath is the base URL to which Gophercloud adds its API version.
	CatalogPath = "/dns"
	// Path is the base path of the DNS v2 routes.
	Path = CatalogPath + "/v2"
)

type handler struct {
	service      *app.Service
	tokenContext func(string) (appidentity.TokenContext, error)
	endpointURL  func(*http.Request, string) string
	newRequestID func() string
	hasProject   func(string) bool
}

// Register installs the supported DNS operations on the root router.
func Register(
	router chi.Router,
	service *app.Service,
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
	hasProject func(string) bool,
) {
	h := handler{
		service: service, tokenContext: tokenContext, endpointURL: endpointURL, newRequestID: newRequestID,
		hasProject: hasProject,
	}
	router.Get(CatalogPath, h.listVersions)
	router.Get(CatalogPath+"/", h.listVersions)

	const (
		zones            = Path + "/zones"
		zone             = zones + "/{zone_id}"
		recordSets       = zone + "/recordsets"
		recordSet        = recordSets + "/{recordset_id}"
		transferRequests = zones + "/tasks/transfer_requests"
		transferRequest  = transferRequests + "/{zone_transfer_request_id}"
		transferAccepts  = zones + "/tasks/transfer_accepts"
		transferAccept   = transferAccepts + "/{transfer_accept_id}"
		shares           = zone + "/shares"
		share            = shares + "/{zone_share_id}"
		imports          = zones + "/tasks/imports"
		exports          = zones + "/tasks/exports"
		floatingIPs      = Path + floatingIPsPath
		floatingIP       = floatingIPs + "/{floating_ip_key}"
		pools            = Path + "/pools"
		tlds             = Path + "/tlds"
		tld              = tlds + "/{tld_id}"
		blacklists       = Path + "/blacklists"
		blacklist        = blacklists + "/{blacklist_id}"
		tsigKeys         = Path + "/tsigkeys"
		tsigKey          = tsigKeys + "/{tsigkey_id}"
		quotas           = Path + "/quotas"
		projectQuotas    = quotas + "/{project_id}"
	)
	for _, route := range []struct {
		method  string
		pattern string
		handle  operation
	}{
		{http.MethodGet, zones, h.listZones},
		{http.MethodPost, zones, h.createZone},
		{http.MethodGet, zone, h.showZone},
		{http.MethodPatch, zone, h.updateZone},
		{http.MethodDelete, zone, h.deleteZone},
		{http.MethodGet, zone + "/nameservers", h.listNameServers},
		{http.MethodGet, Path + "/recordsets", h.listAllRecordSets},
		{http.MethodGet, Path + "/recordsets/{recordset_id}", h.locateRecordSet},
		{http.MethodGet, recordSets, h.listRecordSets},
		{http.MethodPost, recordSets, h.createRecordSet},
		{http.MethodGet, recordSet, h.showRecordSet},
		{http.MethodPut, recordSet, h.updateRecordSet},
		{http.MethodDelete, recordSet, h.deleteRecordSet},
		{http.MethodPost, zone + "/tasks/transfer_requests", h.createTransferRequest},
		{http.MethodPost, transferRequests, h.createNamedTransferRequest},
		{http.MethodGet, transferRequests, h.listTransferRequests},
		{http.MethodGet, transferRequest, h.showTransferRequest},
		{http.MethodPatch, transferRequest, h.updateTransferRequest},
		{http.MethodDelete, transferRequest, h.deleteTransferRequest},
		{http.MethodGet, transferAccepts, h.listTransferAccepts},
		{http.MethodPost, transferAccepts, h.createTransferAccept},
		{http.MethodGet, transferAccept, h.showTransferAccept},
		{http.MethodGet, shares, h.listShares},
		{http.MethodPost, shares, h.createShare},
		{http.MethodGet, share, h.showShare},
		{http.MethodDelete, share, h.deleteShare},
		{http.MethodGet, imports, h.listImports},
		{http.MethodPost, imports, h.createImport},
		{http.MethodGet, imports + "/{import_id}", h.showImport},
		{http.MethodDelete, imports + "/{zone_import_id}", h.deleteImport},
		{http.MethodPost, zone + "/tasks/export", h.createExport},
		{http.MethodGet, exports, h.listExports},
		{http.MethodGet, exports + "/{export_id}", h.showExport},
		{http.MethodDelete, exports + "/{zone_export_id}", h.deleteExport},
		{http.MethodPost, zone + "/tasks/abandon", h.abandonZone},
		{http.MethodPost, zone + "/tasks/xfr", h.transferZone},
		{http.MethodPost, zone + "/tasks/pool_move", h.moveZone},
		{http.MethodGet, floatingIPs, h.listFloatingIPs},
		{http.MethodGet, floatingIP, h.showFloatingIP},
		{http.MethodPatch, floatingIP, h.updateFloatingIP},
		{http.MethodGet, pools, h.listPools},
		{http.MethodGet, pools + "/{pool_id}", h.showPool},
		{http.MethodGet, tlds, h.listTLDs},
		{http.MethodPost, tlds, h.createTLD},
		{http.MethodGet, tld, h.showTLD},
		{http.MethodPatch, tld, h.updateTLD},
		{http.MethodDelete, tld, h.deleteTLD},
		{http.MethodGet, blacklists, h.listBlacklists},
		{http.MethodPost, blacklists, h.createBlacklist},
		{http.MethodGet, blacklist, h.showBlacklist},
		{http.MethodPatch, blacklist, h.updateBlacklist},
		{http.MethodDelete, blacklist, h.deleteBlacklist},
		{http.MethodGet, tsigKeys, h.listTSIGKeys},
		{http.MethodPost, tsigKeys, h.createTSIGKey},
		{http.MethodGet, tsigKey, h.showTSIGKey},
		{http.MethodPatch, tsigKey, h.updateTSIGKey},
		{http.MethodDelete, tsigKey, h.deleteTSIGKey},
		{http.MethodGet, quotas, h.showOwnQuotas},
		{http.MethodGet, projectQuotas, h.showQuotas},
		{http.MethodPatch, projectQuotas, h.updateQuotas},
		{http.MethodDelete, projectQuotas, h.resetQuotas},
		{http.MethodGet, Path + "/limits", h.showLimits},
	} {
		serve := h.serve(route.handle, identifiersOf(route.pattern), "application/json")
		// Pecan ignores a trailing slash.
		for _, pattern := range []string{route.pattern, route.pattern + "/"} {
			router.Method(route.method, pattern, serve)
		}
	}
	router.Get(exports+"/{export_id}/export", h.serve(h.readExport, []string{"export_id"}, zoneFileType).ServeHTTP)

	// Pecan looks these names up as controllers, not as zone IDs.
	missing, refused := Unrouted(newRequestID), RefuseMethod(newRequestID)
	for _, name := range []string{"/recordsets", "/nameservers", "/shares"} {
		router.Method(http.MethodGet, zones+name, missing)
		router.Method(http.MethodPatch, zones+name, refused)
		router.Method(http.MethodDelete, zones+name, refused)
	}
	router.Method(http.MethodPost, zones+"/recordsets", missing)
	router.Method(http.MethodPost, zones+"/shares", missing)
	router.Handle(zones+"/tasks", missing)
	for _, name := range []string{"/tasks/transfer_requests", "/tasks/export", "/tasks/xfr", "/tasks/pool_move"} {
		router.Method(http.MethodGet, zone+name, missing)
	}
	router.Handle(zone+"/*", below(zoneControllers, missing, refused))
	router.Handle(zones+"/tasks/*", below(taskControllers, missing, refused))
	router.Method(http.MethodGet, Path+"/limits/{name}", refused)
}

// Known paths below a zone and below the tasks of all zones.
var (
	zoneControllers = regexp.MustCompile(
		`^((recordsets|shares)(/[^/]+)?|nameservers|tasks/(transfer_requests|export|abandon|xfr|pool_move))?/?$`)
	taskControllers = regexp.MustCompile(
		`^((transfer_requests|transfer_accepts|imports|exports)(/[^/]+)?|exports/[^/]+/export)/?$`)
)

// below answers what no operation took. A known path refuses the method.
// Under an unknown name the zone controller refuses POST and PUT as well,
// while the other methods find nothing. The tasks have no such controller.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/v2/controllers/rest.py
func below(known *regexp.Regexp, missing, refused http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rest := chi.URLParam(r, "*")
		changes := r.Method == http.MethodPost || r.Method == http.MethodPut
		inTasks := known == taskControllers || rest == "tasks" || strings.HasPrefix(rest, "tasks/")
		if known.MatchString(rest) || changes && !inTasks {
			refused.ServeHTTP(w, r)
			return
		}
		missing.ServeHTTP(w, r)
	}
}

// identifiersOf lists the path parameters that have to be UUIDs. A project ID
// is free text, and the key of a floating IP starts with a region.
func identifiersOf(pattern string) []string {
	return slices.DeleteFunc(pathParameters(pattern), func(name string) bool {
		return name == "project_id" || name == "floating_ip_key"
	})
}

func (h handler) listVersions(w http.ResponseWriter, r *http.Request) {
	type link struct {
		Href string `json:"href"`
		Rel  string `json:"rel"`
	}
	type version struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Updated string `json:"updated"`
		Links   []link `json:"links"`
	}
	links := []link{
		{Href: h.endpointURL(r, Path), Rel: "self"},
		{Href: "https://docs.openstack.org/api-ref/dns", Rel: "help"},
	}
	// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/versions.py
	versions := []version{
		{ID: "v2", Status: "SUPPORTED", Updated: "2022-06-29T00:00:00Z", Links: links},
		{ID: "v2.0", Status: "SUPPORTED", Updated: "2022-06-29T00:00:00Z", Links: links},
		{ID: "v2.1", Status: "SUPPORTED", Updated: "2023-01-25T00:00:00Z", Links: links},
		{ID: "v2.2", Status: "SUPPORTED", Updated: "2025-08-25T00:00:00Z", Links: links},
		{ID: "v2.3", Status: "SUPPORTED", Updated: "2026-04-06T00:00:00Z", Links: links},
		{ID: "v2.4", Status: "CURRENT", Updated: "2026-04-13T00:00:00Z", Links: links},
	}
	writeJSON(w, http.StatusOK, map[string][]version{"versions": versions})
}
