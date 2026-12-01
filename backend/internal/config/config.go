package config

import (
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultServerHost = "0.0.0.0"
	defaultServerPort = "8080"
	defaultDBHost     = "localhost"
	defaultDBPort     = "5432"
	defaultDBName     = "postgres"
	defaultDBUser     = "postgres"
	defaultDBPassword = ""
	defaultDBSSLMode  = "require"

	defaultCompanionRatePerMinute = 30
	defaultCompanionRateBurst     = 10
)

type Config struct {
	Server   ServerConfig
	Database DatabaseConfig
	// APIKey protects browser writes and editor review routes. Empty or shorter than
	// middleware.MinAPIKeyLength (32) fails closed with 503.
	APIKey string
	// CompanionAPIKey protects companion ingest only. It is never interchangeable with
	// APIKey; empty fails closed with 503 on the ingest route.
	CompanionAPIKey string
	Companion       CompanionConfig
}

// CompanionConfig holds companion ingest route limits.
type CompanionConfig struct {
	RateLimitPerMinute int
	RateLimitBurst     int
}

type ServerConfig struct {
	Host string
	Port string
}

func (serverConfig ServerConfig) Address() string {
	return net.JoinHostPort(serverConfig.Host, serverConfig.Port)
}

type DatabaseConfig struct {
	URL      string
	Host     string
	Port     string
	Name     string
	User     string
	Password string
	SSLMode  string
}

func Load() Config {
	return Config{
		Server: ServerConfig{
			Host: getenv("SERVER_HOST", defaultServerHost),
			Port: getenv("SERVER_PORT", defaultServerPort),
		},
		Database:        loadDatabaseConfig(),
		APIKey:          os.Getenv("API_KEY"),
		CompanionAPIKey: os.Getenv("COMPANION_API_KEY"),
		Companion: CompanionConfig{
			RateLimitPerMinute: getenvInt("COMPANION_RATE_LIMIT_PER_MINUTE", defaultCompanionRatePerMinute),
			RateLimitBurst:     getenvInt("COMPANION_RATE_LIMIT_BURST", defaultCompanionRateBurst),
		},
	}
}

func loadDatabaseConfig() DatabaseConfig {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL != "" {
		return DatabaseConfig{URL: databaseURL}
	}

	return DatabaseConfig{
		Host:     getenv("DB_HOST", defaultDBHost),
		Port:     getenv("DB_PORT", defaultDBPort),
		Name:     getenv("DB_NAME", defaultDBName),
		User:     getenv("DB_USER", defaultDBUser),
		Password: getenv("DB_PASSWORD", defaultDBPassword),
		SSLMode:  getenv("DB_SSL_MODE", defaultDBSSLMode),
	}
}

func (databaseConfig DatabaseConfig) IsConfigured() bool {
	if databaseConfig.URL != "" {
		return true
	}

	return databaseConfig.Password != "" || databaseConfig.Host != defaultDBHost
}

func (databaseConfig DatabaseConfig) ConnectionString() string {
	if databaseConfig.URL != "" {
		return databaseConfig.URL
	}

	databaseURL := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(databaseConfig.Host, databaseConfig.Port),
		Path:   databaseConfig.Name,
	}
	databaseURL.User = url.UserPassword(databaseConfig.User, databaseConfig.Password)

	queryValues := databaseURL.Query()
	queryValues.Set("sslmode", databaseConfig.SSLMode)
	databaseURL.RawQuery = queryValues.Encode()

	return databaseURL.String()
}

func (databaseConfig DatabaseConfig) PgxPoolConfig() (*pgxpool.Config, error) {
	return pgxpool.ParseConfig(databaseConfig.ConnectionString())
}

func (databaseConfig DatabaseConfig) UsesTransactionPooler() bool {
	connectionString := databaseConfig.ConnectionString()
	return strings.Contains(connectionString, ".pooler.supabase.com:6543") ||
		strings.Contains(connectionString, ":6543/")
}

func getenv(key string, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	return value
}

func getenvInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value < 1 {
		return fallback
	}

	return value
}
