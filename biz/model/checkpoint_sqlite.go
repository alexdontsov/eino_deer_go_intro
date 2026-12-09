/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package model

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/cloudwego/eino/compose"
	_ "modernc.org/sqlite"
)

// SqliteCheckPoint stores graph checkpoints in a local SQLite file.
// Suitable for a single-process demo: sessions survive process restart.
// For multi-instance deployments prefer Redis/Postgres.
type SqliteCheckPoint struct {
	db *sql.DB
}

func NewSqliteCheckPoint(dbPath string) (*SqliteCheckPoint, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("sqlite checkpoint path is empty")
	}
	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create checkpoint dir: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// One writer at a time; WAL helps concurrent readers during HITL resume.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA journal_mode=WAL;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pragma wal: %w", err)
	}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS checkpoints (
  id TEXT PRIMARY KEY,
  payload BLOB NOT NULL,
  updated_at INTEGER NOT NULL DEFAULT (strftime('%s','now'))
);`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create table: %w", err)
	}

	return &SqliteCheckPoint{db: db}, nil
}

func (sc *SqliteCheckPoint) Get(ctx context.Context, checkPointID string) ([]byte, bool, error) {
	var payload []byte
	err := sc.db.QueryRowContext(ctx,
		`SELECT payload FROM checkpoints WHERE id = ?`, checkPointID,
	).Scan(&payload)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return payload, true, nil
}

func (sc *SqliteCheckPoint) Set(ctx context.Context, checkPointID string, checkPoint []byte) error {
	_, err := sc.db.ExecContext(ctx, `
INSERT INTO checkpoints (id, payload, updated_at)
VALUES (?, ?, strftime('%s','now'))
ON CONFLICT(id) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at
`, checkPointID, checkPoint)
	return err
}

func (sc *SqliteCheckPoint) Close() error {
	if sc == nil || sc.db == nil {
		return nil
	}
	return sc.db.Close()
}

var (
	sqliteOnce  sync.Once
	sqliteStore *SqliteCheckPoint
	sqliteErr   error
)

// NewDeerCheckPoint returns a process-wide SQLite CheckPointStore.
// Path comes from CHECKPOINT_PATH or defaults to data/checkpoints.db.
func NewDeerCheckPoint(ctx context.Context) compose.CheckPointStore {
	_ = ctx
	path := os.Getenv("CHECKPOINT_PATH")
	if path == "" {
		path = "data/checkpoints.db"
	}
	sqliteOnce.Do(func() {
		sqliteStore, sqliteErr = NewSqliteCheckPoint(path)
	})
	if sqliteErr != nil {
		panic(fmt.Sprintf("init sqlite checkpoint store (%s): %v", path, sqliteErr))
	}
	return sqliteStore
}
