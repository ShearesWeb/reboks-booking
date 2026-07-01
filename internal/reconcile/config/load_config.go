package config

import (
	"flag"
	"fmt"
)

// DBConfig holds Postgres connection parameters (mirrors intranet types.DBConfig).
type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
}

// Config is the reconcile run configuration (mirrors intranet types.Config).
type Config struct {
	DBConfig    DBConfig
	PostgresDSN string
	Env         string
	DataDir     string
}

// BuildDSN renders the Postgres DSN, matching intranet's connection string.
func BuildDSN(c DBConfig) string {
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%d/%s?sslmode=disable&search_path=public,internal,enum",
		c.User, c.Password, c.Host, c.Port, c.DBName)
}

// LoadConfig parses the flag-based configuration (mirrors intranet LoadConfig).
func LoadConfig() (*Config, error) {
	var cfg Config
	var dbConfig DBConfig

	flag.StringVar(&dbConfig.Host, "host", "", "Database host (required)")
	flag.IntVar(&dbConfig.Port, "port", 5432, "Database port")
	flag.StringVar(&dbConfig.User, "user", "postgres", "Database user")
	flag.StringVar(&dbConfig.Password, "password", "", "Database password (required)")
	flag.StringVar(&dbConfig.DBName, "dbname", "postgres", "Database name")
	flag.StringVar(&cfg.Env, "env", "", "Environment (required)")
	flag.StringVar(&cfg.DataDir, "data-dir", "", "Directory containing source CSV data and generated plans (required)")

	flag.Parse()

	var missing []string
	if dbConfig.Host == "" {
		missing = append(missing, "--host")
	}
	if dbConfig.Password == "" {
		missing = append(missing, "--password")
	}
	if cfg.Env == "" {
		missing = append(missing, "--env")
	}
	if cfg.DataDir == "" {
		missing = append(missing, "--data-dir")
	}

	cfg.DBConfig = dbConfig
	cfg.PostgresDSN = BuildDSN(dbConfig)

	if len(missing) > 0 {
		flag.Usage()
		return nil, fmt.Errorf("missing required flags %v", missing)
	}
	return &cfg, nil
}
