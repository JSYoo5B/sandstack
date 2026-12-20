package volume

import (
	"errors"
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const qosConsumerKey = "consumer"

var (
	ErrQoSSpecsNotFound   = errors.New("qos specs not found")
	ErrInvalidQoSConsumer = errors.New("Valid consumer of QoS specs are: QoSConsumerValues(" +
		"default=<class 'oslo_versionedobjects.fields.UnspecifiedDefault'>,nullable=False," +
		"valid_values=('back-end', 'front-end', 'both'))")
)

type QoSSpecsExistsError struct {
	Name string
}

func (e QoSSpecsExistsError) Error() string { return "QoS Specs " + e.Name + " already exists." }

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
	start := 0
	if options.Marker != nil {
		start = s.qosSpecsIndexLocked(*options.Marker)
		if start < 0 {
			return page, ErrQoSSpecsNotFound
		}
		start++
	}
	var listed []domain.QoSSpecs
	for _, specs := range s.qosSpecs[start:] {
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

func (s *Service) DeleteQoSSpecs(id string) error {
	s.typesMu.Lock()
	defer s.typesMu.Unlock()
	index := s.qosSpecsIndexLocked(id)
	if index < 0 {
		return ErrQoSSpecsNotFound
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
