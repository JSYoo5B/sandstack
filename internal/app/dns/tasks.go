package dns

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

const maxTaskError = 130

// TaskSortKeys are the sort keys of the import and the export list.
var TaskSortKeys = []string{"created_at", "id", "updated_at"}

// CreateImport accepts a zone file and reads it after the response. Only a
// JSON request can carry zone attributes.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L2863-L2966
func (s *Service) CreateImport(caller Caller, text string, attributes any, hasAttributes bool) (domain.Task, error) {
	var zoneAttributes map[string]string
	if hasAttributes {
		parsed, err := readAttributes(attributes)
		if err != nil {
			return domain.Task{}, unreadable(err)
		}
		zoneAttributes = parsed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "create_zone_import", ownedBy(caller.projectID())); err != nil {
		return domain.Task{}, err
	}
	if err := requireProject(caller); err != nil {
		return domain.Task{}, err
	}
	task := s.newTask(caller)
	s.imports[task.ID] = task
	return s.start(task, func() { s.runImport(caller, task, text, zoneAttributes) }), nil
}

func (s *Service) newTask(caller Caller) *domain.Task {
	return &domain.Task{
		ID: s.newID(), ProjectID: caller.projectID(), Status: domain.StatusPending,
		Version: 1, CreatedAt: s.timestamp(),
	}
}

// start runs a task right after the response that reports it as pending,
// unless changes are held.
func (s *Service) start(task *domain.Task, job func()) domain.Task {
	created := *task
	s.jobs[task.ID] = job
	if !s.holdChanges {
		s.finish(task.ID)
	}
	return created
}

func (s *Service) finish(taskID string) {
	job := s.jobs[taskID]
	delete(s.jobs, taskID)
	job()
}

// settleTask writes the outcome of a task.
func (s *Service) settleTask(task *domain.Task, status domain.Status, message *string) {
	now := s.timestamp()
	task.Status, task.Message, task.UpdatedAt = status, message, &now
	task.Version++
}

func (s *Service) runImport(caller Caller, task *domain.Task, text string, attributes map[string]string) {
	zone, sets, err := readZoneFile(text)
	if err == nil {
		zone.Attributes = attributes
		var created domain.Zone
		if created, err = s.addZone(caller, zone, sets); err == nil {
			message := created.Name + " imported"
			task.ZoneID = &created.ID
			s.settleTask(task, domain.StatusComplete, &message)
			return
		}
	}
	message := importFailure(err)
	s.settleTask(task, domain.StatusError, &message)
}

func importFailure(err error) string {
	var refusal *Error
	switch {
	case errors.Is(err, errUnknownOrigin):
		return "The $ORIGIN statement is required and must be the first statement in the zonefile."
	case errors.Is(err, errMalformed):
		return "Malformed zonefile."
	case errors.Is(err, errMissingSOA):
		return "An SOA record is required."
	case errors.As(err, &refusal) && refusal.Kind == KindDuplicateZone:
		return "Duplicate zone."
	case errors.As(err, &refusal) && refusal.Kind == KindOverQuota:
		return "Quota exceeded during zone import."
	default:
		reason := []rune(err.Error())
		return "An undefined error occurred. " + string(reason[:min(len(reason), maxTaskError)])
	}
}

// CompleteImport reads the zone file of a held import. The file decides
// whether the import succeeds.
func (s *Service) CompleteImport(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.imports[canonicalID(id)]; !ok {
		return ErrImportNotFound
	}
	return s.finishHeld(canonicalID(id))
}

// CompleteExport finishes a held export.
func (s *Service) CompleteExport(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.exports[canonicalID(id)]; !ok {
		return ErrExportNotFound
	}
	return s.finishHeld(canonicalID(id))
}

func (s *Service) finishHeld(taskID string) error {
	if _, pending := s.jobs[taskID]; !pending {
		return ErrTaskFinished
	}
	s.finish(taskID)
	return nil
}

func (s *Service) ListImports(caller Caller, query ListQuery) (Page[domain.Task], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listTasks(caller, "find_zone_imports", s.imports, query)
}

func (s *Service) GetImport(caller Caller, id string) (domain.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.findTask(caller, "get_zone_import", s.imports, id, ErrImportNotFound)
	if err != nil {
		return domain.Task{}, err
	}
	return *task, nil
}

// DeleteImport does not stop an import that is under way. Its thread still
// creates the zone, and only fails to record the outcome.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L2898-L2966
func (s *Service) DeleteImport(caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, pending := s.jobs[canonicalID(id)]
	if err := s.deleteTask(caller, "delete_zone_import", s.imports, id, ErrImportNotFound); err != nil {
		return err
	}
	if pending {
		job()
	}
	return nil
}

