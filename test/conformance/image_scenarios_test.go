package conformance

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/members"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imagePayload(t *testing.T) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("..", "..", "internal", "api", "server", "fixtures", "blank.qcow2"))
	require.NoError(t, err)
	return payload
}

func imageLifecycle(t *testing.T, env *Env) {
	payload := imagePayload(t)
	client := env.Primary().Image()
	name := env.Name("image")

	created, err := images.Create(env.Ctx(), client, images.CreateOpts{
		Name:            name,
		ContainerFormat: "bare",
		DiskFormat:      "qcow2",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+created.ID, func(ctx context.Context) error {
		return images.Delete(ctx, client, created.ID).ExtractErr()
	})

	assert.Equal(t, images.ImageStatusQueued, created.Status)

	err = imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(payload)).ExtractErr()
	require.NoError(t, err)
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created.ID)
	})
	fetched, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, fetched.Name)
	assert.Equal(t, images.ImageStatusActive, fetched.Status)
	assert.Equal(t, int64(len(payload)), fetched.SizeBytes)
	assert.Equal(t, int64(1048576), fetched.VirtualSize)

	pages, err := images.List(client, images.ListOpts{Name: name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	err = images.Delete(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
	_, err = images.Get(env.Ctx(), client, created.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = images.Delete(env.Ctx(), client, created.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func imageUpdate(t *testing.T, env *Env) {
	client := env.Primary().Image()
	created := createImage(t, env, client, env.Name("update"), nil)

	updated := updateImage(t, env, client, created.ID, images.ReplaceImageName{NewName: env.Name("renamed")})
	assert.Equal(t, env.Name("renamed"), updated.Name)
	updated = updateImage(t, env, client, created.ID, images.UpdateImageProperty{
		Op: images.AddOp, Name: "sscf_note", Value: "first",
	})
	assert.Equal(t, "first", updated.Properties["sscf_note"])
	updated = updateImage(t, env, client, created.ID, images.UpdateImageProperty{
		Op: images.ReplaceOp, Name: "sscf_note", Value: "second",
	})
	assert.Equal(t, "second", updated.Properties["sscf_note"])
	updated = updateImage(t, env, client, created.ID, images.UpdateImageProperty{
		Op: images.RemoveOp, Name: "sscf_note",
	})
	assert.NotContains(t, updated.Properties, "sscf_note")
	updated = updateImage(t, env, client, created.ID, images.ReplaceImageMinDisk{NewMinDisk: 1})
	assert.Equal(t, 1, updated.MinDiskGigabytes)
	updated = updateImage(t, env, client, created.ID, images.ReplaceImageMinRam{NewMinRam: 512})
	assert.Equal(t, 512, updated.MinRAMMegabytes)
	updated = updateImage(t, env, client, created.ID, images.ReplaceImageTags{NewTags: []string{"sscf-a"}})
	assert.Equal(t, []string{"sscf-a"}, updated.Tags)
	updated = updateImage(t, env, client, created.ID, images.ReplaceImageHidden{NewHidden: true})
	assert.True(t, updated.Hidden)
	updated = updateImage(t, env, client, created.ID, images.UpdateVisibility{Visibility: images.ImageVisibilityPrivate})
	assert.Equal(t, images.ImageVisibilityPrivate, updated.Visibility)

	_, err := images.Update(env.Ctx(), client, created.ID, images.UpdateOpts{
		images.ReplaceImageMinDisk{NewMinDisk: -1},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	updated = updateImage(t, env, client, created.ID, images.ReplaceImageProtected{NewProtected: true})
	assert.True(t, updated.Protected)
	err = images.Delete(env.Ctx(), client, created.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	updated = updateImage(t, env, client, created.ID, images.ReplaceImageProtected{NewProtected: false})
	assert.False(t, updated.Protected)

	err = images.Delete(env.Ctx(), client, created.ID).ExtractErr()
	require.NoError(t, err)
}

func imageTags(t *testing.T, env *Env) {
	client := env.Primary().Image()
	created := createImage(t, env, client, env.Name("tags"), nil)

	require.NoError(t, imageTagRequest(env, client, http.MethodPut, created.ID, "sscf-first"))
	require.NoError(t, imageTagRequest(env, client, http.MethodPut, created.ID, "sscf-second"))
	require.NoError(t, imageTagRequest(env, client, http.MethodPut, created.ID, "sscf-first"))
	tagged, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"sscf-first", "sscf-second"}, tagged.Tags)

	pages, err := images.List(client, images.ListOpts{
		Name: created.Name, Tags: []string{"sscf-first", "sscf-second"},
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	require.NoError(t, imageTagRequest(env, client, http.MethodDelete, created.ID, "sscf-first"))
	err = imageTagRequest(env, client, http.MethodDelete, created.ID, "sscf-first")
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	pages, err = images.List(client, images.ListOpts{
		Name: created.Name, Tags: []string{"sscf-first"},
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err = images.ExtractImages(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)
}

func imageListing(t *testing.T, env *Env) {
	client := env.Primary().Image()
	names := []string{env.Name("list-a"), env.Name("list-b"), env.Name("list-c")}
	var created []*images.Image
	for _, name := range names {
		created = append(created, createImage(t, env, client, name, nil))
	}
	payload := imagePayload(t)
	err := imagedata.Upload(env.Ctx(), client, created[1].ID, bytes.NewReader(payload)).ExtractErr()
	require.NoError(t, err)
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created[1].ID)
	})
	selector := "in:" + names[0] + "," + names[1] + "," + names[2]

	byName := listImages(t, env, client, images.ListOpts{Name: selector, SortKey: "name", SortDir: "asc", Limit: 2})
	assert.Equal(t, []string{created[0].ID, created[1].ID, created[2].ID}, imageIDs(byName))

	descending := listImages(t, env, client, images.ListOpts{Name: selector, Sort: "name:desc"})
	assert.Equal(t, []string{created[2].ID, created[1].ID, created[0].ID}, imageIDs(descending))

	queued := listImages(t, env, client, images.ListOpts{
		Name: selector, Status: images.ImageStatusQueued, SortKey: "name", SortDir: "asc",
	})
	assert.Equal(t, []string{created[0].ID, created[2].ID}, imageIDs(queued))

	active := listImages(t, env, client, images.ListOpts{Name: selector, Status: images.ImageStatusActive})
	assert.Equal(t, []string{created[1].ID}, imageIDs(active))

	formatted := listImages(t, env, client, images.ListOpts{
		Name: selector, DiskFormat: "qcow2", ContainerFormat: "bare", SortKey: "name", SortDir: "asc",
	})
	assert.Len(t, formatted, 3)

	shared := listImages(t, env, client, images.ListOpts{
		Name: selector, Visibility: images.ImageVisibilityShared, Owner: env.Primary().ProjectID(),
		SortKey: "name", SortDir: "asc",
	})
	assert.Len(t, shared, 3)

	private := listImages(t, env, client, images.ListOpts{Name: selector, Visibility: images.ImageVisibilityPrivate})
	assert.Empty(t, private)

	_, err = images.List(client, images.ListOpts{SortKey: "sscf-unknown"}).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
}

func imageActions(t *testing.T, env *Env) {
	client := env.Primary().Image()
	payload := imagePayload(t)
	queued := createImage(t, env, client, env.Name("queued"), nil)
	created := createImage(t, env, client, env.Name("actions"), nil)
	require.NoError(t, imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(payload)).ExtractErr())
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created.ID)
	})

	err := imageAction(env, client, queued.ID, "deactivate")
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	err = imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(payload)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	require.NoError(t, imageAction(env, client, created.ID, "deactivate"))
	deactivated, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusDeactivated, deactivated.Status)

	_, err = imagedata.Download(env.Ctx(), client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, imageAction(env, client, created.ID, "reactivate"))
	reactivated, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusActive, reactivated.Status)

	reader, err := imagedata.Download(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)
	downloaded, err := io.ReadAll(reader)
	require.NoError(t, reader.Close())
	require.NoError(t, err)

	assert.Equal(t, payload, downloaded)
}

func imageSharing(t *testing.T, env *Env) {
	owner := env.Primary().Image()
	alt := env.Alt()
	consumer := alt.Image()
	payload := imagePayload(t)
	shared := createImage(t, env, owner, env.Name("shared"), nil)
	require.NoError(t, imagedata.Upload(env.Ctx(), owner, shared.ID, bytes.NewReader(payload)).ExtractErr())
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, owner, shared.ID)
	})
	private := images.ImageVisibilityPrivate
	hidden := createImage(t, env, owner, env.Name("private"), &private)

	_, err := images.Get(env.Ctx(), consumer, shared.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = members.Create(env.Ctx(), owner, hidden.ID, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	member, err := members.Create(env.Ctx(), owner, shared.ID, alt.ProjectID()).Extract()
	require.NoError(t, err)

	assert.Equal(t, "pending", member.Status)

	_, err = members.Create(env.Ctx(), owner, shared.ID, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	visible, err := images.Get(env.Ctx(), consumer, shared.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, shared.ID, visible.ID)
	assert.Empty(t, listImages(t, env, consumer, images.ListOpts{Name: shared.Name}))
	assert.Len(t, listImages(t, env, consumer, images.ListOpts{
		Name: shared.Name, MemberStatus: images.ImageMemberStatusPending,
	}), 1)

	_, err = members.Update(env.Ctx(), owner, shared.ID, alt.ProjectID(), members.UpdateOpts{Status: "accepted"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = members.Update(env.Ctx(), consumer, shared.ID, alt.ProjectID(), members.UpdateOpts{Status: "bogus"}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	accepted, err := members.Update(env.Ctx(), consumer, shared.ID, alt.ProjectID(), members.UpdateOpts{
		Status: "accepted",
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, "accepted", accepted.Status)
	assert.Len(t, listImages(t, env, consumer, images.ListOpts{Name: shared.Name}), 1)

	pages, err := members.List(owner, shared.ID).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := members.ExtractMembers(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, alt.ProjectID(), listed[0].MemberID)

	shown, err := members.Get(env.Ctx(), consumer, shared.ID, alt.ProjectID()).Extract()
	require.NoError(t, err)

	assert.Equal(t, "accepted", shown.Status)

	reader, err := imagedata.Download(env.Ctx(), consumer, shared.ID).Extract()
	require.NoError(t, err)
	downloaded, err := io.ReadAll(reader)
	require.NoError(t, reader.Close())
	require.NoError(t, err)

	assert.Equal(t, payload, downloaded)

	_, err = images.Update(env.Ctx(), consumer, shared.ID, images.UpdateOpts{
		images.ReplaceImageName{NewName: env.Name("stolen")},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = images.Delete(env.Ctx(), consumer, shared.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = imageAction(env, consumer, shared.ID, "deactivate")
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	require.NoError(t, members.Delete(env.Ctx(), owner, shared.ID, alt.ProjectID()).ExtractErr())
	_, err = images.Get(env.Ctx(), consumer, shared.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = members.Get(env.Ctx(), owner, shared.ID, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func imageDataRefusals(t *testing.T, env *Env) {
	owner, alt := env.Primary().Image(), env.Alt()
	consumer := alt.Image()
	payload := imagePayload(t)
	shared := createImage(t, env, owner, env.Name("refused-data"), nil)
	_, err := members.Create(env.Ctx(), owner, shared.ID, alt.ProjectID()).Extract()
	require.NoError(t, err)

	err = imagedata.Upload(env.Ctx(), consumer, shared.ID, bytes.NewReader(payload)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = imagedata.Stage(env.Ctx(), consumer, shared.ID, bytes.NewReader(payload)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	require.NoError(t, imagedata.Upload(env.Ctx(), owner, shared.ID, bytes.NewReader(payload)).ExtractErr())
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, owner, shared.ID)
	})
	err = imagedata.Upload(env.Ctx(), owner, shared.ID, bytes.NewReader(payload)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	err = imagedata.Stage(env.Ctx(), owner, shared.ID, bytes.NewReader(payload)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
}

func imageMembership(t *testing.T, env *Env) {
	owner, alt := env.Primary().Image(), env.Alt()
	consumer := alt.Image()
	shared := createImage(t, env, owner, env.Name("membership"), nil)
	_, err := members.Create(env.Ctx(), owner, shared.ID, alt.ProjectID()).Extract()
	require.NoError(t, err)
	_, err = members.Update(env.Ctx(), consumer, shared.ID, alt.ProjectID(), members.UpdateOpts{
		Status: "rejected",
	}).Extract()
	require.NoError(t, err)

	_, err = images.Get(env.Ctx(), consumer, shared.ID).Extract()
	assert.NoError(t, err)
	assert.Empty(t, listImages(t, env, consumer, images.ListOpts{Name: shared.Name}))

	updateImage(t, env, owner, shared.ID, images.UpdateVisibility{Visibility: images.ImageVisibilityPrivate})
	_, err = images.Get(env.Ctx(), consumer, shared.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	updateImage(t, env, owner, shared.ID, images.UpdateVisibility{Visibility: images.ImageVisibilityShared})

	kept, err := members.Get(env.Ctx(), consumer, shared.ID, alt.ProjectID()).Extract()
	require.NoError(t, err)

	assert.Equal(t, "rejected", kept.Status)
}

func createImage(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, name string, visibility *images.ImageVisibility,
) *images.Image {
	t.Helper()
	created, err := images.Create(env.Ctx(), client, images.CreateOpts{
		Name:            name,
		ContainerFormat: "bare",
		DiskFormat:      "qcow2",
		Visibility:      visibility,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+created.ID, func(ctx context.Context) error {
		if _, err := images.Update(ctx, client, created.ID, images.UpdateOpts{
			images.ReplaceImageProtected{NewProtected: false},
		}).Extract(); err != nil && !gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
			return err
		}
		return images.Delete(ctx, client, created.ID).ExtractErr()
	})
	return created
}

func updateImage(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, id string, patch images.Patch,
) *images.Image {
	t.Helper()
	updated, err := images.Update(env.Ctx(), client, id, images.UpdateOpts{patch}).Extract()
	require.NoError(t, err)
	return updated
}

func listImages(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts images.ListOpts,
) []images.Image {
	t.Helper()
	pages, err := images.List(client, opts).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := images.ExtractImages(pages)
	require.NoError(t, err)
	return listed
}

func imageIDs(listed []images.Image) []string {
	ids := make([]string, 0, len(listed))
	for _, image := range listed {
		ids = append(ids, image.ID)
	}
	return ids
}

func imageTagRequest(env *Env, client *gophercloud.ServiceClient, method, id, tag string) error {
	_, err := client.Request(env.Ctx(), method, client.ServiceURL("images", id, "tags", tag),
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}})
	return err
}

func imageAction(env *Env, client *gophercloud.ServiceClient, id, action string) error {
	_, err := client.Post(env.Ctx(), client.ServiceURL("images", id, "actions", action), nil, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}})
	return err
}

func imageDiscovery(t *testing.T, env *Env) {
	client := env.Primary().Image()

	var info struct {
		ImportMethods struct {
			Value []string `json:"value"`
		} `json:"import-methods"`
	}
	_, err := client.Get(env.Ctx(), client.ServiceURL("info", "import"), &info, nil)
	require.NoError(t, err)

	assert.Contains(t, info.ImportMethods.Value, "glance-direct")

	_, err = client.Get(env.Ctx(), client.ServiceURL("info", "stores"), nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("info", "stores", "detail"), nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("info", "import", "detail"), nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("info", "usage"), nil, nil)
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), client.ServiceURL("tasks"), nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusGone), "%v", err)

	for _, schema := range []string{"image", "images", "member", "members"} {
		var body map[string]any
		_, err = client.Get(env.Ctx(), client.ServiceURL("schemas", schema), &body, nil)
		require.NoError(t, err)

		assert.Equal(t, schema, body["name"])
	}
}

func imageData(t *testing.T, env *Env) {
	client := env.Primary().Image()
	payload := imagePayload(t)
	created := createImage(t, env, client, env.Name("data"), nil)

	queuedResponse, err := imageFileRequest(env, client, created.ID, nil, http.StatusNoContent)
	require.NoError(t, err)

	assert.Empty(t, queuedResponse.body)

	require.NoError(t, imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(payload)).ExtractErr())
	env.Poll("active image", func(ctx context.Context) error {
		return waitForImage(ctx, client, created.ID)
	})
	active, err := images.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)
	full, err := imageFileRequest(env, client, created.ID, nil, http.StatusOK)
	require.NoError(t, err)

	assert.Equal(t, payload, full.body)
	assert.Equal(t, "application/octet-stream", full.header.Get("Content-Type"))
	assert.Equal(t, active.Checksum, full.header.Get("Content-MD5"))

	ranged, err := imageFileRequest(env, client, created.ID, map[string]string{"Range": "bytes=0-3"},
		http.StatusPartialContent)
	require.NoError(t, err)

	assert.Equal(t, payload[:4], ranged.body)
	assert.Equal(t, "bytes 0-3/"+strconv.Itoa(len(payload)), ranged.header.Get("Content-Range"))
	assert.Equal(t, "4", ranged.header.Get("Content-Length"))

	_, err = imageFileRequest(env, client, created.ID, map[string]string{"Range": "bytes=999999-"},
		http.StatusPartialContent)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusRequestedRangeNotSatisfiable), "%v", err)

	mismatched := createImage(t, env, client, env.Name("raw-data"), nil)
	err = imagedata.Upload(env.Ctx(), client, mismatched.ID, strings.NewReader("sscf raw bytes")).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnsupportedMediaType), "%v", err)
	rejected, err := images.Get(env.Ctx(), client, mismatched.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusQueued, rejected.Status)
	assert.Zero(t, rejected.SizeBytes)
	assert.NotEmpty(t, rejected.Checksum)

	wrongType := createImage(t, env, client, env.Name("wrong-type"), nil)
	_, err = client.Request(env.Ctx(), http.MethodPut, client.ServiceURL("images", wrongType.ID, "file"),
		&gophercloud.RequestOpts{
			RawBody:     strings.NewReader("sscf"),
			MoreHeaders: map[string]string{"Content-Type": "text/plain"},
			OkCodes:     []int{http.StatusNoContent},
		})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnsupportedMediaType), "%v", err)

	importing := createImage(t, env, client, env.Name("raw-import"), nil)
	require.NoError(t, imagedata.Stage(env.Ctx(), client, importing.ID, strings.NewReader("sscf raw bytes")).ExtractErr())
	require.NoError(t, imageimport.Create(env.Ctx(), client, importing.ID, imageimport.CreateOpts{
		Name: imageimport.GlanceDirectMethod,
	}).ExtractErr())
	var failed map[string]any
	env.Poll("failed import task", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			tasks, err := imageTasks(ctx, client, importing.ID)
			if err != nil || len(tasks) == 0 {
				return false, err
			}
			failed = tasks[0]
			return failed["status"] != "pending" && failed["status"] != "processing", nil
		})
	})
	stuck, err := images.Get(env.Ctx(), client, importing.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "failure", failed["status"])
	assert.Equal(t, "Task failed due to Internal Error", failed["message"])
	assert.Equal(t, images.ImageStatusImporting, stuck.Status)
	assert.Empty(t, stuck.Checksum)
}

