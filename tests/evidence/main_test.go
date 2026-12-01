package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryIncludesReactSourcesAndExcludesBuildOutput(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "web", "src", "main.tsx"), "export {}")
	writeFile(t, filepath.Join(root, "web", "src", "app", "App.tsx"), "export {}")
	writeFile(t, filepath.Join(root, "web", "tests", "router.test.ts"), "export {}")
	writeFile(t, filepath.Join(root, "web", "scripts", "console-build.mjs"), "// build")
	writeFile(t, filepath.Join(root, "web", "index.html"), "<div id=\"root\"></div>")
	writeFile(t, filepath.Join(root, "internal", "relay", "web", "dist", "x.js"), "built")
	writeFile(t, filepath.Join(root, "node_modules", "pkg", "index.js"), "dependency")
	writeFile(t, filepath.Join(root, "internal", "relay", "relay.db"), "runtime")
	writeFile(t, filepath.Join(root, "internal", "relay", "relay.db-wal"), "runtime")
	writeFile(t, filepath.Join(root, ".cache", "console-build.json"), "{}")
	paths, err := inventory(root)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(paths, "\n")
	for _, want := range []string{"web/src/main.tsx", "web/src/app/App.tsx", "web/tests/router.test.ts", "web/scripts/console-build.mjs", "web/index.html"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("inventory must include %s:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{"dist", "node_modules", ".cache", "relay.db"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("inventory must exclude %s:\n%s", unwanted, joined)
		}
	}
	for index := 1; index < len(paths); index++ {
		if paths[index-1] > paths[index] {
			t.Fatalf("inventory must be sorted: %s before %s", paths[index-1], paths[index])
		}
	}
}

func TestInventorySkipsEmptyDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "web", "src", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	paths, err := inventory(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.Contains(path, "empty") {
			t.Fatalf("empty directories must not produce entries: %s", path)
		}
	}
}
