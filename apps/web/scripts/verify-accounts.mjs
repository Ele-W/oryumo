import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'

// 管理员和用户使用独立浏览器上下文，验证完整页面操作和跨电脑退出效果。
export async function verifyAccounts(browser, origin, adminPassword) {
  const adminContext = await browser.newContext()
  const userContext = await browser.newContext()
  const admin = await adminContext.newPage()
  const user = await userContext.newPage()
  const initial = randomBytes(4).toString('hex')
  const personal = randomBytes(16).toString('hex')
  const temporary = '长密码验证'.repeat(6) + randomBytes(8).toString('hex')
  // 所有登录均通过实际页面表单完成，随机凭据不写日志。
  async function login(page, name, password) {
    await page.goto(origin)
    await page.getByLabel('用户名', {exact:true}).fill(name)
    await page.getByLabel('密码', {exact:true}).fill(password)
    await page.getByRole('button', {name:'登录',exact:true}).click()
  }
  try {
    await login(admin, 'operator', adminPassword)
    await admin.getByRole('button', {name:'用户管理'}).click()
    await admin.getByRole('button', {name:'新建用户'}).click()
    const dialog = admin.getByRole('dialog')
    await dialog.getByLabel('用户名').fill('client-test')
    await dialog.getByLabel('密码', {exact:true}).fill(initial)
    await dialog.getByRole('button', {name:'创建账号'}).click()
    const row = admin.getByRole('listitem').filter({hasText:'client-test'})
    await row.waitFor()
    await login(user, 'client-test', initial)
    await user.getByRole('heading', {name:'隧道',exact:true}).waitFor()
    // 新用户直接进入工作台，改密由本人在账户安全中主动进行。
    await user.getByRole('button', {name:'账户安全'}).click()
    await user.getByText('修改我的密码', {exact:true}).click()
    await user.getByLabel('当前密码', {exact:true}).fill(initial)
    await user.getByLabel('新密码', {exact:true}).fill(personal)
    await user.getByLabel('确认新密码').fill(personal)
    await user.getByRole('button', {name:'保存新密码'}).click()
    await user.getByText('密码已更新，请用新密码登录。').waitFor()
    await login(user, 'client-test', personal)
    await user.getByRole('heading', {name:'隧道',exact:true}).waitFor()
    assert.equal(await user.getByRole('button', {name:'用户管理'}).count(),0)
    await row.getByRole('button',{name:'停用',exact:true}).click()
    await dialog.getByRole('button',{name:'确认停用'}).click()
    await user.reload()
    await user.getByRole('button',{name:'登录',exact:true}).waitFor()
    await row.getByRole('button',{name:'恢复',exact:true}).click()
    await dialog.getByRole('button',{name:'确认恢复'}).click()
    await row.getByRole('button',{name:'停用',exact:true}).waitFor()
    await login(user, 'client-test', personal)
    await user.getByRole('heading',{name:'隧道',exact:true}).waitFor()
    await row.getByRole('button',{name:'重置密码'}).click()
    await dialog.getByLabel('新密码', {exact:true}).fill(temporary)
    await dialog.getByRole('button',{name:'确认重置'}).click()
    await admin.getByText('密码已重置，原有登录已退出。').waitFor()
    await login(user, 'client-test', temporary)
    await user.getByRole('heading',{name:'隧道',exact:true}).waitFor()
  } finally {
    await adminContext.close()
    await userContext.close()
  }
}