type imageFileResponse struct {
	header http.Header
	body   []byte
}

func imageFileRequest(
	env *Env, client *gophercloud.ServiceClient, id string, headers map[string]string, ok int,
) (imageFileResponse, error) {
	response, err := client.Request(env.Ctx(), http.MethodGet, client.ServiceURL("images", id, "file"),
		&gophercloud.RequestOpts{MoreHeaders: headers, OkCodes: []int{ok}, KeepResponseBody: true})
	if err != nil {
		return imageFileResponse{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	return imageFileResponse{header: response.Header, body: body}, err
}

func imageTasks(ctx context.Context, client *gophercloud.ServiceClient, id string) ([]map[string]any, error) {
	var body struct {
		Tasks []map[string]any `json:"tasks"`
	}
	_, err := client.Get(ctx, client.ServiceURL("images", id, "tasks"), &body, nil)
	return body.Tasks, err
}

func waitForImage(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		image, err := images.Get(ctx, client, id).Extract()
		if err != nil {
			return false, err
		}
		return image.Status == images.ImageStatusActive, nil
	})
}

func imageFormats(t *testing.T, env *Env) {
	client := env.Primary().Image()
	vhd := make([]byte, 1024)
	copy(vhd, "conectix")
	binary.BigEndian.PutUint64(vhd[40:48], 1<<30)

	for _, test := range []struct {
		name, containerFormat, diskFormat string
		data                              []byte
		status                            int
	}{
		{"vhd", "bare", "vhd", vhd, http.StatusNoContent},
		{"ami", "ami", "ami", []byte("sscf kernel"), http.StatusNoContent},
		{"ovf", "ovf", "vmdk", []byte("sscf ovf"), http.StatusNoContent},
		{"raw", "bare", "raw", []byte("sscf raw"), http.StatusNoContent},
		{"vhd-mismatch", "bare", "vhd", []byte("sscf raw bytes"), http.StatusUnsupportedMediaType},
		{"vhd-short", "bare", "vhd", []byte("conectix"), http.StatusUnsupportedMediaType},
	} {
		created, err := images.Create(env.Ctx(), client, images.CreateOpts{
			Name:            env.Name("format-" + test.name),
			ContainerFormat: test.containerFormat,
			DiskFormat:      test.diskFormat,
		}).Extract()
		require.NoError(t, err)
		env.Cleanup("image "+created.ID, func(ctx context.Context) error {
			return images.Delete(ctx, client, created.ID).ExtractErr()
		})

		err = imagedata.Upload(env.Ctx(), client, created.ID, bytes.NewReader(test.data)).ExtractErr()
		if test.status == http.StatusNoContent {
			require.NoError(t, err)
		} else {
			assert.True(t, gophercloud.ResponseCodeIs(err, test.status), "%s: %v", test.name, err)
		}
		_, err = images.Get(env.Ctx(), client, created.ID).Extract()
		require.NoError(t, err)
	}

	queued := createImage(t, env, client, env.Name("format-update"), nil)
	updated := updateImage(t, env, client, queued.ID, images.UpdateImageProperty{
		Op: images.ReplaceOp, Name: "disk_format", Value: "iso",
	})

	assert.Equal(t, "iso", updated.DiskFormat)

	_, err := images.Update(env.Ctx(), client, queued.ID, images.UpdateOpts{
		images.UpdateImageProperty{Op: images.ReplaceOp, Name: "disk_format", Value: "qcow3"},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = images.Create(env.Ctx(), client, images.CreateOpts{
		Name: env.Name("format-invalid"), ContainerFormat: "BARE", DiskFormat: "qcow2",
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
}
