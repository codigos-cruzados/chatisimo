package copuchento

import (
	"fmt"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/store"
	"github.com/codigos-cruzados/chatisimo/internal/platform/db"
)

// MigrationSource returns the goose source of schema copuchento for db.Migrate and pgtest.
func MigrationSource() (*db.GooseSource, error) {
	files, err := store.Migrations()
	if err != nil {
		return nil, fmt.Errorf("copuchento migrations: %w", err)
	}

	source, err := db.NewGooseSource("copuchento", files)
	if err != nil {
		return nil, fmt.Errorf("copuchento migrations: %w", err)
	}

	return source, nil
}
