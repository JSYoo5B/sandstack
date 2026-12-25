package volume

// DeviceName is the name of the disk at an index of its bus: vda to vdz, then
// vdaa and so on.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L497-L520
func DeviceName(prefix string, index int) string {
	letters := ""
	for ; index >= 0; index = index/26 - 1 {
		letters = string(rune('a'+index%26)) + letters
	}
	return prefix + letters
}
