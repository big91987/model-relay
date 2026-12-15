package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var relayPackageCommand = []string{"go", "test", "-race", "-count=1", "-v", "-timeout=0", "./internal/relay", "-parallel=4"}

type relaySource struct {
	defines, tests              map[string]bool
	types, receivers, variables []string
	global                      bool
	protected                   []string
}

var relayTestName = regexp.MustCompile(`\bTest([A-Z0-9_][A-Za-z0-9_]*)?\b`)

// The console client accepts both "workspace/usage" and "usage?tenant=...".
var relayReportPath = regexp.MustCompile(`(^|/)(requests|usage|audit)([/?]|$)`)

// A method may be called through an interface. Follow its receiver type
// instead of treating every implementation of e.g. Read as the same helper.
func relayDeclarations(d ast.Decl) []string {
	var names []string
	switch decl := d.(type) {
	case *ast.FuncDecl:
		if decl.Recv == nil {
			return []string{decl.Name.Name}
		}
		typ := decl.Recv.List[0].Type
		if ptr, ok := typ.(*ast.StarExpr); ok {
			typ = ptr.X
		}
		if id, ok := typ.(*ast.Ident); ok {
			return []string{id.Name}
		}
	case *ast.GenDecl:
		for _, spec := range decl.Specs {
			switch v := spec.(type) {
			case *ast.TypeSpec:
				names = append(names, v.Name.Name)
			case *ast.ValueSpec:
				for _, id := range v.Names {
					names = append(names, id.Name)
				}
			}
		}
	}
	return names
}

// Mixed files contain settlement, authorization and writes. Only report
// projections may change. All other declarations must match the base.
func reportDeclaration(filename string, d ast.Decl, names []string, sharedJoin bool) bool {
	switch filename {
	case "internal/relay/speech_store.go":
		fn, ok := d.(*ast.FuncDecl)
		return ok && fn.Recv == nil && fn.Name.Name == "enrichSpeechRows"
	case "internal/relay/ledger_export.go", "internal/relay/usage_report.go":
		if decl, ok := d.(*ast.GenDecl); ok && decl.Tok == token.VAR {
			return filename == "internal/relay/ledger_export.go" && literalColumns(decl)
		}
		// A new write can share a type or a prefix with an existing projection.
		// Only known readers and their result types can opt out of the package.
		if fn, ok := d.(*ast.FuncDecl); ok {
			if fn.Recv != nil {
				if len(names) != 1 {
					return false
				}
				switch names[0] + "." + fn.Name.Name {
				case "requestLedgerSettlement.feeStatus", "requestLedgerTotalsResult.response",
					"requestLedgerTotalsResult.accumulate", "requestLedgerTotalsResult.add":
					return true
				}
				return false
			}
			switch fn.Name.Name {
			case "scanRequestLedger", "requestFeeStatus", "containsValue", "requestLedgerTotals", "requestLedgerUsage", "requestLedgerExport":
				return true
			}
			return false
		}
		for _, name := range names {
			switch name {
			case "requestLedgerFrom":
				if sharedJoin {
					return false
				}
			case "requestLedgerSettlement", "requestLedgerSettlementProjection", "requestLedgerExportProjection",
				"requestLedgerExportResult", "requestLedgerExportLimit", "requestLedgerRow", "requestLedgerRowProjection",
				"requestLedgerTotalsResult", "requestLedgerUsageGroup", "requestLedgerUsageResult":
			default:
				return false
			}
		}
		return true
	}
	return false
}

