package main

import (
	"context"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/joho/godotenv"

	"yeetcraft/backend/internal/config"
	"yeetcraft/backend/internal/database"
	"yeetcraft/backend/internal/handler"
	appmiddleware "yeetcraft/backend/internal/middleware"
	"yeetcraft/backend/internal/repository"
)

func main() {
	_ = godotenv.Load()

	appConfig := config.Load()

	databasePool, err := database.NewPool(context.Background(), appConfig.Database)
	if err != nil {
		log.Fatalf("database connection failed: %v", err)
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
	if !appmiddleware.CompanionAPIKeyUsable(appConfig.CompanionAPIKey) {
		log.Printf("COMPANION_API_KEY missing or shorter than %d characters; companion ingest returns 503", appmiddleware.MinCompanionAPIKeyLength)
	}

	serverAddress := appConfig.Server.Address()
	log.Printf("starting server on %s", serverAddress)
	if err := http.ListenAndServe(serverAddress, router); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}
