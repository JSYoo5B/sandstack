package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	apibaremetal "github.com/JSYoo5B/sandstack/internal/api/baremetal"
	apicompute "github.com/JSYoo5B/sandstack/internal/api/compute"
	apidns "github.com/JSYoo5B/sandstack/internal/api/dns"
	"github.com/JSYoo5B/sandstack/internal/api/healthcheck"
	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	apiimage "github.com/JSYoo5B/sandstack/internal/api/image"
	apiloadbalancer "github.com/JSYoo5B/sandstack/internal/api/loadbalancer"
	apinetwork "github.com/JSYoo5B/sandstack/internal/api/network"
	apiplacement "github.com/JSYoo5B/sandstack/internal/api/placement"
	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
	appbaremetal "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appdns "github.com/JSYoo5B/sandstack/internal/app/dns"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/sandbox"
	appshare "github.com/JSYoo5B/sandstack/internal/app/share"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/domain/image"
	"github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/domain/volume"
	memoryidentity "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

// New assembles an independent in-memory sandbox with the primary fixture.
func New(config Config) (http.Handler, error) {
	return assemble(config, time.Now)
}

func assemble(config Config, now func() time.Time) (http.Handler, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	publicURL, err := publicOrigin(config.PublicURL)
	if err != nil {
		return nil, err
	}

	domain := identity.Domain{ID: appidentity.DefaultDomainID, Name: appidentity.DefaultDomainName}
	fixture := identity.Fixture{
		User: identity.User{
			ID: "3f6112f0567a4d82b94ecc2e7398cae1", Name: config.Username, Domain: domain,
		},
		Project: identity.Project{
			ID: "b61cd510a075482f8b00e527107a6496", Name: config.ProjectName, Domain: domain,
		},
		Role: identity.Role{ID: appidentity.MemberRoleID, Name: "member"},
	}
	keys := newKeyManager(config, now)
	placement := newPlacement(config, now)
	identityService, err := appidentity.New(appidentity.Bootstrap{
		AdminPassword:   config.AdminPassword,
		Fixture:         fixture,
		FixturePassword: config.Password,
		Catalog: append([]identity.CatalogEntry{apiidentity.KeystoneCatalogEntry(), {
			ServiceID:  "f1746a2a9de3473aa728b42dd5da3c7d",
			EndpointID: "8adbd297bb4a4551a7fe5676a5fece03",
			Type:       "compute",
			Name:       "nova",
			Path:       apicompute.Path,
		}, {
			ServiceID:  "930ac12606054fe897303ea77383770c",
			EndpointID: "6fd74ac16c5246e1bc9a765172237049",
			Type:       "network",
			Name:       "neutron",
			Path:       apinetwork.CatalogPath,
		}, {
			ServiceID:  "fa5eee918aad4975b49e8ffa7010629f",
			EndpointID: "a2fbad23b2084836bff2ecf5f6ca4ed2",
			Type:       "image",
			Name:       "glance",
			Path:       apiimage.CatalogPath,
		}, {
			ServiceID:  "2913d077918c4299aac9f4bbdbe7d993",
			EndpointID: "0f336234de5b4d42b7fd18b895c21438",
			Type:       "block-storage",
			Name:       "cinder",
			Path:       apivolume.Path,
		}}, slices.Concat(
			keys.catalog(), loadBalancerCatalog(config), dnsCatalog(config), placement.catalog(),
			bareMetalCatalog(config))...),
	}, time.Hour, now, randomID, memoryidentity.NewResources(), memoryidentity.New(),
		memoryidentity.NewApplicationCredentials(), rand.Reader)
	if err != nil {
		return nil, err
	}
	identityService.WithResourceIDs(randomHexID).
		WithCredentials(memoryidentity.NewCredentials(), randomUUIDHex)
	created := now().UTC()
	imageFixture := image.Image{
		ID:              "962a0750-d2e0-4400-88e0-a9ad35758eac",
		Name:            "fixture-image",
		ProjectID:       appidentity.AdminProjectID,
		Visibility:      image.VisibilityPublic,
		ContainerFormat: image.ContainerFormatBare,
		DiskFormat:      image.DiskFormatQCOW2,
		CreatedAt:       created,
		UpdatedAt:       created,
	}
	imageService := appimage.New(imageFixture, now, fixtureImageData, randomUUID)
	networkService := appnetwork.NewWithExternalNetwork(network.Network{
		ID:        "43d92fea-ce36-4d02-aba4-29806839f902",
		Name:      "fixture-network",
		ProjectID: fixture.Project.ID,
	}, network.Network{
		ID:        "6c5a1e4f-0d3b-4f0e-9a76-2b8f1c3d9e10",
		Name:      "public",
		ProjectID: appidentity.AdminProjectID,
	}, network.Subnet{
		ID:      "9e7d3c2b-1a0f-4e8d-b7c6-5a4f3e2d1c0b",
		Name:    "public-subnet",
		CIDR:    netip.MustParsePrefix("203.0.113.0/24"),
		Gateway: netip.MustParseAddr("203.0.113.1"),
		AllocationPools: []network.AllocationPool{{
			Start: netip.MustParseAddr("203.0.113.2"),
			End:   netip.MustParseAddr("203.0.113.254"),
		}},
	}, randomUUID).WithDefaultSubnetPools(network.SubnetPool{
		ID:               "3f0c5b7e-6d2a-4c19-8e4b-7a1d9c5e2f60",
		Name:             "shared-default-subnetpool-v4",
		ProjectID:        appidentity.AdminProjectID,
		IPVersion:        4,
		Prefixes:         []netip.Prefix{netip.MustParsePrefix("10.0.0.0/22")},
		DefaultPrefixLen: 26,
		MinPrefixLen:     8,
		MaxPrefixLen:     32,
	}, network.SubnetPool{
		ID:               "b81e4d2f-59c7-4a36-9f0d-2c6e8b3a7d15",
		Name:             "shared-default-subnetpool-v6",
		ProjectID:        appidentity.AdminProjectID,
		IPVersion:        6,
		Prefixes:         []netip.Prefix{netip.MustParsePrefix("fd4c:7a1e:5b00::/56")},
		DefaultPrefixLen: 64,
		MinPrefixLen:     64,
		MaxPrefixLen:     128,
	}).WithClock(now)
	volumeService := appvolume.NewWithImageLookup(volume.Volume{
		ID:        "7b37635e-be9b-4bfb-bc2e-d163b75921e6",
		Name:      volume.NullableText{Value: "fixture-volume", Valid: true},
		ProjectID: fixture.Project.ID,
		UserID:    fixture.User.ID,
		Size:      1,
		CreatedAt: created,
		UpdatedAt: created,
	}, now, randomUUID, imageService).
		WithTransferKeys(randomTransferKey).
		WithImageUploads(imageService)
	if config.CompleteVolumeOperations {
		volumeService.WithCompletedOperations()
	}
	serverFixture := compute.Server{
		ID:               "d8ba25c2-8224-4e09-88ef-fab16c654770",
		Name:             "fixture-server",
		ProjectID:        fixture.Project.ID,
		UserID:           fixture.User.ID,
		ImageID:          imageFixture.ID,
		FlavorID:         appcompute.FixtureFlavorID,
		CreatedAt:        created,
		UpdatedAt:        created,
		LaunchedAt:       created,
		PowerState:       compute.PowerRunning,
		Placed:           true,
		AvailabilityZone: appcompute.DefaultAvailabilityZone,
		BootOwner: compute.BootOwner{
			UserName: fixture.User.Name, ProjectName: fixture.Project.Name, Roles: "member,reader",
		},
	}
	computeService := appcompute.New(serverFixture, now, volumeService, compute.Action{
		Name:      compute.ActionCreate,
		ServerID:  serverFixture.ID,
		RequestID: openstackRequestID(),
		ProjectID: serverFixture.ProjectID,
		UserID:    serverFixture.UserID,
		StartTime: created,
	}).WithFlavorIDs(randomUUID)
	volumeService.WithAttachedServers(appcompute.NewVolumeEvents(computeService, volumeService, appcompute.ActionRequest{
		ProjectID: appidentity.AdminProjectID, UserID: appidentity.AdminUserID, Admin: true,
	}, openstackRequestID))
	shareService := appshare.New()
	computeService.WithShares(shareService, randomUUID)
	keyPairs := appcompute.NewKeyPairs(now, rand.Reader)
	servers := appcompute.NewServers(
		computeService, imageService, networkService, volumeService, keyPairs, randomUUID, randomPassword,
	).WithReclaimInterval(config.ReclaimInstanceInterval)
	loadBalancers, err := newLoadBalancers(
		networkService, amphoraHosting{compute: computeService, images: imageService}, keys, now)
	if err != nil {
		return nil, err
	}
	dnsService, err := appdns.New(reverseNetworking{networks: networkService}, now, randomUUID, randomIndex)
	if err != nil {
		return nil, err
	}
	bareMetal, err := appbaremetal.New(now, randomUUID, randomIndex)
	if err != nil {
		return nil, err
	}
	journal := sandbox.NewRequestJournal(128)
	state := sandbox.NewState(
		identityService.Reset,
		computeService.Reset, keyPairs.Reset, networkService.Reset, imageService.Reset, volumeService.Reset,
		shareService.Reset, keys.service.Reset, loadBalancers.Reset, dnsService.Reset,
		placement.service.Reset, bareMetal.Reset, journal.Reset,
	)

	router := chi.NewRouter()
	endpointURL := func(r *http.Request, path string) string {
		return resolveEndpointURL(publicURL, r, path)
	}
	authenticate := authTokenMiddleware(identityService, endpointURL)
	authToken := func(next http.Handler) http.Handler { return limitDeclaredBodies(authenticate(next)) }
	services := router.With(
		guardSandboxState(state), reclaimDeletedServers(servers), placement.followCompute(computeService),
		recordServiceRequests(journal), authToken,
	)
	identityRouter := chi.NewRouter()
	identityRouter.Use(
		guardSandboxState(state), recordServiceRequests(journal), authToken,
		apiidentity.AuthorizeCallers(identityService, endpointURL, openstackRequestID),
		apiidentity.PreprocessRequests(identityRouter, openstackRequestID),
	)
	apiidentity.Register(identityRouter, identityService, endpointURL, openstackRequestID)
	apiidentity.RegisterUnrouted(identityRouter)
	computePolicy, err := appcompute.NewPolicy()
	if err != nil {
		return nil, err
	}
	volumePolicy, err := appvolume.NewPolicy()
	if err != nil {
		return nil, err
	}
	volumeAPI := chi.NewRouter()
	apivolume.Register(
		volumeAPI, volumeService, identityService.ProjectForToken, identityService.UserForToken,
		identityService.TokenContext, identityService.HasProject, volumePolicy, endpointURL, openstackRequestID,
		apivolume.MaxVersion,
	)
	apicompute.Register(
		services, computeService, servers, appcompute.NewAttachments(computeService, volumeService), keyPairs,
		appcompute.NewServerGroups(computeService, randomUUID),
		appcompute.NewAggregates(computeService, randomUUID), imageService, volumeAPI,
		computePolicy, identityService.HasProject,
		identityService.ProjectForToken, identityService.UserForToken, identityService.TokenContext,
		endpointURL, openstackRequestID,
	)
	apinetwork.Register(services, networkService,
		identityService.ProjectForToken, identityService.TokenContext,
		endpointURL, openstackRequestID)
	apiimage.Register(services, imageService, identityService.TokenContext, endpointURL, openstackRequestID)
	apivolume.Register(
		services, volumeService, identityService.ProjectForToken, identityService.UserForToken,
		identityService.TokenContext, identityService.HasProject, volumePolicy, endpointURL, openstackRequestID,
		apivolume.MaxVersion,
	)
	if err := keys.register(services, now, identityService, endpointURL); err != nil {
		return nil, err
	}
	if config.LoadBalancer {
		apiloadbalancer.Register(
			services, loadBalancers, identityService.TokenContext, endpointURL, openstackRequestID)
	}
	if config.DNS {
		apidns.Register(services, dnsService, identityService.TokenContext, endpointURL, openstackRequestID,
			identityService.HasProject)
	}
	if err := placement.register(services, now, identityService, endpointURL); err != nil {
		return nil, err
	}
	if config.BareMetal {
		apibaremetal.Register(services, bareMetal, identityService.TokenContext, endpointURL, openstackRequestID)
	}
	registerControlRoutes(router, state, config.AdminToken,
		func(r chi.Router) { registerIdentityControls(r, identityService) },
		func(r chi.Router) { registerComputeControls(r, computeService, servers) },
		func(r chi.Router) { registerNetworkControls(r, networkService, identityService.HasProject) },
		func(r chi.Router) { registerImageControls(r, imageService, identityService.HasProject) },
		func(r chi.Router) { registerVolumeControls(r, volumeService, identityService.HasProject) },
		func(r chi.Router) {
			registerShareControls(r, shareService, fixture.Project.ID, identityService.HasProject)
		},
		keys.registerControls,
		func(r chi.Router) {
			if config.LoadBalancer {
				registerLoadBalancerControls(r, loadBalancers)
			}
		},
		func(r chi.Router) {
			if config.DNS {
				registerDNSControls(r, dnsService)
			}
		},
		func(r chi.Router) {
			if config.BareMetal {
				registerBareMetalControls(r, bareMetal)
			}
		},
		func(r chi.Router) { registerRequestJournal(r, journal) },
	)
	unrouted := func(path string, handler http.Handler, ownsMethods bool) unroutedService {
		return unroutedService{path: path, handler: guardSandboxState(state)(authToken(handler)), ownsMethods: ownsMethods}
	}
	network := unrouted(apinetwork.Path, apinetwork.Unrouted(identityService.TokenContext, openstackRequestID), false)
	network.refuse = guardSandboxState(state)(authToken(
		apinetwork.RefuseMethod(identityService.TokenContext, openstackRequestID)))
	image := unrouted(apiimage.Path, apiimage.Unrouted(identityService.TokenContext, openstackRequestID), false)
	image.refuse = guardSandboxState(state)(authToken(
		apiimage.RefuseMethod(identityService.TokenContext, openstackRequestID)))
	choices := unroutedService{
		path:        apicompute.RootPath,
		handler:     guardSandboxState(state)(apicompute.VersionChoices(endpointURL)),
		ownsMethods: true,
	}
	extensions, preflightMounts := []unroutedService{}, keys.preflightMounts()
	if config.LoadBalancer {
		extensions = append(extensions, unrouted(
			apiloadbalancer.CatalogPath, apiloadbalancer.Unrouted(loadBalancers, openstackRequestID), true))
		preflightMounts = append(preflightMounts, apiloadbalancer.CatalogPath)
	}
	if config.DNS {
		dns := unrouted(apidns.CatalogPath, apidns.Unrouted(openstackRequestID), false)
		dns.refuse = guardSandboxState(state)(authToken(apidns.RefuseMethod(openstackRequestID)))
		extensions = append(extensions, dns)
		preflightMounts = append(preflightMounts, apidns.CatalogPath)
	}
	if placement.enabled {
		extensions = append(extensions, unrouted(
			apiplacement.Path, apiplacement.Unrouted(openstackRequestID), true))
	}
	if config.BareMetal {
		preflightMounts = append(preflightMounts, apibaremetal.CatalogPath)
	}
	registerUnrouted(router, append(extensions,
		unrouted(apicompute.Path, apicompute.Unrouted(identityService.TokenContext, openstackRequestID), true),
		choices,
		network,
		image,
		unrouted(apivolume.Path, apivolume.Unrouted(identityService.TokenContext, openstackRequestID), true),
	)...)
	identityPath := strings.TrimSuffix(apiidentity.KeystoneCatalogEntry().Path, "/v3")
	identityHandler := apiidentity.NormalizeURLs(identityRouter)
	serviceRouter := apiimage.AnswerPreflight(
		apiimage.NegotiateVersion(apinetwork.AcceptJSONSuffix(apinetwork.AcceptPathAliases(keys.acceptJSONSuffix(router)))))
	return healthcheck.Mount(answerPreflight(identityPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == identityPath || strings.HasPrefix(r.URL.Path, identityPath+"/") {
			identityHandler.ServeHTTP(w, r)
			return
		}
		serviceRouter.ServeHTTP(w, r)
	}), preflightMounts...), slices.Concat(
		healthServices(identityPath), keys.healthServices(), dnsHealthServices(config))...), nil
}

