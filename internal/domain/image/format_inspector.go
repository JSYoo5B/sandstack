package image

import (
	"errors"
	"slices"
	"strings"
)

const (
	formatRaw        = "raw"
	inspectChunkSize = 64 * 1024
)

var (
	// ErrImageSafetyCheck reports data that matched its format but failed a format safety check.
	ErrImageSafetyCheck = errors.New("Image failed safety checks")
	// ErrIncompleteImage reports data that matched a format without the structures its safety checks read.
	ErrIncompleteImage = errors.New("Incomplete file cannot be safety checked")
	// ErrImageInspection reports data whose matched format inspector failed while reading it.
	ErrImageInspection = errors.New("Image format inspection failed")

	inspectedFormats = []func() *inspector{
		newQCOW2Inspector,
		newVHDInspector,
		newVHDXInspector,
		newVMDKInspector,
		newVDIInspector,
		newQEDInspector,
		newISOInspector,
		newGPTInspector,
		newLUKSInspector,
	}
	inspectedFormatNames = []string{formatRaw, "qcow2", "vhd", "vhdx", "vmdk", "vdi", "qed", "iso", "gpt", "luks"}

	errSafetyViolation = errors.New("safety violation")
	errMissingProperty = errors.New("inspector property is unset")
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

type formatError struct {
	message string
}

func (e *formatError) Error() string {
	return e.message
}

// InspectData applies Glance's upload format inspection and returns the virtual size it records.
func InspectData(containerFormat, diskFormat, data string) (int64, error) {
	if containerFormat != ContainerFormatBare {
		return 0, nil
	}
	inspectors := streamInspectors([]byte(data))
	detected, err := detectFormat(inspectors, len(data))
	if errors.Is(err, errMissingProperty) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var virtualSize int64
	switch {
	case detected.name == diskFormat:
		size, err := detected.virtualSize(detected)
		if err != nil {
			return 0, ErrImageInspection
		}
		virtualSize = size
	case detected.name == formatRaw && !slices.Contains(inspectedFormatNames, diskFormat):
	case diskFormat == DiskFormatRaw:
		virtualSize = int64(detected.total)
	default:
		return 0, &FormatMismatchError{DiskFormat: diskFormat, Detected: detected.name}
	}
	if err := detected.safetyCheck(); err != nil {
		return 0, err
	}
	return virtualSize, nil
}

func streamInspectors(data []byte) []*inspector {
	inspectors := make([]*inspector, 0, len(inspectedFormats))
	for _, create := range inspectedFormats {
		inspectors = append(inspectors, create())
	}
	feed := func(chunk []byte) {
		for _, inspector := range inspectors {
			if !inspector.errored && inspector.eatChunk(chunk) != nil {
				inspector.errored = true
			}
		}
	}
	for start := 0; start < len(data); start += inspectChunkSize {
		feed(data[start:min(start+inspectChunkSize, len(data))])
	}
	feed(nil)
	for _, inspector := range inspectors {
		inspector.finish()
	}
	return inspectors
}

func detectFormat(inspectors []*inspector, size int) (*inspector, error) {
	var matches []*inspector
	for _, inspector := range inspectors {
		match, err := inspector.formatMatch(inspector)
		if err != nil {
			return nil, err
		}
		if match {
			matches = append(matches, inspector)
		}
	}
	switch {
	case len(matches) == 0:
		return newRawInspector(size), nil
	case len(matches) == 2 && matches[0].name == "iso" && matches[1].name == "gpt":
		return matches[0], nil
	case len(matches) > 1:
		names := make([]string, 0, len(matches))
		for _, match := range matches {
			names = append(names, match.name)
		}
		return nil, &MultipleFormatsError{Formats: names}
	}
	return matches[0], nil
}

type safetyCheck func(*inspector) error

type inspector struct {
	name     string
	regions  []*captureRegion
	total    int
	errored  bool
	finished bool
	checks   []safetyCheck
	state    map[string]any

	postProcess    func(*inspector) error
	regionComplete func(*inspector, string) error
	formatMatch    func(*inspector) (bool, error)
	virtualSize    func(*inspector) (int64, error)
}

type captureRegion struct {
	name      string
	offset    int
	length    int
	minLength int
	atEnd     bool
	ended     bool
	data      []byte
}

func newInspector(name string, regions ...*captureRegion) *inspector {
	return &inspector{
		name:           name,
		regions:        regions,
		state:          map[string]any{},
		postProcess:    func(*inspector) error { return nil },
		regionComplete: func(*inspector, string) error { return nil },
		virtualSize:    func(i *inspector) (int64, error) { return int64(i.total), nil },
	}
}

func region(name string, offset, length int) *captureRegion {
	return &captureRegion{name: name, offset: offset, length: length, minLength: -1}
}

func endRegion(name string, length int) *captureRegion {
	return &captureRegion{name: name, length: length, minLength: -1, atEnd: true}
}

func (r *captureRegion) complete() bool {
	if r.minLength >= 0 {
		return r.minLength <= len(r.data)
	}
	return r.length == len(r.data) && (!r.atEnd || r.ended)
}

func (r *captureRegion) capture(chunk []byte, position int) {
	if r.atEnd {
		r.data = append(r.data, chunk...)
		if len(r.data) > r.length {
			r.data = r.data[len(r.data)-r.length:]
		}
		r.offset = position - len(r.data)
		return
	}
	start := position - len(chunk)
	if (start <= r.offset && r.offset <= position) || (r.offset <= start && start <= r.offset+r.length) {
		r.data = append(r.data, chunk[max(r.offset-start, 0):]...)
		if len(r.data) > r.length {
			r.data = r.data[:r.length]
		}
	}
}

func (i *inspector) region(name string) *captureRegion {
	for _, region := range i.regions {
		if region.name == name {
			return region
		}
	}
	return nil
}

func (i *inspector) deleteRegion(name string) {
	i.regions = slices.DeleteFunc(i.regions, func(region *captureRegion) bool { return region.name == name })
}

func (i *inspector) complete() bool {
	for _, region := range i.regions {
		if !region.complete() {
			return false
		}
	}
	return true
}

func (i *inspector) capture(chunk []byte, only []*captureRegion) {
	for _, region := range i.regions {
		if only != nil && !slices.Contains(only, region) {
			continue
		}
		if region.atEnd || !region.complete() {
			region.capture(chunk, i.total)
		}
	}
}

func (i *inspector) eatChunk(chunk []byte) error {
	before := slices.Clone(i.regions)
	var completeBefore []*captureRegion
	for _, region := range i.regions {
		if region.complete() {
			completeBefore = append(completeBefore, region)
		}
	}
	i.total += len(chunk)
	i.capture(chunk, nil)
	if err := i.postProcess(i); err != nil {
		return err
	}
	var added []*captureRegion
	for _, region := range i.regions {
		if !slices.Contains(before, region) {
			added = append(added, region)
		}
	}
	if added != nil {
		i.capture(chunk, added)
	}
	for _, region := range slices.Clone(i.regions) {
		if region.complete() && !slices.Contains(completeBefore, region) {
			if err := i.regionComplete(i, region.name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (i *inspector) finish() {
	i.finished = true
	for _, region := range i.regions {
		if region.atEnd {
			region.ended = true
		}
	}
}

func (i *inspector) safetyCheck() error {
	if !i.complete() {
		return ErrIncompleteImage
	}
	for _, check := range i.checks {
		if check(i) != nil {
			return ErrImageSafetyCheck
		}
	}
	return nil
}

func newRawInspector(size int) *inspector {
	raw := newInspector(formatRaw)
	raw.total = size
	raw.formatMatch = func(*inspector) (bool, error) { return true, nil }
	return raw
}
