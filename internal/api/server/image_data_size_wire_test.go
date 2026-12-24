package server_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	emptyImageMD5    = "d41d8cd98f00b204e9800998ecf8427e"
	emptyImageSHA512 = "cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce" +
		"47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e"
)

type imageDataState struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	Size        *int64  `json:"size"`
	VirtualSize *int64  `json:"virtual_size"`
	Checksum    *string `json:"checksum"`
	HashValue   *string `json:"os_hash_value"`
	UpdatedAt   string  `json:"updated_at"`
}

func createRawImage(t *testing.T, call func(method, path, body string) (int, []byte)) imageDataState {
	t.Helper()
	status, body := call(http.MethodPost, imagesPath, `{"disk_format":"raw","container_format":"bare"}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var image imageDataState
	require.NoError(t, json.Unmarshal(body, &image))
	return image
}

func readImageState(t *testing.T, call func(method, path, body string) (int, []byte), id string) imageDataState {
	t.Helper()
	status, body := call(http.MethodGet, imagesPath+"/"+id, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image imageDataState
	require.NoError(t, json.Unmarshal(body, &image))
	return image
}

// https://github.com/openstack/glance_store/blob/b2a68a286e2e52431b7ff89849aadb62e8e57a61/glance_store/_drivers/filesystem.py#L677-L718
func TestImageDataDeclaredSizeWire(t *testing.T) {
	const tooLarge = "The incoming image is too large: The provided image is too large."
	chunks := strings.Repeat("x", 200*1024)
	aboveLimit := strings.Repeat("x", (16<<20)+1)
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}

	for _, action := range []struct{ path, accepted string }{{"/file", "active"}, {"/stage", "uploading"}} {
		for _, tc := range []struct {
			name, declared, data string
			status               int
			message              string
		}{
			{"short data", "10", "data", 400, "Size mismatch: expected 10 bytes, got 4 bytes"},
			{"no data", "10", "", 400, "Size mismatch: expected 10 bytes, got 0 bytes"},
			{"long data", "3", "data", 400, "Size exceeds: expected 3 bytes, got 4 bytes"},
			{"long data in chunks", "70000", chunks, 400, "Size exceeds: expected 70000 bytes, got 131072 bytes"},
			{"negative size", "-1", "data", 400, "Size exceeds: expected -1 bytes, got 4 bytes"},
			{"size above any integer", "99999999999999999999", "data", 400,
				"Size mismatch: expected 99999999999999999999 bytes, got 4 bytes"},
			{"small size above the limit", "3", aboveLimit, 400, "Size exceeds: expected 3 bytes, got 65536 bytes"},
			{"size above the limit", strconv.Itoa(len(aboveLimit)), aboveLimit, 413, tooLarge},
			{"equal size", " +4 ", "data", 204, ""},
			{"unknown size", "0", "data", 204, ""},
		} {
			t.Run(action.path+" "+tc.name, func(t *testing.T) {
				image := createRawImage(t, call)

				status, _, body := request(t, instance, http.MethodPut, imagesPath+"/"+image.ID+action.path, tc.data,
					map[string]string{
						"X-Auth-Token": token, "Content-Type": "application/octet-stream",
						"X-Openstack-Image-Size": tc.declared,
					})
				after := readImageState(t, call, image.ID)

				require.Equal(t, tc.status, status, "%s", body)
				if tc.message == "" {
					assert.Equal(t, action.accepted, after.Status)
					return
				}
				assert.Equal(t, tc.message, glanceErrorMessage(t, body))
				after.UpdatedAt = image.UpdatedAt
				assert.Equal(t, image, after)
			})
		}
	}
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_data.py#L56-L71
func TestRefusedImageDataTouchesImageAndAllowsRetryWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}
	send := func(path, declared string) int {
		status, _, _ := request(t, instance, http.MethodPut, path, "data", map[string]string{
			"X-Auth-Token": token, "Content-Type": "application/octet-stream", "X-Openstack-Image-Size": declared,
		})
		return status
	}
	uploaded, staged := createRawImage(t, call), createRawImage(t, call)
	waitForImageSecond(t)

	require.Equal(t, http.StatusBadRequest, send(imagesPath+"/"+uploaded.ID+"/file", "9"))
	require.Equal(t, http.StatusBadRequest, send(imagesPath+"/"+staged.ID+"/stage", "9"))

	assert.Greater(t, readImageState(t, call, uploaded.ID).UpdatedAt, uploaded.UpdatedAt)
	assert.Greater(t, readImageState(t, call, staged.ID).UpdatedAt, staged.UpdatedAt)
	assert.Equal(t, http.StatusNoContent, send(imagesPath+"/"+uploaded.ID+"/file", "4"))
	assert.Equal(t, http.StatusNoContent, send(imagesPath+"/"+staged.ID+"/stage", "4"))
	status, body := call(http.MethodGet, imagesPath+"/"+uploaded.ID+"/file", "")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "data", string(body))
}

func TestInterruptedImageDataLeavesImageQueuedWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}
	server, err := url.Parse(instance.URL)
	require.NoError(t, err)

	for _, action := range []string{"/file", "/stage"} {
		t.Run(action, func(t *testing.T) {
			image := createRawImage(t, call)
			connection, err := net.Dial("tcp", server.Host)
			require.NoError(t, err)
			defer connection.Close()
			require.NoError(t, connection.SetDeadline(time.Now().Add(10*time.Second)))

			_, err = io.WriteString(connection, "PUT "+imagesPath+"/"+image.ID+action+" HTTP/1.1\r\nHost: "+server.Host+
				"\r\nX-Auth-Token: "+token+"\r\nContent-Type: application/octet-stream\r\nContent-Length: 100\r\n\r\npartial")
			require.NoError(t, err)
			require.NoError(t, connection.(*net.TCPConn).CloseWrite())
			_, err = io.Copy(io.Discard, connection)
			require.NoError(t, err)

			after := readImageState(t, call, image.ID)
			after.UpdatedAt = image.UpdatedAt
			assert.Equal(t, image, after)
			status, _, body := request(t, instance, http.MethodPut, imagesPath+"/"+image.ID+action, "complete",
				map[string]string{"X-Auth-Token": token, "Content-Type": "application/octet-stream"})
			assert.Equal(t, http.StatusNoContent, status, "%s", body)
		})
	}
}

func TestEmptyImageDataUploadStageAndImportWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}
	send := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "",
			map[string]string{"X-Auth-Token": token, "Content-Type": "application/octet-stream"})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	uploaded, imported := createRawImage(t, call), createRawImage(t, call)

	send(imagesPath + "/" + uploaded.ID + "/file")
	send(imagesPath + "/" + imported.ID + "/stage")
	staged := readImageState(t, call, imported.ID)
	status, body := call(http.MethodPost, imagesPath+"/"+imported.ID+"/import", `{"method":{"name":"glance-direct"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	assert.Equal(t, "uploading", staged.Status)
	require.NotNil(t, staged.Size)
	assert.Zero(t, *staged.Size)
	assert.Nil(t, staged.Checksum)
	for _, id := range []string{uploaded.ID, imported.ID} {
		active := readImageState(t, call, id)
		assert.Equal(t, "active", active.Status)
		require.NotNil(t, active.Size)
		assert.Zero(t, *active.Size)
		assert.Nil(t, active.VirtualSize)
		require.NotNil(t, active.Checksum)
		assert.Equal(t, emptyImageMD5, *active.Checksum)
		require.NotNil(t, active.HashValue)
		assert.Equal(t, emptyImageSHA512, *active.HashValue)
	}
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1987-L1989
func TestImageImportMethodNameRepresentationWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	for name, want := range map[string]string{
		`["glance-direct",null,true]`: "['glance-direct', None, True]",
		`{"b":"it's","a":[1,2.50]}`:   `{'b': "it's", 'a': [1, 2.5]}`,
		`1e3`:                         "1000.0",
		`7`:                           "7",
		`false`:                       "False",
		`null`:                        "None",
		`[]`:                          "[]",
	} {
		status, _, body := request(t, instance, http.MethodPost, imagesPath+"/"+fixtureImageID+"/import",
			`{"method":{"name":`+name+`}}`, auth)

		assert.Equal(t, http.StatusBadRequest, status, name)
		assert.Equal(t, "Unknown import method name '"+want+"'.", glanceErrorMessage(t, body), name)
	}
}
