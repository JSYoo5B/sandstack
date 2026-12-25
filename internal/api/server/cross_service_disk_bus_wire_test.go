package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func (s *crossServiceSuite) imageWith(properties string) string {
	s.T().Helper()
	return uploadPropertyImage(s.T(), s.instance, s.token,
		`{"name":"guest","disk_format":"raw","container_format":"bare",`+properties+`}`)
}

func (s *crossServiceSuite) isoImage(properties string) string {
	s.T().Helper()
	auth := map[string]string{"X-Auth-Token": s.token}
	id := createWireImage(s.T(), s.instance, auth,
		`{"name":"installer","disk_format":"iso","container_format":"bare"`+properties+`}`)
	data := strings.Repeat("\x00", 32*1024) + "\x01CD001" + strings.Repeat("\x00", 74) + "\x01" +
		strings.Repeat("\x00", 48) + "\x08" + strings.Repeat("\x00", 4*1024)
	auth["Content-Type"] = "application/octet-stream"
	status, _, body := request(s.T(), s.instance, http.MethodPut, imagesPath+"/"+id+"/file", data, auth)
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	return id
}

func (s *crossServiceSuite) rootDevice(serverID string) string {
	s.T().Helper()
	_, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.3", http.MethodGet, "/servers/"+serverID, "")
	var shown struct {
		Server struct {
			Root string `json:"OS-EXT-SRV-ATTR:root_device_name"`
		} `json:"server"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown), "%s", body)
	return shown.Server.Root
}

const diskLimitMessage = "The maximum allowed number of disk devices (4) to attach to a single instance " +
	"has been exceeded."

// The host names the disks before it attaches a volume, so the volumes return.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L160-L210
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2927-L2966
func (s *crossServiceSuite) TestABuildWithTooManyIDEDisksIsAborted() {
	for _, test := range []struct {
		name, configDrive string
		volumes           int
		aborted, held     bool
	}{
		{name: "four disks", configDrive: "false", volumes: 3},
		{name: "five disks", configDrive: "false", volumes: 4, aborted: true},
		{name: "five disks of a held build", configDrive: "false", volumes: 4, aborted: true, held: true},
		{name: "config drive", configDrive: "true", volumes: 3, aborted: true},
		{name: "config drive of a held build", configDrive: "true", volumes: 3, aborted: true, held: true},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			imageID := s.imageWith(`"hw_disk_bus":"ide"`)
			devices := `{"boot_index":0,"uuid":"` + imageID + `","source_type":"image","destination_type":"local"}`
			kept := map[string]string{}
			var deleted string
			for index := range test.volumes {
				id := createDataVolume(s.T(), s.instance, s.clients.volume, "data"+strconv.Itoa(index))
				devices += `,{"uuid":"` + id + `","source_type":"volume","destination_type":"volume",` +
					`"delete_on_termination":` + strconv.FormatBool(index == 0) + `}`
				if index == 0 {
					deleted = id
					continue
				}
				kept[id] = "available"
			}
			if test.held {
				s.control("/hold-builds")
			}

			serverID := s.boot(`"networks":"none","config_drive":` + test.configDrive + `,"imageRef":"` + imageID +
				`","block_device_mapping_v2":[` + devices + `]`)
			if test.held {
				s.Require().Equal("BUILD", s.server(serverID).Status)
				s.control("/servers/" + serverID + "/complete-create")
			}

			shown := s.server(serverID)
			if !test.aborted {
				s.Equal("ACTIVE", shown.Status)
				s.Contains(serverDevices(s.T(), s.clients.compute, serverID), "/dev/hdd")
				return
			}
			s.Equal("ERROR", shown.Status)
			s.Equal("Build of instance "+serverID+" aborted: "+diskLimitMessage, shown.Fault.Message)
			s.Equal(kept, s.volumes())
			s.NotContains(s.volumes(), deleted)
			for device := range serverDevices(s.T(), s.clients.compute, serverID) {
				s.Empty(device)
			}
		})
	}
}

