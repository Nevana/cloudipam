// Package alerting periodically evaluates capacity and overlap conditions,
// refreshes the capacity gauges, serves the active alerts for GET /v1/alerts
// and, when settings.alertmanager_url is set, pushes them to Alertmanager.
package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/metrics"
)

// Source provides the data an evaluation needs.
type Source interface {
	EvaluationData(ctx context.Context) (*domain.EvaluationInput, error)
	Settings(ctx context.Context) (*domain.Settings, error)
}

type Evaluator struct {
	src          Source
	store        Store // nil keeps the result in memory only
	events       EventRecorder
	metrics      *metrics.Metrics
	log          *slog.Logger
	client       *http.Client
	generatorURL string

	mu      sync.RWMutex
	current *domain.EvaluationResult // replaced whole, never changed in place
}

// EventRecorder stores alert transitions (op ALERT_FIRING or ALERT_RESOLVED)
// in the audit log, which webhooks and the log export read.
type EventRecorder interface {
	RecordAlertEvent(ctx context.Context, op string, a domain.Alert) error
}

// SetEvents makes the evaluator record every alert that starts or ends. Call
// it before Run.
func (e *Evaluator) SetEvents(r EventRecorder) { e.events = r }

// New builds an evaluator. A non-nil store receives every result, for
// replicas that do not evaluate (see Follower). replica is an opaque id shown
// to every caller; replicaName (the hostname) is shown to super admins only.
func New(src Source, store Store, m *metrics.Metrics, log *slog.Logger, generatorURL, replica, replicaName string) *Evaluator {
	return &Evaluator{
		src: src, store: store, metrics: m, log: log, generatorURL: generatorURL,
		client:  &http.Client{Timeout: 5 * time.Second},
		current: &domain.EvaluationResult{Replica: replica, ReplicaName: replicaName, Interval: defaultInterval, Alerts: []domain.Alert{}},
	}
}

// Run evaluates immediately and then at each wall-clock multiple of
// alert_eval_interval_seconds, re-reading the interval each round so admin
// changes apply without restart. Aligning to the clock keeps replicas'
// results close together.
func (e *Evaluator) Run(ctx context.Context) {
	e.resume(ctx)
	for {
		interval := e.evaluate(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(untilNext(time.Now(), interval)):
		}
	}
}

// untilNext is the time from now to the next multiple of interval.
func untilNext(now time.Time, interval time.Duration) time.Duration {
	return interval - time.Duration(now.UnixNano()%int64(interval))
}

// Current returns the latest evaluation result. Callers must not change it.
func (e *Evaluator) Current() *domain.EvaluationResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.current
}

// Active returns the current alerts, optionally filtered by severity.
func (e *Evaluator) Active(severity string) []domain.Alert {
	return FilterSeverity(e.Current().Alerts, severity)
}

// FilterSeverity returns the alerts with the given severity ("" keeps all).
func FilterSeverity(alerts []domain.Alert, severity string) []domain.Alert {
	out := []domain.Alert{}
	for _, a := range alerts {
		if severity == "" || a.Labels["severity"] == severity {
			out = append(out, a)
		}
	}
	return out
}

const defaultInterval = time.Minute

