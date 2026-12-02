package volume

// Cinder 3.0 uses Python truthiness except for these exact false strings.
// Strict boolean list filtering starts at microversion 3.2.
func parseBootableListFilter(value string) bool {
	switch value {
	case "", "False", "false", "FALSE":
		return false
	default:
		return true
	}
}
