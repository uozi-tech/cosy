import { defineConfig } from 'vitepress'
import { loadEnv, type Plugin } from 'vite'
import { vitepressPluginLegend } from 'vitepress-plugin-legend'
import { createHash } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
// https://vitepress.dev/reference/site-config
const mode = process.env.NODE_ENV ?? 'development'
const env = loadEnv(mode, process.cwd(), '')

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const debugAppDir = path.resolve(__dirname, '../../debug/app')

const contentTypes: Record<string, string> = {
  '.html': 'text/html', '.css': 'text/css', '.js': 'application/javascript',
  '.svg': 'image/svg+xml', '.woff': 'font/woff', '.woff2': 'font/woff2',
  '.json': 'application/json', '.png': 'image/png', '.jpg': 'image/jpeg',
}

const debugDemoDir = path.resolve(__dirname, '../public/debug-demo')

function resolveStaticFile(baseDir: string, urlPrefix: string, url: string): string | null {
  if (!url.startsWith(urlPrefix)) return null
  let relPath = decodeURIComponent(url.slice(urlPrefix.length).split('?')[0])
  const filePath = path.join(baseDir, relPath)
  if (!filePath.startsWith(baseDir)) return null
  try {
    const stat = fs.statSync(filePath)
    if (stat.isFile()) return filePath
    if (stat.isDirectory()) {
      const indexPath = path.join(filePath, 'index.html')
      if (fs.existsSync(indexPath)) return indexPath
    }
  } catch {}
  return null
}

function serveDebugApp(): Plugin {
  return {
    name: 'serve-debug-app',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = req.url || ''
        const filePath =
          resolveStaticFile(debugAppDir, '/debug-app/', url) ||
          resolveStaticFile(debugDemoDir, '/debug-demo/', url) ||
          resolveStaticFile(debugDemoDir, '/debug-demo', url)
        if (!filePath) return next()
        const ext = path.extname(filePath)
        res.setHeader('Content-Type', contentTypes[ext] || 'application/octet-stream')
        fs.createReadStream(filePath).pipe(res)
      })
    }
  }
}

// VitePress writes a few inline scripts into every page. The Content-Security-Policy
// allows them by hash, and the hashes change with every build.
function writeInlineScriptHashes(outDir: string) {
  const hashes = new Set<string>()
  for (const file of fs.readdirSync(outDir, { recursive: true, encoding: 'utf8' })) {
    if (!file.endsWith('.html')) continue
    const html = fs.readFileSync(path.join(outDir, file), 'utf8')
    for (const [, script] of html.matchAll(/<script(?![^>]*\ssrc=)[^>]*>([\s\S]*?)<\/script>/g)) {
      hashes.add(`'sha256-${createHash('sha256').update(script).digest('base64')}'`)
    }
  }
  const headersFile = path.join(outDir, '_headers')
  const headers = fs.readFileSync(headersFile, 'utf8')
  fs.writeFileSync(headersFile, headers.replace('{inline-script-hashes};', `${[...hashes].join(' ')};`))
}

