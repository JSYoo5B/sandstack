package volume

type GroupType struct {
	ID          string
	Name        string
	Description string
	Public      bool
	Specs       map[string]string
}
