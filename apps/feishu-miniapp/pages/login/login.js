const api = require("../../utils/api.js");
const storage = require("../../utils/storage.js");

Page({
  data: {
    step: "email", // "email" | "code"
    email: "",
    code: "",
    submitting: false,
    error: "",
  },

  onEmailInput(e) {
    this.setData({ email: e.detail.value, error: "" });
  },

  onCodeInput(e) {
    this.setData({ code: e.detail.value, error: "" });
  },

  onBack() {
    this.setData({ step: "email", code: "", error: "" });
  },

  async onSendCode() {
    const email = (this.data.email || "").trim();
    if (!email || this.data.submitting) return;
    this.setData({ submitting: true, error: "" });
    try {
      await api.sendCode(email);
      this.setData({ step: "code", submitting: false });
    } catch (err) {
      this.setData({
        submitting: false,
        error: err.message || "Couldn't send the code. Try again.",
      });
    }
  },

  async onVerify() {
    const code = (this.data.code || "").trim();
    const email = (this.data.email || "").trim();
    if (!code || this.data.submitting) return;
    this.setData({ submitting: true, error: "" });
    try {
      const res = await api.verifyCode(email, code);
      if (!res || !res.token) {
        throw new Error("Login failed: missing token in response.");
      }
      storage.setToken(res.token);
      if (res.user) storage.setUser(res.user);
      const app = getApp();
      if (app) app.globalData.user = res.user || null;
      tt.reLaunch({ url: "/pages/workspaces/workspaces" });
    } catch (err) {
      this.setData({
        submitting: false,
        error: err.message || "Invalid code. Try again.",
      });
    }
  },
});