// The config drive is a CD-ROM that takes the first name the other disks leave.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L13569-L13587
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L567-L663
func (s *crossServiceSuite) TestAConfigDriveTakesADiskName() {
	for _, test := range []struct{ name, properties, configDrive, first, second string }{
		{"virtio", `"hw_disk_bus":"virtio"`, "true", "/dev/vdb", "/dev/vdc"},
		{"ide", `"hw_disk_bus":"ide"`, "true", "/dev/hdc", "/dev/hdd"},
		{"ide by the image", `"hw_disk_bus":"ide","img_config_drive":"mandatory"`, "false", "/dev/hdc", "/dev/hdd"},
		{"scsi", `"hw_disk_bus":"scsi"`, "true", "/dev/sdb", "/dev/sdc"},
		{"scsi on q35", `"hw_disk_bus":"scsi","hw_machine_type":"pc-q35-9.0"`, "true", "/dev/sdc", "/dev/sdd"},
		{"scsi on aarch64", `"hw_disk_bus":"scsi","architecture":"aarch64"`, "true", "/dev/sdc", "/dev/sdd"},
		{"bus of the drive", `"hw_disk_bus":"virtio","hw_cdrom_bus":"virtio"`, "true", "/dev/vdc", "/dev/vdd"},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			serverID := s.boot(`"networks":"none","config_drive":` + test.configDrive +
				`,"imageRef":"` + s.imageWith(test.properties) + `"`)

			first := s.attachData(serverID, "first")
			second := s.attachData(serverID, "second")

			s.Equal(map[string]string{test.first: first, test.second: second},
				serverDevices(s.T(), s.clients.compute, serverID))
			if test.first != "/dev/hdc" {
				return
			}
			third := createDataVolume(s.T(), s.instance, s.clients.volume, "third")
			status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
				`{"volumeAttachment":{"volumeId":"`+third+`"}}`)
			s.Equal(http.StatusForbidden, status, "%s", body)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L364-L460
func (s *crossServiceSuite) TestAnISOImageBootsFromACDROM() {
	for _, test := range []struct{ name, properties, root, optical string }{
		{"default machine", "", "/dev/hda", "/dev/hdb"},
		{"q35", `,"hw_machine_type":"q35"`, "/dev/sda", "/dev/sdb"},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			imageID := s.isoImage(test.properties)
			optical := createDataVolume(s.T(), s.instance, s.clients.volume, "optical")
			serverID := s.boot(`"networks":"none","imageRef":"` + imageID + `","block_device_mapping_v2":[` +
				`{"boot_index":0,"uuid":"` + imageID + `","source_type":"image","destination_type":"local"},` +
				`{"uuid":"` + optical + `","source_type":"volume","destination_type":"volume","device_type":"cdrom"}]`)

			disk := s.attachData(serverID, "disk")

			s.Equal(test.root, s.rootDevice(serverID))
			s.Equal(map[string]string{test.optical: optical, "/dev/vda": disk},
				serverDevices(s.T(), s.clients.compute, serverID))
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3947-L3972
func (s *crossServiceSuite) TestARebuiltServerAttachesOnTheBusOfItsImage() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	imageID := s.imageWith(`"hw_disk_bus":"scsi"`)
	s.act(serverID, `{"rebuild":{"imageRef":"`+imageID+`"}}`, http.StatusAccepted)

	volumeID := s.attachData(serverID, "data")

	s.Equal("/dev/vda", s.rootDevice(serverID))
	s.Equal(map[string]string{"/dev/sda": volumeID}, serverDevices(s.T(), s.clients.compute, serverID))
}

// A snapshot passes the requirement on to the servers rebuilt from it, and a
// suspended guest is shut down for libvirt.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3264-L3276
func (s *crossServiceSuite) TestTheGuestAgentRequirementFollowsTheImageAndThePowerState() {
	imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
	rebuilt := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	source := s.boot(`"networks":"none","imageRef":"` + s.imageWith(`"os_require_quiesce":"true"`) + `"`)
	s.act(source, `{"suspend":null}`, http.StatusAccepted)
	s.act(source, `{"createImage":{"name":"cold"}}`, http.StatusAccepted)
	cold := imagesNamed(s.T(), imageClient, "cold")
	s.Require().Len(cold, 1)

	s.act(rebuilt, `{"rebuild":{"imageRef":"`+cold[0].ID+`"}}`, http.StatusAccepted)
	s.act(rebuilt, `{"createImage":{"name":"live"}}`, http.StatusAccepted)
	s.act(source, `{"resume":null}`, http.StatusAccepted)
	s.act(source, `{"pause":null}`, http.StatusAccepted)
	s.act(source, `{"createImage":{"name":"live"}}`, http.StatusAccepted)

	s.Empty(imagesNamed(s.T(), imageClient, "live"))
	s.Equal("PAUSED", s.state(source).Status)
	for _, serverID := range []string{rebuilt, source} {
		s.Nil(s.state(serverID).TaskState)
		s.Equal(quiesceRefusal, s.recordedFault(serverID))
	}
}
