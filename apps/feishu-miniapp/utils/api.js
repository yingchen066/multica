// HTTP client for the Multica backend, modelled after apps/mobile/data/api.ts.
//
// Same contract:
//   - Bearer auth on Authorization header (no cookies, no CSRF)
//   - X-Workspace-Slug carries the active workspace (server resolves slug → id)
//   - JSON body and JSON response
//   - 401 invokes onUnauthorized so the app can redirect to /login
//
// We deliberately keep parsing tolerant — every consumer must treat fields as
// possibly missing. See CLAUDE.md "API Response Compatibility": an installed
// mini program version may outlive the server build it was authored against.

const { API_URL, CLIENT_PLATFORM, CLIENT_VERSION } = require("./config.js");
const storage = require("./storage.js");

let onUnauthorized = null;

function setUnauthorizedHandler(fn) {
  onUnauthorized = fn;
}

function buildHeaders(extra) {
  const headers = Object.assign(
    {
      "Content-Type": "application/json",
      "X-Client-Platform": CLIENT_PLATFORM,
      "X-Client-Version": CLIENT_VERSION,
    },
    extra || {},
  );
  const token = storage.getToken();
  if (token) headers["Authorization"] = `Bearer ${token}`;
  const slug = storage.getWorkspaceSlug();
  if (slug) headers["X-Workspace-Slug"] = slug;
  return headers;
}

// Wrap tt.request in a promise. Returns the parsed body on 2xx, throws an
// ApiError otherwise. The Feishu runtime always resolves tt.request unless
// the network itself fails — non-2xx responses come back via `success`, not
// `fail`, so we branch on statusCode.
function request(path, options) {
  const opts = options || {};
  return new Promise((resolve, reject) => {
    tt.request({
      url: `${API_URL}${path}`,
      method: opts.method || "GET",
      data: opts.data,
      header: buildHeaders(opts.header),
      success(res) {
        const status = res.statusCode;
        if (status >= 200 && status < 300) {
          resolve(res.data);
          return;
        }
        if (status === 401 && typeof onUnauthorized === "function") {
          onUnauthorized();
        }
        const message =
          (res.data && (res.data.error || res.data.message)) ||
          `Request failed (${status})`;
        reject(new ApiError(message, status, res.data));
      },
      fail(err) {
        reject(
          new ApiError(
            (err && err.errMsg) || "Network error",
            0,
            undefined,
          ),
        );
      },
    });
  });
}

class ApiError extends Error {
  constructor(message, status, body) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

// --- Auth ---
function sendCode(email) {
  return request("/auth/send-code", {
    method: "POST",
    data: { email },
  });
}

function verifyCode(email, code) {
  return request("/auth/verify-code", {
    method: "POST",
    data: { email, code },
  });
}

function getMe() {
  return request("/api/me");
}

// --- Workspaces ---
function listWorkspaces() {
  return request("/api/workspaces");
}

// --- Issues ---
function listIssues(params) {
  const search = [];
  if (params) {
    Object.keys(params).forEach((k) => {
      const v = params[k];
      if (v == null) return;
      if (Array.isArray(v)) {
        if (v.length > 0) search.push(`${k}=${encodeURIComponent(v.join(","))}`);
      } else {
        search.push(`${k}=${encodeURIComponent(String(v))}`);
      }
    });
  }
  const qs = search.length ? `?${search.join("&")}` : "";
  return request(`/api/issues${qs}`);
}

function getIssue(id) {
  return request(`/api/issues/${id}`);
}

module.exports = {
  ApiError,
  setUnauthorizedHandler,
  sendCode,
  verifyCode,
  getMe,
  listWorkspaces,
  listIssues,
  getIssue,
};
