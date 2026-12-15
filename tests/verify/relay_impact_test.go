package main

import (
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const relayRoot = "internal/relay/"

func relayTests(files map[string]string) fstest.MapFS {
	tree := fstest.MapFS{}
	for name, text := range files {
		tree[relayRoot+name] = &fstest.MapFile{Data: []byte("package relay\nimport \"testing\"\n" + text)}
	}
	return tree
}

func TestChangeFollowsRelayTestHelpers(t *testing.T) {
	before := relayTests(map[string]string{
		"alpha_test.go": "func price() int { return 1 }; func TestAlpha(t *testing.T) {}",
	})
	after := relayTests(map[string]string{
		"alpha_test.go":   "func price() int { return 2 }; func TestAlpha(t *testing.T) {}",
		"helpers_test.go": "func checkPrice(t *testing.T) { if price()!=1 { t.Fatal() } }",
		"budget_test.go":  "func TestBudget(t *testing.T) { checkPrice(t) }",
		"other_test.go":   "func TestUnrelated(t *testing.T) {}",
	})
	files := []changedFile{{Path: relayRoot + "alpha_test.go", Status: "M"}}
	selection := selectChangeGroups(loadProjectChangeRules(t), files)
	selection.refineRelayTests(after, loadProjectChangeRules(t), files, func(p string) ([]byte, error) { return fs.ReadFile(before, p) })
	want := [][]string{{"make", "verify-relay-module", "MODULE=affected", "RELAY_CASES=TestAlpha|TestBudget"}}
	if got := selection.Groups[len(selection.Groups)-1].Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("want changed test and transitive caller without unrelated tests, got %v", got)
	}
}

func TestChangeDoesNotNarrowUncertainRelayTests(t *testing.T) {
	const prior = "func TestFirst(t *testing.T) {}; func TestSecond(t *testing.T) {}"
	rules := loadProjectChangeRules(t)
	for _, tc := range []struct{ name, original, current string }{
		{"missing baseline", "", prior},
		{"removed test", prior, "func TestFirst(t *testing.T){}"},
		{"removed initializer", "func init(){}; " + prior, prior},
		{"package state", prior, "var mode=1; " + prior},
		{"indirect build input", prior, "//go:embed config.json\nvar data []byte\n" + prior},
		{"source failed to parse", prior, "func"},
		{"non ASCII case", prior, prior + "; func Test金额(t *testing.T){}"},
		{"example", prior, prior + "; func ExampleLedger(){}"},
		{"fuzz seeds", prior, prior + "; func FuzzDecode(f *testing.F){}"},
		{"worker only", prior, prior + "; func TestWorker(t *testing.T){t.Skip(\"subprocess\")}"},
		{"unreachable helper", "func helper(){}", "func helper(){println(1)}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := relayTests(map[string]string{"alpha_test.go": tc.original})
			if tc.original == "" {
				delete(before, relayRoot+"alpha_test.go")
			}
			after := relayTests(map[string]string{"alpha_test.go": tc.current, "other_test.go": "func TestOther(t *testing.T) {}"})
			files := []changedFile{{Path: relayRoot + "alpha_test.go", Status: "M"}}
			s := selectChangeGroups(rules, files)
			s.refineRelayTests(after, loadProjectChangeRules(t), files, func(p string) ([]byte, error) { return fs.ReadFile(before, p) })
			if s.Groups[len(s.Groups)-1].ID != relayGroupID {
				t.Fatalf("must keep package: %v", s)
			}
		})
	}
}

func TestChangeKeepsAssetsAndOtherScopes(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"added_test.go":          "func TestFeature(t *testing.T) {}",
		"console_assets_test.go": "func TestEmbeddedConsole(t *testing.T) {}",
		"unrelated_test.go":      "func TestOther(t *testing.T) {}",
	})
	files := []changedFile{{Path: relayRoot + "added_test.go", Status: "untracked"}, {Path: "web/src/shared/ui.tsx", Status: "M"}}
	plan := selectChangeGroups(rules, files)
	plan.refineRelayTests(tree, rules, files, nil)
	ids := selectionGroupIDs(plan)
	if !reflect.DeepEqual(ids, []string{"core", "node-react-components", "browser-console-quick", "go-relay-affected"}) || plan.Groups[3].Commands[0][3] != "RELAY_CASES=TestEmbeddedConsole|TestFeature" {
		t.Fatalf("missing affected tests or UI gates: %v", plan)
	}
	for _, path := range []string{relayRoot + "server.go", "internal/routingpolicy/a.go", "Makefile", "tests/change-rules.json", relayRoot + "console_reports.go", "unknown.file"} {
		all := append(files, changedFile{Path: path, Status: "M"})
		s := selectChangeGroups(rules, all)
		s.refineRelayTests(tree, rules, all, nil)
		if s.Groups[len(s.Groups)-1].ID != relayGroupID {
			t.Errorf("lost whole package for %s", path)
		}
	}
}

