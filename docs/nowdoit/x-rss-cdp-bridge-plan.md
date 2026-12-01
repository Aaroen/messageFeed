# X（Twitter）零费用 RSS 接入调研与分阶段实施方案

> 编写日期：2026-12-01  
> 目标分支：`feat/x-cdp-rss-and-agent-follow`（基于 `master` `c00e2b0`）  
> 核心约束：**零费用自托管 + 统一输出标准 RSS 2.0 + 支持 Agent 受控关注/取关 + K3s（GCP HK 控制面 / WSL 家宽工作节点）**

---

## 1. 背景与既有方案失败根因

`messageFeed` 此前通过 `deploy/helm/messagefeed/templates/community-x.yaml` 与 `deploy/helm/messagefeed/files/x-bridge.mjs` 接入 X：在 Pod 内运行登录态浏览器，通过 CDP 抽取 `auth_token` 注入锁死 sha256 的旧版 `diygod/rsshub` 容器，再抓取 `/twitter/home_latest` 与 `/twitter/user/<handle>`。

该方案在 2026 年持续失效的三个根因：

1. **X 高频轮换内部签名与 GraphQL Hash**：X 每 2–4 周变更一次前端 webpack chunk（`ClientTransaction` / `KEY_BYTE`）与 GraphQL `doc_id`（[unclecode/twikit 维护说明](https://github.com/unclecode/twikit)），固定版本的 RSSHub 镜像很快就会返回 401/502。
2. **机房 IP 与高频轮询风控**：2026 年 X 对云机房 IP（如 GCP/AWS）的 Cloudflare Turnstile 与限流极为严格（[xthread-agent 实测](https://github.com/Bilal140202/xthread-agent)），单号逐个轮询多个博主极易触发 429 或锁号。
3. **写操作缺失**：旧架构仅通过 RSSHub 只读拉取，无法支持 Agent 受控执行关注/取关以动态调整信息流。

---

## 2. 2026 年 12 月社区方案调研与排雷

### 2.1 已失效 / 不再推荐的路线

- **Nitter / XCancel**：2026 年 8 月 24 日收到 X Corp 律师函后 `nitter.net` 与 `xcancel.com` 下线（HTTP 451），主仓库已于 2026 年 9 月 11 日归档停更（[TwitterAPI.io 实测](https://twitterapi.io/blog/nitter-alternative)、[TwexAPI 汇总](https://docs.twexapi.io/comparison/nitter-alternatives)）。
- **snscrape / twint / 原版 `d60/twikit==2.3.3` / ntscraper**：2026 年 12 月实测均已失效（[TwexAPI 2026-12-01 实测](https://twexapi.io/twitter-scraping-libraries)）；原版 `d60/twikit` 自 2026 年 3 月 `ClientTransaction` 变动后上游未再合入修复（[d60/twikit#408](https://github.com/d60/twikit/issues/408?timeline_page=1)）。
- **X 官方自助 API（Pay-Per-Use）**：除需按量付费（读推文 `$0.005/条`）外，2026 年 4 月起官方已对自助开发者移除关注（follow）、点赞和引用接口（[Outstand 2026-09](https://www.outstand.so/blog/x-api-pricing)、[issoh 2026-10](https://www.issoh.co.jp/tech/details/17501/)），无法满足写操作需求。
- **`syndication.twitter.com` 时间线接口**：目前高频返回 HTTP 429（[实测分析](https://twitterapi.io/blog/embed-tweets-on-website)），不可用于稳定订阅。

### 2.2 仍可用的零费用开源方案对比

| 方案 | 核心机制 | 抗接口轮换 | 是否支持关注/取关 | 内存开销 | 结论 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **CDP 浏览器直采 GraphQL → RSS 2.0（主推）** | 复用现有 `x-browser`，砍掉 RSSHub；通过 CDP 拦截真实浏览器拉回的 GraphQL JSON 直接拼装 RSS 2.0，并在页面上下文执行写操作（[Scrapfly 2026 指南](https://scrapfly.io/blog/posts/how-to-scrape-twitter)） | **最强**（浏览器始终跑 X 最新 JS 与真实指纹） | **支持**（写操作风控最低） | 高（~1GB） | **本次主推实施方案** |
| **[unclecode/twikit](https://github.com/unclecode/twikit) / [PawiX25/twifork](https://github.com/PawiX25/twifork)** | 活跃维护的 `twikit` 分支，带每日 CI 冒烟；支持 `follow_user` / `unfollow_user` / `add_list_member`（[twikit 文档](https://twikit.readthedocs.io/en/latest/twikit.html)） | 中强（需跟随上游定期升版） | **支持** | 极低（~80MB） | 轻量备选（WSL 内存吃紧时切换） |
| **[Scweet](https://scrapfly.io/blog/posts/best-twitter-scrapers-github)** | `curl_cffi` TLS 指纹伪装 + 启动时自动抓取最新 `query_id`（`manifest_scrape_on_init=True`） | 强 | 不支持（只读） | 极低（~80MB） | 仅适合纯只读场景 |
| **[vladkens/twscrape](https://twexapi.io/twitter-scraping-libraries)**（v0.21.1） | SQLite 多小号 Cookie 池自动轮换抗 429 | 中强 | 不支持（只读） | 极低（~80MB） | 仅适合大批量只读抓取 |
| **[book000/twitter-rss](https://github.com/book000/twitter-rss)** | TypeScript 高级搜索 → RSS 2.0 XML，内置 CycleTLS 指纹伪装 | 中 | 不支持（只读） | 低（~150MB） | 仅适合搜索型只读 RSS |

> 补充：单条公开推文解析（如 Agent 读取用户发来的 `x.com/<user>/status/<id>` 链接）可免登录直调 `api.fxtwitter.com/status/<id>`（回退 `api.vxtwitter.com`，见 [xthread-agent](https://github.com/Bilal140202/xthread-agent)），不消耗登录账号配额。

---

## 3. 全站订阅源三层统一管理架构

保持 `messageFeed` 核心为纯粹的 **标准 RSS/Atom 消费与 AI 处理引擎**，外围按反爬强度分级输出标准 RSS：

1. **L1（原生 Feed 直抓）**：自带 RSS/Atom/JSON Feed 的博客、新闻站、GitHub Releases、YouTube 频道，直接走 `feed_fetcher`。
2. **L2（集群级独立共享 RSSHub，按需部署）**：为 B站、知乎、Telegram 公开频道、掘金等中低反爬平台提供统一 RSS 生成，独立 Deployment 定期滚动升级镜像，不再与 `x-browser` 耦合；新增此类站点零代码改动。
3. **L3（强反爬 / 强登录态 / 写操作特化 Bridge）**：
   - 微信公众号：现有 `we-mp-rss`（输出标准 RSS）
   - X（Twitter）：`x-browser` + 改造后的 `x-bridge.mjs`（CDP 直采输出标准 RSS 2.0 XML，并提供受控写接口），**通过 Helm `nodeSelector` 钉在 WSL 家宽节点**，彻底避开 GCP HK 机房 IP 风控。

---

## 4. 本次改造技术设计

### 4.1 改造 `x-bridge.mjs`（解耦 RSSHub，CDP 直出标准 RSS 2.0 + 写接口）

- **移除 RSSHub 进程管理**：`x-feed` 容器不再依赖 `diygod/rsshub` 镜像（改为轻量 `node:22-alpine` 镜像即可），彻底消除旧版 RSSHub 失效问题。
- **读接口（保持与现有 `community_x.go` 完全兼容的路由与状态码）**：
  - `GET /healthz`：健康检查
  - `GET /status`：检查浏览器中 X 登录态（存在有效 `auth_token` 与 `ct0`）
  - `GET /twitter/home_latest`：通过 CDP 导航/刷新 `https://x.com/home`（切至 Following / 最新），拦截 `HomeLatestTimeline` GraphQL 响应，解析推文（作者、时间、正文、引用、图片/视频链接）并渲染为**标准 RSS 2.0 XML**（带内存 TTL 缓存与单飞锁，避免并发重复打开页面）。
  - `GET /twitter/list/<list_id>`：拦截 `ListLatestTweetsTimeline` 输出标准 RSS 2.0 XML。
  - `GET /twitter/user/<handle>`：拦截 `UserTweets` 输出标准 RSS 2.0 XML。
- **写接口（供 `messageFeed` Agent 受控调用）**：
  - `POST /x/follow`（body: `{"handle": "elonmusk"}`）：在已登录 X 页面上下文中使用当前会话 `ct0` 与标准浏览器 fetch 解析 `user_id` 并调用 `friendships/create.json`，返回 `{"ok": true, "handle": "...", "user_id": "...", "following": true}`。
  - `POST /x/unfollow`（body: `{"handle": "elonmusk"}`）：同上，调用 `friendships/destroy.json`。
  - 串行化互斥锁（同一时间只执行一个浏览器操作）+ 最小操作间隔冷却（默认 ≥ 10 秒）。

### 4.2 Go 后端 `XConnector` 与 Agent 受控工具

- **`internal/service/community_x.go`**：
  - 扩展 `XConnector` 支持 `FollowXUser(ctx, userID, handle)`、`UnfollowXUser(ctx, userID, handle)` 及 `xSubscription` 兼容 List 订阅（`list:<id>`）。
- **Agent 工具层（`internal/service/agent_runtime_adapters.go` / 能力注册）**：
  - 注册两个受控写工具：`x.follow_user` 与 `x.unfollow_user`。
  - **强制安全护栏**：
    1. **必须人工确认**（`confirmed=true` 门禁，复用 `agent.schedule_message` 同款确认契约）。
    2. **单账号每日配额硬上限**（默认关注 ≤ 10 次/天、取关 ≤ 20 次/天，参考 [twikit ratelimits](https://github.com/d60/twikit/blob/main/ratelimits.md) 防锁号）。
    3. **完整审计日志**：每次关注/取关写入 `agent_audit_logs`（含 handle、操作结果、剩余配额）。

### 4.3 K3s / Helm 适配

- `deploy/helm/messagefeed/templates/community-x.yaml` 与 `values.yaml`：
  - 将 `x-feed` sidecar 镜像从 `diygod/rsshub` 替换为轻量 `node:22-alpine`（可配置 `communitySources.xBridgeImage`）。
  - 增加 `communitySources.xBrowserNodeSelector`（staging / 生产均可将其钉在 WSL 工作节点，利用家宽住宅 IP 出口）。
  - 保持 `communitySources.xBrowserUsers: []` 默认关闭，不影响生产零风险发布；staging 单独开启验证。

---

## 5. 分阶段实施路线图

- **阶段 1（当前提交）**：建立分支 `feat/x-cdp-rss-and-agent-follow`，沉淀本调研文档与设计方案。
- **阶段 2**：重构 `deploy/helm/messagefeed/files/x-bridge.mjs`（CDP 拦截 GraphQL → 标准 RSS 2.0 XML + `/x/follow` `/x/unfollow` + 缓存与互斥锁），补充 Node 单元测试验证 RSS XML 合法性与 GraphQL 解析。
- **阶段 3**：扩展 Go 后端 `XConnector`、`x.follow_user` / `x.unfollow_user` Agent 受控工具（确认门禁 + 日配额 + 审计）、Helm 模板与 WSL `nodeSelector`，完成全量 `go build` / `go vet` / `go test -race`。
- **阶段 4**：推送分支并向 `master` 提交 PR，由 `aron` 在 staging 节点开启 `xBrowserUsers` 做端到端验证。

---

## 6. 回滚策略

1. **配置级秒级回滚**：将 Helm values 中 `communitySources.xBrowserUsers` 设回 `[]` 并 `helm upgrade`，立即停用 X Pod，不影响其他所有订阅源与 Agent 通道。
2. **版本回滚**：执行 `helm rollback <release> <revision>` 或关闭未合并的 PR。
