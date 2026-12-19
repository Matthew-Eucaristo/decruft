package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceScanIndexesAllEcosystems(t *testing.T) {
	root := t.TempDir()

	// Node + Next.js + Playwright + .nvmrc
	web := filepath.Join(root, "web")
	mustMkdir(t, web)
	mustWrite(t, filepath.Join(web, "package.json"), `{"name":"web","dependencies":{"next":"15.0.0"},"devDependencies":{"@playwright/test":"1.50.0"},"engines":{"node":">=22"}}`)
	mustWrite(t, filepath.Join(web, "pnpm-lock.yaml"), "lockfileVersion: 9\n")
	mustWrite(t, filepath.Join(web, ".nvmrc"), "v22.12.0\n")

	// Flutter + Android + Gradle wrapper + FVM
	app := filepath.Join(root, "mobile")
	mustMkdir(t, filepath.Join(app, "android", "gradle", "wrapper"))
	mustMkdir(t, filepath.Join(app, "android", "app"))
	mustWrite(t, filepath.Join(app, "pubspec.yaml"), "name: mobile\ndependencies:\n  flutter:\n    sdk: flutter\n")
	mustWrite(t, filepath.Join(app, "pubspec.lock"), "packages: {}\n")
	mustWrite(t, filepath.Join(app, ".fvmrc"), `{"flutter":"3.29.0"}`)
	mustWrite(t, filepath.Join(app, "android", "settings.gradle.kts"), "")
	mustWrite(t, filepath.Join(app, "android", "app", "build.gradle.kts"), `android { ndkVersion = "28.2.13676358" }`)
	mustWrite(t, filepath.Join(app, "android", "gradle", "wrapper", "gradle-wrapper.properties"), `distributionUrl=https\://services.gradle.org/distributions/gradle-9.5.0-all.zip`)

	// Rust + rust-toolchain.toml
	rs := filepath.Join(root, "engine")
	mustMkdir(t, rs)
	mustWrite(t, filepath.Join(rs, "Cargo.toml"), "[package]\nname = \"engine\"\n")
	mustWrite(t, filepath.Join(rs, "Cargo.lock"), "")
	mustWrite(t, filepath.Join(rs, "rust-toolchain.toml"), "[toolchain]\nchannel = \"1.86.0\"\n")

	// Python + .python-version + uv.lock
	py := filepath.Join(root, "ml")
	mustMkdir(t, py)
	mustWrite(t, filepath.Join(py, "pyproject.toml"), "[project]\nname = \"ml\"\n")
	mustWrite(t, filepath.Join(py, "uv.lock"), "")
	mustWrite(t, filepath.Join(py, ".python-version"), "3.13\n")

	idx := Scan(context.Background(), root, []string{root}, "27.1.12297006")
	if len(idx.Projects) != 4 {
		t.Fatalf("expected 4 projects, got %d", len(idx.Projects))
	}
	if !slices.Equal(idx.GradleVersions["9.5.0"], []string{"mobile"}) {
		t.Fatalf("gradle versions: %+v", idx.GradleVersions)
	}
	if !slices.Equal(idx.NDKVersions["28.2.13676358"], []string{"mobile"}) {
		t.Fatalf("ndk versions: %+v", idx.NDKVersions)
	}
	if !slices.Equal(idx.FlutterVersions["3.29.0"], []string{"mobile"}) {
		t.Fatalf("flutter versions: %+v", idx.FlutterVersions)
	}
	if !slices.Equal(idx.RustToolchains["1.86.0"], []string{"engine"}) {
		t.Fatalf("rust toolchains: %+v", idx.RustToolchains)
	}
	if !slices.Equal(idx.PythonVersions["3.13"], []string{"ml"}) {
		t.Fatalf("python versions: %+v", idx.PythonVersions)
	}
	if !slices.Contains(idx.NodeVersions["22.12.0"], "web") {
		t.Fatalf("node versions: %+v", idx.NodeVersions)
	}
	if !slices.Equal(idx.UsesPlaywright, []string{"web"}) {
		t.Fatalf("playwright users: %+v", idx.UsesPlaywright)
	}
}

func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, p, body string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGitFailureProtectsBuildOutput(t *testing.T) {
	root := t.TempDir()
	idx := &Index{}
	t.Setenv("PATH", root)
	if !idx.IsGitTracked(context.Background(), root, filepath.Join(root, "dist")) {
		t.Fatal("missing git must protect build output")
	}
}
