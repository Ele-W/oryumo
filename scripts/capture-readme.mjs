// 为使用教程生成真实 Web 截图；所有账户、设备、端口和凭据均属于独立的本机演示环境。
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { existsSync } from 'node:fs'
import { mkdir, writeFile } from 'node:fs/promises'
import { createServer as createHTTPServer, request as httpRequest } from 'node:http'
import { createRequire } from 'node:module'
import { createServer } from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

// 复用 Web 工程已经锁定的浏览器依赖，无需为文档维护另一套依赖版本。
const root = fileURLToPath(new URL('../', import.meta.url))
const require = createRequire(path.join(root, 'apps/web/package.json'))
const { chromium } = require('playwright')
const suffix = process.platform === 'win32' ? '.exe' : ''
const binary = process.env.ORYUMO_V2_BINARY ?? path.join(root, 'v2/bin/oryumo-v2' + suffix)
const agent = process.env.ORYUMO_AGENT_BINARY ?? path.join(root, 'v2/bin/oryumo-agent' + suffix)
const output = path.join(root, '.verification/readme', Date.now().toString())
const screenshots = path.join(root, 'docs/screenshots')
await mkdir(output, { recursive: true })
await mkdir(screenshots, { recursive: true })
assert.ok(existsSync(binary) && existsSync(agent), '请先构建服务端和 Agent，或设置对应的环境变量')

// 演示密码只通过环境传入建用户进程和浏览器表单，不写入截图、源码或报告。
const password = randomBytes(24).toString('hex')
const db = path.join(output, 'demo.db')
const created = spawnSync(binary, ['-db', db, '-create-user', 'demo'], {
  env: { ...process.env, ORYUMO_INITIAL_PASSWORD: password },
  windowsHide: true, encoding: 'utf8',
})
assert.equal(created.status, 0, '创建独立演示账户失败：' + created.stderr)

// 让系统分配回环端口，避免覆盖现有项目、固定端口或公网服务。
async function freePort() {
  const probe = createServer()
  await new Promise(resolve => probe.listen(0, '127.0.0.1', resolve))
  const port = probe.address().port
  await new Promise(resolve => probe.close(resolve))
  return port
}
const [webPort, agentPort, tcpPort, httpPort] = await Promise.all(Array.from({ length: 4 }, freePort))
const origin = `http://127.0.0.1:${webPort}`
const target = createHTTPServer((_request, response) => {
  response.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' })
  response.end('Oryumo 教程：真实转发成功')
})
await new Promise(resolve => target.listen(0, '127.0.0.1', resolve))
const targetAddress = `127.0.0.1:${target.address().port}`
const children = []
let browser
let serverError = ''
const pageErrors = []

// 只停止本脚本直接创建的子进程；演示数据保留在忽略目录，方便排查和复现。
function start(program, args, env = process.env) {
  const child = spawn(program, args, { cwd: root, env, windowsHide: true, stdio: ['ignore', 'ignore', 'pipe'] })
  children.push(child)
  child.stderr.on('data', data => { serverError += data.toString() })
  return child
}

