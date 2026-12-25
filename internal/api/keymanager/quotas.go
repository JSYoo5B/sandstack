package keymanager

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L862-L892
var projectQuotasSchema = schema{
	types: []string{"object"}, closed: true, required: []string{"project_quotas"},
	fields: []field{{"project_quotas", schema{types: []string{"object"}, closed: true, fields: quotaFields()}}},
}

func quotaFields() []field {
	fields := make([]field, len(domain.QuotaResources))
	for i, resource := range domain.QuotaResources {
		fields[i] = field{resource, schema{types: []string{"integer"}}}
	}
	return fields
}

// limitsView shows a null for a resource without a configured limit.
func limitsView(limits map[string]int64) map[string]*int64 {
	view := make(map[string]*int64, len(domain.QuotaResources))
	for _, resource := range domain.QuotaResources {
		view[resource] = nil
		if limit, configured := limits[resource]; configured {
			view[resource] = &limit
		}
	}
	return view
}

var showQuotas = action{
	operation: "Quotas", allowed: allow("quotas:get"),
	serve: func(c *call) error {
		return c.json(http.StatusOK, map[string]any{"quotas": c.service.EffectiveQuotas(c.caller.ProjectID)})
	},
}

// listProjectQuotas links to project_quotas, which is not the name of the
// served path, and keeps only the paging in its links, as Barbican does.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/quota.py#L129-L148
var listProjectQuotas = action{
	operation: "Project Quotas", allowed: allow("project_quotas:get"),
	serve: func(c *call) error {
		offset, limit := pageBounds(webob.Query(c.r.URL.RawQuery))
		records := c.service.ProjectQuotas()
		total := len(records)
		page := records[min(offset, total):]
		page = page[:min(limit, len(page))]
		views := make([]map[string]any, len(page))
		for i, quotas := range page {
			views[i] = map[string]any{"project_id": quotas.ProjectID, "project_quotas": limitsView(quotas.Limits)}
		}
		body := map[string]any{"project_quotas": views, "total": total}
		link := func(offset int) string {
			return fmt.Sprintf("%s?limit=%d&offset=%d", c.ref("project_quotas"), limit, offset)
		}
		if offset > 0 {
			body["previous"] = link(max(offset-limit, 0))
		}
		if total-offset > limit {
			body["next"] = link(offset + limit)
		}
		return c.json(http.StatusOK, body)
	},
}

var showProjectQuotas = action{
	operation: "Project Quotas", allowed: allow("project_quotas:get"),
	serve: func(c *call) error {
		quotas, err := c.service.ProjectQuota(c.param("projectID"))
		if err != nil {
			return err
		}
		return c.json(http.StatusOK, map[string]any{"project_quotas": limitsView(quotas.Limits)})
	},
}

var setProjectQuotas = action{
	offers:    anyMedia,
	operation: "Project Quotas", allowed: allow("project_quotas:put"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		content := bufio.NewReader(c.r.Body)
		if _, err := content.Peek(1); err != nil {
			return raise(http.StatusBadRequest, "No data supplied to process.")
		}
		c.r.Body = io.NopCloser(content)
		body, err := c.readBody("Project Quota", projectQuotasSchema)
		if err != nil {
			return err
		}
		limits := map[string]int64{}
		for resource, value := range body["project_quotas"].(map[string]any) {
			limit, ok := new(big.Rat).SetString(value.(json.Number).String())
			if !ok || !limit.IsInt() || !limit.Num().IsInt64() ||
				limit.Num().Int64() > math.MaxInt32 || limit.Num().Int64() < math.MinInt32 {
				return unexpected()
			}
			limits[resource] = limit.Num().Int64()
		}
		c.service.SetProjectQuotas(c.param("projectID"), limits)
		return c.noContent()
	},
}

var deleteProjectQuotas = action{
	offers:    anyMedia,
	operation: "Project Quotas", allowed: allow("project_quotas:delete"),
	serve: func(c *call) error {
		if err := c.service.DeleteProjectQuotas(c.param("projectID")); err != nil {
			return err
		}
		return c.noContent()
	},
}
