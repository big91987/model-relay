package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// inventory lists every product and contract file that must stay identical
// across an isolated verification run. Build outputs, dependencies and
// runtime material are deliberately excluded so a clean gate can both build
// the console and still prove the candidate did not change.
func inventory(root string) ([]string, error) {
	explicit := []string{".gitignore", "Makefile", "README.md", "go.mod", "go.sum", "package.json", "package-lock.json", "eslint.config.mjs", "architecture.json", "docs/workflow/task.md", "docs/workflow/requirements.md", "docs/workflow/design.md", "docs/product-brief.md", "docs/roadmap.md", "docs/releases/v0.1.0.md", "docs/local-deployment.md", "web/index.html", "web/tsconfig.json", "web/vite.config.ts"}
	paths := []string{}
	for _, name := range explicit {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			paths = append(paths, name)
		}
	}
	for _, name := range []string{"product-definition.md", "console-architecture.md", "console-interaction.md", "routing-architecture.md", "routing-interaction.md", "routing-validation.md", "adr-001-storage-upgrade.md", "deployment-upgrade-contract.md", "architecture.md", "implementation-contract.md", "migration-and-operations.md", "verification-design.md", "acceptance-matrix.md"} {
		matches, err := filepath.Glob(filepath.Join(root, "docs", "workflow", "runs", "*", name))
		if err != nil {
			return nil, err
		}
		for _, match := range matches {
			relative, err := filepath.Rel(root, match)
			if err != nil {
				return nil, err
			}
			paths = append(paths, filepath.ToSlash(relative))
		}
	}
	for _, directory := range []string{"cmd", "internal", "tests", ".trellis/spec", "web/src", "web/tests", "web/scripts"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() {
				switch name {
				case "node_modules", "dist", ".cache", "test-results", "harness-output", ".harness-output", ".git":
					return filepath.SkipDir
				}
				return nil
			}
			if excludedArtifact(name) {
				return nil
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(relative))
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func excludedArtifact(name string) bool {
	if strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") || strings.HasSuffix(name, ".backup") || strings.HasSuffix(name, ".stamp") {
		return true
	}
	return strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".key")
}

func digest(root string) (string, int, error) {
	paths, err := inventory(root)
	if err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	for _, path := range paths {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return "", 0, err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", path, len(data))
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil)), len(paths), nil
}

func main() {
	value, count, err := digest(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "source digest failed")
		os.Exit(1)
	}
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "HEAD discovery failed")
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"go": runtime.Version(), "head": strings.TrimSpace(string(head)), "working_tree_sha256": value, "files": count, "scope": "product + tests + build locks + project contracts + historical/current acceptance/design + Trellis specs + React sources; excludes console build output, dependencies and runtime material to avoid self-reference"})
}
