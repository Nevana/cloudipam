package httpapi

import (
	"net/http"
	"slices"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

// filtersOf lists the filters each list endpoint supports, by route pattern.
// Asking for another one is a 400, not a silently ignored parameter.
var filtersOf = map[string][]string{
	"GET /v1/tree":                                        {"label", "family", "stage_type", "region"},
	"GET /v1/orgs":                                        {"label"},
	"GET /v1/orgs/{orgId}/blocks":                         {"label", "family"},
	"GET /v1/blocks/{blockId}/stages":                     {"label", "family", "stage_type"},
	"GET /v1/stages/{stageId}/subnetworks":                {"label", "family", "region"},
	"GET /v1/subnetworks/{subnetworkId}/secondary-ranges": {"label"},
}

// listFilter reads label, region, stage_type and family into p.Filter.
func listFilter(r *http.Request, p *domain.PageRequest) error {
	allowed, ok := filtersOf[r.Pattern]
	if !ok {
		return nil
	}
	q := r.URL.Query()
	for _, name := range []string{"label", "region", "stage_type", "family"} {
		if q.Get(name) != "" && !slices.Contains(allowed, name) {
			return malformed("%s is not a filter of this list", name)
		}
	}
	var err error
	if p.Filter.Labels, err = domain.ParseLabelSelector(q.Get("label")); err != nil {
		return malformed("label: %v", err)
	}
	if len(q.Get("region")) > 64 || len(q.Get("stage_type")) > 63 {
		return malformed("region and stage_type are too long")
	}
	p.Filter.Region, p.Filter.StageType = q.Get("region"), q.Get("stage_type")
	switch q.Get("family") {
	case "":
	case "ipv4":
		p.Filter.Family = 4
	case "ipv6":
		p.Filter.Family = 6
	default:
		return malformed("family must be ipv4 or ipv6")
	}
	return nil
}
