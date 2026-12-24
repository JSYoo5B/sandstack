package image_test

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const vmdkDescriptor = "# Disk DescriptorFile\nversion=1\nCID=fffffffe\nparentCID=ffffffff\n" +
	"createType=\"monolithicSparse\"\n\n# Extent description\nRW 2048 SPARSE \"disk.vmdk\"\n"

func vhdImage(virtualSize uint64, length int) string {
	data := make([]byte, length)
	copy(data, "conectix")
	if length >= 48 {
		binary.BigEndian.PutUint64(data[40:48], virtualSize)
	}
	return string(data)
}

func vdiImage(virtualSize uint64) string {
	data := make([]byte, 1024)
	binary.LittleEndian.PutUint32(data[0x40:0x44], 0xBEDA107F)
	binary.LittleEndian.PutUint64(data[0x170:0x178], virtualSize)
	return string(data)
}

func isoImage(blocks uint32) string {
	data := make([]byte, 36*1024)
	header := data[32*1024:]
	header[0] = 1
	copy(header[1:6], "CD001")
	binary.LittleEndian.PutUint32(header[80:84], blocks)
	binary.LittleEndian.PutUint16(header[128:130], 2048)
	return string(data)
}

func luksImage(version uint16) string {
	data := make([]byte, 4096)
	copy(data, "LUKS\xba\xbe")
	binary.BigEndian.PutUint16(data[6:8], version)
	return string(data)
}

func vmdkHeader(sectors, grainDirectory uint64, version uint32) []byte {
	header := make([]byte, 512)
	copy(header, "KDMV")
	binary.LittleEndian.PutUint32(header[4:8], version)
	binary.LittleEndian.PutUint64(header[12:20], sectors)
	binary.LittleEndian.PutUint64(header[28:36], 1)
	binary.LittleEndian.PutUint64(header[36:44], 1)
	binary.LittleEndian.PutUint64(header[56:64], grainDirectory)
	return header
}

func vmdkImage(sectors uint64, descriptor string) string {
	data := append(vmdkHeader(sectors, 0, 1), make([]byte, 1024)...)
	copy(data[512:1024], descriptor)
	return string(data)
}

func streamOptimizedVMDK(footerVersion uint32) string {
	data := []byte(vmdkImage(2048, strings.Replace(vmdkDescriptor, "monolithicSparse", "streamOptimized", 1)))
	copy(data, vmdkHeader(2048, math.MaxUint64, 1))
	marker := make([]byte, 512)
	binary.LittleEndian.PutUint32(marker[12:16], 3)
	data = append(data, marker...)
	data = append(data, vmdkHeader(2048, 0, footerVersion)...)
	return string(append(data, make([]byte, 512)...))
}

func vhdxImage(virtualSize uint64) string {
	const metadata = 1 << 20
	data := make([]byte, metadata+128*1024)
	copy(data, "vhdxfile")
	table := data[192*1024:]
	copy(table, "regi")
	binary.LittleEndian.PutUint32(table[8:12], 1)
	copy(table[16:32], guidBytes(0x8B7CA206, 0x4790, 0x4B9A, 0xB8, 0xFE, 0x57, 0x5F, 0x05, 0x0F, 0x88, 0x6E))
	binary.LittleEndian.PutUint64(table[32:40], metadata)
	entries := data[metadata:]
	copy(entries, "metadata")
	binary.LittleEndian.PutUint16(entries[10:12], 1)
	copy(entries[32:48], guidBytes(0x2FA54224, 0xCD1B, 0x4876, 0xB2, 0x11, 0x5D, 0xBE, 0xD8, 0x3B, 0xF4, 0xB8))
	binary.LittleEndian.PutUint32(entries[48:52], 64*1024)
	binary.LittleEndian.PutUint32(entries[52:56], 8)
	binary.LittleEndian.PutUint64(entries[64*1024:], virtualSize)
	return string(data)
}

