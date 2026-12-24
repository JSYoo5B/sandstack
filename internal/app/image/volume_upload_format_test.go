package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L152-L158
func TestVolumeImageRefusesLUKSContainer(t *testing.T) {
	service := app.New(domain.Image{ID: "seed", ProjectID: "owner"}, time.Now, "", nil)

	_, err := service.CreateVolumeImage("owner", domain.Image{ContainerFormat: "luks", DiskFormat: "raw"})

	assert.EqualError(t, err, "Encrypted image with container_format 'luks' is missing mandatory "+
		"encryption parameter 'os_encrypt_format'.")
}
