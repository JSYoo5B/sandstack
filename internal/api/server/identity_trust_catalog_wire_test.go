package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeystoneTrustTokenCatalogUsesTrustorIDOverHTTP(t *testing.T) {
	instance := startServer(t, "")
	token, issued := issueToken(t, instance, scopedPasswordRequest)
	admin := issueAdminToken(t, instance, "").ID
	var subject struct {
		Token struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
			Project struct {
				ID string `json:"id"`
			} `json:"project"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(issued, &subject))
	trustor := subject.Token.User.ID
	create := func(caller, path, body string) string {
		status, data := keystoneRequest(t, instance, caller, http.MethodPost, path, body)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var created map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &created))
		for _, resource := range created {
			return resource.ID
		}
		return ""
	}
	service := create(admin, "/services", `{"service":{"type":"per-user"}}`)
	create(admin, "/endpoints", `{"endpoint":{"service_id":"`+service+
		`","interface":"public","url":"http://192.0.2.1/$(user_id)s"}}`)
	trustee := create(admin, "/users", `{"user":{"name":"trustee","domain_id":"default","password":"secret"}}`)
	trust := create(token, "/OS-TRUST/trusts", `{"trust":{"trustor_user_id":"`+trustor+`","trustee_user_id":"`+trustee+
		`","project_id":"`+subject.Token.Project.ID+`","impersonation":false,"roles":[{"name":"member"}]}}`)

	_, data := issueToken(t, instance, `{"auth":{"identity":{"methods":["password"],"password":{"user":{"id":"`+
		trustee+`","password":"secret"}}},"scope":{"OS-TRUST:trust":{"id":"`+trust+`"}}}}`)

	var delegated struct {
		Token struct {
			Catalog []struct {
				Type      string `json:"type"`
				Endpoints []struct {
					URL string `json:"url"`
				} `json:"endpoints"`
			} `json:"catalog"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(data, &delegated))
	var urls []string
	for _, entry := range delegated.Token.Catalog {
		if entry.Type == "per-user" {
			for _, endpoint := range entry.Endpoints {
				urls = append(urls, endpoint.URL)
			}
		}
	}
	assert.Equal(t, []string{"http://192.0.2.1/" + trustor}, urls)
}
