package volume

import (
	"slices"
)

// VolumeSummary aggregates the volumes a project owns.
type VolumeSummary struct {
	Count    int
	Size     int
	Metadata map[string][]string
}

// Summarize returns the project's volume count, total GiB, and sorted
// distinct metadata values per key.
func (s *Service) Summarize(projectID string) VolumeSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	summary := VolumeSummary{Metadata: map[string][]string{}}
	for _, volume := range s.volumes {
		if volume.ProjectID != projectID {
			continue
		}
		summary.Count++
		summary.Size += volume.Size
		for key, value := range volume.Metadata {
			if !slices.Contains(summary.Metadata[key], value) {
				summary.Metadata[key] = append(summary.Metadata[key], value)
			}
		}
	}
	for _, values := range summary.Metadata {
		slices.Sort(values)
	}
	return summary
}
