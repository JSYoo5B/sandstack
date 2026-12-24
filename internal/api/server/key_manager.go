package server

import (
	"crypto/rand"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	"github.com/JSYoo5B/sandstack/internal/api/healthcheck"
	apiidentity "github.com/JSYoo5B/sandstack/internal/api/identity"
	apikeymanager "github.com/JSYoo5B/sandstack/internal/api/keymanager"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	appkeymanager "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// keyManager assembles the optional Key Manager service. While it is disabled
// it registers nothing and the catalog does not list it.
type keyManager struct {
	enabled bool
	service *appkeymanager.Service
}

func newKeyManager(config Config, now func() time.Time) keyManager {
	return keyManager{enabled: config.KeyManager, service: appkeymanager.New(now, randomUUID, rand.Reader)}
}

func (k keyManager) catalog() []identity.CatalogEntry {
	if !k.enabled {
		return nil
	}
	return []identity.CatalogEntry{{
		ServiceID:  "5d0c4d6be0b64b0f8a4a6d3f0c1f7e92",
		EndpointID: "c27be0a7e1f94d6f9b8f3a5f64d2b1a0",
		Type:       "key-manager",
		Name:       "barbican",
		Path:       apikeymanager.Path,
	}}
}

func (k keyManager) register(
	router chi.Router, now func() time.Time, identityService *appidentity.Service,
	endpointURL func(*http.Request, string) string,
) error {
	if !k.enabled {
		return nil
	}
	enforcer, err := appkeymanager.NewPolicy()
	if err != nil {
		return err
	}
	apikeymanager.Register(
		router, k.service, enforcer, now, identityService.TokenContext, endpointURL,
		func(r *http.Request) string {
			return authtoken.Challenge(endpointURL(r, mountPath(apiidentity.KeystoneCatalogEntry().Path)))
		},
		openstackRequestID,
	)
	return nil
}

func (k keyManager) healthServices() []healthcheck.Service {
	if !k.enabled {
		return nil
	}
	return []healthcheck.Service{{Mount: apikeymanager.Path + "/healthcheck", Reasons: []string{"OK"}}}
}

func (k keyManager) acceptJSONSuffix(next http.Handler) http.Handler {
	if !k.enabled {
		return next
	}
	return apikeymanager.AcceptJSONSuffix(next)
}

func (k keyManager) preflightMounts() []string {
	if !k.enabled {
		return nil
	}
	return []string{apikeymanager.Path}
}

func (k keyManager) registerControls(router chi.Router) {
	if !k.enabled {
		return
	}
	hold := func(w http.ResponseWriter, r *http.Request) {
		k.service.HoldOrders(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/key-manager/hold-orders", hold)
	router.Delete("/key-manager/hold-orders", hold)

	finish := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := k.service.FinishOrder(controlPathParam(r, "orderID"), failed)
			switch {
			case errors.Is(err, appkeymanager.ErrOrderNotFound):
				http.Error(w, "Order not found", http.StatusNotFound)
			case errors.Is(err, appkeymanager.ErrOrderNotPending):
				http.Error(w, "The order is not pending", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the order", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	router.Put("/key-manager/orders/{orderID}/complete-create", finish(false))
	router.Put("/key-manager/orders/{orderID}/fail-create", finish(true))
}
