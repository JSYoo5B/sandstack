package image_test

import app "github.com/JSYoo5B/sandstack/internal/app/image"

func asMember(projectID string) app.Caller {
	return app.Caller{ProjectID: projectID, Roles: []string{"member", "reader"}}
}
