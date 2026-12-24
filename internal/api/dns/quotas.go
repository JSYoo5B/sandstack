package dns

import (
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

func (h handler) showOwnQuotas(c call) error {
	return writeQuotas(c, c.caller.Credentials.ProjectID)
}

func (h handler) showQuotas(c call) error { return writeQuotas(c, c.path("project_id")) }

func writeQuotas(c call, projectID string) error {
	quotas, err := c.service.GetQuotas(c.caller, projectID)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, viewQuotas(quotas))
	return nil
}

func (h handler) updateQuotas(c call) error {
	body, err := c.body()
	if err != nil {
		return err
	}
	quotas, err := h.service.SetQuotas(c.caller, c.path("project_id"), body)
	if err != nil {
		return err
	}
	writeJSON(c, http.StatusOK, viewQuotas(quotas))
	return nil
}

func (h handler) resetQuotas(c call) error {
	if err := h.service.ResetQuotas(c.caller, c.path("project_id")); err != nil {
		return err
	}
	c.WriteHeader(http.StatusNoContent)
	return nil
}

func (h handler) showLimits(c call) error {
	writeJSON(c, http.StatusOK, viewLimits(h.service.Limits(c.caller)))
	return nil
}

type limitsView struct {
	MaxPageLimit           int64 `json:"max_page_limit"`
	MaxRecordSetNameLength int64 `json:"max_recordset_name_length"`
	MaxRecordSetRecords    int64 `json:"max_recordset_records"`
	MaxZoneNameLength      int64 `json:"max_zone_name_length"`
	MaxZoneRecords         int64 `json:"max_zone_records"`
	MaxZoneRecordSets      int64 `json:"max_zone_recordsets"`
	MaxZones               int64 `json:"max_zones"`
	MinTTL                 int64 `json:"min_ttl"`
}

func viewLimits(quotas domain.Quotas) limitsView {
	return limitsView{
		MaxPageLimit: maximumLimit, MaxRecordSetNameLength: 255, MaxZoneNameLength: 255,
		MaxRecordSetRecords: quotas.RecordSetRecords, MaxZoneRecords: quotas.ZoneRecords,
		MaxZoneRecordSets: quotas.ZoneRecordSets, MaxZones: quotas.Zones,
	}
}