export default defineConfig({
  title: "Cosy",
  description: "Documentations of Cosy",
  head: [
    ['link', { rel: 'icon', href: '/assets/logo.svg', type: 'image/svg+xml' }]
  ],
  buildEnd(siteConfig) {
    writeInlineScriptHashes(siteConfig.outDir)
  },
  markdown: {
    config(md) {
      vitepressPluginLegend(md, {
        markmap: false,
        mermaid: { showToolbar: false } // 启用 Mermaid
      })
    }
  },
  themeConfig: {
    logo: '/assets/logo.svg',
    // https://vitepress.dev/reference/default-theme-config
    nav: [
      { text: '首页', link: '/' },
      { text: '文档', link: '/introduce/about' }
    ],

    sidebar: [
      {
        text: '介绍',
        items: [
          { text: '何为 Cosy?', link: '/introduce/about' },
          { text: 'v1.35.0 性能优化', link: '/performance/v1.35.0' },
        ]
      },
      {
        text: '接口级简化',
        items: [
          { text: '模型定义', link: '/api-level/define-model' },
          { text: '单个记录', link: '/api-level/item' },
          { text: '列表', link: '/api-level/list' },
          { text: '创建', link: '/api-level/create' },
          { text: '修改', link: '/api-level/update' },
          { text: '批量修改', link: '/api-level/batch-update' },
          { text: '删除', link: '/api-level/delete' },
          { text: '恢复', link: '/api-level/recover' },
          { text: '批量删除', link: '/api-level/batch-delete' },
          { text: '批量恢复', link: '/api-level/batch-recover' },
          { text: '自定义', link: '/api-level/custom' },
        ]
      },
      {
        text: '项目级简化',
        items: [
          { text: '入门', link: '/project-level/start' },
          { text: '定义路由', link: '/project-level/route' },
          { text: '定义模型', link: '/project-level/define-model' },
          { text: '集成', link: '/project-level/integrate' },
        ]
      },
      {
        text: '调试功能',
        items: [
          { text: '概述', link: '/debug/' },
          { text: 'Web UI 界面', link: '/debug/webui' },
        ]
      },
      {
        text: 'Redis',
        items: [
          { text: '连接', link: '/redis/start' },
          { text: '基本函数参考', link: '/redis/redis' },
          { text: '发布与订阅', link: '/redis/pub-sub' },
          { text: '分布式锁', link: '/redis/distributed-lock' },
          { text: '列表', link: '/redis/list' },
          { text: '哈希', link: '/redis/hash' },
          { text: '有序集合', link: '/redis/sorted_set' },
        ]
      },
      {
        text: 'Logger',
        items: [
          { text: '集成', link: '/logger/start' },
          { text: '接口参考', link: '/logger/api-references' },
          { text: '中间件', link: '/logger/middleware' },
          { text: '会话日志', link: '/logger/session' },
          { text: 'SLS 集成', link: '/logger/sls-integration' },
          { text: '日志直写', link: '/logger/log-intake' },
          { text: 'GORM 集成', link: '/logger/gorm-integration' },
        ]
      },
      {
        text: 'GeoIP',
        items: [
          { text: '地理位置解析', link: '/geoip' },
        ]
      },
      {
        text: '验证器',
        items: [
          { text: '数据库 Unique', link: '/validator/db_unique' },
          { text: '接口参考', link: '/validator/validator' },
        ]
      },
      {
        text: '筛选器',
        items: [
          { text: '接口参考', link: '/filter' },
        ]
      },
      {
        text: '简单队列',
        items: [
          { text: '接口参考', link: '/queue' },
        ]
      },
      {
        text: '数据库迁移',
        items: [
          { text: '接口参考', link: '/db-migration' },
        ]
      },
      {
        text: '错误处理',
        items: [
          { text: '接口参考', link: '/error-handler' },
          { text: '文档和代码生成', link: '/error-handler/docs-code-gen' },
        ]
      },
      {
        text: '主键类型',
        items: [
          { text: 'Sonyflake', link: '/sonyflake' },
          { text: 'CUID2', link: '/cuid2' },
          { text: 'UUID', link: '/uuid' },
        ]
      },
      {
        text: '沙盒测试',
        items: [
          { text: '接口参考', link: '/sandbox' },
        ]
      },
      {
        text: '定时任务',
        items: [
          { text: '接口参考', link: '/cron' },
        ]
      },
      {
        text: '设置',
        items: [
          { text: '集成', link: '/settings/start' },
          { text: '环境变量配置', link: '/settings/environment-variables' },
          { text: '协议配置', link: '/settings/protocol' },
          { text: '注册设置', link: '/settings/register' },
          { text: '热更新', link: '/settings/update' },
          { text: '保护性填充', link: '/settings/protected-fill' },
          { text: 'SLS 配置', link: '/settings/sls' },
          { text: '日志直写配置', link: '/settings/log-intake' },
        ]
      }
    ],

    socialLinks: [
      { icon: 'github', link: 'https://github.com/uozi-tech/cosy' }
    ],

    search: {
      provider: 'local'
    }
  },
  vite: {
    build: {
      target: 'esnext',
    },
    plugins: [serveDebugApp()],
    server: {
      host: '0.0.0.0',
      port: Number.parseInt(env.VITE_PORT) || 5003,
    }
  },
})