func TestChangeFollowsTestMethodAndPreviousHelper(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"stub_test.go":      "func (s *stub) Read(){}; func TestDirect(t *testing.T){}",
		"types_test.go":     "type stub struct{}",
		"moved_test.go":     "func helper(){}; func TestUsesOldName(t *testing.T){ helper() }",
		"client_test.go":    "func TestInterface(t *testing.T){ var x interface{Read()} = &stub{}; x.Read() }",
		"unrelated_test.go": "func TestOther(t *testing.T){}",
	})
	files := []changedFile{{Path: relayRoot + "stub_test.go", Status: "M"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, func(string) ([]byte, error) {
		return []byte("package relay\nfunc helper(){}; func TestDirect(t *testing.T){}"), nil
	})
	got := s.Groups[len(s.Groups)-1].Commands[0]
	if got[len(got)-1] != "RELAY_CASES=TestDirect|TestInterface|TestUsesOldName" {
		t.Fatalf("incomplete test dependency closure: %v", got)
	}
}

func TestChangeFollowsRecoveryWorkerLaunchedByName(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"worker_test.go":    "func TestRecoveryWorker(t *testing.T){}",
		"recovery_test.go":  "func TestRecovery(t *testing.T){ _ = \"-test.run=^TestRecoveryWorker$\" }",
		"unrelated_test.go": "func TestOther(t *testing.T){}",
	})
	files := []changedFile{{Path: relayRoot + "worker_test.go", Status: "A"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, nil)
	got := s.Groups[len(s.Groups)-1].Commands[0]
	if got[len(got)-1] != "RELAY_CASES=TestRecovery|TestRecoveryWorker" {
		t.Fatalf("isolated worker lost its parent: %v", got)
	}
}

func TestChangeKeepsReportConsumers(t *testing.T) {
	rules := loadProjectChangeRules(t)
	after := relayTests(map[string]string{
		"console_summaries_test.go": "func TestNewReport(t *testing.T){}",
		"consumer_test.go":          "func TestCaller(t *testing.T){ requestLedgerExport() }",
		"routes_test.go":            `func detail(){ get("workspace/requests/"+id) }; func usage(){ get("/admin/workspace/usage?tenant=one") }`,
		"other_http_test.go":        `func TestVector(t *testing.T){ detail() }; func TestMeter(t *testing.T){ usage() }; func TestAudit(t *testing.T){ get("workspace/audit") }; func TestNoReport(t *testing.T){ get("workspace/keys") }`,
		"unrelated_test.go":         "func TestOther(t *testing.T){}",
		"ledger_export.go":          "func requestLedgerExport(){}",
	})
	files := []changedFile{{Path: relayRoot + "ledger_export.go", Status: "M"}, {Path: relayRoot + "console_reports.go", Status: "M"}, {Path: relayRoot + "console_summaries_test.go", Status: "A"}}
	previous := func(p string) ([]byte, error) { return fs.ReadFile(after, p) }
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(after, rules, files, previous)
	got := s.Groups[len(s.Groups)-1]
	if got.ID != "go-relay-affected" || !reflect.DeepEqual(got.Commands, [][]string{{"make", "verify-relay-module", "MODULE=affected", "RELAY_CASES=TestAudit|TestCaller|TestMeter|TestNewReport|TestVector", "RELAY_REPORTS=1"}}) || s.Groups[1].ID != "browser-console-quick" {
		t.Fatalf("lost reporting, direct consumers or browser regression: %v", s)
	}
	for _, shared := range []string{"console_collection.go", "speech_store.go", "accounting.go", "routing.go", "new_service.go"} {
		all := append(files, changedFile{Path: relayRoot + shared, Status: "M"})
		s = selectChangeGroups(rules, all)
		s.refineRelayTests(after, rules, all, previous)
		if s.Groups[len(s.Groups)-1].ID != relayGroupID {
			t.Fatalf("%s lost package coverage: %v", shared, s)
		}
	}
}

