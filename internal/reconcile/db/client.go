package db

import (
	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Open is a variable so it can be mocked in tests (mirrors intranet).
var Open = sql.Open

// LoadDBClient opens and pings a Postgres connection via the pgx stdlib driver.
func LoadDBClient(postgresDSN string) (*sql.DB, error) {
	db, err := Open("pgx", postgresDSN)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return db, nil
}
