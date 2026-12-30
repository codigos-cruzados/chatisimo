package copuchento_test

import (
	"fmt"
	"os"
	"testing"

	"go.uber.org/goleak"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
	"github.com/codigos-cruzados/chatisimo/internal/platform/db"
)

func TestMain(m *testing.M) {
	code := m.Run()
	if code == 0 {
		leakErr := goleak.Find()
		if leakErr != nil {
			fmt.Fprintln(os.Stderr, leakErr)
			code = 1
		}
	}

	os.Exit(code)
}

func migrationSources() ([]db.Source, error) {
	platformSource, err := config.MigrationSource()
	if err != nil {
		return nil, fmt.Errorf("platform source: %w", err)
	}

	source, err := copuchento.MigrationSource()
	if err != nil {
		return nil, fmt.Errorf("copuchento source: %w", err)
	}

	return []db.Source{platformSource, source}, nil
}
