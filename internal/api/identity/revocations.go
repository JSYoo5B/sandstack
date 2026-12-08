package identity

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/go-chi/chi/v5"
)

const revocationEventsPath = identityPath + "/OS-REVOKE/events"

type revocationEventBody struct {
	UserID        *string `json:"user_id,omitempty"`
	ProjectID     *string `json:"project_id,omitempty"`
	DomainID      *string `json:"domain_id,omitempty"`
	DomainScopeID *string `json:"domain_scope_id,omitempty"`
	RoleID        *string `json:"role_id,omitempty"`
	TrustID       *string `json:"OS-TRUST:trust_id,omitempty"`
	ConsumerID    *string `json:"OS-OAUTH1:consumer_id,omitempty"`
	AccessTokenID *string `json:"OS-OAUTH1:access_token_id,omitempty"`
	AuditID       *string `json:"audit_id,omitempty"`
	AuditChainID  *string `json:"audit_chain_id,omitempty"`
	ExpiresAt     string  `json:"expires_at,omitempty"`
	IssuedBefore  string  `json:"issued_before"`
	RevokedAt     string  `json:"revoked_at"`
}

func registerRevocations(router chi.Router, h handler) {
	getAndHead(router, revocationEventsPath, h.listRevocationEvents)
}

func (h handler) listRevocationEvents(w http.ResponseWriter, r *http.Request) {
	events, err := h.service.ListRevocationEvents(authToken(r), func() (string, error) {
		return revocationSinceQuery(r.URL.RawQuery)
	})
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_revoke_events", unexpectedMessage)
		return
	}
	body := struct {
		Events []revocationEventBody `json:"events"`
		Links  projectListLinks      `json:"links"`
	}{
		Events: make([]revocationEventBody, 0, len(events)),
		Links:  projectListLinks{Self: h.endpointURL(r, revocationEventsPath)},
	}
	for _, event := range events {
		body.Events = append(body.Events, describeRevocationEvent(event))
	}
	writeJSON(w, r, http.StatusOK, body)
}

func revocationSinceQuery(raw string) (string, error) {
	// Werkzeug decodes the whole query as UTF-8 before constructing its
	// multidict. Percent-encoded bytes instead use its URL-quote error codec.
	if !utf8.ValidString(raw) {
		return "", appidentity.ErrUnexpected
	}
	for _, part := range strings.Split(raw, "&") {
		key, value, _ := strings.Cut(part, "=")
		if decodeOAuth2FormValue(key) == "since" {
			return decodeOAuth2FormValue(value), nil
		}
	}
	return "", nil
}

func describeRevocationEvent(event domainidentity.RevocationEvent) revocationEventBody {
	body := revocationEventBody{
		UserID: event.UserID, ProjectID: event.ProjectID, DomainID: event.DomainID,
		DomainScopeID: event.DomainScopeID, RoleID: event.RoleID, TrustID: event.TrustID,
		ConsumerID: event.ConsumerID, AccessTokenID: event.AccessTokenID,
		AuditID: event.AuditID, AuditChainID: event.AuditChainID,
		IssuedBefore: revocationTime(event.IssuedBefore), RevokedAt: revocationTime(event.RevokedAt),
	}
	if event.ExpiresAt != nil {
		body.ExpiresAt = event.ExpiresAt.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05Z")
	}
	return body
}

func revocationTime(at time.Time) string {
	// Keystone common.utils.isotime floors precision even with subsecond=True.
	return at.UTC().Truncate(time.Second).Format(tokenTimeLayout)
}
