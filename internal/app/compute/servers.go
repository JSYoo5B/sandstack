package compute

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrImageNotFound          = errors.New("can not find requested image")
	ErrImageMetadata          = errors.New("invalid image metadata")
	ErrImageNotActive         = errors.New("image is not active")
	ErrSecurityGroupNotFound  = errors.New("security group not found")
	ErrSecurityGroupAmbiguous = errors.New("security group name matches more than one group")
	ErrNetworkNotFound        = errors.New("network not found")
	ErrNetworkRequiresSubnet  = errors.New("network requires a subnet")
	ErrNetworkAmbiguous       = errors.New("more than one network is available")
	ErrNetworkAutoAllocation  = errors.New("network auto-allocation is unavailable")
	ErrPortNotFound           = errors.New("port not found")
	ErrPortInUse              = errors.New("port is in use")
	ErrPortRequiresFixedIP    = errors.New("port requires a fixed IP")
	ErrFixedIPInUse           = errors.New("fixed IP is already in use")
	ErrServerIDGeneration     = errors.New("server ID generation failed")
	ErrCertificateValidation  = errors.New("image certificate validation failed")
)

// CreateError carries Nova's message for a rejected server creation.
type CreateError struct {
	Kind    error
	Message string
}

func (e *CreateError) Error() string { return e.Message }

func (e *CreateError) Unwrap() error { return e.Kind }

