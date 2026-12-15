package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type receipt struct {
	GateTimeoutMilliseconds int64               `json:"gate_timeout_ms"`
	GateStartedUTC          string              `json:"gate_started_utc,omitempty"`
	GateFinishedUTC         string              `json:"gate_finished_utc,omitempty"`
	GateCancelled           bool                `json:"gate_cancelled"`
	StartedUTC              string              `json:"started_utc"`
	FinishedUTC             string              `json:"finished_utc"`
	Command                 string              `json:"command"`
	Isolation               string              `json:"isolation"`
	NodeModulesBefore       bool                `json:"node_modules_before"`
	CleanStartMeasured      bool                `json:"clean_start_measured"`
	NPMCacheBefore          bool                `json:"npm_cache_before"`
	NodeModulesAfter        bool                `json:"node_modules_after"`
	NPMCacheAfter           bool                `json:"npm_cache_after"`
	SourceUnchanged         bool                `json:"source_unchanged"`
	CandidateUnchanged      bool                `json:"candidate_unchanged"`
	NodePath                string              `json:"NODE_PATH"`
	ManualPreinstall        string              `json:"manual_preinstall"`
	Before                  json.RawMessage     `json:"source_before,omitempty"`
	After                   json.RawMessage     `json:"source_after,omitempty"`
	Versions                map[string]string   `json:"versions"`
	DependencyReceipt       string              `json:"dependency_receipt,omitempty"`
	GateExit                int                 `json:"gate_exit"`
	Exit                    int                 `json:"exit_code"`
	LogSHA256               string              `json:"log_sha256"`
	LogBytes                int64               `json:"log_bytes"`
	Cleanup                 string              `json:"cleanup"`
	OwnedGroupAbsent        *bool               `json:"owned_group_absent,omitempty"`
	AuxiliaryCommands       []commandReceipt    `json:"auxiliary_commands,omitempty"`
	Change                  *changeReceipt      `json:"change,omitempty"`
	PostGroups              []changePostReceipt `json:"post_groups,omitempty"`
}

type commandReceipt struct {
	Stage                  string `json:"stage"`
	Exit                   int    `json:"exit"`
	Cancelled              bool   `json:"cancelled"`
	GroupAbsent            *bool  `json:"owned_group_absent,omitempty"`
	StartedUTC             string `json:"started_utc"`
	BudgetMilliseconds     int64  `json:"budget_ms"`
	Uncapped               bool   `json:"uncapped,omitempty"`
	ExecuteMilliseconds    int64  `json:"execute_ms"`
	GroupCheckMilliseconds int64  `json:"group_check_ms"`
}

