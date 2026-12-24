package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	apibaremetal "github.com/JSYoo5B/sandstack/internal/api/baremetal"
	appbaremetal "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func bareMetalCatalog(config Config) []identity.CatalogEntry {
	if !config.BareMetal {
		return nil
	}
	return []identity.CatalogEntry{{
		ServiceID:  "3e7a1d5c9b2f4860a1c4e8d2f6b09357",
		EndpointID: "d41f8a6b0c3e4972b58d1e7f9a2c6053",
		Type:       "baremetal",
		Name:       "ironic",
		Path:       apibaremetal.CatalogPath,
	}}
}

func registerBareMetalControls(router chi.Router, service *appbaremetal.Service) {
	hold := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldOperations(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put("/bare-metal/hold-operations", hold)
	router.Delete("/bare-metal/hold-operations", hold)

	for name, change := range map[string]func(string) error{
		"complete-operation": func(id string) error { return service.FinishOperation(id, false) },
		"fail-operation":     func(id string) error { return service.FinishOperation(id, true) },
		"await-callback":     func(id string) error { return service.SuspendOperation(id, false) },
		"enter-hold":         func(id string) error { return service.SuspendOperation(id, true) },
	} {
		router.Put("/bare-metal/nodes/{resourceID}/"+name, func(w http.ResponseWriter, r *http.Request) {
			err := change(controlPathParam(r, "resourceID"))
			switch {
			case appbaremetal.IsNotFound(err):
				http.Error(w, "Node not found", http.StatusNotFound)
			case err != nil:
				http.Error(w, "Node has no operation that can reach the requested outcome", http.StatusConflict)
			default:
				noContent(w, r)
			}
		})
	}
}
