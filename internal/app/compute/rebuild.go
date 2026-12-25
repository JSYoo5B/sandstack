package compute

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrInvalidRebuild = errors.New("the rebuild request is invalid")

// ErrRootVolumeUnmapped reports a volume-backed server that lost its root
// volume in a reboot.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3886-L3904
var ErrRootVolumeUnmapped = errors.New("Unable to find root block device mapping for volume-backed instance.")

type RebuildError struct {
	Kind    error
	Message string
}

func (e *RebuildError) Error() string { return e.Message }

func (e *RebuildError) Unwrap() error { return e.Kind }

func rebuildError(kind error, format string, args ...any) error {
	return &RebuildError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

type ServerRebuild struct {
	ImageID         string
	Name            *string
	SetDescription  bool
	Description     *string
	AdminPass       *string
	Metadata        map[string]string
	AutoDiskConfig  *bool
	SetKeyName      bool
	KeyName         string
	SetUserData     bool
	UserData        *string
	SetTrustedCerts bool
	TrustedCerts    []string
	Hostname        *string
	AccessIPv4      *string
	AccessIPv6      *string
	InjectedFiles   []InjectedFile
	// PreserveEphemeral fails the accepted rebuild in compute.
	PreserveEphemeral bool
	// ReimageBootVolume lets a volume-backed server change its image.
	ReimageBootVolume bool
}

type RebuiltServer struct {
	Server    ServerDetail
	AdminPass string
}

func (s *Servers) Rebuild(request ActionRequest, serverID string, spec ServerRebuild) (RebuiltServer, error) {
	s = s.scopedTo(request)
	detail, err := s.rebuild(request, serverID, spec)
	if err != nil {
		return RebuiltServer{}, err
	}
	var password string
	if spec.AdminPass != nil {
		password = *spec.AdminPass
	} else {
		password = s.newPassword()
	}
	return RebuiltServer{Server: s.describe(detail), AdminPass: password}, nil
}

// GeneratePassword returns a new server administrator password.
func (s *Servers) GeneratePassword() string {
	return s.newPassword()
}

func (s *Servers) rebuild(request ActionRequest, serverID string, spec ServerRebuild) (ServerDetail, error) {
	projectID := request.ProjectID
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ServerDetail{}, ErrServerNotFound
	}
	if err := record.refuseShares(); err != nil {
		return ServerDetail{}, err
	}
	if err := record.refuseTPM("rebuild"); err != nil {
		return ServerDetail{}, err
	}
	server := &record.server
	if err := request.checkLock(*server); err != nil {
		return ServerDetail{}, err
	}
	if err := checkLaunchedState("rebuild", *server,
		domain.StatusActive, domain.StatusShutoff, domain.StatusError); err != nil {
		return ServerDetail{}, err
	}
	if spec.SetKeyName && spec.KeyName != "" {
		if _, err := s.keyPairs.Get(request.UserID, spec.KeyName); err != nil {
			return ServerDetail{}, ErrKeyPairNotFound
		}
	}
	image, err := s.images.Get(projectID, spec.ImageID)
	if err != nil {
		return ServerDetail{}, rebuildError(ErrImageNotFound, "Cannot find image for rebuild")
	}
	if spec.AutoDiskConfig != nil && *spec.AutoDiskConfig && autoDiskConfigDisabled(image.Properties) {
		return ServerDetail{}, rebuildError(ErrInvalidRebuild,
			"Requested image %s has automatic disk resize disabled.", image.ID)
	}
	if name := image.Properties["hw_architecture"]; name != "" && !knownArchitecture(name) {
		return ServerDetail{}, rebuildError(ErrInvalidRebuild, "Architecture name '%s' is not recognised", name)
	}
	if server.BootVolume != nil && len(spec.TrustedCerts) > 0 {
		return ServerDetail{}, rebuildError(ErrCertificateValidation,
			"Image certificate validation is not supported for volume-backed servers.")
	}
	if root := server.BootVolume; root != nil {
		if root.VolumeID == "" {
			return ServerDetail{}, ErrRootVolumeUnmapped
		}
		if _, err := s.volumes.Lookup(
			volumeAccess(s.volumes, request.Admin, projectID, root.VolumeID), root.VolumeID); err != nil {
			return ServerDetail{}, err
		}
	}
	if server.BootVolume != nil && !spec.ReimageBootVolume &&
		s.rootVolumeImage(request.Admin, projectID, *server.BootVolume) != spec.ImageID {
		return ServerDetail{}, rebuildError(ErrInvalidRebuild,
			"Image %s is unacceptable: Unable to rebuild with a different image for a volume-backed server.",
			spec.ImageID)
	}
	if limit, ok := s.compute.metadataQuota(request.actorProject(), request.UserID, len(spec.Metadata)); !ok {
		return ServerDetail{}, rebuildError(ErrServerMetadataQuota,
			"Maximum number of metadata items exceeds %d", limit)
	}
	message := s.compute.checkInjectedFileQuota(request.actorProject(), request.UserID, spec.InjectedFiles)
	if message != "" {
		return ServerDetail{}, rebuildError(ErrPersonalityQuota, "%s", message)
	}
	imageMeta := imageMetaFromImage(image, server.Flavor.DiskGiB, image.ID)
	constraints := newGuestConstraints(server.Flavor, &imageMeta).of(guestImage{image.ID, &image.Name})
	if err := checkRebuildImage(request, image, constraints, server.BootVolume); err != nil {
		return ServerDetail{}, err
	}
	refusal, err := s.volumeNotInUse(request.Admin, projectID, *server)
	if err != nil {
		return ServerDetail{}, err
	}
	if refusal != "" {
		return ServerDetail{}, rebuildError(ErrInvalidRebuild, "%s", refusal)
	}
	originalImage := server.ImageID
	if server.BootVolume != nil {
		originalImage = s.rootVolumeImage(request.Admin, projectID, *server.BootVolume)
	}
	if originalImage != spec.ImageID {
		if err := checkRebuildTopology(server.Flavor, server.ImageMeta, &imageMeta); err != nil {
			return ServerDetail{}, err
		}
	}
	if err := s.checkKernelAndRamdisk(projectID, &imageMeta); err != nil {
		return ServerDetail{}, rebuildError(ErrImageNotFound, "Cannot find image for rebuild")
	}

	if server.BootVolume == nil {
		server.ImageID = image.ID
	}
	imageMeta.Properties[baseImageRefProperty] = image.ID
	server.ImageMeta = &imageMeta
	s.volumes.HoldDevices(server.ID, serverGuestDevices(*server))
	if spec.AutoDiskConfig != nil {
		server.AutoDiskConfig = *spec.AutoDiskConfig
	} else {
		server.AutoDiskConfig = boolFromString(image.Properties["auto_disk_config"])
	}
	if spec.Name != nil {
		server.Name = *spec.Name
	}
	if spec.Hostname != nil {
		server.Hostname = *spec.Hostname
	}
	if spec.AccessIPv4 != nil {
		server.AccessIPv4 = *spec.AccessIPv4
	}
	if spec.AccessIPv6 != nil {
		server.AccessIPv6 = *spec.AccessIPv6
	}
	if spec.Metadata != nil {
		server.Metadata = copyMetadata(spec.Metadata)
	}
	if spec.SetDescription {
		server.Description = cloneString(spec.Description)
	}
	if spec.SetKeyName {
		server.KeyName = spec.KeyName
	}
	if spec.SetUserData {
		server.UserData = cloneString(spec.UserData)
	}
	if spec.SetTrustedCerts {
		server.TrustedCerts = slices.Clone(spec.TrustedCerts)
	}
	effect := func() error {
		if fault := s.rebuildFault(request, record, spec, image); fault != nil {
			s.compute.failAction(record, request, domain.ActionRebuild, *fault)
			return nil
		}
		record.guestGone = false
		if server.Status() != domain.StatusShutoff {
			server.SetGuestState(domain.StatusActive)
		}
		server.ClearFault()
		server.UpdatedAt = s.compute.now().UTC()
		server.LaunchedAt = server.UpdatedAt
		applyImageConfigDrive(server)
		s.compute.recordAction(record, request, domain.ActionRebuild)
		return nil
	}
	if err := s.compute.perform(record, request, domain.ActionRebuild, taskRebuilding, effect, nil); err != nil {
		return ServerDetail{}, err
	}
	return s.compute.liveDetail(record), nil
}

