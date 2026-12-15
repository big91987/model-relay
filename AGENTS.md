# Model Relay engineering rules

Build one original product: a team-operated model API relay with a management UI and backend. Do not read, copy, translate or adapt New API implementation code, schema or assets. Official protocol and runtime documentation are valid references; cite them in architecture documents.

Use Agent Platform orchestration for product development. Keep requirements, design, implementation and QA evidence in docs/workflow. Use the user's delegated automatic recommendations: document reasonable choices and proceed. Do not repeatedly request approval to move stages. Ask only for a genuinely ambiguous product boundary, expanded privileges, paid external use or destructive change.

Build a working backend and UI, not a static demonstration. Never implement a fake provider as the product's default. Isolated, explicitly labeled test upstreams are permitted for deterministic HTTP/SSE/error tests, but are not evidence of a real supplier integration. Do not copy any existing unrelated todo application.

Use standard public operational entry points. Persist data outside source files. Never commit tokens, generated admin passwords, encryption keys, SQLite files, local host paths, sessions, node_modules or runtime evidence containing secrets. Avoid logging prompts, completions and credentials by default. Do not alter database records to make tests pass.

The backend, management API, proxy, persistence and operational commands must be implemented in Go. HTML/CSS/JavaScript are allowed for the frontend served by Go. Do not use Node or Python as the product backend. Follow docs/roadmap.md and implement only docs/releases/v0.1.0.md for the first pipeline task; later milestones are not current acceptance gates.

Provide a project-owned Go verification entry such as make verify or scripts/verify.sh: formatting, go vet, go test (including actual HTTP integration), and build. Use locked Go modules. Test processes own isolated temporary directories and ephemeral ports; never touch a user's configured upstream or data. A browser development dependency is allowed only for testing, never as the backend.

The platform's existing browser.check tool serves static roots only: use it for design prototypes, not as evidence that backend APIs work. Backend UI journeys must start the actual Go service and use the project verification entry; the fixed project test Connector runs host-only verification. Independent QA checks real receipts, code/version consistency and failure coverage; do not require broad Agent sandbox elevation to repeat a host-only listening test. Preserve sandbox limitations separately.

## Focused Go tests during development and independent QA

Use `make dev-go-test PKG=./cmd/model-relay RUN='TestName|TestOther'` with the affected package and real test names. It prepares embedded assets, uses the workspace build cache, and fails on no passing test. Reuse that command for the baseline and candidate. Leave package-wide race, vet, and integration suites to the fixed change gate. For an independent source digest use `make dev-evidence`. Both entries use the same workspace compilation cache. Test results are always fresh. If a nested Git fixture or listener needs host-only permissions, identify the exact case in the fixed receipt and report the limitation. Avoid repeating permission probes. For CLI cases share the compiled executable within a build variant where possible.

## Workbench UI checks during development and independent QA

- In design, identify the affected pages, the observable AC, and which checks the fixed gate already owns. Use the affected React module in `web/src/` and its tests in `web/tests/`. For local component tests run `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/<file>`.
- Add or extend a focused journey in `tests/browser/focus/<page>.mjs` for each affected page. This also works for shared controls on multiple pages. Keep a single source of assertions. For non-empty usage and request logs, call `const {tenant} = await seedUsage()` at the start of the focused journey and select the resulting tenant (see [tests/README.md](tests/README.md)). Use `tests/browser/console.mjs` only for scenarios the focused journey cannot cover.
- Start with the browser tool's `focus` scope (local `make browser-focus`). It runs changed journeys at 1280 and 390 on separate Go installations. Capture the old page before checking the new behavior. If the UI was already edited, `before` (local `make browser-focus-before`) runs those journeys against HEAD. When a setup action fails, inspect the response and visible page state before retrying. A transient notice may disappear, and a successful request does not imply every field is shown. Assert the persisted outcome once the relevant response has rendered.
- Development and independent QA each run the targeted checks. The fixed change gate handles common journeys, other widths, build, lint and selected regression groups. The numeric browser scopes each run the whole console journey at that width. Use these to reproduce a specific failed check or verify a concrete coverage gap. Leave the other widths to the gate. State any missing coverage in the handoff.

## Change-based verification selection

See [test selection, workflow and receipts](tests/README.md). Use the task acceptance criteria in `HARNESS_TASK_DOCUMENTS` to map each changed behavior to a durable test and its run evidence in `implementation.md`. Put new tests in the existing project groups. New module boundaries belong in [the selection rules](tests/change-rules.json).

The product pipeline handles branch preparation, verification and draft PRs for business changes. Do not merge the source branch, trigger production deployment, change unrelated repositories or widen permissions. Harness and test tooling changes are implemented and verified directly in their maintenance source, then submitted for review under the applicable authorization. Real provider validation requires an actual provider response.

## Architecture checks

[architecture.json](architecture.json) declares current production package boundaries. Use `make architecture-check` locally when changing those boundaries or investigating an architecture finding. The pipeline has a separate architecture review. Read [the integration and scope](docs/engineering/architecture-checks.md). The installed tool in `.harness/archcheck` is versioned from Agent Platform, not maintained locally. Keep its SOURCE.json and use the maintenance installer for upgrades. Rule success does not prove domain-model quality or product acceptance.
