// Package metrics defines the Prometheus metrics catalogued in the OpenAPI
// spec (tag "observability") on a dedicated registry.
package metrics

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

const namespace = "ipam"

type Metrics struct {
	registry *prometheus.Registry

	HTTPRequests *prometheus.CounterVec
	HTTPDuration *prometheus.HistogramVec
	RateLimited  *prometheus.CounterVec

	Allocations        *prometheus.GaugeVec
	AllocatedAddresses *prometheus.GaugeVec
	Utilization        *prometheus.GaugeVec

	allocationOps        *prometheus.CounterVec
	validationRejections *prometheus.CounterVec

	evalLastSuccess   *prometheus.GaugeVec
	evalInterval      *prometheus.GaugeVec
	evalDuration      *prometheus.HistogramVec
	evalFailures      *prometheus.CounterVec
	amPush            *prometheus.CounterVec
	webhookDeliveries *prometheus.CounterVec

	logExportPush        *prometheus.CounterVec
	logExportEvents      *prometheus.CounterVec
	logExportLastSuccess *prometheus.GaugeVec
}

// New registers all metrics. pool may be nil (e.g. in tests).
func New(pool *pgxpool.Pool) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "http_requests_total",
			Help: "HTTP requests by method, route pattern and status code.",
		}, []string{"method", "route", "status"}),
		HTTPDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "http_request_duration_seconds",
			Help:    "HTTP request latency by method and route pattern.",
			Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5},
		}, []string{"method", "route"}),
		RateLimited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "http_rate_limited_total",
			Help: "Requests refused with 429 by the rate limit, by bucket key (principal or ip).",
		}, []string{"key"}),
		Allocations: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "allocations",
			Help: "Number of allocated prefixes per hierarchy level.",
		}, []string{"level"}),
		AllocatedAddresses: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "allocated_addresses",
			Help: "Addresses inside a block held by nodes of the given level (stage or subnetwork).",
		}, []string{"org", "block", "level", "family"}),
		Utilization: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "utilization_ratio",
			Help: "Share of a block's or stage's addresses allocated to its direct children (0..1).",
		}, []string{"org", "block", "stage", "level", "family"}),
		evalLastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "alert_eval_last_success_timestamp_seconds",
			Help: "Unix time of the last successful alert evaluation.",
		}, nil),
		evalInterval: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "alert_eval_interval_seconds",
			Help: "Alert evaluation interval read from settings in the last run.",
		}, nil),
		evalDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace, Name: "alert_eval_duration_seconds",
			Help:    "Duration of each alert evaluation, success or failure.",
			Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, nil),
		evalFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "alert_eval_failures_total",
			Help: "Alert evaluations that failed, by step (settings, read).",
		}, []string{"step"}),
		webhookDeliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "webhook_deliveries_total",
			Help: "Webhook deliveries by target and result (ok, error, failed: given up after 24 hours).",
		}, []string{"target", "result"}),
		amPush: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "alertmanager_push_total",
			Help: "Alertmanager push attempts by result (ok, error, rejected).",
		}, []string{"result"}),
		logExportPush: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "log_export_push_total",
			Help: "Audit log export requests by sink (elastic, splunk) and result (ok, error, rejected).",
		}, []string{"sink", "result"}),
		logExportEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "log_export_events_total",
			Help: "Audit events accepted by each log export sink.",
		}, []string{"sink"}),
		logExportLastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace, Name: "log_export_last_success_timestamp_seconds",
			Help: "Unix time of the last batch a log export sink accepted.",
		}, []string{"sink"}),
		allocationOps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "allocation_ops_total",
			Help: "Successful hierarchy mutations by level and operation.",
		}, []string{"level", "op"}),
		validationRejections: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace, Name: "validation_rejections_total",
			Help: "Rejected hierarchy mutations by level and error code (e.g. CIDR_OVERLAP).",
		}, []string{"level", "code"}),
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.HTTPRequests, m.HTTPDuration, m.RateLimited,
		m.Allocations, m.AllocatedAddresses, m.Utilization,
		m.allocationOps, m.validationRejections,
		m.evalLastSuccess, m.evalInterval, m.evalDuration, m.evalFailures, m.amPush, m.webhookDeliveries,
		m.logExportPush, m.logExportEvents, m.logExportLastSuccess,
	)
	if pool != nil {
		m.registry.MustRegister(newPoolCollector(pool))
	}
	return m
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{Registry: m.registry})
}

