// 浏览器验证使用临时数据库、真实 Agent 与回环转发，不读取真实旧版配置。
import { chromium } from 'playwright'
import { spawn, spawnSync } from 'node:child_process'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
import { createServer } from 'node:net'
import { createServer as createHTTPServer, request as httpRequest } from 'node:http'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import assert from 'node:assert/strict'

const root = fileURLToPath(new URL('../../../', import.meta.url))
const backend = path.join(root, 'v2')
const output = path.join(root, 'apps/web/.verification', Date.now().toString())
await mkdir(output, { recursive: true })
const binary = process.env.ORYUMO_V2_BINARY ?? path.join(backend, 'bin', process.platform === 'win32' ? 'oryumo-v2.exe' : 'oryumo-v2')
if (!existsSync(binary)) throw new Error('请先编译 v2/bin/oryumo-v2，再执行浏览器验证')
const db = path.join(output, 'browser.db')
const password = randomBytes(20).toString('hex')

// 密码仅通过子进程环境传递，不进入命令行参数、截图或日志。
for (const name of ['alice', 'bravo']) {
  const result = spawnSync(binary, ['-db', db, '-create-user', name], { cwd: backend, env: { ...process.env, ORYUMO_INITIAL_PASSWORD: password }, windowsHide: true, encoding: 'utf8' })
  if (result.status !== 0) throw new Error(`创建测试账户失败：${result.stderr}`)
}

