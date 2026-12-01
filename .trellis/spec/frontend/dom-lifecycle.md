# DOM and lifecycle

## Native controls
`web/index.html` supplies only the React mount point; React components in `web/src/app` render the stable IDs and labels listed in the implementation contract. Use native buttons/forms with explicit `label htmlFor`, keep untrusted text in JSX text nodes (never `dangerouslySetInnerHTML`), and keep focus-visible styles and the 600px responsive breakpoint in `web/src/styles/app.css`. Dialogs are native `<dialog>` elements kept mounted so their close/readback state remains observable.

## State ownership
`web/src/shared/api.ts` owns management requests, CSRF/idempotency headers, 401 signed-out handling and the epoch check that discards late responses. The dialog host guards duplicate submits synchronously, keeps non-sensitive drafts on rejection, and enters an unknown-result state without offering save. `App.tsx` clears page state and secrets on sign-out/tenant change and aborts in-flight work before showing login. See console-lifecycle.md for the expanded executable contract. A secret must not be copied into URL, storage, telemetry or display messages.

## Async rendering
loadVersion uses request identity, navigationVersion and AbortController to reject stale completions. It reads /healthz without management headers and displays unknown on failure without logging out. Navigation and logout invalidate version work. Keep these independent from password visibility; tests/browser/ui.test.mjs already covers stale, aborted, unknown, retry and raw versions.

## Boundary checks
Changing only input type must retain the same node and value. Never rebuild the form or use the password to derive state text. Shared lifecycle cleanup must remain correct for login, session restoration, logout and management 401. Add native browser coverage for keyboard, semantics and unintended form submission; see verification.md.

## Admin password visibility contract
The one-time secret dialog in `web/src/app/dialogs.tsx` toggles the input type between password and text and copies the in-memory value; it never mirrors the secret into another input or browser storage. Closing, navigating, switching tenant, sign-out or refresh removes the component state and the value.

Hidden/base: type=password, action 显示密码, status 密码已隐藏. Shown: type=text, action 隐藏密码, status 密码已显示. Empty input is valid for toggling; toggling neither submits nor runs constraint validation nor sends requests. signedIn and clearSecrets call passwordVisibility(false) after clearing values; API 401 still calls signedOut and therefore clears/hides even rejected login input. Other errors retain the existing error behavior.

The React console supplies native controls: buttons keep `type=button`, the dialog host owns `role=alert`/`aria-live` regions, and dynamic action names are not combined with `aria-pressed`. Native Tab/Enter/Space and click are the only activation paths; keydown handlers would risk double activation. `web/tests/login.test.tsx` covers password clearing and URL/storage invariance, `web/tests/dialogs.test.tsx` covers busy/unknown/secret lifecycle, and `tests/browser/console.mjs` proves native activation, focus/scroll ownership and login/logout at both viewport sizes. Screenshots must never include a revealed password input.
