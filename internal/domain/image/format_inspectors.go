package image

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
)

const (
	vhdxMetadataTableSize = 32 * 2048
	vmdkDescriptorOffset  = 0x200
	vmdkDescriptorMaxSize = 1<<20 - 1
	vmdkSparseHeaderSize  = 64
	vmdkGrainDirAtEnd     = math.MaxUint64
	vmdkMarkerEndOfStream = 0
	vmdkMarkerFooter      = 3
	isoSystemAreaSize     = 32 * 1024
	luksHeaderSize        = 592
	mbrSignature          = 0xAA55
	mbrPartitionsStart    = 446
	fatMediaFixedDisk     = 0xF8
	gptProtectiveType     = 0xEE
	luksMagic             = "LUKS\xba\xbe"
	vmdkMagic             = "KDMV"
)

var (
	vhdxMetadataGUID    = msftGUID(0x8B7CA206, 0x4790, 0x4B9A, 0xB8, 0xFE, 0x57, 0x5F, 0x05, 0x0F, 0x88, 0x6E)
	vhdxVirtualSizeGUID = msftGUID(0x2FA54224, 0xCD1B, 0x4876, 0xB2, 0x11, 0x5D, 0xBE, 0xD8, 0x3B, 0xF4, 0xB8)
)

func msftGUID(first uint32, second, third uint16, rest ...byte) []byte {
	guid := binary.LittleEndian.AppendUint32(nil, first)
	guid = binary.LittleEndian.AppendUint16(guid, second)
	guid = binary.LittleEndian.AppendUint16(guid, third)
	return append(guid, rest...)
}

func nullCheck(*inspector) error {
	return nil
}

func matchHeader(complete bool, check func(data []byte) bool) func(*inspector) (bool, error) {
	return func(i *inspector) (bool, error) {
		header := i.region("header")
		if complete && !header.complete() {
			return false, nil
		}
		return check(header.data), nil
	}
}

func newQCOW2Inspector() *inspector {
	qcow2 := newInspector(DiskFormatQCOW2, region("header", 0, qcow2HeaderBytes))
	matches := matchHeader(true, func(data []byte) bool { return bytes.HasPrefix(data, []byte(qcow2Magic)) })
	qcow2.formatMatch = matches
	qcow2.virtualSize = func(i *inspector) (int64, error) {
		if match, _ := matches(i); !match {
			return 0, nil
		}
		return clampSize(binary.BigEndian.Uint64(i.region("header").data[24:32]), 1), nil
	}
	qcow2.checks = []safetyCheck{
		func(i *inspector) error {
			if binary.BigEndian.Uint64(i.region("header").data[8:16]) != 0 {
				return errSafetyViolation
			}
			return nil
		},
		func(i *inspector) error {
			if i.region("header").data[0x4F]&0x04 != 0 {
				return errSafetyViolation
			}
			return nil
		},
		func(i *inspector) error {
			header := i.region("header").data
			switch binary.BigEndian.Uint32(header[4:8]) {
			case 2:
				return nil
			case 3:
				features := header[0x48:0x50]
				if bytes.Count(features[:7], []byte{0}) != 7 || features[7]&^0x0F != 0 {
					return errSafetyViolation
				}
				return nil
			}
			return errSafetyViolation
		},
	}
	return qcow2
}

func newVHDInspector() *inspector {
	vhd := newInspector("vhd", region("header", 0, 512))
	vhd.formatMatch = matchHeader(false, func(data []byte) bool { return bytes.HasPrefix(data, []byte("conectix")) })
	vhd.virtualSize = func(i *inspector) (int64, error) {
		header := i.region("header")
		if !header.complete() || !bytes.HasPrefix(header.data, []byte("conectix")) {
			return 0, nil
		}
		return clampSize(binary.BigEndian.Uint64(header.data[40:48]), 1), nil
	}
	vhd.checks = []safetyCheck{nullCheck}
	return vhd
}

