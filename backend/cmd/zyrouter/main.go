package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/urfave/cli/v2"

	"zyrouter/backend/internal/antigravitybot"
	"zyrouter/backend/internal/antigravityquota"
	"zyrouter/backend/internal/auditlog"
	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/config"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/shutdown"
	"zyrouter/backend/internal/telegram"
	"zyrouter/backend/internal/updater"
	"zyrouter/backend/internal/proxy/executor"
)

func main() {
	app := &cli.App{
		Name:  "zyrouter",
		Usage: "Zyrouter AI API Proxy Gateway with Granular Access Governance & Token Savers",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "rtk",
				Value: os.Getenv("RTK_ENABLED") != "false",
				Usage: "enable RTK input compression (env: RTK_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "caveman",
				Value: os.Getenv("CAVEMAN_ENABLED") == "true",
				Usage: "enable Caveman terse output style (env: CAVEMAN_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "ponytail",
				Value: os.Getenv("PONYTAIL_ENABLED") == "true",
				Usage: "enable Ponytail lazy dev code style (env: PONYTAIL_ENABLED)",
			},
			&cli.BoolFlag{
				Name:  "auto-update",
				Value: os.Getenv("AUTO_UPDATE") == "true",
				Usage: "automatically download and install updates if available (env: AUTO_UPDATE)",
			},
			&cli.BoolFlag{
				Name:  "no-injection-guard",
				Value: os.Getenv("INJECTION_GUARD_DISABLED") == "true",
				Usage: "disable the prompt-injection detector (on by default; env: INJECTION_GUARD_DISABLED)",
			},
		},
		Commands: []*cli.Command{
			{
				Name:  "version",
				Usage: "Display version details and check for updates",
				Action: func(cCtx *cli.Context) error {
					info, err := updater.CheckUpdate(cCtx.Context)
					if err != nil {
						fmt.Printf("9router-go version %s (%s/%s)\nUpdate check failed: %v\n", updater.CurrentVersion, runtime.GOOS, runtime.GOARCH, err)
						return nil
					}
					fmt.Printf("9router-go version %s (%s/%s)\n", info.CurrentVersion, info.OS, info.Arch)
					fmt.Printf("Latest version: %s\n", info.LatestVersion)
					if info.HasUpdate {
						fmt.Printf("\n🚀 NEW UPDATE AVAILABLE! (%s)\nNotes: %s\nRun '9router-go update' to install.\n", info.LatestVersion, info.ReleaseNotes)
					} else {
						fmt.Println("App is up to date.")
					}
					return nil
				},
			},
			{
				Name:  "update",
				Usage: "Check and perform self-update to the latest version",
				Action: func(cCtx *cli.Context) error {
					fmt.Printf("Checking for updates (current: %s)...\n", updater.CurrentVersion)
					info, err := updater.CheckUpdate(cCtx.Context)
					if err != nil {
						return fmt.Errorf("update check failed: %w", err)
					}
					if !info.HasUpdate {
						fmt.Printf("9router-go is already on the latest version (%s).\n", info.CurrentVersion)
						return nil
					}
					fmt.Printf("Downloading update v%s...\n", info.LatestVersion)
					if err := updater.PerformSelfUpdate(info.DownloadURL); err != nil {
						return fmt.Errorf("update failed: %w", err)
					}
					fmt.Println("✅ 9router-go updated successfully!")
					return nil
				},
			},
		},
		Action: runServer,
	}

	if err := app.Run(os.Args); err != nil {
		log.Fatal(err)
	}
}

