package image

import (
	"errors"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
)

var errImageCreatedAtDate = errors.New(`Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`)
var errImageUpdatedAtDate = errors.New(`Bad "updated_at" query filter format. Use ISO 8601 DateTime notation.`)
var errImageDateOperator = errors.New("Unable to filter on a unknown operator.")

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L541-L554
func parseImageDateFilter(field, value string) (*app.DateFilter, error) {
	operator, operand := "eq", value
	if prefix, remainder, found := strings.Cut(value, ":"); found && !isImageDate(value) {
		operator, operand = prefix, remainder
	}
	checkpoint, err := isotime.Parse(operand)
	switch {
	case errors.Is(err, isotime.ErrUTCOverflow):
		return nil, errImageServer
	case err != nil && field == "created_at":
		return nil, errImageCreatedAtDate
	case err != nil:
		return nil, errImageUpdatedAtDate
	}
	comparisons := map[string]app.DateComparison{
		"eq": app.DateEqual, "neq": app.DateNotEqual,
		"gt": app.DateGreaterThan, "gte": app.DateGreaterThanOrEqual,
		"lt": app.DateLessThan, "lte": app.DateLessThanOrEqual,
	}
	comparison, ok := comparisons[operator]
	if !ok {
		return nil, errImageDateOperator
	}
	return &app.DateFilter{Comparison: comparison, Value: checkpoint}, nil
}
