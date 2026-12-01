package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture writes a minimal repository root: Go sources under internal/relay
// plus the React dictionary. It lets the checker be exercised without the
// product tree.
func fixture(t *testing.T, sources map[string]string, dictionary []string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range sources {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var braces strings.Builder
	braces.WriteString("export const errorCodes: Record<string, string> = {\n")
	for _, code := range dictionary {
		braces.WriteString(`  "` + code + `": "说明",` + "\n")
	}
	braces.WriteString("};\n")
	dict := filepath.Join(root, "web", "src", "shared", "error-codes.ts")
	if err := os.MkdirAll(filepath.Dir(dict), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dict, []byte(braces.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestNoSourceFilesFailsClosed(t *testing.T) {
	root := fixture(t, nil, []string{"not_found"})
	err := run(root)
	if err == nil || !strings.Contains(err.Error(), "no Go sources") {
		t.Fatalf("expected empty-scan failure, got %v", err)
	}
}

func TestNoDiscoveredCodesFailsClosed(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/noop.go": "package relay\n\nfunc noop() {}\n",
	}, []string{"not_found"})
	err := run(root)
	if err == nil || !strings.Contains(err.Error(), "no error code literals") {
		t.Fatalf("expected empty-code failure, got %v", err)
	}
}

func TestMissingDictionaryEntryFails(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/fail.go": "package relay\n\nfunc f(w int) { failure(w, 500, \"unmapped_code\", \"\") }\n",
	}, []string{"known_code"})
	err := run(root)
	if err == nil || !strings.Contains(err.Error(), "unmapped_code") {
		t.Fatalf("expected missing entry failure, got %v", err)
	}
}

func TestRecordStateIsNotARequiredCode(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/fail.go": "package relay\n\nfunc f(w int) { fail(502, \"brand_new_state\", \"known_code\") }\n",
	}, []string{"known_code"})
	if err := run(root); err != nil {
		t.Fatalf("record state must not be treated as a code: %v", err)
	}
}

func TestRejectUsesSecondArgumentAsCode(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/reject.go": "package relay\n\nfunc f() { reject(400, \"invalid_request\") }\n",
	}, []string{"invalid_request"})
	if err := run(root); err != nil {
		t.Fatalf("reject code must be collected: %v", err)
	}
}

func TestReturnedCodesAreCollected(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/classify.go": "package relay\n\nfunc classify() (int, string, string) { return 499, \"canceled\", \"client_canceled\" }\n",
	}, []string{"client_canceled"})
	if err := run(root); err != nil {
		t.Fatalf("returned code must be collected and state skipped: %v", err)
	}
}

func TestDynamicCodeIsNotGuessed(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/dynamic.go": "package relay\n\nfunc f(w int, code string) { failure(w, 500, code, \"\"); reject(400, \"invalid_request\") }\n",
	}, []string{"invalid_request"})
	if err := run(root); err != nil {
		t.Fatalf("dynamic code must not fabricate a literal: %v", err)
	}
}

func TestEmptyDictionaryFails(t *testing.T) {
	root := fixture(t, map[string]string{
		"internal/relay/fail.go": "package relay\n\nfunc f(w int) { failure(w, 500, \"storage_unavailable\", \"\") }\n",
	}, nil)
	err := run(root)
	if err == nil || !strings.Contains(err.Error(), "dictionary") {
		t.Fatalf("expected empty-dictionary failure, got %v", err)
	}
}

// TestRepositoryScan keeps the real tree covered by the same guard. The test
// runs from tests/errorcodes, so ../.. is the repository root.
func TestRepositoryScan(t *testing.T) {
	if err := run("../.."); err != nil {
		t.Fatalf("repository error-code coverage failed: %v", err)
	}
}
