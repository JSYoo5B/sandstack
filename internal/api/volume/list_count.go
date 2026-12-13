package volume

import (
	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

func (h handler) countVolumes(projectID string, options detailListOptions, allProjects bool) (*int, error) {
	if !options.withCount {
		return nil, nil
	}
	filter := options.filter
	if !allProjects {
		filter.ProjectID = nil
	}
	page, err := h.service.ListPage(projectID, app.PageOptions{Filter: filter, AllProjects: allProjects, Limit: -1})
	if err != nil {
		return nil, err
	}
	count := len(page.Volumes)
	return &count, nil
}

func (h handler) countSnapshots(projectID string, options detailListOptions, allProjects bool) (*int, error) {
	if !options.withCount {
		return nil, nil
	}
	filter := options.snapshotFilter
	if !allProjects {
		filter.ProjectID = nil
	}
	page, err := h.service.ListSnapshotsPage(projectID, app.SnapshotPageOptions{
		Filter: filter, AllProjects: allProjects, Limit: -1,
	})
	if err != nil {
		return nil, err
	}
	count := len(page.Snapshots)
	return &count, nil
}

func (h handler) countBackups(projectID string, options detailListOptions, allProjects bool) (*int, error) {
	if !options.withCount {
		return nil, nil
	}
	filter := options.backupFilter
	if !allProjects {
		filter.ProjectID = nil
	}
	page, err := h.service.ListBackupsPage(projectID, app.BackupPageOptions{
		Filter: filter, AllProjects: allProjects, Limit: -1,
	})
	if err != nil {
		return nil, err
	}
	count := len(page.Backups)
	return &count, nil
}

func countedNextMarker[T any](
	options detailListOptions, pageMarker string, count *int, items []T, id func(T) string,
) string {
	if count == nil {
		return pageMarker
	}
	if len(items) == 0 || options.limit > *count {
		return ""
	}
	return id(items[len(items)-1])
}
