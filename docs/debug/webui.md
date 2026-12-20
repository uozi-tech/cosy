# Web UI 调试界面

Cosy 框架的调试功能提供了一个现代化的 Web UI 界面，让您可以直观地监控和调试应用程序。

## 在线演示

<div id="debug-demo-wrapper" style="position: relative; border: 1px solid var(--vp-c-divider); border-radius: 8px; overflow: hidden; margin: 16px 0;">
  <iframe id="debug-demo-iframe" src="/debug-demo/" style="width: 100%; height: 680px; border: none;"></iframe>
  <button
    id="debug-demo-fullscreen"
    title="全屏"
    style="position: absolute; top: 8px; right: 8px; z-index: 10; width: 36px; height: 36px; border: none; border-radius: 6px; background: rgba(0,0,0,0.45); color: #fff; cursor: pointer; display: flex; align-items: center; justify-content: center; opacity: 0.7; transition: opacity 0.2s;"
    onmouseenter="this.style.opacity='1'"
    onmouseleave="this.style.opacity='0.7'">
    <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16" fill="currentColor">
      <path id="fs-icon" d="M1.5 1a.5.5 0 0 0-.5.5v4a.5.5 0 0 1-1 0v-4A1.5 1.5 0 0 1 1.5 0h4a.5.5 0 0 1 0 1h-4zM10 .5a.5.5 0 0 1 .5-.5h4A1.5 1.5 0 0 1 16 1.5v4a.5.5 0 0 1-1 0v-4a.5.5 0 0 0-.5-.5h-4a.5.5 0 0 1-.5-.5zM.5 10a.5.5 0 0 1 .5.5v4a.5.5 0 0 0 .5.5h4a.5.5 0 0 1 0 1h-4A1.5 1.5 0 0 1 0 14.5v-4a.5.5 0 0 1 .5-.5zm15 0a.5.5 0 0 1 .5.5v4a1.5 1.5 0 0 1-1.5 1.5h-4a.5.5 0 0 1 0-1h4a.5.5 0 0 0 .5-.5v-4a.5.5 0 0 1 .5-.5z"/>
    </svg>
  </button>
</div>

<script setup>
import { onMounted, onUnmounted } from 'vue'

const ICON_EXPAND = 'M1.5 1a.5.5 0 0 0-.5.5v4a.5.5 0 0 1-1 0v-4A1.5 1.5 0 0 1 1.5 0h4a.5.5 0 0 1 0 1h-4zM10 .5a.5.5 0 0 1 .5-.5h4A1.5 1.5 0 0 1 16 1.5v4a.5.5 0 0 1-1 0v-4a.5.5 0 0 0-.5-.5h-4a.5.5 0 0 1-.5-.5zM.5 10a.5.5 0 0 1 .5.5v4a.5.5 0 0 0 .5.5h4a.5.5 0 0 1 0 1h-4A1.5 1.5 0 0 1 0 14.5v-4a.5.5 0 0 1 .5-.5zm15 0a.5.5 0 0 1 .5.5v4a1.5 1.5 0 0 1-1.5 1.5h-4a.5.5 0 0 1 0-1h4a.5.5 0 0 0 .5-.5v-4a.5.5 0 0 1 .5-.5z'
const ICON_SHRINK = 'M5.5 0a.5.5 0 0 1 .5.5v4A1.5 1.5 0 0 1 4.5 6h-4a.5.5 0 0 1 0-1h4a.5.5 0 0 0 .5-.5v-4a.5.5 0 0 1 .5-.5zm5 0a.5.5 0 0 1 .5.5v4a.5.5 0 0 0 .5.5h4a.5.5 0 0 1 0 1h-4A1.5 1.5 0 0 1 10 4.5v-4a.5.5 0 0 1 .5-.5zM0 10.5a.5.5 0 0 1 .5-.5h4A1.5 1.5 0 0 1 6 11.5v4a.5.5 0 0 1-1 0v-4a.5.5 0 0 0-.5-.5h-4a.5.5 0 0 1-.5-.5zm10 0a.5.5 0 0 1 .5-.5h4a.5.5 0 0 1 0 1h-4a.5.5 0 0 0-.5.5v4a.5.5 0 0 1-1 0v-4z'

let isFakeFullscreen = false

function canNativeFullscreen() {
  const el = document.documentElement
  return !!(el.requestFullscreen || el.webkitRequestFullscreen)
}

