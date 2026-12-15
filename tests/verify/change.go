package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Change-based verification selection (make verify-change). The selection
// rules live in the project-owned data file tests/change-rules.json; this
// file only implements baseline resolution, candidate diff computation,
// selection, and execution inside the standard isolated candidate.

const changeRulesPath = "tests/change-rules.json"

const coreGroupID = "core"
const fullQuickGroupID = "full-quick"
const relayGroupID = "go-relay"

type changeRulesFile struct {
	Version  int                    `json:"version"`
	Groups   map[string]changeGroup `json:"groups"`
	Rules    []changeRule           `json:"rules"`
	Fallback changeFallback         `json:"fallback"`
}

type changeGroup struct {
	Commands           [][]string  `json:"commands"`
	NeedsNodeDeps      bool        `json:"needs_node_deps,omitempty"`
	Uncapped           bool        `json:"uncapped,omitempty"`
	BudgetMilliseconds int64       `json:"budget_ms"`
	Post               *changePost `json:"post,omitempty"`
}

// changePost marks a group that never joins ordinary rule selection. It runs
// only after every selected controlled group succeeded, and only when its
// private configuration is explicitly present. requires_env names the variable
// the entry reads inside its own test process; the value never enters the
// selection logic or the log.
type changePost struct {
	RequiresEnv string `json:"requires_env"`
	ReportEnv   string `json:"report_env,omitempty"`
	ReportName  string `json:"report_name,omitempty"`
	// DefaultPath is the workspace-relative private file used when the
	// declared environment variable is not set. An empty value falls back to
	// the historical speech reference path.
	DefaultPath string `json:"default_path,omitempty"`
}

type changeRule struct {
	ID         string            `json:"id"`
	Match      []string          `json:"match"`
	Exclude    []string          `json:"exclude,omitempty"`
	Groups     []string          `json:"groups"`
	Note       string            `json:"note,omitempty"`
	RunMatched *changeRunMatched `json:"run_matched,omitempty"`
}

type changeRunMatched struct {
	Command            []string `json:"command"`
	NeedsNodeDeps      bool     `json:"needs_node_deps,omitempty"`
	BudgetMilliseconds int64    `json:"budget_ms"`
}

type changeFallback struct {
	Groups []string `json:"groups"`
	Reason string   `json:"reason"`
}

type changeBaseReceipt struct {
	Requested string `json:"requested"`
	Source    string `json:"source"`
	Resolved  string `json:"resolved,omitempty"`
}

type changedFile struct {
	Path          string `json:"path"`
	Status        string `json:"status"`
	LocalStyleFor string `json:"local_style_for,omitempty"`
}

type changeCandidateReceipt struct {
	Head               string        `json:"head"`
	WorktreeDiffSHA256 string        `json:"worktree_diff_sha256"`
	ChangedFiles       []changedFile `json:"changed_files"`
}

type selectedGroup struct {
	ID                 string     `json:"id"`
	Reason             string     `json:"reason"`
	Commands           [][]string `json:"commands"`
	NeedsNodeDeps      bool       `json:"needs_node_deps,omitempty"`
	Uncapped           bool       `json:"uncapped,omitempty"`
	BudgetMilliseconds int64      `json:"budget_ms"`
}

type changeWidening struct {
	To     string `json:"to"`
	Reason string `json:"reason"`
}

type changeSelection struct {
	Status         string           `json:"status"` // ok | widened | blocked
	BlockReason    string           `json:"block_reason,omitempty"`
	Groups         []selectedGroup  `json:"groups"`
	OutsideRules   []string         `json:"outside_rules"`
	Widenings      []changeWidening `json:"widenings,omitempty"`
	TestGroupCount int              `json:"test_group_count"`
}

// changePostReceipt is one post-group receipt: never a substitute for the
// controlled regression, but an explicit record of whether an authorized real
// supplier case ran, its exit code and the desensitized report path.
type changePostReceipt struct {
	Group        string `json:"group"`
	Status       string `json:"status"` // ran (passed) | blocked | failed | not_run
	Reason       string `json:"reason,omitempty"`
	ConfigSource string `json:"config_source,omitempty"`
	Exit         int    `json:"exit,omitempty"`
	Report       string `json:"report,omitempty"`
}

// changePostBlockedMarker is printed by a private real case that records
// Blocked (no supplier response with transport evidence, or an unsupported
// account/model) instead of a successful real verification. The group still
// exits 0 because no controlled or candidate assertion failed, but the gate
// receipt says blocked rather than ran/passed.
const changePostBlockedMarker = "REALPROVIDER_STATUS=blocked"

const defaultRealSpeechConfig = "test-results/private/minimax-tts.env"

type changeReceipt struct {
	Base        changeBaseReceipt      `json:"base"`
	Candidate   changeCandidateReceipt `json:"candidate"`
	RulesFile   string                 `json:"rules_file"`
	RulesSHA256 string                 `json:"rules_sha256"`
	Selection   changeSelection        `json:"selection"`
}

// changeBaseEnv strips GIT_* so selection-time git commands always operate on
// the source worktree regardless of the caller's environment.
func changeGitEnv() []string {
	var environment []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			continue
		}
		environment = append(environment, entry)
	}
	return environment
}

func changeGit(ctx context.Context, stage, directory string, state *receipt, output io.Writer, args ...string) ([]byte, error) {
	command := exec.Command("git", args...)
	command.Dir, command.Env = directory, changeGitEnv()
	return captureCommand(ctx, stage, command, output, state)
}