func (e *Evaluator) evaluate(ctx context.Context) time.Duration {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	start := time.Now().UTC()
	settings, err := e.src.Settings(ctx)
	if err != nil {
		e.log.Warn("alert evaluation: load settings", "err", err)
		e.metrics.EvalFailure("settings", time.Since(start))
		e.recordFailure("load settings: "+err.Error(), start)
		return e.Current().Interval
	}
	interval := time.Duration(settings.AlertEvalIntervalSeconds) * time.Second
	in, err := e.src.EvaluationData(ctx)
	if err != nil {
		e.log.Warn("alert evaluation: load data", "err", err)
		e.metrics.EvalFailure("read", time.Since(start))
		e.recordFailure("load data: "+err.Error(), start)
		return interval
	}
	e.updateGauges(in)

	prev := e.Current()
	type was struct {
		startsAt time.Time
		silenced bool
	}
	before := make(map[string]was, len(prev.Alerts))
	for _, a := range prev.Alerts {
		before[a.Fingerprint()] = was{a.StartsAt, a.Status != nil}
	}
	alerts := e.alertsFor(in, settings)
	silence(alerts, in.Silences)
	next := make(map[string]bool, len(alerts))
	var firing, silenced, unsilenced []domain.Alert
	for i := range alerts {
		fp := alerts[i].Fingerprint()
		alerts[i].StartsAt = start
		alerts[i].GeneratorURL = e.generatorURL
		quiet := alerts[i].Status != nil
		w, ok := before[fp]
		if ok {
			alerts[i].StartsAt = w.startsAt
		}
		switch {
		case !ok && !quiet:
			firing = append(firing, alerts[i])
		case ok && quiet && !w.silenced:
			silenced = append(silenced, alerts[i])
		case ok && !quiet && w.silenced:
			unsilenced = append(unsilenced, alerts[i])
		}
		next[fp] = true
	}
	slices.SortFunc(alerts, func(a, b domain.Alert) int { return strings.Compare(a.Fingerprint(), b.Fingerprint()) })
	if alerts == nil {
		alerts = []domain.Alert{}
	}
	// A silenced alert was already resolved in Alertmanager when its silence
	// started, so it ends without another event.
	var resolved []domain.Alert
	for _, a := range prev.Alerts {
		if !next[a.Fingerprint()] && a.Status == nil {
			a.EndsAt = start
			resolved = append(resolved, a)
		}
	}

	// The events go first: when they cannot be written the old result stays,
	// so the next round finds the same alerts new and writes them again.
	if err := e.record(ctx, map[string][]domain.Alert{
		"ALERT_FIRING": firing, "ALERT_RESOLVED": resolved, "ALERT_SILENCED": silenced, "ALERT_UNSILENCED": unsilenced,
	}); err != nil {
		e.log.Warn("alert evaluation: record events", "err", err)
		e.metrics.EvalFailure("events", time.Since(start))
		e.recordFailure("record alert events: "+err.Error(), start)
		return interval
	}
	res := *prev
	res.Version++
	res.EvaluatedAt = start
	res.Interval = interval
	res.Rows, res.Overlaps, res.Alerts = in.Rows, in.CrossOrg, alerts
	e.mu.Lock()
	e.current = &res
	e.mu.Unlock()
	e.save(ctx, &res)
	e.metrics.EvalSuccess(start, time.Since(start), interval)

	if settings.AlertmanagerURL != nil && *settings.AlertmanagerURL != "" {
		gone := slices.Clone(resolved)
		for _, a := range silenced { // a silence takes the alert out of Alertmanager like a fix
			a.EndsAt, a.Status = start, nil
			gone = append(gone, a)
		}
		e.push(ctx, *settings.AlertmanagerURL, start, interval, gone)
	}
	return interval
}

// record writes the alert transitions to the audit log.
// shortcut: events written before a failure are written again on retry, so a
// receiver may see one twice (webhook ids tell them apart); fix with one transaction.
func (e *Evaluator) record(ctx context.Context, byOp map[string][]domain.Alert) error {
	if e.events == nil {
		return nil
	}
	for op, alerts := range byOp {
		for _, a := range alerts {
			if err := e.events.RecordAlertEvent(ctx, op, a); err != nil {
				return err
			}
		}
	}
	return nil
}

// recordFailure publishes a copy of the current result with the error set;
// rows, alerts and version stay as they were.
func (e *Evaluator) recordFailure(msg string, at time.Time) {
	e.mu.Lock()
	res := *e.current
	res.LastError, res.LastErrorAt = msg, at
	e.current = &res
	e.mu.Unlock()
	e.save(context.Background(), &res) // the run's context may be what failed
}

