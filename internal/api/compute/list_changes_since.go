package compute

import (
	"fmt"
	"time"

	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

const (
	changesBeforeMicroversion = 66
	changesOrderFault         = "The value of changes-since must be less than or equal to changes-before."
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L56-L68
func parseServerChangesSince(value string) (time.Time, string) {
	return parseServerCheckpoint("changes-since", value)
}

func parseServerCheckpoint(field, value string) (time.Time, string) {
	invalid := func() (time.Time, string) {
		return time.Time{}, fmt.Sprintf(
			"Invalid input for query parameters %s. Value: %s. %s is not a 'date-time'", field, value, pythonRepr(value),
		)
	}
	checkpoint, err := isotime.Parse(value)
	if err != nil {
		return invalid()
	}
	return checkpoint, ""
}

func changesOutOfOrder(since, before *time.Time) bool {
	return since != nil && before != nil && before.Before(*since)
}
