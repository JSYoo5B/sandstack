package network

import domain "github.com/JSYoo5B/sandstack/internal/domain/network"

const standardTimeLayout = "2006-01-02T15:04:05Z"

type standardAttributesBody struct {
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	RevisionNumber int    `json:"revision_number"`
}

func describeStandardAttributes(attributes domain.StandardAttributes) standardAttributesBody {
	return standardAttributesBody{
		CreatedAt:      attributes.CreatedAt.UTC().Format(standardTimeLayout),
		UpdatedAt:      attributes.UpdatedAt.UTC().Format(standardTimeLayout),
		RevisionNumber: attributes.RevisionNumber,
	}
}
