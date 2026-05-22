// Thin wrappers around tt.storage so callers don't sprinkle string keys.
//
// Keep this single-file: the mini program persists very little client state
// (token + active workspace slug). Server data lives in fresh requests, not
// in storage — same rule as the other apps (see CLAUDE.md "State Management").

const TOKEN_KEY = "multica.token";
const WORKSPACE_SLUG_KEY = "multica.workspace.slug";
const USER_KEY = "multica.user";

function getToken() {
  try {
    return tt.getStorageSync(TOKEN_KEY) || null;
  } catch (e) {
    return null;
  }
}

function setToken(token) {
  if (token) tt.setStorageSync(TOKEN_KEY, token);
  else tt.removeStorageSync(TOKEN_KEY);
}

function getWorkspaceSlug() {
  try {
    return tt.getStorageSync(WORKSPACE_SLUG_KEY) || null;
  } catch (e) {
    return null;
  }
}

function setWorkspaceSlug(slug) {
  if (slug) tt.setStorageSync(WORKSPACE_SLUG_KEY, slug);
  else tt.removeStorageSync(WORKSPACE_SLUG_KEY);
}

function getUser() {
  try {
    return tt.getStorageSync(USER_KEY) || null;
  } catch (e) {
    return null;
  }
}

function setUser(user) {
  if (user) tt.setStorageSync(USER_KEY, user);
  else tt.removeStorageSync(USER_KEY);
}

function clearAll() {
  setToken(null);
  setWorkspaceSlug(null);
  setUser(null);
}

module.exports = {
  getToken,
  setToken,
  getWorkspaceSlug,
  setWorkspaceSlug,
  getUser,
  setUser,
  clearAll,
};
