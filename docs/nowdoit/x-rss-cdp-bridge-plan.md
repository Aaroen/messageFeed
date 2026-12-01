# X（Twitter）零费用轻量化 RSS 接入调研与分阶段实施方案

> 更新日期：2026-12-01  
> 目标分支：`feat/x-cdp-rss-and-agent-follow`（基于 `master` `c00e2b0`）  
> 核心约束：**零费用自托管 + 轻量化（~80MB 内存，无浏览器/无 RSSHub）+ 标准 RSS 2.0 + Agent 受控关注/取关 + K3s（GCP HK 控制面 / WSL 家宽工作节点）**

---

## 1. 背景与既有方案失败根因

`messageFeed` 此前通过 `deploy/helm/messagefeed/templates/community-x.yaml` 与 `deploy/helm/messagefeed/files/x-bridge.mjs` 接入 X：在 Pod 内运行完整桌面浏览器（最高 1.5Gi 内存），通过 CDP 抽取 `auth_token` 注入锁死 sha256 的旧版 `diygod/rsshub` 容器。

该方案在 2026 年持续失效的三个根因：

1. **X 高频轮换内部签名与 GraphQL Hash**：X 每 2–4 周变更一次前端 webpack chunk（`ClientTransaction` / `KEY_BYTE`）与 GraphQL `doc_id`（[unclecode/twikit 维护说明](https://github.com/unclecode/twikit)），固定版本的 RSSHub 镜像很快就会返回 401/502。
2. **机房 IP 与高频轮询风控**：2026 年 X 对云机房 IP（如 GCP/AWS）的 Cloudflare Turnstile 与限流极为严格（[xthread-agent 实测](https://github.com/Bilal140202/xthread-agent)）。
3. **资源过重且缺乏写能力**：单用户一个 Chromium+VNC 容器占用高达 1.5Gi 内存，且旧架构只读、不支持 Agent 关注/取关。

---

## 2. 2026 年 12 月社区方案调研与排雷

### 2.1 已失效 / 不适配的路线

- **Nitter / XCancel**：2026 年 8 月 24 日收到 X Corp 律师函后下线（HTTP 451），主仓库已于 2026 年 9 月 11 日归档停更（[TwitterAPI.io 实测](https://twitterapi.io/blog/nitter-alternative)、[TwexAPI 汇总](https://docs.twexapi.io/comparison/nitter-alternatives)）。
- **snscrape / twint / 原版 `d60/twikit==2.3.3` / ntscraper**：2026 年 12 月实测均已失效（[TwexAPI 2026-12-01 实测](https://twexapi.io/twitter-scraping-libraries)）；原版 `d60/twikit` 自 2026 年 3 月 `ClientTransaction` 变动后上游未再合入修复（[d60/twikit#408](https://github.com/d60/twikit/issues/408?timeline_page=1)）。
- **X 官方自助 API（Pay-Per-Use）**：除需按量付费（`$0.005/条`）外，2026 年 4 月起官方已对自助开发者移除关注（follow）、点赞和引用接口（[Outstand 2026-09](https://www.outstand.so/blog/x-api-pricing)、[issoh 2026-10](https://www.issoh.co.jp/tech/details/17501/)）。
- **`twscrape` / `Scweet` / `book000/twitter-rss`**：均为纯只读抓取，不支持关注/取关写操作。

### 2.2 最终选定方案：轻量化 `unclecode/twikit` Python RSS Bridge Sidecar

| 维度 | 轻量化 `unclecode/twikit` Sidecar（本次实施） | 备选：CDP 浏览器直采（降级预案） |
| :--- | :--- | :--- |
| **内存开销** | **~80–128MB**（`python:3.12-slim`，无浏览器、无 VNC） | ~1–1.5GB（完整 Chromium） |
| **标准 RSS 2.0 输出** | 支持 `/twitter/home_latest`、`/twitter/list/<id>`、`/twitter/user/<handle>` | 同左 |
| **关注 / 取关 & List 管理** | 原生支持 `follow_user`、`unfollow_user`、`add_list_member`、`remove_list_member`（[twikit 文档](https://twikit.readthedocs.io/en/latest/twikit.html)） | 需在浏览器上下文构造请求 |
| **维护成本** | 依赖 `unclecode/twikit` / `PawiX25/twifork` 每日 CI 维护，偶发需重建镜像 | 免疫 `doc_id` 轮换，但浏览器运维重 |

---

## 3. 全站订阅源三层统一管理架构

保持 `messageFeed` 核心为纯粹的标准 RSS/Atom 消费与 AI 引擎，外围按反爬强度分级输出标准 RSS：

1. **L1（原生 Feed 直抓）**：自带 RSS/Atom/JSON Feed 的站点直接走 `feed_fetcher`。
2. **L2（独立共享 RSSHub，按需部署）**：为 B站、知乎、Telegram 公开频道等中低反爬平台提供统一 RSS 生成，独立 Deployment 定期滚动升级，不再与 X 耦合。
3. **L3（强反爬 / 需登录 / 写操作特化 Bridge）**：
   - 微信公众号：现有 `we-mp-rss`（输出标准 RSS）
   - X（Twitter）：本次新增的 **`deploy/x-rss-bridge`** 轻量 Python 服务（输出标准 RSS 2.0 XML + 受控写接口），通过 Helm `nodeSelector` 钉在 **WSL 家宽节点**，避开 GCP HK 机房 IP 风控。

---

## 4. 技术设计细节

### 4.1 轻量 X RSS Bridge（`deploy/x-rss-bridge/`）

- **端口与兼容契约**：监听 `1201`，完全兼容 `internal/service/community_x.go` 既有错误码（`401` 未授权、`404` 账号不存在、`429` 限流、`502` 上游异常）。
- **凭证加载（零明文入库）**：按优先级支持 `X_COOKIES_FILE`（挂载 K8s Secret 文件）、`X_COOKIES_JSON`（支持 `{"auth_token": "...", "ct0": "..."}` 或 Cookie-Editor 数组格式）、`X_AUTH_TOKEN` + `X_CT0` 环境变量。
- **读接口（标准 RSS 2.0 XML + 内存 TTL 缓存防重复刷 X）**：
  - `GET /healthz`、`GET /status`
  - `GET /twitter/home_latest`（主推：1 条 RSS 聚合全部关注博主，关注/取关实时生效）
  - `GET /twitter/list/<list_id>`（私密/公开 List 聚合 RSS）
  - `GET /twitter/user/<handle>`（单博主 RSS）
- **写接口（互斥锁 + 冷却间隔 ≥ 10s + 日配额护栏）**：
  - `POST /x/follow`、`POST /x/unfollow`
  - `POST /x/list/add`、`POST /x/list/remove`

### 4.2 Go 后端与 Agent 受控工具（阶段 3）

- 扩展 `internal/service/community_x.go`：支持 `list:<id>` 订阅，并新增 `FollowUser`、`UnfollowUser`、`AddListMember`、`RemoveListMember` 方法。
- 注册 Agent 受控工具 `x.follow_user` / `x.unfollow_user`：强制人工确认（`confirmed=true`）+ 单账号日配额上限（关注 ≤ 10/天、取关 ≤ 20/天，参考 [twikit ratelimits](https://github.com/d60/twikit/blob/main/ratelimits.md)）+ 审计日志。
- Helm Chart：新增轻量 `x-rss-bridge` 部署选项（默认关闭，staging 通过 values 开启并配 `nodeSelector` 钉在 WSL 节点）。

---

## 5. 分阶段实施路线图

- **阶段 1（已完成）**：建立分支 `feat/x-cdp-rss-and-agent-follow` 与调研文档。
- **阶段 2（进行中）**：实现轻量 `deploy/x-rss-bridge/`（`server.py`、`test_server.py`、`requirements.txt`、`Dockerfile`）并跑通全部 Python 单元测试。
- **阶段 3**：扩展 Go 侧 `XConnector`、Agent 受控关注/取关工具（确认门禁 + 日配额 + 审计）、Helm 模板与 WSL `nodeSelector`，跑通全量 `go build` / `go vet` / `go test -race`。
- **阶段 4**：推送分支并向 `master` 发起 PR，由 `aron` 在 staging 开启验收。

---

## 6. 回滚策略

1. **配置级秒级回滚**：将 Helm values 中 `communitySources.xBrowserUsers` 设回 `[]` 并 `helm upgrade`，立即停用 X Bridge Pod，不影响其他所有订阅源与 Agent 通道。
2. **版本回滚**：执行 `helm rollback <release> <revision>` 或关闭未合并的 PR。
