const api = require("../../utils/api.js");
const storage = require("../../utils/storage.js");
const status = require("../../utils/issue-status.js");

const PAGE_SIZE = 30;

function decorate(issue) {
  return Object.assign({}, issue, {
    statusLabel: status.labelFor(issue && issue.status),
    statusColor: status.colorFor(issue && issue.status),
  });
}

Page({
  data: {
    issues: [],
    loading: false,
    loadingMore: false,
    error: "",
    slug: "",
    offset: 0,
    hasMore: true,
  },

  onLoad() {
    this.setData({ slug: storage.getWorkspaceSlug() || "" });
  },

  onShow() {
    if (!storage.getWorkspaceSlug()) {
      tt.reLaunch({ url: "/pages/workspaces/workspaces" });
      return;
    }
    this.reset();
    this.load();
  },

  onPullDownRefresh() {
    this.reset();
    this.load().finally(() => tt.stopPullDownRefresh());
  },

  onReachBottom() {
    if (this.data.loading || this.data.loadingMore || !this.data.hasMore) return;
    this.loadMore();
  },

  reset() {
    this.setData({ issues: [], offset: 0, hasMore: true, error: "" });
  },

  async load() {
    this.setData({ loading: true, error: "" });
    try {
      const res = await api.listIssues({ limit: PAGE_SIZE, offset: 0 });
      const list = (res && Array.isArray(res.issues) ? res.issues : []).map(
        decorate,
      );
      this.setData({
        issues: list,
        offset: list.length,
        hasMore: list.length >= PAGE_SIZE,
        loading: false,
      });
    } catch (err) {
      this.setData({
        loading: false,
        error: err.message || "Couldn't load issues.",
      });
    }
  },

  async loadMore() {
    this.setData({ loadingMore: true });
    try {
      const res = await api.listIssues({
        limit: PAGE_SIZE,
        offset: this.data.offset,
      });
      const more = (res && Array.isArray(res.issues) ? res.issues : []).map(
        decorate,
      );
      this.setData({
        issues: this.data.issues.concat(more),
        offset: this.data.offset + more.length,
        hasMore: more.length >= PAGE_SIZE,
        loadingMore: false,
      });
    } catch (err) {
      this.setData({
        loadingMore: false,
        error: err.message || "Couldn't load more issues.",
      });
    }
  },

  onSwitchWorkspace() {
    tt.reLaunch({ url: "/pages/workspaces/workspaces" });
  },

  onOpen(e) {
    const { id } = e.currentTarget.dataset;
    if (!id) return;
    tt.navigateTo({ url: `/pages/issue/issue?id=${encodeURIComponent(id)}` });
  },
});
