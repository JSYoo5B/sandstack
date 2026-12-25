package volume

import (
	"errors"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const qosConsumerKey = "consumer"

var (
	ErrQoSSpecsNotFound   = errors.New("qos specs not found")
	ErrQoSSpecsInUse      = errors.New("qos specs in use")
	ErrInvalidQoSConsumer = errors.New("Valid consumer of QoS specs are: QoSConsumerValues(" +
		"default=<class 'oslo_versionedobjects.fields.UnspecifiedDefault'>,nullable=False," +
		"valid_values=('back-end', 'front-end', 'both'))")
)

type QoSSpecsExistsError struct {
	Name string
}

func (e QoSSpecsExistsError) Error() string { return "QoS Specs " + e.Name + " already exists." }

type QoSSpecsAssociatedError struct {
	TypeID string
	SpecID string
}

func (e QoSSpecsAssociatedError) Error() string {
	return "Invalid volume type: Type " + e.TypeID + " is already associated with another qos specs: " + e.SpecID
}

type QoSAssociation struct {
	ID   string
	Name string
}

type QoSSpecsKeyNotFoundError struct {
	ID  string
	Key string
}

func (e QoSSpecsKeyNotFoundError) Error() string {
	return "QoS spec " + e.ID + " has no spec with key " + e.Key + "."
}

type QoSSpecsListOptions struct {
	Marker       *string
	Limit        int
	Offset       int
	Filters      map[string]string
	MatchNothing bool
	SortKeys     []string
	SortDirs     []string
}

type QoSSpecsPage struct {
	Specs      []domain.QoSSpecs
	NextMarker string
}

func (s *Service) CreateQoSSpecs(name string, specs map[string]domain.NullableText) (domain.QoSSpecs, error) {
	specs = maps.Clone(specs)
	consumer, err := qosConsumer(specs)
	if err != nil {
		return domain.QoSSpecs{}, err
	}
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if slices.ContainsFunc(s.qosSpecs, func(existing domain.QoSSpecs) bool { return existing.Name == name }) {
		return domain.QoSSpecs{}, QoSSpecsExistsError{Name: name}
	}
	id, err := s.allocateTypeIDLocked()
	if err != nil {
		return domain.QoSSpecs{}, err
	}
	if specs == nil {
		specs = map[string]domain.NullableText{}
	}
	created := domain.QoSSpecs{ID: id, Name: name, Consumer: consumer, Specs: specs, CreatedAt: s.now().UTC()}
	s.qosSpecs = slices.Insert(s.qosSpecs, 0, created)
	return cloneQoSSpecs(created), nil
}

func (s *Service) GetQoSSpecs(id string) (domain.QoSSpecs, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	index := s.qosSpecsIndexLocked(id)
	if index < 0 {
		return domain.QoSSpecs{}, ErrQoSSpecsNotFound
	}
	return cloneQoSSpecs(s.qosSpecs[index]), nil
}

func (s *Service) ListQoSSpecs(options QoSSpecsListOptions) (QoSSpecsPage, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	page := QoSSpecsPage{Specs: []domain.QoSSpecs{}}
	if options.MatchNothing {
		return page, nil
	}
	ordered := sortedQoSSpecs(s.qosSpecs, options.SortKeys, options.SortDirs)
	start := 0
	if options.Marker != nil {
		start = slices.IndexFunc(ordered, func(specs domain.QoSSpecs) bool { return specs.ID == *options.Marker })
		if start < 0 {
			return page, ErrQoSSpecsNotFound
		}
		start++
	}
	var listed []domain.QoSSpecs
	for _, specs := range ordered[start:] {
		if qosSpecsMatch(specs, options.Filters) {
			listed = append(listed, cloneQoSSpecs(specs))
		}
	}
	listed = listed[min(options.Offset, len(listed)):]
	if len(listed) >= options.Limit {
		listed = listed[:options.Limit]
		if len(listed) > 0 {
			page.NextMarker = listed[len(listed)-1].ID
		}
	}
	page.Specs = append(page.Specs, listed...)
	return page, nil
}

// sortedQoSSpecs orders specs that are stored newest first. Cinder sorts the
// rows that hold each name, so the value key is the name.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2995-L2999
func sortedQoSSpecs(stored []domain.QoSSpecs, keys, directions []string) []domain.QoSSpecs {
	ordered := slices.Clone(stored)
	if len(directions) == 0 {
		return ordered
	}
	if directions[0] == "asc" {
		slices.Reverse(ordered)
	}
	slices.SortStableFunc(ordered, func(a, b domain.QoSSpecs) int {
		for i, key := range keys {
			var order int
			switch key {
			case "id":
				order = strings.Compare(a.ID, b.ID)
			case "value":
				order = strings.Compare(a.Name, b.Name)
			case "created_at":
				order = a.CreatedAt.Compare(b.CreatedAt)
			}
			if directions[i] == "desc" {
				order = -order
			}
			if order != 0 {
				return order
			}
		}
		return 0
	})
	return ordered
}

func (s *Service) UpdateQoSSpecs(id string, specs map[string]domain.NullableText) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.qosSpecsIndexLocked(id)
	if index < 0 {
		return ErrQoSSpecsNotFound
	}
	specs = maps.Clone(specs)
	current := s.qosSpecs[index]
	if _, present := specs[qosConsumerKey]; present {
		consumer, err := qosConsumer(specs)
		if err != nil {
			return err
		}
		current.Consumer = consumer
	}
	current.Specs = maps.Clone(current.Specs)
	maps.Copy(current.Specs, specs)
	s.qosSpecs[index] = current
	return nil
}

