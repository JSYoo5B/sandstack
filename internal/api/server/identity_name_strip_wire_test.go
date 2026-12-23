package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIdentityNamesAreStrippedAsPythonDoes(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for member, collection := range map[string]string{
		"user": "/users", "group": "/groups", "project": "/projects", "domain": "/domains",
	} {
		t.Run(member, func(t *testing.T) {
			status, data := keystoneRequest(t, instance, admin, http.MethodPost, collection,
				fmt.Sprintf(`{%q:{"name":"\u001fstripped-%s\u001c"}}`, member, member))

			assert.Equal(t, http.StatusCreated, status, "%s", data)
			assert.Contains(t, string(data), fmt.Sprintf(`"name":"stripped-%s"`, member))
		})
	}
}