// Follow references by declaration, not by file. A shared helper with a
// common name can add callers, but no unrelated helper's callers are needed.
func readRelaySource(filename string, data []byte, callers map[string][]string) (relaySource, bool) {
	info := relaySource{defines: map[string]bool{}, tests: map[string]bool{}}
	f, err := parser.ParseFile(token.NewFileSet(), "", data, parser.SkipObjectResolution)
	if err != nil || f.Name.Name != "relay" {
		return info, false
	}
	info.global = bytes.Contains(data, []byte("//go:")) || bytes.Contains(data, []byte("// +build"))
	for _, imp := range f.Imports {
		if imp.Name != nil && (imp.Name.Name == "_" || imp.Name.Name == ".") {
			info.global = true
		}
	}
	testFile := strings.HasSuffix(filename, "_test.go")
	sharedJoin := bytes.Contains(data, []byte("requestLedgerVisible"))
	for _, d := range f.Decls {
		decl, isGroup := d.(*ast.GenDecl)
		if isGroup && decl.Tok == token.IMPORT && filename != "internal/relay/speech_store.go" {
			continue
		}
		names := relayDeclarations(d)
		if !testFile && !reportDeclaration(filename, d, names, sharedJoin) {
			info.protected = append(info.protected, string(data[d.Pos()-1:d.End()-1]))
			continue
		}
		if len(names) == 0 {
			return info, false
		}
		if testFile && isGroup && decl.Tok == token.VAR {
			info.variables = append(info.variables, names...)
		}
		if isGroup && decl.Tok == token.TYPE {
			info.types = append(info.types, names...)
		}
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil {
			info.receivers = append(info.receivers, names...)
		}
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
			name := fn.Name.Name
			if name == "TestMain" || name == "init" {
				return info, false
			}
			if relayTestName.FindString(name) == name {
				info.tests[name] = true
			} else if strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Example") || strings.HasPrefix(name, "Fuzz") {
				info.global = true
			}
		}
		for _, name := range names {
			info.defines[name] = true
		}
		link := func(name string) {
			if callers != nil {
				callers[name] = append(callers[name], names...)
			}
		}
		ast.PreorderStack(d, nil, func(n ast.Node, stack []ast.Node) bool {
			switch id := n.(type) {
			case *ast.Ident:
				link(id.Name)
			case *ast.BasicLit:
				if id.Kind != token.STRING {
					break
				}
				value, _ := strconv.Unquote(id.Value)
				// HTTP, source checks and subprocesses can bypass Go identifiers.
				if relayReportPath.MatchString(value) && !responseField(id, stack[len(stack)-1]) {
					link("consoleReports")
				}
				if strings.Contains(value, "web/") {
					link("web/")
				}
				if strings.HasSuffix(value, ".go") {
					link(path.Base(value))
				}
				if strings.Contains(value, "Test") {
					for _, name := range relayTestName.FindAllString(value, -1) {
						link(name)
					}
				}
			case *ast.SelectorExpr:
				if id.Sel.Name == "ReadDir" {
					link("*.go")
				}
				// A dedicated subprocess worker can legitimately skip outside
				// its parent. Keep the package contract in that case.
				if id.Sel.Name == "Skip" || id.Sel.Name == "SkipNow" {
					info.global = true
				}
			}
			return true
		})
	}
	delete(info.defines, "_")
	return info, true
}

// The field in payload["usage"] is unrelated to a GET of "usage".
func responseField(lit *ast.BasicLit, parent ast.Node) bool {
	switch p := parent.(type) {
	case *ast.IndexExpr:
		return p.Index == lit
	case *ast.KeyValueExpr:
		return p.Key == lit
	}
	return false
}