func newVHDXInspector() *inspector {
	vhdx := newInspector("vhdx", region("ident", 0, 32), region("header", 192*1024, 64*1024))
	vhdx.postProcess = func(i *inspector) error {
		switch {
		case i.region("header").complete() && i.region("metadata") == nil:
			metadata, err := vhdxMetadataRegion(i.region("header").data)
			if metadata != nil {
				i.regions = append(i.regions, metadata)
			}
			return err
		case i.region("metadata") != nil && i.region("vds") == nil:
			vds, err := vhdxVirtualSizeRegion(i.region("metadata"))
			if vds != nil {
				i.regions = append(i.regions, vds)
			}
			return err
		}
		return nil
	}
	vhdx.formatMatch = func(i *inspector) (bool, error) {
		return bytes.HasPrefix(i.region("ident").data, []byte("vhdxfile")), nil
	}
	vhdx.virtualSize = func(i *inspector) (int64, error) {
		vds := i.region("vds")
		if vds == nil || !vds.complete() {
			return 0, nil
		}
		if len(vds.data) != 8 {
			return 0, ErrImageInspection
		}
		return clampSize(binary.LittleEndian.Uint64(vds.data), 1), nil
	}
	vhdx.checks = []safetyCheck{nullCheck}
	return vhdx
}

func vhdxMetadataRegion(header []byte) (*captureRegion, error) {
	if binary.LittleEndian.Uint32(header[0:4]) != 0x69676572 {
		return nil, &formatError{"Region signature not found"}
	}
	count := binary.LittleEndian.Uint32(header[8:12])
	if count >= 2048 {
		return nil, &formatError{"Region count is too large"}
	}
	for index := range int(count) {
		entry := header[16+index*32 : 16+(index+1)*32]
		if bytes.Equal(entry[:16], vhdxMetadataGUID) {
			offset := min(binary.LittleEndian.Uint64(entry[16:24]), math.MaxInt32)
			return region("metadata", int(offset), vhdxMetadataTableSize), nil
		}
	}
	return nil, nil
}

func vhdxVirtualSizeRegion(metadata *captureRegion) (*captureRegion, error) {
	table := metadata.data
	if len(table) < 32 {
		return nil, nil
	}
	if string(table[:8]) != "metadata" {
		return nil, &formatError{"Invalid signature for metadata region"}
	}
	count := int(binary.LittleEndian.Uint16(table[10:12]))
	if len(table) < 32+count*32 {
		return nil, nil
	}
	if count >= 2048 {
		return nil, &formatError{"Metadata item count is too large"}
	}
	for index := range count {
		entry := table[32+index*32 : 32+(index+1)*32]
		if bytes.Equal(entry[:16], vhdxVirtualSizeGUID) {
			offset := int(binary.LittleEndian.Uint32(entry[16:20]))
			length := min(int(binary.LittleEndian.Uint32(entry[20:24])), vhdxMetadataTableSize)
			metadata.length = len(table)
			return region("vds", metadata.offset+offset, length), nil
		}
	}
	return nil, nil
}

type vmdkSparseHeader struct {
	magic           string
	version         uint32
	descriptorStart uint64
	descriptorSize  uint64
	grainDirectory  uint64
}

func parseVMDKSparseHeader(data []byte) vmdkSparseHeader {
	return vmdkSparseHeader{
		magic:           string(data[0:4]),
		version:         binary.LittleEndian.Uint32(data[4:8]),
		descriptorStart: binary.LittleEndian.Uint64(data[28:36]),
		descriptorSize:  binary.LittleEndian.Uint64(data[36:44]),
		grainDirectory:  binary.LittleEndian.Uint64(data[56:64]),
	}
}

func newVMDKInspector() *inspector {
	header := region("header", 0, 512)
	header.minLength = vmdkSparseHeaderSize
	descriptor := region("descriptor", 0, vmdkDescriptorMaxSize)
	descriptor.minLength = 4
	vmdk := newInspector("vmdk", header, descriptor)
	vmdk.postProcess = vmdkPostProcess
	vmdk.regionComplete = func(i *inspector, name string) error {
		if name == "descriptor" {
			vmdkParseDescriptor(i)
		}
		return nil
	}
	vmdk.formatMatch = func(i *inspector) (bool, error) {
		if header := i.region("header"); header != nil {
			return bytes.HasPrefix(header.data, []byte(vmdkMagic)), nil
		}
		createType, ok := i.state["createType"].(string)
		if !ok {
			return false, errMissingProperty
		}
		return createType != "formatnotfound", nil
	}
	vmdk.virtualSize = func(i *inspector) (int64, error) {
		if text, _ := i.state["descriptor"].(string); text == "" {
			return 0, nil
		}
		if !vmdkSupportedType(i.state["createType"]) {
			return 0, nil
		}
		header := i.region("header")
		if header == nil {
			return 0, ErrImageInspection
		}
		return clampSize(binary.LittleEndian.Uint64(header.data[12:20]), 512), nil
	}
	vmdk.checks = []safetyCheck{vmdkCheckDescriptor}
	return vmdk
}

