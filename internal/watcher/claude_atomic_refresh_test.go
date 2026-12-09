package watcher

import (
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/misc"
)

func TestClaudeAtomicRotationUpdatesWatcherWithoutRemoval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude-test.json")
	w := &Watcher{authDir: dir, config: &config.Config{AuthDir: dir}}
	if err := misc.WriteCredentialFile(path, []byte(`{"type":"claude","access_token":"old","refresh_token":"old-refresh"}`)); err != nil {
		t.Fatal(err)
	}
	w.addOrUpdateClient(path)
	w.authQueue = make(chan AuthUpdate, 10)
	if err := misc.WriteCredentialFile(path, []byte(`{"type":"claude","access_token":"new","refresh_token":"new-refresh"}`)); err != nil {
		t.Fatal(err)
	}
	w.handleEvent(fsnotify.Event{Name: path, Op: fsnotify.Rename})
	// Some platforms report Create as well. It must not undo or duplicate rotation.
	w.handleEvent(fsnotify.Event{Name: path, Op: fsnotify.Create})
	got := w.currentAuths["claude-test.json"]
	if got == nil || got.Metadata["refresh_token"] != "new-refresh" {
		t.Fatal("watcher lost rotated credentials")
	}
	update := w.pendingUpdates["claude-test.json"]
	if update.Action != AuthUpdateActionModify || update.Auth == nil || update.Auth.Metadata["access_token"] != "new" {
		t.Fatal("rotation did not produce an incremental update")
	}
	if len(w.currentAuths) != 1 {
		t.Fatal("rotation changed pool size")
	}
}
