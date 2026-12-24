package server_test

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const taskTimeLayout = "2006-01-02T15:04:05.000000"

const tasksGoneMessage = "The Tasks API is no longer available. Use the interoperable image import API " +
	"and GET /v2/images/{image_id}/tasks instead."

func TestGophercloudTasksAPIIsGone(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewImageV2(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()

	_, createErr := tasks.Create(ctx, client, tasks.CreateOpts{
		Type: "import",
		Input: map[string]any{
			"image_properties": map[string]any{"container_format": "bare", "disk_format": "raw"},
			"import_from":      "http://example.invalid/image.raw",
		},
	}).Extract()
	_, getErr := tasks.Get(ctx, client, "00000000-0000-4000-8000-000000000000").Extract()
	_, listErr := tasks.List(client, tasks.ListOpts{
		Limit: 1, SortKey: "status", SortDir: "asc", Status: tasks.TaskStatusSuccess,
	}).AllPages(ctx)

	for _, err := range []error{createErr, getErr, listErr} {
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusGone), "%v", err)
		assert.ErrorContains(t, err, tasksGoneMessage)
	}
}

func TestGophercloudReadsImportTaskOfImage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	authResult, ok := provider.GetAuthResult().(tokens.CreateResult)
	require.True(t, ok)
	user, err := authResult.ExtractUser()
	require.NoError(t, err)
	project, err := authResult.ExtractProject()
	require.NoError(t, err)
	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "task image", DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Stage(ctx, client, created.ID, bytes.NewReader(qcow2Bytes([]byte("data")...))).ExtractErr())
	type imageTask struct {
		ID        string         `json:"id"`
		Type      string         `json:"type"`
		Status    string         `json:"status"`
		Owner     string         `json:"owner"`
		ImageID   string         `json:"image_id"`
		UserID    string         `json:"user_id"`
		RequestID string         `json:"request_id"`
		Input     map[string]any `json:"input"`
		Result    map[string]any `json:"result"`
		Message   *string        `json:"message"`
		CreatedAt string         `json:"created_at"`
		ExpiresAt string         `json:"expires_at"`
	}
	readTasks := func() []imageTask {
		t.Helper()
		var body struct {
			Tasks []imageTask `json:"tasks"`
		}
		_, err := client.Get(ctx, client.ServiceURL("images", created.ID, "tasks"), &body, nil)
		require.NoError(t, err)
		return body.Tasks
	}
	require.Empty(t, readTasks())

	result := imageimport.Create(ctx, client, created.ID, imageimport.CreateOpts{Name: imageimport.GlanceDirectMethod})
	require.NoError(t, result.ExtractErr())
	found := readTasks()

	require.Len(t, found, 1)
	task := found[0]
	assert.Equal(t, "api_image_import", task.Type)
	assert.Equal(t, string(tasks.TaskStatusSuccess), task.Status)
	assert.Equal(t, project.ID, task.Owner)
	assert.Equal(t, created.ID, task.ImageID)
	assert.Equal(t, user.ID, task.UserID)
	assert.Equal(t, result.Header.Get("X-Openstack-Request-Id"), task.RequestID)
	assert.Equal(t, map[string]any{
		"image_id":   created.ID,
		"import_req": map[string]any{"method": map[string]any{"name": "glance-direct", "uri": ""}},
		"backend":    []any{nil},
	}, task.Input)
	assert.Equal(t, map[string]any{"image_id": created.ID}, task.Result)
	require.NotNil(t, task.Message)
	assert.Empty(t, *task.Message)
	createdAt, err := time.Parse(taskTimeLayout, task.CreatedAt)
	require.NoError(t, err)
	expiresAt, err := time.Parse(taskTimeLayout, task.ExpiresAt)
	require.NoError(t, err)
	assert.Equal(t, 48*time.Hour, expiresAt.Sub(createdAt))
}