func main() {
	quick := flag.Bool("quick", false, "run the project's quick verification suite")
	recheck := flag.Bool("browser-recheck", false, "read a failed console receipt from stdin and rerun its viewport on the host")
	change := flag.Bool("change", false, "run change-based verification selection against a pinned baseline")
	base := flag.String("base", "", "baseline commit for -change; overrides VERIFY_CHANGE_BASE and HARNESS_BASE_COMMIT")
	flag.Parse()
	modes := 0
	for _, enabled := range []bool{*quick, *recheck, *change} {
		if enabled {
			modes++
		}
	}
	if flag.NArg() != 0 || modes > 1 || (*base != "" && !*change) {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if *recheck {
		var output []byte
		output, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err == nil {
			var width int
			width, err = consoleFailureWidth(output)
			if err == nil {
				fmt.Printf("BROWSER_RECHECK suite=console-real-go-ui width=%d scope=diagnostic\n", width)
				err = runVerificationGate(ctx, gateTimeout, "browser-recheck-gate", "browser recheck", fmt.Sprintf("BROWSER_RECHECK_WIDTH=%d", width))
			}
		}
	} else if *change {
		err = runChangeVerification(ctx, *base)
	} else {
		err = runVerification(ctx, gateTimeout, *quick)
	}
	if err != nil {
		root, _ := os.Getwd()
		fmt.Fprintln(os.Stderr, "isolated verification failed:", pathRedactor(root, "", os.TempDir(), os.Getenv("HOME")).Replace(err.Error()))
		os.Exit(1)
	}
}

func consoleFailureWidth(output []byte) (int, error) {
	width := 0
	for _, line := range bytes.Split(output, []byte{'\n'}) {
		var record struct{ Suite, Stage, Result string }
		if json.Unmarshal(line, &record) != nil || record.Suite != "console-real-go-ui" || record.Result != "failed" {
			continue
		}
		for _, candidate := range []int{390, 1280, 1440} {
			if strings.HasSuffix(record.Stage, fmt.Sprintf("-%d", candidate)) {
				if width != 0 {
					return 0, errors.New("ambiguous failed console viewport")
				}
				width = candidate
			}
		}
	}
	if width == 0 {
		return 0, errors.New("no supported failed console viewport in fixed regression receipt; keep the original failure and use the formal gate for other suites")
	}
	return width, nil
}

const gateTimeout = 25 * time.Minute

func run(ctx context.Context) error {
	return runWithGateTimeout(ctx, gateTimeout)
}

func runWithGateTimeout(ctx context.Context, timeout time.Duration) error {
	return runVerification(ctx, timeout, false)
}

func runVerification(ctx context.Context, timeout time.Duration, quick bool) error {
	gate, entry := "verify-gates", "verify"
	if quick {
		gate, entry = "verify-quick-gates", "verify-quick"
	}
	return runVerificationGate(ctx, timeout, gate, "make "+entry)
}

func runVerificationGate(ctx context.Context, timeout time.Duration, gate, entry string, args ...string) (result error) {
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
	state := receipt{StartedUTC: time.Now().UTC().Format(time.RFC3339Nano), Command: entry + " -> isolated make " + strings.Join(append([]string{gate}, args...), " "), Isolation: "private candidate and git metadata; shared local object lookup", NodePath: "unset", ManualPreinstall: "none", Versions: map[string]string{}, GateExit: -1, Exit: 1, Cleanup: "not_started"}
	state.GateTimeoutMilliseconds = timeout.Milliseconds()
	logFile, err := os.OpenFile(filepath.Join(output, "verify.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	redaction := newLog(io.MultiWriter(logFile, os.Stdout), source, "", os.Getenv("HOME"))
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
	environment := candidateEnv(os.Environ(), temporary)
	if err = prepareCandidateGit(ctx, source, temporary, environment, redaction, &state); err != nil {
		return err
	}
	if err = copyFiles(source, temporary, names); err != nil {
		return err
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
	if err = writeReceipt(output, state); err != nil {
		return err
	}
	encoded, _ := json.Marshal(state)
	fmt.Fprintln(redaction, "CLEAN_START", string(encoded))
	gateCtx, gateCancel := context.WithTimeout(ctx, timeout)
	defer gateCancel()
	command := exec.CommandContext(gateCtx, "make", append([]string{gate}, args...)...)
	command.Dir, command.Env = temporary, environment
	state.GateStartedUTC = time.Now().UTC().Format(time.RFC3339Nano)
	fmt.Fprintf(redaction, "GATE_START timeout_ms=%d started_utc=%s\n", state.GateTimeoutMilliseconds, state.GateStartedUTC)
	state.GateExit, err = execute(gateCtx, command, redaction)
	state.GateFinishedUTC = time.Now().UTC().Format(time.RFC3339Nano)
	state.GateCancelled = gateCtx.Err() != nil
	fmt.Fprintf(redaction, "GATE_END exit=%d cancelled=%t finished_utc=%s\n", state.GateExit, state.GateCancelled, state.GateFinishedUTC)
	if command.Process != nil {
		state.Cleanup = "owned_process_group_cleanup_attempted"
		absent := ownedGroupAbsent(command.Process.Pid)
		state.OwnedGroupAbsent = &absent
		if !absent {
			err = errors.Join(err, errors.New("owned process group remains after bounded cleanup"))
		}
	} else {
		state.Cleanup = "gate_process_not_started"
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
	if state.GateExit == 0 {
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

const dependencyProbe = `const path=require('node:path'); const fs=require('node:fs'); const lock=JSON.parse(fs.readFileSync('package-lock.json')); const names=['playwright','playwright-core','react','react-dom','vite','typescript']; for(const name of names) { const resolved=require.resolve(name+'/package.json'); if(!resolved.startsWith(path.join(process.cwd(),'node_modules')+path.sep)) throw Error('nonlocal dependency '+name); const version=require(resolved).version; if(version!==lock.packages['node_modules/'+name].version) throw Error('lock mismatch '+name); console.log(name+'='+version+'; resolution=candidate/node_modules'); } const esbuild=require('esbuild'); if(esbuild.version!==lock.packages['node_modules/esbuild'].version) throw Error('lock mismatch esbuild'); esbuild.transformSync('const value=1'); const rollup=require('rollup'); const rollupAst=require('rollup/parseAst'); if(rollup.VERSION!==lock.packages['node_modules/rollup'].version) throw Error('lock mismatch rollup'); if(rollupAst.parseAst('const value=1').type!=='Program') throw Error('rollup parse failed'); require('node:child_process').execFileSync(process.execPath,[path.join(process.cwd(),'node_modules','vite','bin','vite.js'),'--version'],{encoding:'utf8'}); console.log('esbuild='+esbuild.version+'; rollup='+rollup.VERSION+'; platform binaries=candidate/node_modules'); const browser=require('node:child_process').spawnSync(require('playwright').chromium.executablePath(),['--version'],{encoding:'utf8'}); if(browser.status!==0) { process.stdout.write(browser.stdout||''); process.stderr.write(browser.stderr||''); console.error('CHROMIUM_PROBE exit='+browser.status+' signal='+browser.signal+' error='+(browser.error?.code||'none')); throw Error('Chromium version unavailable'); } console.log('chromium='+browser.stdout.trim());`

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func writeReceipt(directory string, state receipt) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(directory, "state.json")
	if err = os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func sourceEvidence(ctx context.Context, directory string, environment []string, output io.Writer, state *receipt) ([]byte, error) {
	command := exec.Command("go", "run", "./tests/evidence")
	command.Dir, command.Env = directory, environment
	data, err := captureCommand(ctx, "source-evidence", command, output, state)
	if err != nil {
		return nil, fmt.Errorf("source digest: %w", err)
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid source digest")
	}
	return bytes.TrimSpace(data), nil
}

// Git commands run by a test must discover their own repository. Exporting
// the task's GIT_DIR makes even git init in a temporary fixture rewrite it.
// Borrow historical objects locally, without checking out a second source tree.
func prepareCandidateGit(ctx context.Context, source, directory string, environment []string, output io.Writer, state *receipt) error {
	for _, args := range [][]string{
		{"clone", "--quiet", "--local", "--shared", "--no-checkout", "--no-tags", "--single-branch", "--template=", "--origin", "origin", "--", source, directory},
		{"remote", "remove", "origin"},
		{"read-tree", "HEAD"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = directory, environment
		if _, err := captureCommand(ctx, "git-directory", cmd, output, state); err != nil {
			return fmt.Errorf("prepare private git metadata (%s): %w", args[0], err)
		}
	}
	return nil
}

func candidateEnv(inherited []string, directory string) []string {
	var environment []string
	for _, entry := range inherited {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "NODE_") || strings.HasPrefix(upper, "NPM_CONFIG_") || strings.HasPrefix(upper, "GIT_") || name == "GOCACHE" || name == "GOTOOLCHAIN" || name == "CGO_ENABLED" || name == "MAKEFLAGS" || name == "MFLAGS" || name == "MAKELEVEL" {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, "GOCACHE="+filepath.Join(directory, ".cache", "go-build"), "GOTOOLCHAIN=local", "CGO_ENABLED=1", "NPM_CONFIG_USERCONFIG="+filepath.Join(directory, ".cache", "verification-config", "user.npmrc"), "NPM_CONFIG_GLOBALCONFIG="+filepath.Join(directory, ".cache", "verification-config", "global.npmrc"))
}

func prepareNPMConfig(directory string) error {
	configRoot := filepath.Join(directory, ".cache", "verification-config")
	if err := os.MkdirAll(configRoot, 0700); err != nil {
		return err
	}
	for _, name := range []string{"user.npmrc", "global.npmrc"} {
		if err := os.WriteFile(filepath.Join(configRoot, name), nil, 0600); err != nil {
			return err
		}
	}
	return nil
}

// workingTreeFiles keeps the git inventory entries that exist in the working
// tree. The index and the working tree legitimately disagree while a change is
// still uncommitted: a tracked file that has been removed is listed by
// `git ls-files --cached` but has no content to copy. The candidate mirrors the
// working tree, so those paths are omitted (and reported) instead of failing
// the whole run. Untracked additions stay included; unsafe inventory entries
// are rejected and all other layout problems stay fail-fast in copyFiles.
func workingTreeFiles(root string, files [][]byte) ([][]byte, []string, error) {
	sourceRoot, err := openCopyRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer sourceRoot.Close()
	names := make([][]byte, 0, len(files))
	var omitted []string
	for _, raw := range files {
		name := string(raw)
		if name == "" {
			continue
		}
		if strings.EqualFold(strings.SplitN(filepath.ToSlash(name), "/", 2)[0], ".git") || filepath.IsAbs(name) || filepath.Clean(name) != name || strings.HasPrefix(name, ".."+string(os.PathSeparator)) || name == ".." || name == "." {
			return nil, nil, errors.New("unsafe inventory path")
		}
		if _, err := sourceRoot.Lstat(name); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				omitted = append(omitted, name)
				continue
			}
			// Non-missing errors are left for copyFiles: it owns the boundary
			// diagnostics (symlinked parents, non-regular files, escapes).
		}
		names = append(names, raw)
	}
	return names, omitted, nil
}

func copyFiles(source, target string, files [][]byte) error {
	sourceRoot, err := openCopyRoot(source)
	if err != nil {
		return err
	}
	defer sourceRoot.Close()
	targetRoot, err := openCopyRoot(target)
	if err != nil {
		return err
	}
	defer targetRoot.Close()
	for _, raw := range files {
		name := string(raw)
		if name == "" {
			continue
		}
		if strings.EqualFold(strings.SplitN(filepath.ToSlash(name), "/", 2)[0], ".git") || filepath.IsAbs(name) || filepath.Clean(name) != name || strings.HasPrefix(name, ".."+string(os.PathSeparator)) || name == ".." || name == "." {
			return errors.New("unsafe inventory path")
		}
		if err := copyFile(sourceRoot, targetRoot, name); err != nil {
			return err
		}
	}
	return nil
}

func openCopyRoot(path string) (*os.Root, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("copy root must be a real directory")
	}
	return os.OpenRoot(path)
}

func copyFile(source, target *os.Root, name string) error {
	parent := "."
	components := strings.Split(name, string(os.PathSeparator))
	for _, component := range components[:len(components)-1] {
		parent = filepath.Join(parent, component)
		info, err := source.Lstat(parent)
		if err != nil || !info.IsDir() {
			return errors.Join(errors.New("source parent must be a real directory"), err)
		}
		if err := target.Mkdir(parent, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = target.Lstat(parent)
		if err != nil || !info.IsDir() {
			return errors.Join(errors.New("target parent must be a real directory"), err)
		}
	}
	info, err := source.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("inventory must contain regular files only")
	}
	data, err := source.ReadFile(name)
	if err != nil {
		return err
	}
	file, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

func copyTree(source, target string) error {
	if err := os.MkdirAll(target, 0700); err != nil {
		return err
	}
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		return copyFiles(source, target, [][]byte{[]byte(relative)})
	})
}

func captureCommand(ctx context.Context, stage string, requested *exec.Cmd, output io.Writer, state *receipt) ([]byte, error) {
	return captureCommandBudget(ctx, stage, requested, 2*time.Minute, output, state)
}

// progressInterval is how often a running owned command gets a wall-clock
// PROGRESS marker in verify.log. The markers anchor the per-test -v output of
// group commands so a cancellation or failure can be attributed to the test
// that was actually running.
var progressInterval = 30 * time.Second

// progressTracker delegates owned command output to the log and records the
// time of the last bytes, so PROGRESS markers can report how quiet the
// command currently is.
type progressTracker struct {
	output io.Writer
	last   atomic.Int64
}

func (tracker *progressTracker) Write(data []byte) (int, error) {
	tracker.last.Store(time.Now().UnixNano())
	return tracker.output.Write(data)
}

type progressReporter struct {
	stopped  chan struct{}
	done     chan struct{}
	errMu    sync.Mutex
	writeErr error
}

func startProgressMarkers(stage string, output io.Writer, tracker *progressTracker, started time.Time) *progressReporter {
	reporter := &progressReporter{stopped: make(chan struct{}), done: make(chan struct{})}
	ticker := time.NewTicker(progressInterval)
	go func() {
		defer close(reporter.done)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				elapsed := time.Since(started).Milliseconds()
				quiet := time.Since(time.Unix(0, tracker.last.Load())).Milliseconds()
				_, err := fmt.Fprintf(output, "PROGRESS stage=%s elapsed_ms=%d quiet_ms=%d\n", stage, elapsed, max(0, quiet))
				if err != nil {
					reporter.recordWriteError(err)
				}
			case <-reporter.stopped:
				return
			}
		}
	}()
	return reporter
}

func (reporter *progressReporter) recordWriteError(err error) {
	reporter.errMu.Lock()
	defer reporter.errMu.Unlock()
	if reporter.writeErr == nil {
		reporter.writeErr = err
	}
}

func (reporter *progressReporter) stop() error {
	close(reporter.stopped)
	<-reporter.done
	reporter.errMu.Lock()
	defer reporter.errMu.Unlock()
	return reporter.writeErr
}

// captureCommandBudget runs one owned command with streaming progress
// evidence. A positive budget adds a fixed duration bound on top of the
// caller's context. A non-positive budget runs uncapped: no fixed duration
// cut, bounded only by the caller's context (explicit cancellation), recorded
// in the receipt and COMMAND_START marker so uncapped execution stays
// auditable.
func captureCommandBudget(ctx context.Context, stage string, requested *exec.Cmd, budget time.Duration, output io.Writer, state *receipt) ([]byte, error) {
	var bounded context.Context
	if budget > 0 {
		var cancel context.CancelFunc
		bounded, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	} else {
		bounded = ctx
	}
	command := exec.CommandContext(bounded, requested.Path, requested.Args[1:]...)
	command.Dir, command.Env = requested.Dir, requested.Env
	var stdout bytes.Buffer
	tracker := &progressTracker{output: output}
	tracker.last.Store(time.Now().UnixNano())
	command.Stdout = io.MultiWriter(tracker, &stdout)
	command.Stderr = tracker
	entry := commandReceipt{Stage: stage, StartedUTC: time.Now().UTC().Format(time.RFC3339Nano)}
	if budget > 0 {
		deadline, _ := bounded.Deadline()
		entry.BudgetMilliseconds = max(0, time.Until(deadline).Milliseconds())
		if bounded.Err() != nil {
			entry.BudgetMilliseconds = 0
		}
	} else {
		entry.Uncapped = true
	}
	startMarker := fmt.Sprintf("COMMAND_START stage=%s started_utc=%s budget_ms=%d", stage, entry.StartedUTC, entry.BudgetMilliseconds)
	if entry.Uncapped {
		startMarker += " uncapped=true"
	}
	if _, err := fmt.Fprintln(output, startMarker); err != nil {
		return nil, err
	}
	executeStarted := time.Now()
	progress := startProgressMarkers(stage, output, tracker, executeStarted)
	code, err := execute(bounded, command, output)
	if progressErr := progress.stop(); progressErr != nil {
		err = errors.Join(err, progressErr)
	}
	entry.ExecuteMilliseconds = time.Since(executeStarted).Milliseconds()
	entry.Exit, entry.Cancelled = code, bounded.Err() != nil
	if command.Process != nil {
		groupCheckStarted := time.Now()
		absent := ownedGroupAbsent(command.Process.Pid)
		entry.GroupCheckMilliseconds = time.Since(groupCheckStarted).Milliseconds()
		entry.GroupAbsent = &absent
		if !absent {
			err = errors.Join(err, errors.New("auxiliary owned process group remains after bounded cleanup"))
		}
	}
	state.AuxiliaryCommands = append(state.AuxiliaryCommands, entry)
	_, writeErr := fmt.Fprintf(output, "\nCOMMAND_END stage=%s exit=%d cancelled=%t execute_ms=%d group_check_ms=%d\n", stage, code, entry.Cancelled, entry.ExecuteMilliseconds, entry.GroupCheckMilliseconds)
	err = errors.Join(err, writeErr)
	if err != nil {
		err = fmt.Errorf("%s: %w", stage, err)
	}
	return stdout.Bytes(), err
}

func execute(ctx context.Context, command *exec.Cmd, output io.Writer) (int, error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if command.Stdout == nil {
		command.Stdout = output
	}
	if command.Stderr == nil {
		command.Stderr = output
	}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGTERM) }
	command.WaitDelay = 5 * time.Second
	if err := command.Start(); err != nil {
		return -1, err
	}
	err := command.Wait()
	cleanupErr := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	if cleanupErr != nil && cleanupErr != syscall.ESRCH {
		err = errors.Join(err, cleanupErr)
	}
	if ctx.Err() != nil {
		err = errors.Join(err, ctx.Err())
	}
	return command.ProcessState.ExitCode(), err
}

