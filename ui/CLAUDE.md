# ui/ — Serendip Console

React + Vite + TypeScript (strict). Spec: `specs/016-ui-mvp/`. Design
rules: `ui/DESIGN.md`. Dependency decisions: ADR 0012.

## Rules

- Pure API client; no privileged calls, no logic the API does not expose
  (constitution 7). Every form shows the API request it sends.
- Honest capability display (constitution 6): single-node installs say so;
  unbuilt features are labelled "not available yet", never mocked. No fake
  metrics, charts or activity.
- Every delete goes through `DeleteConfirm` (constitution 5, spec 019): it
  shows what will be removed and the request, and the server records the
  delete as an Approval. Removing a role assignment (spec 017) keeps its
  own confirmation; the server records an Approval for it too.
- Secrets: only `components/SecretPeek` reads a value
  (`GET /v1/secrets/{id}/value`), for its eye (spec 035 T054). It keeps it
  in its own state for 30 seconds, never in a poll, storage or address; the
  server wants the person's password again first (`lib/passwordAgain`,
  also for the recovery kit, which holds three values). A typed value lives only
  in the state of `components/NewSecret`'s and `components/SecretItem`'s
  dialogs, and `screens/app/Variables`'s, until it's sent. It's in
  no address, storage, poll's cache or error, and "Same request through the
  API" shows `(hidden)`. Its field is `SecretValueFields`: not a password
  field, which browsers offer to remember.
- One-time values (a join invitation's code, a password link, a backup vault's encryption
  key) are shown once, from the answer that made them, and live only in
  that component's state until the person is done. They never go into a
  poll's cache, a URL or the "Same request through the API" box.
- Never render API data as HTML (`dangerouslySetInnerHTML`, `innerHTML`):
  text only. Links from API data only for `http:`/`https:` URLs.
- No token, session ID or secret value in JS, storage, URLs or logs. The
  browser holds only the HttpOnly session cookie; every authenticated call
  is a same-origin `fetch` with the `X-Serendip-Csrf: 1` header.
  - **One exception, the setup code** (spec 033, RP-293): before anyone can
    sign in, the wizard sends it as `Authorization: Setup <code>`
    (`setupFetch`) and keeps it in `sessionStorage` for reloads, cleared
    once the install is up. Never in a URL or the request shown. The
    password and the recovery kit the wizard sends live only in component
    state, and are shown as `(hidden)` in "Same request through the API".
- The production build runs under a strict CSP (`script-src 'self'`, no
  inline scripts or styles, `connect-src 'self'`). Nothing loads from a
  third-party origin: fonts are bundled, no CDN, no analytics.
- One design system: tokens and shared components only (`ui/DESIGN.md`).
  No one-off colours, sizes or components in screens.
- The JS budget covers the first load only (`scripts/check-size.mjs`).
  The frame, Home and a Project's overview are in it; every other area
  loads on demand (`area` in `src/routes.tsx`), early when a link to it is
  pointed at. Nothing in the first load may import such a screen
  statically, or it falls back into it (RP-164, spec 035).
- An address is defined once, in `src/routes.tsx`, and built with
  `lib/addresses.ts`. One that changes gets a line in
  `lib/oldAddresses.ts`: sent messages and bookmarks keep working.
  - Code uses addresses with IDs only. The browser shows names
    (`/projects/shop/development/apps/web`): `lib/names.ts` translates, in
    the router. So read the address with `useLocation` or
    `currentLocation`, never `window.location`. A new section of a Project
    goes in its `sections`.
- What's typed and shown in a terminal (`src/lib/shell.ts`) goes nowhere
  else: not in state, storage, an address, an error or "Same request". Its
  requests use `apiSend`, which doesn't make the page's polls ask again.
- Every API operation is called here or listed in `console-omissions.json`
  with a reason (spec 035 T036). `go test ./api -run TestConsole` reads the
  source for it: a new way to send a request (a hook or component that takes
  a path) gets a line in `api/console_coverage_test.go`.
- Only polls share answers (`api/shared.ts`). Read what a form will edit
  with a plain `apiFetch`, which always asks the server.

## Dependencies (supply chain)

- Runtime dependencies are only `react`, `react-dom` and `@xterm/xterm`,
  which only the terminal's page loads (`src/lib/shellScreen.ts`).
  `scripts/xterm.ts` corrects it while building, so an update may stop the
  build: ADR 0012's amendment says what to check then. Adding any
  package (runtime or dev) needs an ADR 0012 update first: what it buys,
  maintainers, licence, transitive count.
- Versions are exact and at least 14 days old when added; pnpm also
  refuses anything younger than 7 days (`minimumReleaseAge`).
- No dependency may run an install or build script (`ignore-scripts`,
  empty `onlyBuiltDependencies`, `strictDepBuilds`).
- Review the `pnpm-lock.yaml` diff on every dependency change.

## Install hygiene

Run installs and builds with **no credentials in the environment**: no
`GITHUB_TOKEN`, `GH_TOKEN`, `NPM_TOKEN` or `NODE_AUTH_TOKEN`. The
`guard` script refuses to run otherwise. pnpm comes from corepack, pinned
by hash in `package.json` (`packageManager`); nothing is installed globally.

## Commands (from `ui/`)

```
corepack pnpm install --frozen-lockfile   # never a plain install in CI/verify
corepack pnpm audit --audit-level high
corepack pnpm typecheck
corepack pnpm test
node scripts/check-copy.mjs   # no text of 20 words or more (part of test and build); exceptions need a reason
corepack pnpm build    # writes ../cmd/serendipd/console/dist/app, checks the first load's JS budget (176 KiB gz, RP-164)
corepack pnpm dev      # vite dev server, proxies /v1 and /auth to serendipd on :8080
```

After `build`, rebuild `serendipd` to embed the new console. Without a
build, `serendipd` serves a "console not built" page and the API works.

`ui/go.mod` only fences this directory off from the root Go module, so Go
tooling never walks `node_modules`. Don't put Go code here.
