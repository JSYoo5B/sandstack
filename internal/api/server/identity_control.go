package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const maxAdminTokenRequest = 4 << 10

type adminTokenRequest struct {
	Scope *string `json:"scope"`
}

type adminTokenResponse struct {
	Token adminTokenBody `json:"token"`
}

type adminTokenBody struct {
	ID        string             `json:"id"`
	ExpiresAt string             `json:"expires_at"`
	User      adminTokenUser     `json:"user"`
	Project   *adminTokenProject `json:"project,omitempty"`
	System    *adminTokenSystem  `json:"system,omitempty"`
	Roles     []adminTokenRole   `json:"roles"`
}

type adminTokenUser struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Domain adminTokenRole `json:"domain"`
}

type adminTokenProject struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Domain adminTokenRole `json:"domain"`
}

type adminTokenSystem struct {
	All bool `json:"all"`
}

type adminTokenRole struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func registerIdentityControls(router chi.Router, service *appidentity.Service) {
	router.Post("/identity/invalidate-tokens", func(w http.ResponseWriter, r *http.Request) {
		service.InvalidateTokens()
		noContent(w, r)
	})
	router.Post("/identity/invalidate-token", func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Subject-Token")
		if len(tokens) != 1 || strings.TrimSpace(tokens[0]) == "" {
			http.Error(w, "One X-Subject-Token header is required", http.StatusBadRequest)
			return
		}
		service.InvalidateToken(tokens[0])
		noContent(w, r)
	})
	router.Post("/identity/admin-token", func(w http.ResponseWriter, r *http.Request) {
		system, ok := decodeAdminTokenScope(w, r)
		if !ok {
			http.Error(w, `Request body must be empty or {"scope": "project"} or {"scope": "system"}`,
				http.StatusBadRequest)
			return
		}
		token, err := service.IssueAdminToken(system)
		if err != nil {
			http.Error(w, "Unable to issue the admin token", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Subject-Token", token.ID)
		writeControlJSON(w, http.StatusCreated, adminTokenResponse{Token: newAdminTokenBody(token)})
	})
}

func decodeAdminTokenScope(w http.ResponseWriter, r *http.Request) (bool, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAdminTokenRequest))
	if err != nil {
		return false, false
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return false, true
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var request adminTokenRequest
	if err := decoder.Decode(&request); err != nil {
		return false, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return false, false
	}
	switch {
	case request.Scope == nil:
		return false, false
	case *request.Scope == "project":
		return false, true
	case *request.Scope == "system":
		return true, true
	}
	return false, false
}

func newAdminTokenBody(token identity.Token) adminTokenBody {
	body := adminTokenBody{
		ID:        token.ID,
		ExpiresAt: token.ExpiresAt.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05.000000Z"),
		User: adminTokenUser{
			ID: token.User.ID, Name: token.User.Name,
			Domain: adminTokenRole{ID: token.User.Domain.ID, Name: token.User.Domain.Name},
		},
		Roles: make([]adminTokenRole, 0, len(token.Roles)),
	}
	if token.Project != nil {
		body.Project = &adminTokenProject{
			ID: token.Project.ID, Name: token.Project.Name,
			Domain: adminTokenRole{ID: token.Project.Domain.ID, Name: token.Project.Domain.Name},
		}
	}
	if token.System {
		body.System = &adminTokenSystem{All: true}
	}
	for _, role := range token.Roles {
		body.Roles = append(body.Roles, adminTokenRole{ID: role.ID, Name: role.Name})
	}
	return body
}

func writeControlJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
