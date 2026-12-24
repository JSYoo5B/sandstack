package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	apidns "github.com/JSYoo5B/sandstack/internal/api/dns"
	"github.com/JSYoo5B/sandstack/internal/api/healthcheck"
	appdns "github.com/JSYoo5B/sandstack/internal/app/dns"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domaindns "github.com/JSYoo5B/sandstack/internal/domain/dns"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/domain/network"
)

func dnsCatalog(config Config) []identity.CatalogEntry {
	if !config.DNS {
		return nil
	}
	return []identity.CatalogEntry{{
		ServiceID:  "5c0f4c1f2f0b4f3a9a5d8e6b7c1d2e3f",
		EndpointID: "b81d6c0e4a7f4d2c93e5f0a1b2c3d4e5",
		Type:       "dns",
		Name:       "designate",
		Path:       apidns.CatalogPath,
	}}
}

func dnsHealthServices(config Config) []healthcheck.Service {
	if !config.DNS {
		return nil
	}
	return []healthcheck.Service{{Mount: apidns.CatalogPath + "/healthcheck", Reasons: []string{"OK"}}}
}

// reverseNetworking gives DNS the floating IPs it names.
type reverseNetworking struct {
	networks *appnetwork.Service
}

func (n reverseNetworking) Region() string { return appidentity.BootstrapRegionID }

func (n reverseNetworking) FloatingIPs(projectID string) []domaindns.FloatingIP {
	return n.describe(n.networks.VisibleFloatingIPs(projectID, false))
}

func (n reverseNetworking) AllFloatingIPs() []domaindns.FloatingIP {
	return n.describe(n.networks.VisibleFloatingIPs("", true))
}

func (n reverseNetworking) describe(floatingIPs []network.FloatingIP) []domaindns.FloatingIP {
	described := make([]domaindns.FloatingIP, len(floatingIPs))
	for i, floatingIP := range floatingIPs {
		described[i] = domaindns.FloatingIP{
			ID: floatingIP.ID, Region: n.Region(), Address: floatingIP.FloatingAddress.String(),
		}
	}
	return described
}

func registerDNSControls(router chi.Router, service *appdns.Service) {
	holdChanges := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldChanges(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/dns/hold-changes", holdChanges)
	router.Delete("/dns/hold-changes", holdChanges)
	router.Put("/dns/remove-stale-ptr-records", func(w http.ResponseWriter, r *http.Request) {
		service.RemoveStalePointers()
		noContent(w, r)
	})

	finish := func(change func(string) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := change(controlPathParam(r, "resourceID"))
			switch {
			case errors.Is(err, appdns.ErrZoneNotFound):
				http.Error(w, "Zone not found", http.StatusNotFound)
			case errors.Is(err, appdns.ErrImportNotFound), errors.Is(err, appdns.ErrExportNotFound):
				http.Error(w, "Task not found", http.StatusNotFound)
			case errors.Is(err, appdns.ErrTaskFinished):
				http.Error(w, "Task has already finished", http.StatusConflict)
			case err != nil:
				http.Error(w, "Zone has no change that can reach the requested outcome", http.StatusConflict)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put("/dns/zones/{resourceID}/complete-change", finish(service.CompleteChange))
	router.Put("/dns/zones/{resourceID}/fail-change", finish(service.FailChange))
	router.Put("/dns/imports/{resourceID}/complete", finish(service.CompleteImport))
	router.Put("/dns/exports/{resourceID}/complete", finish(service.CompleteExport))
}
