package server

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	apiplacement "github.com/JSYoo5B/sandstack/internal/api/placement"
	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appplacement "github.com/JSYoo5B/sandstack/internal/app/placement"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// placementService assembles the optional Placement service. While it is
// disabled it registers nothing, the catalog does not list it, and Compute does
// not report to it.
type placementService struct {
	enabled bool
	service *appplacement.Service
}

func newPlacement(config Config, now func() time.Time) placementService {
	return placementService{enabled: config.Placement, service: appplacement.New(now, randomUUID)}
}

func (p placementService) catalog() []identity.CatalogEntry {
	if !p.enabled {
		return nil
	}
	return []identity.CatalogEntry{{
		ServiceID:  "b0c7f3f5b0d34d0e9b7e6a3c1f52d948",
		EndpointID: "3e9a5d1c7f284b6aa0d46c8e2b17f35d",
		Type:       "placement",
		Name:       "placement",
		Path:       apiplacement.Path,
	}}
}

func (p placementService) register(
	router chi.Router, now func() time.Time, identityService *appidentity.Service,
	endpointURL func(*http.Request, string) string,
) error {
	if !p.enabled {
		return nil
	}
	enforcer, err := appplacement.NewPolicy()
	if err != nil {
		return err
	}
	apiplacement.Register(
		router, p.service, enforcer, now, identityService.TokenContext, endpointURL, openstackRequestID)
	return nil
}

// followCompute keeps the compute host's provider and allocations current. It
// reports before a request, for what the control API or the clock changed, and
// after it.
func (p placementService) followCompute(computeService *appcompute.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !p.enabled {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			computeService.ReportPlacement(p.service)
			next.ServeHTTP(w, r)
			computeService.ReportPlacement(p.service)
		})
	}
}
