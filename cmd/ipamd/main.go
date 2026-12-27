// Command ipamd is the cloudipam service: REST API, embedded UI, metrics and
// alert evaluation in a single static binary.
//
//	ipamd               run the server (applies pending migrations first);
//	                    IPAM_ROLE=web|worker splits API and background work
//	ipamd migrate       apply pending migrations and exit
//	ipamd healthcheck   probe /healthz on the local listener (for distroless containers)
//	ipamd reset-password <email> [--reset-mfa]   set a new random password for a local user (recovery),
//	                               and with --reset-mfa remove their two-factor sign-in
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Nevana/cloudipam/api"
	"github.com/Nevana/cloudipam/internal/alerting"
	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/httpapi"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/leader"
	"github.com/Nevana/cloudipam/internal/logexport"
	"github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/metrics"
	"github.com/Nevana/cloudipam/internal/migrate"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/service"
	"github.com/Nevana/cloudipam/internal/webhook"
	"github.com/Nevana/cloudipam/migrations"
	"github.com/Nevana/cloudipam/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type config struct {
	listenAddr  string
	databaseURL string
	logLevel    slog.Level
	autoMigrate bool
	role        string // "all": API and background work, "web": API only, "worker": background work only
	maxConns    int32
	publicURL   string

	adminEmail   string
	adminPass    string
	metricsToken string
	proxies      []netip.Prefix     // IPAM_TRUSTED_PROXIES
	rateLimit    *httpapi.RateLimit // IPAM_RATE_LIMIT*; nil when off
	managed      string             // IPAM_MANAGED_SETTINGS: settings the deployment owns, as JSON
	managedIAM   string             // IPAM_MANAGED_IAM: identity providers, groups and service accounts the deployment owns
	demo         bool               // IPAM_DEMO: anyone may sign in to a shared read-only account
	mailer       *mail.Mailer       // IPAM_SMTP_*; nil when mail is off
	mfaKey       []byte             // IPAM_MFA_KEY: seals TOTP secrets; nil turns two-factor enrollment off
}

// legacyRole maps the deprecated IPAM_WORKERS (true, false, only) to IPAM_ROLE.
func legacyRole() string {
	switch os.Getenv("IPAM_WORKERS") {
	case "false":
		return "web"
	case "only":
		return "worker"
	}
	return "all"
}