func runServer(cCtx *cli.Context) error {
	if logPath := os.Getenv("LOG_FILE"); logPath != "" {
		logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err == nil {
			log.SetOutput(logFile)
			defer logFile.Close()
		} else {
			log.Printf("[config] warning: cannot open LOG_FILE=%s, using stderr: %v", logPath, err)
		}
	}

	cfg := config.LoadConfig()
	providers.ConfigureEnabled(cfg.EnabledProviders)

	if err := db.InitGlobalDatabase(cfg.DatabasePath); err != nil {
		return fmt.Errorf("database init: %w", err)
	}

	conn, err := db.GetConnection()
	if err != nil {
		return fmt.Errorf("database connect: %w", err)
	}
	defer conn.Close()

	repo := db.NewRepo(conn)
	authlog.Init(repo)
	if settings, sErr := repo.GetSettings(); sErr == nil && settings != nil && settings.Password == nil && cfg.InitialPassword != "" {
		hash := auth.HashPassword(cfg.InitialPassword)
		settings.Password = &hash
		if err := repo.UpdateSettingsData(settings); err != nil {
			return fmt.Errorf("initialize dashboard password: %w", err)
		}
		log.Printf("[config] initialized dashboard password from INITIAL_PASSWORD")
	}
	auth.InitSessionStore(repo)
	auditlog.InitGlobalLogger("")
	ts := handlers.NewTokenSaverConfig(cCtx.Bool("rtk"), cCtx.Bool("caveman"), cCtx.Bool("ponytail"))
	if settings, sErr := repo.GetSettings(); sErr == nil && settings != nil {
		rtk := settings.RTKEnabled
		if cCtx.IsSet("rtk") {
			rtk = cCtx.Bool("rtk")
		}
		caveman := settings.CavemanEnabled
		if cCtx.IsSet("caveman") {
			caveman = cCtx.Bool("caveman")
		}
		ponytail := settings.PonytailEnabled
		if cCtx.IsSet("ponytail") {
			ponytail = cCtx.Bool("ponytail")
		}
		ts.SetAll(rtk, caveman, ponytail)
		ts.SetCaveman(caveman, settings.CavemanLevel)
		ts.SetPonytail(ponytail, settings.PonytailLevel)
	}
	ts.SetInjectionGuard(!cCtx.Bool("no-injection-guard"))
	log.Printf("[config] token savers — rtk=%v caveman=%v (%s) ponytail=%v (%s)", ts.RTKEnabled(), ts.CavemanEnabled(), ts.CavemanLevel(), ts.PonytailEnabled(), ts.PonytailLevel())
	log.Printf("[config] prompt-injection guard enabled=%v", ts.InjectionGuardEnabled())

	updater.StartBackgroundCheck(cCtx.Bool("auto-update"))

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.MaxBody(middleware.DefaultMaxBodySize))
	r.Use(chiMiddleware.Recoverer)

	r.Use(middleware.RequestLogger)

	handlers.SetupServerRouter(r, repo, ts)
	mountFrontend(r)

	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))
	log.Printf("Zyrouter Engine (%s) starting on port %d", updater.CurrentVersion, cfg.Port)

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	server := &http.Server{
		Addr:    addr,
		Handler: r,
	}

	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	fmt.Fprintf(os.Stdout, "\n  🚀 Zyrouter AI Gateway (%s) listening on %s\n\n", updater.CurrentVersion, addr)
	botCtx, botCancel := context.WithCancel(context.Background())
	defer botCancel()
	go executor.StartEmbeddedDaemon(botCtx)
	defer botCancel()
	if cfg.TelegramBotToken != "" && cfg.TelegramPollingEnabled {
		tgBot := telegram.NewBotService(repo, cfg.TelegramBotToken, cfg.TelegramBotUsername)
		go tgBot.Start(botCtx)
	}

	if cfg.TelegramQuotaBotToken != "" {
		allowedIDs := cfg.TelegramQuotaAllowedUserIDs
		if allowedIDs == "" {
			allowedIDs = "6276972957"
		}
		if allowedUsers, err := antigravitybot.ParseAllowedUserIDs(allowedIDs); err == nil {
			quotaService := antigravityquota.NewService(repo)
			qBot := antigravitybot.New(cfg.TelegramQuotaBotToken, allowedUsers, quotaService)
			log.Printf("[antigravity] starting embedded quota bot...")
			go func() {
				if err := qBot.Run(botCtx); err != nil && botCtx.Err() == nil {
					log.Printf("[antigravity] quota bot error: %v", err)
				}
			}()
		} else {
			log.Printf("[antigravity] warning: invalid TELEGRAM_QUOTA_ALLOWED_USER_IDS: %v", err)
		}
	}

	<-signals // first signal → begin graceful shutdown
	fmt.Fprintln(os.Stdout, "\n  Shutting down...")
	botCancel()

	// Signal in-flight SSE streams to end promptly: the stall reader closes each
	// upstream body, handlers emit a final [DONE], and Shutdown completes well
	// within its deadline instead of waiting out the full timeout.
	shutdown.Cancel()
	executor.StopEmbeddedDaemon()

	// A second signal force-quits immediately (e.g. a stream stuck mid-drain).
	go func() {
		<-signals
		fmt.Fprintln(os.Stdout, "\n  Force quitting...")
		os.Exit(1)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		// Log instead of Fatalf so the deferred conn.Close()/logFile.Close()
		// still run; SQLite WAL recovers any straggler on next open.
		log.Printf("Server shutdown did not complete in time: %v", err)
	} else {
		log.Println("Server stopped gracefully")
	}
	authlog.Shutdown()
	return nil
}

// mountFrontend serves the static dashboard from the Go process so browser
// requests and API requests share one origin (and no CORS shim is needed).
func mountFrontend(r chi.Router) {
	frontendDir := os.Getenv("FRONTEND_DIR")
	if frontendDir == "" {
		candidates := []string{
			filepath.Join("..", "frontend"),
			filepath.Join("zyrouter", "frontend"),
			filepath.Join("frontend"),
		}
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			candidates = append(candidates,
				filepath.Join(exeDir, "..", "frontend"),
				filepath.Join(exeDir, "frontend"),
				filepath.Join(exeDir, "..", "..", "frontend"),
			)
		}
		for _, c := range candidates {
			if _, err := os.Stat(filepath.Join(c, "index.html")); err == nil {
				frontendDir = c
				break
			}
		}
	}
	if frontendDir == "" {
		frontendDir = filepath.Join("..", "frontend")
	}
	if _, err := os.Stat(filepath.Join(frontendDir, "index.html")); err != nil {
		log.Printf("[frontend] dashboard not mounted: %v", err)
		return
	}
	log.Printf("[frontend] serving static dashboard from %s", frontendDir)
	fileServer := http.FileServer(http.Dir(frontendDir))
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, ".js") || strings.HasSuffix(req.URL.Path, ".css") {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		} else {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		fileServer.ServeHTTP(w, req)
	})
}
