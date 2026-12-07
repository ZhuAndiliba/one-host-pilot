# OH Pilot 插件开发与社区贡献指南

> 本文面向希望为 **OH Pilot（One-Host Pilot）** 贡献新集成插件（例如 PM2、Caddy、飞书告警、第三方 DNS 提供商等）的开发者。
>
> 借助**仓库内自注册（In-tree Self-Registering）插件架构**，新增一个完整插件通常只需添加 **1 个前端目录 + 1 个后端 Go 文件**，无需修改核心路由或框架代码。

如需深入了解插件加载生命周期、数据库结构与 `bt-panel` / `web-ssh` 试点源码拆解，请同时参阅 [插件系统架构设计文档](./docs/plugin-architecture.md)。

---

## 1. 架构速览与安全要求

OH Pilot 采用仓库内自注册插件模型，前后端在编译和启动阶段自动完成发现、路由挂载与数据库种子同步：

```text
社区插件 PR（仅新增 2 处，不改动核心框架）
 ├── 前端: src/plugins/<id>/
 │    ├── index.ts                  ──▶ Vite import.meta.glob('./*/index.ts', { eager: true }) 自动发现
 │    ├── <Id>HostTab.vue           ──▶ 自动注入单机详情页签（支持 ?tab= 与 aliases）
 │    └── <Id>HostSettingsCard.vue  ──▶ 自动注入「主机设置」配置区块
 └── 后端: backend/internal/ohpd/
      └── <id>_plugin.go            ──▶ init() 调用 RegisterPlugin(...) 自动注册
           ├── SyncRegisteredPlugins(ctx)     ──▶ 启动时幂等写入 plugin_configs（保留用户开关状态）
           ├── mountRegisteredPlugins(mux)    ──▶ 自动挂载至管理员鉴权 mux（绝不暴露在 :19114 probeMux）
           └── RuntimeProvider() [可选]        ──▶ 自动接入服务总览发现、实例启停与日志拉取
```

> **现有试点文件说明**：仓库中两个首批试点内置插件的后端实现分别位于 [`backend/internal/ohpd/btpanel_handlers.go`](./backend/internal/ohpd/btpanel_handlers.go)（`bt-panel`）与 [`backend/internal/ohpd/terminal_ws.go`](./backend/internal/ohpd/terminal_ws.go)（`web-ssh`），均已通过 `init() -> RegisterPlugin(...)` 接入注册表。**新增社区插件统一推荐采用独立的 `backend/internal/ohpd/<id>_plugin.go`（及 `<id>_plugin_test.go`）命名约定**，便于按插件收敛代码。

### 开发时必须遵守的工程要求

1. **严格的读写与端口隔离**
   - 插件路由由 `backend/internal/ohpd/server.go` 统一通过 `s.mountRegisteredPlugins(mux)` 挂载到受 `adminAuthMiddleware` 保护的管理端口；**绝不会**挂载到 `:19114` 只读探针端口（`probeMux`）。
   - 插件**禁止**破坏非 root 只读探针 `ohp-probe` 的“零入站端口、零远程命令执行”边界；主动运维操作必须走主控 `ohpd` 侧受控通道（官方 API 桥接或 `s.sshExec` 主控 SSH 执行器），并经过二次确认与审计日志记录。
2. **复用通用加密配置存储（`plugin_settings`）**
   - 控制面内置按 `(plugin_id, scope_host_id)` 隔离的加密配置表 `plugin_settings`（支持全局 `global` 与按主机 `hostId` 两种作用域），使用 32 字节 `OHP_SECRET_KEY` 进行 **AES-256-GCM** 加密落库。大多数集成插件**无需新增 SQL 迁移文件**。
3. **停用插件时的降级要求**
   - **隐藏入口并优雅降级**：停用后自动隐藏插件注册的单机页签与设置卡片；旧书签或历史链接直达时展示“该插件已停用”提示页，不白屏、不报 404。
   - **后端返回 `403 plugin_disabled`**：每个插件路由入口首行必须调用 `s.RequirePluginEnabled(w, r, "<id>")` 拦截请求。
   - **不删除已有数据**：停用插件不得清空 `plugin_settings` 或业务表中的既有绑定与历史记录，重新启用后原样恢复。
   - **不停止宿主机服务**：停用面板插件仅隐藏控制面入口，不得向受管节点下发停止进程、容器或第三方面板的命令。

---

## 2. 可用扩展点一览

### 2.1 前端扩展点（`FrontendPluginDefinition`）

类型定义位于 [`src/plugins/types.ts`](./src/plugins/types.ts)，由 [`src/plugins/registry.ts`](./src/plugins/registry.ts) 自动扫描发现：

