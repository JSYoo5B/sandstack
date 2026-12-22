package volume

import "time"

type GroupType struct {
	ID          string
	Name        string
	Description NullableText
	Public      bool
	Specs       map[string]NullableText
	CreatedAt   time.Time
}
