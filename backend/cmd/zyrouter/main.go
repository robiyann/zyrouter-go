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

	"zyrouter/backend/internal/auth"
	"zyrouter/backend/internal/authlog"
	"zyrouter/backend/internal/config"
	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers"
	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/providers"
	"zyrouter/backend/internal/shutdown"
	"zyrouter/backend/internal/updater"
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
						fmt.Printf("zyrouter version %s (%s/%s)\nUpdate check failed: %v\n", updater.CurrentVersion, runtime.GOOS, runtime.GOARCH, err)
						return nil
					}
					fmt.Printf("zyrouter version %s (%s/%s)\n", info.CurrentVersion, info.OS, info.Arch)
					fmt.Printf("Latest version: %s\n", info.LatestVersion)
					if info.HasUpdate {
						fmt.Printf("\nNEW UPDATE AVAILABLE! (%s)\nNotes: %s\nRun 'zyrouter update' to install.\n", info.LatestVersion, info.ReleaseNotes)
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
						fmt.Printf("zyrouter is already on the latest version (%s).\n", info.CurrentVersion)
						return nil
					}
					fmt.Printf("Downloading update v%s...\n", info.LatestVersion)
					if err := updater.PerformSelfUpdate(info.DownloadURL); err != nil {
						return fmt.Errorf("update failed: %w", err)
					}
					fmt.Println("zyrouter updated successfully!")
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
	settings, sErr := repo.GetSettings()
	if sErr == nil && settings != nil && settings.Password == nil && cfg.InitialPassword != "" {
		hash := auth.HashPassword(cfg.InitialPassword)
		settings.Password = &hash
		if err := repo.UpdateSettingsData(settings); err != nil {
			return fmt.Errorf("initialize dashboard password: %w", err)
		}
		log.Printf("[config] initialized dashboard password from INITIAL_PASSWORD")
	}
	auth.InitSessionStore(repo)
	ts := handlers.NewTokenSaverConfig(cCtx.Bool("rtk"), cCtx.Bool("caveman"), cCtx.Bool("ponytail"))
	if sErr == nil && settings != nil {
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

	retentionCtx, stopRetention := context.WithCancel(context.Background())
	defer stopRetention()
	go repo.RunUsageRetention(retentionCtx)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(chiMiddleware.Compress(5))
	r.Use(middleware.MaxBody(middleware.DefaultMaxBodySize))
	r.Use(chiMiddleware.Recoverer)

	r.Use(middleware.RequestLogger)

	adminH := handlers.SetupServerRouter(r, repo, ts)
	go adminH.RunModelLimitRefresh(retentionCtx)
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

	fmt.Fprintf(os.Stdout, "\n  Zyrouter AI Gateway (%s) listening on %s\n\n", updater.CurrentVersion, addr)

	<-signals // first signal → begin graceful shutdown
	fmt.Fprintln(os.Stdout, "\n  Shutting down...")

	// Signal in-flight SSE streams to end promptly: the stall reader closes each
	// upstream body, handlers emit a final [DONE], and Shutdown completes well
	// within its deadline instead of waiting out the full timeout.
	shutdown.Cancel()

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
	shutdown.RunExit()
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
		p := filepath.ToSlash(filepath.Clean("/" + req.URL.Path))
		// Reject dotfiles and directory listings (except root index.html).
		for _, seg := range strings.Split(p, "/") {
			if strings.HasPrefix(seg, ".") && seg != "" {
				http.NotFound(w, req)
				return
			}
		}
		if p != "/" {
			target := filepath.Join(frontendDir, filepath.FromSlash(strings.TrimPrefix(p, "/")))
			if fi, err := os.Stat(target); err == nil && fi.IsDir() {
				if _, idxErr := os.Stat(filepath.Join(target, "index.html")); idxErr != nil {
					http.NotFound(w, req)
					return
				}
			}
		}
		switch {
		case strings.HasPrefix(p, "/vendor/") || strings.HasPrefix(p, "/assets/"):
			w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
		case (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")) && req.URL.Query().Get("v") != "":
			w.Header().Set("Cache-Control", "public, max-age=86400")
		default:
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		fileServer.ServeHTTP(w, req)
	})
}
