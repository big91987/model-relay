# Model Relay engineering rules

Build one original product: a team-operated model API relay with a management UI and backend. Do not read, copy, translate or adapt New API implementation code, schema or assets. Official protocol and runtime documentation are valid references; cite them in architecture documents.

This project is developed through Agent Platform orchestration. Keep requirements, design, implementation and QA evidence in docs/workflow. Use the user's delegated automatic recommendations: document reasonable choices and proceed. Do not repeatedly request approval to move stages. Ask only for a genuinely ambiguous product boundary, expanded privileges, paid external use or destructive change.

Build a working backend and UI, not a static demonstration. Never implement a fake provider as the product's default. Isolated, explicitly labeled test upstreams are permitted for deterministic HTTP/SSE/error tests, but are not evidence of a real supplier integration. Do not copy any existing unrelated todo application.

Use standard public operational entry points. Persist data outside source files. Never commit tokens, generated admin passwords, encryption keys, SQLite files, local host paths, sessions, node_modules or runtime evidence containing secrets. Avoid logging prompts, completions and credentials by default. Do not alter database records to make tests pass.

The backend, management API, proxy, persistence and operational commands must be implemented in Go. HTML/CSS/JavaScript are allowed for the frontend served by Go. Do not use Node or Python as the product backend. Follow docs/roadmap.md and implement only docs/releases/v0.1.0.md for the first pipeline task; later milestones are not current acceptance gates.

Provide a project-owned Go verification entry such as make verify or scripts/verify.sh: formatting, go vet, go test (including actual HTTP integration), and build. Use locked Go modules. Test processes own isolated temporary directories and ephemeral ports; never touch a user's configured upstream or data. A browser development dependency is allowed only for testing, never as the backend.

The platform's existing browser.check tool serves static roots only: use it for design prototypes, not as evidence that backend APIs work. Backend UI journeys must start the actual Go service and use the project verification entry; the fixed project test Connector runs host-only verification. Independent QA checks real receipts, code/version consistency and failure coverage; do not require broad Agent sandbox elevation to repeat a host-only listening test. Preserve sandbox limitations separately.

## Workbench UI checks during development

- For changes limited to the management workbench HTML, CSS, or client behavior, start with `internal/relay/web/workspace.*` and `tests/browser/workspace.test.mjs`. Run `node --test tests/browser/workspace.test.mjs` for the workbench checks. Run another focused check when the change also affects its coverage.
- The existing real-service workbench journey is `console-real-go-ui` in `tests/browser/console.mjs`. Reuse its `pressNav` helper for navigation. At 390 px the Menu button toggles the sidebar, so account for whether the sidebar is already open. Add browser assertions here when the user-visible behavior requires them.
- Let the fixed test stage run the selected `make verify-quick` or `make verify`, including Go build and real HTTP/browser checks. For a UI-only change, leave those checks to that stage. The native development environment cannot bind the servers used by `make quick-go-test` and `make browser-quick`. Hand those checks to the fixed stage and record the result there. Independent QA uses the existing evidence and acceptance process.
- After a fixed console browser failure, hand off to the configured **Host browser recheck** (`browser_recheck`) to verify a repair. The host selects the failed viewport from the receipt and runs its existing console journey, including setup, in an isolated checkout. The development environment does not install or start Chromium. A targeted recheck is diagnostic evidence; submit the result to the normal project gate and independent QA.

Git branch, publishing and draft PR are handled by platform Connectors. Do not merge the source branch, trigger production deployment, change unrelated repositories or widen permissions. No stage should claim real provider validation before credentials and provider responses are actually available.

## Architecture checks

[architecture.json](architecture.json) declares current production package boundaries. Use `make architecture-check` locally when changing those boundaries or investigating an architecture finding. The pipeline has a separate architecture review. Read [the integration and scope](docs/engineering/architecture-checks.md). The installed tool in `.harness/archcheck` is versioned from Agent Platform, not maintained locally. Keep its SOURCE.json and use the maintenance installer for upgrades. Rule success does not prove domain-model quality or product acceptance.
