package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type consoleManifest struct {
	SourceSHA256 string   `json:"source_sha256"`
	Entry        string   `json:"entry"`
	CSS          []string `json:"css"`
	Files        []string `json:"files"`
}

func readConsoleManifest(t *testing.T) consoleManifest {
	t.Helper()
	data, err := fs.ReadFile(assets, "web/dist/asset-manifest.json")
	if err != nil {
		t.Fatal("console manifest missing; run make console-build")
	}
	var manifest consoleManifest
	if err = json.Unmarshal(data, &manifest); err != nil {
		t.Fatal("console manifest invalid")
	}
	return manifest
}

func consoleSourceDigest(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..")
	names := []string{"web/index.html", "web/tsconfig.json", "web/vite.config.ts", "web/scripts/asset-manifest.mjs", "web/scripts/console-build.mjs", "web/scripts/source-digest.mjs", "web/scripts/theme-init-build.mjs", "package.json", "package-lock.json"}
	err := filepath.WalkDir(filepath.Join(root, "web", "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if strings.Contains(filepath.Base(relative), ".test.") {
			return nil
		}
		names = append(names, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	hash := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		hash.Write([]byte(name))
		hash.Write([]byte{0})
		hash.Write([]byte(strconv.Itoa(len(data))))
		hash.Write([]byte{0})
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func TestConsoleAssetsMatchSources(t *testing.T) {
	manifest := readConsoleManifest(t)
	if manifest.SourceSHA256 != consoleSourceDigest(t) {
		t.Fatal("embedded console assets are stale; run make console-build")
	}
	if manifest.Entry == "" || !strings.HasPrefix(manifest.Entry, "assets/") {
		t.Fatal("manifest entry missing")
	}
	themeScript := false
	for _, name := range manifest.Files {
		if name == "assets/theme-init.js" {
			themeScript = true
		}
	}
	if !themeScript {
		t.Fatal("manifest must include the pre-paint theme script")
	}
	for _, name := range append([]string{manifest.Entry}, manifest.CSS...) {
		if _, err := fs.ReadFile(assets, "web/dist/"+name); err != nil {
			t.Fatalf("manifest asset %s unavailable", name)
		}
	}
	if manifest.Entry == "assets/theme-init.js" {
		t.Fatal("the pre-paint theme script must not be selected as the module entry")
	}
}

func TestConsoleIndexCSP(t *testing.T) {
	index, err := fs.ReadFile(assets, "web/dist/index.html")
	if err != nil {
		t.Fatal("console index missing")
	}
	text := string(index)
	for _, forbidden := range []string{"<style", " on", "eval(", "new Function", "http://", "https://"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("console index contains forbidden inline or external content: %q", forbidden)
		}
	}
	// Two same-origin external scripts (pre-paint theme + module entry) are
	// legitimate; only a script tag without src, i.e. inline code, is forbidden.
	scriptTags := regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`)
	for _, match := range scriptTags.FindAllStringSubmatch(text, -1) {
		if !strings.Contains(match[1], "src=") {
			t.Fatal("console index must not contain inline scripts")
		}
	}
	// The saved theme must be applied by a same-origin blocking script before
	// the module entry paints, otherwise a stored dark mode flashes light.
	themeTag := strings.Index(text, `src="/admin/assets/theme-init.js"`)
	moduleTag := strings.Index(text, `type="module"`)
	if themeTag < 0 {
		t.Fatal("console index must load the pre-paint theme script")
	}
	if moduleTag < 0 || themeTag > moduleTag {
		t.Fatal("theme initialization must precede the module entry")
	}
	if _, err := fs.ReadFile(assets, "web/dist/assets/theme-init.js"); err != nil {
		t.Fatal("pre-paint theme script missing from the build")
	}
	for _, file := range []string{"web/dist/" + readConsoleManifest(t).Entry} {
		if _, err := fs.ReadFile(assets, file); err != nil {
			t.Fatal("console entry asset missing")
		}
	}
}

func TestConsoleServesOnlyReactAssets(t *testing.T) {
	store, _ := consoleInstallation(t)
	server := New(store, Config{Authority: "console.test"})
	get := func(path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "http://console.test"+path, nil)
		request.Host = "console.test"
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		return response
	}
	for _, path := range []string{"/admin/workspace.js", "/admin/workspace.css", "/admin/app.js", "/admin/style.css", "/admin/legacy/deep"} {
		if response := get(path); response.Code != 404 {
			t.Fatalf("legacy or unknown asset %s must be 404, got %d", path, response.Code)
		}
	}
	for _, path := range []string{"/", "/admin", "/admin/", "/admin/accept"} {
		response := get(path)
		if response.Code != 200 || !strings.Contains(response.Body.String(), "<div id=\"root\">") {
			t.Fatalf("console entry %s must serve the React shell, got %d", path, response.Code)
		}
		// A non-HTML entry type makes the browser download the console shell
		// instead of rendering it, so every entry path must stay text/html.
		if kind := response.Header().Get("Content-Type"); kind != "text/html; charset=utf-8" {
			t.Fatalf("console entry %s content type = %q, want text/html; charset=utf-8", path, kind)
		}
	}
	manifest := readConsoleManifest(t)
	kinds := map[string]string{manifest.Entry: "text/javascript; charset=utf-8", "assets/theme-init.js": "text/javascript; charset=utf-8"}
	for _, name := range manifest.CSS {
		kinds[name] = "text/css; charset=utf-8"
	}
	for name, want := range kinds {
		response := get("/admin/" + name)
		if response.Code != 200 {
			t.Fatalf("console asset %s must be served, got %d", name, response.Code)
		}
		if kind := response.Header().Get("Content-Type"); kind != want {
			t.Fatalf("console asset %s content type = %q, want %q", name, kind, want)
		}
	}
	if response := get("/admin/assets/../../relay.go"); response.Code != 404 {
		t.Fatal("asset traversal must be rejected")
	}
}

// The product console is a schema 3 feature. A schema 2 compatibility
// installation may keep serving the API for the old credential, but the
// browser entry points must stay 404 until the explicit console upgrade.
func TestConsoleUnavailableBeforeSchemaThree(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	key := filepath.Join(root, "key")
	if _, err := Init(directory, key); err != nil {
		t.Fatal("schema 2 init", err)
	}
	store, err := Open(directory, key)
	if err != nil {
		t.Fatal("schema 2 open", err)
	}
	defer store.Close()
	if store.Schema != 2 {
		t.Fatalf("fixture schema = %d, want 2", store.Schema)
	}
	server := New(store, Config{Authority: "console.test"})
	for _, path := range []string{"/", "/admin", "/admin/", "/admin/accept"} {
		request := httptest.NewRequest("GET", "http://console.test"+path, nil)
		request.Host = "console.test"
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != 404 {
			t.Fatalf("schema 2 must not serve a console at %s, got %d", path, response.Code)
		}
	}
}
