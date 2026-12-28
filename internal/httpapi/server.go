// Package httpapi is the HTTP transport: routing, JSON (de)serialisation,
// RFC 9457 problems, middleware, health probes and the embedded UI.
package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/metrics"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/service"
)

// ReadyCheck is one named dependency check for /readyz.
type ReadyCheck struct {
	Name  string
	Check func(context.Context) error
}

// UIRoutes are the top-level paths of the UI's views. Keep them in step with
// ROUTES in web/static/app.js.
var UIRoutes = []string{"/explorer", "/dashboard", "/activity", "/admin", "/api"}

type Config struct {
	Service     *service.Service
	IAM         *iam.Service
	Metrics     *metrics.Metrics
	Log         *slog.Logger
	Ready       []ReadyCheck
	Web         fs.FS  // static UI files; index.html at the root
	OpenAPI     []byte // served at /openapi.yaml
	OpenAPIJSON []byte // the same contract, served at /openapi.json
	Version     string

	PublicURL     string // used for the cross-origin check on cookie writes
	SecureCookies bool   // set the session cookie's Secure flag (https deployments)
	MetricsToken  string // optional bearer token protecting /metrics
	// TrustedProxies are the addresses whose X-Forwarded-For is believed. When
	// set, sign-in is throttled per email and client IP, otherwise per email.
	TrustedProxies []netip.Prefix
	RateLimit      *RateLimit // nil: no request limit on /v1
}

type api struct {
	Config
}

// apiFunc is a handler that returns an error instead of writing one.
type apiFunc func(w http.ResponseWriter, r *http.Request) error

func (a *api) wrap(fn apiFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			writeProblem(w, r, a.Log, err)
		}
	})
}

// Probes returns a handler with only /healthz, /readyz and /metrics, for a
// replica that runs the background workers but serves no API (IPAM_ROLE=worker).
func Probes(cfg Config) http.Handler {
	mux := http.NewServeMux()
	(&api{Config: cfg}).routeProbes(mux)
	return mux
}

func (a *api) routeProbes(mux *http.ServeMux) {
	mux.Handle("GET /healthz", a.wrap(func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": a.Version})
	}))
	mux.Handle("GET /readyz", a.wrap(a.readyz))
	mux.Handle("GET /metrics", metricsAuth(a.MetricsToken, a.Metrics.Handler()))
}

