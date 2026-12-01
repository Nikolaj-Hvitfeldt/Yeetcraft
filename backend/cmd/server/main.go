package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/go-chi/chi/v5"
	"github.com/joho/godotenv"

	"yeetcraft/backend/internal/config"
	"yeetcraft/backend/internal/database"
	"yeetcraft/backend/internal/handler"
	appmiddleware "yeetcraft/backend/internal/middleware"
	"yeetcraft/backend/internal/repository"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run wires the API and serves it until SIGINT/SIGTERM. It returns instead of
// exiting so deferred cleanup (the database pool) runs after a graceful shutdown.
func run() error {
	_ = godotenv.Load()

	appConfig := config.Load()

	databasePool, err := database.NewPool(context.Background(), appConfig.Database)
	if err != nil {
		return fmt.Errorf("database connection failed: %w", err)
	}
	if databasePool != nil {
		defer databasePool.Close()
		log.Printf("connected to database")
	} else {
		log.Printf("database not configured, API requests will return errors")
	}

	statsRepository := repository.NewStatsRepository(databasePool)
	playersRepository := repository.NewPlayersRepository(databasePool)
	ingestRepository := repository.NewIngestRepository(databasePool)
	correctionsRepository := repository.NewCorrectionsRepository(databasePool)
	healthHandler := handler.NewHealthHandler()
	statsHandler := handler.NewStatsHandler(statsRepository)
	playersHandler := handler.NewPlayersHandler(playersRepository)
	companionIngestHandler := handler.NewCompanionIngestHandler(ingestRepository)
	correctionsHandler := handler.NewCorrectionsHandler(correctionsRepository)
	reviewHandler := handler.NewReviewHandler(repository.NewReviewRepository(databasePool))
	publicEventsHandler := handler.NewPublicEventsHandler(repository.NewPublicEventsRepository(databasePool))

	router := chi.NewRouter()
	router.Use(appmiddleware.RecoverJSON)
	router.Use(appmiddleware.CORS)
	router.NotFound(handler.NotFound)

	router.Get("/api/health", healthHandler.Get)
	router.Get("/api/players", playersHandler.List)
	router.Get("/api/players/by-slug/{playerSlug}/stats", statsHandler.PlayerStatsBySlug)
	router.Get("/api/players/{playerId}/stats", statsHandler.PlayerStats)
	router.Get("/api/seasons", statsHandler.Seasons)
	router.Get("/api/seasons/leaders", statsHandler.SeasonLeaders)
	router.Get("/api/seasons/current/dungeons", statsHandler.CurrentSeasonDungeons)
	router.Get("/api/seasons/{seasonId}/dungeons/{dungeonId}/leaderboard", statsHandler.DungeonLeaderboard)

	// Public event views (Phase 7): GUID-free, never ignored events or held uploads.
	handler.RegisterPublicEventRoutes(router, publicEventsHandler)

	writeRouter := router.With(appmiddleware.APIKey(appConfig.APIKey))
	writeRouter.Patch("/api/stats/batch", statsHandler.SetStatsBatch)
	writeRouter.Post("/api/death-events/{eventId}/corrections", correctionsHandler.Create)

	// Editor-only review routes (Phase 5): reads included, since they expose GUIDs
	// and correction audit. Same API_KEY as browser writes.
	handler.RegisterReviewRoutes(writeRouter, reviewHandler)

	// Companion ingest: separate COMPANION_API_KEY (never API_KEY), route-level rate limit.
	companionRateLimiter := appmiddleware.NewCompanionRateLimiter(
		appConfig.Companion.RateLimitPerMinute,
		appConfig.Companion.RateLimitBurst,
	)
	// Auth runs before the limiter so unauthenticated traffic cannot drain the shared
	// bucket (behind a proxy every caller has the same peer address).
	appmiddleware.RegisterCompanionIngestRoute(
		router,
		appConfig.CompanionAPIKey,
		companionRateLimiter,
		companionIngestHandler.IngestDeathsBatch,
	)
	if !appmiddleware.APIKeyUsable(appConfig.CompanionAPIKey) {
		log.Printf("COMPANION_API_KEY missing or shorter than %d characters; companion ingest returns 503", appmiddleware.MinAPIKeyLength)
	}

	if !appmiddleware.APIKeyUsable(appConfig.APIKey) {
		log.Printf("API_KEY missing or shorter than %d characters; browser writes and review routes return 503", appmiddleware.MinAPIKeyLength)
	}

	serverAddress := appConfig.Server.Address()
	listener, err := net.Listen("tcp", serverAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", serverAddress, err)
	}

	shutdownContext, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	log.Printf("starting server on %s", serverAddress)
	if err := serve(shutdownContext, newHTTPServer(serverAddress, router), listener, serverShutdownTimeout); err != nil {
		return fmt.Errorf("server stopped: %w", err)
	}
	log.Printf("server shut down")

	return nil
}
