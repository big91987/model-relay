# Native management UI specs

The production console is a React 19 + TypeScript single-page app built by Vite from `web/` and embedded from `internal/relay/web/dist` (never committed). Source boundaries: `web/src/{app,shared,features}` and `web/src/styles`; tests live in `web/tests`. Node is a build/test dependency only, the Go process serves the assets.

Schema1/2 are storage versions only and serve no UI. Read [workspace contracts](workspace-contracts.md), [console ownership](console-lifecycle.md) and the [implementation contract](../../docs/workflow/runs/e7c9a9b65090c66878d4d19002513697/implementation-contract.md) before changing the production console.

## Pre-Development Checklist
Read [DOM and lifecycle](dom-lifecycle.md), [console ownership](console-lifecycle.md) and [verification](verification.md), then ../guides/index.md and applicable thinking guides. For verification entry or lockfile work also read [dependency preparation](dependency-preparation.md). Trace signedIn, signedOut and clearSecrets before editing secret controls.

## Quality Check
Re-read the applicable guides; inspect changed DOM IDs/semantics and state transitions. Run make verify. For dependency preparation, preserve all gates and check independent entry points and fail-fast installation. VM tests are not evidence of native keyboard behavior or real authentication. Keep health/version regression tests intact.