// New returns the fully wired HTTP handler.
func New(cfg Config) http.Handler {
	a := &api{Config: cfg}
	s := cfg.Service
	mux := http.NewServeMux()
	// h registers an authenticated route (the default); pub a public one.
	h := func(pattern string, fn apiFunc) { mux.Handle(pattern, a.wrap(requireAuth(fn))) }
	pub := func(pattern string, fn apiFunc) { mux.Handle(pattern, a.wrap(fn)) }

	a.routeAuth(pub, h)
	a.routeIAM(h)

	// Orgs
	h("GET /v1/orgs", func(w http.ResponseWriter, r *http.Request) error {
		p, err := pageParams(r)
		if err != nil {
			return err
		}
		page, err := s.ListOrgs(r.Context(), p, r.URL.Query().Get("hyperscaler"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, page)
	})
	h("POST /v1/orgs", create(func(ctx context.Context, _ string, in domain.OrgCreate) (*domain.Org, error) {
		return s.CreateOrg(ctx, in)
	}, "", "", func(o *domain.Org) string { return "/v1/orgs/" + o.ID }))
	h("GET /v1/orgs/{orgId}", get("orgId", domain.LevelOrg, s.GetOrg))
	h("PATCH /v1/orgs/{orgId}", update("orgId", domain.LevelOrg, s.UpdateOrg))
	h("DELETE /v1/orgs/{orgId}", remove("orgId", domain.LevelOrg, s.DeleteOrg))

	// Blocks
	h("GET /v1/orgs/{orgId}/blocks", list("orgId", domain.LevelOrg, func(ctx context.Context, id string, p domain.PageRequest, _ *http.Request) (domain.Page[*domain.Block], error) {
		return s.ListBlocks(ctx, id, p)
	}))
	h("POST /v1/orgs/{orgId}/blocks", create(s.CreateBlock, "orgId", domain.LevelOrg,
		func(b *domain.Block) string { return "/v1/blocks/" + b.ID }))
	h("GET /v1/blocks/{blockId}", get("blockId", domain.LevelBlock, s.GetBlock))
	h("PATCH /v1/blocks/{blockId}", update("blockId", domain.LevelBlock, s.UpdateBlock))
	h("DELETE /v1/blocks/{blockId}", remove("blockId", domain.LevelBlock, s.DeleteBlock))
	h("GET /v1/blocks/{blockId}/next-available", a.nextAvailable("blockId", domain.LevelBlock))
	h("GET /v1/blocks/{blockId}/capacity-history", a.capacityHistory("blockId", domain.LevelBlock))

	// Stages
	h("GET /v1/blocks/{blockId}/stages", list("blockId", domain.LevelBlock, func(ctx context.Context, id string, p domain.PageRequest, _ *http.Request) (domain.Page[*domain.Stage], error) {
		return s.ListStages(ctx, id, p)
	}))
	h("POST /v1/blocks/{blockId}/stages", create(s.CreateStage, "blockId", domain.LevelBlock,
		func(st *domain.Stage) string { return "/v1/stages/" + st.ID }))
	h("GET /v1/stages/{stageId}", get("stageId", domain.LevelStage, s.GetStage))
	h("PATCH /v1/stages/{stageId}", update("stageId", domain.LevelStage, s.UpdateStage))
	h("DELETE /v1/stages/{stageId}", remove("stageId", domain.LevelStage, s.DeleteStage))
	h("GET /v1/stages/{stageId}/next-available", a.nextAvailable("stageId", domain.LevelStage))
	h("GET /v1/stages/{stageId}/capacity-history", a.capacityHistory("stageId", domain.LevelStage))

	// Subnetworks
	h("GET /v1/stages/{stageId}/subnetworks", list("stageId", domain.LevelStage, func(ctx context.Context, id string, p domain.PageRequest, r *http.Request) (domain.Page[*domain.Subnetwork], error) {
		return s.ListSubnetworks(ctx, id, p, r.URL.Query().Get("subnet_type"))
	}))
	h("POST /v1/stages/{stageId}/subnetworks", create(s.CreateSubnetwork, "stageId", domain.LevelStage,
		func(n *domain.Subnetwork) string { return "/v1/subnetworks/" + n.ID }))
	h("GET /v1/subnetworks/{subnetworkId}", get("subnetworkId", domain.LevelSubnetwork, s.GetSubnetwork))
	h("PATCH /v1/subnetworks/{subnetworkId}", update("subnetworkId", domain.LevelSubnetwork, s.UpdateSubnetwork))
	h("DELETE /v1/subnetworks/{subnetworkId}", remove("subnetworkId", domain.LevelSubnetwork, s.DeleteSubnetwork))

	// Secondary ranges
	h("GET /v1/subnetworks/{subnetworkId}/secondary-ranges", list("subnetworkId", domain.LevelSubnetwork, func(ctx context.Context, id string, p domain.PageRequest, r *http.Request) (domain.Page[*domain.SecondaryRange], error) {
		return s.ListSecondaryRanges(ctx, id, p, r.URL.Query().Get("kind"))
	}))
	h("POST /v1/subnetworks/{subnetworkId}/secondary-ranges", create(s.CreateSecondaryRange, "subnetworkId", domain.LevelSubnetwork,
		func(x *domain.SecondaryRange) string { return "/v1/secondary-ranges/" + x.ID }))
	h("GET /v1/secondary-ranges/{secondaryRangeId}", get("secondaryRangeId", domain.LevelSecondaryRange, s.GetSecondaryRange))
	h("PATCH /v1/secondary-ranges/{secondaryRangeId}", update("secondaryRangeId", domain.LevelSecondaryRange, s.UpdateSecondaryRange))
	h("DELETE /v1/secondary-ranges/{secondaryRangeId}", remove("secondaryRangeId", domain.LevelSecondaryRange,
		func(ctx context.Context, id string, rev int64, _ bool) error {
			return s.DeleteSecondaryRange(ctx, id, rev)
		}))

	// Trash
	h("GET /v1/trash", func(w http.ResponseWriter, r *http.Request) error {
		items, err := s.ListTrash(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	h("POST /v1/trash/{trashId}/restore", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "trashId", domain.Level("trash"))
		if err != nil {
			return err
		}
		e, err := s.RestoreTrash(r.Context(), id)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, e)
	})
	h("DELETE /v1/trash/{trashId}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "trashId", domain.Level("trash"))
		if err != nil {
			return err
		}
		if err := s.PurgeTrash(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})

	// Navigation & validation
	h("GET /v1/tree", a.tree)
	h("GET /v1/lookup", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query().Get("q")
		if q == "" || len(q) > 64 {
			return malformed("q must be an IP address or CIDR (at most 64 characters)")
		}
		res, err := s.Lookup(r.Context(), q)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	})
	h("GET /v1/search", func(w http.ResponseWriter, r *http.Request) error {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" || utf8.RuneCountInString(q) > 100 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) {
			return malformed("q must be a part of a name or CIDR (at most 100 characters)")
		}
		limit, err := intParam(r, "limit", 100, 1, 500)
		if err != nil {
			return err
		}
		res, err := s.Search(r.Context(), q, limit)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	})
	h("POST /v1/validate/cidr", func(w http.ResponseWriter, r *http.Request) error {
		var req domain.ValidateCIDRRequest
		if err := decode(w, r, &req); err != nil {
			return err
		}
		res, err := s.ValidateCIDR(r.Context(), req)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	})

	// Import and export
	a.routeTransfer(h)

	// History
	a.routeAudit(h)

	// Admin
	a.routeHyperscalers(h)
	a.routeCatalog(h, "/v1/stage-types", "stageTypeSlug", domain.CatalogStageTypes)
	a.routeCatalog(h, "/v1/subnet-types", "subnetTypeSlug", domain.CatalogSubnetTypes)
	h("GET /v1/settings", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.GetSettings(r.Context())
		if err != nil {
			return err
		}
		setETag(w, st)
		// Only super admins manage settings (PATCH is super-admin only), so
		// only they see the deployment configuration. Everyone else gets the
		// reduced view the UI needs, without alerting, log-export, webhook or
		// MFA-policy details.
		if p := reqctx.Principal(r.Context()); p == nil || !p.SuperAdmin {
			return writeJSON(w, http.StatusOK, st.ClientView())
		}
		return writeJSON(w, http.StatusOK, st)
	})
	h("PATCH /v1/settings", func(w http.ResponseWriter, r *http.Request) error {
		rev, err := ifMatch(r)
		if err != nil {
			return err
		}
		var in domain.SettingsUpdate
		if err := decode(w, r, &in); err != nil {
			return err
		}
		st, err := s.UpdateSettings(r.Context(), rev, in)
		if err != nil {
			return err
		}
		setETag(w, st)
		return writeJSON(w, http.StatusOK, st)
	})
	h("GET /v1/settings/log-export", func(w http.ResponseWriter, r *http.Request) error {
		sinks, err := s.LogExportStatus(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"sinks": sinks})
	})
	h("POST /v1/settings/integrations/{integration}/test", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.TestIntegration(r.Context(), r.PathValue("integration"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	})

	// Observability
	h("GET /v1/alerts", func(w http.ResponseWriter, r *http.Request) error {
		sev := r.URL.Query().Get("severity")
		if sev != "" && sev != "warning" && sev != "critical" {
			return malformed("severity must be warning or critical")
		}
		sil := r.URL.Query().Get("silenced")
		if sil != "" && sil != "exclude" && sil != "include" && sil != "only" {
			return malformed("silenced must be exclude, include or only")
		}
		limit, err := intParam(r, "limit", 0, 1, 500)
		if err != nil {
			return err
		}
		offset, err := intParam(r, "offset", 0, 0, math.MaxInt32)
		if err != nil {
			return err
		}
		alerts, err := s.Alerts(r.Context(), sev, sil)
		if err != nil {
			return err
		}
		critical := 0
		for _, a := range alerts {
			if a.Labels["severity"] == "critical" {
				critical++
			}
		}
		// The body is Alertmanager's array, so the counts go into headers.
		w.Header().Set("X-Total-Count", strconv.Itoa(len(alerts)))
		w.Header().Set("X-Critical-Count", strconv.Itoa(critical))
		alerts = alerts[min(offset, len(alerts)):]
		if limit > 0 {
			alerts = alerts[:min(limit, len(alerts))]
		}
		return writeJSON(w, http.StatusOK, alerts)
	})
	h("GET /v1/alert-silences", func(w http.ResponseWriter, r *http.Request) error {
		st := r.URL.Query().Get("state")
		if st != "" && st != "all" && st != domain.SilenceActive && st != domain.SilenceDisabled && st != domain.SilenceExpired {
			return malformed("state must be active, disabled, expired or all")
		}
		items, err := s.ListAlertSilences(r.Context(), st)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		return writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	h("POST /v1/alert-silences", create(func(ctx context.Context, _ string, in domain.AlertSilenceCreate) (*domain.AlertSilence, error) {
		return s.CreateAlertSilence(ctx, in)
	}, "", "", func(x *domain.AlertSilence) string { return "/v1/alert-silences/" + x.ID }))
	h("GET /v1/alert-silences/{silenceId}", get("silenceId", "alert silence", s.AlertSilence))
	h("PATCH /v1/alert-silences/{silenceId}", update("silenceId", "alert silence", s.UpdateAlertSilence))
	h("DELETE /v1/alert-silences/{silenceId}", remove("silenceId", "alert silence",
		func(ctx context.Context, id string, rev int64, _ bool) error {
			return s.DeleteAlertSilence(ctx, id, rev)
		}))
	h("GET /v1/status", func(w http.ResponseWriter, r *http.Request) error {
		org := r.URL.Query().Get("org_id")
		if org != "" && !domain.IsUUID(org) {
			return domain.NotFound(domain.LevelOrg, org)
		}
		st, err := s.Status(r.Context(), strings.ToLower(org))
		if err != nil {
			return err
		}
		// Each caller sees a different filtered view; never cache it.
		w.Header().Set("Cache-Control", "private, no-store")
		return writeJSON(w, http.StatusOK, st)
	})
	a.routeProbes(mux)
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(cfg.OpenAPI)
	})
	mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(cfg.OpenAPIJSON)
	})

	// Unknown API paths get a problem; everything else is the UI.
	pub("/v1/", func(w http.ResponseWriter, r *http.Request) error {
		return domain.Errorf(domain.CodeNotFound, "no route for %s %s", r.Method, r.URL.Path)
	})
	mux.Handle("/", http.FileServerFS(cfg.Web))
	// The UI routes with real paths (/dashboard, /explorer/org/<id>, …), so
	// those paths load the app shell, which then reads the path itself.
	index := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, cfg.Web, "index.html")
	}
	for _, p := range UIRoutes {
		mux.HandleFunc("GET "+p, index)
		mux.HandleFunc("GET "+p+"/", index)
	}

	var handler http.Handler = mux
	byIP, byPrincipal := a.rateLimiter()
	handler = recoverer(cfg.Log, handler)
	handler = byPrincipal(handler)
	handler = a.authenticate(handler)
	handler = byIP(handler)
	handler = observe(cfg.Log, cfg.Metrics, cfg.TrustedProxies, handler)
	handler = securityHeaders(cfg.SecureCookies, handler) // https deployments only
	handler = requestID(handler)
	return handler
}

