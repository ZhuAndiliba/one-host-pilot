import { defineConfig } from 'vitepress'

export default defineConfig({
  title: 'OH Pilot',
  titleTemplate: ':title · OH Pilot',
  description: '轻量、自托管的 Linux 多机运维面板：实时监控、Web SSH、Docker Compose 编辑回滚、多账号 DNS 与多模型 AI 排障助手。',
  lang: 'zh-CN',
  appearance: 'dark',
  base: '/one-host-pilot/',
  cleanUrls: false,
  lastUpdated: false,

  ignoreDeadLinks: [
    /^\/demo(\/|$)/,
    /\/one-host-pilot\/demo(\/|$)/,
  ],

  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/one-host-pilot/favicon.svg' }],
    ['meta', { name: 'theme-color', content: '#111113' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:title', content: 'OH Pilot · One-Host Pilot' }],
    [
      'meta',
      {
        property: 'og:description',
        content: '轻量、自托管的 Linux 多机运维面板，集多机监控、浏览器 Web SSH、Docker Compose、Nginx 与宝塔 / 1Panel 管理、Cloudflare / 阿里云 / 腾讯云 / DNSPod 解析以及多模型 AI 运维助手于一体。',
      },
    ],
  ],

  themeConfig: {
    logo: { light: '/logo-light.svg', dark: '/logo-dark.svg', alt: 'OH Pilot' },
    siteTitle: 'OH Pilot',

    nav: [
      { text: '首页', link: '/' },
      { text: '快速开始', link: '/guide/quick-start' },
      {
        text: '使用指南',
        link: '/guide/introduction',
        activeMatch: '^/guide/(?!quick-start)',
      },
      {
        text: '在线 Demo',
        link: '/demo/',
        target: '_self',
      },
      {
        text: 'GitHub',
        link: 'https://github.com/ZhuAndiliba/one-host-pilot',
      },
    ],

    sidebar: {
      '/guide/': [
        {
          text: '入门',
          items: [
            { text: '项目概览与架构', link: '/guide/introduction' },
            { text: '快速开始', link: '/guide/quick-start' },
            { text: 'Docker 架构与反向代理', link: '/guide/docker-architecture' },
          ],
        },
        {
          text: '运维与资产',
          items: [
            { text: '接入宿主机与远端节点', link: '/guide/onboarding-hosts' },
            { text: '单机日常运维与插件', link: '/guide/host-operations' },
            { text: '服务拓扑与域名资产', link: '/guide/services-and-domains' },
          ],
        },
        {
          text: 'AI 助手',
          items: [
            { text: 'Claude 与多模型 AI 运维助手', link: '/guide/claude-ai' },
          ],
        },
        {
          text: '安全与维护',
          items: [
            { text: '安全模型、备份与排错', link: '/guide/security-and-troubleshooting' },
          ],
        },
      ],
    },

    socialLinks: [
      { icon: 'github', link: 'https://github.com/ZhuAndiliba/one-host-pilot' },
    ],

    search: {
      provider: 'local',
      options: {
        translations: {
          button: {
            buttonText: '搜索文档',
            buttonAriaLabel: '搜索文档',
          },
          modal: {
            displayDetails: '显示详细列表',
            resetButtonTitle: '重置搜索',
            backButtonTitle: '关闭搜索',
            noResultsText: '未找到相关文档',
            footer: {
              selectText: '选择',
              selectKeyAriaLabel: '回车键',
              navigateText: '切换',
              navigateUpKeyAriaLabel: '上方向键',
              navigateDownKeyAriaLabel: '下方向键',
              closeText: '关闭',
              closeKeyAriaLabel: 'Esc 键',
            },
          },
        },
      },
    },

    outline: {
      level: [2, 3],
      label: '本页目录',
    },

    docFooter: {
      prev: '上一篇',
      next: '下一篇',
    },

    darkModeSwitchLabel: '外观主题',
    lightModeSwitchTitle: '切换至日间模式',
    darkModeSwitchTitle: '切换至夜间模式',
    sidebarMenuLabel: '文档目录',
    returnToTopLabel: '回到顶部',
    externalLinkIcon: true,

    footer: {
      message: 'One-Host Pilot (OH Pilot) · 轻量、自托管的 Linux 多机运维面板',
      copyright: '基于 GNU AGPL-3.0 开源 · Copyright © 2026 ZhuAndiliba/one-host-pilot',
    },
  },
})
