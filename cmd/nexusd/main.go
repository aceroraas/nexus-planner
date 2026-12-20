// nexusd is the Nexus Planner daemon: a small control plane over the local
// opencode server. It owns projects, the planner table, plans, runs and the UI.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nexus/internal/api"
	"nexus/internal/assistant"
	"nexus/internal/config"
	"nexus/internal/jev"
	"nexus/internal/mcpconfig"
	"nexus/internal/opencode"
	"nexus/internal/permissions"
	"nexus/internal/planner"
	"nexus/internal/presence"
	"nexus/internal/runner"
	"nexus/internal/scheduler"
	"nexus/internal/telegram"
	"nexus/internal/vault"
)

func main() {
	cfg := config.Load()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()}))
	slog.SetDefault(logger)

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		logger.Error("data_dir", "err", err)
		os.Exit(1)
	}
	pidPath := filepath.Join(cfg.DataDir, "nexusd.pid")
	pid := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(pidPath, []byte(pid), 0o600); err != nil {
		logger.Warn("pid_file", "err", err)
	}
	defer func() {
		if b, err := os.ReadFile(pidPath); err == nil && string(b) == pid {
			_ = os.Remove(pidPath)
		}
	}()
	store, err := planner.Open(filepath.Join(cfg.DataDir, "nexus.db"))
	if err != nil {
		logger.Error("open planner store", "err", err)
		os.Exit(1)
	}
	defer func() { _ = store.Close() }()
	secVault, err := vault.New(cfg.DataDir)
	if err != nil {
		logger.Error("open vault", "err", err)
		os.Exit(1)
	}
	recovered, rerr := store.FailInterruptedRuns(context.Background())
	if rerr != nil {
		logger.Warn("runs.recovery", "err", rerr)
	} else if recovered > 0 {
		logger.Warn("runs.interrupted", "runs", recovered)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		if _, err := store.PurgeOldTelemetry(ctx, time.Now()); err != nil {
			logger.Warn("telemetry.purge", "err", err)
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := store.PurgeOldTelemetry(context.Background(), time.Now()); err != nil {
					logger.Warn("telemetry.purge", "err", err)
				}
			}
		}
	}()

	oc := opencode.NewManager(opencode.Config{
		URL:      cfg.OpencodeURL,
		Password: cfg.OpencodePassword,
		Port:     cfg.OpencodePort,
		Binary:   cfg.OpencodeBinary,
		Logger:   logger,
	})
	ocErr := oc.Start(ctx)
	if ocErr != nil {
		logger.Warn("opencode.unavailable", "err", ocErr)
	} else {
		defer func() { _ = oc.Stop() }()
	}

	run := runner.New(store, oc.Client(), cfg.DefaultModel, time.Duration(cfg.StepTimeout)*time.Second, logger)
	run.SetSecrets(secVault, cfg.DataDir)
	defer run.Stop()
	sched := scheduler.New(store, run, oc.Client(), logger)
	go func() {
		if err := sched.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("scheduler.stopped", "err", err)
		}
	}()
	presenceTracker := presence.New()
	mcpStore := mcpconfig.NewGlobal()
	jevSvc := jev.NewService(store, secVault, jev.Options{Logger: logger})
	run.SetJev(jevSvc)
	run.SetStrongModel(cfg.JevStrongModel)
	run.SetEconomicModel(cfg.JevEconomicModel)
	// Una sola comprobación cacheada al arrancar; sin key no llama a nadie.
	go jevSvc.Startup(ctx)
	assistantSvc := assistant.New(store, oc.Client(), run, logger)
	assistantSvc.SetMCPManager(mcpStore)
	assistantSvc.SetJev(jevSvc)
	telegramBot := telegram.New(store, assistantSvc, run, logger)
	telegramBot.SetPresence(presenceTracker)
	telegramBot.SetPermissioner(permissions.New(store, oc.Client()))
	assistantSvc.SetNotifier(telegramBot)
	run.SetNotifier(telegramBot.NotifyApproval)
	run.SetOnFinished(telegramBot.NotifyRunFinished)
	run.SetOnStep(telegramBot.NotifyRunStep)
	run.SetOnPermission(telegramBot.NotifyPermission)
	// E8: solo los runs con análisis tipado de Jev disparan el análisis al
	// cierre. Sin Jev (o sin key) el comportamiento sigue siendo manual.
	run.SetOnComplete(func(ctx context.Context, runID string) {
		if run, err := store.GetRun(ctx, runID); err == nil && run.JevAnalysis != nil {
			_ = assistantSvc.AnalyzeRun(ctx, runID)
		}
	})
	go func() {
		if err := telegramBot.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("telegram.stopped", "err", err)
		}
	}()

	srv := api.New(api.Deps{
		Store:     store,
		Presence:  presenceTracker,
		Resolver:  telegramBot,
		MCP:       mcpStore,
		Runner:    run,
		Assistant: assistantSvc,
		Jev:       jevSvc,
		Vault:     secVault,
		OC:        oc,
		WebDir:    cfg.WebDir,
		Addr:      cfg.Addr,
		AuthUser:  cfg.AuthUser,
		AuthPass:  cfg.AuthPassword,
		Logger:    logger,
		Quit:      stop,
	})

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	logger.Info("nexusd.started", "addr", cfg.Addr, "data", cfg.DataDir, "web", cfg.WebDir)
	select {
	case <-ctx.Done():
	case err := <-errCh:
		logger.Error("http.server", "err", err)
		stop()
	}

	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		logger.Warn("http.shutdown", "err", err)
	}
	logger.Info("nexusd.stopped")
}

func logLevel() slog.Level {
	switch strings.ToLower(os.Getenv("NEXUS_LOG_LEVEL")) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