// resolveChangeBase determines the baseline commit. Precedence: -base flag >
// VERIFY_CHANGE_BASE (local equivalent entry) > HARNESS_BASE_COMMIT (Harness
// pinned baseline). The Harness already supplies a fixed commit.
func resolveChangeBase(ctx context.Context, directory, flagBase string, state *receipt, output io.Writer) (changeBaseReceipt, error) {
	base := changeBaseReceipt{Requested: strings.TrimSpace(flagBase), Source: "flag"}
	if base.Requested == "" {
		base.Requested, base.Source = strings.TrimSpace(os.Getenv("VERIFY_CHANGE_BASE")), "VERIFY_CHANGE_BASE"
	}
	if base.Requested == "" {
		base.Requested, base.Source = strings.TrimSpace(os.Getenv("HARNESS_BASE_COMMIT")), "HARNESS_BASE_COMMIT"
	}
	if base.Requested == "" {
		return base, errors.New("no baseline: pass -base, or set VERIFY_CHANGE_BASE (local) or HARNESS_BASE_COMMIT (harness)")
	}
	if base.Source == "HARNESS_BASE_COMMIT" {
		base.Resolved = base.Requested
		return base, nil
	}
	resolved, err := changeGit(ctx, "change-base-resolve", directory, state, output, "rev-parse", "--verify", "--end-of-options", base.Requested+"^{commit}")
	if err != nil {
		return base, fmt.Errorf("baseline %q is not a resolvable commit: %w", base.Requested, err)
	}
	base.Resolved = strings.TrimSpace(string(resolved))
	return base, nil
}

// computeCandidateDiff lists every path that differs between the baseline and
// the worktree: committed, staged, and unstaged tracked changes come from
// git diff <base>; untracked non-ignored files (including new test files)
// come from git ls-files --others --exclude-standard.
func computeCandidateDiff(ctx context.Context, directory, base string, state *receipt, output io.Writer) (changeCandidateReceipt, error) {
	candidate := changeCandidateReceipt{}
	head, err := changeGit(ctx, "change-head", directory, state, output, "rev-parse", "HEAD")
	if err != nil {
		return candidate, fmt.Errorf("resolve HEAD: %w", err)
	}
	candidate.Head = strings.TrimSpace(string(head))
	diff, err := changeGit(ctx, "change-diff", directory, state, output, "diff", "--name-status", "-z", "--no-color", "--end-of-options", base, "--")
	if err != nil {
		return candidate, fmt.Errorf("compare candidate with task start %q: %w", base, err)
	}
	files, err := parseNameStatus(diff)
	if err != nil {
		return candidate, fmt.Errorf("candidate diff: %w", err)
	}
	untracked, err := changeGit(ctx, "change-untracked", directory, state, output, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return candidate, fmt.Errorf("untracked inventory: %w", err)
	}
	for _, name := range bytes.Split(untracked, []byte{0}) {
		if len(name) != 0 {
			files = append(files, changedFile{Path: string(name), Status: "untracked"})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].Path != files[j].Path {
			return files[i].Path < files[j].Path
		}
		return files[i].Status < files[j].Status
	})
	candidate.ChangedFiles = files
	candidate.WorktreeDiffSHA256, err = candidateContentDigest(directory, files)
	if err != nil {
		return candidate, err
	}
	// Keep every changed path in the receipt, even when its only consumer is one page.
	for i, f := range files {
		if f.Status == "M" && path.Dir(f.Path) == "web/src/styles" && path.Ext(f.Path) == ".css" {
			files[i].LocalStyleFor = addedStyleOwner(ctx, directory, base, f.Path, files, state)
		}
	}
	return candidate, nil
}

// parseNameStatus parses git diff --name-status -z output. Rename entries are
// recorded as the new path with status R plus the old path with status D so
// both sides feed rule matching.
func parseNameStatus(data []byte) ([]changedFile, error) {
	fields := bytes.Split(data, []byte{0})
	var files []changedFile
	for index := 0; index < len(fields); index++ {
		status := string(fields[index])
		if status == "" {
			continue
		}
		switch status[0] {
		case 'R', 'C':
			if index+2 >= len(fields) || len(fields[index+1]) == 0 || len(fields[index+2]) == 0 {
				return nil, fmt.Errorf("truncated rename entry %q", status)
			}
			oldPath, newPath := string(fields[index+1]), string(fields[index+2])
			index += 2
			files = append(files, changedFile{Path: newPath, Status: string(status[0])}, changedFile{Path: oldPath, Status: "D"})
		case 'M', 'A', 'D', 'T', 'U':
			if index+1 >= len(fields) || len(fields[index+1]) == 0 {
				return nil, fmt.Errorf("truncated status entry %q", status)
			}
			index++
			files = append(files, changedFile{Path: string(fields[index]), Status: string(status[0])})
		default:
			return nil, fmt.Errorf("unsupported diff status %q", status)
		}
	}
	return files, nil
}