func ownedGroupAbsent(processID int) bool {
	deadline := time.Now().Add(time.Second)
	for {
		if syscall.Kill(-processID, 0) == syscall.ESRCH {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type cleanLog struct {
	mu       sync.Mutex
	target   io.Writer
	pending  []byte
	replacer *strings.Replacer
}

func pathRedactor(source, temporary, tempRoot, home string) *strings.Replacer {
	var pairs []string
	for _, pair := range [][2]string{{source, "<source>"}, {temporary, "<isolated>"}, {home, "<home>"}, {"/private" + tempRoot, "<temp>"}, {tempRoot, "<temp>"}} {
		if pair[0] != "" {
			pairs = append(pairs, pair[0], pair[1])
		}
	}
	pairs = append(pairs, "\x00", "\\0")
	return strings.NewReplacer(pairs...)
}

func newLog(target io.Writer, source, temporary, home string) *cleanLog {
	return &cleanLog{target: target, replacer: pathRedactor(source, temporary, os.TempDir(), home)}
}

func (log *cleanLog) Write(data []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.pending = append(log.pending, data...)
	for {
		index := bytes.IndexByte(log.pending, '\n')
		if index < 0 {
			break
		}
		if _, err := io.WriteString(log.target, log.replacer.Replace(string(log.pending[:index+1]))); err != nil {
			return 0, err
		}
		log.pending = log.pending[index+1:]
	}
	return len(data), nil
}

func (log *cleanLog) flush() error {
	log.mu.Lock()
	defer log.mu.Unlock()
	_, err := io.WriteString(log.target, log.replacer.Replace(string(log.pending)))
	log.pending = nil
	return err
}