// AllocationOp and Rejection implement service.Observer.
func (m *Metrics) AllocationOp(level domain.Level, op string) {
	m.allocationOps.WithLabelValues(string(level), op).Inc()
}

func (m *Metrics) Rejection(level domain.Level, code domain.Code) {
	m.validationRejections.WithLabelValues(string(level), string(code)).Inc()
}

// poolCollector exports pgxpool.Stat() at scrape time.
type poolCollector struct {
	pool                                                *pgxpool.Pool
	conns, acquireSeconds, acquires, emptyAcq, canceled *prometheus.Desc
}

func newPoolCollector(pool *pgxpool.Pool) *poolCollector {
	d := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc(prometheus.BuildFQName(namespace, "db_pool", name), help, labels, nil)
	}
	return &poolCollector{
		pool:           pool,
		conns:          d("connections", "Pool connections by state.", "state"),
		acquireSeconds: d("acquire_seconds_total", "Total time spent acquiring connections."),
		acquires:       d("acquires_total", "Successful connection acquisitions."),
		emptyAcq:       d("empty_acquires_total", "Acquisitions that had to wait because the pool was empty."),
		canceled:       d("canceled_acquires_total", "Acquisitions cancelled by their context."),
	}
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.conns
	ch <- c.acquireSeconds
	ch <- c.acquires
	ch <- c.emptyAcq
	ch <- c.canceled
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, float64(s.TotalConns()), "total")
	ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, float64(s.MaxConns()), "max")
	ch <- prometheus.MustNewConstMetric(c.acquireSeconds, prometheus.CounterValue, s.AcquireDuration().Seconds())
	ch <- prometheus.MustNewConstMetric(c.acquires, prometheus.CounterValue, float64(s.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.emptyAcq, prometheus.CounterValue, float64(s.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.canceled, prometheus.CounterValue, float64(s.CanceledAcquireCount()))
}

// EvalSuccess, EvalFailure and AlertmanagerPush are nil-safe, because the
// evaluator runs with nil metrics in tests.

// StandBy drops the gauges only the leading worker sets, so a replica that
// lost leadership does not report stale capacity or a stale evaluator.
func (m *Metrics) StandBy() {
	if m == nil {
		return
	}
	for _, g := range []*prometheus.GaugeVec{m.Allocations, m.AllocatedAddresses, m.Utilization,
		m.evalLastSuccess, m.evalInterval, m.logExportLastSuccess} {
		g.Reset()
	}
}

func (m *Metrics) EvalSuccess(at time.Time, took, interval time.Duration) {
	if m == nil {
		return
	}
	m.evalLastSuccess.WithLabelValues().Set(float64(at.Unix()))
	m.evalInterval.WithLabelValues().Set(interval.Seconds())
	m.evalDuration.WithLabelValues().Observe(took.Seconds())
}

func (m *Metrics) EvalFailure(step string, took time.Duration) {
	if m == nil {
		return
	}
	m.evalFailures.WithLabelValues(step).Inc()
	m.evalDuration.WithLabelValues().Observe(took.Seconds())
}

func (m *Metrics) AlertmanagerPush(result string) {
	if m == nil {
		return
	}
	m.amPush.WithLabelValues(result).Inc()
}

// WebhookDelivery counts one delivery attempt of a webhook target.
func (m *Metrics) WebhookDelivery(target, result string) {
	if m == nil {
		return
	}
	m.webhookDeliveries.WithLabelValues(target, result).Inc()
}

// LogExportPush and LogExportEvents are nil-safe like the evaluator metrics.

func (m *Metrics) LogExportPush(sink, result string) {
	if m == nil {
		return
	}
	m.logExportPush.WithLabelValues(sink, result).Inc()
}

func (m *Metrics) LogExportEvents(sink string, n int, at time.Time) {
	if m == nil {
		return
	}
	m.logExportEvents.WithLabelValues(sink).Add(float64(n))
	m.logExportLastSuccess.WithLabelValues(sink).Set(float64(at.Unix()))
}