// Allow only static CSV column lists, never a new initializer.
func literalColumns(d *ast.GenDecl) bool {
	if len(d.Specs) != 1 {
		return false
	}
	v := d.Specs[0].(*ast.ValueSpec)
	if len(v.Names) != 1 || v.Names[0].Name != "requestLedgerExportColumns" || len(v.Values) != 1 {
		return false
	}
	list, ok := v.Values[0].(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, v := range list.Elts {
		if lit, ok := v.(*ast.BasicLit); !ok || lit.Kind != token.STRING {
			return false
		}
	}
	return true
}

func (selection *changeSelection) refineRelayTests(tree fs.FS, rules *changeRulesFile, files []changedFile, previous func(string) ([]byte, error)) {
	if selection.Status != "ok" {
		return
	}
	var group *selectedGroup
	for i := range selection.Groups {
		g := &selection.Groups[i]
		if g.ID == relayGroupID && g.Uncapped && len(g.Commands) == 1 && slices.Equal(g.Commands[0], relayPackageCommand) {
			group = g
		}
	}
	if group == nil {
		return
	}
	changed := map[string]relaySource{}
	web, reports := false, false
	changedNames := map[string]bool{}
	for _, f := range files {
		// An explicit module or other rule can have requirements beyond these
		// files. Its tests were subsumed by the package in selectChangeGroups.
		ledger := false
		for _, r := range rules.Rules {
			if !ruleMatches(r, f.Path) {
				continue
			}
			for _, id := range r.Groups {
				switch {
				case id == "go-relay-reports" && r.ID == "relay-reports":
					reports = true
				case id == relayGroupID && r.ID == "relay-ledger":
					ledger = true
				case strings.HasPrefix(id, "go-relay-") || (id == relayGroupID && r.ID != "relay-go-tests"):
					return
				}
			}
		}
		switch {
		case ledger && f.Status == "M":
			original, err := previous(f.Path)
			if err != nil {
				return
			}
			current, err := fs.ReadFile(tree, f.Path)
			if err != nil {
				return
			}
			old, ok := readRelaySource(f.Path, original, nil)
			now, parsed := readRelaySource(f.Path, current, nil)
			if !ok || !parsed || old.global || now.global || !slices.Equal(old.protected, now.protected) {
				return
			}
			changedNames[path.Base(f.Path)] = true
			maps.Copy(changedNames, old.defines)
			maps.Copy(changedNames, now.defines)
		case f.Path == "internal/relay/console_reports.go" && reports && f.Status == "M":
		case path.Dir(f.Path) == "internal/relay" && strings.HasSuffix(f.Path, "_test.go"):
			switch f.Status {
			case "M":
				old, err := previous(f.Path)
				prior, ok := readRelaySource(f.Path, old, nil)
				if err != nil || !ok || prior.global || len(prior.variables) != 0 {
					return
				}
				changed[f.Path] = prior
			case "A", "untracked":
				changed[f.Path] = relaySource{}
			default:
				return
			}
		case strings.HasPrefix(f.Path, "web/src/"), strings.HasPrefix(f.Path, "web/tests/"):
			web = true
		case strings.HasPrefix(f.Path, "docs/"), f.Path == "README.md", strings.HasPrefix(f.Path, "tests/browser/"),
			path.Dir(f.Path) == "tests/verify" && strings.HasSuffix(f.Path, "_test.go"):
			continue
		default:
			return
		}
	}
	hasReports := len(changedNames) > 0
	if hasReports {
		changedNames["consoleReports"] = true
		changedNames["console_reports.go"] = true
		changedNames["*.go"] = true
		if cmd := rules.Groups["go-relay-reports"].Commands; len(cmd) != 1 || !slices.Equal(cmd[0], []string{"make", "verify-relay-module", "MODULE=reports"}) {
			return
		}
		const test = "internal/relay/console_summaries_test.go"
		if _, ok := changed[test]; !ok {
			changed[test] = relaySource{}
		}
	} else if reports || len(changed) == 0 {
		return
	}
	if web {
		changedNames["web/"] = true
		const test = "internal/relay/console_assets_test.go"
		if _, ok := changed[test]; !ok {
			changed[test] = relaySource{}
		}
	}
	names := affectedRelayTests(tree, changed, changedNames)
	if len(names) == 0 {
		return
	}
	slices.Sort(names)
	group.ID = "go-relay-affected"
	group.Reason = "Relay test files, transitive helper callers and HTTP smoke tests"
	command := []string{"make", "verify-relay-module", "MODULE=affected", "RELAY_CASES=" + strings.Join(names, "|")}
	if hasReports {
		command = append(command, "RELAY_REPORTS=1")
		group.Reason += "; report, ledger and speech consumers"
	}
	group.Commands = [][]string{command}
}

func affectedRelayTests(tree fs.FS, changed map[string]relaySource, roots map[string]bool) []string {
	paths, err := fs.Glob(tree, "internal/relay/*_test.go")
	if err != nil {
		return nil
	}
	var helpers []map[string]bool
	var receivers []string
	types := map[string]bool{}
	callers := map[string][]string{}
	tests, blocked := map[string]bool{}, map[string]bool{}
	for _, name := range paths {
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return nil
		}
		file, ok := readRelaySource(name, data, callers)
		if !ok {
			return nil
		}
		maps.Copy(tests, file.tests)
		for _, id := range file.types {
			types[id] = true
		}
		receivers = append(receivers, file.receivers...)
		if file.global {
			maps.Copy(blocked, file.defines)
		}
		// A change reaching a package initializer affects the whole binary.
		// An unrelated variable in an unchanged file does not.
		for _, id := range file.variables {
			blocked[id] = true
		}
		if old, ok := changed[name]; ok {
			if file.global || len(file.variables) != 0 || len(file.defines) == 0 {
				return nil
			}
			delete(changed, name)
			for id := range old.tests {
				if !file.tests[id] {
					return nil
				}
			}
			receivers = append(receivers, old.receivers...)
			maps.Copy(roots, old.defines)
			if len(file.tests) == 0 {
				helpers = append(helpers, file.defines)
			}
			maps.Copy(roots, file.defines)
		}
	}
	if len(changed) != 0 {
		return nil
	}
	// Speech jobs read ledger visibility and fee status without going
	// through the HTTP report routes. Include their tests as a family.
	if roots["consoleReports"] {
		for name := range tests {
			if strings.HasPrefix(name, "TestSpeech") {
				roots[name] = true
			}
		}
	}
	// Test methods on production types may be called via production code.
	for _, id := range receivers {
		if !types[id] {
			blocked[id] = true
		}
	}
	// Each changed helper-only file must reach a real case. Tests selected
	// by a separate change in the same diff cannot satisfy that requirement.
	for _, helper := range helpers {
		if len(relayCallers(helper, callers, tests, blocked)) == 0 {
			return nil
		}
	}
	names := relayCallers(roots, callers, tests, blocked)
	if len(names) == len(tests) {
		return nil
	}
	return names
}

func relayCallers(roots map[string]bool, callers map[string][]string, tests, blocked map[string]bool) []string {
	var names []string
	seen := map[string]bool{}
	for len(roots) > 0 {
		for id := range roots {
			delete(roots, id)
			if blocked[id] {
				return nil
			}
			if tests[id] {
				names = append(names, id)
			}
			seen[id] = true
			for _, caller := range callers[id] {
				if !seen[caller] {
					roots[caller] = true
				}
			}
		}
	}
	return names
}