func TestChangeKeepsShortReportRoutesAndSourceChecks(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"ledger_export.go":          "func requestLedgerTotals(){}",
		"console_summaries_test.go": "func TestReport(t *testing.T){}",
		"speech_test.go":            "func TestSpeechAsyncSettlement(t *testing.T){}",
		"video_test.go":             `func TestAudit(t *testing.T){ api("audit?tenant="+id) }; func TestUsage(t *testing.T){ api("usage?"+query) };func TestRequests(t *testing.T){ call("GET","requests") };func TestNotARequest(t *testing.T){ show(payload["usage"], map[string]int{"requests": 3}) }`,
		"ownership_test.go":         `func TestSource(t *testing.T){ check("ledger_export.go") }; func TestPackage(t *testing.T){ entries,_:=os.ReadDir("."); inspect(entries) }`,
		"other_test.go":             "func TestOther(t *testing.T){}",
	})
	files := []changedFile{{Path: relayRoot + "ledger_export.go", Status: "M"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, func(p string) ([]byte, error) { return fs.ReadFile(tree, p) })
	got := s.Groups[len(s.Groups)-1]
	if got.ID != "go-relay-affected" || got.Commands[0][3] != "RELAY_CASES=TestAudit|TestPackage|TestReport|TestRequests|TestSource|TestSpeechAsyncSettlement|TestUsage" {
		t.Fatalf("short HTTP paths and checks that read Go source must be included: %v", got)
	}
}

func TestChangeKeepsOnlyWebReadersAndTheirCallers(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"console_assets_test.go": "func TestAssets(t *testing.T){}",
		"new_test.go":            "func TestNew(t *testing.T){}",
		"ui_test.go":             `func webSource(){ read("../../web/src/app.tsx") }; func TestUI(t *testing.T){ webSource() };func TestOther(t *testing.T){}`,
	})
	files := []changedFile{{Path: relayRoot + "new_test.go", Status: "A"}, {Path: "web/src/shared/ui.tsx", Status: "M"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, nil)
	got := s.Groups[len(s.Groups)-1]
	if got.ID != "go-relay-affected" || got.Commands[0][3] != "RELAY_CASES=TestAssets|TestNew|TestUI" {
		t.Fatalf("reading one TSX file pulled in unrelated tests: %v", got)
	}
}

func TestChangeDoesNotFollowUnrelatedHelperInConsumer(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := relayTests(map[string]string{
		"added_test.go":    "func newLimit()int{return 3}",
		"consumer_test.go": "func TestLimit(t *testing.T){ _=newLimit() };func response(){}",
		"other_test.go":    "func TestOther(t *testing.T){ response() }",
		"distant_test.go":  "func TestDistant(t *testing.T){}",
	})
	files := []changedFile{{Path: relayRoot + "added_test.go", Status: "A"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, nil)
	got := s.Groups[len(s.Groups)-1].Commands[0]
	if got[len(got)-1] != "RELAY_CASES=TestLimit" {
		t.Fatalf("followed a helper unrelated to the changed code: %v", got)
	}
}

func TestReportReadDoesNotCoverStoreWritesOrScope(t *testing.T) {
	const columns = "var requestLedgerExportColumns = []string{\"id\"}"
	const speech = "func enrichSpeechRows(){ println(1) }; func charge(){}"
	const visibility = "type requestLedgerExportScope struct{}; func(s requestLedgerExportScope) predicate(){}"
	const source = "func requestLedgerVisible()string{return requestLedgerFrom}; const requestLedgerFrom = \"JOIN\""
	rules := loadProjectChangeRules(t)
	for _, tc := range []struct {
		name, file, old, now string
		narrow               bool
	}{
		{"CSV columns", "ledger_export.go", columns, "var requestLedgerExportColumns = []string{\"id\",\"type\"}", true},
		{"runtime initializer", "ledger_export.go", columns, "var requestLedgerExportColumns = load()", false},
		{"speech read only", "speech_store.go", speech, "func enrichSpeechRows(){ println(2) }; func charge(){}", true},
		{"also writes", "speech_store.go", speech, "func enrichSpeechRows(){ println(2) }; func charge(){println(2)}", false},
		{"visibility", "ledger_export.go", visibility, "type requestLedgerExportScope struct{}; func(s requestLedgerExportScope) predicate(){panic(1)}", false},
		{"visibility input", "ledger_export.go", source, "func requestLedgerVisible()string{return requestLedgerFrom}; const requestLedgerFrom = \"OTHER\"", false},
		{"new write shares a prefix", "ledger_export.go", columns, columns + "; func requestLedgerUpdate() { change() }", false},
		{"foreign method", "usage_report.go", "type requestLedgerTotalsResult struct{}", "type requestLedgerTotalsResult struct{}; func (v requestLedgerTotalsResult) save(){}", false},
		{"unowned service", "ledger_export.go", "func save(){}", "func save(){panic(1)}", false},
		{"fee state", "ledger_export.go", "func feeStatus(){}", "func feeStatus(){panic(1)}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := relayTests(map[string]string{tc.file: tc.old})
			tree := relayTests(map[string]string{tc.file: tc.now, "console_summaries_test.go": "func TestReports(t *testing.T){}", "unrelated_test.go": "func TestOther(t *testing.T){}"})
			files := []changedFile{{Path: relayRoot + tc.file, Status: "M"}}
			s := selectChangeGroups(rules, files)
			s.refineRelayTests(tree, rules, files, func(p string) ([]byte, error) { return fs.ReadFile(before, p) })
			want := relayGroupID
			if tc.narrow {
				want = "go-relay-affected"
			}
			if s.Groups[len(s.Groups)-1].ID != want {
				t.Fatalf("want %s; got %v", want, s)
			}
		})
	}
}