// rebuildFault replaces the server's volume attachments and writes the image to
// its root volume. It returns the fault of the first step that is refused.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3733-L3901
func (s *Servers) rebuildFault(
	request ActionRequest, record *serverRecord, spec ServerRebuild, image imagedomain.Image,
) *domain.Fault {
	if spec.PreserveEphemeral {
		return &domain.Fault{
			Code: http.StatusBadRequest, Exception: "PreserveEphemeralNotSupported",
			Message: "The current driver does not support preserving ephemeral partitions.",
		}
	}
	root := record.server.BootVolume
	mapped := s.compute.mappedVolumes(record)
	if root != nil && spec.ReimageBootVolume {
		// Nova renews the root volume after the others.
		slices.SortStableFunc(mapped, func(a, b volumedomain.Attachment) int {
			return cmp.Compare(rootLast(a.VolumeID, root), rootLast(b.VolumeID, root))
		})
	}
	renewed, err := s.volumes.RenewAttachments(record.server.ID, mapped)
	if err != nil {
		fault := volumeRenewalFault(err)
		return &fault
	}
	if root != nil && spec.ReimageBootVolume {
		owner := volumeAccess(s.volumes, request.Admin, request.ProjectID, root.VolumeID)
		err := s.volumes.ReimageRoot(owner, root.VolumeID, image.ID, request.Admin)
		// Nova waits for Cinder in proportion to the image's size, so it gives up
		// at once on an empty image, such as the snapshot of a volume-backed server.
		if err != nil || image.Size == 0 {
			return &domain.Fault{
				Code: http.StatusInternalServerError, Exception: "BuildAbortException",
				Message: fmt.Sprintf(
					"Build of instance %s aborted: Failed to rebuild volume backed instance.", record.server.ID),
			}
		}
	}
	if err := s.nameDevices(&record.server); err != nil {
		fault := connectionFault(err)
		return &fault
	}
	if err := s.volumes.ConnectAttachments(renewed); err != nil {
		fault := connectionFault(err)
		return &fault
	}
	return nil
}

