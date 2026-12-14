package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"aihub/internal/admin"
	"aihub/internal/breaker"
	"aihub/internal/config"
	"aihub/internal/cryptox"
	"aihub/internal/gateway"
	"aihub/internal/mail"
	"aihub/internal/ratelimit"
	"aihub/internal/store"
	"aihub/internal/usage"
	"aihub/internal/version"
	"aihub/internal/webui"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "admin" {
		if err := adminCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	configPath := flag.String("config", "config.yaml", "config file")
	flag.Parse()
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	log := newLogger(cfg)
	if cfg.Usage.StoreContent {
		log.Warn("store_content is reserved and ignored in this version")
	}
	box, err := cryptox.New(cfg.Security.MasterKey)
	if err != nil {
		log.Error("master key", "err", err)
		os.Exit(1)
	}
	ctx := context.Background()
	pg, err := store.NewPG(ctx, cfg.Database.DSN, box)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pg.Close()
	if err := pg.Migrate(ctx); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	if n, err := pg.BackfillProviderSlugs(ctx); err != nil {
		log.Warn("backfill provider slugs", "err", err)
	} else if n > 0 {
		log.Info("backfilled provider slugs", "providers", n)
	}
	if n, err := pg.BackfillCatalogCosts(ctx); err != nil {
		log.Warn("backfill catalog costs", "err", err)
	} else if n > 0 {
		log.Info("backfilled catalog costs", "models", n)
	}
	if n, err := pg.BackfillPlaceholderSellPrices(ctx); err != nil {
		log.Warn("backfill placeholder sell prices", "err", err)
	} else if n > 0 {
		log.Info("backfilled placeholder sell prices", "models", n)
	}
	if n, err := pg.BackfillCNYCatalogPrices(ctx); err != nil {
		log.Warn("backfill cny catalog prices", "err", err)
	} else if n > 0 {
		log.Info("backfilled cny catalog prices", "rows", n)
	}
	if diffs, err := pg.ListModelMigrationDiffs(ctx); err != nil {
		log.Error("model migration diffs", "err", err)
	} else {
		for _, d := range diffs {
			log.Warn("model kept unsplit", "model_id", d.ModelID, "alias", d.Alias, "reason", d.Reason, "routes", string(d.Routes))
		}
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:         cfg.Redis.Addr,
		Password:     cfg.Redis.Password,
		DB:           cfg.Redis.DB,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		PoolTimeout:  2 * time.Second,
	})
	defer rdb.Close()

	rec := usage.NewRecorder(pg, cfg.Usage.QueueSize, cfg.Usage.BatchSize, cfg.Usage.FlushInterval, log)
	lim := ratelimit.New(rdb, cfg.Redis.Prefix, cfg.RateLimit.Window, cfg.RateLimit.TPMTTL, cfg.Redis.ConcurrencyTTL, log)
	br := breaker.New(rdb, cfg.Redis.Prefix, cfg.Breaker.FailureThreshold, cfg.Breaker.Cooldown, cfg.Breaker.StateTTL, log)
	gw := gateway.New(pg, lim, br, rec, pingFunc(func(ctx context.Context) error {
		return rdb.Ping(ctx).Err()
	}), log, cfg.Proxy.KeepaliveInterval, cfg.CatalogCacheTTL, cfg.Server.MaxBodyBytes, cfg.Proxy.ForwardMockHeaders)
	gw.SetLimitsCache(cfg.RateLimit.ConfigCacheTTL)
	gw.SetBodyReadTimeout(cfg.Server.BodyReadTimeout)
	gw.SetPayloadCapture(cfg.Observability.PayloadMode, cfg.Observability.PayloadMaxBytes)
	store.SetPayloadRetentionDays(cfg.Observability.PayloadRetentionDays)
	admLimits := cfg.RateLimit
	adm := admin.New(pg, cfg.Security.CookieSecret, cfg.Server.PublicBaseURL, version.Version, func(ctx context.Context) error {
		return rdb.Ping(ctx).Err()
	}, gw)
	adm.SetObserve(lim, admLimits.RemainGreen, admLimits.RemainYellow, "trace_messages.yaml")
	adm.SetBreaker(br)
	adm.SetEmailLogin(rdb, cfg.Redis.Prefix, mail.NewSES(mail.SESConfig{
		SecretID:   cfg.Email.SESSecretID,
		SecretKey:  cfg.Email.SESSecretKey,
		Region:     cfg.Email.SESRegion,
		FromEmail:  cfg.Email.SESFromEmail,
		FromName:   cfg.Email.SESFromName,
		TemplateID: cfg.Email.SESTemplateID,
	}), admin.EmailLoginConfig{
		ExpireMinutes:    cfg.Email.CodeExpireMinutes,
		RateLimitSeconds: cfg.Email.CodeRateLimitSeconds,
		MaxPerHour:       cfg.Email.CodeMaxPerHour,
		MaxAttempts:      cfg.Email.CodeMaxAttempts,
	})

	r := chi.NewRouter()
	gw.Routes(r)
	r.Route("/admin/api", func(r chi.Router) { adm.Routes(r) })
	r.Handle("/*", webui.SPA(webui.FS()))

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           r,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Server.Addr)
		errCh <- srv.ListenAndServe()
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			os.Exit(1)
		}
	case <-sig:
		log.Info("shutting down")
	}
	shCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shCtx); err != nil {
		log.Error("shutdown", "err", err)
	}
	if err := rec.Shutdown(shCtx); err != nil {
		log.Error("usage flush", "err", err)
	}
}

func adminCmd(args []string) error {
	if len(args) == 0 || args[0] != "create-user" {
		return errors.New("usage: gateway admin create-user -username admin -password ...")
	}
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	configPath := fs.String("config", "config.yaml", "config file")
	username := fs.String("username", "", "username")
	password := fs.String("password", "", "password")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *username == "" || *password == "" {
		return errors.New("username and password are required")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	box, err := cryptox.New(cfg.Security.MasterKey)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pg, err := store.NewPG(ctx, cfg.Database.DSN, box)
	if err != nil {
		return err
	}
	defer pg.Close()
	if err := pg.Migrate(ctx); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(*password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := pg.CreateAdmin(ctx, *username, string(hash)); err != nil {
		return err
	}
	fmt.Printf("admin user %s ready\n", *username)
	return nil
}

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

func newLogger(cfg config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch cfg.Log.Level {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.Log.Format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