func TestEachChangedTestFileNeedsCoverage(t *testing.T) {
	rules := loadProjectChangeRules(t)
	for _, src := range []string{
		"func orphanedHelper(){}",
		"func(s *Service) helper(){};func TestOwn(t *testing.T){}",
		"func TestUnsupported(t *testing.T){};\n//go:linkname f service\nfunc f()",
	} {
		tree := relayTests(map[string]string{
			"a_test.go": "func TestOtherChange(t *testing.T){}",
			"b_test.go": src,
			"c_test.go": "func TestUnrelated(t *testing.T){}",
		})
		files := []changedFile{{Path: relayRoot + "a_test.go", Status: "A"}, {Path: relayRoot + "b_test.go", Status: "A"}}
		s := selectChangeGroups(rules, files)
		s.refineRelayTests(tree, rules, files, nil)
		if s.Groups[len(s.Groups)-1].ID != relayGroupID {
			t.Errorf("unresolved test file narrowed: %s", src)
		}
	}
}

func TestChangeFollowsPackageInitializationOnlyWhenAffected(t *testing.T) {
	rules := loadProjectChangeRules(t)
	for _, tc := range []struct{ value, group string }{
		{"1", "go-relay-affected"},
		{"serviceMode()", relayGroupID},
	} {
		tree := relayTests(map[string]string{
			"helper_test.go": "func serviceMode() int{return 0}",
			"client_test.go": "var saved=" + tc.value + ";func TestClient(t *testing.T){serviceMode()}",
			"other_test.go":  "func TestOther(t *testing.T){}",
		})
		files := []changedFile{{Path: relayRoot + "helper_test.go", Status: "A"}}
		s := selectChangeGroups(rules, files)
		s.refineRelayTests(tree, rules, files, nil)
		if got := s.Groups[len(s.Groups)-1].ID; got != tc.group {
			t.Fatalf("initializer %s: %s", tc.value, got)
		}
	}
}

// These consumers run the reporting code through other APIs or inspect
// its source. None can be inferred from the report test prefixes alone.
func TestChangeIncludesIndirectLedgerConsumers(t *testing.T) {
	rules := loadProjectChangeRules(t)
	tree := os.DirFS("../..")
	files := []changedFile{{Path: relayRoot + "ledger_export.go", Status: "M"}}
	s := selectChangeGroups(rules, files)
	s.refineRelayTests(tree, rules, files, func(p string) ([]byte, error) { return fs.ReadFile(tree, p) })
	g := s.Groups[len(s.Groups)-1]
	if g.ID != "go-relay-affected" || !g.Uncapped {
		t.Fatalf("expected the incremental ledger group, got %s", g.ID)
	}
	names := strings.Split(strings.TrimPrefix(g.Commands[0][3], "RELAY_CASES="), "|")
	for _, n := range []string{"TestConsoleAccountingInProcess", "TestConsoleUnsettledAdmissionRecovery", "TestEmbeddingsRateDimensionsActualHTTP", "TestVideoMultipartContract", "TestSpeechPolicyOwnsNoSql"} {
		if !slices.Contains(names, n) {
			t.Errorf("ledger checks lost %s", n)
		}
	}
}