func rootLast(volumeID string, root *domain.VolumeMapping) int {
	if volumeID == root.VolumeID {
		return 1
	}
	return 0
}

func (s *Servers) rootVolumeImage(admin bool, projectID string, bootVolume domain.VolumeMapping) string {
	volume, err := s.volumes.Lookup(
		volumeAccess(s.volumes, admin, projectID, bootVolume.VolumeID), bootVolume.VolumeID)
	if err != nil {
		return ""
	}
	return volume.ImageMetadata["image_id"]
}

// checkRebuildImage includes the NUMA checks, which creation makes earlier,
// and leaves out the PCI requests, which Nova reads only for a new server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L748-L952
func checkRebuildImage(
	request ActionRequest, image imagedomain.Image, constraints guestConstraints, bootVolume *domain.VolumeMapping,
) error {
	if image.Properties["cinder_encryption_key_id"] != "" {
		return rebuildError(ErrInvalidRebuild, "Image %s is unacceptable: Direct booting of an image "+
			"uploaded from an encrypted volume is unsupported.", image.ID)
	}
	if image.Status() != "active" {
		return rebuildError(ErrImageNotActive, "Image %s is not active.", image.ID)
	}
	if option, ok := image.Properties["img_config_drive"]; ok && option != "optional" && option != "mandatory" {
		return ErrImageConfigDrive
	}
	if constraints.flavor.RAMMiB < image.MinRAMMiB {
		return rebuildError(ErrInvalidRebuild, "Flavor's memory is too small for requested image.")
	}
	if err := constraints.checkPackedRing(); err != nil {
		return err
	}
	if err := checkRebuildDisk(request, image, constraints.flavor.DiskGiB, bootVolume); err != nil {
		return err
	}
	if err := constraints.checkGuestDevices(&image.Name); err != nil {
		return err
	}
	if _, err := constraints.numaConstraints(); err != nil {
		return err
	}
	return constraints.checkSoundModel(&image.Name)
}

func checkRebuildDisk(
	request ActionRequest, image imagedomain.Image, diskGiB int, bootVolume *domain.VolumeMapping,
) error {
	minDisk := int64(image.MinDiskGiB) * gibibyte
	if bootVolume != nil {
		size := int64(bootVolume.Size) * gibibyte
		if size != 0 && minDisk > size {
			return rebuildError(ErrInvalidRebuild,
				"Volume is smaller than the minimum size specified in image metadata. "+
					"Volume size is %d bytes, minimum size is %d bytes.", size, minDisk)
		}
		return nil
	}
	size := int64(diskGiB) * gibibyte
	if size == 0 {
		if !request.Admin {
			return createError(ErrZeroDiskFlavor, zeroDiskFlavorMessage)
		}
		return nil
	}
	if image.Size > size {
		return rebuildError(ErrInvalidRebuild,
			"Flavor's disk is too small for requested image. Flavor disk is %d bytes, image is %d bytes.",
			size, image.Size)
	}
	if minDisk > size {
		return rebuildError(ErrInvalidRebuild,
			"Flavor's disk is smaller than the minimum size specified in image metadata. "+
				"Flavor disk is %d bytes, minimum size is %d bytes.", size, minDisk)
	}
	return nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/arch.py#L16-L65
var architectures = []string{
	"alpha", "armv6", "armv7l", "armv7b", "aarch64", "cris", "i686", "ia64", "lm32", "m68k",
	"microblaze", "microblazeel", "mips", "mipsel", "mips64", "mips64el", "openrisc", "parisc", "parisc64",
	"ppc", "ppcle", "ppc64", "ppc64le", "ppcemb", "s390", "s390x", "sh4", "sh4eb",
	"sparc", "sparc64", "unicore32", "x86_64", "xtensa", "xtensaeb",
}

var architectureAliases = map[string]string{
	"i386": "i686", "i486": "i686", "i586": "i686", "x86_32": "i686", "x86_32p": "i686", "amd64": "x86_64",
}

func knownArchitecture(name string) bool {
	name = strings.ToLower(name)
	return slices.Contains(architectures, cmp.Or(architectureAliases[name], name))
}
