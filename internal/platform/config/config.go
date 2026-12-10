// Package config loads process configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"
)

const (
	defaultHTTPAddr         = ":8080"
	defaultLogLevel         = "info"
	defaultConnectTimeout   = 5 * time.Second
	defaultShutdownTimeout  = 10 * time.Second
	defaultMigrationTimeout = 5 * time.Minute
	defaultActionTimeout    = 10 * time.Second
)

// LogLevel is a recognized logging level.
type LogLevel string

// Log levels accepted for LOG_LEVEL.
const (
	LogLevelDebug LogLevel = "debug"
	LogLevelInfo  LogLevel = "info"
	LogLevelWarn  LogLevel = "warn"
	LogLevelError LogLevel = "error"
)

// Config contains process configuration. DatabaseURL must never be logged.
type Config struct {
	HTTPAddr         string
	LogLevel         LogLevel
	DatabaseURL      string
	ConnectTimeout   time.Duration
	ShutdownTimeout  time.Duration
	MigrationTimeout time.Duration
	// ActionTimeout bounds a single synchronous action execution.
	ActionTimeout time.Duration
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		HTTPAddr:         defaultHTTPAddr,
		LogLevel:         defaultLogLevel,
		ConnectTimeout:   defaultConnectTimeout,
		ShutdownTimeout:  defaultShutdownTimeout,
		MigrationTimeout: defaultMigrationTimeout,
		ActionTimeout:    defaultActionTimeout,
	}

	if value, ok := lookup("METAWEAVE_HTTP_ADDR"); ok && value != "" {
		cfg.HTTPAddr = value
	}
	if err := validateHTTPAddr(cfg.HTTPAddr); err != nil {
		return Config{}, err
	}

	if value, ok := lookup("METAWEAVE_LOG_LEVEL"); ok && value != "" {
		if err := validateLogLevel(value); err != nil {
			return Config{}, err
		}
		cfg.LogLevel = LogLevel(value)
	}

	databaseURL, ok := lookup("METAWEAVE_DATABASE_URL")
	if !ok || databaseURL == "" {
		return Config{}, errors.New("METAWEAVE_DATABASE_URL is required")
	}
	if err := validateDatabaseURL(databaseURL); err != nil {
		return Config{}, err
	}
	cfg.DatabaseURL = databaseURL

	var err error
	if cfg.ConnectTimeout, err = duration(lookup, "METAWEAVE_DB_CONNECT_TIMEOUT", cfg.ConnectTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = duration(lookup, "METAWEAVE_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.MigrationTimeout, err = duration(lookup, "METAWEAVE_MIGRATION_TIMEOUT", cfg.MigrationTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ActionTimeout, err = duration(lookup, "METAWEAVE_ACTION_TIMEOUT", cfg.ActionTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ActionTimeout < time.Second || cfg.ActionTimeout > time.Minute {
		return Config{}, errors.New("METAWEAVE_ACTION_TIMEOUT must be between 1s and 1m")
	}

	return cfg, nil
}

func duration(lookup func(string) (string, bool), name string, fallback time.Duration) (time.Duration, error) {
	value, ok := lookup(name)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return parsed, nil
}

func validateLogLevel(value string) error {
	switch LogLevel(value) {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
		return nil
	default:
		return fmt.Errorf("METAWEAVE_LOG_LEVEL must be one of debug, info, warn, error")
	}
}

func validateDatabaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" {
		return errors.New("METAWEAVE_DATABASE_URL must be a valid PostgreSQL URL with host and database")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return errors.New("METAWEAVE_DATABASE_URL must use postgres or postgresql scheme")
	}
	return nil
}

func validateHTTPAddr(address string) error {
	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("METAWEAVE_HTTP_ADDR must use host:port form")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		return errors.New("METAWEAVE_HTTP_ADDR must contain a valid port")
	}
	return nil
}
