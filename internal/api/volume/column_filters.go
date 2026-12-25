package volume

import (
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// selectColumnFilter records an administrator filter that names a database
// column, or a substring filter written as key~. It reports whether the
// parameter was consumed; an unknown column is not.
func (options *detailListOptions) selectColumnFilter(param queryParam, resource string, version Version) bool {
	column, like := strings.CutSuffix(param.key, "~")
	if like && (column == "name" || column == "description") {
		if !version.AtLeast(3, 31) {
			return column == "name"
		}
		column = "display_" + column
	}
	if !app.HasFilterColumn(resource, column) {
		return false
	}
	match := app.ColumnMatch{Column: column, Value: param.value, Like: like}
	if resource == "volume" && column != "display_name" {
		switch literal := evalFilterLiteral(param.value); literal.kind {
		case literalText:
			match.Value = literal.text
		case literalInteger:
			match.Value = strconv.Itoa(literal.integer)
		case literalSequence:
			if like {
				return true
			}
			match.Any = literal.texts()
		case literalNone:
			if like {
				return true
			}
			match.Null = true
		default:
			if like {
				return true
			}
			options.matchNothing = true
		}
	}
	options.columns = slices.DeleteFunc(options.columns, func(existing app.ColumnMatch) bool {
		return existing.Column == match.Column && existing.Like == match.Like
	})
	options.columns = append(options.columns, match)
	return true
}
