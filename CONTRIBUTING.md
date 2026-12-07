# OH Pilot 贡献指南

感谢参与 **OH Pilot（One-Host Pilot）** 的开发与完善！提交 Issue 或 Pull Request 前，请先阅读以下基础约定。

> 如果计划开发新的集成插件（如 1Panel、PM2、Caddy、告警通道等），请同时查阅 [插件开发指南](./CONTRIBUTING_PLUGIN.md)。

---

## 1. 提交 Issue

仓库已禁用空白 Issue，请在 GitHub Issues 中选择对应模板：

| 场景 | 模板 | 标题前缀 | 默认标签 |
| :--- | :--- | :--- | :--- |
| 界面、后端、探针、Web SSH、Claude AI 或部署缺陷 | **Bug 反馈**（`bug_report.yml`） | `[Bug]: 简短现象` | `bug` |
| 新功能、交互改进或文档补充 | **功能建议与优化**（`feature_request.yml`） | `[Feat]: 简短目标` | `enhancement` |
| 新增社区自注册插件 | **社区插件提案**（`plugin_proposal.yml`） | `[Plugin]: 插件名` | `plugin`, `enhancement` |

填写建议：

1. **先检索再提交**：提交前先搜索已有 Issues，并对照 [安全模型、备份与排错](https://zhuandiliba.github.io/one-host-pilot/guide/security-and-troubleshooting.html)。
2. **一个 Issue 只描述一件事**：不要把多个不相关的缺陷或需求混在同一个单子里。
3. **提供最小复现信息**：反馈 Bug 时请写明部署方式（GHCR 镜像 / 源码）、OS 与架构、浏览器与主题模式、复现步骤及报错日志。
4. **日志与配置务必脱敏**：贴出前请删除 `OHP_ADMIN_KEY`、`OHP_SECRET_KEY`、`POSTGRES_PASSWORD`、`OHP_CLAUDE_RUNNER_SECRET`、SSH 私钥、域名商凭据及敏感公网地址。

---

## 2. 分支命名与提交信息

### 分支命名

从 `main` 切出短分支，一个分支聚焦一件事：

- `feat/<topic>`：新功能或新插件（如 `feat/pm2-plugin`）
- `fix/<topic>`：缺陷修复（如 `fix/drawer-overlap`）
- `refactor/<topic>`：结构整理或样式调整（如 `refactor/geist-dark-palette`）
- `docs/<topic>`：文档、使用指南或模板更新

### Commit 前缀

本仓库使用**中文类型前缀 + 全角冒号**的单行摘要，复杂改动可在空行后补充要点：

| 前缀 | 适用场景 | 示例 |
| :--- | :--- | :--- |
| `新增：` | 新功能、新组件、新插件 | `新增：基于 Reka UI 的主机筛选下拉组件` |
| `修复：` | 缺陷与回归修复 | `修复：状态抽屉与 Claude 抽屉停靠时偶发遮挡的问题` |
| `优化：` | 交互、性能、视觉或配置打磨 | `优化：深色模式调整为柔炭灰色阶，减轻长时间巡检视觉疲劳` |
| `文档：` | README、使用指南、架构文档、模板 | `文档：更新快速部署环境变量说明与常见排错示例` |

常用前缀还包括 `增强：`（扩展既有能力）、`重构：`（整理代码结构）、`构建：`（Dockerfile、Compose、CI 或依赖更新）。

---

## 3. Pull Request 要求

- **保持改动聚焦**：单个 PR 尽量只处理一个问题或需求，不要把无关格式化、重构与业务修复混在一起。
- **标题与正文**：PR 标题遵循上述前缀规范，正文按 [PR 模板](./.github/PULL_REQUEST_TEMPLATE.md) 如实填写，涉及已有 Issue 时注明 `Closes #<编号>` 或 `Ref #<编号>`。

### 代码评审重点

进入 `main` 的改动需满足以下工程要求：

1. **端口与只读隔离**
   - `ohp-probe` 保持非 root、零监听端口、纯出站只读上报，不增加远程命令执行能力；
   - `:19114` 探针端口仅提供健康检查、探针上报与安装包分发，不挂载管理、AI 或 MCP 路由；
   - `ohp-claude` 容器不暴露宿主机端口，不持有 SSH 私钥、数据库凭据或管理密钥。
2. **写操作受控与留痕**
   - 所有主动变更接口必须经管理员鉴权与前端二次确认，并写入只追加审计日志 `audit_logs`。
3. **监控与探针状态口径**
   - 指标缺测渲染 `缺测` / `—`，不以 `0%` 代替缺测；
   - 连续重复的旧样本显式标记 `stale`，不伪装为最新采样；
   - 探针断联后保持 `disconnected` 并冻结最后快照、保留未解除告警，同时拒绝写操作（返回 `409`）。
4. **插件停用行为**
   - 停用插件后隐藏对应入口并向旧链接展示停用提示，后端返回 `403 plugin_disabled`；
   - 停用时不删除已保存的用户配置或历史数据，也不停止宿主机上的业务服务。
5. **样式与主题兼容**
   - 优先使用 [theme-geist.css](./src/styles/theme-geist.css) 与 [theme-looseleaf.css](./src/styles/theme-looseleaf.css) 中的语义 CSS 变量（`--ds-*` / `--ll-*`），避免硬编码杂色；
   - 涉及 UI 改动时，同时核对默认 **Geist（日间 / 夜间柔炭灰）** 与 **纸墨手绘插件** 的显示效果。

---

## 4. 本地检查命令

提交前请按涉及范围运行对应校验：

```bash
# 1. 前端类型检查与构建（改动 src/、index.html、package.json 时必跑）
bun run typecheck && bun run build

# 2. Go 后端与探针静态检查及竞态测试（改动 backend/ 时必跑）
cd backend && go vet ./... && go test -race -count=1 ./...

# 3. Claude Runner 单测（改动 deploy/claude-runner/ 时必跑）
node --test deploy/claude-runner/*.test.mjs

# 4. 官网文档站与互动 Demo 构建（改动 site/ 或 Demo 体验时必跑）
cd site && bun run build && cd .. && bun run build:demo
```

---

## 5. 许可协议与贡献授权

本项目（**One-Host Pilot / OH Pilot**）基于 **GNU Affero General Public License v3.0（AGPL-3.0）** 开源（完整协议文本见 [LICENSE](./LICENSE)）。

提交 Pull Request 即表示你确认并同意以下条款：

1. **原创与合法授权**：你所提交的代码、文档及其他内容为你本人原创，或你已拥有向本项目合法提交并授权的全部权利；如引入新的第三方依赖，其协议须与 AGPL-3.0 兼容（如 MIT、BSD、Apache-2.0、AGPL-3.0）。
2. **AGPL-3.0 开源发布**：你同意将所贡献内容依据本仓库的 [GNU AGPL-3.0](./LICENSE) 协议公开发布。
3. **项目维护者双授权许可**：为支持项目长期维护与企业商业授权需求，你同时授予本项目版权所有者（`ZhuAndiliba`）一项永久、不可撤销、全球范围、免版税的非独占许可，允许在 **One-Host Pilot (OH Pilot)** 项目中对你的贡献进行使用、修改、分发及以其他开源或商业协议进行再授权。
