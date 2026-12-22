package network

type AddressGroup struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Addresses   []string
	StandardAttributes
}
