package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4587
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4604-L4693
func TestNovaDeleteDuringHeldBackupRotatesOlderBackupsWire(t *testing.T) {
	server := newBackupServer(t)
	oldest := server.backup(t, server.member, "2")
	newest := server.backup(t, server.member, "2")
	server.control(t, "/hold-images")
	held := server.backup(t, server.member, "1")

	status, _, body := computeCall(t, server.instance, server.member, http.MethodDelete, "/servers/"+server.id, "")

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for id, expected := range map[string]int{
		oldest: http.StatusNotFound, newest: http.StatusOK, held: http.StatusNotFound,
	} {
		status, _ := server.image(t, id)
		assert.Equal(t, expected, status)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2543-L2558
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3561-L3575
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/policies/image.py#L38-L51
func TestNovaServerOwnerKeepsImageOfAdminShelveWire(t *testing.T) {
	for _, test := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"unshelve", http.MethodPost, "/action", `{"unshelve":null}`, http.StatusAccepted},
		{"delete", http.MethodDelete, "", "", http.StatusNoContent},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServerWithSecondFixture(t, "")
			serverID, _ := bootSecondProjectServer(t, instance, "owned-elsewhere")
			admin, owner := issueAdminToken(t, instance, "").ID, authenticateSecond(t, instance).Token()
			status, _, body := computeCall(t, instance, admin, http.MethodPost,
				"/servers/"+serverID+"/action", `{"shelve":null}`)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			shelvedImages := func() int {
				status, _, body := request(t, instance, http.MethodGet,
					imagesPath+"?name=owned-elsewhere-shelved", "", map[string]string{"X-Auth-Token": admin})
				require.Equal(t, http.StatusOK, status, "%s", body)
				var listed struct {
					Images []json.RawMessage `json:"images"`
				}
				require.NoError(t, json.Unmarshal(body, &listed))
				return len(listed.Images)
			}
			require.Equal(t, 1, shelvedImages())

			status, _, body = computeCall(t, instance, owner, test.method, "/servers/"+serverID+test.path, test.body)

			require.Equal(t, test.status, status, "%s", body)
			assert.Equal(t, 1, shelvedImages())
		})
	}
}
