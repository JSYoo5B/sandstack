package compute

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
)

// Path is the base path of the Compute v2.1 service.
const Path = "/compute/v2.1"

const RootPath = computeRoot

type handler struct {
	service         *appcompute.Service
	servers         *appcompute.Servers
	attachments     *appcompute.Attachments
	keyPairs        *appcompute.KeyPairs
	serverGroups    *appcompute.ServerGroups
	aggregates      *appcompute.Aggregates
	images          *appimage.Service
	policy          *appcompute.Policy
	projectExists   func(string) bool
	projectForToken func(string) (string, error)
	userForToken    func(string) (string, error)
	volumeAPI       http.Handler
	tokenContext    func(string) (appidentity.TokenContext, error)
	endpointURL     func(*http.Request, string) string
}

type requestScope struct {
	projectID      string
	userID         string
	userName       string
	projectName    string
	requestID      string
	pathProject    string
	actorProjectID string
	credentials    appcompute.Credentials
	admin          bool
	version        microversion
}

// Register installs the supported Compute operations on the root router.
func Register(
	router chi.Router,
	service *appcompute.Service,
	servers *appcompute.Servers,
	attachments *appcompute.Attachments,
	keyPairs *appcompute.KeyPairs,
	serverGroups *appcompute.ServerGroups,
	aggregates *appcompute.Aggregates,
	images *appimage.Service,
	volumeAPI http.Handler,
	policy *appcompute.Policy,
	projectExists func(string) bool,
	projectForToken func(string) (string, error),
	userForToken func(string) (string, error),
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) {
	h := handler{
		service: service, servers: servers, attachments: attachments, keyPairs: keyPairs,
		serverGroups: serverGroups, policy: policy, projectExists: projectExists, projectForToken: projectForToken, userForToken: userForToken,
		tokenContext: tokenContext, endpointURL: endpointURL, aggregates: aggregates, images: images,
		volumeAPI: volumeAPI,
	}
	router.Handle(computeRoot, http.HandlerFunc(h.listVersions))
	router.Handle(computeRoot+"/", http.HandlerFunc(h.listVersions))
	router = router.With(assignRequestIDs(newRequestID))
	router.Handle(Path, http.HandlerFunc(h.showVersionDocument))
	router.Handle(Path+"/", http.HandlerFunc(h.showVersionDocument))
	router.Get(Path+"/{projectID}/", h.withScope(h.showProjectVersionDocument, false, maxMicroversion))
	show := h.withProject(closedQuery(h.showServer))
	create := h.withProject(h.createServer)
	remove := h.withProject(h.deleteServer)
	update := h.withProject(h.updateServer)
	list := h.withProject(h.listServersDetailed)
	listBasic := h.withProject(h.listServersBasic)
	showFlavor := h.withFlavorIdentity(closedQuery(h.showFlavor))
	listFlavors := h.withFlavorIdentity(h.listFlavorsDetailed)
	listFlavorsBasic := h.withFlavorIdentity(h.listFlavorsBasic)
	createFlavor := h.withProject(h.createFlavor)
	updateFlavor := h.withProject(h.updateFlavor)
	deleteFlavor := h.withProject(h.deleteFlavor)
	flavorAction := h.withProject(h.flavorAction)
	listFlavorAccess := h.withProject(closedQuery(h.listFlavorAccess))
	listFlavorExtraSpecs := h.withProject(closedQuery(h.listFlavorExtraSpecs))
	showFlavorExtraSpec := h.withProject(closedQuery(h.showFlavorExtraSpec))
	createFlavorExtraSpecs := h.withProject(h.createFlavorExtraSpecs)
	updateFlavorExtraSpec := h.withProject(h.updateFlavorExtraSpec)
	deleteFlavorExtraSpec := h.withProject(h.deleteFlavorExtraSpec)
	power := h.withProject(h.changeServerPower)
	showMetadata := h.withProject(closedQuery(h.showServerMetadata))
	replaceMetadata := h.withProject(
		h.changeServerMetadata("os_compute_api:server-metadata:update_all", service.ReplaceMetadata),
	)
	mergeMetadata := h.withProject(h.changeServerMetadata("os_compute_api:server-metadata:create", service.MergeMetadata))
	showMetadatum := h.withProject(closedQuery(h.showServerMetadatum))
	writeMetadatum := h.withProject(h.writeServerMetadatum)
	deleteMetadatum := h.withProject(h.deleteServerMetadatum)
	updateAttachment := h.withProject(h.updateAttachment)
	listAttachments := h.withProject(strictQuery(h.listAttachments, "limit", "offset"))
	createAttachment := h.withProject(h.createAttachment)
	showAttachment := h.withProject(h.showAttachment)
	deleteAttachment := h.withProject(h.deleteAttachment)
	listKeyPairs := h.withProject(strictQuery(h.listKeyPairs, "user_id", "limit", "marker"))
	createKeyPair := h.withProject(h.createKeyPair)
	showKeyPair := h.withProject(strictQuery(h.showKeyPair, "user_id"))
	deleteKeyPair := h.withProject(strictQuery(h.deleteKeyPair, "user_id"))
	listServerGroups := h.withProject(strictQuery(h.listServerGroups, "all_projects", "limit", "offset"))
	createServerGroup := h.withProject(h.createServerGroup)
	showServerGroup := h.withProject(closedQuery(h.showServerGroup))
	deleteServerGroup := h.withProject(h.deleteServerGroup)
	listAggregates := h.withProject(closedQuery(h.listAggregates))
	createAggregate := h.withProject(h.createAggregate)
	showAggregate := h.withProject(closedQuery(h.showAggregate))
	updateAggregate := h.withProject(h.updateAggregate)
	deleteAggregate := h.withProject(h.deleteAggregate)
	aggregateAction := h.withProject(h.aggregateAction)
	listActions := h.withProject(h.listServerActions)
	showAction := h.withProject(closedQuery(h.showServerAction))
	listSecurityGroups := h.withProject(closedQuery(h.listServerSecurityGroups))
	listInterfaces := h.withProject(closedQuery(h.listInterfaces))
	listAddresses := h.withProject(closedQuery(h.listServerAddresses))
	showNetworkAddresses := h.withProject(closedQuery(h.showServerNetworkAddresses))
	attachInterface := h.withProject(h.attachInterface)
	showInterface := h.withProject(closedQuery(h.showInterface))
	detachInterface := h.withProject(h.detachInterface)
	showTopology := h.withProject(closedQuery(h.showServerTopology))
	listTags := h.withProject(h.withServerTags(h.listServerTags))
	replaceTags := h.withProject(h.withServerTags(h.replaceServerTags))
	deleteTags := h.withProject(h.withServerTags(h.deleteServerTags))
	showTag := h.withProject(h.withServerTags(h.showServerTag))
	addTag := h.withProject(h.withServerTags(h.addServerTag))
	deleteTag := h.withProject(h.withServerTags(h.deleteServerTag))
	showLimits := h.withProject(strictQuery(h.showLimits, "tenant_id"))
	listUsages := h.withProject(strictQuery(h.listUsages, "start", "end", "detailed", "limit", "marker"))
	showUsage := h.withProject(strictQuery(h.showUsage, "start", "end", "limit", "marker"))
	showQuotaSet := h.withProject(strictQuery(h.showQuotaSet, "user_id"))
	showQuotaSetDetail := h.withProject(strictQuery(h.showQuotaSetDetail, "user_id"))
	showQuotaSetDefaults := h.withProject(h.showQuotaSetDefaults)
	updateQuotaSet := h.withProject(strictQuery(h.updateQuotaSet, "user_id"))
	deleteQuotaSet := h.withProject(strictQuery(h.deleteQuotaSet, "user_id"))
	showQuotaClass := h.withProject(closedQuery(h.showQuotaClass))
	updateQuotaClass := h.withProject(h.updateQuotaClass)
	listZones := h.withProject(closedQuery(h.listAvailabilityZones))
	listZonesDetailed := h.withProject(closedQuery(h.listAvailabilityZonesDetailed))
	createExternalEvents := h.withProject(h.createServerExternalEvents)
	listHypervisors := h.withProject(h.listHypervisorsBasic)
	listHypervisorsDetailed := h.withProject(h.listHypervisorsDetailed)
	showHypervisor := h.withProject(h.showHypervisor)
	showHypervisorStatistics := h.withProject(emptyQuerySchema(hypervisorUptimeMicroversion, h.showHypervisorStatistics))
	searchHypervisors := h.withProject(emptyQuerySchema(hypervisorUUIDMicroversion, h.searchHypervisors))
	listHypervisorServers := h.withProject(emptyQuerySchema(hypervisorUUIDMicroversion, h.listHypervisorServers))
	createRemoteConsole := h.withProject(h.createRemoteConsole)
	showConsoleAuthToken := h.withProject(h.showConsoleAuthToken)
	listServices := h.withProject(strictQuery(h.listComputeServices, "host", "binary"))
	showHypervisorUptime := h.withProject(emptyQuerySchema(hypervisorUptimeMicroversion, h.showHypervisorUptime))
	updateService := h.withProject(h.updateComputeService)
	listMigrations := h.withProject(h.listMigrations)
	listServerMigrations := h.withProject(closedQuery(h.listServerMigrations))
	showServerMigration := h.withProject(closedQuery(h.showServerMigration))
	showPassword := h.withProject(closedQuery(h.showServerPassword))
	clearPassword := h.withProject(h.clearServerPassword)
	showDiagnostics := h.withProject(closedQuery(h.showServerDiagnostics))
	forceComplete := h.withProject(h.forceCompleteMigration)
	abortMigration := h.withProject(h.abortMigration)
	for _, prefix := range []string{Path, Path + "/{projectID}"} {
		server := prefix + "/servers/{serverID}"
		router.Get(server, show)
		router.Put(server, update)
		router.Delete(server, remove)
		router.Post(server+"/action", power)
		router.Get(server+"/metadata", showMetadata)
		router.Put(server+"/metadata", replaceMetadata)
		router.Post(server+"/metadata", mergeMetadata)
		item := server + "/metadata/{metadataKey}"
		router.Get(item, showMetadatum)
		router.Put(item, writeMetadatum)
		router.Delete(item, deleteMetadatum)
		router.Get(server+"/topology", showTopology)
		router.Get(server+"/os-server-password", showPassword)
		router.Delete(server+"/os-server-password", clearPassword)
		router.Get(server+"/diagnostics", showDiagnostics)
		router.Get(server+"/tags", listTags)
		router.Put(server+"/tags", replaceTags)
		router.Delete(server+"/tags", deleteTags)
		router.Get(server+"/tags/{tag}", showTag)
		router.Put(server+"/tags/{tag}", addTag)
		router.Delete(server+"/tags/{tag}", deleteTag)
		router.Get(server+"/os-instance-actions", listActions)
		router.Get(server+"/os-instance-actions/{requestID}", showAction)
		router.Get(server+"/os-security-groups", listSecurityGroups)
		router.Get(server+"/os-interface", listInterfaces)
		router.Get(server+"/ips", listAddresses)
		router.Get(server+"/ips/{networkLabel}", showNetworkAddresses)
		router.Post(server+"/os-interface", attachInterface)
		router.Get(server+"/os-interface/{portID}", showInterface)
		router.Delete(server+"/os-interface/{portID}", detachInterface)
		router.Get(prefix+"/servers", listBasic)
		router.Post(prefix+"/servers", create)
		router.Get(prefix+"/servers/detail", list)
		flavor := prefix + "/flavors/{flavorID}"
		router.Get(flavor, showFlavor)
		router.Put(flavor, updateFlavor)
		router.Delete(flavor, deleteFlavor)
		router.Post(flavor+"/action", flavorAction)
		router.Get(flavor+"/os-flavor-access", listFlavorAccess)
		router.Get(prefix+"/flavors/detail", listFlavors)
		router.Get(prefix+"/flavors", listFlavorsBasic)
		router.Post(prefix+"/flavors", createFlavor)
		router.Get(flavor+"/os-extra_specs", listFlavorExtraSpecs)
		router.Post(flavor+"/os-extra_specs", createFlavorExtraSpecs)
		router.Get(flavor+"/os-extra_specs/{extraSpecKey}", showFlavorExtraSpec)
		router.Put(flavor+"/os-extra_specs/{extraSpecKey}", updateFlavorExtraSpec)
		router.Delete(flavor+"/os-extra_specs/{extraSpecKey}", deleteFlavorExtraSpec)
		router.Get(prefix+"/limits", showLimits)
		quotaSet := prefix + "/os-quota-sets/{quotaProjectID}"
		router.Get(quotaSet, showQuotaSet)
		router.Put(quotaSet, updateQuotaSet)
		router.Delete(quotaSet, deleteQuotaSet)
		router.Get(quotaSet+"/detail", showQuotaSetDetail)
		router.Get(quotaSet+"/defaults", showQuotaSetDefaults)
		quotaClass := prefix + "/os-quota-class-sets/{quotaClass}"
		router.Get(quotaClass, showQuotaClass)
		router.Put(quotaClass, updateQuotaClass)
		router.Get(prefix+"/os-availability-zone", listZones)
		router.Get(prefix+"/os-availability-zone/detail", listZonesDetailed)
		hypervisors := prefix + "/os-hypervisors"
		router.Get(hypervisors, listHypervisors)
		router.Get(hypervisors+"/detail", listHypervisorsDetailed)
		router.Get(hypervisors+"/statistics", showHypervisorStatistics)
		router.Get(hypervisors+"/{hypervisorID}", showHypervisor)
		router.Get(hypervisors+"/{hypervisorID}/search", searchHypervisors)
		router.Get(hypervisors+"/{hypervisorID}/servers", listHypervisorServers)
		router.Get(hypervisors+"/{hypervisorID}/uptime", showHypervisorUptime)
		router.Get(prefix+"/os-migrations", listMigrations)
		router.Get(server+"/migrations", listServerMigrations)
		router.Get(server+"/migrations/{migrationID}", showServerMigration)
		router.Delete(server+"/migrations/{migrationID}", abortMigration)
		router.Post(server+"/migrations/{migrationID}/action", forceComplete)
		collection := server + "/os-volume_attachments"
		router.Get(collection, listAttachments)
		router.Post(collection, createAttachment)
		router.Get(collection+"/{volumeID}", showAttachment)
		router.Put(collection+"/{volumeID}", updateAttachment)
		router.Delete(collection+"/{volumeID}", deleteAttachment)
		keyPairs := prefix + "/os-keypairs"
		router.Get(keyPairs, listKeyPairs)
		router.Post(keyPairs, createKeyPair)
		router.Get(keyPairs+"/{keyPairName}", showKeyPair)
		router.Delete(keyPairs+"/{keyPairName}", deleteKeyPair)
		serverGroups := prefix + "/os-server-groups"
		router.Get(serverGroups, listServerGroups)
		router.Post(serverGroups, createServerGroup)
		router.Get(serverGroups+"/{serverGroupID}", showServerGroup)
		router.Delete(serverGroups+"/{serverGroupID}", deleteServerGroup)
		aggregates := prefix + "/os-aggregates"
		router.Get(aggregates, listAggregates)
		router.Post(aggregates, createAggregate)
		router.Get(aggregates+"/{aggregateID}", showAggregate)
		router.Put(aggregates+"/{aggregateID}", updateAggregate)
		router.Delete(aggregates+"/{aggregateID}", deleteAggregate)
		router.Post(aggregates+"/{aggregateID}/action", aggregateAction)
		router.Get(prefix+"/os-simple-tenant-usage", listUsages)
		router.Get(prefix+"/os-simple-tenant-usage/{tenantID}", showUsage)
		router.Post(prefix+"/os-server-external-events", createExternalEvents)
		router.Post(server+"/remote-consoles", createRemoteConsole)
		router.Get(prefix+"/os-console-auth-tokens/{consoleToken}", showConsoleAuthToken)
		h.registerNetworkProxies(router, prefix)
		router.Get(prefix+"/os-services", listServices)
		router.Put(prefix+"/os-services/{serviceID}", updateService)
		h.registerRemovedResources(router, prefix)
		h.registerInstanceUsageAuditLog(router, prefix)
		h.registerHostAdministration(router, prefix)
		h.registerDiscovery(router, prefix)
		h.registerImageProxy(router, prefix)
		h.registerSecurityGroupProxy(router, prefix)
		h.registerVolumeProxy(router, prefix)
		h.registerAssistedSnapshots(router, prefix)
		h.registerBaremetalNodes(router, prefix)
		h.registerServerShares(router, prefix)
		h.registerVolumesBoot(router, prefix, serversBoot{
			index: h.listServersBasic, detail: h.listServersDetailed, create: h.createServer,
			show: closedQuery(h.showServer), update: h.updateServer, remove: h.deleteServer, action: h.changeServerPower,
		})
	}
}

