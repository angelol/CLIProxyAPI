package misc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestCredentialFileAtomicReplacementAndPrivatePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "account.json")
	if err := WriteCredentialFile(path, []byte(`{"generation":0}`)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	stop := make(chan struct{})
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			data, err := os.ReadFile(path)
			if err != nil || !json.Valid(data) {
				t.Errorf("reader saw incomplete credential: %v", err)
				return
			}
		}
	}()
	for i := 1; i <= 30; i++ {
		data, _ := json.Marshal(map[string]int{"generation": i})
		if err := WriteCredentialFile(path, data); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	wg.Wait()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permissions %v", info.Mode().Perm())
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".credentials-*.tmp"))
	if len(files) != 0 {
		t.Fatal("temporary credentials leaked")
	}
}

func TestCredentialFileRenameFailureCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "existing-directory")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := WriteCredentialFile(target, []byte(`{}`)); err == nil {
		t.Fatal("expected rename failure")
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 || files[0].Name() != "existing-directory" {
		t.Fatal("temporary credential left behind")
	}
}