| 扩展点 / 字段 | 所在类型 | 作用说明 | 消费位置 |
| :--- | :--- | :--- | :--- |
| 基础元信息（`id`, `name`, `shortDesc`, `longDesc`, `category`, `categoryLabel`, `scope`, `builtin`, `defaultEnabled`, `icon`, `iconTileClass`, `tags`, `prerequisites`, `contributes`, `disableImpactNote`, `order`, `author`, `version`） | `FrontendPluginDefinition` | 自动出现在 `/plugins` 的「插件中心」目录卡片、分类筛选、关键词搜索与详情抽屉（`PluginDetailSheet.vue`）。社区插件请显式设置 `builtin: false` 以便归类到「可选集成与扩展」。 | `src/stores/plugins.ts`、`src/views/PluginsView.vue`、`src/components/plugins/PluginDetailSheet.vue` |
| `hostTab` | `PluginHostTabContribution` | 向单机详情页（`/hosts/:hostId`）注册独立页签，支持分组（`overview` / `runtime` / `security` / `extensions`，及别名 `observe` / `workloads` / `edge` / `integrations`）、URL 别名 `aliases`、角标计数 `countFromDetail`、异步加载 `defineAsyncComponent` 与自定义 `getProps`。默认透传 `{ host, detail, focusId }`，并自动绑定 `@focus-object`。 | `src/components/host/hostFormat.ts`、`src/views/HostDetailView.vue`、`src/components/host/HostDetailNav.vue` |
| `hostSettingsSection` | `PluginHostSettingsSection` | 向单机详情「主机设置」页签底部注入按主机配置卡片，自动接收 `{ host: ServerNode }` props，且仅在插件启用时渲染。 | `src/components/host/HostSettingsTab.vue` |
| `runtimeProviders` | `PluginRuntimeProviderDefinition[]` | 向「服务总览」注册自定义运行时类型元数据（`runtimeType`、`label`、`hostTabId`、`targetObjectLabel`、`badgeVariant`、`icon`、`category`、`resolveLabel`、`supportsActions`、`supportsLogs`），自动完成运行时徽章展示、管理插件识别与跳回单机页签。 | `src/components/services/serviceFormat.ts`、`ServiceAppCard.vue`、`ServiceDetailPanel.vue` |
| `hasGlobalSettings` + 通用加密设置 API | `ohpApi`（`src/lib/api.ts`） | 任何插件组件都可直接调用 `ohpApi.getPluginSettings(id, hostId?)`、`ohpApi.savePluginSettings(id, payload, hostId?)`、`ohpApi.deletePluginSettings(id, options?)` 读写加密配置。设置 `hasGlobalSettings: true` 会在插件中心卡片与详情抽屉显示「配置」入口（注：内置 `PluginSettingsSheet.vue` 当前供 `domains` 与 `certificates` 复用共享 DNS 账号池管理；其他插件建议直接在 `hostTab` / `hostSettingsSection` 内调用 `ohpApi`，或按需扩展 `PluginSettingsSheet.vue`）。 | `src/lib/api.ts`、`src/lib/demoMock.ts`、`src/views/PluginsView.vue` |

> **单机页签分组映射（`PluginHostTabGroup` → 侧栏分组）**：  
> `overview` / `observe` → **总览与终端**；`runtime` / `workloads` / `edge` → **运行与服务**；`security` → **网络与安全**；`extensions` / `integrations` → **扩展与管理**。

### 2.2 后端扩展点（`BackendPlugin` & `RuntimeProvider`）

| 扩展点 / 接口 | 所在文件 | 作用说明 | 内核自动接入点 |
| :--- | :--- | :--- | :--- |
| `BackendPlugin` + `RegisterPlugin(p)` | [`backend/internal/ohpd/plugin_registry.go`](./backend/internal/ohpd/plugin_registry.go) | 在 `init()` 中调用 `RegisterPlugin(...)` 注册插件清单、路由与可选运行时提供方。 | `cmd/ohpd/main.go` 启动执行 `SyncRegisteredPlugins(ctx)` 幂等补齐 `plugin_configs`；`server.go` 自动调用 `mountRegisteredPlugins(mux)` 挂载到管理鉴权路由。 |
| 通用加密配置 API 与 Store | [`backend/internal/ohpd/plugin_settings_handlers.go`](./backend/internal/ohpd/plugin_settings_handlers.go)、[`backend/internal/ohpd/store.go`](./backend/internal/ohpd/store.go) | 提供 `GET` / `PUT` / `DELETE /api/v1/plugins/{id}/settings?hostId=`（默认 `global`），自动执行管理员鉴权、插件存在性校验（`404`）、AES-256-GCM 加解密与脱敏审计日志。后端插件内可通过 `s.store.GetPluginSetting` / `UpsertPluginSetting` / `DeletePluginSetting` / `ListPluginSettings` 与 `s.decryptPluginSettingsJSON` 读写。 | `server.go` 已统一注册路由，表结构由 `backend/migrations/018_plugin_settings.sql` 幂等保障。 |
| `RuntimeProvider`（+ 可选 `RuntimeAuditClassifier`） | [`backend/internal/ohpd/runtime_provider.go`](./backend/internal/ohpd/runtime_provider.go) | 若 `BackendPlugin.RuntimeProvider()` 返回非 `nil`，`RegisterPlugin` 会自动调用 `RegisterRuntimeProvider` 将其接入服务发现与实例控制链路。 | `POST /api/v1/hosts/{id}/discover` 自动调用 `DiscoverHostServices` 并按 `MatchPorts` / `MatchTokens` 关联 Nginx/域名；`POST /api/v1/hosts/{id}/actions` 自动完成 `403 plugin_disabled`、断联 `409 Conflict`、`viaConfirmation` 校验与审计后分派至 `ExecuteInstanceAction`；`GET /api/v1/hosts/{id}/instances/{instanceId}/logs?tail=100` 自动分派至 `FetchInstanceLogs`。 |

---

## 3. 快速上手：3 步创建一个社区插件

下面以一个极简的 **`pm2`（PM2 进程管理桥接）** 插件为例，演示如何从零写出一个可直接编译运行的完整插件（含按主机加密配置、单机页签、主机设置卡片、基于 `s.sshExec` 的真实远程执行与可选 `RuntimeProvider`）。

