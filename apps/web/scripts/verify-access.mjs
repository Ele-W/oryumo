import assert from 'node:assert/strict'
import path from 'node:path'

// 用真实管理员页面编辑三类白名单，截图和窄屏检查均针对实际组件，不使用模拟数据。
export async function verifyAccess(browser, origin, password, deviceID, output) {
  const context = await browser.newContext()
  const page = await context.newPage()
  try {
    await page.goto(origin)
    await page.getByLabel('用户名', { exact: true }).fill('operator')
    await page.getByLabel('密码', { exact: true }).fill(password)
    await page.getByRole('button', { name: '登录', exact: true }).click()
    await page.getByRole('button', { name: '访问控制', exact: true }).click()
    await page.getByLabel('选择设备').selectOption(deviceID)
    await page.getByText('没有额外授权：仅所属账号和本设备可见、可连接。').waitFor()
    await page.getByLabel('允许访问者').selectOption({ label: 'bravo' })
    // 直接保存当前选择，防止遗漏额外的“加入草稿”操作时静默保存为空。
    await page.getByRole('button', { name: '保存白名单', exact: true }).click()
    await page.getByRole('status').filter({ hasText: '已保存 1 条' }).waitFor()
    const savedRow = page.getByRole('list', {name: '已设定规则列表'}).locator(`[data-device-id="${deviceID}"]`)
    await savedRow.getByText('账号 · bravo', {exact:true}).waitFor()
    // 用被授权账号的独立会话读取真实目录，验证保存成功确实使对方能刷新到该设备。
    const viewerContext = await browser.newContext()
    try {
      const viewer = await viewerContext.newPage()
      await viewer.goto(origin)
      await viewer.getByLabel('用户名', {exact:true}).fill('bravo')
      await viewer.getByLabel('密码', {exact:true}).fill(password)
      await viewer.getByRole('button', {name:'登录',exact:true}).click()
      await viewer.getByRole('button', {name:'退出登录',exact:true}).waitFor()
      const visible = await viewerContext.request.get(`${origin}/api/v2/shared/catalog`)
      assert.equal(visible.status(),200)
      const catalog = await visible.json()
      assert.ok(catalog.devices.some(device => device.id === deviceID && device.shared === true), '被授权账号刷新后没有设备')
    } finally { await viewerContext.close() }
    await page.reload()
    await page.getByRole('button', { name: '访问控制', exact: true }).click()
    await savedRow.getByText('账号 · bravo', {exact:true}).waitFor()
    await savedRow.getByRole('button', {name:'编辑白名单'}).click()
    await page.getByLabel('授权类型').selectOption('device')
    await page.getByLabel('允许访问者').selectOption(deviceID)
    await page.getByRole('button', { name: '加入待保存列表' }).click()
    await page.getByLabel('授权类型').selectOption('ip')
    await page.getByLabel('允许访问者').fill('127.0.0.1')
    await page.getByRole('button', { name: '加入待保存列表' }).click()
    await page.getByRole('button', { name: '保存白名单', exact: true }).click()
    await page.getByRole('status').filter({ hasText: '白名单已生效' }).waitFor()
    const rules = await context.request.get(`${origin}/api/v2/admin/access/devices/${deviceID}`)
    assert.equal(rules.status(), 200)
    assert.deepEqual((await rules.json()).rules.map(r => r.kind).sort(), ['account', 'device', 'ip'])
    await savedRow.getByText('已保存 3 条', {exact:false}).waitFor()
    // 编辑区移除尚未保存时，已设定列表仍保持真实服务端记录；保存后才同步改变。
    const editorRow = page.locator('.access-editor .account-list li').filter({hasText:'bravo'})
    await editorRow.getByRole('button',{name:'移除',exact:true}).click()
    await savedRow.getByText('账号 · bravo', {exact:true}).waitFor()
    await page.getByRole('button', { name: '保存白名单', exact: true }).click()
    await page.getByRole('status').filter({hasText:'已保存 2 条'}).waitFor()
    assert.equal(await savedRow.getByText('账号 · bravo', {exact:true}).count(),0)
    await page.getByLabel('授权类型').selectOption('account')
    await page.getByLabel('允许访问者').selectOption({label:'bravo'})
    await page.getByRole('button', { name: '保存白名单', exact: true }).click()
    await page.getByRole('status').filter({hasText:'已保存 3 条'}).waitFor()
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 850 })
      await page.screenshot({ path: path.join(output, `access-${width}.png`), fullPage: true })
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, `白名单页面在 ${width}px 出现横向溢出`)
      // 无横向溢出还不够：授权名称必须拥有可阅读的宽度，不能被按钮挤成逐字竖排。
      const nameBox = await page.locator('.access-manager .account-list li > div').first().boundingBox()
      assert.ok(nameBox.width > 140, `白名单名称在 ${width}px 被挤压`)
    }
  } finally { await context.close() }
}
