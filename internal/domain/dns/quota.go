package dns

// Quotas are a project's limits. A negative limit is unlimited.
type Quotas struct {
	Zones            int64
	ZoneRecordSets   int64
	ZoneRecords      int64
	RecordSetRecords int64
	APIExportSize    int64
}

// DefaultQuotas are Designate's configuration defaults.
func DefaultQuotas() Quotas {
	return Quotas{
		Zones: 10, ZoneRecordSets: 500, ZoneRecords: 500, RecordSetRecords: 20, APIExportSize: 1000,
	}
}

// Limit finds a quota by the name the API gives it.
func (q *Quotas) Limit(resource string) *int64 {
	switch resource {
	case "zones":
		return &q.Zones
	case "zone_recordsets":
		return &q.ZoneRecordSets
	case "zone_records":
		return &q.ZoneRecords
	case "recordset_records":
		return &q.RecordSetRecords
	case "api_export_size":
		return &q.APIExportSize
	default:
		return nil
	}
}