> **命名约定**：
> - `id` 使用小写短横线格式（kebab-case），例如 `pm2`、`one-panel`、`caddy`、`feishu-alert`。
> - 前后端 `id` 必须**完全一致**（例如前后端均为 `"pm2"`）。
> - `src/types/domain.ts` 中的 `PluginId`、`HostTabId`、`DeploymentRuntimeType` 均已开放为 `Builtin... | (string & {})` 联合类型，**无需修改 `src/types/domain.ts`**。

### 第一步：创建前端插件目录 `src/plugins/<id>/`

新建目录 `src/plugins/pm2/`，至少包含 `index.ts` 与对应的 Vue 组件。

#### 1.1 插件清单 `src/plugins/pm2/index.ts`

```ts
import { defineAsyncComponent } from 'vue'
import { Activity, Layers } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'pm2',
  name: 'PM2 进程管理',
  shortDesc: '按主机接入 PM2 进程列表、重启控制与日志查看',
  longDesc:
    '按单台主机配置 PM2 路径与凭据，展示受管 Node.js 进程状态与日志，并自动将 PM2 应用纳入服务总览拓扑。',
  category: 'integration',
  categoryLabel: '桥接',
  scope: 'host', // 'global' | 'host' | 'none'
  author: 'Your GitHub Handle',
  version: '0.1.0',
  builtin: false, // 社区插件请设为 false，将自动归类到「可选集成与扩展」
  toggleable: true,
  defaultEnabled: false, // 第三方集成建议默认关闭，按需开启
  order: 120,
  icon: Layers,
  iconTileClass:
    'bg-emerald-50 text-emerald-600 border-emerald-200/80 dark:bg-emerald-950/60 dark:text-emerald-400 dark:border-emerald-800/60',
  tags: ['PM2', 'Node.js', '进程管理'],
  prerequisites: ['需先在目标主机安装 PM2，并在单机「主机设置」中配置 SSH 与 PM2 路径'],
  contributes: {
    hostTabs: ['PM2'],
    runtimeProviders: ['pm2-app'],
    serviceActions: ['PM2 实例启停与日志'],
    hostActions: ['PM2 进程重载'],
  },
  disableImpactNote: '停用后仅隐藏单机 PM2 页签并阻断接口，已保存配置保留且不影响宿主机 PM2 进程运行。',

  // 扩展点 1：注册单机详情页签（URL 支持 ?tab=pm2 与 ?tab=pm2-apps）
  hostTab: {
    id: 'pm2',
    label: 'PM2 进程',
    shortLabel: 'PM2',
    description: '查看并受控管理本机 PM2 进程与日志',
    group: 'integrations', // 映射到左侧「扩展与管理」分组
    order: 20,
    icon: Activity,
    aliases: ['pm2-apps'],
    component: defineAsyncComponent(() => import('./Pm2HostTab.vue')),
    // 可选：省略 getProps 时内核默认传入 { host, detail, focusId }
    getProps: ({ host, focusId }) => ({
      host,
      focusId,
    }),
  },

  // 扩展点 2（可选）：向单机「主机设置」注入配置状态卡片
  hostSettingsSection: {
    id: 'pm2-host-settings',
    title: 'PM2 接入配置',
    order: 20,
    component: defineAsyncComponent(() => import('./Pm2HostSettingsCard.vue')),
  },

  // 扩展点 3（可选）：若后端实现了 RuntimeProvider，则声明对应运行时元数据
  runtimeProviders: [
    {
      runtimeType: 'pm2-app',
      label: 'PM2 应用',
      shortLabel: 'PM2',
      hostTabId: 'pm2',
      targetObjectLabel: 'PM2 应用',
      badgeVariant: 'outline',
      icon: Layers,
      supportsActions: true,
      supportsLogs: true,
    },
  ],
})
```

#### 1.2 单机页签组件 `src/plugins/pm2/Pm2HostTab.vue`

直接复用 `ohpApi`（通用加密设置 CRUD）、`requestJson`（请求插件自有后端接口，自动携带认证 Cookie 与 Demo 拦截）与 `useOpsStore().requestConfirm`（高危写操作二次确认）：

