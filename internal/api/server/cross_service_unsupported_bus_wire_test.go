package server_test

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L215-L285
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2927-L2966
func (s *crossServiceSuite) TestABusTheHypervisorLacksAbortsTheBuild() {
	for _, test := range []struct{ image, hints string }{
		{image: `"hw_disk_bus":"xen"`, hints: `"device_type":"disk"`},
		{image: `"hw_cdrom_bus":"lxc"`, hints: `"device_type":"disk"`},
		{image: `"hw_floppy_bus":"xen"`, hints: `"device_type":"floppy"`},
	} {
		s.SetupTest()

		serverID, volumeID := s.bootWithTypedDisk(test.image, test.hints)

		shown := s.server(serverID)
		s.Equal("ERROR", shown.Status, test.image)
		s.Equal("Build of instance "+serverID+" aborted: Failure prepping block device.", shown.Fault.Message)
		s.Equal(map[string]string{volumeID: "available"}, s.volumes())
	}
}
