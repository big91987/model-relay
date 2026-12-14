# Model Relay engineering rules

Build one original product: a team-operated model API relay with a management UI and backend. Do not read, copy, translate or adapt New API implementation code, schema or assets. Official protocol and runtime documentation are valid references; cite them in architecture documents.

Use Agent Platform orchestration for product development. Keep requirements, design, implementation and QA evidence in docs/workflow. Use the user's delegated automatic recommendations: document reasonable choices and proceed. Do not repeatedly request approval to move stages. Ask only for a genuinely ambiguous product boundary, expanded privileges, paid external use or destructive change.

Build a working backend and UI, not a static demonstration. Never implement a fake provider as the product's default. Isolated, explicitly labeled test upstreams are permitted for deterministic HTTP/SSE/error tests, but are not evidence of a real supplier integration. Do not copy any existing unrelated todo application.

Use standard public operational entry points. Persist data outside source files. Never commit tokens, generated admin passwords, encryption keys, SQLite files, local host paths, sessions, node_modules or runtime evidence containing secrets. Avoid logging prompts, completions and credentials by default. Do not alter database records to make tests pass.

The backend, management API, proxy, persistence and operational commands must be implemented in Go. HTML/CSS/JavaScript are allowed for the frontend served by Go. Do not use Node or Python as the product backend. Follow docs/roadmap.md and implement only docs/releases/v0.1.0.md for the first pipeline task; later milestones are not current acceptance gates.

Provide a project-owned Go verification entry such as make verify or scripts/verify.sh: formatting, go vet, go test (including actual HTTP integration), and build. Use locked Go modules. Test processes own isolated temporary directories and ephemeral ports; never touch a user's configured upstream or data. A browser development dependency is allowed only for testing, never as the backend.

The platform's existing browser.check tool serves static roots only: use it for design prototypes, not as evidence that backend APIs work. Backend UI journeys must start the actual Go service and use the project verification entry; the fixed project test Connector runs host-only verification. Independent QA checks real receipts, code/version consistency and failure coverage; do not require broad Agent sandbox elevation to repeat a host-only listening test. Preserve sandbox limitations separately.

## Focused Go tests during development and independent QA

Use `make dev-go-test PKG=./cmd/model-relay RUN='TestName|TestOther'` with the affected package and real test names. It prepares embedded assets, uses the workspace build cache, and fails on no passing test. Reuse that command for the baseline and candidate. Leave package-wide race, vet, and integration suites to the fixed change gate. For CLI cases share the compiled executable within a build variant where possible.

## Workbench UI checks during development

- For management workbench changes, start with the affected React module in `web/src/` and its tests in `web/tests/`. For a local feature use `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/<file>` if applicable. The fixed workflow runs console-test, lint, build and architecture checks when selected; do not repeat those suites in development for a local change.
- For one existing page `web/src/features/<page>.tsx`, add or extend `tests/browser/focus/<page>.mjs`. The browser tool's `focus` scope (local `make browser-focus`) runs the changed journeys on isolated real Go installations at 1280 and 390. Write the journey before editing the page. Capture the old state BEFORE checking the changed behavior. If the UI was already edited, scope `before` (local `make browser-focus-before`) runs the new journey against the original HEAD without modifying the checkout. Use `focus` on the candidate. Keep the original failure and compare both states. Export `default async ({page,nav,width,capture,check}) => { ... }`. You are signed in. Use `await nav('页面标题')`, await a stable UI state, `await capture()` for the same action before assertions on both versions, and `check(boolean, label)` for each actual outcome. Preserve FOCUS_IMAGE paths as evidence per the workflow. See [test entry](tests/README.md) for selection and limits.
- Assert the persisted page state after the relevant response. A transient notice can disappear while changing context. For a new control, check its presence directly when the page is ready so the missing control on the baseline yields the intended assertion. Use the relevant focused cases locally. The fixed change gate covers common console journeys and other widths for shared files. A failed full journey can be rechecked at its reported width via the same browser tool.
- The real-service workbench journey `console-real-go-ui` is in `tests/browser/console.mjs`. Reuse its navigation helpers and keep the 390 px sidebar behavior in mind when adding assertions.
- Use the project's configured browser tool from development or QA to reproduce or recheck a user journey on the affected viewport. The fixed test stage runs the project verification entry configured in the workflow. Independent QA checks the same candidate against the acceptance criteria.

## Change-based verification selection

See [test selection, workflow and receipts](tests/README.md). Use the task acceptance criteria in `HARNESS_TASK_DOCUMENTS` to map each changed behavior to a durable test and its run evidence in `implementation.md`. Put new tests in the existing project groups. New module boundaries belong in [the selection rules](tests/change-rules.json).

The product pipeline handles branch preparation, verification and draft PRs for business changes. Do not merge the source branch, trigger production deployment, change unrelated repositories or widen permissions. Harness and test tooling changes are implemented and verified directly in their maintenance source, then submitted for review under the applicable authorization. Real provider validation requires an actual provider response.

## Architecture checks

[architecture.json](architecture.json) declares current production package boundaries. Use `make architecture-check` locally when changing those boundaries or investigating an architecture finding. The pipeline has a separate architecture review. Read [the integration and scope](docs/engineering/architecture-checks.md). The installed tool in `.harness/archcheck` is versioned from Agent Platform, not maintained locally. Keep its SOURCE.json and use the maintenance installer for upgrades. Rule success does not prove domain-model quality or product acceptance.
