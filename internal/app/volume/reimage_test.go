package volume_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const reimageImageID = "00000021-0000-4000-8000-000000000000"

type reimageFixture struct {
	service *app.Service
	seed    domain.Volume
	image   *imagedomain.Image
	now     *time.Time
}

func newReimageFixture(t *testing.T, state domain.State) reimageFixture {
	t.Helper()
	now := time.Date(2026, time.December, 4, 9, 0, 0, 0, time.UTC)
	seed := domain.Volume{
		ID: fixtureID, ProjectID: "project", Size: 2, State: state, CreatedAt: now, UpdatedAt: now,
		ImageMetadata: map[string]string{"image_id": "previous"},
	}
	image := &imagedomain.Image{
		ID: reimageImageID, ProjectID: seed.ProjectID, Name: "fresh", Checksum: "sum", Size: 1 << 30,
		MinDiskGiB: 1, MinRAMMiB: 64,
		ContainerFormat: imagedomain.ContainerFormatBare, DiskFormat: imagedomain.DiskFormatRaw,
	}
	service := app.NewWithImageLookup(seed, func() time.Time { return now }, func() string { return createdID },
		imageLookupFunc(func(projectID, imageID string) (imagedomain.Image, error) {
			if projectID != seed.ProjectID || imageID != image.ID {
				return imagedomain.Image{}, errors.New("missing")
			}
			return *image, nil
		}))
	return reimageFixture{service: service, seed: seed, image: image, now: &now}
}

func (f reimageFixture) volume(t *testing.T) domain.Volume {
	t.Helper()
	volume, err := f.service.Lookup(f.seed.ProjectID, f.seed.ID)
	require.NoError(t, err)
	return volume
}

func TestReimageDownloadsUntilCompletionAppliesTheImage(t *testing.T) {
	fixture := newReimageFixture(t, domain.StateError)
	start := *fixture.now
	*fixture.now = start.Add(time.Minute)

	err := fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID,
		app.ReimageRequest{ImageID: reimageImageID})
	require.NoError(t, err)
	downloading := fixture.volume(t)
	*fixture.now = start.Add(2 * time.Minute)
	require.NoError(t, fixture.service.FinishReimage(fixture.seed.ID, false))
	finished := fixture.volume(t)

	assert.Equal(t, domain.StateDownloading, downloading.State)
	assert.Equal(t, domain.StateError, downloading.PreviousState)
	assert.Equal(t, "previous", downloading.ImageMetadata["image_id"])
	assert.Equal(t, start.Add(time.Minute), downloading.UpdatedAt)
	assert.Equal(t, domain.StateError, finished.State)
	assert.True(t, finished.Bootable)
	assert.NotEmpty(t, finished.ImageMetadata)
	assert.Equal(t, domain.ImageSource{
		ID: reimageImageID, Name: "fresh", Checksum: "sum", Size: 1 << 30, MinDiskGiB: 1, MinRAMMiB: 64,
		ContainerFormat: imagedomain.ContainerFormatBare, DiskFormat: imagedomain.DiskFormatRaw,
	}.Metadata(), finished.ImageMetadata)
	assert.ErrorIs(t, fixture.service.FinishReimage(fixture.seed.ID, false), app.ErrVolumeStateConflict)
}

func TestReimageFailureLeavesTheVolumeInError(t *testing.T) {
	fixture := newReimageFixture(t, domain.StateAvailable)
	require.NoError(t, fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID,
		app.ReimageRequest{ImageID: reimageImageID}))

	require.NoError(t, fixture.service.FinishReimage(fixture.seed.ID, true))
	failed := fixture.volume(t)

	assert.Equal(t, domain.StateError, failed.State)
	assert.Equal(t, domain.StateDownloading, failed.PreviousState)
	assert.False(t, failed.Bootable)
	assert.Equal(t, "previous", failed.ImageMetadata["image_id"])
}