func vmdkPostProcess(i *inspector) error {
	header := i.region("header")
	if header == nil || !header.complete() {
		return nil
	}
	sparse := parseVMDKSparseHeader(header.data)
	if sparse.magic != vmdkMagic {
		if isASCIIText(header.data) {
			i.deleteRegion("header")
			return nil
		}
		return &formatError{"Signature KDMV not found"}
	}
	if sparse.version < 1 || sparse.version > 3 {
		return &formatError{"Unsupported format version"}
	}
	if sparse.grainDirectory == vmdkGrainDirAtEnd && i.region("footer") == nil {
		i.regions = append(i.regions, endRegion("footer", 1536))
		i.checks = append(i.checks, vmdkCheckFooter)
	}
	if sparse.descriptorStart != vmdkDescriptorOffset/512 {
		return &formatError{"Wrong descriptor location"}
	}
	if i.region("descriptor").offset == 0 {
		size := vmdkDescriptorMaxSize
		if sparse.descriptorSize <= vmdkDescriptorMaxSize/512 {
			size = int(sparse.descriptorSize) * 512
		}
		i.deleteRegion("descriptor")
		i.regions = append(i.regions, region("descriptor", vmdkDescriptorOffset, size))
	}
	return nil
}

func isASCIIText(data []byte) bool {
	for _, value := range data {
		if value >= 0x80 || !(value >= 0x20 && value < 0x7F || isPythonASCIISpace(value)) {
			return false
		}
	}
	return true
}

func isPythonASCIISpace(value byte) bool {
	return value == ' ' || (value >= '\t' && value <= '\r') || (value >= 0x1C && value <= 0x1F)
}

func vmdkParseDescriptor(i *inspector) {
	data := i.region("descriptor").data
	if index := bytes.IndexByte(data, 0); index >= 0 {
		data = data[:index]
	}
	for _, value := range data {
		if value >= 0x80 {
			return
		}
	}
	text := strings.ToLower(string(data))
	createType := "formatnotfound"
	const marker = `createtype="`
	if start := strings.Index(text, marker); start >= 0 {
		start += len(marker)
		end := strings.Index(text[start:], `"`)
		if end < 0 {
			if start < len(text) {
				createType = text[start : len(text)-1]
			} else {
				createType = ""
			}
		} else if end < 64 {
			createType = text[start : start+end]
		}
	}
	i.state["descriptor"] = text
	i.state["createType"] = createType
}

func vmdkSupportedType(createType any) bool {
	return createType == "monolithicsparse" || createType == "streamoptimized"
}

func vmdkCheckDescriptor(i *inspector) error {
	text, _ := i.state["descriptor"].(string)
	if text == "" || !vmdkSupportedType(i.state["createType"]) {
		return errSafetyViolation
	}
	extents := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimFunc(line, func(r rune) bool { return r < 0x80 && isPythonASCIISpace(byte(r)) })
		key, _, hasValue := strings.Cut(line, "=")
		first, _, _ := strings.Cut(line, " ")
		switch {
		case line == "" || strings.HasPrefix(line, "#"), strings.HasPrefix(line, "ddb"):
		case hasValue && !strings.Contains(key, " "):
		case first == "rw" || first == "rdonly" || first == "noaccess":
			if strings.Contains(line, "/") {
				return errSafetyViolation
			}
			extents++
		default:
			return errSafetyViolation
		}
	}
	if extents == 0 {
		return errSafetyViolation
	}
	return nil
}

func vmdkCheckFooter(i *inspector) error {
	header := parseVMDKSparseHeader(i.region("header").data)
	footerData := i.region("footer").data
	footer := parseVMDKSparseHeader(footerData[512 : 512+vmdkSparseHeaderSize])
	switch {
	case header.magic != footer.magic, header.version != footer.version,
		header.descriptorStart != footer.descriptorStart, header.descriptorSize != footer.descriptorSize,
		footer.grainDirectory == vmdkGrainDirAtEnd:
		return errSafetyViolation
	}
	marker := func(data []byte, markerType uint32, zeroValue bool) bool {
		return (!zeroValue || binary.LittleEndian.Uint64(data[0:8]) == 0) &&
			binary.LittleEndian.Uint32(data[8:12]) == 0 &&
			binary.LittleEndian.Uint32(data[12:16]) == markerType &&
			bytes.Count(data[16:512], []byte{0}) == 496
	}
	if !marker(footerData[:512], vmdkMarkerFooter, false) ||
		!marker(footerData[len(footerData)-512:], vmdkMarkerEndOfStream, true) {
		return errSafetyViolation
	}
	return nil
}

