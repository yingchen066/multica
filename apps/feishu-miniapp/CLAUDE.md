# CLAUDE.md — Feishu Mini Program

Rules for `apps/feishu-miniapp/`. Read this before touching the directory.
Top-level rules in `/CLAUDE.md` still apply unless contradicted here.

## What this app is

A **native Feishu (Lark) mini program**. Runs inside the Feishu client on
iOS / Android / desktop, distributed through the Feishu app store. Code
runs in Feishu's JS VM (`tt.*` global) — not in a browser, not in React
Native. No DOM, no React, no Next.js.

## What this app shares

**Nothing at runtime.** The mini program is fully isolated:

- It runs in a sandboxed JS VM with no module resolution for `node_modules`,
  no bundler, no JSX. Importing from `@multica/core` / `@multica/views` /
  `@multica/ui` is impossible at runtime — Feishu DevTools won't compile it.
- It uses the same **HTTP API** as web/desktop/mobile, and matches their
  auth and header conventions (`Authorization`, `X-Workspace-Slug`,
  `X-Client-Platform`). That contract is the only thing shared.

If a piece of pure-data logic ever needs to be duplicated between mobile
and this app, copy it — do not import. The cost of a copy here is much
lower than the cost of fighting the build pipeline.

## Tech-stack baseline

- **Runtime**: Feishu mini program JS VM (`tt.*` API). Treat it as a strict
  subset of ES2017 — async/await is fine, but no top-level `await`, no
  dynamic `import()`, no `URL` global.
- **Markup**: `.ttml` (Feishu's analogue to WXML). `tt:if`, `tt:for`,
  `bindtap`. **Not JSX.**
- **Styles**: `.ttss`. Units are `rpx` (1rpx = 1/750 screen width). Don't
  use `px` for layout — it doesn't scale with screen size.
- **Storage**: `tt.setStorageSync` / `tt.getStorageSync`. Wrap them — never
  scatter raw key strings.
- **HTTP**: `tt.request`. Wrap it — every consumer goes through `utils/api.js`.
- **Navigation**: `tt.navigateTo`, `tt.reLaunch`. No router library.

## Hard rules

- **Never import from other workspace packages.** No `@multica/core`,
  `@multica/ui`, `@multica/views`, `@multica/mobile`. The runtime can't
  resolve them. If you find yourself wanting to, copy the values across.
- **All HTTP goes through `utils/api.js`.** Don't call `tt.request` directly
  from a page — the auth headers, 401 handling, and base URL all live there.
- **All token / slug reads go through `utils/storage.js`.** One file owns
  the key names so they can't drift.
- **Server responses are untyped JSON.** Treat every field as possibly
  missing. Default to `""` / `[]` / `null` on the consumer side. Same rule
  as the rest of the codebase — see top-level CLAUDE.md "API Response
  Compatibility". An installed mini program version sits in the user's
  Feishu client; updates roll out gradually, so the backend will drift
  ahead of any given build.
- **Don't hard-fail on unrecognised enum values.** `issue-status.js` and
  any future label maps fall back to a generic label. Never throw.
- **Persist only what survives a force-quit usefully**: token, active
  workspace slug, user record. Never persist server lists (issues,
  workspaces) — fetch fresh on `onShow`.

## File extensions cheat sheet

```
page-foo/
  page-foo.json     # per-page config: nav bar title, pull-down refresh, ...
  page-foo.ttml     # template (Feishu's WXML — view / block / input / tt:if)
  page-foo.ttss     # styles (Feishu's WXSS — rpx units, page-scoped)
  page-foo.js       # Page({ data, onLoad, onShow, methods }) — no React
```

## Adding a new page

1. Add `pages/<name>/<name>.{ttml,ttss,js,json}`.
2. Register it in `app.json` under `pages`. **Order matters** — the first
   entry is the launch page if `app.js` doesn't `reLaunch` immediately.
3. If the page needs auth, gate it inside `onShow` by checking
   `storage.getToken()` and `storage.getWorkspaceSlug()` and bouncing to
   `/pages/login/login` or `/pages/workspaces/workspaces` as appropriate.

## Workspace context

The active workspace lives in storage (`utils/storage.js`,
`getWorkspaceSlug`). `utils/api.js` reads it on every request and stamps
`X-Workspace-Slug`. To "switch workspace" you call
`storage.setWorkspaceSlug(newSlug)` then `tt.reLaunch` so no stale page
keeps the previous slug alive. The pattern mirrors `setCurrentWorkspace`
in `@multica/core/platform` — same idea, different transport.

## Build / preview

There is no `pnpm build` target. The Feishu Developer Tools (open the
directory, hit "Compile") is the only build pipeline. CI does not build
this app today. Adding a CI build would mean installing the Feishu CLI;
defer until the app actually ships.

`pnpm` workspace membership exists only so the directory shows up in
`pnpm list` and so `pnpm install` doesn't trip over it. The `dev` script
in `package.json` just prints instructions — don't wire it to anything
real.
