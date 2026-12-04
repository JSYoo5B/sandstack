package image

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
)

const formatRaw = "raw"

var (
	// ErrImageSafetyCheck reports data that matched its format but failed a format safety check.
	ErrImageSafetyCheck = errors.New("Image failed safety checks")

	inspectedFormats = []formatInspector{
		{name: DiskFormatQCOW2, match: qcow2Match, check: qcow2Safety},
		{name: "vhd", match: prefixMatch(0, "conectix")},
		{name: "vhdx", match: prefixMatch(0, "vhdxfile")},
		{name: "vmdk", match: prefixMatch(0, "KDMV")},
		{name: "vdi", match: vdiMatch},
		{name: "qed", match: qedMatch, check: func(string) bool { return false }},
		{name: "iso", match: isoMatch},
		{name: "gpt", match: gptMatch, check: gptSafety},
		{name: "luks", match: prefixMatch(0, "LUKS\xba\xbe")},
	}
)

// FormatMismatchError reports data whose detected format differs from the image disk format.
type FormatMismatchError struct {
	DiskFormat string
	Detected   string
}

func (e *FormatMismatchError) Error() string {
	return "Image disk_format " + e.DiskFormat + " does not match stream data " + e.Detected
}

// MultipleFormatsError reports data that matches more than one inspected format.
type MultipleFormatsError struct {
	Formats []string
}

func (e *MultipleFormatsError) Error() string {
	return "Multiple formats detected: " + strings.Join(e.Formats, ",")
}

type formatInspector struct {
	name  string
	match func(string) bool
	check func(string) bool
}

// InspectData applies Glance's upload format inspection and returns the virtual size it records.
func InspectData(containerFormat, diskFormat, data string) (int64, error) {
	if containerFormat != ContainerFormatBare {
		return 0, nil
	}
	detected, err := detectFormat(data)
	if err != nil {
		return 0, err
	}
	var virtualSize int64
	switch {
	case detected.name == diskFormat:
		virtualSize = formatVirtualSize(detected.name, data)
	case detected.name == formatRaw && !isInspectedFormat(diskFormat):
	case diskFormat == DiskFormatRaw:
		virtualSize = int64(len(data))
	default:
		return 0, &FormatMismatchError{DiskFormat: diskFormat, Detected: detected.name}
	}
	if detected.check != nil && !detected.check(data) {
		return 0, ErrImageSafetyCheck
	}
	return virtualSize, nil
}

func detectFormat(data string) (formatInspector, error) {
	var matches []formatInspector
	for _, inspector := range inspectedFormats {
		if inspector.match(data) {
			matches = append(matches, inspector)
		}
	}
	switch {
	case len(matches) == 0:
		return formatInspector{name: formatRaw}, nil
	case len(matches) == 2 && matches[0].name == "iso" && matches[1].name == "gpt":
		return matches[0], nil
	case len(matches) > 1:
		names := make([]string, 0, len(matches))
		for _, match := range matches {
			names = append(names, match.name)
		}
		return formatInspector{}, &MultipleFormatsError{Formats: names}
	}
	return matches[0], nil
}

func isInspectedFormat(format string) bool {
	if format == formatRaw {
		return true
	}
	for _, inspector := range inspectedFormats {
		if inspector.name == format {
			return true
		}
	}
	return false
}

func formatVirtualSize(format, data string) int64 {
	switch format {
	case formatRaw:
		return int64(len(data))
	case DiskFormatQCOW2:
		size := binary.BigEndian.Uint64([]byte(data[24:32]))
		if size <= math.MaxInt64 {
			return int64(size)
		}
	}
	return 0
}

func prefixMatch(offset int, magic string) func(string) bool {
	return func(data string) bool {
		return len(data) >= offset && strings.HasPrefix(data[offset:], magic)
	}
}

func qcow2Match(data string) bool {
	return len(data) >= qcow2HeaderBytes && strings.HasPrefix(data, qcow2Magic)
}

func qcow2Safety(data string) bool {
	if binary.BigEndian.Uint64([]byte(data[8:16])) != 0 {
		return false
	}
	features := []byte(data[0x48:0x50])
	if features[7]&0x04 != 0 {
		return false
	}
	switch binary.BigEndian.Uint32([]byte(data[4:8])) {
	case 2:
		return true
	case 3:
		for _, value := range features[:7] {
			if value != 0 {
				return false
			}
		}
		return features[7]&^0x0F == 0
	}
	return false
}

func qedMatch(data string) bool {
	return len(data) >= 512 && strings.HasPrefix(data, "QED\x00")
}

func vdiMatch(data string) bool {
	return len(data) >= 512 && binary.LittleEndian.Uint32([]byte(data[0x40:0x44])) == 0xBEDA107F
}

func isoMatch(data string) bool {
	const header = 32 * 1024
	if len(data) < header+2*1024 {
		return false
	}
	signature := data[header+1 : header+6]
	return signature == "CD001" || signature == "NSR02" || signature == "NSR03"
}

func gptMatch(data string) bool {
	if len(data) < 512 {
		return false
	}
	fat := data[0x10] == 2 && data[0x15] == 0xF8
	return binary.LittleEndian.Uint16([]byte(data[510:512])) == 0xAA55 && !fat
}

func gptSafety(data string) bool {
	var valid []int
	foundGPT := false
	for index := range 4 {
		entry := data[446+16*index : 446+16*(index+1)]
		if entry[0] != 0x00 && entry[0] != 0x80 {
			return false
		}
		osType := entry[4]
		if osType != 0 {
			valid = append(valid, index)
		}
		if osType == 0xEE {
			foundGPT = true
			if entry[1] != 0x00 || entry[2] != 0x02 || entry[3] != 0x00 ||
				binary.LittleEndian.Uint32([]byte(entry[8:12])) != 1 {
				return false
			}
		}
	}
	if foundGPT && (len(valid) != 1 || valid[0] != 0) {
		return false
	}
	return len(valid) > 0
}