func (h handler) withProject(next func(http.ResponseWriter, *http.Request, requestScope)) http.HandlerFunc {
	return h.withScope(next, true, maxMicroversion)
}

func (h handler) withFlavorIdentity(next func(http.ResponseWriter, *http.Request, requestScope)) http.HandlerFunc {
	return h.withScope(next, false, maxMicroversion)
}

func (h handler) withScope(
	next func(http.ResponseWriter, *http.Request, requestScope),
	requireProject bool,
	maximum microversion,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			authtoken.WriteRefusal(w, "Keystone")
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		userID, userErr := h.userForToken(tokens[0])
		context, contextErr := h.tokenContext(tokens[0])
		projectless := errors.Is(err, appidentity.ErrProjectScopeRequired) && userErr == nil && userID != ""
		if projectless && requireProject && !scopedOutsideProject(context, contextErr) {
			writeFault(w, http.StatusForbidden, "forbidden", "A project-scoped token is required.")
			return
		}
		if (!projectless && (err != nil || projectID == "")) || userErr != nil || userID == "" || contextErr != nil {
			authtoken.WriteRefusal(w, "Keystone")
			return
		}
		version, accepted := acceptVersion(w, r, maximum)
		if !accepted {
			return
		}

		pathProject := pathParam(r, "projectID")
		if pathProject != "" && pathProject != projectID {
			if !acceptMismatchedBody(w, r) {
				return
			}
			writeFault(w, http.StatusBadRequest, "badRequest",
				"Malformed request URL: URL's project_id '"+pathProject+
					"' doesn't match Context's project_id '"+cmp.Or(projectID, "None")+"'")
			return
		}
		if r.Method == http.MethodGet && refuseUndecodableQuery(w, r) {
			return
		}
		credentials := policyCredentials(context)
		next(w, r, requestScope{
			projectID: projectID, userID: userID, requestID: requestID(r), pathProject: pathProject,
			userName: context.UserName, projectName: context.ProjectName,
			credentials: credentials, admin: h.policy.IsAdmin(credentials), version: version,
		})
	}
}

func scopedOutsideProject(context appidentity.TokenContext, err error) bool {
	return err == nil && (context.DomainID != "" || context.System)
}

type httpFault struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const (
	jsonMediaType  = "application/json"
	faultMediaType = "application/json; charset=UTF-8"
)

func writeFault(w http.ResponseWriter, code int, kind string, message string) {
	writeBody(w, code, faultMediaType, map[string]httpFault{kind: {Code: code, Message: message}})
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	writeBody(w, code, jsonMediaType, body)
}

func writeEmpty(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", jsonMediaType)
	w.WriteHeader(code)
}

func writeBody(w http.ResponseWriter, code int, mediaType string, body any) {
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
