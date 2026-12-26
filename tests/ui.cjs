// Run via smoke.py with playwright-core in NODE_PATH. Only the MyGo transport
// is substituted. All button actions and state reads hit a real local daemon.
const { chromium } = require('playwright-core')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs'),
  path = require('node:path')
const { pathToFileURL } = require('node:url')
const output = process.env.SCREENSHOTS || '.'
const binary = process.argv[2],
  code = fs.readFileSync(0, 'utf8')
const cli = (args, input) => JSON.parse(execFileSync(binary, args, { input, encoding: 'utf8' }))
async function test() {
  const pipe = process.env.XNET_TEST_PIPE
    ? spawn(process.env.XNET_TEST_PIPE, ['-test.run=^TestDesktopPipe$'], {
        env: { ...process.env, XNET_UI_PIPE: '1' },
        stdio: ['pipe', 'pipe', 'inherit'],
      })
    : null
  const waiting = []
  if (pipe)
    require('node:readline')
      .createInterface({ input: pipe.stdout })
      .on('line', (line) => {
        if (waiting.length) waiting.shift()(JSON.parse(line))
      })
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, args: ['--no-sandbox'] })
  try {
    const p = await browser.newPage({ viewport: { width: 1120, height: 740 } })
    p.setDefaultTimeout(9000)
    p.on('pageerror', (e) => console.error(e))
    await p.exposeFunction('invoke', (name, ...params) => {
      const args = params[0]
      if (pipe && /^Panel\.(Hub|Preferences|ServiceStatus|SetPreferences)/.test(name))
        return new Promise((resolve, reject) => {
          waiting.push((r) => (r.error ? reject(Error(r.error)) : resolve(r.result)))
          pipe.stdin.write(JSON.stringify({ Method: name, Args: params }) + '\n')
        })
      if (name === 'Panel.Probe') return cli(['probe', ...params])
      if (name === 'Panel.Mesh') return cli(['mesh', ...args])
      if (name === 'Panel.Status') return cli(['status'])
      if (name === 'Panel.Peers')
        return cli(['ai', '--json', 'peer', 'list']).map((v) => ({ Name: v.name, OS: v.os }))
      if (name !== 'Panel.Apply') throw Error(name)
      if (args[0] === 'join') return cli(['join', args[1], '-'], args[2])
      return cli(args)
    })
    await p.addInitScript(() => (window.mygo = { call: (m, ...args) => window.invoke(m, ...args) }))
    await p.goto(pathToFileURL(path.resolve(__dirname, '../frontend/index.html')).href)
    const click = (name) => p.getByRole('button', { name, exact: true }).click()
    const shot = async (file) => p.screenshot({ path: path.join(output, file + '.png') })
    if (process.argv[3] === '--mesh') {
      await click('多设备组网')
      await p.getByText('2 / 2 在线').waitFor()
      await p.getByText('192.168.252.17/32', { exact: true }).waitFor()
      await p.getByText('192.168.23.42/32', { exact: true }).waitFor()
      await shot('mesh')
      await click('我的设备卡')
      const card = await p.locator('dialog textarea').inputValue()
      if (!card.startsWith('xnp1.')) throw Error('missing card')
      await click('取消')
      await click('添加设备')
      await p.locator('dialog textarea').fill(code)
      await click('核对设备')
      await p.locator('dialog').getByText('公司电脑').waitFor()
      await p.locator('dialog').getByText('10.89.0.2').waitFor()
      await click('取消')
      await click('添加中继')
      await p.locator('dialog textarea').waitFor()
      await click('取消')
      await p.locator('.meshpeer').first().getByText('共享网段').click()
      await p.locator('dialog input').waitFor()
      await click('取消')
      await p.setViewportSize({ width: 860, height: 590 })
      if (await p.locator('#view').evaluate((el) => el.scrollWidth > el.clientWidth))
        throw Error('mesh overflow')
      await click('AI 调度')
      await p.getByText(/ai pair-mesh 10\.89\.0\.2 /).waitFor()
      await p.getByText(/ai pair-mesh 10\.89\.0\.3 /).waitFor()
      console.log(
        'PASS: mesh status, card preview, peer grant dialog, relay dialog, small window and paired AI examples',
      )
      return
    }
    const live = process.argv[3] === '--live'
    const routed = process.argv[3] === '--office' || process.argv[3] === '--mapped'
    if (routed) {
      await p.getByText('虚拟网络已连接').waitFor()
      await click('共享网段')
      if (process.argv[3] === '--office') {
        await p.getByText(/经网关 192.168.10.1/).waitFor()
        await shot('office')
      } else {
        await click('接入')
        const entry = p.locator('dialog input')
        if ((await entry.inputValue()) !== '10.201.252.0/24') throw Error('wrong suggested alias')
        await shot('suggestion')
        await click('确认接入')
        await p.getByText('已接入', { exact: true }).waitFor()
        await shot('mapped')
        await p.getByRole('button', { name: '验证服务' }).last().click()
        await p.locator('dialog input').first().fill('10.201.252.17')
        await p.locator('dialog input[type=number]').fill('37221')
        await click('验证连接')
        await p.getByText(/10.201.252.17:37221 连接成功/).waitFor()
        await shot('verified')
      }
      return
    }
    if (live) {
      await p.getByText('虚拟网络已连接').waitFor()
      await click('Ping 对端')
      await p.getByText(/已收到 .* 的 ICMP 回应/).waitFor()
      await shot('ping')
      await p.locator('#toast').filter({ hasText: 'ICMP' }).waitFor({ state: 'hidden' })
    } else {
      await click('加入网络')
      await p.locator('input').fill('家里电脑')
      await p.locator('textarea').fill(code)
      await p.locator('dialog button[type=submit]').click()
      await p.getByText('公司电脑', { exact: true }).waitFor()
      await click('共享网段')
      await click('添加网段')
      await p.locator('form input').fill('192.168.1.0/24')
      await click('确认共享')
      await p.getByText('共享中', { exact: true }).waitFor()
      await click('网络概览')
      await p.getByText('WireGuard · Hub 中继').waitFor()
    }
    await shot('overview')
    await click('共享网段')
    await shot('subnets')
    await click('AI 调度')
    await click('读取已配对设备')
    await p.getByText(live ? 'office' : 'office-pc', { exact: true }).waitFor()
    await shot('ai')
    if (pipe) {
      await click('Hub 管理')
      await click('输入管理码')
      await p.locator('input[type=password]').fill(code)
      await click('连接')
      await p.getByText('设备 A', { exact: true }).waitFor()
      await shot('hub')
      await p.getByText('查看邀请码', { exact: true }).first().click()
      if (!(await p.locator('textarea').inputValue()).startsWith('xn1.')) throw Error('missing invitation')
      await click('取消')
      await p.getByText('重置邀请码', { exact: true }).last().click()
      await click('取消')
      if (live && process.env.XNET_ISOLATED_ROTATION === '1') {
        await p.getByText('重置邀请码', { exact: true }).last().click()
        await click('重置并断开')
        await p.getByText('设备 B 的邀请码', { exact: true }).waitFor()
        if (!(await p.locator('textarea').inputValue()).startsWith('xn1.')) throw Error('missing new invite')
        await click('取消')
      }
      await click('退出管理')
      await p.getByText('输入管理码').waitFor()
      await click('设置')
      const remember = p.getByRole('checkbox', { name: '记住网络并自动加入' })
      await remember.check()
      await p.getByText('设置已保存').waitFor()
      await p.waitForFunction(
        () =>
          document.querySelector('.switch input')?.checked &&
          !document.querySelector('.switch input').disabled,
      )
      const grant = p.getByRole('checkbox', { name: '记住网段授权' })
      await grant.check()
      await p.waitForFunction(
        () =>
          document.querySelectorAll('.switch input')[1]?.checked &&
          !document.querySelectorAll('.switch input')[1].disabled,
      )
      await p.getByText('安装服务', { exact: true }).waitFor()
      await shot('preferences')
      await remember.uncheck()
      console.log(
        'PASS: MyGo management methods through isolated stdio, status, invite, cancel rotation, logout and preferences',
      )
    }
    await p.setViewportSize({ width: 860, height: 590 })
    for (const name of ['网络概览', '共享网段', 'AI 调度', 'Hub 管理', '设置']) {
      await click(name)
      if (
        await p.evaluate(
          () =>
            document.querySelector('footer').getBoundingClientRect().bottom > innerHeight ||
            ['body', 'main', '#view', '.card'].some((q) =>
              Array.from(document.querySelectorAll(q)).some((e) => e.scrollWidth > e.clientWidth + 1),
            ),
        )
      )
        throw Error(name + ' overflow')
    }
    console.log(
      live
        ? 'PASS: live desktop frontend via CLI, system ping button, AI list and sizing'
        : 'PASS: GUI via CLI, pairing, share dialog, AI list and sizing',
    )
  } finally {
    pipe?.stdin.end()
    await browser.close()
  }
}
test().catch((e) => {
  console.error(e.message.replace(/[qx]na?1\.[a-z0-9_-]+/gi, '[redacted]'))
  process.exitCode = 1
})
