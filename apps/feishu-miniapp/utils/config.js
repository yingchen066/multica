// API base URL for the Multica backend.
//
// Production: https://api.multica.ai
// Staging:    https://multica-api.copilothub.ai
// Local dev:  http://<your-lan-ip>:8080
//
// The Feishu mini program runtime forbids http:// unless the host is added
// to the project's "request domain whitelist" (开发者工具 -> 详情 -> 域名信息),
// or `urlCheck` is disabled in project.config.json during development.
const API_URL = "https://api.multica.ai";

module.exports = {
  API_URL,
  CLIENT_PLATFORM: "feishu-miniapp",
  CLIENT_VERSION: "0.1.0",
};