func newVDIInspector() *inspector {
	vdi := newInspector("vdi", region("header", 0, 512))
	matches := matchHeader(true, func(data []byte) bool {
		return binary.LittleEndian.Uint32(data[0x40:0x44]) == 0xBEDA107F
	})
	vdi.formatMatch = matches
	vdi.virtualSize = func(i *inspector) (int64, error) {
		if match, _ := matches(i); !match {
			return 0, nil
		}
		return clampSize(binary.LittleEndian.Uint64(i.region("header").data[0x170:0x178]), 1), nil
	}
	vdi.checks = []safetyCheck{nullCheck}
	return vdi
}

func newQEDInspector() *inspector {
	qed := newInspector("qed", region("header", 0, 512))
	qed.formatMatch = matchHeader(true, func(data []byte) bool { return bytes.HasPrefix(data, []byte("QED\x00")) })
	qed.checks = []safetyCheck{func(*inspector) error { return errSafetyViolation }}
	return qed
}

func newISOInspector() *inspector {
	iso := newInspector("iso", region("system_area", 0, isoSystemAreaSize), region("header", isoSystemAreaSize, 2*1024))
	iso.formatMatch = func(i *inspector) (bool, error) {
		if !i.complete() {
			return false, nil
		}
		signature := string(i.region("header").data[1:6])
		return signature == "CD001" || signature == "NSR02" || signature == "NSR03", nil
	}
	iso.virtualSize = func(i *inspector) (int64, error) {
		if match, _ := i.formatMatch(i); !match {
			return 0, nil
		}
		header := i.region("header").data
		if header[0] != 1 {
			return 0, nil
		}
		blockSize := uint64(binary.LittleEndian.Uint16(header[128:130]))
		return clampSize(uint64(binary.LittleEndian.Uint32(header[80:84])), blockSize), nil
	}
	iso.checks = []safetyCheck{nullCheck}
	return iso
}

func newGPTInspector() *inspector {
	gpt := newInspector("gpt", region("mbr", 0, 512))
	gpt.formatMatch = func(i *inspector) (bool, error) {
		mbr := i.region("mbr")
		if !mbr.complete() {
			return false, nil
		}
		fat := mbr.data[0x10] == 2 && mbr.data[0x15] == fatMediaFixedDisk
		return binary.LittleEndian.Uint16(mbr.data[510:512]) == mbrSignature && !fat, nil
	}
	gpt.checks = []safetyCheck{gptCheckPartitions}
	return gpt
}

func gptCheckPartitions(i *inspector) error {
	data := i.region("mbr").data
	var valid []int
	foundGPT := false
	for index := range 4 {
		entry := data[mbrPartitionsStart+16*index : mbrPartitionsStart+16*(index+1)]
		if entry[0] != 0x00 && entry[0] != 0x80 {
			return errSafetyViolation
		}
		if entry[4] != 0 {
			valid = append(valid, index)
		}
		if entry[4] == gptProtectiveType {
			foundGPT = true
			if entry[1] != 0x00 || entry[2] != 0x02 || entry[3] != 0x00 ||
				binary.LittleEndian.Uint32(entry[8:12]) != 1 {
				return errSafetyViolation
			}
		}
	}
	if (foundGPT && (len(valid) != 1 || valid[0] != 0)) || len(valid) == 0 {
		return errSafetyViolation
	}
	return nil
}

func newLUKSInspector() *inspector {
	luks := newInspector("luks", region("header", 0, luksHeaderSize))
	luks.formatMatch = matchHeader(false, func(data []byte) bool { return bytes.HasPrefix(data, []byte(luksMagic)) })
	luks.checks = []safetyCheck{
		func(i *inspector) error {
			if binary.BigEndian.Uint16(i.region("header").data[6:8]) != 1 {
				return errSafetyViolation
			}
			return nil
		},
	}
	return luks
}

func clampSize(value, multiplier uint64) int64 {
	if multiplier != 0 && value > math.MaxInt64/multiplier {
		return 0
	}
	return int64(value * multiplier)
}