// 由系统分配临时端口，避免占用现有项目服务。
const portProbe = createServer()
await new Promise(resolve => portProbe.listen(0, '127.0.0.1', resolve))
const port = portProbe.address().port
await new Promise(resolve => portProbe.close(resolve))
const origin = `http://127.0.0.1:${port}`
// 所有公开入口也使用系统临时端口，避免占用开发机其他服务。
async function freePort() { const probe = createServer(); await new Promise(resolve => probe.listen(0, '127.0.0.1', resolve)); const value = probe.address().port; await new Promise(resolve => probe.close(resolve)); return value }
const agentPort = await freePort()
const httpPort = await freePort()
const tcpPort = await freePort()
const target = createHTTPServer((request, response) => { response.end(`真实设备响应:${request.url}`) })
await new Promise(resolve => target.listen(0, '127.0.0.1', resolve))
const targetAddress = `127.0.0.1:${target.address().port}`
const server = spawn(binary, ['-db', db, '-listen', `127.0.0.1:${port}`, '-origin', origin, '-public-host', '127.0.0.1', '-domain-suffix', 'example.com', '-agent-listen', `127.0.0.1:${agentPort}`, '-http-listen', `127.0.0.1:${httpPort}`, '-http-public-port', String(httpPort), '-port-min', String(tcpPort), '-port-max', String(tcpPort)], { cwd: backend, windowsHide: true, stdio: ['ignore', 'ignore', 'pipe'] })
let serverError = ''
server.stderr.on('data', data => { serverError += data.toString() })
let browser
let page
let agentProcess
const checks = []
const errors = []
const executablePath = process.env.ORYUMO_WEB_BROWSER ?? (process.platform === 'win32' ? 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe' : undefined)

try {
  for (let i = 0; i < 60; i++) {
    try { if ((await fetch(origin)).ok) break } catch {}
    if (i === 59) throw new Error(`测试服务启动失败：${serverError}`)
    await new Promise(resolve => setTimeout(resolve, 200))
  }
  browser = await chromium.launch({ headless: true, executablePath })
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, colorScheme: 'light' })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
  await context.route('**/*', route => route.request().url().startsWith(origin + '/') ? route.continue() : route.abort())
  page = await context.newPage()
  page.setDefaultTimeout(15000)
  page.on('pageerror', error => errors.push(error.message))
  await page.goto(origin)
  // 验证正式标识及其依赖资源已随当前构建发布，避免提交组件却遗漏图片或图标。
  await page.getByRole('img', { name: 'Oryumo · 控制台', exact: true }).waitFor()
  assert.ok(await page.locator('.oryumo-brand__mark').evaluate(element => element.complete && element.naturalWidth > 0))
  const wordmarkLoaded = await page.locator('.oryumo-brand__wordmark').evaluate(async element => {
    const source = getComputedStyle(element).maskImage.match(/^url\(["']?(.*?)["']?\)$/)?.[1]
    if (!source) return false
    const image = new Image()
    image.src = source
    try { await image.decode(); return image.naturalWidth > 0 } catch { return false }
  })
  assert.ok(wordmarkLoaded, 'Oryumo 字标图片必须可读取')
  assert.equal((await fetch(new URL(await page.locator('link[rel="icon"]').getAttribute('href'), origin))).status, 200)
  checks.push('Oryumo 标识、字标和页面图标资源可用')
  await page.getByLabel('用户名', { exact: true }).fill('alice')
  await page.getByLabel('密码', { exact: true }).fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await page.getByRole('heading', { name: '隧道', exact: true }).waitFor()
  await page.getByRole('heading', { name: '创建你的第一条隧道' }).waitFor()
  checks.push('真实登录与空状态')

  await page.getByRole('button', { name: '先接入设备', exact: true }).click()
  await page.getByLabel('设备名称', { exact: true }).fill('浏览器测试电脑')
  await page.getByRole('button', { name: '创建并生成登记码' }).click()
  await page.getByRole('heading', { name: '设备登记码', exact: true }).waitFor()
  const code = await page.getByRole('textbox', { name: '一次性登记码', exact: true }).inputValue()
  assert.equal(code.length, 64)
  // 验证真实下载文件中的端口、密钥和证书字段，下载不应提前兑换登记码。
  const downloading = page.waitForEvent('download')
  await page.getByRole('button', { name: '导出客户端配置', exact: true }).click()
  const download = await downloading
  assert.ok(download.suggestedFilename().endsWith('.oryumo.json'))
  const exported = JSON.parse(await readFile(await download.path(), 'utf8'))
  assert.equal(exported.format, 'oryumo-client-config')
  assert.equal(exported.enrollment_code, code)
  assert.deepEqual(exported.profile, { server: origin, bridge: `127.0.0.1:${agentPort}`, ca: '', insecure_loopback: true })
  assert.ok(exported.expires_at > Date.now() / 1000)
  checks.push('服务端页面实际导出可移植客户端配置，包含正确地址与一次性登记码')
  await page.getByRole('button', { name: '关闭设备登记' }).click()
  checks.push('创建设备并签发一次性登记码')

  // 使用实际 CLI 完成一次性登记并启动后台连接，不用模拟在线或应用回执。
  const agentBinary = path.join(backend, 'bin', process.platform === 'win32' ? 'oryumo-agent.exe' : 'oryumo-agent')
  assert.ok(existsSync(agentBinary), '请先构建 oryumo-agent')
  const credentialFile = path.join(output, 'agent.json')
  agentProcess = spawn(agentBinary, ['-server', origin, '-bridge', `127.0.0.1:${agentPort}`, '-credentials', credentialFile, '-insecure-loopback'], { cwd: backend, env: { ...process.env, ORYUMO_ENROLLMENT_CODE: code }, windowsHide: true, stdio: ['ignore', 'ignore', 'ignore'] })
  await page.getByRole('button', { name: '新建隧道', exact: true }).first().click()
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByLabel('隧道名称', { exact: true }).fill('本地开发站点')
  await page.getByLabel('本地目标').fill(targetAddress)
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByRole('button', { name: '保存配置', exact: true }).click()
  await page.getByRole('button', { name: '本地开发站点', exact: true }).waitFor()
  assert.equal(await page.getByRole('dialog').count(), 0)
  await page.getByText('运行中', { exact: true }).last().waitFor()
  assert.equal(await (await fetch(`http://127.0.0.1:${tcpPort}/tcp`)).text(), '真实设备响应:/tcp')
  const credential = JSON.parse(await readFile(credentialFile, 'utf8'))
  checks.push('真实 Agent 登记、三步向导、TCP 应用回执与访问')

  await page.getByRole('button', { name: '复制本地开发站点的预留入口' }).click()
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), `127.0.0.1:${tcpPort}`)
  await page.getByRole('button', { name: '暂停本地开发站点的配置' }).click()
  await page.getByRole('button', { name: '启用本地开发站点的配置' }).waitFor()
  await assert.rejects(fetch(`http://127.0.0.1:${tcpPort}/paused`))
  await page.getByRole('button', { name: '启用本地开发站点的配置' }).click()
  await page.getByRole('button', { name: '暂停本地开发站点的配置' }).waitFor()
  await page.getByText('运行中', { exact: true }).last().waitFor()
  assert.equal(await (await fetch(`http://127.0.0.1:${tcpPort}/resumed`)).text(), '真实设备响应:/resumed')
  checks.push('地址复制、TCP 实际暂停与恢复访问')

  await page.getByRole('textbox', { name: '搜索隧道' }).fill('没有这个隧道')
  await page.getByRole('heading', { name: '没有匹配的隧道' }).waitFor()
  await page.getByRole('button', { name: '清空条件' }).click()
  await page.getByRole('button', { name: '查看本地开发站点详情' }).click()
  await page.getByRole('heading', { name: '配置历史', exact: true }).waitFor()
  await page.getByRole('dialog').getByLabel('隧道名称', { exact: true }).fill('站点新名称')
  // 模拟另一页面先保存，真实返回 409；当前输入必须保留到用户显式载入最新版本。
  const current = await page.evaluate(async () => (await (await fetch('/api/v2/tunnels')).json()).items[0])
  const csrf = (await context.cookies()).find(cookie => cookie.name === 'oryumo_v2_csrf').value
  const concurrent = await context.request.patch(`${origin}/api/v2/tunnels/${current.id}`, { headers: { 'X-CSRF-Token': csrf }, data: { name: current.name, target: current.target, enabled: current.enabled, version: current.version } })
  assert.equal(concurrent.status(), 200)
  await page.getByRole('button', { name: '保存新版本' }).click()
  await page.getByRole('alert').filter({ hasText: '资源已变更' }).waitFor()
  assert.equal(await page.getByRole('dialog').getByLabel('隧道名称', { exact: true }).inputValue(), '站点新名称')
  await page.getByRole('button', { name: '刷新最新状态' }).click()
  await page.getByRole('button', { name: '载入最新配置' }).click()
  await page.getByRole('dialog').getByLabel('隧道名称', { exact: true }).fill('站点新名称')
  await page.getByRole('button', { name: '保存新版本' }).click()
  await page.getByRole('button', { name: '站点新名称', exact: true }).waitFor()
  checks.push('搜索、详情、历史、版本冲突和草稿保留')

  // HTTP 同样从界面创建，再用实际 Host 请求验证不同于管理面的公开入口。
  await page.getByRole('button', { name: '新建隧道', exact: true }).first().click()
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByLabel('隧道名称', { exact: true }).fill('真实网站')
  await page.getByLabel('本地目标').fill(targetAddress)
  await page.getByLabel('实际协议').selectOption('http')
  await page.getByLabel('平台子域名').fill('web')
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByRole('button', { name: '保存配置', exact: true }).click()
  const httpRow = page.getByRole('row').filter({ has: page.getByRole('button', { name: '真实网站', exact: true }) })
  await httpRow.getByText('运行中', { exact: true }).waitFor()
  const httpTunnel = await page.evaluate(async () => (await (await fetch('/api/v2/tunnels')).json()).items.find(item => item.protocol === 'http'))
  assert.equal(httpTunnel.access_url, `http://${httpTunnel.public_endpoint}:${httpPort}`)
  // 使用原生请求显式设置 Host，避免 fetch 实现对受限 Host 头的改写。
  const visitHTTP = () => new Promise((resolve, reject) => {
    const outgoing = httpRequest({ hostname: '127.0.0.1', port: httpPort, path: '/http', headers: { Host: httpTunnel.public_endpoint } }, incoming => {
      const chunks = []
      incoming.on('data', chunk => chunks.push(chunk))
      incoming.on('end', () => resolve({ status: incoming.statusCode, text: async () => Buffer.concat(chunks).toString('utf8') }))
      incoming.on('error', reject)
    })
    outgoing.setTimeout(5000, () => outgoing.destroy(new Error('HTTP 穿透请求超时')))
    outgoing.on('error', reject)
    outgoing.end()
  })
  assert.equal(await (await visitHTTP()).text(), '真实设备响应:/http')
  await page.getByRole('button', { name: '暂停真实网站的配置' }).click()
  await page.getByRole('button', { name: '启用真实网站的配置' }).waitFor()
  assert.equal((await visitHTTP()).status, 404)
  await page.getByRole('button', { name: '启用真实网站的配置' }).click()
  await httpRow.getByText('运行中', { exact: true }).waitFor()
  assert.equal(await (await visitHTTP()).text(), '真实设备响应:/http')
  checks.push('界面创建 HTTP、完整访问地址、真实 Host 路由、暂停与恢复')

  // 窄屏改为顺序排列的资源行，页面自身不产生横向滚动。
  for (const width of [1440, 1024, 736, 480, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1)
    assert.equal(overflow, false, `${width}px 页面横向溢出`)
    await page.screenshot({ path: path.join(output, `web-${width}.png`), fullPage: true })
  }
  await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'reduce' })
  await page.screenshot({ path: path.join(output, 'web-dark.png'), fullPage: true })
  await page.emulateMedia({ colorScheme: 'light' })
  await page.setViewportSize({ width: 1440, height: 1000 })
  checks.push('五种宽度、深色模式和减少动态效果')

  await page.getByRole('navigation', { name: '主导航' }).getByRole('button', { name: '设备', exact: true }).click()
  await page.getByText('在线', { exact: true }).waitFor()
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await page.getByRole('button', { name: '确认撤销', exact: true }).click()
  await page.getByText('已撤销', { exact: true }).waitFor()
  const revoked = await fetch(`${origin}/api/v2/agent/identity`, { headers: { Authorization: `Bearer ${credential.device_token}` } })
  assert.equal(revoked.status, 401)
  await assert.rejects(fetch(`http://127.0.0.1:${tcpPort}/revoked`))
  assert.equal((await visitHTTP()).status, 404)
  checks.push('撤销设备后凭据失效且 TCP/HTTP 实际断开')

  await page.getByRole('button', { name: '退出登录', exact: true }).click()
  await page.getByLabel('用户名', { exact: true }).fill('bravo')
  await page.getByLabel('密码', { exact: true }).fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await page.getByRole('heading', { name: '创建你的第一条隧道' }).waitFor()
  assert.equal(await page.getByText('站点新名称', { exact: true }).count(), 0)
  assert.equal(await page.getByText('浏览器测试电脑', { exact: true }).count(), 0)
  checks.push('退出并切换账户后不残留旧资源')
  // 共享 Cookie 在其他标签页切换后，旧页必须因账户绑定不匹配而清空，不能继续操作新账户。
  const switched = await context.request.post(`${origin}/api/v2/auth/login`, { data: { username: 'alice', password } })
  assert.equal(switched.status(), 200)
  await page.getByRole('button', { name: '刷新资源', exact: true }).click()
  await page.getByRole('heading', { name: '连接你的个人空间' }).waitFor()
  assert.equal(await page.getByText('站点新名称', { exact: true }).count(), 0)
  checks.push('其他标签页切换 Cookie 后旧页清空账户上下文')
  assert.deepEqual(errors, [])
  await writeFile(path.join(output, 'report.json'), JSON.stringify({ passed: true, checks, pageErrors: errors, screenshots: output }, null, 2))
  console.log(JSON.stringify({ passed: true, checks, report: path.join(output, 'report.json') }, null, 2))
} catch (error) {
  await page?.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
  await writeFile(path.join(output, 'report.json'), JSON.stringify({ passed: false, checks, error: error.message, pageErrors: errors }, null, 2))
  throw error
} finally {
  await browser?.close()
  agentProcess?.kill()
  server.kill()
  target.closeAllConnections()
  await new Promise(resolve => target.close(resolve))
}
