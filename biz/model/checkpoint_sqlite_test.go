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
	"path/filepath"
	"testing"
)

func TestSqliteCheckPointRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "checkpoints.db")

	store, err := NewSqliteCheckPoint(path)
	if err != nil {
		t.Fatalf("NewSqliteCheckPoint: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	id := "thread-demo-1"
	payload := []byte(`{"goto":"planner","auto_accepted_plan":false}`)

	if _, ok, err := store.Get(ctx, id); err != nil || ok {
		t.Fatalf("Get before Set: ok=%v err=%v", ok, err)
	}
	if err := store.Set(ctx, id, payload); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := store.Get(ctx, id)
	if err != nil || !ok {
		t.Fatalf("Get after Set: ok=%v err=%v", ok, err)
	}
	if string(got) != string(payload) {
		t.Fatalf("payload mismatch: got %q want %q", got, payload)
	}

	updated := []byte(`{"goto":"research_team"}`)
	if err := store.Set(ctx, id, updated); err != nil {
		t.Fatalf("Set update: %v", err)
	}
	got, ok, err = store.Get(ctx, id)
	if err != nil || !ok {
		t.Fatalf("Get after update: ok=%v err=%v", ok, err)
	}
	if string(got) != string(updated) {
		t.Fatalf("updated payload mismatch: got %q want %q", got, updated)
	}

	// Re-open same file — must survive "restart".
	_ = store.Close()
	store2, err := NewSqliteCheckPoint(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	got, ok, err = store2.Get(ctx, id)
	if err != nil || !ok {
		t.Fatalf("Get after reopen: ok=%v err=%v", ok, err)
	}
	if string(got) != string(updated) {
		t.Fatalf("reopen payload mismatch: got %q want %q", got, updated)
	}
}