func loadConfig() (config, error) {
	c := config{
		listenAddr:  env("IPAM_LISTEN_ADDR", ":8080"),
		databaseURL: env("IPAM_DATABASE_URL", "postgres://ipam:ipam@localhost:5432/ipam?sslmode=disable"),
		autoMigrate: env("IPAM_AUTO_MIGRATE", "true") == "true",
		role:        env("IPAM_ROLE", legacyRole()),
		publicURL:   env("IPAM_PUBLIC_URL", "http://localhost:8080"),

		adminEmail:   env("IPAM_BOOTSTRAP_ADMIN_EMAIL", "admin@cloudipam.local"),
		adminPass:    os.Getenv("IPAM_BOOTSTRAP_ADMIN_PASSWORD"),
		metricsToken: os.Getenv("IPAM_METRICS_TOKEN"),
		managed:      os.Getenv("IPAM_MANAGED_SETTINGS"),
		managedIAM:   os.Getenv("IPAM_MANAGED_IAM"),
	}
	var err error
	if c.mailer, err = mail.New(mail.Config{
		Host: os.Getenv("IPAM_SMTP_HOST"), Port: os.Getenv("IPAM_SMTP_PORT"), TLS: os.Getenv("IPAM_SMTP_TLS"), From: os.Getenv("IPAM_SMTP_FROM"),
		Username: os.Getenv("IPAM_SMTP_USERNAME"), Password: os.Getenv("IPAM_SMTP_PASSWORD"), URL: c.publicURL,
	}); err != nil {
		return c, err
	}
	switch v := env("IPAM_DEMO", "off"); v {
	case "on", "off":
		c.demo = v == "on"
	default:
		return c, errors.New("IPAM_DEMO must be on or off")
	}
	if k := os.Getenv("IPAM_MFA_KEY"); k != "" {
		if c.mfaKey, err = auth.ParseMFAKey(k); err != nil {
			return c, err
		}
	}
	for _, s := range strings.FieldsFunc(os.Getenv("IPAM_TRUSTED_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				return c, fmt.Errorf("IPAM_TRUSTED_PROXIES: %q is not an address or CIDR", s)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		c.proxies = append(c.proxies, p)
	}
	if env("IPAM_RATE_LIMIT", "on") != "off" {
		rl := &httpapi.RateLimit{}
		var err error
		if rl.Principal, err = httpapi.ParseRate(env("IPAM_RATE_LIMIT_PRINCIPAL", "20/s,100")); err != nil {
			return c, fmt.Errorf("IPAM_RATE_LIMIT_PRINCIPAL: %w", err)
		}
		if rl.IP, err = httpapi.ParseRate(env("IPAM_RATE_LIMIT_IP", "50/s,200")); err != nil {
			return c, fmt.Errorf("IPAM_RATE_LIMIT_IP: %w", err)
		}
		c.rateLimit = rl
	}
	if err := c.logLevel.UnmarshalText([]byte(env("IPAM_LOG_LEVEL", "info"))); err != nil {
		return c, fmt.Errorf("IPAM_LOG_LEVEL: %w", err)
	}
	switch c.role {
	case "all", "web", "worker":
	default:
		return c, errors.New("IPAM_ROLE must be all, web or worker")
	}
	n, err := strconv.Atoi(env("IPAM_DB_MAX_CONNS", "10"))
	if err != nil || n < 1 || n > math.MaxInt32 {
		return c, errors.New("IPAM_DB_MAX_CONNS must be a positive integer")
	}
	c.maxConns = int32(n) //nolint:gosec // n is bounded to MaxInt32 above
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.logLevel})).
		With("service", "cloudipam", "version", version)
	slog.SetDefault(log)

	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "":
		err = serve(cfg, log)
	case "migrate":
		err = runMigrations(cfg, log)
	case "healthcheck":
		err = healthcheck(cfg)
	case "reset-password":
		if len(os.Args) < 3 || len(os.Args) > 4 || (len(os.Args) == 4 && os.Args[3] != "--reset-mfa") {
			err = errors.New("usage: ipamd reset-password <email> [--reset-mfa]")
			break
		}
		err = resetPassword(cfg, log, os.Args[2], len(os.Args) == 4)
	default:
		err = fmt.Errorf("unknown command %q (want: migrate, healthcheck)", cmd)
	}
	if err != nil {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func openPool(ctx context.Context, cfg config) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse IPAM_DATABASE_URL: %w", err)
	}
	pc.MaxConns = cfg.maxConns
	pc.ConnConfig.RuntimeParams["application_name"] = "cloudipam"
	return pgxpool.NewWithConfig(ctx, pc)
}

