package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"subfusion/internal/config"
	"subfusion/internal/store"
)

// errDatabaseMissing reports a data directory that has no initialized service
// database; the CLI maps it to exit code 4.
var errDatabaseMissing = errors.New("service database does not exist; run subfusion serve once to initialize it")

// dataDirFromArgs resolves the documented priority CLI flag > environment >
// default for commands that operate on the data directory only.
func dataDirFromArgs(flagValue string, env []string) string {
	if strings.TrimSpace(flagValue) != "" {
		return strings.TrimSpace(flagValue)
	}
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok && key == config.EnvDataDir && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return "/data"
}

// openExistingDatabase opens and migrates the database of an initialized data
// directory. A missing database file is reported as errDatabaseMissing.
func openExistingDatabase(dataDir string) (*store.DB, error) {
	databasePath := filepath.Join(filepath.Clean(dataDir), "app.db")
	if info, err := os.Stat(databasePath); err != nil || info.IsDir() {
		return nil, fmt.Errorf("%w: %s", errDatabaseMissing, databasePath)
	}
	database, err := store.Open(databasePath)
	if err != nil {
		return nil, err
	}
	if err := database.Migrate(context.Background()); err != nil {
		database.Close()
		return nil, err
	}
	return database, nil
}
