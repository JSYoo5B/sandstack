package volume

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrMessageNotFound = errors.New("message not found")

const (
	messageVolumeResource   = "VOLUME"
	messageSnapshotResource = "VOLUME_SNAPSHOT"
	messageBackupResource   = "VOLUME_BACKUP"
	messageEventPrefix      = "VOLUME"
	messageLevel            = "ERROR"
	messageScheduleAction   = "001"
	messageUploadAction     = "003"
	messageExtendAction     = "007"
	messageSnapshotAction   = "009"
	messageBackupAction     = "013"
	messageRestoreAction    = "015"
	messageUnknownError     = "001"
	messageNoBackend        = "003"
	messageUploadFailed     = "004"
	messageExtendFailed     = "010"
	messageSnapshotFailed   = "013"
	messageBackupFailed     = "020"
	messageRestoreFailed    = "026"
	messageScheduleBackup   = "024"
	messageTTL              = 30 * 24 * time.Hour
)

var messageActions = map[string]string{
	messageScheduleAction: "schedule allocate volume",
	messageUploadAction:   "copy volume to image",
	messageExtendAction:   "extend volume",
	messageSnapshotAction: "create snapshot",
	messageBackupAction:   "create backup",
	messageRestoreAction:  "restore backup",
}

var messageDetails = map[string]string{
	messageUnknownError:   "An unknown error occurred.",
	messageNoBackend:      "Could not find any available weighted backend.",
	messageUploadFailed:   "Failed to upload volume to image at backend.",
	messageExtendFailed:   "Volume Driver failed to extend volume.",
	messageSnapshotFailed: "Snapshot failed to create.",
	messageBackupFailed:   "Backup driver failed to create backup.",
	messageRestoreFailed:  "Backup driver failed to restore backup.",
	messageScheduleBackup: "Backup failed to schedule. Service not found for creating backup.",
}

// messageOrigin is the request a pending operation came from. A message
// recorded when the operation fails belongs to its project.
type messageOrigin struct {
	projectID string
	requestID string
}

type MessageView struct {
	domain.Message
	ResourceType string
	Level        string
	EventID      string
	UserMessage  string
}

func describeMessage(message domain.Message) MessageView {
	return MessageView{
		Message:      message,
		ResourceType: message.ResourceType,
		Level:        messageLevel,
		EventID:      messageEventPrefix + "_" + message.ResourceType + "_" + message.ActionID + "_" + message.DetailID,
		UserMessage:  messageActions[message.ActionID] + ":" + messageDetails[message.DetailID],
	}
}

func (m MessageView) column(name string) (string, bool) {
	switch name {
	case "id":
		return m.ID, true
	case "project_id":
		return m.ProjectID, true
	case "request_id":
		return m.RequestID, true
	case "resource_type":
		return m.ResourceType, true
	case "resource_uuid":
		return m.ResourceUUID, true
	case "message_level":
		return m.Level, true
	case "event_id":
		return m.EventID, true
	case "detail_id":
		return m.DetailID, true
	case "action_id":
		return m.ActionID, true
	case "created_at":
		return m.CreatedAt.Format(cinderTimestampForm), true
	case "expires_at":
		return m.ExpiresAt.Format(cinderTimestampForm), true
	}
	return "", false
}

type MessageSort struct {
	Key        string
	Descending bool
}

type MessageFilter struct {
	Key   string
	Value string
}

type MessageQuery struct {
	ProjectID string
	Admin     bool
	Filters   []MessageFilter
	Sort      []MessageSort
	Marker    string
	Offset    int
	Limit     int
}