func (e *Evaluator) alertsFor(snap *domain.EvaluationInput, s *domain.Settings) []domain.Alert {
	var out []domain.Alert
	for _, row := range snap.Rows {
		if a, ok := exhaustionAlert(row, s.CapacityExhaustionAlertDays, time.Now().UTC()); ok {
			out = append(out, a)
		}
		util := ratio(row.Allocated, row.Total)
		var name, severity string
		var threshold float64
		switch {
		case util >= s.UtilizationCriticalThreshold:
			name, severity, threshold = "IpamCapacityCritical", "critical", s.UtilizationCriticalThreshold
		case util >= s.UtilizationWarningThreshold:
			name, severity, threshold = "IpamCapacityWarning", "warning", s.UtilizationWarningThreshold
		default:
			continue
		}
		// A block's figure is how much of it is carved into stages: a full
		// block has no room for another stage, but nothing in it may be used
		// yet. That needs planning, not paging, so it never goes past warning;
		// the stages' own alerts cover space that is actually running out.
		carved := row.Level == domain.LevelBlock
		if carved && severity == "critical" {
			name, severity, threshold = "IpamCapacityWarning", "warning", s.UtilizationWarningThreshold
		}
		node := row.Block
		if row.Level == domain.LevelStage {
			node += "/" + row.Stage
		}
		out = append(out, domain.Alert{
			Labels: map[string]string{
				"alertname": name, "severity": severity, "service": "cloud-ipam",
				"org": row.Org, "level": string(row.Level), "node": node, "cidr": row.CIDR,
			},
			Annotations: map[string]string{
				"summary": summary(row.Level, node, row.CIDR, util),
				"description": fmt.Sprintf("%s of %s addresses in %s are allocated to children (threshold %.0f%%).",
					row.Allocated, row.Total, row.CIDR, threshold*100),
			},
			Scope: domain.AlertScope{Level: row.Level, Path: row.Path},
		})
	}
	for _, o := range snap.CrossOrg {
		out = append(out, domain.Alert{
			Labels: map[string]string{
				"alertname": "IpamCrossOrgOverlap", "severity": "warning", "service": "cloud-ipam",
				"org": o.OrgA, "block": o.BlockA, "cidr": o.CIDRA,
				"other_org": o.OrgB, "other_block": o.BlockB, "other_cidr": o.CIDRB,
			},
			Annotations: map[string]string{
				"summary": fmt.Sprintf("%s/%s (%s) overlaps %s/%s (%s)", o.OrgA, o.BlockA, o.CIDRA, o.OrgB, o.BlockB, o.CIDRB),
				"description": "Blocks in different orgs may overlap, but traffic between these orgs " +
					"cannot be routed without NAT.",
			},
			Scope: domain.AlertScope{Level: domain.LevelBlock, Path: o.PathA, Other: &o.PathB,
				OtherOrg: o.OrgB, OtherBlock: o.BlockB, OtherCIDR: o.CIDRB},
		})
	}
	return out
}

// exhaustionAlert is IpamCapacityExhaustionSoon: the forecast says the node
// is full within days days (0 turns the alert off). Like every capacity
// alert it is a warning, since nothing is full yet.
func exhaustionAlert(row domain.CapacityRow, days int, now time.Time) (domain.Alert, bool) {
	// A node that is full already has its capacity alert.
	if days <= 0 || row.Forecast == nil || row.Forecast.ExhaustsAt == nil || row.Allocated.Cmp(row.Total) >= 0 {
		return domain.Alert{}, false
	}
	due, err := time.Parse(time.DateOnly, *row.Forecast.ExhaustsAt)
	if err != nil || due.After(now.AddDate(0, 0, days)) {
		return domain.Alert{}, false
	}
	node := row.Block
	if row.Level == domain.LevelStage {
		node += "/" + row.Stage
	}
	return domain.Alert{
		Labels: map[string]string{
			"alertname": "IpamCapacityExhaustionSoon", "severity": "warning", "service": "cloud-ipam",
			"org": row.Org, "level": string(row.Level), "node": node, "cidr": row.CIDR,
		},
		Annotations: map[string]string{
			"summary": fmt.Sprintf("%s %s (%s) is forecast to be full on %s", row.Level, node, row.CIDR, *row.Forecast.ExhaustsAt),
			"description": fmt.Sprintf("At the trend of the last %d days (%.0f addresses a day) its %s addresses will be allocated within %d days.",
				row.Forecast.BasedOnDays, row.Forecast.PerDay, row.Family, days),
		},
		Scope: domain.AlertScope{Level: row.Level, Path: row.Path},
	}, true
}