```vue
<script setup lang="ts">
import { ref, watch } from 'vue'
import { RefreshCw, Save } from 'lucide-vue-next'
import type { ServerNode } from '@/types/domain'
import { ohpApi } from '@/lib/api'
import { ApiError, requestJson } from '@/lib/http'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'

const props = defineProps<{
  host: ServerNode
  focusId?: string | null
}>()

const opsStore = useOpsStore()
const pm2Home = ref('/root/.pm2')
const apiToken = ref('')
const configured = ref(false)
const statusMsg = ref('')
const loading = ref(false)
const saving = ref(false)

async function loadSettingsAndPing() {
  loading.value = true
  statusMsg.value = ''
  try {
    // 1. 读取该主机的 AES-256-GCM 加密配置（scopeHostId = host.id）
    const dto = await ohpApi.getPluginSettings('pm2', props.host.id)
    configured.value = dto.configured
    if (typeof dto.settings.pm2Home === 'string' && dto.settings.pm2Home) {
      pm2Home.value = dto.settings.pm2Home
    }
    // 2. 调用插件自定义后端接口（自动走同一鉴权与超时控制）
    const ping = await requestJson<{ ok: boolean; configured: boolean }>(
      `/api/v1/plugins/pm2/hosts/${encodeURIComponent(props.host.id)}/status`,
    )
    statusMsg.value = ping.configured ? '已连接到该主机 PM2 配置' : '尚未保存该主机 PM2 配置'
  } catch (err) {
    statusMsg.value = err instanceof ApiError ? err.message : '加载 PM2 状态失败'
  } finally {
    loading.value = false
  }
}

async function saveConfig() {
  saving.value = true
  try {
    await ohpApi.savePluginSettings(
      'pm2',
      {
        settings: {
          pm2Home: pm2Home.value.trim(),
        },
        // 高敏密钥写入 secrets，留空不会覆盖既有密文，且 GET 接口仅回显脱敏掩码 secretsMasked
        ...(apiToken.value.trim() ? { secrets: { apiToken: apiToken.value.trim() } } : {}),
      },
      props.host.id,
    )
    apiToken.value = ''
    await loadSettingsAndPing()
  } finally {
    saving.value = false
  }
}

function requestReloadProcess(appName: string) {
  // 所有主动变更操作必须经过统一二次确认弹窗
  opsStore.requestConfirm({
    title: `重载 PM2 应用 ${appName}`,
    description: `将在主机 ${props.host.name} 上触发 PM2 重载操作。`,
    riskLevel: 'medium',
    hostId: props.host.id,
    targetType: 'plugin',
    targetObjectId: appName,
    targetLabel: appName,
    actionCode: 'pm2_reload',
    impactSummary: '该操作会短暂触发进程优雅重启并写入审计流水。',
    execute: async () => {
      await requestJson(
        `/api/v1/plugins/pm2/hosts/${encodeURIComponent(props.host.id)}/reload`,
        {
          method: 'POST',
          body: JSON.stringify({ appName, viaConfirmation: true }),
        },
      )
      await loadSettingsAndPing()
    },
  })
}

watch(
  () => props.host.id,
  () => {
    void loadSettingsAndPing()
  },
  { immediate: true },
)
</script>

<template>
  <InkCard :seed="`pm2-tab-${host.id}`" padding="md">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2">
        <h2 class="font-hand text-[15px] font-semibold text-ink">PM2 进程管理</h2>
        <Badge variant="outline" size="xs">{{ host.name }}</Badge>
        <InkBadge :status="configured ? 'ok' : 'muted'" :label="configured ? '已配置' : '未配置'" size="xs" />
      </div>
      <div class="flex items-center gap-2">
        <Button size="xs" variant="outline" :disabled="loading" @click="loadSettingsAndPing">
          <RefreshCw class="h-3.5 w-3.5" :class="{ 'animate-spin': loading }" />
          <span>刷新</span>
        </Button>
        <Button size="xs" variant="outline" :disabled="!configured" @click="requestReloadProcess('web-api')">
          <span>重载示例进程</span>
        </Button>
      </div>
    </div>

    <div class="mt-3 grid gap-2 sm:grid-cols-2">
      <Input v-model="pm2Home" placeholder="PM2_HOME 路径，例如 /root/.pm2" />
      <Input v-model="apiToken" type="password" placeholder="可选加密凭据（留空不覆盖）" />
    </div>

    <div class="mt-3 flex items-center justify-between gap-2">
      <p class="font-mono-num text-[11px] text-ink-muted">{{ statusMsg || '就绪' }}</p>
      <Button size="xs" :disabled="saving" @click="saveConfig">
        <Save class="h-3.5 w-3.5" />
        <span>保存加密配置</span>
      </Button>
    </div>
  </InkCard>
</template>
```

#### 1.3 主机设置卡片 `src/plugins/pm2/Pm2HostSettingsCard.vue`（可选）

参考内置试点 [`src/plugins/bt-panel/BtHostSettingsCard.vue`](./src/plugins/bt-panel/BtHostSettingsCard.vue)，组件仅需声明 `defineProps<{ host: ServerNode }>()` 即可自动挂载到「主机设置」页签底部。

---

### 第二步：创建后端插件文件 `backend/internal/ohpd/<id>_plugin.go`

新建 `backend/internal/ohpd/pm2_plugin.go`（与既有试点 `btpanel_handlers.go` / `terminal_ws.go` 位于同一 `ohpd` 包内，因此可直接复用 `s.sshExec.resolveTarget`、`s.sshExec.runSSH`、`ShellQuote`、`sudoPrefix` 与 `truncateOutput` 等主控 SSH 辅助方法）。在 `init()` 中调用 `RegisterPlugin(pm2Plugin{})` 后，`ohpd` 启动时会自动同步 `plugin_configs` 并挂载全部路由至管理员鉴权 `mux`：

