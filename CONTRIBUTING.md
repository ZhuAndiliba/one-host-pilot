# OH Pilot 贡献指南（Issue 与 PR 规范）

感谢关注并为 **OH Pilot（One-Host Pilot）** 贡献力量！为保证代码质量、安全边界与协作效率，提交 Issue 或 Pull Request 前请花 2 分钟阅读以下规范。

> 如计划开发新集成插件（如 1Panel、PM2、Caddy、告警通道等），请同时参阅专项文档 [CONTRIBUTING_PLUGIN.md](./CONTRIBUTING_PLUGIN.md)。

---

## 1. Issue 提交规范

请在 GitHub Issues 中选择对应的表单模板（已关闭无结构空白 Issue）：

| 场景 | 模板 | 标题前缀 | 默认标签 |
| :--- | :--- | :--- | :--- |
| 界面、后端、探针、Web SSH、Claude AI 或部署缺陷 | **Bug 反馈**（`bug_report.yml`） | `[Bug]: 简短现象` | `bug` |
| 新功能、UI 体验优化、文档补充 | **功能建议与优化**（`feature_request.yml`） | `[Feat]: 简短目标` | `enhancement` |
| 新增社区自注册插件 | **社区插件提案**（`plugin_proposal.yml`） | `[Plugin]: 插件名` | `plugin`, `enhancement` |

### Issue 填写要求

1. **先检索再提交**：提交前请搜索已有 Issues 与 [安全模型、备份与排错](https://zhuandiliba.github.io/one-host-pilot/guide/security-and-troubleshooting.html)。
2. **一题一单**：不要在同一个 Issue 中混合多个不相关的缺陷或需求。
3. **最小可复现信息**：Bug 反馈请写明部署方式（GHCR / 源码）、系统架构、浏览器与主题模式、复现步骤以及脱敏日志/截图。
4. **严禁泄露敏感凭据**：粘贴日志或配置前，必须脱敏移除 `OHP_ADMIN_KEY`、`OHP_SECRET_KEY`、`POSTGRES_PASSWORD`、`OHP_CLAUDE_RUNNER_SECRET`、SSH 私钥、域名商 Token 及私密公网地址。

---

## 2. 分支与提交信息规范

### 分支命名

从 `main` 拉取语义化短分支，一个分支聚焦一件明确事项：

- `feat/<short-topic>`：新功能或新插件（如 `feat/pm2-plugin`）
- `fix/<short-topic>`：缺陷修复（如 `fix/sheet-drawer-overlap`）
- `refactor/<short-topic>`：重构或样式体系升级（如 `refactor/geist-dark-palette`）
- `docs/<short-topic>`：文档、官网指南或规范更新

### Commit 提交信息风格

本仓库采用**中文类型前缀 + 全角冒号**的清晰单行摘要，必要时通过空行补充多条要点：

| 前缀 | 适用场景 | 示例 |
| :--- | :--- | :--- |
| `新增：` | 新功能、新组件、新插件 | `新增：基于 Reka UI 的 Geist Select 组件与主机筛选对齐` |
| `修复：` | 缺陷与回归修复 | `修复：状态抽屉与 Claude 抽屉停靠及覆盖叠加问题` |
| `增强：` | 既有能力扩展与体验增强 | `增强：细化域名入口 DNS 解析状态评估` |
| `优化：` | 性能、交互、视觉或配置打磨 | `优化：深色模式采用 Geist 柔炭灰色阶提升长时巡检护眼度` |
| `重构：` | 架构、样式系统或模块整理 | `重构：全面采用 Vercel Geist 设计系统并统一文档站风格` |
| `文档：` | README、使用指南、架构文档、模板 | `文档：补充 Issue 表单模板、PR 规范与贡献指南` |
| `构建：` | Dockerfile、Compose、CI Workflow、依赖升级 | `构建：同步多架构前端镜像复制 public 静态目录` |

---

## 3. Pull Request 规范

### PR 大小与标题

- **保持聚焦**：单个 PR 尽量聚焦单一问题或功能，避免将无关格式化、大规模重构与业务修复混在一起。
- **PR 标题**：与提交规范一致，使用 `修复：` / `新增：` / `优化：` / `重构：` / `文档：` 等前缀，并在正文完整填写 [PR 模板](./.github/PULL_REQUEST_TEMPLATE.md)。
- **关联 Issue**：正文中使用 `Closes #<编号>` 或 `Ref #<编号>` 建立追踪闭环。

### 架构与安全红线（PR 必审项）

所有进入 `main` 的代码必须严格遵守 OH Pilot 核心边界：

1. **读写与端口隔离**：
   - `ohp-probe` 保持非 root、零监听端口、纯出站只读上报，严禁增加远程命令执行入口；
   - `:19114` 探针端口仅开放上报与探针安装分发，严禁挂载管理、AI 或 MCP 路由；
   - `ohp-claude` 容器不暴露宿主机端口、不持有 SSH 私钥/数据库密钥/管理密钥。
2. **高危变更受控可审计**：所有写操作经管理员鉴权、二次确认闸门并记录到只追加审计表。
3. **三条语义铁律**：
   - 指标缺测渲染 `缺测` / `—`，**严禁渲染为 `0%`**；
   - 重复旧样本显式标记 `stale`，不伪装为最新采样；
   - 探针断联保持 `disconnected` 并冻结快照，拦截写操作（`409`）。
4. **插件停用四条铁律**：隐藏入口与优雅降级、后端返回 `403 plugin_disabled`、绝不删用户配置/数据、绝不停宿主机服务。
5. **前端样式与主题一致**：
   - 优先使用 [theme-geist.css](./src/styles/theme-geist.css) 与 [looseleaf.css](./src/styles/looseleaf.css) 中的 `--ds-*` / `--ll-*` / Tailwind 语义变量，避免新增硬编码杂色；
   - 同时确认 **Geist 日间、Geist 深色（柔炭灰）** 与 **纸墨手绘插件** 正常显示。

---

## 4. 提交前本地校验命令

请按改动范围运行对应校验并确保全部通过：

```bash
# 1. 前端类型检查与生产构建（改动 src/、index.html、package.json 时必跑）
bun run typecheck && bun run build

# 2. Go 控制面与探针静态检查及并发单测（改动 backend/ 时必跑）
cd backend && go vet ./... && go test -race -count=1 ./...

# 3. Claude Runner 单元测试（改动 deploy/claude-runner/ 时必跑）
node --test deploy/claude-runner/*.test.mjs

# 4. 官网文档站与互动 Demo 构建（改动 site/ 或前端 Demo 体验时必跑）
cd site && bun run build && cd .. && bun run build:demo
```

---

## 5. 许可协议说明

本项目采用**非商业个人使用许可**（详见 [LICENSE](./LICENSE)）。向本仓库提交 Pull Request 即表示你确认所贡献的代码为原创或拥有合法授权，并同意按本仓库相同许可条款发布。
