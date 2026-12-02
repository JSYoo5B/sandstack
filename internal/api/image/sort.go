package image

import "github.com/JSYoo5B/sandstack/internal/platform/pythontext"

func trimImageSortValue(value string) string {
	return pythontext.TrimSpace(value)
}