func TestReimageAuthorizesByCurrentStateBeforeCheckingIt(t *testing.T) {
	for _, test := range []struct {
		name          string
		state         domain.State
		allowReserved bool
		wantReserved  bool
		wantErr       error
	}{
		{"available", domain.StateAvailable, false, false, nil},
		{"reserved without the flag", domain.StateReserved, false, true, app.ReimageStateError{
			VolumeID: fixtureID, State: domain.StateReserved,
		}},
		{"reserved with the flag", domain.StateReserved, true, true, nil},
		{"in use", domain.StateInUse, true, false, app.ReimageStateError{
			VolumeID: fixtureID, State: domain.StateInUse, AllowReserved: true,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newReimageFixture(t, test.state)
			var reserved *bool

			err := fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID, app.ReimageRequest{
				ImageID: reimageImageID, AllowReserved: test.allowReserved,
				Authorize: func(isReserved bool) error {
					reserved = &isReserved
					return nil
				},
			})

			require.NotNil(t, reserved)
			assert.Equal(t, test.wantReserved, *reserved)
			assert.Equal(t, test.wantErr, err)
		})
	}

	fixture := newReimageFixture(t, domain.StateInUse)
	refusal := app.PolicyError{Action: "volume:reimage"}
	err := fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID, app.ReimageRequest{
		ImageID: reimageImageID, Authorize: func(bool) error { return refusal },
	})
	assert.Equal(t, refusal, err)
}

func TestReimageImageChecksKeepTheVolumeState(t *testing.T) {
	for _, test := range []struct {
		name    string
		change  func(*imagedomain.Image)
		message string
	}{
		{"inactive", func(image *imagedomain.Image) { image.Queued = true },
			"Invalid input received: Image " + reimageImageID + " is not active."},
		{"size", func(image *imagedomain.Image) { image.Size = 2<<30 + 1 },
			"Invalid input received: Size of specified image 3GB is larger than volume size 2GB."},
		{"min disk", func(image *imagedomain.Image) { image.MinDiskGiB = 3 },
			"Invalid input received: Volume size 2GB cannot be smaller than the image minDisk size 3GB."},
		{"virtual size", func(image *imagedomain.Image) { image.VirtualSize = 2<<30 + 1 },
			"Image " + reimageImageID + " is unacceptable: Image virtual size is 3GB and doesn't fit in a volume of size 2GB."},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newReimageFixture(t, domain.StateAvailable)
			test.change(fixture.image)
			*fixture.now = fixture.now.Add(time.Minute)

			err := fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID,
				app.ReimageRequest{ImageID: reimageImageID})
			volume := fixture.volume(t)

			assert.EqualError(t, err, test.message)
			assert.Equal(t, domain.StateAvailable, volume.State)
			assert.Equal(t, *fixture.now, volume.UpdatedAt)
			assert.ErrorIs(t, fixture.service.FinishReimage(fixture.seed.ID, false), app.ErrVolumeStateConflict)
		})
	}
}

func TestReimageLooksUpTheImageAndItsBootSnapshot(t *testing.T) {
	for _, test := range []struct {
		name    string
		imageID string
		mapping string
		want    error
	}{
		{"unknown image", "missing", "", app.ReimageImageNotFoundError{ImageID: "missing"}},
		{"oversized boot snapshot", reimageImageID,
			`[{"source_type":"snapshot","boot_index":0,"volume_size":3,"snapshot_id":"{snapshot}"}]`,
			app.ReimageSnapshotSizeError{ImageSize: "3", VolumeSize: 2}},
		{"missing boot snapshot", reimageImageID,
			`[{"source_type":"snapshot","boot_index":0,"volume_size":1,"snapshot_id":"absent"}]`,
			app.ImageSnapshotNotFoundError{SnapshotID: "absent"}},
		{"unnamed boot snapshot", reimageImageID, `[{"source_type":"snapshot","boot_index":0,"volume_size":1}]`,
			app.ImageSnapshotNotFoundError{SnapshotID: "None"}},
		{"unsized boot snapshot", reimageImageID, `[{"source_type":"snapshot","boot_index":0}]`,
			app.ErrReimageImageMappingMalformed},
		{"malformed mapping", reimageImageID, `[{`, app.ErrReimageImageMappingMalformed},
		{"data mapping", reimageImageID, `[{"source_type":"snapshot","boot_index":1}]`, nil},
		{"boot snapshot", reimageImageID,
			`[{"source_type":"snapshot","boot_index":0,"volume_size":2,"snapshot_id":"{snapshot}"}]`, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newReimageFixture(t, domain.StateAvailable)
			snapshot, err := fixture.service.CreateSnapshot(
				fixture.seed.ProjectID, fixture.seed.ID, app.SnapshotCreateOptions{})
			require.NoError(t, err)
			require.NoError(t, fixture.service.FinishSnapshotCreation(snapshot.ID, false))
			fixture.image.Properties = map[string]string{
				"block_device_mapping": strings.ReplaceAll(test.mapping, "{snapshot}", snapshot.ID),
			}

			err = fixture.service.StartReimage(fixture.seed.ProjectID, fixture.seed.ID,
				app.ReimageRequest{ImageID: test.imageID})

			assert.Equal(t, test.want, err)
		})
	}
}
