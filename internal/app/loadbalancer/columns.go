package loadbalancer

import (
	"math"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	maximumURLPath       = 2048
	maximumExpectedCodes = 64
)

// The API leaves these limits to the columns of Octavia's database.
//
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py
func fitsText(name, value string, limit int) error {
	if utf8.RuneCountInString(value) > limit {
		return refuse(KindInternal, "Data too long for column '%s' at row 1", name)
	}
	return nil
}

func fitsInteger(name string, value *int) error {
	if value != nil && (*value > math.MaxInt32 || *value < math.MinInt32) {
		return refuse(KindInternal, "Out of range value for column '%s' at row 1", name)
	}
	return nil
}

func firstError(checks ...error) error {
	for _, err := range checks {
		if err != nil {
			return err
		}
	}
	return nil
}

func monitorFits(delay, timeout *int, urlPath, expectedCodes string) error {
	return firstError(
		fitsInteger("delay", delay), fitsInteger("timeout", timeout),
		fitsText("url_path", urlPath, maximumURLPath),
		fitsText("expected_codes", expectedCodes, maximumExpectedCodes),
	)
}

func listenerFits(connectionLimit, hstsMaxAge *int) error {
	return firstError(
		fitsInteger("connection_limit", connectionLimit), fitsInteger("hsts_max_age", hstsMaxAge),
	)
}

func persistenceFits(persistence *domain.SessionPersistence) error {
	if persistence == nil {
		return nil
	}
	return fitsInteger("persistence_timeout", persistence.Timeout)
}

func valueOf[T any](value *T) T {
	var zero T
	if value == nil {
		return zero
	}
	return *value
}
