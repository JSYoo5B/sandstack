package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const maxFixtureRequest = 64 << 10

type fixtureRequest struct {
	Fixture *struct {
		Username    *string `json:"username"`
		Password    *string `json:"password"`
		ProjectName *string `json:"project_name"`
	} `json:"fixture"`
}

type fixtureView struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	DomainID    string `json:"domain_id"`
	Configured  bool   `json:"configured"`
}

func newFixtureView(fixture identity.Fixture, configured bool) fixtureView {
	return fixtureView{
		UserID:      fixture.User.ID,
		Username:    fixture.User.Name,
		ProjectID:   fixture.Project.ID,
		ProjectName: fixture.Project.Name,
		DomainID:    fixture.Project.Domain.ID,
		Configured:  configured,
	}
}

func registerIdentityControls(router chi.Router, service *appidentity.Service, adminToken string) {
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
	router.Get("/identity/fixtures", func(w http.ResponseWriter, _ *http.Request) {
		entries := service.ListFixtures()
		response := struct {
			Fixtures []fixtureView `json:"fixtures"`
		}{Fixtures: make([]fixtureView, len(entries))}
		for i, entry := range entries {
			response.Fixtures[i] = newFixtureView(entry.Fixture, entry.Configured)
		}
		writeControlJSON(w, http.StatusOK, response)
	})
	router.Post("/identity/fixtures", func(w http.ResponseWriter, r *http.Request) {
		request, ok := decodeFixtureRequest(w, r)
		if !ok {
			http.Error(
				w, "Request body must be a JSON object with a fixture username, password, and project_name",
				http.StatusBadRequest,
			)
			return
		}
		if request.Password == adminToken {
			http.Error(w, "Fixture password must differ from the SandStack admin token", http.StatusBadRequest)
			return
		}
		fixture, err := service.CreateFixture(request)
		switch {
		case errors.Is(err, appidentity.ErrInvalidFixture):
			http.Error(w, "Fixture username, password, and project name are required", http.StatusBadRequest)
		case errors.Is(err, appidentity.ErrFixtureUserExists):
			http.Error(w, "Fixture username already exists", http.StatusConflict)
		case errors.Is(err, appidentity.ErrFixtureProjectExists):
			http.Error(w, "Fixture project name already exists", http.StatusConflict)
		case err != nil:
			http.Error(w, "Unable to create the fixture", http.StatusInternalServerError)
		default:
			writeControlJSON(w, http.StatusCreated, struct {
				Fixture fixtureView `json:"fixture"`
			}{Fixture: newFixtureView(fixture, false)})
		}
	})
	router.Delete("/identity/fixtures/{userID}", func(w http.ResponseWriter, r *http.Request) {
		err := service.RemoveFixture(controlPathParam(r, "userID"))
		switch {
		case errors.Is(err, appidentity.ErrFixtureNotFound):
			http.Error(w, "Fixture not found", http.StatusNotFound)
		case errors.Is(err, appidentity.ErrFixtureConfigured):
			http.Error(w, "Configured fixtures cannot be removed", http.StatusConflict)
		case err != nil:
			http.Error(w, "Unable to remove the fixture", http.StatusInternalServerError)
		default:
			noContent(w, r)
		}
	})
}

func decodeFixtureRequest(w http.ResponseWriter, r *http.Request) (appidentity.FixtureRequest, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxFixtureRequest))
	decoder.DisallowUnknownFields()
	var body fixtureRequest
	if err := decoder.Decode(&body); err != nil {
		return appidentity.FixtureRequest{}, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return appidentity.FixtureRequest{}, false
	}
	fixture := body.Fixture
	if fixture == nil || fixture.Username == nil || fixture.Password == nil || fixture.ProjectName == nil {
		return appidentity.FixtureRequest{}, false
	}
	return appidentity.FixtureRequest{
		Username:    *fixture.Username,
		Password:    *fixture.Password,
		ProjectName: *fixture.ProjectName,
	}, true
}

func writeControlJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