// Messages lists the visible messages. A marker must name a visible message.
func (s *Service) Messages(query MessageQuery) ([]MessageView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var views []MessageView
	for _, message := range s.messages {
		if query.Admin || message.ProjectID == query.ProjectID {
			views = append(views, describeMessage(message))
		}
	}
	order := slices.Clone(query.Sort)
	descending := len(order) > 0 && order[0].Descending
	order = append(order, MessageSort{"created_at", descending}, MessageSort{"id", descending})
	slices.SortStableFunc(views, func(a, b MessageView) int {
		for _, sort := range order {
			left, _ := a.column(sort.Key)
			right, _ := b.column(sort.Key)
			result := cmp.Compare(left, right)
			if sort.Descending {
				result = -result
			}
			if result != 0 {
				return result
			}
		}
		return 0
	})
	if query.Marker != "" {
		index := slices.IndexFunc(views, func(view MessageView) bool { return view.ID == query.Marker })
		if index < 0 {
			return nil, ErrMessageNotFound
		}
		views = views[index+1:]
	}
	views = slices.DeleteFunc(views, func(view MessageView) bool { return !view.matches(query.Filters) })
	views = views[min(query.Offset, len(views)):]
	return views[:min(query.Limit, len(views))], nil
}

func (m MessageView) matches(filters []MessageFilter) bool {
	for _, filter := range filters {
		name, like := strings.CutSuffix(filter.Key, "~")
		value, known := m.column(name)
		switch {
		case !known:
			return false
		case like && !strings.Contains(value, filter.Value):
			return false
		case !like && value != filter.Value:
			return false
		}
	}
	return true
}

func (s *Service) Message(messageID string) (MessageView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := s.messageIndexLocked(messageID)
	if index < 0 {
		return MessageView{}, ErrMessageNotFound
	}
	return describeMessage(s.messages[index]), nil
}

func (s *Service) DeleteMessage(messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	index := s.messageIndexLocked(messageID)
	if index < 0 {
		return ErrMessageNotFound
	}
	s.messages = slices.Delete(s.messages, index, index+1)
	return nil
}

func (s *Service) messageIndexLocked(messageID string) int {
	return slices.IndexFunc(s.messages, func(message domain.Message) bool { return message.ID == messageID })
}

func (s *Service) recordMessageLocked(origin messageOrigin, resourceType, resourceID, actionID, detailID string) {
	createdAt := s.now().UTC()
	s.messages = slices.DeleteFunc(s.messages, func(message domain.Message) bool {
		return message.ExpiresAt.Before(createdAt)
	})
	s.messages = append(s.messages, domain.Message{
		ID:           s.newID(),
		ProjectID:    origin.projectID,
		RequestID:    cmp.Or(origin.requestID, "req-"+s.newID()),
		ResourceType: resourceType,
		ResourceUUID: resourceID,
		ActionID:     actionID,
		DetailID:     detailID,
		CreatedAt:    createdAt,
		ExpiresAt:    createdAt.Add(messageTTL),
	})
}

// scheduleFailureLocked returns the message detail for a volume that the single
// backend cannot host, or an empty string when it can. A zero size skips the
// capacity check, as for a volume that is already on the backend.
func (s *Service) scheduleFailureLocked(typeID string, size int) string {
	if !s.volumeBackendActive() {
		return messageNoBackend
	}
	pool := s.poolCapabilitiesLocked()
	if size > 0 && !hasCapacity(pool, size) {
		return messageNoBackend
	}
	volumeType, ok := s.findVolumeType(EffectiveVolumeTypeID(typeID))
	if !ok {
		return ""
	}
	matched, err := satisfiesExtraSpecs(pool, volumeType.ExtraSpecs)
	switch {
	case err != nil:
		return messageUnknownError
	case !matched:
		return messageNoBackend
	}
	return ""
}

// recordFailureLocked records the failure of a pending operation and forgets
// its origin. A resource without one belongs to the fallback project.
func (s *Service) recordFailureLocked(
	pending, fallbackProjectID, resourceType, resourceID, actionID, detailID string,
) {
	origin, found := s.origins[pending]
	if !found {
		origin.projectID = fallbackProjectID
	}
	s.recordMessageLocked(origin, resourceType, resourceID, actionID, detailID)
}
