const api = require("../../utils/api.js");
const storage = require("../../utils/storage.js");

function decorate(ws) {
  const name = ws && ws.name ? String(ws.name) : ws && ws.slug ? String(ws.slug) : "?";
  return Object.assign({}, ws, {
    initial: name.trim().charAt(0).toUpperCase() || "?",
  });
}

Page({
  data: {
    workspaces: [],
    loading: false,
    error: "",
  },

  onShow() {
    this.load();
  },

  onPullDownRefresh() {
    this.load().finally(() => tt.stopPullDownRefresh());
  },

  async load() {
    this.setData({ loading: true, error: "" });
    try {
      const raw = await api.listWorkspaces();
      const list = Array.isArray(raw) ? raw : [];
      this.setData({
        workspaces: list.map(decorate),
        loading: false,
      });
    } catch (err) {
      this.setData({
        loading: false,
        error: err.message || "Couldn't load workspaces.",
      });
    }
  },

  onPick(e) {
    const { slug } = e.currentTarget.dataset;
    if (!slug) return;
    storage.setWorkspaceSlug(slug);
    tt.reLaunch({ url: "/pages/issues/issues" });
  },

  onSignOut() {
    tt.showModal({
      title: "Sign out?",
      content: "You'll need to verify your email again to sign back in.",
      success: (res) => {
        if (!res.confirm) return;
        storage.clearAll();
        const app = getApp();
        if (app) app.globalData.user = null;
        tt.reLaunch({ url: "/pages/login/login" });
      },
    });
  },
});