function isNativeFullscreen() {
  return !!(document.fullscreenElement || document.webkitFullscreenElement)
}

function requestNativeFullscreen(el) {
  if (el.requestFullscreen) return el.requestFullscreen()
  if (el.webkitRequestFullscreen) return el.webkitRequestFullscreen()
}

function exitNativeFullscreen() {
  if (document.exitFullscreen) return document.exitFullscreen()
  if (document.webkitExitFullscreen) return document.webkitExitFullscreen()
}

function setFullscreenUI(active) {
  const icon = document.getElementById('fs-icon')
  const iframe = document.getElementById('debug-demo-iframe')
  if (icon) icon.setAttribute('d', active ? ICON_SHRINK : ICON_EXPAND)
  if (iframe) iframe.style.height = active ? '100vh' : '680px'
}

function enterFakeFullscreen() {
  const wrapper = document.getElementById('debug-demo-wrapper')
  if (!wrapper) return
  isFakeFullscreen = true
  Object.assign(wrapper.style, {
    position: 'fixed', top: '0', left: '0', width: '100vw', height: '100vh',
    zIndex: '9999', borderRadius: '0', border: 'none', margin: '0'
  })
  setFullscreenUI(true)
}

function exitFakeFullscreen() {
  const wrapper = document.getElementById('debug-demo-wrapper')
  if (!wrapper) return
  isFakeFullscreen = false
  Object.assign(wrapper.style, {
    position: 'relative', top: '', left: '', width: '', height: '',
    zIndex: '', borderRadius: '8px', border: '1px solid var(--vp-c-divider)', margin: '16px 0'
  })
  setFullscreenUI(false)
}

function toggleFullscreen() {
  if (canNativeFullscreen()) {
    const wrapper = document.getElementById('debug-demo-wrapper')
    if (isNativeFullscreen()) exitNativeFullscreen()
    else if (wrapper) requestNativeFullscreen(wrapper)
  } else {
    if (isFakeFullscreen) exitFakeFullscreen()
    else enterFakeFullscreen()
  }
}

function onFullscreenChange() {
  setFullscreenUI(isNativeFullscreen())
}

function onKeyDown(e) {
  if (e.key === 'Escape' && isFakeFullscreen) exitFakeFullscreen()
}

onMounted(() => {
  document.addEventListener('fullscreenchange', onFullscreenChange)
  document.addEventListener('webkitfullscreenchange', onFullscreenChange)
  document.addEventListener('keydown', onKeyDown)
  const btn = document.getElementById('debug-demo-fullscreen')
  if (btn) btn.addEventListener('click', toggleFullscreen)
})
onUnmounted(() => {
  document.removeEventListener('fullscreenchange', onFullscreenChange)
  document.removeEventListener('webkitfullscreenchange', onFullscreenChange)
  document.removeEventListener('keydown', onKeyDown)
})
</script>

::: tip 提示
以上为交互式演示，使用模拟数据展示。您可以点击导航栏切换不同的监控页面，点击「查看」按钮查看详细信息。
:::

## 界面特性

### 仪表盘
- **概览**：活跃 goroutine 数、总请求数、堆对象数和内存占用
- **最近活动**：最近的 goroutine 和请求
- **连接状态**：导航栏显示 WebSocket 是否已连接。连接后统计数据实时更新，未连接时每 30 秒刷新一次

### Goroutine 监控
- **列表视图**：显示所有 goroutine 的名称、状态、运行时长和开始时间
- **详细视图**：查看特定 goroutine 的完整调用栈和会话日志
- **过滤功能**：按状态（运行中、等待中、已完成、已失败、阻塞中）和类型（活跃、历史记录）过滤
- **搜索功能**：按名称或 ID 搜索特定 goroutine

### 请求监控
- **请求列表**：显示最近 HTTP 请求的方法、路径、状态码、IP 和延迟，可以按方法和状态码过滤
- **请求详情**：查看请求头、请求体、响应头、响应体、会话日志和调用栈
- **批量查看日志**：选中多个请求后一起查看它们的会话日志

### 堆内存
- **分配点列表**：按分配点显示使用中和累计分配的对象数与字节数，可以排序、搜索和过滤
- **调用栈**：查看每个分配点的完整调用栈

### 系统信息
- **环境**：操作系统、系统架构、Go 版本、CPU 核心数、进程 ID 和启动时间
- **运行时统计**：内存占用、活跃 goroutine 数、总请求数和 GC 次数
