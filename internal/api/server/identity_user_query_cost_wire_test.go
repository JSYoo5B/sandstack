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

	assertCostFollowsSize(t, 4000, func(count int) func() {
		unknown := repeated(count, "&", func(i int) string { return strconv.FormatInt(int64(i)+46656, 36) })
		return func() {
			status, _, data := request(t, instance, http.MethodGet,
				"/identity/v3/users?name=costly-user&"+unknown, "", map[string]string{"X-Auth-Token": admin})

			require.Equal(t, http.StatusOK, status, "%.300s", data)
			assert.Len(t, listedIDs(t, data, "users"), 1)
		}
	})
}
