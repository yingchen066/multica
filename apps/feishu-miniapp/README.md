# Multica Feishu Mini Program

A native Feishu (Lark) mini program client for Multica. Connects to the same
backend as `apps/web`, `apps/desktop`, and `apps/mobile`.

## Status

First version — covers the same four flows every Multica client ships:

- Email + verification code login (`/auth/send-code`, `/auth/verify-code`)
- Workspace list & switch (`/api/workspaces`)
- Issue list, paginated and pull-to-refresh (`/api/issues`)
- Issue detail (`/api/issues/{id}`)

Comments, mentions, real-time WS updates, attachments and editing are
deliberately out of scope until the basic surface ships and we have feedback.

## Why native and not Taro

The Feishu mini program runtime executes JS in its own VM with bespoke
APIs (`tt.request`, `tt.setStorageSync`, `.ttml`/`.ttss` markup). A native
build keeps the tooling story simple — open the directory in the Feishu
Developer Tools, hit run, no monorepo bundler in between. We can revisit
if we ever need to share view code with WeChat / Alipay mini programs.

## Develop

1. Install the **Feishu Developer Tools** (飞书开发者工具) for your platform:
   https://open.feishu.cn/document/uYjL24iN/uIzN4QjLychOA4iIvgDO
2. In the IDE, **Import project** → point at this directory (`apps/feishu-miniapp/`).
3. Leave the App ID empty for a test session, or paste the App ID issued by
   the workspace admin into `project.config.json` for a real preview.
4. Edit `utils/config.js` to point `API_URL` at the backend you want to hit:
   - Production: `https://api.multica.ai` (default)
   - Staging: `https://multica-api.copilothub.ai`
   - Local: `http://<your-LAN-ip>:8080` — and disable URL check in
     `project.config.json` (`setting.urlCheck = false`, already off by default).
5. Once a real App ID is in place, register the backend host in the Feishu
   developer console: **开发者后台 → 安全设置 → 域名白名单**. The runtime
   blocks `tt.request` to any host not on the list when `urlCheck` is true.

## Code layout

```
app.json                 # Global config — registered pages, window chrome
app.js                   # App() entry, decides initial route from storage
app.ttss                 # Global tokens + .btn / .field / .card primitives
project.config.json      # Feishu DevTools project config (gitignored fields)
sitemap.json             # Search indexing rules
pages/
  login/                 # 1-page email + code flow (`step` state machine)
  workspaces/            # Workspace picker, persists slug then re-launches
  issues/                # Paginated issue list for the active workspace
  issue/                 # Issue detail
utils/
  api.js                 # tt.request wrapper, Bearer + X-Workspace-Slug
  config.js              # API_URL + client headers
  issue-status.js        # status → label + colour, mirrors mobile
  storage.js             # tt.storage wrappers, single source of keys
```

## Backend contract

The mini program talks to the same HTTP API as every other client. Same
auth headers as `apps/mobile/data/api.ts`:

```
Authorization: Bearer <token>
X-Workspace-Slug: <slug>            # set after the user picks a workspace
X-Client-Platform: feishu-miniapp
X-Client-Version: 0.1.0
Content-Type: application/json
```

Token + active slug live in `tt.storage` (see `utils/storage.js`). A 401
clears both and re-launches to the login page (`utils/api.js`,
`onUnauthorized`).
