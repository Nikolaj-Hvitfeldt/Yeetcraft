package main

import (
	"context"
	"log"
	"net/http"
	"strings"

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

	// Companion ingest: separate COMPANION_API_KEY (never API_KEY), route-level rate limit.
	companionRateLimiter := appmiddleware.NewCompanionRateLimiter(
		appConfig.Companion.RateLimitPerMinute,
		appConfig.Companion.RateLimitBurst,
	)
	companionRouter := router.With(
		// Auth first: unauthenticated traffic is rejected before it can drain the
		// shared bucket (behind a proxy every caller has the same peer address).
		appmiddleware.CompanionAPIKey(appConfig.CompanionAPIKey),
		companionRateLimiter.Middleware,
	)
	companionRouter.Post("/api/companion/v1/deaths/batch", companionIngestHandler.IngestDeathsBatch)
	if strings.TrimSpace(appConfig.CompanionAPIKey) == "" {
		log.Printf("COMPANION_API_KEY not configured; companion ingest returns 503")
	}

	serverAddress := appConfig.Server.Address()
	log.Printf("starting server on %s", serverAddress)
	if err := http.ListenAndServe(serverAddress, router); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}
