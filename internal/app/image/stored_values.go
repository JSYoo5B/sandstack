package image

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// StoredValueError refuses a value the Glance database layer does not store.
type StoredValueError struct{ message string }

func (e *StoredValueError) Error() string { return e.message }

// maximumPropertyValue is the size of a MySQL TEXT column in bytes.
const maximumPropertyValue = 65535

var errPropertyTooLong = errors.New("image property does not fit its database column")

// checkStoredImage checks the attributes that differ from the stored image.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L705-L743
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L108-L122
func checkStoredImage(current, image domain.Image) error {
	if image.Name != current.Name && hasFourByteRune(image.Name) {
		return fourByteValueError("name")
	}
	if image.ProjectID != current.ProjectID && hasFourByteRune(image.ProjectID) {
		return fourByteValueError("owner")
	}
	for _, name := range slices.Sorted(maps.Keys(image.Properties)) {
		value := image.Properties[name]
		if stored, found := current.Properties[name]; found && stored == value {
			continue
		}
		if hasFourByteRune(name) {
			return &StoredValueError{"Property names can't contain 4 byte unicode."}
		}
		if hasFourByteRune(value) {
			return fourByteValueError(name)
		}
		if len(value) > maximumPropertyValue {
			return errPropertyTooLong
		}
	}
	for _, minimum := range []struct {
		name  string
		value int
	}{{"min_disk", image.MinDiskGiB}, {"min_ram", image.MinRAMMiB}} {
		if minimum.value > math.MaxInt32 {
			return &StoredValueError{fmt.Sprintf(
				"'%s' value out of range, must not exceed %d.", minimum.name, math.MaxInt32,
			)}
		}
	}
	return nil
}

func checkStoredTags(tags []string) error {
	if slices.ContainsFunc(tags, hasFourByteRune) {
		return &StoredValueError{"Param values can't contain 4 byte unicode."}
	}
	return nil
}

func hasFourByteRune(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return r > 0xffff })
}

func fourByteValueError(name string) error {
	return &StoredValueError{pythonTitle(name) + " can't contain 4 byte unicode characters."}
}

// pythonTitle uppercases each letter that follows a non-letter, as str.title does.
func pythonTitle(text string) string {
	inWord := false
	return strings.Map(func(r rune) rune {
		starts := !inWord
		inWord = unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r)
		if starts {
			return unicode.ToTitle(r)
		}
		return unicode.ToLower(r)
	}, text)
}