func (e *Evaluator) updateGauges(snap *domain.EvaluationInput) {
	if e.metrics == nil {
		return
	}
	for level, n := range snap.Counts {
		e.metrics.Allocations.WithLabelValues(string(level)).Set(float64(n))
	}
	e.metrics.AllocatedAddresses.Reset()
	e.metrics.Utilization.Reset()
	blockFamily := map[[2]string]string{}
	for _, row := range snap.Rows {
		f, _ := new(big.Float).SetInt(row.Allocated).Float64()
		util := ratio(row.Allocated, row.Total)
		if row.Level == domain.LevelBlock {
			blockFamily[[2]string{row.Org, row.Block}] = row.Family
			e.metrics.AllocatedAddresses.WithLabelValues(row.Org, row.Block, string(domain.LevelStage), row.Family).Set(f)
		}
		e.metrics.Utilization.WithLabelValues(row.Org, row.Block, row.Stage, string(row.Level), row.Family).Set(util)
	}
	for k, v := range snap.SubnetAllocated {
		f, _ := new(big.Float).SetInt(v).Float64()
		e.metrics.AllocatedAddresses.WithLabelValues(k[0], k[1], string(domain.LevelSubnetwork), blockFamily[k]).Set(f)
	}
}

// silence marks each alert that an active silence hides.
func silence(alerts []domain.Alert, rules []domain.SilenceRule) {
	for i := range alerts {
		var ids []string
		for _, r := range rules {
			if r.Matches(alerts[i]) {
				ids = append(ids, r.ID)
			}
		}
		if ids != nil {
			alerts[i].Status = &domain.AlertStatus{SilencedBy: ids}
		}
	}
}

// push sends firing, unsilenced alerts (endsAt a few intervals ahead, so
// they expire if the service stops) and resolved ones (endsAt now) to
// Alertmanager v2.
func (e *Evaluator) push(ctx context.Context, baseURL string, now time.Time, interval time.Duration, resolved []domain.Alert) {
	payload := slices.DeleteFunc(e.Active(""), func(a domain.Alert) bool { return a.Status != nil })
	payload = append(payload, resolved...)
	for i := range payload {
		if payload[i].EndsAt.IsZero() {
			payload[i].EndsAt = now.Add(4 * interval)
		}
	}
	if len(payload) == 0 {
		return
	}
	body, err := json.Marshal(payload)
	if err != nil {
		e.log.Error("alertmanager push: encode", "err", err)
		e.metrics.AlertmanagerPush("error")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/api/v2/alerts", bytes.NewReader(body))
	if err != nil {
		e.log.Warn("alertmanager push: bad url", "err", err)
		e.metrics.AlertmanagerPush("error")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		e.log.Warn("alertmanager push failed", "err", err)
		e.metrics.AlertmanagerPush("error")
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		e.log.Warn("alertmanager push rejected", "status", resp.StatusCode)
		e.metrics.AlertmanagerPush("rejected")
		return
	}
	e.metrics.AlertmanagerPush("ok")
	e.log.Debug("alertmanager push", "alerts", len(payload))
}

// summary is the one-line text of a capacity alert.
func summary(level domain.Level, node, cidr string, util float64) string {
	if level == domain.LevelBlock {
		return fmt.Sprintf("block %s (%s) is %.1f%% carved into stages", node, cidr, util*100)
	}
	return fmt.Sprintf("%s %s (%s) is %.1f%% allocated", level, node, cidr, util*100)
}

func ratio(a, b *big.Int) float64 {
	if b.Sign() == 0 {
		return 0
	}
	f, _ := new(big.Float).Quo(new(big.Float).SetInt(a), new(big.Float).SetInt(b)).Float64()
	return f
}
