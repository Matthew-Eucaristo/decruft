package module

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

func TestGoCachesMarkedLiveWhileGoRuns(t *testing.T) {
	home := t.TempDir()
	gocache := filepath.Join(home, "Library", "Caches", "go-build")
	modcache := filepath.Join(home, "go", "pkg", "mod")
	for _, d := range []string{gocache, modcache} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	makeEnv := func(ps []procs.Proc) *Env {
		return &Env{
			Home:   home,
			OS:     "darwin",
			Getenv: func(string) string { return "" },
			LookPath: func(name string) (string, error) {
				if name == "go" {
					return "/usr/local/bin/go", nil
				}
				return "", os.ErrNotExist
			},
			Output: func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
				return []byte(`{"GOCACHE":"` + filepath.ToSlash(gocache) + `","GOMODCACHE":"` + filepath.ToSlash(modcache) + `"}`), nil
			},
			Measure: func(p string) Measured {
				if _, err := os.Lstat(p); err != nil {
					return Measured{Missing: true}
				}
				return Measured{Bytes: 5e9, Frees: 5e9}
			},
			Procs: &procs.Table{SelfPID: 99999, Procs: ps},
		}
	}

	// Idle: both caches are Safe and Auto-selectable.
	idle := Go().Scan(context.Background(), makeEnv(nil))
	if len(idle.Items) != 2 {
		t.Fatalf("expected 2 Go items, got %d", len(idle.Items))
	}
	for _, it := range idle.Items {
		if it.Level != item.Safe || !it.Auto() {
			t.Fatalf("idle %s: level=%s auto=%v", it.Name, it.Level, it.Auto())
		}
	}

	// Active `go vet` / `compile`: both caches must be Live and NOT selectable.
	busy := Go().Scan(context.Background(), makeEnv([]procs.Proc{
		{PID: 36221, Command: "go", Args: "go vet ./..."},
		{PID: 38925, Command: "compile", Args: "/opt/homebrew/Cellar/go/compile ..."},
	}))
	if len(busy.Items) != 2 {
		t.Fatalf("expected 2 Go items, got %d", len(busy.Items))
	}
	for _, it := range busy.Items {
		if it.Level != item.Live || it.Selectable() || it.Auto() {
			t.Fatalf("busy %s: level=%s selectable=%v auto=%v", it.Name, it.Level, it.Selectable(), it.Auto())
		}
		if !it.Has("go_running") || !strings.Contains(it.Reasons[0].Detail, "36221") {
			t.Fatalf("missing live process detail: %+v", it.Reasons)
		}
	}
}