```go
package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	pm2PluginID    = "pm2"
	defaultPM2Home = "/root/.pm2"
)

var (
	pm2AppNameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	pm2HomeRe    = regexp.MustCompile(`^/[a-zA-Z0-9._/-]{1,200}$`)
)

func init() {
	RegisterPlugin(pm2Plugin{})
}

type pm2Plugin struct{}

func (pm2Plugin) Manifest() PluginManifest {
	return PluginManifest{
		ID:                pm2PluginID,
		Name:              "PM2 进程管理",
		ShortDesc:         "按主机接入 PM2 进程列表、重启控制与日志查看，并可选接入服务总览。",
		Category:          "integration",
		CategoryLabel:     "桥接",
		Scope:             PluginScopeHost, // PluginScopeGlobal | PluginScopeHost | PluginScopeNone
		DefaultEnabled:    false,
		DisableImpactNote: "停用后仅隐藏单机 PM2 页签并阻断接口，已保存配置保留且不影响宿主机 PM2 进程运行。",
		Contributes: protocol.PluginContributions{
			HostTabs:         []string{"PM2"},
			RuntimeProviders: []string{"pm2-app"},
			ServiceActions:   []string{"PM2 实例启停与日志"},
			HostActions:      []string{"PM2 进程重载"},
		},
		SortOrder: 120,
		Author:    "Your GitHub Handle",
		Version:   "0.1.0",
	}
}

func (pm2Plugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	// mux 已位于 adminAuthMiddleware 之后，且绝不暴露在 :19114 probeMux。
	// 每个路由处理器首行必须调用 s.RequirePluginEnabled，保证停用时返回 403 plugin_disabled。
	mux.HandleFunc("GET /api/v1/plugins/pm2/hosts/{id}/status", s.handleGetPM2Status)
	mux.HandleFunc("POST /api/v1/plugins/pm2/hosts/{id}/reload", s.handleReloadPM2App)
}

// 若插件不需要介入「服务总览」的资产发现与实例启停，直接 return nil 即可。
func (pm2Plugin) RuntimeProvider() RuntimeProvider {
	return pm2RuntimeProvider{}
}

func validatePM2Home(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return defaultPM2Home, nil
	}
	if strings.Contains(p, "..") || !pm2HomeRe.MatchString(p) {
		return "", errors.New("invalid pm2Home path")
	}
	return p, nil
}

func (s *Server) loadHostPM2Home(ctx context.Context, hostID string) (string, bool, error) {
	rec, err := s.store.GetPluginSetting(ctx, pm2PluginID, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return defaultPM2Home, false, nil
		}
		return "", false, err
	}
	if rec == nil || strings.TrimSpace(rec.EncryptedConfig) == "" {
		return defaultPM2Home, false, nil
	}
	settings, err := s.decryptPluginSettingsJSON(rec.EncryptedConfig)
	if err != nil {
		return "", false, err
	}
	rawHome, _ := settings["pm2Home"].(string)
	pm2Home, err := validatePM2Home(rawHome)
	if err != nil {
		return "", true, err
	}
	return pm2Home, true, nil
}

func (s *Server) handleGetPM2Status(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, pm2PluginID) {
		return
	}
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	// 读取按主机作用域隔离的 AES-256-GCM 加密配置；绝不将解密后的高敏密钥原文写回响应
	pm2Home, configured, err := s.loadHostPM2Home(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load pm2 settings failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"hostId":     hostID,
		"configured": configured,
		"pm2Home":    pm2Home,
	})
}

func (s *Server) handleReloadPM2App(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, pm2PluginID) {
		return
	}
	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	var req struct {
		AppName         string `json:"appName"`
		Actor           string `json:"actor"`
		ViaConfirmation bool   `json:"viaConfirmation"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	appName := strings.TrimSpace(req.AppName)
	if !pm2AppNameRe.MatchString(appName) {
		writeError(w, http.StatusBadRequest, "invalid appName")
		return
	}
	if !req.ViaConfirmation {
		writeError(w, http.StatusBadRequest, "viaConfirmation=true is required for write actions")
		return
	}

	// 断联写保护：探针处于 disconnected 时拒绝写操作并返回 409 Conflict
	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		writeError(w, http.StatusConflict, "host probe is disconnected; write action blocked")
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	pm2Home, _, err := s.loadHostPM2Home(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.sshExec == nil {
		writeError(w, http.StatusInternalServerError, "ssh executor is not initialized")
		return
	}

	// 通过主控内置 SSHExecutor 解析主机 SSH 配置并执行参数转义后的远端命令
	target, err := s.sshExec.resolveTarget(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	remoteCmd := fmt.Sprintf(
		"PM2_HOME=%s %spm2 reload %s",
		ShellQuote(pm2Home),
		sudoPrefix(target.SSHUser),
		ShellQuote(appName),
	)
	cmdCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	rawOut, runErr := s.sshExec.runSSH(cmdCtx, target, nil, remoteCmd)
	output := truncateOutput(rawOut)

	if runErr != nil {
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "plugin",
			TargetLabel:     fmt.Sprintf("%s/%s", pm2PluginID, appName),
			Action:          "pm2_reload",
			Result:          protocol.AuditResultFailed,
			Detail:          fmt.Sprintf("主机 %s 重载 PM2 应用 %s 失败：%v", hostID, appName, runErr),
			ViaConfirmation: true,
		})
		writeError(w, http.StatusBadGateway, fmt.Sprintf("pm2 reload failed: %v (%s)", runErr, output))
		return
	}

	// 所有写操作均须写入只追加审计日志（只记录键名/对象名，绝不记录密钥原文）
	auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "plugin",
		TargetLabel:     fmt.Sprintf("%s/%s", pm2PluginID, appName),
		Action:          "pm2_reload",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已对主机 %s 的 PM2 应用 %s 执行重载。", hostID, appName),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"output":   output,
		"auditLog": auditEntry,
	})
}

// ============================================================================
// 可选：实现 RuntimeProvider 接入「服务总览」发现、实例启停与日志拉取
// ============================================================================

type pm2RuntimeProvider struct{}

func (pm2RuntimeProvider) PluginID() string       { return pm2PluginID }
func (pm2RuntimeProvider) RuntimeTypes() []string { return []string{"pm2-app"} }

// 可选实现 RuntimeAuditClassifier，自定义实例操作的 audit_logs.targetType（默认为 "service"）
func (pm2RuntimeProvider) AuditTargetType(_ string) string { return "service" }

