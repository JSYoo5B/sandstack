package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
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
	return s.summarize(func(volume domain.Volume) bool { return volume.ProjectID == projectID })
}

// SummarizeAll summarizes the volumes of every project.
func (s *Service) SummarizeAll() VolumeSummary {
	return s.summarize(func(domain.Volume) bool { return true })
}

func (s *Service) summarize(include func(domain.Volume) bool) VolumeSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	summary := VolumeSummary{Metadata: map[string][]string{}}
	for _, volume := range s.volumes {
		if !include(volume) {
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
