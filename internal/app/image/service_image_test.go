package image_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L226-L261
func TestServiceImagesPassGlanceCreateChecks(t *testing.T) {
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	service := app.New(seed, time.Now, "", func() string { return "00000001-0000-4000-8000-000000000000" })
	encrypted := map[string]string{
		"os_encrypt_format": "LUKSv1", "os_encrypt_key_id": "11111111-2222-4333-8444-555555555555",
	}
	crowded := map[string]string{}
	for i := range app.MaxImageProperties + 1 {
		crowded[fmt.Sprintf("key%d", i)] = "value"
	}
	private := func(template domain.Image) error {
		_, err := service.CreateSnapshot("owner", template)
		return err
	}
	shared := func(template domain.Image) error {
		_, err := service.CreateSharedSnapshot("owner", "member", template)
		return err
	}
	upload := func(template domain.Image) error {
		_, err := service.CreateVolumeImage("owner", template)
		return err
	}

	for _, test := range []struct {
		name     string
		create   func(domain.Image) error
		template domain.Image
		message  string
	}{
		{"snapshot without formats of an encrypted image", private, domain.Image{Properties: encrypted},
			"Invalid container_format and disk_format combination for encrypted image: ('None', 'None'). " +
				"Must be one of: (bare, qcow2), (luks, raw), (luks, gpt)"},
		{"shared backup of an encrypted image", shared,
			domain.Image{ContainerFormat: "bare", DiskFormat: "qcow2", Properties: encrypted},
			"Encrypted images must be created with visibility set to private."},
		{"shared upload of an encrypted volume", upload,
			domain.Image{Properties: map[string]string{"cinder_encryption_key_id": "key"}},
			"Encrypted images must be created with visibility set to private."},
		{"property quota", private, domain.Image{Properties: crowded},
			"The limit has been exceeded on the number of allowed image properties. Attempted: 129, Maximum: 128"},
		{"four-byte property", upload, domain.Image{Properties: map[string]string{"note": "\U0001F427"}},
			"Note can't contain 4 byte unicode characters."},
		{"capacity range", private, domain.Image{MinDiskGiB: 1 << 31},
			"'min_disk' value out of range, must not exceed 2147483647."},
	} {
		assert.EqualError(t, test.create(test.template), test.message, test.name)
	}
	assert.Equal(t, []domain.Image{seed}, service.List("owner", app.ListFilter{}))

	require.NoError(t, private(domain.Image{ContainerFormat: "bare", DiskFormat: "qcow2", Properties: encrypted}))
}