func (s *Service) DeleteQoSSpecs(id string, force bool) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.qosSpecsIndexLocked(id)
	if index < 0 {
		return ErrQoSSpecsNotFound
	}
	if len(s.qosAssociationsLocked(id)) > 0 {
		if !force {
			return ErrQoSSpecsInUse
		}
		s.disassociateAllLocked(id)
	}
	s.qosSpecs = slices.Delete(s.qosSpecs, index, index+1)
	return nil
}

func (s *Service) DeleteQoSSpecsKeys(id string, keys []string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.qosSpecsIndexLocked(id)
	if index < 0 {
		return ErrQoSSpecsNotFound
	}
	current := s.qosSpecs[index]
	current.Specs = maps.Clone(current.Specs)
	defer func() { s.qosSpecs[index] = current }()
	for _, key := range keys {
		if _, present := current.Specs[key]; !present {
			return QoSSpecsKeyNotFoundError{ID: id, Key: key}
		}
		delete(current.Specs, key)
	}
	return nil
}

func (s *Service) QoSSpecsAssociations(id string) ([]QoSAssociation, error) {
	s.typesMu.RLock()
	defer s.typesMu.RUnlock()
	if s.qosSpecsIndexLocked(id) < 0 {
		return nil, ErrQoSSpecsNotFound
	}
	return s.qosAssociationsLocked(id), nil
}

func (s *Service) AssociateQoSSpecs(id, typeID string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if s.qosSpecsIndexLocked(id) < 0 {
		return ErrQoSSpecsNotFound
	}
	index := s.typeIndexLocked(typeID)
	if index < 0 {
		return ErrVolumeTypeNotFound
	}
	volumeType := s.volumeTypes[index]
	switch volumeType.QoSSpecsID {
	case id:
		return nil
	case "":
		volumeType.QoSSpecsID = id
		volumeType.UpdatedAt = s.now().UTC()
		s.volumeTypes[index] = volumeType
		return nil
	}
	return QoSSpecsAssociatedError{TypeID: typeID, SpecID: volumeType.QoSSpecsID}
}

func (s *Service) DisassociateQoSSpecs(id, typeID string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if s.qosSpecsIndexLocked(id) < 0 {
		return ErrQoSSpecsNotFound
	}
	index := s.typeIndexLocked(typeID)
	if index < 0 {
		return ErrVolumeTypeNotFound
	}
	if s.volumeTypes[index].QoSSpecsID == id {
		s.volumeTypes[index].QoSSpecsID = ""
		s.volumeTypes[index].UpdatedAt = s.now().UTC()
	}
	return nil
}

func (s *Service) DisassociateAllQoSSpecs(id string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	if s.qosSpecsIndexLocked(id) < 0 {
		return ErrQoSSpecsNotFound
	}
	s.disassociateAllLocked(id)
	return nil
}

func (s *Service) qosAssociationsLocked(id string) []QoSAssociation {
	associations := []QoSAssociation{}
	for _, volumeType := range s.volumeTypes {
		if volumeType.QoSSpecsID == id {
			associations = append(associations, QoSAssociation{ID: volumeType.ID, Name: volumeType.Name})
		}
	}
	return associations
}

func (s *Service) disassociateAllLocked(id string) {
	for i := range s.volumeTypes {
		if s.volumeTypes[i].QoSSpecsID == id {
			s.volumeTypes[i].QoSSpecsID = ""
			s.volumeTypes[i].UpdatedAt = s.now().UTC()
		}
	}
}

func qosConsumer(specs map[string]domain.NullableText) (string, error) {
	value, present := specs[qosConsumerKey]
	if !present {
		return domain.QoSConsumerBackEnd, nil
	}
	delete(specs, qosConsumerKey)
	if !value.Valid {
		return domain.QoSConsumerBackEnd, nil
	}
	switch value.Value {
	case domain.QoSConsumerBackEnd, domain.QoSConsumerFrontEnd, domain.QoSConsumerBoth:
		return value.Value, nil
	}
	return "", ErrInvalidQoSConsumer
}

func qosSpecsMatch(specs domain.QoSSpecs, filters map[string]string) bool {
	for key, value := range filters {
		switch key {
		case "id":
			if specs.ID != value {
				return false
			}
		case "value":
			if specs.Name != value {
				return false
			}
		case "key":
			if value != "QoS_Specs_Name" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (s *Service) qosSpecsIndexLocked(id string) int {
	return slices.IndexFunc(s.qosSpecs, func(specs domain.QoSSpecs) bool { return specs.ID == id })
}

func cloneQoSSpecs(specs domain.QoSSpecs) domain.QoSSpecs {
	specs.Specs = maps.Clone(specs.Specs)
	return specs
}