func (pm2RuntimeProvider) DiscoverHostServices(
	ctx context.Context,
	s *Server,
	host protocol.ServerNode,
	_ protocol.HostDetailBundle,
	now time.Time,
) (RuntimeDiscoveryResult, error) {
	// 仅在插件启用时由 POST /api/v1/hosts/{id}/discover 自动调用
	_, configured, err := s.loadHostPM2Home(ctx, host.ID)
	if err != nil || !configured {
		return RuntimeDiscoveryResult{}, nil
	}

	// 示例：构造 RuntimeDiscoveredService；MatchPorts / MatchTokens 用于自动关联主机 Nginx 与域名入口
	ts := now.UTC().Format(time.RFC3339)
	inst := protocol.DeploymentInstance{
		ID:             fmt.Sprintf("inst-pm2-%s-web", host.ID),
		ServiceID:      fmt.Sprintf("svc-pm2-%s-web", host.ID),
		HostID:         host.ID,
		RuntimeType:    "pm2-app",
		TargetObjectID: "web-api",
		ProcessName:    "web-api",
		Status:         "running",
		Port:           4000,
		UpdatedAt:      ts,
		ManagedBy:      pm2PluginID,
		ProviderMeta:   map[string]string{"pm2Id": "0"},
	}

	return RuntimeDiscoveryResult{
		Items: []RuntimeDiscoveredService{
			{
				Project: protocol.Project{
					ID:          fmt.Sprintf("proj-pm2-%s", host.ID),
					Name:        fmt.Sprintf("PM2 · %s", host.Name),
					Code:        "PM2",
					Owner:       pm2PluginID,
					Environment: "production",
				},
				Service: protocol.BusinessService{
					ID:                  inst.ServiceID,
					ProjectID:           fmt.Sprintf("proj-pm2-%s", host.ID),
					Name:                "PM2 · web-api",
					Summary:             "PM2 纳管进程 web-api",
					Tier:                "standard",
					RuntimeRollupStatus: "healthy",
					EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
					Instances:           []protocol.DeploymentInstance{inst},
					LinkedEndpointIDs:   []string{},
				},
				Instances:   []protocol.DeploymentInstance{inst},
				MatchPorts:  []int{4000},
				MatchTokens: []string{"web-api"},
			},
		},
	}, nil
}

func (pm2RuntimeProvider) ExecuteInstanceAction(
	ctx context.Context,
	s *Server,
	req RuntimeInstanceActionRequest,
) (RuntimeInstanceActionResult, error) {
	// 内核在进入此处前已完成：403 plugin_disabled 校验、断联 409 拦截、viaConfirmation 校验与审计
	// req.Verb 保证为 "start" | "stop" | "restart"
	if !pm2AppNameRe.MatchString(req.TargetName) {
		return RuntimeInstanceActionResult{StatusCode: http.StatusBadRequest}, fmt.Errorf("%w: invalid pm2 app name", ErrInvalidTarget)
	}
	target, err := s.sshExec.resolveTarget(ctx, req.HostID)
	if err != nil {
		return RuntimeInstanceActionResult{StatusCode: http.StatusBadRequest}, err
	}
	pm2Home, _, err := s.loadHostPM2Home(ctx, req.HostID)
	if err != nil {
		return RuntimeInstanceActionResult{StatusCode: http.StatusBadRequest}, err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	remoteCmd := fmt.Sprintf(
		"PM2_HOME=%s %spm2 %s %s",
		ShellQuote(pm2Home),
		sudoPrefix(target.SSHUser),
		req.Verb,
		ShellQuote(req.TargetName),
	)
	rawOut, runErr := s.sshExec.runSSH(cmdCtx, target, nil, remoteCmd)
	out := truncateOutput(rawOut)
	if runErr != nil {
		return RuntimeInstanceActionResult{Output: out, StatusCode: http.StatusBadGateway}, fmt.Errorf("%w: pm2 %s %s: %v", ErrCommandFailed, req.Verb, req.TargetName, runErr)
	}
	return RuntimeInstanceActionResult{Output: out}, nil
}

func (pm2RuntimeProvider) FetchInstanceLogs(
	ctx context.Context,
	s *Server,
	req RuntimeInstanceLogsRequest,
) (RuntimeInstanceLogsResult, error) {
	// 通过 GET /api/v1/hosts/{id}/instances/{instanceId}/logs?tail=100 自动分派进入
	if !pm2AppNameRe.MatchString(req.TargetName) {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadRequest}, fmt.Errorf("%w: invalid pm2 app name", ErrInvalidTarget)
	}
	target, err := s.sshExec.resolveTarget(ctx, req.HostID)
	if err != nil {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadRequest}, err
	}
	pm2Home, _, err := s.loadHostPM2Home(ctx, req.HostID)
	if err != nil {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadRequest}, err
	}
	tail := req.Tail
	if tail <= 0 || tail > 500 {
		tail = 100
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	remoteCmd := fmt.Sprintf(
		"PM2_HOME=%s %spm2 logs %s --nostream --lines %d",
		ShellQuote(pm2Home),
		sudoPrefix(target.SSHUser),
		ShellQuote(req.TargetName),
		tail,
	)
	rawOut, runErr := s.sshExec.runSSH(cmdCtx, target, nil, remoteCmd)
	if runErr != nil {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadGateway}, fmt.Errorf("%w: pm2 logs %s: %v", ErrCommandFailed, req.TargetName, runErr)
	}
	lines := strings.Split(strings.TrimRight(string(rawOut), "\n"), "\n")
	return RuntimeInstanceLogsResult{
		HostID:      req.HostID,
		RuntimeType: req.RuntimeType,
		TargetName:  req.TargetName,
		Lines:       lines,
		Truncated:   false,
		FetchedAt:   s.now().UTC().Format(time.RFC3339),
	}, nil
}
```

### 第三步：通用加密配置 API 速查（免建表）

你的插件无需编写任何 SQL 迁移或加解密代码，即可直接调用内置的 `/api/v1/plugins/{id}/settings` 接口（受管理员鉴权保护，若 `{id}` 未在 `plugin_configs` 中注册则返回 `404`）：

| 方法与路径 | 查询参数 / 请求体 | 响应格式与说明 |
| :--- | :--- | :--- |
| `GET /api/v1/plugins/{id}/settings` | `?hostId=<hostId>`（省略默认 `"global"`） | `200` `PluginSettingsDTO`：`{ pluginId, scopeHostId, configured, settings, config, secretsMasked, updatedBy, updatedAt }`。未配置时返回 `configured: false` 及空对象。 |
| `PUT /api/v1/plugins/{id}/settings` | `?hostId=<hostId>`，Body `UpdatePluginSettingsRequest`：`{ settings?, config?, secrets?, clearSecrets?, actor? }` | 使用 `OHP_SECRET_KEY` 对 `settings` JSON 进行 AES-256-GCM 加密写入 `plugin_settings.encrypted_config`（同时兼容 `config`/`secrets`/`clearSecrets`），写入只记键名的 `plugin_settings_save` 审计日志，返回保存后的 `PluginSettingsDTO`。 |
| `DELETE /api/v1/plugins/{id}/settings` | `?hostId=<hostId>`，可选 Body `{ actor? }` | 删除该作用域下的配置行，写入 `plugin_settings_delete` 审计日志，返回 `200 { deleted: true, pluginId, scopeHostId }`。 |

> **安全提醒**：`settings` 字段在 `GET /api/v1/plugins/{id}/settings` 中会解密返回给已登录管理员用于回显表单；如果你希望某些高敏令牌（如 API Secret）**写入后永不回显明文、仅返回脱敏掩码**，请使用 `UpdatePluginSettingsRequest.secrets`（写）与 `PluginSettingsDTO.secretsMasked`（读）字段，并在后端业务代码里从 `rec.SecretsEnc` 解密使用。

---

## 4. 本地开发与验证

### 4.1 后端测试与校验

在 `backend/` 目录下运行静态检查与带竞态检测的完整测试套件：

```bash
cd backend
go vet ./...
go build ./...
go test -race -count=1 ./...
```

#### 编写插件单元测试（`backend/internal/ohpd/pm2_plugin_test.go` 示例）

新建 `backend/internal/ohpd/<id>_plugin_test.go`，可直接复用同包内 `NewMemStore()`、`doJSONReq(...)` 与 `srv.SetSSHRunner(...)` 完成离线单元测试（参考 [`backend/internal/ohpd/plugin_registry_test.go`](./backend/internal/ohpd/plugin_registry_test.go)）。如果测试中临时注册了合成插件，务必使用 `t.Cleanup(func() { UnregisterPlugin("<test-id>") })` 清理全局注册表。

下面是一个覆盖**插件注册与幂等同步、停用 403 拦截与探针端口隔离、按主机加密配置读写验证**的精简可运行测试示例：

```go
package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"one-host-pilot/backend/internal/protocol"
)

