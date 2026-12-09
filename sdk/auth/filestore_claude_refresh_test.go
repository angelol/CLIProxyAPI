package auth

import (
	"context"
	"os"
	"testing"
	"time"

	claudeauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/claude"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestClaudeCredentialRotationSurvivesFileStoreReload(t *testing.T) {
	for _, withStorage := range []bool{false, true} {
		name := "metadata"
		if withStorage {
			name = "token-storage"
		}
		t.Run(name, func(t *testing.T) {
			store := NewFileTokenStore()
			store.SetBaseDir(t.TempDir())
			a := &coreauth.Auth{ID: "claude-test.json", Provider: "claude", Metadata: map[string]any{
				"type": "claude", "email": "test@example.com", "access_token": "old-access", "refresh_token": "old-refresh", "expired": time.Now().Add(time.Hour).Format(time.RFC3339),
			}}
			if withStorage {
				a.Storage = &claudeauth.ClaudeTokenStorage{AccessToken: "old-access", RefreshToken: "old-refresh", Email: "test@example.com"}
			}
			path, err := store.Save(context.Background(), a)
			if err != nil {
				t.Fatal(err)
			}
			a.Metadata["access_token"] = "new-access"
			a.Metadata["refresh_token"] = "new-refresh"
			if _, err := store.Save(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatal("credential file is not private")
			}
			// A repeated save must not replace the file or produce needless watcher reloads.
			if _, err := store.Save(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			same, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(info, same) {
				t.Fatal("unchanged credentials replaced")
			}
			loaded, err := store.List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(loaded) != 1 || loaded[0].Metadata["access_token"] != "new-access" || loaded[0].Metadata["refresh_token"] != "new-refresh" {
				t.Fatal("rotated credentials lost on reload")
			}
		})
	}
}