try {
  start(binary, ['-db', db, '-listen', `127.0.0.1:${webPort}`, '-origin', origin,
    '-web-dir', path.join(root, 'apps/web/dist'), '-agent-listen', `127.0.0.1:${agentPort}`,
    '-public-host', '127.0.0.1', '-public-ip', '127.0.0.1', '-port-min', String(tcpPort),
    '-port-max', String(tcpPort), '-domain-suffix', 'example.com',
    '-http-listen', `127.0.0.1:${httpPort}`, '-http-public-port', String(httpPort)])
  for (let attempt = 0; attempt < 80; attempt++) {
    try { if ((await fetch(origin)).ok) break } catch {}
    assert.ok(attempt < 79, '演示服务启动失败：' + serverError)
    await new Promise(resolve => setTimeout(resolve, 150))
  }

  // 可通过环境指定浏览器；Windows 默认使用已安装的 Chrome，其他平台使用 Playwright 浏览器。
  const executablePath = process.env.ORYUMO_WEB_BROWSER ?? (process.platform === 'win32'
    ? 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe' : undefined)
  browser = await chromium.launch({ headless: true, executablePath })
  const context = await browser.newContext({ viewport: { width: 1440, height: 960 }, deviceScaleFactor: 1, colorScheme: 'light' })
  await context.route('**/*', route => route.request().url().startsWith(origin + '/') ? route.continue() : route.abort())
  const page = await context.newPage()
  page.setDefaultTimeout(15000)
  page.on('pageerror', error => pageErrors.push(error.message))
  const capture = async name => {
    await page.evaluate(() => document.fonts.ready)
    await page.screenshot({ path: path.join(screenshots, name + '.png'), animations: 'disabled' })
  }
  await page.goto(origin)
  await page.getByRole('heading', { name: '连接你的个人空间' }).waitFor()
  await capture('web-login')
  await page.getByLabel('用户名', { exact: true }).fill('demo')
  await page.getByLabel('密码', { exact: true }).fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await page.getByRole('button', { name: '先接入设备', exact: true }).click()
  await page.getByLabel('设备名称', { exact: true }).fill('教程演示电脑')
  await capture('web-device')
  await page.getByRole('button', { name: '创建并生成登记码' }).click()
  const code = await page.getByRole('textbox', { name: '一次性登记码', exact: true }).inputValue()
  assert.equal(code.length, 64)
  await page.getByRole('button', { name: '关闭设备登记' }).click()

  // 使用真实 Agent 兑换登记码，凭据只保存在忽略目录，不截取登记码或密钥页面。
  start(agent, ['-server', origin, '-bridge', `127.0.0.1:${agentPort}`,
    '-credentials', path.join(output, 'agent.json'), '-insecure-loopback'],
  { ...process.env, ORYUMO_ENROLLMENT_CODE: code })
  await page.getByRole('button', { name: '新建隧道', exact: true }).first().click()
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByLabel('隧道名称', { exact: true }).fill('本地开发网站')
  await page.getByLabel('本地目标').fill(targetAddress)
  await capture('web-tunnel-setup')
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByRole('button', { name: '保存配置', exact: true }).click()
  await page.getByText('运行中', { exact: true }).last().waitFor()
  assert.equal(await (await fetch(`http://127.0.0.1:${tcpPort}/`)).text(), 'Oryumo 教程：真实转发成功')

  // 第二条隧道走真实 HTTP Host 路由；截图中的“运行中”必须来自实际应用回执。
  await page.getByRole('button', { name: '新建隧道', exact: true }).first().click()
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByLabel('隧道名称', { exact: true }).fill('HTTP 网站入口')
  await page.getByLabel('本地目标').fill(targetAddress)
  await page.getByLabel('实际协议').selectOption('http')
  await page.getByLabel('平台子域名').fill('demo')
  await page.getByRole('button', { name: '下一步', exact: true }).click()
  await page.getByRole('button', { name: '保存配置', exact: true }).click()
  const httpRow = page.getByRole('row').filter({ has: page.getByRole('button', { name: 'HTTP 网站入口', exact: true }) })
  await httpRow.getByText('运行中', { exact: true }).waitFor()
  const tunnel = await page.evaluate(async () => (await (await fetch('/api/v2/tunnels')).json()).items.find(item => item.protocol === 'http'))
  const httpBody = await new Promise((resolve, reject) => {
    const outgoing = httpRequest({ hostname: '127.0.0.1', port: httpPort, headers: { Host: tunnel.public_endpoint } }, incoming => {
      const chunks = []
      incoming.on('data', chunk => chunks.push(chunk))
      incoming.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')))
      incoming.on('error', reject)
    })
    outgoing.setTimeout(5000, () => outgoing.destroy(new Error('HTTP 穿透请求超时')))
    outgoing.on('error', reject)
    outgoing.end()
  })
  assert.equal(httpBody, 'Oryumo 教程：真实转发成功')
  // 等待操作提示自然消失，保留最终运行状态，避免提示条遮挡教程截图。
  await page.getByRole('status').waitFor({ state: 'hidden' })
  await capture('web-tunnels')
  assert.deepEqual(pageErrors, [], '教程页面出现浏览器错误')
  await writeFile(path.join(output, 'report.json'), JSON.stringify({ checks: ['账户登录', '设备登记', '真实 Agent 在线', 'TCP 转发', 'HTTP Host 转发', '四张 Web 截图'], screenshots }, null, 2))
  console.log('已生成四张真实 Web 截图，TCP 与 HTTP 转发验证通过。')
} finally {
  await browser?.close()
  for (const child of children.reverse()) child.kill()
  await new Promise(resolve => target.close(resolve))
}