// candidateContentDigest identifies the exact candidate revision: HEAD plus a
// digest over every changed file's status, path, and current worktree content
// so differing unstaged content with the same file list is distinguishable.
func candidateContentDigest(directory string, files []changedFile) (string, error) {
	root, err := openCopyRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	hash := sha256.New()
	for _, file := range files {
		if _, err := fmt.Fprintf(hash, "%s %s\n", file.Status, file.Path); err != nil {
			return "", err
		}
		if file.Status == "D" {
			continue
		}
		name := filepath.FromSlash(file.Path)
		info, err := root.Lstat(name)
		if err != nil {
			return "", fmt.Errorf("candidate content digest %s: %w", file.Path, err)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("candidate content digest %s: expected a regular file", file.Path)
		}
		data, err := root.ReadFile(name)
		if err != nil {
			return "", fmt.Errorf("candidate content digest %s: %w", file.Path, err)
		}
		if _, err = fmt.Fprintf(hash, "%x\n", sha256.Sum256(data)); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func loadChangeRules(directory string) (*changeRulesFile, string, error) {
	data, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(changeRulesPath)))
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", changeRulesPath, err)
	}
	var rules changeRulesFile
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, "", fmt.Errorf("parse %s: %w", changeRulesPath, err)
	}
	if err := validateChangeRules(&rules); err != nil {
		return nil, "", fmt.Errorf("validate %s: %w", changeRulesPath, err)
	}
	return &rules, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func validateChangeRules(rules *changeRulesFile) error {
	if rules.Version != 1 {
		return fmt.Errorf("unsupported rules version %d", rules.Version)
	}
	if len(rules.Groups) == 0 || len(rules.Rules) == 0 {
		return errors.New("rules file must define groups and rules")
	}
	if _, ok := rules.Groups[coreGroupID]; !ok {
		return fmt.Errorf("rules file must define the always-selected %q group", coreGroupID)
	}
	for id, group := range rules.Groups {
		if len(group.Commands) == 0 {
			return fmt.Errorf("group %q needs commands", id)
		}
		if group.Uncapped {
			if group.BudgetMilliseconds != 0 {
				return fmt.Errorf("group %q: uncapped requires budget_ms 0", id)
			}
		} else if group.BudgetMilliseconds <= 0 {
			return fmt.Errorf("group %q needs a positive budget_ms or explicit uncapped", id)
		}
		for _, command := range group.Commands {
			if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
				return fmt.Errorf("group %q needs a program for each command", id)
			}
		}
	}
	seen := map[string]bool{}
	for _, rule := range rules.Rules {
		if rule.ID == "" || len(rule.Match) == 0 {
			return errors.New("every rule needs an id and match globs")
		}
		if seen[rule.ID] {
			return fmt.Errorf("duplicate rule id %q", rule.ID)
		}
		seen[rule.ID] = true
		for _, group := range rule.Groups {
			if _, ok := rules.Groups[group]; !ok {
				return fmt.Errorf("rule %q references unknown group %q", rule.ID, group)
			}
		}
		if rule.RunMatched != nil && (len(rule.RunMatched.Command) == 0 || strings.TrimSpace(rule.RunMatched.Command[0]) == "" || rule.RunMatched.BudgetMilliseconds <= 0) {
			return fmt.Errorf("rule %q run_matched needs a command and a positive budget_ms", rule.ID)
		}
		for _, group := range rule.Groups {
			if rules.Groups[group].Post != nil {
				return fmt.Errorf("rule %q must not select post group %q", rule.ID, group)
			}
		}
	}
	if len(rules.Fallback.Groups) == 0 {
		return errors.New("fallback groups are required")
	}
	for _, group := range rules.Fallback.Groups {
		if _, ok := rules.Groups[group]; !ok {
			return fmt.Errorf("fallback references unknown group %q", group)
		}
		if rules.Groups[group].Post != nil {
			return fmt.Errorf("fallback must not select post group %q", group)
		}
	}
	for id, group := range rules.Groups {
		if group.Post == nil {
			continue
		}
		if strings.TrimSpace(group.Post.RequiresEnv) == "" {
			return fmt.Errorf("post group %q needs requires_env", id)
		}
		if name := group.Post.ReportName; name != "" {
			if filepath.Base(name) != name || strings.HasPrefix(name, ".") {
				return fmt.Errorf("post group %q report_name must be a plain file name", id)
			}
		}
		if value := group.Post.DefaultPath; value != "" {
			cleaned := path.Clean(filepath.ToSlash(value))
			if filepath.IsAbs(value) || cleaned != filepath.ToSlash(value) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
				return fmt.Errorf("post group %q default_path must be a clean workspace-relative path", id)
			}
		}
	}
	return nil
}