func guidBytes(first uint32, second, third uint16, rest ...byte) []byte {
	guid := binary.LittleEndian.AppendUint32(nil, first)
	guid = binary.LittleEndian.AppendUint16(guid, second)
	guid = binary.LittleEndian.AppendUint16(guid, third)
	return append(guid, rest...)
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/config.py#L94-L107
func TestDefaultFormatsFollowGlanceConfiguration(t *testing.T) {
	containerFormats := domain.ContainerFormats()
	diskFormats := domain.DiskFormats()

	assert.Equal(t, []string{"ami", "ari", "aki", "bare", "ovf", "ova", "docker", "compressed", "luks"}, containerFormats)
	assert.Equal(t, []string{"ami", "ari", "aki", "vhd", "vhdx", "vmdk", "raw", "qcow2", "vdi", "iso", "ploop"},
		diskFormats)

	containerFormats[0] = "changed"

	assert.Equal(t, "ami", domain.ContainerFormats()[0])
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L597-L697
// https://opendev.org/openstack/oslo.utils/src/tag/10.3.0/oslo_utils/imageutils/format_inspector.py
func TestInspectDataMeasuresEachInspectedDiskFormat(t *testing.T) {
	for _, test := range []struct {
		name, containerFormat, diskFormat, data string
		want                                    int64
	}{
		{"vhd", "bare", "vhd", vhdImage(1<<30, 1024), 1 << 30},
		{"vhdx", "bare", "vhdx", vhdxImage(1 << 32), 1 << 32},
		{"monolithic sparse vmdk", "bare", "vmdk", vmdkImage(2048, vmdkDescriptor), 2048 * 512},
		{"stream optimized vmdk", "bare", "vmdk", streamOptimizedVMDK(1), 2048 * 512},
		{"vdi", "bare", "vdi", vdiImage(1 << 25), 1 << 25},
		{"iso", "bare", "iso", isoImage(100), 100 * 2048},
		{"raw claim of vhd", "bare", "raw", vhdImage(1<<30, 1024), 1024},
		{"raw claim of luks version 1", "bare", "raw", luksImage(1), 4096},
		{"raw data for ami", "bare", "ami", "kernel bytes", 0},
		{"raw data for aki", "bare", "aki", "kernel bytes", 0},
		{"raw data for ari", "bare", "ari", "ramdisk bytes", 0},
		{"raw data for ploop", "bare", "ploop", "ploop bytes", 0},
		{"uninspected ovf container", "ovf", "vmdk", "not a vmdk", 0},
		{"uninspected ova container", "ova", "raw", luksImage(2), 0},
		{"uninspected docker container", "docker", "raw", "layer", 0},
		{"uninspected compressed container", "compressed", "qcow2", "gzip", 0},
		{"uninspected ami container", "ami", "ami", "kernel bytes", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			size, err := domain.InspectData(test.containerFormat, test.diskFormat, test.data)

			require.NoError(t, err)
			assert.Equal(t, test.want, size)
		})
	}
}

// https://opendev.org/openstack/oslo.utils/src/tag/10.3.0/oslo_utils/imageutils/format_inspector.py
func TestInspectDataRejectsUnsafeOrIncompleteDiskFormats(t *testing.T) {
	unsafeExtent := strings.Replace(vmdkDescriptor, `"disk.vmdk"`, `"/etc/passwd"`, 1)
	flatDescriptor := strings.Replace(vmdkDescriptor, "monolithicSparse", "monolithicFlat", 1)
	unknownLine := vmdkDescriptor + "unexpected descriptor line\n"
	for _, test := range []struct {
		name, diskFormat, data, message string
	}{
		{"raw data for vhd", "vhd", "hello", "Image disk_format vhd does not match stream data raw"},
		{"raw data for iso", "iso", "hello", "Image disk_format iso does not match stream data raw"},
		{"vhd data for ami", "ami", vhdImage(1<<30, 1024), "Image disk_format ami does not match stream data vhd"},
		{"short vhd", "vhd", vhdImage(0, 100), "Incomplete file cannot be safety checked"},
		{"short vhdx", "vhdx", "vhdxfile", "Incomplete file cannot be safety checked"},
		{"vmdk extent path", "vmdk", vmdkImage(2048, unsafeExtent), "Image failed safety checks"},
		{"vmdk flat subformat", "vmdk", vmdkImage(2048, flatDescriptor), "Image failed safety checks"},
		{"vmdk unknown line", "vmdk", vmdkImage(2048, unknownLine), "Image failed safety checks"},
		{"vmdk version 4", "vmdk", string(vmdkHeader(2048, 0, 4)) + strings.Repeat("\x00", 512),
			"Image failed safety checks"},
		{"vmdk footer mismatch", "vmdk", streamOptimizedVMDK(2), "Image failed safety checks"},
		{"vmdk descriptor past data", "vmdk", string(vmdkHeader(2048, 0, 1)), "Incomplete file cannot be safety checked"},
		{"raw claim of luks version 2", "raw", luksImage(2), "Image failed safety checks"},
		{"raw claim of qed", "raw", "QED\x00" + strings.Repeat("\x00", 1020), "Image failed safety checks"},
		{"text vmdk descriptor", "vmdk", vmdkDescriptor, "Image format inspection failed"},
		{"text vmdk descriptor for qcow2", "qcow2", vmdkDescriptor,
			"Image disk_format qcow2 does not match stream data vmdk"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := domain.InspectData("bare", test.diskFormat, test.data)

			require.Error(t, err)
			assert.Equal(t, test.message, err.Error())
		})
	}
}

// https://opendev.org/openstack/oslo.utils/src/tag/10.3.0/oslo_utils/imageutils/format_inspector.py#L1121-L1164
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L658-L661
func TestInspectDataSkipsInspectionWhenVMDKDescriptorIsNotASCII(t *testing.T) {
	data := vmdkDescriptor + strings.Repeat("#", 512) + "\xff"

	size, err := domain.InspectData("bare", "qcow2", data)

	require.NoError(t, err)
	assert.Zero(t, size)
}