// ─── Generic CRUD adapters ──────────────────────────────────────────────────

func get[T any](param string, kind domain.Level, fn func(context.Context, string) (T, error)) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		v, err := fn(r.Context(), id)
		if err != nil {
			return err
		}
		setETag(w, v)
		return writeJSON(w, http.StatusOK, v)
	}
}

func list[T any](param string, kind domain.Level, fn func(context.Context, string, domain.PageRequest, *http.Request) (domain.Page[T], error)) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		p, err := pageParams(r)
		if err != nil {
			return err
		}
		page, err := fn(r.Context(), id, p, r)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, page)
	}
}

// create decodes In, calls fn with the parent id (when param is set) and
// answers 201 with Location and ETag.
func create[In, Out any](fn func(context.Context, string, In) (Out, error), param string, kind domain.Level, location func(Out) string) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var parent string
		if param != "" {
			var err error
			if parent, err = pathID(r, param, kind); err != nil {
				return err
			}
		}
		var in In
		if err := decode(w, r, &in); err != nil {
			return err
		}
		out, err := fn(r.Context(), parent, in)
		if err != nil {
			return err
		}
		w.Header().Set("Location", location(out))
		setETag(w, out)
		return writeJSON(w, http.StatusCreated, out)
	}
}

func update[In, Out any](param string, kind domain.Level, fn func(context.Context, string, int64, In) (Out, error)) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		rev, err := ifMatch(r)
		if err != nil {
			return err
		}
		var in In
		if err := decode(w, r, &in); err != nil {
			return err
		}
		out, err := fn(r.Context(), id, rev, in)
		if err != nil {
			return err
		}
		setETag(w, out)
		return writeJSON(w, http.StatusOK, out)
	}
}

