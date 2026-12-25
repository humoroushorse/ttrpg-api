package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	authmiddleware "github.com/humoroushorse/go_auth/pkg/auth/middleware"
	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/bus"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/campaigns"
	"github.com/humoroushorse/go_dnd/internal/catalog"
	"github.com/humoroushorse/go_dnd/internal/characters"
	"github.com/humoroushorse/go_dnd/internal/entities"
	"github.com/humoroushorse/go_dnd/internal/handlers"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/identity"
	"github.com/humoroushorse/go_dnd/internal/middleware"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	repoUsers "github.com/humoroushorse/go_dnd/internal/repository/users"
	svcUsers "github.com/humoroushorse/go_dnd/internal/service/users"
	"github.com/humoroushorse/go_dnd/internal/sources"
	"github.com/humoroushorse/go_dnd/internal/spelllists"
	"github.com/humoroushorse/go_dnd/internal/spells"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/config"
	"github.com/humoroushorse/go_dnd/pkg/logging"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

//go:embed swagger-ui/*
var swaggerUI embed.FS

// server wires all handlers and implements api.ServerInterface. Feature handlers are embedded, so
// their route methods implement the interface directly.
type server struct {
	*sources.SourceRoutes
	*spells.SpellRoutes
	*entities.Routes
	*spelllists.SpellListRoutes
	*campaigns.CampaignRoutes
	*characters.CharacterRoutes
	*tabletop.TableRoutes
	*playlog.LogRoutes
	users  *handlers.UserHandler
	master *pgxpool.Pool
}

func (s *server) GetUser(w http.ResponseWriter, r *http.Request, id openapi_types.UUID) {
	s.users.GetUser(w, r, id)
}
func (s *server) UpdateUser(w http.ResponseWriter, r *http.Request, id openapi_types.UUID) {
	s.users.UpdateUser(w, r, id)
}
func (s *server) HealthLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}
func (s *server) HealthReady(w http.ResponseWriter, r *http.Request) {
	if err := s.master.Ping(r.Context()); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"not ready","error":"database unhealthy"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ready"}`))
}

