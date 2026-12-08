package pythontext

// IsPrint follows CPython 3.14's Unicode 16 str.isprintable for one character,
// independently of the Go toolchain's Unicode version. Only ASCII space is a
// printable separator; unassigned characters and surrogate code points are not.
func IsPrint(character rune) bool {
	low, high := 0, len(printableRanges16)
	for low < high {
		middle := low + (high-low)/2
		interval := printableRanges16[middle]
		switch {
		case character < interval[0]:
			high = middle
		case character > interval[1]:
			low = middle + 1
		default:
			return true
		}
	}
	return false
}
