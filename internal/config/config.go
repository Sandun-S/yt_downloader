package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port         string
	DataDir      string
	DownloadDir  string
	TimeZone     string
	Location     *time.Location
	NightStart   string
	NightEnd     string
	AuthUser     string
	AuthPass     string
	YTDLPPath    string
	MaxConc      int
}

// Load reads configuration from environment variables with sensible defaults.
func Load() (*Config, error) {
	tz := getEnv("TZ", "Asia/Colombo")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone("Asia/Colombo", 5*3600+30*60)
	}

	maxConc := 1
	if v := os.Getenv("MAX_CONCURRENT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxConc = n
		}
	}

	return &Config{
		Port:        getEnv("PORT", "8085"),
		DataDir:     getEnv("DATA_DIR", "./data"),
		DownloadDir: getEnv("DOWNLOAD_DIR", "./downloads"),
		TimeZone:    tz,
		Location:    loc,
		NightStart:  getEnv("NIGHT_START", "00:05"),
		NightEnd:    getEnv("NIGHT_END", "06:55"),
		AuthUser:    os.Getenv("AUTH_USER"),
		AuthPass:    os.Getenv("AUTH_PASS"),
		YTDLPPath:   getEnv("YTDLP_PATH", "yt-dlp"),
		MaxConc:     maxConc,
	}, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
