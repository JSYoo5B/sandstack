package compute

import (
	"fmt"
	"regexp"
	"time"
)

const (
	changesBeforeMicroversion = 66
	changesOrderFault         = "The value of changes-since must be less than or equal to changes-before."
)

var serverCheckpointPattern = regexp.MustCompile(
	`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`,
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/validation/validators.py#L56-L68
// https://github.com/micktwomey/pyiso8601/blob/c147acc8952bf279a38d5cab1f80be71735a10cf/iso8601/iso8601.py#L135-L149
func parseServerChangesSince(value string) (time.Time, string) {
	return parseServerCheckpoint("changes-since", value)
}

func parseServerCheckpoint(field, value string) (time.Time, string) {
	invalid := func() (time.Time, string) {
		return time.Time{}, fmt.Sprintf(
			"Invalid input for query parameters %s. Value: %s. '%s' is not a 'date-time'", field, value, value,
		)
	}
	if !serverCheckpointPattern.MatchString(value) {
		return invalid()
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || checkpoint.Year() < 1 {
		return invalid()
	}
	checkpoint = checkpoint.UTC().Truncate(time.Microsecond)
	if checkpoint.Year() < 1 || checkpoint.Year() > 9999 {
		return invalid()
	}
	return checkpoint, ""
}

func changesOutOfOrder(since, before *time.Time) bool {
	return since != nil && before != nil && before.Before(*since)
}