func TestPM2Plugin_RegisterDisableAndEncryptedSettings(t *testing.T) {
	// 1. 验证 init() 自动注册与清单元信息
	p, ok := GetRegisteredPlugin(pm2PluginID)
	if !ok {
		t.Fatal("expected pm2 plugin to be registered via init()")
	}
	if p.Manifest().Scope != PluginScopeHost || p.Manifest().DefaultEnabled {
		t.Fatalf("unexpected manifest: %+v", p.Manifest())
	}

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.AdminKey = "test-admin-key"
	srv := NewServer(cfg, store)
	headers := map[string]string{HeaderAdminKey: cfg.AdminKey}

	// 首次同步按 DefaultEnabled=false 落库
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("SyncRegisteredPlugins failed: %v", err)
	}

	// 2. 停用状态下路由必须返回 403 plugin_disabled，且绝不暴露在 :19114 probeMux
	disRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/pm2/hosts/host-1/status", nil, headers)
	if disRec.Code != http.StatusForbidden || !strings.Contains(disRec.Body.String(), `"plugin_disabled"`) {
		t.Fatalf("expected 403 plugin_disabled, got %d: %s", disRec.Code, disRec.Body.String())
	}
	probeReq := httptest.NewRequest(http.MethodGet, "/api/v1/plugins/pm2/hosts/host-1/status", nil)
	probeRec := httptest.NewRecorder()
	srv.ProbeOnlyHandler().ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on probeMux, got %d", probeRec.Code)
	}

	// 启用插件并确认二次同步不会覆盖用户开关状态
	enabled := true
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/pm2", protocol.PatchPluginRequest{Enabled: &enabled}, headers)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("enable pm2 failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatalf("second SyncRegisteredPlugins failed: %v", err)
	}
	if stillOn, err := store.IsPluginEnabled(context.Background(), pm2PluginID); err != nil || !stillOn {
		t.Fatalf("expected user enabled=true preserved, got enabled=%v err=%v", stillOn, err)
	}

	// 3. 验证按主机 AES-256-GCM 加密存储、明文不落库及读取回显
	const rawSecret = "pm2-secret-token-9988"
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/pm2/settings?hostId=host-1", protocol.UpdatePluginSettingsRequest{
		Settings: map[string]any{"pm2Home": "/opt/pm2"},
		Secrets:  map[string]string{"apiToken": rawSecret},
		Actor:    "admin",
	}, headers)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", putRec.Code, putRec.Body.String())
	}

	stored, err := store.GetPluginSetting(context.Background(), pm2PluginID, "host-1")
	if err != nil {
		t.Fatalf("GetPluginSetting failed: %v", err)
	}
	if !strings.HasPrefix(stored.EncryptedConfig, "v1:") || strings.Contains(stored.EncryptedConfig, "/opt/pm2") {
		t.Fatalf("expected AES-256-GCM ciphertext in EncryptedConfig, got %q", stored.EncryptedConfig)
	}
	if strings.Contains(stored.SecretsEnc["apiToken"], rawSecret) {
		t.Fatal("secret plaintext must not be stored in SecretsEnc")
	}

	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/pm2/settings?hostId=host-1", nil, headers)
	var dto protocol.PluginSettingsDTO
	if err := json.Unmarshal(getRec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("unmarshal settings DTO: %v", err)
	}
	if !dto.Configured || dto.Settings["pm2Home"] != "/opt/pm2" || dto.SecretsMasked["apiToken"] == "" || strings.Contains(getRec.Body.String(), rawSecret) {
		t.Fatalf("unexpected settings roundtrip DTO: %+v", dto)
	}

	// 启用后自定义状态接口返回 200
	okRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/pm2/hosts/host-1/status", nil, headers)
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), `"/opt/pm2"`) {
		t.Fatalf("expected 200 with pm2Home, got %d: %s", okRec.Code, okRec.Body.String())
	}
}
```

### 4.2 前端类型检查、构建与 Demo 模式验证

在仓库根目录执行：

```bash
# 1. TypeScript + Vue 严格类型检查
bun run typecheck

