package architecture

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runArchcheck invokes the repository's pinned archcheck tool on a fixture. The
// same tool serves `make architecture-check`; a missing python3 or a broken tool
// is reported as a test failure, never skipped silently.
func runArchcheck(t *testing.T, fixture string) (int, string) {
	t.Helper()
	root, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := filepath.Abs("../../.harness/archcheck/archcheck.py")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("python3", "-I", tool, "check", "--root", root)
	output, err := command.CombinedOutput()
	if err == nil {
		return 0, string(output)
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), string(output)
	}
	t.Fatalf("archcheck did not run: %v (%s)", err, output)
	return 0, ""
}

// TestArchcheckRejectsForbiddenImport proves the declared boundary can fail:
// the fixture imports database/sql into routing-policy and the pinned tool must
// exit 1 with the forbidden_import rule.
func TestArchcheckRejectsForbiddenImport(t *testing.T) {
	code, output := runArchcheck(t, "fixtures/forbidden-import")
	if code != 1 {
		t.Fatalf("forbidden fixture exit %d, output: %s", code, output)
	}
	if !strings.Contains(output, "forbidden_import") {
		t.Fatalf("violation rule missing: %s", output)
	}
}

func TestArchcheckAcceptsCompliantModule(t *testing.T) {
	code, output := runArchcheck(t, "fixtures/compliant")
	if code != 0 {
		t.Fatalf("compliant fixture exit %d, output: %s", code, output)
	}
}

// TestArchitectureContractKeepsTheBoundaries guards the declarations the
// ownership tests rely on, so a green run cannot be obtained by deleting them.
func TestArchitectureContractKeepsTheBoundaries(t *testing.T) {
	data, err := os.ReadFile("../../architecture.json")
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Modules []struct {
			Name          string   `json:"name"`
			Allow         []string `json:"allow"`
			ForbidImports []string `json:"forbid_imports"`
			Public        []string `json:"public"`
		} `json:"modules"`
		ReviewChecks []struct {
			Name string `json:"name"`
		} `json:"review_checks"`
	}
	if err := json.Unmarshal(data, &contract); err != nil {
		t.Fatal(err)
	}
	modules := map[string]struct {
		Allow         []string
		ForbidImports []string
		Public        []string
	}{}
	for _, module := range contract.Modules {
		modules[module.Name] = struct {
			Allow         []string
			ForbidImports []string
			Public        []string
		}{module.Allow, module.ForbidImports, module.Public}
	}
	routing, ok := modules["routing-policy"]
	if !ok || !contains(routing.ForbidImports, "database/sql*") || !contains(routing.ForbidImports, "net/http*") {
		t.Fatalf("routing-policy boundary missing: %+v", routing)
	}
	relay, ok := modules["relay"]
	if !ok || !contains(relay.Allow, "routing-policy") {
		t.Fatalf("relay must be allowed to depend on routing-policy: %+v", relay)
	}
	requests, ok := modules["console-request-read"]
	if !ok || !contains(requests.Public, "web/src/requests/index.ts") {
		t.Fatalf("console-request-read public entry missing: %+v", requests)
	}
	features, ok := modules["console-features"]
	if !ok || !contains(features.Allow, "console-request-read") {
		t.Fatalf("console-features must be allowed to depend on the request reader: %+v", features)
	}
	for _, required := range []string{
		"gateway_routing_storage_separation",
		"speech_admission_facts_ownership",
		"price_publish_operation_ownership",
		"console_availability_and_readback_ownership",
	} {
		found := false
		for _, check := range contract.ReviewChecks {
			if check.Name == required {
				found = true
			}
		}
		if !found {
			t.Fatalf("review check %q missing", required)
		}
	}
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