// CreateExport prepares a zone file. The size is limited by the quota of the
// zone's project, and once more by the caller's when the export runs. Both
// count only the record sets the caller owns.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L3021-L3059
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/worker/tasks/zone.py
func (s *Service) CreateExport(caller Caller, zoneID string) (domain.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone, err := s.visibleZone(caller, zoneID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.check(caller, "create_zone_export", ownedBy(zone.ProjectID)); err != nil {
		return domain.Task{}, err
	}
	if err := requireProject(caller); err != nil {
		return domain.Task{}, err
	}
	if err := s.checkLimit(zone.ProjectID, "api_export_size", s.ownRecordSets(caller, zone.ID)); err != nil {
		return domain.Task{}, err
	}
	task := s.newTask(caller)
	exported := zone.ID
	task.ZoneID = &exported
	s.exports[task.ID] = task
	return s.start(task, func() { s.runExport(caller, task) }), nil
}

func (s *Service) ownRecordSets(caller Caller, zoneID string) int {
	owned := 0
	for _, set := range s.zoneRecordSets(zoneID) {
		if caller.sees(set.ProjectID) {
			owned++
		}
	}
	return owned
}

func (s *Service) runExport(caller Caller, task *domain.Task) {
	err := s.checkLimit(caller.projectID(), "api_export_size", s.ownRecordSets(caller, *task.ZoneID))
	if err != nil {
		message := "Zone is too large to export"
		s.settleTask(task, domain.StatusError, &message)
		return
	}
	location := "designate://v2/zones/tasks/exports/" + task.ID + "/export"
	task.Location = &location
	s.settleTask(task, domain.StatusComplete, nil)
}

func (s *Service) ListExports(caller Caller, query ListQuery) (Page[domain.Task], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listTasks(caller, "find_zone_exports", s.exports, query)
}

func (s *Service) GetExport(caller Caller, id string) (domain.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, err := s.findTask(caller, "get_zone_export", s.exports, id, ErrExportNotFound)
	if err != nil {
		return domain.Task{}, err
	}
	return *task, nil
}

func (s *Service) DeleteExport(caller Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteTask(caller, "delete_zone_export", s.exports, id, ErrExportNotFound)
}

// ReadExport writes the zone file from the zone's present records, not from
// those at the time of the export.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/resources/templates/export-zone.jinja2
func (s *Service) ReadExport(caller Caller, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(caller, "zone_export", ownedBy(caller.projectID())); err != nil {
		return "", err
	}
	task, err := s.findTask(caller, "get_zone_export", s.exports, id, ErrExportNotFound)
	if err != nil {
		return "", err
	}
	if task.Location == nil {
		return "", badRequest("Zone can not be exported synchronously")
	}
	zone, err := s.readableZone(caller, *task.ZoneID)
	if err != nil {
		return "", err
	}
	sets := s.zoneRecordSets(zone.ID)
	// Designate orders by age alone. The SOA record belongs first, and the
	// rest makes sets of the same second stable.
	slices.SortFunc(sets, func(a, b *domain.RecordSet) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(exportRank(*a), exportRank(*b)),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.Type, b.Type))
	})
	var file strings.Builder
	file.WriteString("$ORIGIN " + zone.Name + "\n$TTL " + strconv.FormatInt(zone.TTL, 10) + "\n\n")
	for _, set := range sets {
		ttl := ""
		if set.TTL != nil && *set.TTL != 0 {
			ttl = strconv.FormatInt(*set.TTL, 10)
		}
		for _, record := range set.Records {
			file.WriteString(set.Name + " " + ttl + " IN " + set.Type + " " + record.Data + "\n")
		}
	}
	file.WriteString("\n\n")
	return file.String(), nil
}

func exportRank(set domain.RecordSet) int {
	if set.Type == "SOA" {
		return 0
	}
	return 1
}

func (s *Service) listTasks(
	caller Caller, action string, stored map[string]*domain.Task, query ListQuery,
) (Page[domain.Task], error) {
	if err := s.check(caller, action, ownedBy(caller.projectID())); err != nil {
		return Page[domain.Task]{}, err
	}
	var visible []*domain.Task
	for _, task := range stored {
		if caller.sees(task.ProjectID) && matchesAll(task, query.Filters, taskColumn) {
			visible = append(visible, task)
		}
	}
	return copyPage(stored, visible, len(visible), query, taskColumn)
}

func (s *Service) findTask(
	caller Caller, action string, stored map[string]*domain.Task, id string, missing error,
) (*domain.Task, error) {
	if err := s.check(caller, action, ownedBy(caller.projectID())); err != nil {
		return nil, err
	}
	task, ok := stored[canonicalID(id)]
	if !ok || !caller.sees(task.ProjectID) {
		return nil, missing
	}
	return task, nil
}

func (s *Service) deleteTask(
	caller Caller, action string, stored map[string]*domain.Task, id string, missing error,
) error {
	task, err := s.findTask(caller, action, stored, id, missing)
	if err != nil {
		return err
	}
	delete(stored, task.ID)
	delete(s.jobs, task.ID)
	return nil
}

func taskColumn(task *domain.Task, name string) any {
	switch name {
	case "id":
		return task.ID
	case "created_at":
		return task.CreatedAt
	case "updated_at":
		return optionalTime(task.UpdatedAt)
	case "status":
		return string(task.Status)
	case "message":
		return optionalText(task.Message)
	case "zone_id":
		return optionalText(task.ZoneID)
	default:
		return nil
	}
}