# 2. 生产前端构建
bun run build

# 3. 静态在线演示版构建（校验 Demo 模式无报错）
bun run build:demo

# 4. 本地免后端交互式预览（自动启用 Demo Mock）
bun run dev:demo
```

#### Demo 模式挂钩（`src/lib/demoMock.ts`）

- **自动支持**：`src/lib/demoMock.ts` 已自动从 `ALL_REGISTERED_PLUGINS` 生成演示插件目录，并内置完整的 `GET` / `PUT` / `DELETE /api/v1/plugins/{id}/settings?hostId=` 内存模拟与审计记录；只依赖通用 `plugin_settings` 的插件无需修改 `demoMock.ts` 即可在 `bun run dev:demo` 中体验。
- **自定义接口模拟**：如果你的插件注册了自定义路径（如 `/api/v1/plugins/<id>/*` 或 `/api/v1/hosts/{id}/<id>/*`），且希望在线 Demo 也能完整演示该页签，可在 `src/lib/demoMock.ts` 的路由分发处为对应 `pathname` 补充一段轻量的演示响应（不影响真实后端模式）。

---

## 5. PR 评审检查清单（提交前自检）

提交社区插件 PR 前，请逐项核对：

### 架构与改动范围
- [ ] **最小改动范围**：前端文件收敛在 `src/plugins/<id>/`，后端文件收敛在 `backend/internal/ohpd/<id>_plugin.go`（及对应 `*_test.go`），未随意修改核心框架代码。
- [ ] **前后端 `id` 一致**：`src/plugins/<id>/index.ts` 的 `id` 与 `PluginManifest.ID` 完全一致；社区插件前端显式设置 `builtin: false`，第三方集成推荐 `defaultEnabled: false`。
- [ ] **优先复用 `plugin_settings`**：未新增不必要的数据库表；如确需独立表，迁移 SQL 必须严格幂等（`CREATE TABLE IF NOT EXISTS` / `ADD COLUMN IF NOT EXISTS`）且不破坏既有表结构。
- [ ] **本地校验全部通过**：`cd backend && go vet ./... && go test -race -count=1 ./...` 与根目录 `bun run typecheck && bun run build && bun run build:demo` 均通过。

### 安全与审计
- [ ] **端口严格隔离**：插件路由仅通过 `BackendPlugin.RegisterRoutes(mux, s)` 挂载，绝不触碰 `probeMux`（`:19114`）。
- [ ] **凭据加密与脱敏**：所有凭据经 `OHP_SECRET_KEY`（AES-256-GCM）加密存储；HTTP DTO 仅返回脱敏值或配置状态，审计日志仅记录配置键名/目标对象名，绝不记录密钥原文。
- [ ] **输入与命令安全**：严格校验路径参数与对象名（拒绝 `..`、空白与 Shell 元字符），所有远端命令参数均经 `ShellQuote(...)` 转义，杜绝命令注入。
- [ ] **写操作确认与审计**：主动变更操作在前端接入 `useOpsStore().requestConfirm(...)` 二次确认弹窗，在后端校验 `viaConfirmation`、拦截 `disconnected` 主机（`409 Conflict`），并写入 `s.store.AppendAuditLog(...)`。

### 停用降级与主题兼容
- [ ] **停用返回 `403 plugin_disabled`**：后端所有插件路由首行均执行 `if !s.RequirePluginEnabled(w, r, "<id>") { return }`。
- [ ] **停用不删数据、不停服务**：关闭插件仅隐藏入口与拦截 API，不删除数据库记录，不向被管主机发送停止命令。
- [ ] **双主题与明暗模式兼容**：界面使用 `InkCard`、`InkBadge`、`Badge`、`Button`、`Input`、`Switch` 及语义变量（`text-ink`、`text-ink-muted`、`bg-card`、`font-mono-num`），在 **`geist`（默认日间 / 夜间柔炭灰）** 与 **`looseleaf`（纸墨手绘）** 两种主题的明暗模式下均清晰对齐，并遵循“缺测显示 `缺测` / `—`，不以 `0%` 代替缺测”的展示约定。
