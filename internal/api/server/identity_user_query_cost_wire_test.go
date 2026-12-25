package server_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserListWithManyParametersStaysFastWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createGrantUser(t, instance, admin, "costly-user", "default")
	// Four characters a key keep the request line below the server's 1 MiB limit.
	unknown := repeated(200_000, "&", func(i int) string { return strconv.FormatInt(int64(i)+46656, 36) })

	status, data := timedRequest(t, instance, http.MethodGet,
		"/identity/v3/users?name=costly-user&"+unknown, "", map[string]string{"X-Auth-Token": admin})

	require.Equal(t, http.StatusOK, status, "%.300s", data)
	assert.Len(t, listedIDs(t, data, "users"), 1)
}