func createError(kind error, format string, args ...any) error {
	return &CreateError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

type serverImages interface {
	Get(projectID, imageID string) (imagedomain.Image, error)
	AdminGet(imageID string) (imagedomain.Image, error)
	snapshotImages
}

type serverNetworks interface {
	floatingIPNetworks
	securityGroupNetworks
	VisibleNetwork(caller appnetwork.Caller, networkID string) (networkdomain.Network, error)
	VisiblePort(caller appnetwork.Caller, portID string) (networkdomain.Port, error)
	NetworkShared(projectID, networkID string) bool
	AvailableNetworks(projectID string) []networkdomain.Network
	CheckAutoAllocationRequirements(caller appnetwork.Caller) error
	AutoAllocatedTopology(
		caller appnetwork.Caller, projectID string, ifMatch ...*appnetwork.RevisionMatch,
	) (string, error)
	ListSecurityGroups(projectID string, filter appnetwork.SecurityGroupFilter) ([]networkdomain.SecurityGroup, error)
	GetPort(projectID, portID string) (networkdomain.Port, error)
	CreateDevicePort(
		caller appnetwork.Caller, networkID string, address *netip.Addr, securityGroups *[]string,
		deviceID, deviceOwner string,
	) (networkdomain.Port, error)
	BindPort(projectID, portID, deviceID, deviceOwner string) (networkdomain.Port, error)
	UnbindPort(projectID, portID, deviceID string) error
	RebindDevicePorts(projectID, deviceID, host string) error
	DeletePort(projectID, portID string, ifMatch ...*appnetwork.RevisionMatch) error
	DeletePortSeeingFloatingIPs(
		floatingIPProjectID, projectID, portID string, ifMatch ...*appnetwork.RevisionMatch,
	) error
	DescribePort(projectID, portID string) (networkdomain.DeviceInterface, error)
	SetPortSecurityGroups(
		projectID, portID string, groupIDs []string, anyProject bool,
	) (networkdomain.Port, error)
	DevicePorts(projectID, deviceID string) []networkdomain.Port
	ListSubnets(projectID string, filter appnetwork.SubnetListFilter) []networkdomain.Subnet
	UpdatePort(projectID, portID string, changes appnetwork.PortUpdate) (networkdomain.Port, error)
	DeviceIDsByFixedIPSubstring(projectID, operand string) []string
	AddressDevice(caller appnetwork.Caller, networkID string, address netip.Addr) (string, bool)
	PortQuotaUsage(projectID string) (used, limit int)
}

type serverVolumes interface {
	attachmentLookup
	volumeOwners
	Lookup(projectID, volumeID string) (volumedomain.Volume, error)
	SnapshotsWithinQuota(projectID string, count int) bool
	ReserveRoot(projectID, serverID, volumeID, device string) (volumedomain.Attachment, error)
	CreateServerVolume(
		projectID, userID string, source volumedomain.ServerVolumeSource,
	) (volumedomain.Volume, error)
	GetSnapshot(projectID, snapshotID string) (volumedomain.Snapshot, error)
	ReserveData(projectID, serverID, volumeID, device string) (volumedomain.Attachment, error)
	CreateAttachment(projectID string, request appvolume.AttachmentCreateRequest) (volumedomain.Attachment, error)
	DeleteAttachment(projectID, attachmentID string) ([]volumedomain.Attachment, error)
	AttachmentOwner(projectID, attachmentID string) string
	ForgetServer(serverID string)
	VisibleVolumeTypeName(projectID string, admin bool, idOrName string) (string, bool)
	CompleteCreation(volumeID string) error
	ReimageRoot(projectID, volumeID, imageID string, admin bool) error
	ReplaceAttachments(serverID string, reserved bool) error
	NameDevices(serverID string) ([]string, error)
	Detach(serverID, volumeID string) error
	ReleaseAttachment(serverID, volumeID string) error
	Delete(projectID, volumeID string) error
	CreateServerSnapshot(
		projectID string, admin bool, userID, volumeID, name string,
	) (volumedomain.Snapshot, error)
}

// NetworkAllocation selects how a server without requested networks is
// connected.
const autoAllocationFailure = "Unable to automatically allocate a network for project %s"

type NetworkAllocation int

const (
	NetworkAllocationDefault NetworkAllocation = iota
	NetworkAllocationAuto
	NetworkAllocationNone
)

var ErrSchedulerHintValue = errors.New("scheduler hint value cannot be stored")

// ServerCreate is a validated server creation request. Empty Networks
// select the project's only available network unless NetworkAllocation is
// NetworkAllocationNone.
type ServerCreate struct {
	Name                     string
	Description              *string
	UserData                 *string
	ImageID                  string
	FlavorID                 string
	KeyName                  string
	AdminPass                string
	AutoDiskConfig           *bool
	Metadata                 map[string]string
	Networks                 []NetworkRequest
	Allocation               NetworkAllocation
	SecurityGroups           []string
	BlockDevices             []BlockDevice
	LegacyBlockDevices       []LegacyBlockDevice
	GroupID                  string
	SchedulerHints           map[string][]string
	UnstorableSchedulerHints bool
	Zone                     string
	ForcedHost               *string
	ForcedNode               string
	Tags                     []string
	TrustedCerts             []string
	Host                     string
	HypervisorHostname       string
	Hostname                 string
	MinCount                 int
	MaxCount                 int
	ConfigDrive              bool
	AccessIPv4               string
	AccessIPv6               string
	InjectedFiles            []InjectedFile
}

// Forced reports whether the zone string named a host or node.
func (s ServerCreate) Forced() bool {
	return (s.ForcedHost != nil && *s.ForcedHost != "") || s.ForcedNode != ""
}

// NetworkRequest selects either an existing port or a network for a new port.
type NetworkRequest struct {
	NetworkID string
	PortID    string
	FixedIP   *netip.Addr
	Tag       *string
}

type CreatedServer struct {
	Server    domain.Server
	AdminPass string
}

// ServerNetwork lists the server's addresses on one network label.
type ServerNetwork struct {
	Label     string
	Addresses []ServerAddress
}

type ServerAddress struct {
	Address  netip.Addr
	Floating bool
	MAC      string
}

// Servers orchestrates server creation, deletion, and reads across Glance,
// Neutron, and Cinder.
type Servers struct {
	compute     *Service
	images      serverImages
	networks    serverNetworks
	volumes     serverVolumes
	keyPairs    *KeyPairs
	newID       func() string
	newPassword func() string
	allocation  *sync.Mutex

	reclaimInterval time.Duration
}

func NewServers(
	compute *Service,
	images serverImages,
	networks serverNetworks,
	volumes serverVolumes,
	keyPairs *KeyPairs,
	newID, newPassword func() string,
) *Servers {
	compute.ports = networks
	return &Servers{
		compute: compute, images: images, networks: networks, volumes: volumes, keyPairs: keyPairs,
		newID: newID, newPassword: newPassword, allocation: &sync.Mutex{},
	}
}

type plannedPort struct {
	networkID    string
	portID       string
	address      *netip.Addr
	external     bool
	hasSubnet    bool
	tag          *string
	autoAllocate bool
	foreign      bool
	admin        bool
}

type adminImages struct{ serverImages }

func (a adminImages) Get(_, imageID string) (imagedomain.Image, error) { return a.AdminGet(imageID) }

func (s *Servers) scopedTo(request ActionRequest) *Servers {
	if !request.Admin {
		return s
	}
	scoped := *s
	scoped.images = adminImages{s.images}
	return &scoped
}

// Create validates the request in Nova's order and records the servers with
// their ports, returning the first one. Failures Nova reports after accepting the request leave the
// server in ERROR with a fault.
func (s *Servers) Create(request ActionRequest, spec ServerCreate) (CreatedServer, error) {
	s = s.scopedTo(request)
	projectID := request.ProjectID
	guestFlavor, err := s.compute.findInstanceFlavor(request.flavorAccess(), spec.FlavorID)
	if err != nil {
		return CreatedServer{}, createError(ErrFlavorNotFound, "Flavor %s could not be found.", spec.FlavorID)
	}
	flavor := guestFlavor.Flavor
	minCount := max(spec.MinCount, 1)
	maxCount := max(spec.MaxCount, minCount)
	if err := checkMultipleNetworks(spec.Networks, maxCount); err != nil {
		return CreatedServer{}, err
	}
	if spec.Hostname != "" && maxCount > 1 {
		return CreatedServer{}, createError(ErrMultipleInstances,
			"Unable to allocate a single hostname to multiple instances")
	}
	spec.Zone = s.compute.forcedZone(spec)
	if spec.ForcedHost == nil {
		if err := s.compute.checkAvailabilityZone(spec.Zone); err != nil {
			return CreatedServer{}, err
		}
	}
	if len(spec.TrustedCerts) > 0 && spec.ImageID == "" {
		return CreatedServer{}, createError(ErrCertificateValidation,
			"Image certificate validation is not supported when booting from volume")
	}
	source, err := s.bootSource(request.Admin, projectID, spec)
	if err != nil {
		return CreatedServer{}, err
	}
	bootMeta := s.bootImageMeta(projectID, spec, source, flavor.DiskGiB)
	autoDiskConfig, err := createDiskConfig(spec, source, bootMeta)
	if err != nil {
		return CreatedServer{}, err
	}
	groupIDs, foreignGroup, err := s.resolveSecurityGroups(request, spec.SecurityGroups)
	if err != nil {
		return CreatedServer{}, err
	}
	plan, err := s.planNetworks(request, spec.Networks, spec.Allocation)
	if err != nil {
		return CreatedServer{}, err
	}
	portLimitedCount, err := s.portHeadroomCount(projectID, spec, maxCount)
	if err != nil {
		return CreatedServer{}, err
	}
	if err := s.checkKernelAndRamdisk(projectID, bootMeta); err != nil {
		return CreatedServer{}, err
	}
	if spec.KeyName != "" {
		if _, err := s.keyPairs.Get(request.UserID, spec.KeyName); err != nil {
			return CreatedServer{}, createError(ErrKeyPairNotFound, "Invalid key_name provided.")
		}
	}
	guestSource := s.bootGuestImage(projectID, spec.ImageID, source)
	constraints := newGuestConstraints(guestFlavor, bootMeta).of(guestSource)
	if err := constraints.checkImageProperties(); err != nil {
		return CreatedServer{}, err
	}
	if err := constraints.checkGuestTopology(); err != nil {
		return CreatedServer{}, err
	}
	if portLimitedCount < minCount {
		return CreatedServer{}, createError(ErrPortLimitExceeded, "Maximum number of ports exceeded")
	}
	maxCount = portLimitedCount
	if err := s.checkRootDeviceName(projectID, spec); err != nil {
		return CreatedServer{}, err
	}
	spec.BlockDevices, err = s.transformBlockDevices(projectID, flavor, spec, &source)
	if err != nil {
		return CreatedServer{}, err
	}
	if err := checkMultipleVolumes(spec.BlockDevices, minCount, maxCount); err != nil {
		return CreatedServer{}, err
	}
	if err := constraints.checkEphemeralEncryption(guestSource.name); err != nil {
		return CreatedServer{}, err
	}
	if limit, ok := s.compute.metadataQuotaUnlocked(projectID, request.UserID, len(spec.Metadata)); !ok {
		return CreatedServer{}, createError(ErrServerMetadataQuota,
			"Maximum number of metadata items exceeds %d", limit)
	}
	if message := s.compute.injectedFileQuotaUnlocked(projectID, request.UserID, spec.InjectedFiles); message != "" {
		return CreatedServer{}, createError(ErrPersonalityQuota, "%s", message)
	}
	imageMeta := s.bootImageMeta(projectID, spec, source, flavor.DiskGiB)
	volumeBacked := slices.ContainsFunc(spec.BlockDevices, func(d BlockDevice) bool { return d.boots() && d.onVolume() })
	if err := s.checkBootImage(request, spec.ImageID, source, imageMeta, guestFlavor, volumeBacked); err != nil {
		return CreatedServer{}, err
	}
	if err := s.requestedGroup(request, spec.GroupID); err != nil {
		return CreatedServer{}, err
	}
	if err := s.compute.checkRequestedDestination(spec.Host, spec.HypervisorHostname); err != nil {
		return CreatedServer{}, err
	}
	s.allocation.Lock()
	defer s.allocation.Unlock()
	count, err := s.compute.checkInstanceQuota(projectID, request.UserID, flavor, minCount, maxCount)
	if err != nil {
		return CreatedServer{}, err
	}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1492-L1508
	if spec.UnstorableSchedulerHints {
		return CreatedServer{}, ErrSchedulerHintValue
	}
	if len(spec.BlockDevices) > 0 {
		if err := s.validateBlockDevices(request, spec.ImageID, flavor, spec.BlockDevices); err != nil {
			return CreatedServer{}, err
		}
	}
	if err := s.checkGroupMemberQuota(request, spec.GroupID, count); err != nil {
		return CreatedServer{}, err
	}

	serverIDs, err := s.allocateServerIDs(count)
	if err != nil {
		return CreatedServer{}, err
	}
	s.compute.mu.RLock()
	held := s.compute.holdBuilds
	forced := spec.Forced()
	rejection := s.compute.computeHost.buildRejection(forced)
	if !forced && rejection == "" && s.compute.groupHostExceeded(spec.GroupID, "", count) {
		rejection = buildFailureMessage
	}
	missed := s.compute.missesDestination(spec)
	if missed {
		rejection = noValidHostMessage
	}
	unscheduled := rejection != "" && (!held || missed)
	schedulingFault := domain.Fault{Code: http.StatusInternalServerError, Message: rejection, Exception: "NoValidHost"}
	if fault := constraints.schedulingFault(); fault != nil {
		unscheduled, schedulingFault = true, *fault
	}
	s.compute.mu.RUnlock()

	var builds []serverBuild
	placed := 0
	for _, serverID := range serverIDs {
		build := serverBuild{id: serverID, mappings: newVolumeMappings(spec.BlockDevices)}
		if request.Admin {
			build.mappings.readAnyImage()
		}
		build.local = localDisks(flavor, spec.BlockDevices)
		build.rootName = assignDeviceNames(imageMeta,
			s.imageRootName(projectID, cmp.Or(spec.ImageID, source.metaImageID)), spec.BlockDevices,
			&build.mappings, build.local)
		disks := guestDevices(imageMeta, spec.ConfigDrive, build.rootName, build.local, flavor.EphemeralGiB)
		s.volumes.HoldDevices(serverID, disks)
		if err := s.reserveVolumes(request.Admin, projectID, serverID, &build.mappings); err != nil {
			s.volumes.ForgetServer(serverID)
			s.abandonBuilds(projectID, builds)
			return CreatedServer{}, err
		}
		build.claimed = build.mappings.snapshot()
		if forced && !unscheduled && !held && s.compute.violatesGroup(spec.GroupID, placed+1) {
			// The host checks the group before it allocates networks and volumes.
			build.failure, build.violation = groupViolationMessage, true
			builds = append(builds, build)
			continue
		}
		if !unscheduled {
			build.failure, build.rescheduled = s.unusableNetworkResource(projectID, plan, foreignGroup, serverID)
		}
		if !unscheduled && build.failure == "" {
			build.ports, build.failure, err = s.allocatePorts(projectID, serverID, plan, groupIDs)
			if err != nil {
				s.unreserveVolumes(projectID, serverID, build.mappings)
				s.volumes.ForgetServer(serverID)
				s.abandonBuilds(projectID, builds)
				return CreatedServer{}, err
			}
		}
		switch {
		case unscheduled:
		case !held || build.failure != "":
			// Nova creates the volumes before it meets a network failure.
			// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2906-L2998
			failure := namingFailure(imageMeta, disks, build.mappings)
			unnamed := failure != ""
			if !unnamed {
				failure = s.prepareVolumes(projectID, request.UserID, serverID, &build.mappings)
			}
			if failure != "" {
				build.failure, build.rescheduled = failure, false
			}
			if build.failure != "" {
				s.releasePorts(projectID, serverID, build.ports)
				build.ports = nil
				build.retained = s.releaseVolumes(projectID, serverID, &build.mappings, build.rescheduled)
				if unnamed {
					forgetDataDevices(build.retained, build.rootName)
				}
			}
		}
		if build.failure == "" {
			placed++
		}
		builds = append(builds, build)
	}
	password := spec.AdminPass
	if password == "" {
		password = s.newPassword()
	}

	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()
	if _, ok := s.compute.groupByID(spec.GroupID); !ok && spec.GroupID != "" {
		s.abandonBuilds(projectID, builds)
		return CreatedServer{}, createError(ErrServerGroupNotFound,
			"Instance group %s could not be found.", spec.GroupID)
	}
	now := s.compute.now().UTC()
	var first domain.Server
	for index, build := range builds {
		server := domain.Server{
			ID:               build.id,
			Name:             spec.Name,
			Description:      cloneString(spec.Description),
			Hostname:         cmp.Or(spec.Hostname, defaultHostname(spec.Name, build.id)),
			ReservationID:    derivedReservationID(serverIDs[0]),
			LaunchIndex:      index,
			ConfigDrive:      spec.ConfigDrive,
			AccessIPv4:       spec.AccessIPv4,
			AccessIPv6:       spec.AccessIPv6,
			UserData:         cloneString(spec.UserData),
			ProjectID:        projectID,
			UserID:           request.UserID,
			ImageID:          source.imageID,
			FlavorID:         flavor.ID,
			Flavor:           cloneInstanceFlavor(guestFlavor),
			KeyName:          spec.KeyName,
			AutoDiskConfig:   autoDiskConfig,
			CreatedAt:        now,
			UpdatedAt:        now,
			State:            domain.StatusActive,
			Metadata:         copyMetadata(spec.Metadata),
			Tags:             distinctTags(spec.Tags),
			TrustedCerts:     slices.Clone(spec.TrustedCerts),
			Ports:            build.ports,
			BootVolume:       build.mappings.root,
			AttachedVolumes:  build.mappings.attached,
			PendingVolumes:   build.mappings.pending,
			LocalDisks:       build.local,
			RootDeviceName:   build.rootName,
			ImageMeta:        copyImageMeta(imageMeta),
			BootOwner:        request.bootOwner(),
			AvailabilityZone: spec.Zone,
			RequestedZone:    spec.Zone,
			SchedulerHints:   requestedSchedulerHints(spec),
		}
		if count > 1 {
			suffix := fmt.Sprintf("-%d", index+1)
			server.Name += suffix
			if server.Hostname != "Server-"+build.id {
				server.Hostname += suffix
			}
		}
		if !unscheduled && !held {
			server.AvailabilityZone = s.compute.hostZone()
		}
		switch {
		case unscheduled:
			server.State = domain.StatusError
			fault := schedulingFault
			fault.CreatedAt = now
			server.Fault = &fault
		case build.failure != "":
			server.State = domain.StatusError
			server.Fault = build.fault(forced, now)
		case held:
			server.State = domain.StatusBuild
		default:
			server.SetGuestState(domain.StatusActive)
			server.Placed = true
			server.LaunchedAt = now
			applyImageConfigDrive(&server)
		}
		s.compute.lastID++
		server.InstanceSequence = s.compute.lastID
		record := &serverRecord{server: server, console: bootConsole(server), retained: build.retained,
			claimAborted: !unscheduled && build.failure != "", forced: forced}
		if server.State == domain.StatusBuild {
			record.building, record.batch = true, count
		}
		s.compute.servers[build.id] = record
		s.compute.joinGroup(spec.GroupID, build.id)
		s.compute.recordAction(record, request, domain.ActionCreate)
		switch {
		case unscheduled:
			setEvents(record, schedulingFault.Message, eventScheduleBuild)
		case !held:
			setEvents(record, "", eventBuild)
		}
		if index == 0 {
			first = cloneServer(server)
		}
	}
	return CreatedServer{Server: first, AdminPass: password}, nil
}

// abandonBuilds undoes the claims of servers that will not be recorded. It
// deletes only the volumes that the builds created.
func (s *Servers) abandonBuilds(projectID string, builds []serverBuild) {
	for _, build := range builds {
		s.releasePorts(projectID, build.id, build.ports)
		s.unreserveVolumes(projectID, build.id, build.claimed)
		for _, created := range s.volumes.ListAttachments(build.id) {
			if s.volumes.Detach(build.id, created.VolumeID) == nil {
				_ = s.volumes.Delete(projectID, created.VolumeID)
			}
		}
		s.volumes.ForgetServer(build.id)
	}
}

func (s *Servers) bootSource(admin bool, projectID string, spec ServerCreate) (bootSource, error) {
	if spec.ImageID == "" && len(spec.LegacyBlockDevices) > 0 {
		return s.legacyBootSource(admin, projectID, spec.LegacyBlockDevices)
	}
	if spec.ImageID == "" {
		return s.volumeBootSource(admin, projectID, spec.BlockDevices)
	}
	image, err := s.images.Get(projectID, spec.ImageID)
	if err != nil {
		return bootSource{}, createError(ErrImageNotFound, "Can not find requested image")
	}
	source := bootSource{imageID: image.ID, label: image.ID, status: image.Status()}
	for i := range spec.BlockDevices {
		if device := &spec.BlockDevices[i]; device.boots() && device.onVolume() {
			source.root, source.minDiskGiB = device, image.MinDiskGiB
		}
	}
	return source, nil
}

func (s *Servers) allocateServerIDs(count int) ([]string, error) {
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	var ids []string
	taken := map[string]bool{}
	for range count {
		var allocated string
		for range 8 {
			id := s.newID()
			if _, exists := s.compute.servers[id]; id != "" && !exists && !taken[id] {
				allocated = id
				break
			}
		}
		if allocated == "" {
			return nil, ErrServerIDGeneration
		}
		ids = append(ids, allocated)
		taken[allocated] = true
	}
	return ids, nil
}

// resolveSecurityGroups also returns the first group that only an administrator
// sees. Nova accepts it and then fails the build.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/security_group_api.py#L54-L77
func (s *Servers) resolveSecurityGroups(request ActionRequest, requested []string) ([]string, string, error) {
	if len(requested) == 0 {
		return nil, "", nil
	}
	projectID, foreign := request.ProjectID, ""
	groups, err := s.networks.ListSecurityGroups(projectID, appnetwork.SecurityGroupFilter{})
	if err != nil {
		return nil, "", err
	}
	ids := make([]string, 0, len(requested))
	for _, name := range requested {
		var matches []string
		for _, group := range groups {
			if group.ID == name {
				matches = []string{group.ID}
				break
			}
			if group.ProjectID == projectID && group.Name == name {
				matches = append(matches, group.ID)
			}
		}
		if request.Admin && !slices.Contains(matches, name) {
			found, err := s.networks.ListSecurityGroups(projectID, appnetwork.SecurityGroupFilter{
				IDs: []string{name}, AllProjects: true,
			})
			if err != nil {
				return nil, "", err
			}
			if len(found) > 0 {
				foreign = cmp.Or(foreign, name)
				continue
			}
		}
		switch len(matches) {
		case 0:
			return nil, "", createError(ErrSecurityGroupNotFound, "Security group %s not found.", name)
		case 1:
			if !slices.Contains(ids, matches[0]) {
				ids = append(ids, matches[0])
			}
		default:
			return nil, "", createError(ErrSecurityGroupAmbiguous,
				"Multiple security_group matches found for name '%s', use an ID to be more specific.", name)
		}
	}
	return ids, foreign, nil
}

func (s *Servers) planNetworks(
	request ActionRequest, requests []NetworkRequest, allocation NetworkAllocation,
) ([]plannedPort, error) {
	projectID, admin := request.ProjectID, request.Admin
	if allocation == NetworkAllocationNone {
		return nil, nil
	}
	if len(requests) == 0 {
		available := s.networks.AvailableNetworks(projectID)
		if allocation == NetworkAllocationAuto {
			available = slices.DeleteFunc(available, func(network networkdomain.Network) bool {
				return network.AdminDown && !s.networks.NetworkShared(projectID, network.ID)
			})
		}
		switch len(available) {
		case 0:
			if allocation == NetworkAllocationAuto {
				caller := appnetwork.Caller{ProjectID: projectID}
				if err := s.networks.CheckAutoAllocationRequirements(caller); err != nil {
					return nil, createError(ErrNetworkAutoAllocation, autoAllocationFailure, projectID)
				}
				return []plannedPort{{autoAllocate: true, hasSubnet: true}}, nil
			}
			return nil, nil
		case 1:
			return []plannedPort{{
				networkID: available[0].ID,
				hasSubnet: len(available[0].SubnetIDs) > 0,
				admin:     admin,
				external:  s.externalAttachForbidden(request, available[0]),
			}}, nil
		default:
			return nil, createError(ErrNetworkAmbiguous,
				"Multiple possible networks found, use a Network ID to be more specific.")
		}
	}

	plan := make([]plannedPort, 0, len(requests))
	for _, request := range requests {
		if request.PortID == "" {
			plan = append(plan, plannedPort{networkID: request.NetworkID, address: request.FixedIP, tag: request.Tag})
			continue
		}
		port, err := s.networks.VisiblePort(networkCaller(projectID, admin), request.PortID)
		if err != nil {
			return nil, createError(ErrPortNotFound, "Port id %s could not be found.", request.PortID)
		}
		if port.DeviceID != "" {
			return nil, createError(ErrPortInUse, "Port %s is still in use.", request.PortID)
		}
		unaddressed := port.IPAllocation == networkdomain.IPAllocationDeferred ||
			port.IPAllocation == networkdomain.IPAllocationNone
		if !unaddressed && !port.FixedIP.IsValid() {
			return nil, createError(ErrPortRequiresFixedIP,
				"Port %s requires a FixedIP in order to be used.", request.PortID)
		}
		plan = append(plan, plannedPort{
			networkID: port.NetworkID, portID: port.ID, hasSubnet: true, tag: request.Tag,
			foreign: port.ProjectID != projectID,
		})
	}

	for _, planned := range plan {
		if planned.address == nil {
			continue
		}
		if deviceID, used := s.networks.AddressDevice(
			networkCaller(projectID, admin), planned.networkID, *planned.address); used {
			return nil, createError(ErrFixedIPInUse,
				"Fixed IP address %s is already in use on instance %s.", planned.address, deviceID)
		}
	}

	var missing []string
	for i := range plan {
		if plan[i].portID != "" {
			continue
		}
		network, err := s.networks.VisibleNetwork(networkCaller(projectID, admin), plan[i].networkID)
		if err != nil {
			if !slices.Contains(missing, plan[i].networkID) {
				missing = append(missing, plan[i].networkID)
			}
			continue
		}
		if len(network.SubnetIDs) == 0 {
			return nil, createError(ErrNetworkRequiresSubnet,
				"Network %s requires a subnet in order to boot instances on.", network.ID)
		}
		plan[i].hasSubnet = true
		plan[i].admin = admin
		plan[i].external = s.externalAttachForbidden(request, network)
	}
	if len(missing) > 0 {
		return nil, createError(ErrNetworkNotFound, "Network %s could not be found.", strings.Join(missing, ", "))
	}
	return plan, nil
}

func networkCaller(projectID string, admin bool) appnetwork.Caller {
	return appnetwork.Caller{ProjectID: projectID, Admin: admin}
}

// unusableNetworkResource returns why the compute host refuses a port or a
// security group of another project, which Nova's API accepts from an
// administrator, and whether Nova retries the build. An external network is
// refused before the groups are read, and an automatic network is allocated by
// then and outlives the failure.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L706-L905
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L1202-L1217
func (s *Servers) unusableNetworkResource(
	projectID string, plan []plannedPort, foreignGroup, serverID string,
) (failure string, rescheduled bool) {
	for _, planned := range plan {
		if planned.foreign {
			return fmt.Sprintf("Port %s not usable for instance %s.", planned.portID, serverID), true
		}
	}
	if foreignGroup == "" || len(plan) == 0 ||
		slices.ContainsFunc(plan, func(planned plannedPort) bool { return planned.external }) {
		return "", false
	}
	if plan[0].autoAllocate {
		if _, err := s.networks.AutoAllocatedTopology(appnetwork.Caller{ProjectID: projectID}, projectID); err != nil {
			return fmt.Sprintf(autoAllocationFailure, projectID), false
		}
	}
	return fmt.Sprintf("Security group %s not found.", foreignGroup), true
}

// allocatePorts binds requested ports and creates the others. It returns a
// build failure reason, or an error that rejects the request.
func (s *Servers) allocatePorts(
	projectID, serverID string, plan []plannedPort, groupIDs []string,
) ([]domain.ServerPort, string, error) {
	var ports []domain.ServerPort
	rollback := func() {
		s.releasePorts(projectID, serverID, ports)
		ports = nil
	}
	for _, planned := range plan {
		if planned.autoAllocate {
			caller := appnetwork.Caller{ProjectID: projectID}
			networkID, err := s.networks.AutoAllocatedTopology(caller, projectID)
			if err != nil {
				rollback()
				return nil, fmt.Sprintf(autoAllocationFailure, projectID), nil
			}
			planned.networkID = networkID
		}
		if planned.external {
			rollback()
			return nil, fmt.Sprintf("It is not allowed to create an interface on external network %s",
				planned.networkID), nil
		}
		if planned.portID != "" {
			_, failed, err := s.bindServerPort(projectID, planned.portID, serverID)
			var incompatible *appnetwork.HostNotCompatibleError
			var unconnected *appnetwork.HostNotConnectedError
			switch {
			case errors.As(err, &incompatible):
				rollback()
				return nil, fmt.Sprintf(fixedIPInvalidOnHost, incompatible.PortID), nil
			case errors.As(err, &unconnected):
				rollback()
				return nil, unconnected.Error(), nil
			case err != nil:
				rollback()
				return nil, "", createError(ErrPortInUse, "Port %s is still in use.", planned.portID)
			}
			ports = append(ports, domain.ServerPort{ID: planned.portID, Preserve: true, Tag: planned.tag})
			if failed {
				rollback()
				return nil, networkAllocationFailure, nil
			}
			continue
		}
		if !planned.hasSubnet {
			rollback()
			return nil, "Network requires port_security_enabled and subnet associated in order to apply " +
				"security groups.", nil
		}
		var groups *[]string
		if groupIDs != nil {
			groups = &groupIDs
		}
		port, err := s.networks.CreateDevicePort(
			networkCaller(projectID, planned.admin), planned.networkID, planned.address, groups,
			serverID, networkdomain.DeviceOwnerCompute)
		var incompatible *appnetwork.HostNotCompatibleError
		if errors.As(err, &incompatible) {
			rollback()
			return nil, fmt.Sprintf(fixedIPInvalidOnHost, incompatible.PortID), nil
		}
		if err != nil {
			rollback()
			return nil, err.Error(), nil
		}
		ports = append(ports, domain.ServerPort{ID: port.ID, Tag: planned.tag})
	}
	return ports, "", nil
}

func (s *Servers) releasePorts(projectID, serverID string, ports []domain.ServerPort) {
	for _, port := range ports {
		if port.Preserve || s.networks.DeletePort(projectID, port.ID) != nil {
			_ = s.networks.UnbindPort(projectID, port.ID, serverID)
		}
	}
}

const taskDeleting = "deleting"

var ErrPortDeallocation = errors.New("port deallocation was refused")

var deleteRecordedStates = []domain.Status{domain.StatusShelvedOffloaded, domain.StatusError}

// Delete removes an unlocked server in any state, detaches its volumes,
// unbinds the ports it was given, and deletes the ports it created. It first
// confirms a pending resize, and leaves a down compute service out. A port that
// Networking refuses to delete stops the deletion.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2606-L2656
func (s *Servers) Delete(request ActionRequest, serverID string) error {
	s.compute.mu.Lock()
	defer s.compute.mu.Unlock()

	return s.delete(request, serverID)
}

func (s *Servers) delete(request ActionRequest, serverID string) error {
	projectID := request.ProjectID
	record, ok := s.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if deleteInProgress(record) && !s.compute.computeHost.down() {
		return nil
	}
	reverting := record.holds(domain.ActionRevertResize)
	record.abandonHeld()
	if record.server.Status() == domain.StatusResized && !reverting {
		s.compute.recordAction(record, request, domain.ActionConfirmResize)
		record.server.State, record.server.Resize = record.server.Resize.State, nil
	}
	remove := func() error { return s.remove(record, request, serverID) }
	if !record.server.Placed || s.compute.computeHost.down() {
		return remove()
	}
	return s.compute.perform(record, request, domain.ActionDelete, taskDeleting, remove, nil)
}

// deleteInProgress also covers a server that a refused local delete left in
// a deleting task state on its host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2612-L2618
func deleteInProgress(record *serverRecord) bool {
	return record.holds(domain.ActionDelete) ||
		record.server.Placed && slices.Contains([]string{taskDeleting, taskSoftDeleting}, record.server.TaskState)
}

func (s *Servers) remove(record *serverRecord, request ActionRequest, serverID string) error {
	projectID := request.ProjectID
	s.compute.closeResizeMigration(serverID, domain.MigrationStatusConfirmed)
	if record.server.PendingImageID != "" {
		s.compute.abandonHeldImage(record, false)
		s.dropImage(projectID, record.server.PendingImageID)
		if !s.compute.computeHost.down() {
			// Nova's backup ignores the missing server and still rotates.
			// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4587
			s.rotateBackups(record, record.server.PendingImageID)
		}
		record.server.PendingImageID = ""
	}
	if slices.Contains(shelvedStates, record.server.Status()) && record.server.ShelvedImageID != "" {
		s.dropShelvedImage(request, record.server.ShelvedImageID)
	}
	scheduled := record.server.Placed || slices.Contains(deleteRecordedStates, record.server.Status())
	if scheduled {
		kept, err := s.deallocatePorts(request, serverID, s.devicePorts(projectID, serverID, record.server.Ports))
		if err != nil {
			return s.failDelete(record, request, kept)
		}
	} else {
		s.releasePorts(projectID, serverID, record.server.Ports)
	}
	delete(s.compute.servers, serverID)
	s.compute.removeMigrations(serverID)
	if scheduled {
		s.compute.recordAction(record, request, domain.ActionDelete)
		if s.compute.computeHost.down() {
			record.actions[len(record.actions)-1].Events = nil
		}
		s.compute.releaseShares(record)
	}
	s.compute.deleted[serverID] = &serverRecord{
		server: deletedServer(record.server, s.compute.now().UTC()), actions: record.actions,
	}
	s.compute.leaveGroups(serverID)
	bootVolume := record.server.BootVolume
	for _, attachment := range record.attachments(
		s.volumes.ListAttachments(serverID), s.volumes.OrphanedAttachments(serverID)...,
	) {
		if bootVolume != nil && bootVolume.VolumeID == attachment.VolumeID {
			s.releaseBootVolume(request.Admin, projectID, serverID, bootVolume)
			continue
		}
		err := s.volumes.ReleaseAttachment(serverID, attachment.VolumeID)
		if err != nil && !errors.Is(err, appvolume.ErrAttachmentNotFound) {
			continue
		}
		if slices.ContainsFunc(record.server.AttachedVolumes, func(mapping domain.AttachedVolume) bool {
			return mapping.VolumeID == attachment.VolumeID && mapping.DeleteOnTermination
		}) {
			_ = s.volumes.Delete(volumeAccess(s.volumes, request.Admin, projectID, attachment.VolumeID),
				attachment.VolumeID)
		}
	}
	s.volumes.ForgetServer(serverID)
	return nil
}

// devicePorts returns the ports the server was given and the others that
// Networking lists for it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L1834-L1858
func (s *Servers) devicePorts(projectID, serverID string, ports []domain.ServerPort) []domain.ServerPort {
	selected := slices.DeleteFunc(slices.Clone(ports), func(port domain.ServerPort) bool { return !port.Preserve })
	for _, listed := range s.networks.DevicePorts(projectID, serverID) {
		if !slices.ContainsFunc(selected, func(port domain.ServerPort) bool { return port.ID == listed.ID }) {
			selected = append(selected, domain.ServerPort{ID: listed.ID})
		}
	}
	return selected
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L1818-L1858
func (s *Servers) deallocatePorts(
	request ActionRequest, serverID string, ports []domain.ServerPort,
) (kept []domain.ServerPort, refusal error) {
	floatingIPProjectID := request.ProjectID
	if request.Admin {
		floatingIPProjectID = ""
	}
	for _, port := range ports {
		if port.Preserve {
			_ = s.networks.UnbindPort(request.ProjectID, port.ID, serverID)
			continue
		}
		err := s.networks.DeletePortSeeingFloatingIPs(floatingIPProjectID, request.ProjectID, port.ID)
		if err != nil && !errors.Is(err, appnetwork.ErrPortNotFound) {
			kept = append(kept, port)
			if refusal == nil {
				refusal = err
			}
		}
	}
	return kept, refusal
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3138-L3167
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2738-L2764
func (s *Servers) failDelete(
	record *serverRecord, request ActionRequest, kept []domain.ServerPort,
) error {
	server := &record.server
	server.Ports = kept
	server.UpdatedAt = s.compute.now().UTC()
	if !server.Placed || s.compute.computeHost.down() {
		server.TaskState = taskDeleting
		return ErrPortDeallocation
	}
	server.TaskState = ""
	s.compute.recordAction(record, request, domain.ActionDelete)
	setEvents(record, conflictFailure, eventTerminate)
	server.ClearFault()
	server.Fault = &domain.Fault{
		Code: http.StatusInternalServerError, Message: conflictFailure, CreatedAt: server.UpdatedAt,
	}
	return nil
}

// Get reads the server detail and adds its live network view.
func (s *Servers) Get(projectID, serverID string) (ServerDetail, error) {
	detail, err := s.compute.Get(projectID, serverID)
	if err != nil {
		return ServerDetail{}, err
	}
	return s.describe(detail), nil
}

func (s *Servers) List(projectID string, filter ListFilter) []ServerDetail {
	page, _ := s.ListPage(projectID, ServerListOptions{PageOptions: PageOptions{Filter: filter, Limit: -1}})
	return page.Servers
}

type ServerListOptions struct {
	PageOptions
	IP  *string
	IP6 *string
}

func (s *Servers) ListBasicPage(projectID string, options ServerListOptions) (ServerSummaryPage, error) {
	return s.compute.ListBasicPage(projectID, s.resolveListOptions(projectID, options))
}

func (s *Servers) ListPage(projectID string, options ServerListOptions) (ServerPage, error) {
	page, err := s.compute.ListPage(projectID, s.resolveListOptions(projectID, options))
	if err != nil {
		return ServerPage{}, err
	}
	for i, detail := range page.Servers {
		page.Servers[i] = s.describe(detail)
	}
	return page, nil
}

func (s *Servers) resolveListOptions(projectID string, options ServerListOptions) PageOptions {
	page := options.PageOptions
	if options.IP != nil || options.IP6 != nil {
		projects := []string{projectID}
		if page.Filter.AllProjects {
			projects = s.compute.serverProjects()
		}
		var devices []string
		for _, project := range projects {
			for _, address := range []*string{options.IP, options.IP6} {
				if address != nil {
					devices = append(devices, s.networks.DeviceIDsByFixedIPSubstring(project, *address)...)
				}
			}
		}
		candidates := make(map[string]struct{})
		for _, id := range devices {
			if page.Filter.CandidateIDs != nil {
				if _, selected := page.Filter.CandidateIDs[id]; !selected {
					continue
				}
			}
			candidates[id] = struct{}{}
		}
		if id := page.Filter.ID; id != nil {
			if len(devices) > 0 && *id != "" {
				candidates[*id] = struct{}{}
			}
			page.Filter.ID = nil
		}
		page.Filter.CandidateIDs = candidates
	}
	return page
}

func (s *Servers) UpdateName(projectID, serverID string, name *string) (ServerDetail, error) {
	return s.Update(projectID, serverID, ServerUpdate{Name: name})
}

func (s *Servers) Update(projectID, serverID string, update ServerUpdate) (ServerDetail, error) {
	detail, err := s.compute.Update(projectID, serverID, update)
	if err != nil {
		return ServerDetail{}, err
	}
	return s.describe(detail), nil
}

// describe hides addresses while the server builds, as Nova does.
func (s *Servers) describe(detail ServerDetail) ServerDetail {
	return s.describeNetworks(detail, detail.Status() == domain.StatusBuild)
}

func (s *Servers) describeNetworks(detail ServerDetail, hideAddresses bool) ServerDetail {
	fixed := map[string][]ServerAddress{}
	floating := map[string][]ServerAddress{}
	var labels []string
	for _, port := range detail.Ports {
		described, err := s.networks.DescribePort(detail.ProjectID, port.ID)
		if err != nil {
			continue
		}
		detail.SecurityGroups = append(detail.SecurityGroups, described.SecurityGroupNames...)
		if hideAddresses {
			continue
		}
		label := described.NetworkName
		if !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
		mac := described.Port.MACAddress
		for _, held := range described.Port.FixedIPs() {
			fixed[label] = append(fixed[label], ServerAddress{Address: held.Address, MAC: mac})
		}
		for _, address := range described.FloatingAddresses {
			floating[label] = append(floating[label], ServerAddress{Address: address, Floating: true, MAC: mac})
		}
	}
	for _, label := range labels {
		detail.Networks = append(detail.Networks, ServerNetwork{
			Label:     label,
			Addresses: append(fixed[label], floating[label]...),
		})
	}
	return detail
}

// deletedServer keeps what Nova still reads from a destroyed instance: its
// columns and flavor, but none of the soft-deleted records joined to it.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3420-L3439
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1310-L1368
func deletedServer(server domain.Server, now time.Time) domain.Server {
	deleted := cloneServer(server)
	deleted.State, deleted.TaskState = domain.StatusDeleted, ""
	deleted.UpdatedAt, deleted.TerminatedAt = now, now
	deleted.Metadata, deleted.Tags, deleted.LockedReason = nil, nil, ""
	deleted.Ports, deleted.BootVolume, deleted.AttachedVolumes = nil, nil, nil
	deleted.Fault, deleted.PastFault = nil, nil
	return deleted
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L325-L331
func requestedSchedulerHints(spec ServerCreate) map[string][]string {
	hints := cloneSchedulerHints(spec.SchedulerHints)
	if hints == nil {
		hints = map[string][]string{}
	}
	if spec.GroupID != "" {
		hints[groupSchedulerHint] = []string{spec.GroupID}
	}
	return hints
}