// waitForDB retries until the database answers, so the service tolerates
// starting before PostgreSQL is ready.
func waitForDB(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		err := pool.Ping(ctx)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("database not reachable: %w", err)
		}
		log.Warn("waiting for database", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func runMigrations(cfg config, log *slog.Logger) error {
	ctx := context.Background()
	pool, err := openPool(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := waitForDB(ctx, pool, log); err != nil {
		return err
	}
	migs, err := migrate.Load(migrations.FS)
	if err != nil {
		return err
	}
	return migrate.Up(ctx, pool, migs, log)
}

func serve(cfg config, log *slog.Logger) error {
	if len(cfg.proxies) == 0 {
		log.Warn("IPAM_TRUSTED_PROXIES is unset: sign-in limits count per email only, so anyone who knows an email can lock that account out; set it when running behind a proxy")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := openPool(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := waitForDB(ctx, pool, log); err != nil {
		return err
	}

	migs, err := migrate.Load(migrations.FS)
	if err != nil {
		return err
	}
	if cfg.autoMigrate {
		if err := migrate.Up(ctx, pool, migs, log); err != nil {
			return err
		}
	}

	webFS, err := fs.Sub(web.FS, "static")
	if err != nil {
		return err
	}

	store := postgres.New(pool)
	m := metrics.New(pool)
	ids := iam.New(store, log.With("component", "iam"), cfg.publicURL)
	ids.SetMailer(cfg.mailer)
	if cfg.mfaKey != nil {
		ids.SetMFAKey(cfg.mfaKey)
	}
	// The API replicas bootstrap; a worker-only replica has no use for the admin.
	if cfg.role != "worker" {
		if err := ids.Bootstrap(ctx, cfg.adminEmail, cfg.adminPass); err != nil {
			return fmt.Errorf("bootstrap super admin: %w", err)
		}
		if cfg.managedIAM != "" {
			if err := ids.ManageIAM(ctx, cfg.managedIAM); err != nil {
				return err
			}
		}
		if err := ids.ManageDemo(ctx, cfg.demo); err != nil {
			return err
		}
		if cfg.demo {
			log.Warn("IPAM_DEMO is on: anyone who can reach this server can read all networks without a password")
		}
	}
	if cfg.role == "web" {
		follower := alerting.NewFollower(store, log.With("component", "alerting"))
		go follower.Run(ctx)
		svc := service.New(store, m, authorizer{ids}, follower)
		svc.SetMailer(cfg.mailer)
		if err := manageSettings(ctx, cfg, svc); err != nil {
			return err
		}
		return listen(ctx, cfg, log, pool, migs, webFS, store, m, ids, svc)
	}
	replica, replicaName := replicaIdentity()
	alerts := alerting.New(store, store, m, log.With("component", "alerting"), strings.TrimRight(cfg.publicURL, "/")+"/v1/alerts",
		replica, replicaName)
	// Only the replica holding the leader lock runs the workers; the others
	// serve the stored evaluation until they take over.
	follower := alerting.NewFollower(store, log.With("component", "alerting"))
	go follower.Run(ctx)
	svc := service.New(store, m, authorizer{ids}, alerting.Latest{Local: alerts, Stored: follower})
	svc.SetMailer(cfg.mailer)
	if err := manageSettings(ctx, cfg, svc); err != nil {
		return err
	}
	alerts.SetEvents(store)
	exporter := logexport.New(store, m, log.With("component", "logexport"), replicaName)
	hooks := webhook.New(store, m, log.With("component", "webhook"))
	hooks.SetMailer(cfg.mailer)
	go leader.Run(ctx, pool, log.With("component", "leader"), func(ctx context.Context) {
		var wg sync.WaitGroup
		wg.Go(func() { alerts.Run(ctx) })
		wg.Go(func() { exporter.Run(ctx) })
		wg.Go(func() { hooks.Run(ctx) })
		wg.Go(func() { housekeeping(ctx, log, ids, svc) })
		wg.Wait()
		m.StandBy()
	})
	return listen(ctx, cfg, log, pool, migs, webFS, store, m, ids, svc)
}

// manageSettings applies IPAM_MANAGED_SETTINGS before anything reads the settings.
func manageSettings(ctx context.Context, cfg config, svc *service.Service) error {
	if cfg.managed == "" {
		return nil
	}
	return svc.ManageSettings(ctx, cfg.managed)
}

// housekeeping purges expired sessions and audit events past retention, hourly.
func housekeeping(ctx context.Context, log *slog.Logger, ids *iam.Service, svc *service.Service) {
	for {
		ids.Housekeeping(ctx)
		if err := svc.RecordCapacityHistory(ctx); err != nil {
			log.Warn("capacity history", "err", err)
		}
		if n, err := svc.PurgeAudit(ctx); err != nil {
			log.Warn("audit retention", "err", err)
		} else if n > 0 {
			log.Info("audit retention purged events", "count", n)
		}
		if err := svc.PurgeImportJobs(ctx); err != nil {
			log.Warn("import reports", "err", err)
		}
		if n, err := svc.PurgeExpiredTrash(ctx); err != nil {
			log.Warn("trash retention", "err", err)
		} else if n > 0 {
			log.Info("trash retention purged entries", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// listen serves the full API, or only the probes and metrics on a
// worker-only replica, until ctx ends.
func listen(ctx context.Context, cfg config, log *slog.Logger, pool *pgxpool.Pool, migs []migrate.Migration, webFS fs.FS,
	store *postgres.Store, m *metrics.Metrics, ids *iam.Service, svc *service.Service) error {
	hc := httpapi.Config{
		Metrics:      m,
		Log:          log,
		Version:      version,
		MetricsToken: cfg.metricsToken,
		Ready: []httpapi.ReadyCheck{
			{Name: "database", Check: store.Ping},
			{Name: "migrations", Check: func(ctx context.Context) error {
				n, err := migrate.Pending(ctx, pool, migs)
				if err == nil && n > 0 {
					err = fmt.Errorf("%d migration(s) pending", n)
				}
				return err
			}},
		},
	}
	handler := httpapi.Probes(hc)
	if cfg.role != "worker" {
		openAPIJSON, err := api.JSON()
		if err != nil {
			return fmt.Errorf("openapi: %w", err)
		}
		hc.Service, hc.IAM, hc.Web = svc, ids, webFS
		hc.OpenAPI, hc.OpenAPIJSON = api.OpenAPI, openAPIJSON
		hc.PublicURL, hc.SecureCookies = cfg.publicURL, strings.HasPrefix(cfg.publicURL, "https://")
		hc.TrustedProxies, hc.RateLimit = cfg.proxies, cfg.rateLimit
		handler = httpapi.New(hc)
	}

	srv := &http.Server{
		Addr:              cfg.listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.listenAddr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	go svc.StopImports() // a running import rolls back while the open requests finish
	defer svc.StopImports()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// healthcheck probes the local /healthz; exit status 0 means healthy.
func healthcheck(cfg config) error {
	addr := cfg.listenAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %d", resp.StatusCode)
	}
	return nil
}

// authorizer adapts the IAM service to the hierarchy service's Authorizer.
type authorizer struct{ *iam.Service }

func (a authorizer) Visibility(ctx context.Context) (service.Visibility, error) {
	acc, err := a.Access(ctx)
	if err != nil {
		return nil, err
	}
	return acc, nil
}

// resetPassword is the break-glass path for a lost local password: it sets
// a random one, revokes the user's sessions and prints the new password.
func resetPassword(cfg config, log *slog.Logger, email string, resetMFA bool) error {
	ctx := context.Background()
	pool, err := openPool(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	repo := postgres.New(pool).Read()
	id, _, _, err := repo.LocalCredentials(ctx, email)
	if err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("no local user %s", email)
	}
	password := auth.RandomString(18)
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := repo.SetPassword(ctx, id, hash); err != nil {
		return err
	}
	if err := repo.RevokeUserSessions(ctx, id); err != nil {
		return err
	}
	if resetMFA {
		if _, err := repo.DeleteMFA(ctx, id); err != nil {
			return err
		}
		log.Warn("two-factor sign-in removed", "email", email, "user_id", id)
	}
	log.Warn("password reset", "email", email, "user_id", id)
	fmt.Printf("new password for %s: %s\n", email, password)
	return nil
}

// replicaIdentity returns a random id for this process, shown to every
// /v1/status caller (not derived from the hostname, so it reveals nothing),
// and the hostname, shown to super admins only.
func replicaIdentity() (id, name string) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		name = "unknown"
	}
	return hex.EncodeToString(b), name
}
