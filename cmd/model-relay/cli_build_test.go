package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// Share only the executable within one test process. Each invocation still
// owns its working directory, environment, data and credentials.
var cliBuilds struct {
	sync.Mutex
	dir      string
	binaries map[string]string
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "relay-cli-tests-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cliBuilds.dir = dir
	cliBuilds.binaries = make(map[string]string)
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

func buildCLIBinary(t *testing.T, ldflags string) string {
	t.Helper()
	cliBuilds.Lock()
	defer cliBuilds.Unlock()
	if binary := cliBuilds.binaries[ldflags]; binary != "" {
		return binary
	}
	dir, err := os.MkdirTemp(cliBuilds.dir, "build-")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "model-relay")
	args := []string{"build"}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "-o", binary, ".")
	build := exec.Command("go", args...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("CLI build failed: %v %s", err, output)
	}
	cliBuilds.binaries[ldflags] = binary
	return binary
}
