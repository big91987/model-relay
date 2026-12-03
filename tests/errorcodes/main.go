// Command errorcodes checks that every server error code reachable from the
// management API has a Simplified Chinese dictionary entry in the React
// console. It only reads source; it never executes product code.
//
// The checker fails closed: an empty source set or an empty code set is an
// error, never a silent pass. Otherwise renaming or relocating the scanned
// package would make the gate report "0 codes" and still exit 0.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// codeArguments maps a helper to the zero-based index of the call argument
// that carries the UI visible error code. The index matters because some
// helpers also take a record *state* (for example
// fail(status, state, code)); scanning every string literal would treat a new
// state such as "canceled" as a missing error code and fail the gate falsely.
var codeArguments = map[string]int{
	"failure": 2, // failure(writer, status, code, id)
	"reject":  1, // reject(status, code)
	"fail":    2, // fail(status, state, code)
	"respond": 2, // respond(status, state, code)
}

// returnCodeIndex maps a function that *produces* codes through return
// statements to the index of the code in its result tuple. Codes returned
// this way are forwarded through dynamic variables, so the call sites cannot
// expose them as literals.
var returnCodeIndex = map[string]int{
	"validateRequest":            3, // (map, alias, stream, code)
	"classify":                   2, // (status, state, code)
	"admit":                      0, // (code, status, id)
	"beginAttempt":               2, // (candidate, attempt, code)
	"authorizeModel":             1, // (allowed, code)
	"validateSpeechInput":        0, // (code, text)
	"admitCharacterReservation":  0, // (code, status)
	"admitReservation":           0, // (code, status)
	"speechProviderCode":         0, // code
	"speechHTTPCode":             0, // code
	"reconcileSpeechSynthesis":   1, // (projection, code, status)
	"validateVideoInput":         0, // (code)
	"videoCandidateCode":         0, // (code)
	"videoRouteFor":              1, // (videoRoute, code)
	"videoAgreeOnProvider":       1, // (provider, code)
	"videoConfiguredRouteCode":   0, // (code)
	"videoAuthorizationFactsFor": 1, // (facts, code)
	"videoAuthorizedModel":       1, // (allowed, code)
	"videoModelWriteGate":        0, // (code)
	"arkCodeFor":                 0, // (productCode)
	"providerCodeFor":            0, // (productCode)
}

// ignored lists literals that the AST shape cannot distinguish from product
// codes, with the reason. Each entry is reviewed by the code reviewer.
var ignored = map[string]string{
	"get":    "HTTP method name, not an error code",
	"post":   "HTTP method name, not an error code",
	"patch":  "HTTP method name, not an error code",
	"put":    "HTTP method name, not an error code",
	"delete": "HTTP method name, not an error code",
}

var codeShape = regexp.MustCompile(`^[a-z][a-z0-9_]{2,}$`)

func main() {
	if err := run("."); err != nil {
		os.Stderr.WriteString("errorcodes: " + err.Error() + "\n")
		os.Exit(1)
	}
}

// run scans root and returns an error for every condition that must fail the
// gate. It is separated from main so the empty-scan guards can be tested.
func run(root string) error {
	pattern := filepath.Join(root, "internal", "relay", "*.go")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return err
	}
	files := make([]string, 0, len(matches))
	for _, name := range matches {
		if !strings.HasSuffix(name, "_test.go") {
			files = append(files, name)
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("no Go sources matched %s; refusing to report empty coverage", pattern)
	}
	found := map[string]bool{}
	set := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", name, err)
		}
		collectFile(found, file)
	}
	if len(found) == 0 {
		return fmt.Errorf("no error code literals discovered in %d source files; the scan shape must have drifted", len(files))
	}
	dictionary, err := readDictionary(filepath.Join(root, "web", "src", "shared", "error-codes.ts"))
	if err != nil {
		return err
	}
	var missing []string
	for code := range found {
		if _, ok := dictionary[code]; !ok {
			missing = append(missing, code)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return fmt.Errorf("missing console dictionary entries: %s", strings.Join(missing, ", "))
	}
	var unused []string
	for code := range dictionary {
		if !found[code] {
			unused = append(unused, code)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		os.Stderr.WriteString("note: dictionary entries without a static source literal (dynamic or historical): " + strings.Join(unused, ", ") + "\n")
	}
	os.Stdout.WriteString("error code coverage: " + strconv.Itoa(len(found)) + " codes\n")
	return nil
}

func collectFile(found map[string]bool, file *ast.File) {
	ast.Inspect(file, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.CallExpr:
			index, ok := codeArguments[calleeName(value.Fun)]
			if !ok || index < 0 || index >= len(value.Args) {
				return true
			}
			collect(found, value.Args[index])
		case *ast.AssignStmt:
			for index, target := range value.Lhs {
				if identifier, ok := target.(*ast.Ident); ok && identifier.Name == "code" && index < len(value.Rhs) {
					collect(found, value.Rhs[index])
				}
			}
		case *ast.BinaryExpr:
			if value.Op != token.EQL && value.Op != token.NEQ {
				return true
			}
			if identifier, ok := value.X.(*ast.Ident); ok && identifier.Name == "code" {
				collect(found, value.Y)
			}
			if identifier, ok := value.Y.(*ast.Ident); ok && identifier.Name == "code" {
				collect(found, value.X)
			}
		case *ast.FuncDecl:
			index, ok := returnCodeIndex[value.Name.Name]
			if !ok || value.Body == nil {
				return true
			}
			ast.Inspect(value.Body, func(inner ast.Node) bool {
				if statement, ok := inner.(*ast.ReturnStmt); ok && index < len(statement.Results) {
					collect(found, statement.Results[index])
				}
				return true
			})
		}
		return true
	})
}

func calleeName(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.SelectorExpr:
		return value.Sel.Name
	}
	return ""
}

// collect records a code only when the node is a string literal with the code
// shape. Dynamic expressions are left to the dictionary "unused" note.
func collect(found map[string]bool, node ast.Expr) {
	literal, ok := node.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil || !codeShape.MatchString(value) {
		return
	}
	if _, skip := ignored[value]; skip {
		return
	}
	found[value] = true
}

var entry = regexp.MustCompile(`"([a-z][a-z0-9_]{2,})"\s*:\s*"`)

func readDictionary(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read dictionary: %w", err)
	}
	dictionary := map[string]bool{}
	for _, match := range entry.FindAllStringSubmatch(string(data), -1) {
		dictionary[match[1]] = true
	}
	if len(dictionary) == 0 {
		return nil, fmt.Errorf("dictionary %s is empty", path)
	}
	return dictionary, nil
}
