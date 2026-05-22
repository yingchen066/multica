const api = require("./utils/api.js");
const storage = require("./utils/storage.js");

App({
  globalData: {
    user: null,
  },

  onLaunch() {
    api.setUnauthorizedHandler(() => {
      storage.clearAll();
      this.globalData.user = null;
      // reLaunch unwinds the entire stack — we never want a stale page
      // sitting under the login screen.
      tt.reLaunch({ url: "/pages/login/login" });
    });

    // If we have a token, jump straight to the workspaces page. The actual
    // /api/me validation happens on that page so the launch is non-blocking.
    const token = storage.getToken();
    if (!token) {
      tt.reLaunch({ url: "/pages/login/login" });
      return;
    }
    const slug = storage.getWorkspaceSlug();
    if (slug) {
      tt.reLaunch({ url: "/pages/issues/issues" });
    } else {
      tt.reLaunch({ url: "/pages/workspaces/workspaces" });
    }
  },
});