// reclaimDeletedServers stands in for Nova's periodic reclaim task. It runs
// before each service request, so reclaiming depends only on the clock.
func reclaimDeletedServers(servers *appcompute.Servers) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			servers.ReclaimDeleted()
			next.ServeHTTP(w, r)
		})
	}
}

// healthServices lists the services whose upstream API mounts a health check.
// Nova mounts none, and Keystone configures no backends for its own.
func healthServices(identityPath string) []healthcheck.Service {
	const suffix = "/healthcheck"
	disableByFile := []string{"OK"}
	return []healthcheck.Service{
		{Mount: apinetwork.CatalogPath + suffix, Reasons: disableByFile},
		{Mount: apiimage.CatalogPath + suffix, Reasons: disableByFile},
		{Mount: mountPath(apivolume.Path) + suffix, Reasons: disableByFile, RequestID: openstackRequestID},
		{Mount: identityPath + suffix, RequestID: openstackRequestID},
	}
}

func resolveEndpointURL(origin *url.URL, r *http.Request, path string) string {
	if origin != nil {
		return origin.ResolveReference(&url.URL{Path: path}).String()
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host, Path: path}).String()
}

func randomID() string {
	var entropy [16]byte
	rand.Read(entropy[:])
	return base64.RawURLEncoding.EncodeToString(entropy[:])
}

// passwordSymbols are the groups Nova draws generated admin passwords from.
var passwordSymbols = []string{"23456789", "ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnopqrstuvwxyz"}

const passwordLength = 12

func randomPassword() string {
	symbols := strings.Join(passwordSymbols, "")
	password := make([]byte, 0, passwordLength)
	for _, group := range passwordSymbols {
		password = append(password, group[randomIndex(len(group))])
	}
	for len(password) < passwordLength {
		password = append(password, symbols[randomIndex(len(symbols))])
	}
	for i := len(password) - 1; i > 0; i-- {
		j := randomIndex(i + 1)
		password[i], password[j] = password[j], password[i]
	}
	return string(password)
}

func randomIndex(n int) int {
	value, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(value.Int64())
}

func randomHexID() string {
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(entropy[:])
}

const transferKeyLength = 16

func randomTransferKey() string {
	var entropy [transferKeyLength / 2]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(entropy[:])
}

func openstackRequestID() string {
	return "req-" + randomUUID()
}

func randomUUIDHex() string {
	return strings.ReplaceAll(randomUUID(), "-", "")
}

func randomUUID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}