func remove(param string, kind domain.Level, fn func(context.Context, string, int64, bool) error) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		rev, err := ifMatch(r)
		if err != nil {
			return err
		}
		recursive, err := boolParam(r, "recursive")
		if err != nil {
			return err
		}
		if err := fn(r.Context(), id, rev, recursive); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// ─── Admin catalogs ─────────────────────────────────────────────────────────

func (a *api) routeHyperscalers(h func(string, apiFunc)) {
	s := a.Service
	h("GET /v1/hyperscalers", func(w http.ResponseWriter, r *http.Request) error {
		all, err := boolParam(r, "include_disabled")
		if err != nil {
			return err
		}
		items, err := s.ListHyperscalers(r.Context(), all)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	h("POST /v1/hyperscalers", create(func(ctx context.Context, _ string, in domain.HyperscalerCreate) (*domain.Hyperscaler, error) {
		return s.CreateHyperscaler(ctx, in)
	}, "", "", func(x *domain.Hyperscaler) string { return "/v1/hyperscalers/" + x.Slug }))
	h("GET /v1/hyperscalers/{hyperscalerSlug}", func(w http.ResponseWriter, r *http.Request) error {
		x, err := s.GetHyperscaler(r.Context(), r.PathValue("hyperscalerSlug"))
		if err != nil {
			return err
		}
		setETag(w, x)
		return writeJSON(w, http.StatusOK, x)
	})
	h("PATCH /v1/hyperscalers/{hyperscalerSlug}", slugUpdate("hyperscalerSlug", s.UpdateHyperscaler))
	h("DELETE /v1/hyperscalers/{hyperscalerSlug}", slugDelete("hyperscalerSlug", s.DeleteHyperscaler))
}

func (a *api) routeCatalog(h func(string, apiFunc), base, param string, kind domain.CatalogKind) {
	s := a.Service
	h("GET "+base, func(w http.ResponseWriter, r *http.Request) error {
		items, err := s.ListCatalog(r.Context(), kind)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	h("POST "+base, create(func(ctx context.Context, _ string, in domain.CatalogCreate) (*domain.CatalogEntry, error) {
		return s.CreateCatalog(ctx, kind, in)
	}, "", "", func(c *domain.CatalogEntry) string { return base + "/" + c.Slug }))
	h("GET "+base+"/{"+param+"}", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.GetCatalog(r.Context(), kind, r.PathValue(param))
		if err != nil {
			return err
		}
		setETag(w, c)
		return writeJSON(w, http.StatusOK, c)
	})
	h("PATCH "+base+"/{"+param+"}", slugUpdate(param, func(ctx context.Context, slug string, rev int64, in domain.CatalogUpdate) (*domain.CatalogEntry, error) {
		return s.UpdateCatalog(ctx, kind, slug, rev, in)
	}))
	h("DELETE "+base+"/{"+param+"}", slugDelete(param, func(ctx context.Context, slug string, rev int64) error {
		return s.DeleteCatalog(ctx, kind, slug, rev)
	}))
}

func slugUpdate[In, Out any](param string, fn func(context.Context, string, int64, In) (Out, error)) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rev, err := ifMatch(r)
		if err != nil {
			return err
		}
		var in In
		if err := decode(w, r, &in); err != nil {
			return err
		}
		out, err := fn(r.Context(), r.PathValue(param), rev, in)
		if err != nil {
			return err
		}
		setETag(w, out)
		return writeJSON(w, http.StatusOK, out)
	}
}

func slugDelete(param string, fn func(context.Context, string, int64) error) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		rev, err := ifMatch(r)
		if err != nil {
			return err
		}
		if err := fn(r.Context(), r.PathValue(param), rev); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// ─── Navigation, probes ─────────────────────────────────────────────────────

func (a *api) tree(w http.ResponseWriter, r *http.Request) error {
	orgID := r.URL.Query().Get("org_id")
	if orgID != "" && !domain.IsUUID(orgID) {
		return domain.NotFound(domain.LevelOrg, orgID)
	}
	if parent := r.URL.Query().Get("parent"); parent != "" {
		kind, id, ok := strings.Cut(parent, ":")
		if !ok || !domain.IsUUID(id) {
			return malformed("parent must look like org:<id>, block:<id>, stage:<id> or subnetwork:<id>")
		}
		depth, err := intParam(r, "depth", 1, 1, 4)
		if err != nil {
			return err
		}
		nodes, err := a.Service.TreeChildren(r.Context(), domain.Level(kind), id, depth)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
	}
	depth, err := intParam(r, "depth", 5, 1, 5)
	if err != nil {
		return err
	}
	var p domain.PageRequest
	if err := listFilter(r, &p); err != nil {
		return err
	}
	nodes, err := a.Service.Tree(r.Context(), orgID, depth, p.Filter)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (a *api) nextAvailable(param string, kind domain.Level) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		if r.URL.Query().Get("prefix_length") == "" {
			return malformed("prefix_length is required")
		}
		bits, err := intParam(r, "prefix_length", 0, 0, 128)
		if err != nil {
			return err
		}
		count, err := intParam(r, "count", 1, 1, 64)
		if err != nil {
			return err
		}
		res, err := a.Service.NextAvailable(r.Context(), kind, id, bits, count)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	}
}

