package network

import "slices"

type PageOptions struct {
	Marker  string
	Limit   int
	Reverse bool
	Sort    []SortKey
}

type Page[T any] struct {
	Items []T
	PageLinks
}

type PageLinks struct {
	Next           bool
	Previous       bool
	NextMarker     string
	PreviousMarker string
}

// paginate orders a snapshot and finds the requested window without changing presentation order.
func paginate[T any](
	items []T,
	options PageOptions,
	marker *T,
	fields sortFields[T],
	id func(T) string,
) Page[T] {
	compare := fields.compare(options.Sort, id)
	slices.SortFunc(items, compare)
	if options.Limit <= 0 {
		if options.Reverse {
			slices.Reverse(items)
		}
		return Page[T]{Items: items}
	}
	start, end := 0, len(items)
	if marker != nil {
		index, found := slices.BinarySearchFunc(items, *marker, compare)
		if options.Reverse {
			end = index
		} else {
			start = index
			if found {
				start++
			}
		}
	}
	if options.Reverse {
		start = max(0, end-options.Limit)
	} else {
		end = start + min(options.Limit, end-start)
	}
	page := Page[T]{Items: items[start:end]}
	full := len(page.Items) >= options.Limit
	page.Next = full || options.Reverse
	page.Previous = full || !options.Reverse
	if start < end {
		page.NextMarker = id(items[end-1])
		page.PreviousMarker = id(items[start])
	}
	return page
}
