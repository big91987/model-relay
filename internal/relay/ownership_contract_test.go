package relay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// ownershipViolations parses Go source (real or synthetic) and reports forbidden
// imports, basic string literals and calls inside an optional named function.
// It is deliberately AST-based: a comment or a renamed helper is not mistaken
// for the operation it describes.
func ownershipViolations(source, filename, function string, forbidden []string, imports []string) []string {
	violations := []string{}
	file, err := parser.ParseFile(token.NewFileSet(), filename, source, 0)
	if err != nil {
		return []string{filename + ": parse error: " + err.Error()}
	}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		for _, forbiddenImport := range imports {
			if path == forbiddenImport || strings.HasPrefix(path, forbiddenImport+"/") {
				violations = append(violations, filename+": forbidden import "+path)
			}
		}
	}
	check := func(node ast.Node) {
		ast.Inspect(node, func(current ast.Node) bool {
			switch value := current.(type) {
			case *ast.BasicLit:
				if value.Kind != token.STRING {
					return true
				}
				text, _ := strconv.Unquote(value.Value)
				for _, literal := range forbidden {
					if strings.Contains(text, literal) {
						violations = append(violations, filename+": forbidden literal "+literal)
					}
				}
			case *ast.SelectorExpr:
				if value.Sel.Name == "BeginTx" {
					violations = append(violations, filename+": forbidden call BeginTx")
				}
			}
			return true
		})
	}
	if function == "" {
		check(file)
		return violations
	}
	found := false
	for _, declaration := range file.Decls {
		handler, ok := declaration.(*ast.FuncDecl)
		if !ok || handler.Name.Name != function {
			continue
		}
		found = true
		check(handler)
	}
	if !found {
		violations = append(violations, filename+": function "+function+" not found")
	}
	return violations
}

func relaySource(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(name, err)
	}
	return string(data)
}

var decisionWrites = []string{"INSERT INTO request_route_decisions", "INSERT INTO route_selection_evidence", "INSERT INTO request_attempts"}

// TestRoutingSelectionOwnsNoPersistence: selection and orchestration files may
// read facts but must not own the decision/evidence/attempt transaction, and no
// part of the selection path may open a write transaction.
func TestRoutingSelectionOwnsNoPersistence(t *testing.T) {
	for _, file := range []string{"routing.go", "routed_proxy.go", "routing_latency.go"} {
		if violations := ownershipViolations(relaySource(t, file), file, "", decisionWrites, nil); len(violations) > 0 {
			t.Fatalf("selection path owns persistence: %v", violations)
		}
	}
	store := relaySource(t, "routing_attempt_store.go")
	for _, marker := range append(decisionWrites, "func (store *Store) recordRouteAttempt(") {
		if !strings.Contains(store, marker) {
			t.Fatalf("routing_attempt_store.go missing %q", marker)
		}
	}
}

// TestSpeechPolicyOwnsNoSql: the admission rule is pure; fact reads belong to
// the storage owner, and the shared log composes clone voices through the clone
// capability instead of selecting from its table.
func TestSpeechPolicyOwnsNoSql(t *testing.T) {
	policy := relaySource(t, "speech_policy.go")
	violations := ownershipViolations(policy, "speech_policy.go", "", []string{"FROM ", "INSERT INTO ", "UPDATE "}, []string{"database/sql"})
	if len(violations) > 0 {
		t.Fatalf("speech policy owns SQL: %v", violations)
	}
	enrich := ownershipViolations(relaySource(t, "speech_store.go"), "speech_store.go", "enrichSpeechRows", []string{"speech_clone_jobs"}, nil)
	if len(enrich) > 0 {
		t.Fatalf("shared log reads the clone table: %v", enrich)
	}
	if !strings.Contains(relaySource(t, "speech_clone_store.go"), "func speechCloneVoiceIDs(") {
		t.Fatal("speech_clone_store.go must provide speechCloneVoiceIDs")
	}
	if !strings.Contains(relaySource(t, "speech_store.go"), "func readSpeechAdmissionFacts(") {
		t.Fatal("speech_store.go must own readSpeechAdmissionFacts")
	}
}

// TestPricePublishOwnsItsRules: the console transport decodes and maps; the
// publish operation owns the rules and the price insert.
func TestPricePublishOwnsItsRules(t *testing.T) {
	codes := []string{"INSERT INTO prices", "all_candidate_prices_required", "duplicate_price", "tenant_rates_must_match", "invalid_rate"}
	violations := ownershipViolations(relaySource(t, "console_api.go"), "console_api.go", "manageModelFinance", codes, nil)
	if len(violations) > 0 {
		t.Fatalf("console transport owns publication rules: %v", violations)
	}
	publish := relaySource(t, "pricing_publish.go")
	for _, marker := range append(codes, "func publishPrices(") {
		if !strings.Contains(publish, marker) {
			t.Fatalf("pricing_publish.go missing %q", marker)
		}
	}
}

// TestOwnershipCheckerRejectsSyntheticViolations proves each rule can fail:
// the checker is not a tautology over the current source.
func TestOwnershipCheckerRejectsSyntheticViolations(t *testing.T) {
	synthetic := `package relay
import "database/sql"
func begin() { _ = sql.ErrNoRows; db.BeginTx(ctx, nil); _ = "INSERT INTO request_attempts VALUES(1)" }
`
	violations := ownershipViolations(synthetic, "synthetic.go", "begin", []string{"INSERT INTO request_attempts"}, []string{"database/sql"})
	joined := strings.Join(violations, "\n")
	for _, expected := range []string{"forbidden import database/sql", "forbidden call BeginTx", "forbidden literal INSERT INTO request_attempts"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("checker missed %q: %v", expected, violations)
		}
	}
	targeted := ownershipViolations(synthetic, "synthetic.go", "missing", nil, nil)
	if len(targeted) != 1 || !strings.Contains(targeted[0], "not found") {
		t.Fatalf("missing function not reported: %v", targeted)
	}
}