// capacityHistory serves the daily series of a block or stage; from and to
// are dates (YYYY-MM-DD, UTC).
func (a *api) capacityHistory(param string, kind domain.Level) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, param, kind)
		if err != nil {
			return err
		}
		day := func(name string) (*time.Time, error) {
			v := r.URL.Query().Get(name)
			if v == "" {
				return nil, nil
			}
			t, err := time.Parse(time.DateOnly, v)
			if err != nil {
				return nil, malformed("%s must be a date (YYYY-MM-DD)", name)
			}
			return &t, nil
		}
		from, err := day("from")
		if err != nil {
			return err
		}
		to, err := day("to")
		if err != nil {
			return err
		}
		h, err := a.Service.CapacityHistory(r.Context(), kind, id, from, to)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, h)
	}
}

type checkResult struct {
	Status    string  `json:"status"`
	LatencyMS float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

func (a *api) readyz(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	checks := map[string]checkResult{}
	status, code := "ok", http.StatusOK
	for _, c := range a.Ready {
		start := time.Now()
		err := c.Check(ctx)
		res := checkResult{Status: "ok", LatencyMS: float64(time.Since(start).Microseconds()) / 1000}
		if err != nil {
			res.Status, res.Error = "down", err.Error()
			status, code = "down", http.StatusServiceUnavailable
		}
		checks[c.Name] = res
	}
	return writeJSON(w, code, map[string]any{"status": status, "checks": checks, "version": a.Version})
}
