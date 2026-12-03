package volume

// Cinder 3.0 uses Python truthiness except for these exact false strings.
func parseBootableListFilter(value string) bool {
	switch value {
	case "", "False", "false", "FALSE":
		return false
	default:
		return true
	}
}