func main() {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		os.Exit(1)
	}

	logger := logging.NewLogger(cfg.Logging)
	logger.Info("starting dnd service", slog.Int("port", cfg.Server.Port))

	masterPool, err := newPool(context.Background(), cfg.Database.MasterURL)
	if err != nil {
		logger.Error("failed to connect to master db", "error", err)
		os.Exit(1)
	}
	defer masterPool.Close()

	replicaPool, err := newPool(context.Background(), cfg.Database.ReplicaURL)
	if err != nil {
		logger.Error("failed to connect to replica db", "error", err)
		os.Exit(1)
	}
	defer replicaPool.Close()

	if err := masterPool.Ping(context.Background()); err != nil {
		logger.Error("master db ping failed", "error", err)
		os.Exit(1)
	}
	if err := replicaPool.Ping(context.Background()); err != nil {
		logger.Error("replica db ping failed", "error", err)
		os.Exit(1)
	}

	userRepo := repoUsers.NewRepository(masterPool, replicaPool)

	// the tabletop: core NATS carries table events between pods (DECISIONS.md, "Many go_dnd pods from
	// the start"). The pod starts even with NATS down; tables then catch up through the hub's check.
	background, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	messages, err := bus.NewNATS(cfg.NATS, logger)
	if err != nil {
		logger.Error("failed to set up nats", "error", err)
		os.Exit(1)
	}
	defer messages.Close()
	hub := tabletop.NewHub(messages, tabletop.NewLogReader(masterPool), logger)
	go hub.Check(background, cfg.Tabletop.CheckInterval)
	go tabletop.RunDailyJobs(background, masterPool, logger, cfg.Tabletop)
	table := tabletop.NewTable(hub)

	userIDs := identity.NewResolver(masterPool)
	catalogHandler := catalog.NewHandler(masterPool, replicaPool, userIDs)
	// a campaign's own events (group inventory), apart from its table's
	feed := campaignfeed.New(messages, logger)
	// the campaign's log: chat and play, on the same feed, each entry to its audience
	campaignLog := playlog.NewPublisher(feed)
	table.SetCampaignLog(feed, campaignLog)
	go playlog.RunDailyTrim(background, masterPool, logger, cfg.CampaignLog)
	characterRoutes := characters.NewRoutes(masterPool, replicaPool, userIDs, table, feed)
	// the table shows sheet numbers (AC, maximum hit points); the characters package computes them
	table.SetCharacterStats(characterRoutes.TableStats)
	table.SetCharacterSpells(characterRoutes.TableSpells)
	// rolls from a sheet (attacks, damage, saves, checks, skills), at the table and on the sheet page
	table.SetSheetRolls(characterRoutes.BuildRoll)
	logRoutes := playlog.NewRoutes(masterPool, replicaPool, userIDs, campaignLog)
	logRoutes.SetSheetRolls(characterRoutes.BuildRoll)
	// a sheet roll that uses up an effect (a Bardic Inspiration die) removes it as the table does
	logRoutes.SetEffectSpender(table)
	// initiative rolled from a sheet goes to the fight waiting for it, as the table's initiative.roll
	logRoutes.SetInitiativeRoller(table)
	srv := &server{
		SourceRoutes:    sources.NewRoutes(masterPool, replicaPool, userIDs),
		SpellRoutes:     spells.NewRoutes(catalogHandler),
		Routes:          entities.NewRoutes(catalogHandler),
		SpellListRoutes: spelllists.NewRoutes(masterPool, replicaPool, userIDs),
		CampaignRoutes:  campaigns.NewRoutes(masterPool, replicaPool, userIDs, table),
		CharacterRoutes: characterRoutes,
		TableRoutes:     tabletop.NewRoutes(masterPool, replicaPool, userIDs, table, cfg.Tabletop),
		LogRoutes:       logRoutes,
		users:           handlers.NewUserHandler(svcUsers.NewService(userRepo)),
		master:          masterPool,
	}

	jwtValidator := authmiddleware.NewJWTValidator(authmiddleware.JWTConfig{
		KeycloakURL: cfg.Auth.KeycloakURL,
		Realm:       cfg.Auth.Realm,
		ClientID:    cfg.Auth.ClientID,
	})

	optionalAuthMW := middleware.OptionalAuthMiddleware(jwtValidator, logger)

	chiRouter := api.HandlerWithOptions(srv, api.ChiServerOptions{
		BaseURL: "",
		// a path or query param that doesn't parse (an id that isn't a uuid) is a 422, as in py_dnd
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			httpx.WriteError(w, r, httpx.Unprocessable("%v", err))
		},
		Middlewares: []api.MiddlewareFunc{
			func(next http.Handler) http.Handler {
				return middleware.LoggingMiddleware(next)
			},
			func(next http.Handler) http.Handler {
				return middleware.CORSMiddleware(next)
			},
			func(next http.Handler) http.Handler {
				return middleware.RecoveryMiddleware(next)
			},
			func(next http.Handler) http.Handler {
				return optionalAuthMW(next)
			},
		},
	})

	// Auth proxy
	authServiceURL, err := url.Parse(cfg.Auth.ServiceURL)
	if err != nil {
		logger.Error("invalid auth service URL", "error", err)
		os.Exit(1)
	}
	authProxy := httputil.NewSingleHostReverseProxy(authServiceURL)
	authProxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		logger.Error("auth proxy error", "error", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"auth_service_unavailable"}`))
	}

	mux := http.NewServeMux()

	// Metrics
	mux.Handle("/metrics", promhttp.Handler())

	// OpenAPI spec
	mux.HandleFunc("/api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "api/openapi/combined-with-auth.yaml")
	})

	// Swagger UI → /docs/
	swaggerFS, err := fs.Sub(swaggerUI, "swagger-ui")
	if err != nil {
		logger.Error("failed to load swagger UI", "error", err)
	} else {
		mux.Handle("/docs/", http.StripPrefix("/docs/", http.FileServer(http.FS(swaggerFS))))
	}

	// Root info endpoint — also delegates all unmatched routes to chi router
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"name":"TTRPG D&D API","version":"1.0.0","docs_url":"http://localhost:%d/docs/","openapi_url":"http://localhost:%d/api/openapi.yaml","health":{"live":"/health/live","ready":"/health/ready"}}`,
				cfg.Server.Port, cfg.Server.Port)
			return
		}
		chiRouter.ServeHTTP(w, r)
	})

	// Auth proxy — no JWT required, go_auth handles its own auth
	mux.Handle("/api/v1/auth/", http.StripPrefix("/api/v1", authProxy))
	mux.Handle("/auth/", authProxy)

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.Server.ReadTimeout,
		// table streams clear both deadlines for themselves (internal/tabletop/stream.go)
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  2 * time.Minute,
	}
	// Shutdown waits for requests to finish, and a table stream never would: close them first. The
	// tabs reconnect to another pod with Last-Event-ID and lose nothing.
	httpServer.RegisterOnShutdown(hub.Close)

	go func() {
		logger.Info("server listening",
			slog.String("addr", addr),
			slog.String("docs", fmt.Sprintf("http://localhost:%d/docs/", cfg.Server.Port)),
			slog.String("openapi_spec", fmt.Sprintf("http://localhost:%d/api/openapi.yaml", cfg.Server.Port)),
		)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Error("shutdown error", "error", err)
	}
	logger.Info("server exited")
}

// newPool connects with the session settings the queries rely on: UTC, so timestamps in the
// JSON Postgres builds come out the same everywhere.
func newPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	poolConfig.ConnConfig.RuntimeParams["timezone"] = "UTC"
	return pgxpool.NewWithConfig(ctx, poolConfig)
}