// matchChangeGlob matches slash-separated repository paths; * and ? stay
// within one path segment, ** spans zero or more segments.
func matchChangeGlob(pattern, name string) bool {
	return matchChangeSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchChangeSegments(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(name); skip++ {
			if matchChangeSegments(pattern[1:], name[skip:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	return err == nil && ok && matchChangeSegments(pattern[1:], name[1:])
}

func ruleMatches(rule changeRule, filePath string) bool {
	matched := false
	for _, glob := range rule.Match {
		if matchChangeGlob(glob, filePath) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	for _, glob := range rule.Exclude {
		if matchChangeGlob(glob, filePath) {
			return false
		}
	}
	return true
}

func changeGroupRank(id string) int {
	switch {
	case id == coreGroupID || id == fullQuickGroupID:
		// The quick gate replaces core and builds the console assets used by
		// retained Go test groups. Run it in the same preparation position.
		return 0
	case id == relayGroupID:
		// The broad Relay suite needs the console build but is independent of
		// the other checks. Run it last so a failed candidate can return early.
		return 5
	case strings.HasPrefix(id, "go-"):
		return 1
	case strings.HasPrefix(id, "node-"):
		return 2
	case strings.HasPrefix(id, "browser-"):
		return 3
	default:
		return 4
	}
}

// runChangePostGroups executes the private real-supplier groups after every
// selected controlled group succeeded. Each post group is independent: its
// private configuration path is taken from the declared environment variable,
// or from its declared default inside this workspace, and is passed only to the
// child test process. Values are never read here, logged, copied into the
// candidate or written to the receipt.
func runChangePostGroups(ctx context.Context, source, temporary, output string, rules *changeRulesFile, environment []string, redaction io.Writer, state *receipt, failures *[]string) []changePostReceipt {
	var ids []string
	for id, group := range rules.Groups {
		if group.Post != nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	receipts := make([]changePostReceipt, 0, len(ids))
	for _, id := range ids {
		group := rules.Groups[id]
		post := group.Post
		receiptValue := changePostReceipt{Group: id, Status: "not_run"}
		prefix := changePostLogPrefix(id)
		configPath, configSource, explicit := changePostConfig(source, post.RequiresEnv, post.DefaultPath)
		if configPath == "" {
			receiptValue.Reason = "private_config_absent"
			fmt.Fprintf(redaction, "%s status=not_run reason=private_config_absent group=%s\n", prefix, id)
			receipts = append(receipts, receiptValue)
			continue
		}
		if info, err := os.Stat(configPath); err != nil || !info.Mode().IsRegular() {
			receiptValue.Reason = "private_config_invalid"
			if explicit {
				// An explicitly named private file that cannot be used is a
				// configuration error, never a silent skip.
				*failures = append(*failures, id+": private configuration invalid")
			}
			fmt.Fprintf(redaction, "%s status=not_run reason=private_config_invalid group=%s explicit=%t\n", prefix, id, explicit)
			receipts = append(receipts, receiptValue)
			continue
		}
		if len(*failures) > 0 {
			receiptValue.Reason = "controlled_regression_failed"
			fmt.Fprintf(redaction, "%s status=not_run reason=controlled_regression_failed group=%s\n", prefix, id)
			receipts = append(receipts, receiptValue)
			continue
		}
		reportName := post.ReportName
		if reportName == "" {
			reportName = "real-speech.md"
		}
		reportPath := filepath.Join(output, reportName)
		commandEnvironment := changePostEnv(environment, *post, configPath, reportPath)
		receiptValue.ConfigSource = configSource
		receiptValue.Status = "ran"
		receiptValue.Report = reportName
		for _, args := range group.Commands {
			command := exec.Command(args[0], args[1:]...)
			command.Dir, command.Env = temporary, commandEnvironment
			stage := id + ": " + strings.Join(args, " ")
			commandOutput, commandErr := captureCommandBudget(ctx, stage, command, time.Duration(group.BudgetMilliseconds)*time.Millisecond, redaction, state)
			if commandErr != nil {
				*failures = append(*failures, stage)
				receiptValue.Status = "failed"
				receiptValue.Exit = 1
				continue
			}
			if receiptValue.Status == "ran" && bytes.Contains(commandOutput, []byte(changePostBlockedMarker)) {
				receiptValue.Status = "blocked"
			}
		}
		if _, err := os.Stat(reportPath); err != nil && (receiptValue.Status == "ran" || receiptValue.Status == "blocked") {
			receiptValue.Status = "failed"
			receiptValue.Reason = "report_missing"
			receiptValue.Exit = 1
			*failures = append(*failures, id+": desensitized report missing")
		}
		fmt.Fprintf(redaction, "%s status=%s exit=%d config_source=%s report=%s group=%s\n", prefix, receiptValue.Status, receiptValue.Exit, configSource, reportName, id)
		receipts = append(receipts, receiptValue)
	}
	return receipts
}

// changePostLogPrefix keeps the historical REAL_SPEECH marker for the speech
// group while giving every declared post group its own marker.
func changePostLogPrefix(id string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(id, "real-"), "-private")
	if name == "" || name == id {
		return "REAL_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
	}
	return "REAL_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// changePostConfig resolves the private configuration explicitly named by the
// declared variable, or the group's declared default inside this workspace.
// Values are not inspected.
func changePostConfig(source, envName, defaultPath string) (string, string, bool) {
	if value := strings.TrimSpace(os.Getenv(envName)); value != "" {
		if !filepath.IsAbs(value) {
			value = filepath.Join(source, value)
		}
		return filepath.Clean(value), "env", true
	}
	if defaultPath == "" {
		defaultPath = defaultRealSpeechConfig
	}
	candidate := filepath.Join(source, filepath.FromSlash(defaultPath))
	if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
		return candidate, "workspace", false
	}
	return "", "", false
}

// changePostEnv replaces the private variables in the inherited environment
// with this run's absolute configuration and receipt report paths.
func changePostEnv(inherited []string, post changePost, configPath, reportPath string) []string {
	environment := make([]string, 0, len(inherited)+2)
	for _, entry := range inherited {
		name, _, _ := strings.Cut(entry, "=")
		if name == post.RequiresEnv || (post.ReportEnv != "" && name == post.ReportEnv) {
			continue
		}
		environment = append(environment, entry)
	}
	environment = append(environment, post.RequiresEnv+"="+configPath)
	if post.ReportEnv != "" {
		environment = append(environment, post.ReportEnv+"="+reportPath)
	}
	return environment
}

// Recognize a small, positive subset of CSS additions. Anything that could
// change an old rule, target other elements or introduce nested rules keeps
// the console sweep. Eligibility requires a literal class on the page and no
// other reference to its full name in the UI source.
var appendedClass = regexp.MustCompile(`^\s*\.([a-z][a-z0-9]*-[a-z0-9-]+)\s*\{[a-zA-Z0-9 \t\r\n.,%#:;()-]+\}`)

func addedStyleOwner(ctx context.Context, directory, base, sheet string, files []changedFile, state *receipt) string {
	var page string
	for _, f := range files {
		if f.Status == "M" && path.Dir(f.Path) == "web/src/features" && path.Ext(f.Path) == ".tsx" {
			if page != "" {
				return ""
			}
			page = f.Path
		}
	}
	if page == "" {
		return ""
	}
	root, err := openCopyRoot(directory)
	if err != nil {
		return ""
	}
	defer root.Close()
	css, err := root.ReadFile(sheet)
	if err != nil {
		return ""
	}
	view, err := root.ReadFile(page)
	if err != nil {
		return ""
	}
	// Do not copy the old stylesheet into the public verification log.
	prior, err := changeGit(ctx, "style-base", directory, state, io.Discard, "cat-file", "blob", base+":"+sheet)
	prior = bytes.TrimRight(prior, " \t\r\n")
	if err != nil || !bytes.HasSuffix(prior, []byte("}")) || !bytes.HasPrefix(css, prior) {
		return ""
	}
	extra := bytes.Trim(css[len(prior):], " \t\r\n")
	if len(extra) == 0 {
		return ""
	}
	var names [][]byte
	for len(extra) > 0 {
		rule := appendedClass.FindSubmatch(extra)
		if rule == nil || bytes.Contains(prior, rule[1]) || !bytes.Contains(view, []byte(` className="`+string(rule[1])+`"`)) {
			return ""
		}
		names = append(names, rule[1])
		extra = bytes.Trim(extra[len(rule[0]):], " \t\r\n")
	}
	err = fs.WalkDir(root.FS(), "web", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "web/tests" || name == "web/node_modules" {
			return fs.SkipDir
		}
		if entry.IsDir() || name == page || name == sheet {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("non-regular UI input")
		}
		body, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		for _, class := range names {
			if bytes.Contains(body, class) {
				return errors.New("class used outside the page")
			}
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return page
}

// A new or strengthened journey for the exact existing feature replaces
// only that page's one-width sweep. Never narrow shared or unknown changes.
func localPageJourney(files []changedFile, journeys []string) bool {
	if len(journeys) != 1 {
		return false
	}
	found := false
	expected := "web/src/features/" + strings.TrimSuffix(path.Base(journeys[0]), ".mjs") + ".tsx"
	for _, file := range files {
		switch {
		case file.LocalStyleFor == expected:
			continue
		case file.Path == journeys[0], strings.HasPrefix(file.Path, "docs/"), strings.HasPrefix(file.Path, "web/tests/"):
			continue
		case file.Status == "M" && path.Dir(file.Path) == "web/src/features" && strings.HasSuffix(file.Path, ".tsx"):
			if found || file.Path != expected || path.Dir(journeys[0]) != "tests/browser/focus" {
				return false
			}
			found = true
		default:
			return false
		}
	}
	return found
}

// The isolated change gate needs project inputs, not screenshots and logs
// archived by prior deliveries. Preserve changed artifacts and all contracts.
func changeInputs(names [][]byte, changed []changedFile) [][]byte {
	keep := make(map[string]bool, len(changed))
	for _, item := range changed {
		keep[item.Path] = true
	}
	selected := make([][]byte, 0, len(names))
	for _, raw := range names {
		name := string(raw)
		if !keep[name] && strings.HasPrefix(name, "docs/workflow/runs/") {
			switch path.Ext(name) {
			case ".log", ".png", ".jsonl", ".json":
				continue
			}
		}
		selected = append(selected, raw)
	}
	return selected
}

// selectChangeGroups is the pure selection core: changed files in, ordered
// group selection out. Core is always selected for toolchain integrity;
// unmatched paths widen to the fallback, keeping checks that it does not run.
// A selection with no executable command is blocked, never green.
func selectChangeGroups(rules *changeRulesFile, files []changedFile, existingJourneys ...string) changeSelection {
	selection := changeSelection{Status: "ok", OutsideRules: []string{}}
	type trigger struct{ ruleID, path string }
	triggers := map[string][]trigger{}
	runMatched := map[string][]string{}
	runMatchedDeleted := map[string][]string{}
	for _, file := range files {
		matched := false
		for _, rule := range rules.Rules {
			if !ruleMatches(rule, file.Path) {
				continue
			}
			matched = true
			if rule.RunMatched == nil || file.Status == "D" {
				for _, group := range rule.Groups {
					triggers[group] = append(triggers[group], trigger{rule.ID, file.Path})
				}
			}
			if rule.RunMatched != nil {
				if file.Status == "D" {
					runMatchedDeleted[rule.ID] = append(runMatchedDeleted[rule.ID], file.Path)
				} else {
					runMatched[rule.ID] = append(runMatched[rule.ID], file.Path)
				}
			}
		}
		if !matched {
			selection.OutsideRules = append(selection.OutsideRules, file.Path)
		}
	}
	if len(selection.OutsideRules) > 0 {
		sort.Strings(selection.OutsideRules)
		selection.Status = "widened"
		for _, group := range rules.Fallback.Groups {
			triggers[group] = append(triggers[group], trigger{"规则之外的改动", selection.OutsideRules[0]})
		}
		selection.Widenings = append(selection.Widenings, changeWidening{
			To:     strings.Join(rules.Fallback.Groups, ", "),
			Reason: fmt.Sprintf("%s：%s", rules.Fallback.Reason, strings.Join(selection.OutsideRules, ", ")),
		})
	}
	// Keep exercising previously added journeys when their page changes.
	// A pre-existing test alone does not narrow the original selection.
	narrow := localPageJourney(files, runMatched["browser-focus"])
	available := map[string]bool{}
	for _, name := range existingJourneys {
		available[name] = true
	}
	for _, file := range files {
		delete(available, file.Path)
	}
	for _, file := range files {
		if path.Dir(file.Path) == "web/src/features" && strings.HasSuffix(file.Path, ".tsx") {
			name := "tests/browser/focus/" + strings.TrimSuffix(path.Base(file.Path), ".tsx") + ".mjs"
			if available[name] {
				runMatched["browser-focus"] = append(runMatched["browser-focus"], name)
			}
		}
	}
	groups := map[string]*selectedGroup{}
	if _, subsumed := triggers[fullQuickGroupID]; !subsumed {
		groups[coreGroupID] = &selectedGroup{ID: coreGroupID, Reason: "always selected: toolchain integrity", Commands: rules.Groups[coreGroupID].Commands, NeedsNodeDeps: rules.Groups[coreGroupID].NeedsNodeDeps, Uncapped: rules.Groups[coreGroupID].Uncapped, BudgetMilliseconds: rules.Groups[coreGroupID].BudgetMilliseconds}
	}
	for id, hits := range triggers {
		group := rules.Groups[id]
		sort.Slice(hits, func(i, j int) bool { return hits[i].path < hits[j].path })
		reason := fmt.Sprintf("rule %s via %s", hits[0].ruleID, hits[0].path)
		if len(hits) > 1 {
			reason += fmt.Sprintf(" (+%d more trigger paths)", len(hits)-1)
		}
		groups[id] = &selectedGroup{ID: id, Reason: reason, Commands: group.Commands, NeedsNodeDeps: group.NeedsNodeDeps, Uncapped: group.Uncapped, BudgetMilliseconds: group.BudgetMilliseconds}
	}
	for _, rule := range rules.Rules {
		if rule.RunMatched == nil {
			continue
		}
		paths := runMatched[rule.ID]
		deleted := runMatchedDeleted[rule.ID]
		if len(paths) == 0 {
			continue
		}
		sort.Strings(paths)
		id := rule.ID + "-matched"
		reason := fmt.Sprintf("rule %s runs the changed test files themselves", rule.ID)
		if rule.ID == "browser-focus" {
			reason = "changed journeys and existing journeys for affected pages"
		}
		if len(deleted) > 0 {
			sort.Strings(deleted)
			reason += fmt.Sprintf("; deleted files covered by the surviving group: %s", strings.Join(deleted, ", "))
		}
		args := append(append([]string(nil), rule.RunMatched.Command...), paths...)
		groups[id] = &selectedGroup{ID: id, Reason: reason, Commands: [][]string{args}, NeedsNodeDeps: rule.RunMatched.NeedsNodeDeps, BudgetMilliseconds: rule.RunMatched.BudgetMilliseconds}
	}
	if focus := groups["browser-focus-matched"]; focus != nil && groups["browser-console-one-width"] != nil && narrow {
		delete(groups, "browser-console-one-width")
		focus.Reason = "single existing page with matching changed journey at desktop and narrow widths: " + runMatched["browser-focus"][0]
	}
	if _, allViewports := groups["browser-console-quick"]; allViewports {
		delete(groups, "browser-console-one-width")
	}
	if quick := groups[fullQuickGroupID]; quick != nil {
		// Only coalesce the built-in commands. A replacement may filter tests
		// or do more work, even if the project retains the same group IDs.
		relay := groups[relayGroupID]
		combine := relay != nil && relay.Uncapped && len(relay.Commands) == 1 &&
			slices.Equal(relay.Commands[0], relayPackageCommand) &&
			len(quick.Commands) == 1 && slices.Equal(quick.Commands[0], []string{"make", "verify-quick-gates"})
		if combine {
			quick.Commands = [][]string{{"make", "verify-quick-except-relay"}}
			// An inherited GOFLAGS=-run=... must not narrow the replacement.
			relay.Commands = [][]string{append(slices.Clone(relay.Commands[0]), "-run=.")}
			quick.Reason += "; Relay smoke cases run in the selected go-relay package"
		}
		// verify-quick-gates runs the verifier package and both frontend
		// checks, then the quick browser journey at all widths. Its Relay
		// smoke subset does not replace the package regression. It does not
		// run the Go tests of the browser harness either.
		var covered []string
		for _, id := range []string{
			"go-tests-verify", "go-relay-smoke", "node-frontend", "node-react-components", "node-lint",
			"node-test-files-matched", "browser-console-quick", "browser-console-one-width",
		} {
			if combine && id == "go-relay-smoke" {
				continue // covered by go-relay below
			}
			if _, selected := groups[id]; selected {
				delete(groups, id)
				covered = append(covered, id)
			}
		}
		if len(covered) > 0 {
			selection.Widenings = append(selection.Widenings, changeWidening{
				To:     fullQuickGroupID,
				Reason: fmt.Sprintf("full quick gate already runs: %s", strings.Join(covered, ", ")),
			})
		}
	}
	// The full Relay package covers every explicitly filtered Relay group.
	if _, fullRelay := groups[relayGroupID]; fullRelay {
		for id := range groups {
			if strings.HasPrefix(id, relayGroupID+"-") {
				delete(groups, id)
			}
		}
	}
	for _, group := range groups {
		selection.Groups = append(selection.Groups, *group)
	}
	sort.Slice(selection.Groups, func(i, j int) bool {
		left, right := changeGroupRank(selection.Groups[i].ID), changeGroupRank(selection.Groups[j].ID)
		if left != right {
			return left < right
		}
		return selection.Groups[i].ID < selection.Groups[j].ID
	})
	for _, group := range selection.Groups {
		if group.ID != coreGroupID {
			selection.TestGroupCount++
		}
	}
	commands := 0
	for _, group := range selection.Groups {
		commands += len(group.Commands)
	}
	if commands == 0 {
		selection.Status = "blocked"
		selection.BlockReason = "selection produced no executable commands; refusing a zero-command green"
	}
	return selection
}

// runChangeVerification executes `make verify-change`: resolve the pinned
// baseline, compute the candidate diff in the source tree, select groups from
// the rules file, then run the selected commands inside the standard isolated
// candidate. There is deliberately no gate-level fixed wall clock in change
// mode: capped groups are bounded by their own visible budgets and uncapped
// groups run to completion, so a long uncapped group never leaves later
// groups with a cancelled context. Explicit cancellation (SIGINT/SIGTERM /
// platform stop) ends a command early. Once other checks have failed, the
// console sweep and broad Relay group are deferred. Blocked selections still
// publish a receipt with the reason.
func runChangeVerification(ctx context.Context, baseFlag string) (result error) {
	source, err := os.Getwd()
	if err != nil {
		return err
	}
	outputRoot := filepath.Join(source, "test-results", "verification")
	if err = os.MkdirAll(outputRoot, 0700); err != nil {
		return err
	}
	output, err := os.MkdirTemp(outputRoot, time.Now().UTC().Format("20060102T150405Z")+"-")
	if err != nil {
		return err
	}
	fmt.Println("verification_receipt=" + filepath.ToSlash(strings.TrimPrefix(output, source+string(os.PathSeparator))))
	state := receipt{StartedUTC: time.Now().UTC().Format(time.RFC3339Nano), Command: "make verify-change -> isolated change selection", Isolation: "private candidate and git metadata; shared local object lookup", NodePath: "unset", ManualPreinstall: "none", Versions: map[string]string{}, GateExit: -1, Exit: 1, Cleanup: "not_started"}
	// GateTimeoutMilliseconds stays zero: change mode has no gate-level fixed
	// wall clock. Group budgets (visible in the selection) and explicit
	// cancellation are the only bounds, recorded per command instead.
	change := &changeReceipt{RulesFile: changeRulesPath}
	state.Change = change
	logFile, err := os.OpenFile(filepath.Join(output, "verify.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	redaction := newLog(io.MultiWriter(logFile, os.Stdout), source, "", os.Getenv("HOME"))
	blocked := func(reason string) error {
		change.Selection = changeSelection{Status: "blocked", BlockReason: reason, OutsideRules: []string{}}
		fmt.Fprintln(redaction, "SELECTION_BLOCKED:", reason)
		return errors.New("change selection blocked: " + reason)
	}
	defer func() {
		if result != nil {
			fmt.Fprintln(redaction, "FAILED:", result)
		}
		if flushErr := redaction.flush(); flushErr != nil {
			result = errors.Join(result, flushErr)
		}
		if closeErr := logFile.Close(); closeErr != nil {
			result = errors.Join(result, closeErr)
		}
		data, readErr := os.ReadFile(filepath.Join(output, "verify.log"))
		result = errors.Join(result, readErr)
		state.LogSHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
		state.LogBytes = int64(len(data))
		state.FinishedUTC = time.Now().UTC().Format(time.RFC3339Nano)
		if result == nil {
			state.Exit = 0
		}
		result = errors.Join(result, writeReceipt(output, state))
	}()
	if err = writeReceipt(output, state); err != nil {
		return err
	}
	change.Base, err = resolveChangeBase(ctx, source, baseFlag, &state, redaction)
	if err != nil {
		return blocked(err.Error())
	}
	change.Candidate, err = computeCandidateDiff(ctx, source, change.Base.Resolved, &state, redaction)
	if err != nil {
		return blocked(err.Error())
	}
	if len(change.Candidate.ChangedFiles) == 0 {
		return blocked("empty candidate diff between baseline and worktree; the baseline may be wrong")
	}
	rules, rulesHash, err := loadChangeRules(source)
	if err != nil {
		return blocked(err.Error())
	}
	change.RulesSHA256 = rulesHash
	journeys, err := filepath.Glob(filepath.Join(source, "tests/browser/focus/*.mjs"))
	if err != nil {
		return blocked(err.Error())
	}
	for i, name := range journeys {
		journeys[i] = "tests/browser/focus/" + filepath.Base(name)
	}
	change.Selection = selectChangeGroups(rules, change.Candidate.ChangedFiles, journeys...)
	logSelection := func() {
		encoded, _ := json.Marshal(change.Selection)
		fmt.Fprintf(redaction, "CHANGE_SELECTION %s\n", encoded)
	}
	if change.Selection.Status == "blocked" {
		logSelection()
		fmt.Fprintln(redaction, "SELECTION_BLOCKED:", change.Selection.BlockReason)
		return errors.New("change selection blocked: " + change.Selection.BlockReason)
	}
	temporary, err := os.MkdirTemp("", "model-relay-verify-")
	if err != nil {
		return err
	}
	defer func() {
		if removeErr := os.RemoveAll(temporary); removeErr != nil {
			state.Cleanup = "candidate_remove_failed"
			result = errors.Join(result, removeErr)
		} else {
			state.Cleanup += "; candidate_removed"
		}
	}()
	redaction.replacer = pathRedactor(source, temporary, os.TempDir(), os.Getenv("HOME"))
	files, err := captureCommand(ctx, "source-inventory", exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"), redaction, &state)
	if err != nil {
		return fmt.Errorf("source inventory: %w", err)
	}
	names, omitted, err := workingTreeFiles(source, bytes.Split(files, []byte{0}))
	if err != nil {
		return err
	}
	for _, name := range omitted {
		if _, err = fmt.Fprintf(redaction, "SOURCE_OMIT missing_working_tree_path=%s\n", name); err != nil {
			return err
		}
	}
	inputs := changeInputs(names, change.Candidate.ChangedFiles)
	fmt.Fprintf(redaction, "CHANGE_INPUTS copied=%d archived_evidence_omitted=%d\n", len(inputs), len(names)-len(inputs))
	environment := candidateEnv(os.Environ(), temporary)
	if err = prepareCandidateGit(ctx, source, temporary, environment, redaction, &state); err != nil {
		return err
	}
	if err = copyFiles(source, temporary, inputs); err != nil {
		return err
	}
	// Compile dependencies once within this candidate. The production build
	// uses -trimpath, so vet and go run must use the same build flags.
	if _, set := os.LookupEnv("GOFLAGS"); !set {
		environment = append(environment, "GOFLAGS=-trimpath")
	}
	if err = prepareNPMConfig(temporary); err != nil {
		return err
	}
	state.NodeModulesBefore = exists(filepath.Join(temporary, "node_modules"))
	state.NPMCacheBefore = exists(filepath.Join(temporary, ".cache", "npm"))
	state.CleanStartMeasured = true
	if state.NodeModulesBefore || state.NPMCacheBefore {
		return errors.New("candidate is not dependency-clean")
	}
	state.Before, err = sourceEvidence(ctx, temporary, environment, redaction, &state)
	if err != nil {
		return err
	}
	original, err := sourceEvidence(ctx, source, os.Environ(), redaction, &state)
	if err != nil {
		return err
	}
	if !bytes.Equal(original, state.Before) {
		return errors.New("isolated candidate source differs")
	}
	for _, tool := range []string{"go", "node", "npm"} {
		argument := "--version"
		if tool == "go" {
			argument = "version"
		}
		command := exec.Command(tool, argument)
		command.Dir, command.Env = temporary, environment
		version, versionErr := captureCommand(ctx, "prerequisite-"+tool, command, redaction, &state)
		if _, err = fmt.Fprintf(redaction, "PREREQUISITE tool=%s output=%s\n", tool, strings.TrimSpace(string(version))); err != nil {
			return fmt.Errorf("capture %s prerequisite: %w", tool, err)
		}
		if versionErr != nil {
			return fmt.Errorf("%s prerequisite: %w", tool, versionErr)
		}
		state.Versions[tool] = strings.TrimSpace(string(version))
	}
	needsNodeDeps := false
	for _, group := range change.Selection.Groups {
		needsNodeDeps = needsNodeDeps || group.NeedsNodeDeps
	}
	state.GateStartedUTC = time.Now().UTC().Format(time.RFC3339Nano)
	uncappedGroups := 0
	for _, group := range change.Selection.Groups {
		if group.Uncapped {
			uncappedGroups++
		}
	}
	fmt.Fprintf(redaction, "GATE_START timeout_ms=%d started_utc=%s initial_groups=%d uncapped=%d commands=change-selection\n", state.GateTimeoutMilliseconds, state.GateStartedUTC, len(change.Selection.Groups), uncappedGroups)
	if needsNodeDeps {
		command := exec.Command("make", "verification-deps")
		command.Dir, command.Env = temporary, environment
		if _, err = captureCommandBudget(ctx, "verification-deps", command, 10*time.Minute, redaction, &state); err != nil {
			logSelection()
			return fmt.Errorf("node dependency install for selected groups: %w", err)
		}
	}
	change.Selection.refineSharedUI(change.Candidate.ChangedFiles, func(file string) []byte {
		command := exec.Command("node", "tests/browser/shared-impact.mjs", change.Base.Resolved, file)
		command.Dir, command.Env = temporary, environment
		data, probeErr := captureCommand(ctx, "shared-ui-impact", command, redaction, &state)
		if probeErr != nil {
			fmt.Fprintln(redaction, "Shared UI impact unavailable; keeping the console sweep")
			return nil
		}
		return data
	})
	change.Selection.refineRelayTests(os.DirFS(temporary), rules, change.Candidate.ChangedFiles, func(name string) ([]byte, error) {
		// Read only the baseline declarations. Keep source code out of logs.
		return changeGit(ctx, "relay-test-base", source, &state, io.Discard, "cat-file", "blob", change.Base.Resolved+":"+name)
	})
	logSelection()
	var failures []string
	for _, group := range change.Selection.Groups {
		// Keep targeted diagnostics, but do not traverse the whole console
		// or Relay package on an already failed candidate.
		broad := group.ID == relayGroupID || group.ID == "go-relay-affected" || group.ID == "browser-console-quick" || group.ID == "browser-console-one-width"
		if broad && len(failures) > 0 {
			fmt.Fprintln(redaction, "COMMAND_SKIPPED stage="+group.ID+" reason=earlier-selected-check-failed")
			continue
		}
		for _, args := range group.Commands {
			command := exec.Command(args[0], args[1:]...)
			command.Dir, command.Env = temporary, environment
			stage := group.ID + ": " + strings.Join(args, " ")
			// Capped groups are bounded by their own visible budget; uncapped
			// groups have no fixed duration cut at all. Both run under the
			// run-level context, so only explicit cancellation
			// (SIGINT/SIGTERM/platform stop) ends them early, and a long
			// uncapped group never leaves later groups with a cancelled
			// context. The -v test progress and the periodic PROGRESS markers
			// stay in verify.log so a real hang is locatable.
			_, commandErr := captureCommandBudget(ctx, stage, command, time.Duration(group.BudgetMilliseconds)*time.Millisecond, redaction, &state)
			if commandErr != nil {
				failures = append(failures, stage)
			}
		}
	}
	state.PostGroups = runChangePostGroups(ctx, source, temporary, output, rules, environment, redaction, &state, &failures)
	state.GateFinishedUTC = time.Now().UTC().Format(time.RFC3339Nano)
	state.GateCancelled = ctx.Err() != nil
	if len(failures) == 0 {
		state.GateExit = 0
	} else {
		state.GateExit = 1
	}
	fmt.Fprintf(redaction, "GATE_END exit=%d cancelled=%t failed_commands=%d finished_utc=%s\n", state.GateExit, state.GateCancelled, len(failures), state.GateFinishedUTC)
	if len(failures) > 0 {
		err = fmt.Errorf("change selection commands failed: %s", strings.Join(failures, "; "))
	}
	state.After, result = sourceEvidence(ctx, temporary, environment, redaction, &state)
	result = errors.Join(err, result)
	state.NodeModulesAfter = exists(filepath.Join(temporary, "node_modules"))
	state.NPMCacheAfter = exists(filepath.Join(temporary, ".cache", "npm"))
	state.CandidateUnchanged = bytes.Equal(state.Before, state.After)
	if !state.CandidateUnchanged {
		result = errors.Join(result, errors.New("candidate source changed during gates"))
	}
	originalAfter, originalErr := sourceEvidence(ctx, source, os.Environ(), redaction, &state)
	result = errors.Join(result, originalErr)
	state.SourceUnchanged = bytes.Equal(original, originalAfter)
	if !state.SourceUnchanged {
		result = errors.Join(result, errors.New("source changed during verification"))
	}
	if state.GateExit == 0 && needsNodeDeps {
		probe := exec.Command("node", "-e", dependencyProbe)
		probe.Dir, probe.Env = temporary, environment
		data, probeErr := captureCommand(ctx, "dependency-probe", probe, redaction, &state)
		state.DependencyReceipt = strings.TrimSpace(string(data))
		result = errors.Join(result, probeErr)
	}
	if exists(filepath.Join(temporary, "test-results")) {
		result = errors.Join(result, copyTree(filepath.Join(temporary, "test-results"), filepath.Join(output, "browser")))
	}
	fmt.Fprintf(redaction, "CLEAN_END gate_exit=%d source_unchanged=%t NODE_PATH=unset\n", state.GateExit, bytes.Equal(state.Before, state.After))
	return result
}
