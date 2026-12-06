package config

import (
	"log"
	"os"
	"strconv"
)

// Config holds all application configuration
type Config struct {
	Server  ServerConfig
	OAuth   OAuthConfig
	Admin   AdminConfig
	MBTiles MBTilesConfig
}

// MBTilesConfig holds MBTiles backup storage configuration
type MBTilesConfig struct {
	Path                  string // Directory for snapshots (not full file path)
	SnapshotStableSeconds int
}

// ServerConfig holds server-related configuration
type ServerConfig struct {
	// PublicURL is where users open the app: https://BASE_DOMAIN in
	// production, Vite's dev server locally.
	PublicURL   string
	FrontendDir string // built frontend (Vite's dist/) served at /
}

// OAuthConfig holds OAuth provider configuration
type OAuthConfig struct {
	Google GoogleOAuthConfig
}

// GoogleOAuthConfig holds Google OAuth specific configuration
type GoogleOAuthConfig struct {
	ClientID     string
	ClientSecret string
}

// AdminConfig holds admin account configuration
type AdminConfig struct {
	Email    string
	Password string
}

// Load reads configuration from environment variables with sensible defaults
func Load() *Config {
	return &Config{
		Server: ServerConfig{
			PublicURL:   publicURL(os.Getenv("BASE_DOMAIN")),
			FrontendDir: getEnv("FRONTEND_DIR", "./public"),
		},
		OAuth: OAuthConfig{
			Google: GoogleOAuthConfig{
				ClientID:     getEnv("GOOGLE_CLIENT_ID", ""),
				ClientSecret: getEnv("GOOGLE_CLIENT_SECRET", ""),
			},
		},
		Admin: AdminConfig{
			Email:    getEnv("ADMIN_EMAIL", ""),
			Password: getEnv("ADMIN_PASSWORD", ""),
		},
		MBTiles: MBTilesConfig{
			Path:                  getEnv("MBTILES_PATH", "./data"),
			SnapshotStableSeconds: getEnvInt("MBTILES_SNAPSHOT_STABLE_SECONDS", 30),
		},
	}
}

func publicURL(domain string) string {
	if domain == "" {
		return "http://localhost:3000"
	}
	return "https://" + domain
}

// getEnv gets an environment variable with a fallback default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvInt gets an integer environment variable with a fallback default value
func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
		log.Printf("Warning: Invalid integer value for %s: %s, using default %d", key, value, defaultValue)
	}
	return defaultValue
}

// Validate checks if required configuration values are present
func (c *Config) Validate() error {
	// Add validation logic if needed
	return nil
}