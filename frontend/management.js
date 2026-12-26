// MyGo is the only production UI. No HTTP UI, web storage or credentials in URLs.
let management = null,
  preferences = null,
  managementError = '',
  working = false
let adminGeneration = 0,
  settingsGeneration = 0
const invitationTitle = (slot) => '设备 ' + slot + ' 的邀请码'
const errorMessage = (err) => err?.message || String(err)
function formatBytes(n) {
  let k = 0
  while (n >= 1024 && k < 4) {
    n /= 1024
    k++
  }
  return (k ? n.toFixed(1) : n) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][k]
}
function hubLogin() {
  const input = h('input')
  input.type = 'password'
  input.required = true
  input.maxLength = 1600
  input.autocomplete = 'off'
  input.placeholder = '粘贴以 xna1. 开头的管理码'
  modal(
    '连接 Hub 管理',
    [
      field('Hub 管理码', input),
      hint('管理码只在当前窗口使用。普通设备入网请在「网络概览」粘贴专属邀请码。'),
    ],
    '连接',
    async () => {
      const code = input.value.trim()
      input.value = ''
      adminGeneration++
      management = await call('HubLogin', code)
      managementError = ''
      render()
    },
  )
  input.focus()
}
async function hubLogout() {
  adminGeneration++
  management = null
  managementError = ''
  working = false
  render()
  try {
    await call('HubLogout')
  } catch (e) {
    toast(errorMessage(e))
  }
}
async function hubUpdate(manual = false) {
  if (working || !management || page !== 'hub' || dialog.open) return
  const id = adminGeneration
  working = true
  try {
    const result = await call('HubAction', 'status')
    if (id !== adminGeneration) return
    const changed = managementError || JSON.stringify(result) !== JSON.stringify(management)
    management = result
    managementError = ''
    if (manual) toast('Hub 状态已更新')
    if ((manual || changed) && page === 'hub' && !dialog.open) render()
  } catch (error) {
    if (id === adminGeneration) {
      managementError = errorMessage(error)
      if (page === 'hub') render()
    }
  } finally {
    if (id === adminGeneration) working = false
  }
}
function showInvite(slot, value) {
  const code = h('textarea')
  code.value = value
  code.spellcheck = false
  code.rows = 5
  code.readOnly = true
  code.className = 'mono'
  modal(
    invitationTitle(slot),
    [code, hint('请私下交给这台设备的使用者。复制后请留意系统剪贴板历史。')],
    '复制邀请码',
    async () => {
      try {
        await navigator.clipboard.writeText(code.value)
        toast('已复制设备 ' + slot + ' 的邀请码')
      } catch {
        code.select()
        throw Error('请按 Ctrl+C 复制已选中的邀请码')
      }
    },
  )
  code.select()
}
async function issueInvite(slot, rotate) {
  const action = (rotate ? 'rotate-' : 'invite-') + slot.toLowerCase()
  const id = adminGeneration
  const result = await call('HubAction', action)
  if (id !== adminGeneration) return
  const { Invite, ...status } = result
  management = status
  managementError = ''
  if (dialog.open) dialog.close()
  render()
  showInvite(slot, Invite)
}
function requestInvite(slot) {
  issueInvite(slot, false).catch((e) => toast(errorMessage(e)))
}
function rotateInvite(slot) {
  modal(
    '重置设备 ' + slot + ' 的邀请码？',
    [
      h('p', '', '旧码立即失效。当前使用该码的电脑会断开，需要使用新码重新加入。'),
      hint('虚拟地址保留，另一台设备的入网码不变。'),
    ],
    '重置并断开',
    () => issueInvite(slot, true),
    true,
  )
}
function hubView() {
  if (!management)
    return [
      div(
        'card pad',
        div('row', icon('hub'), h('h2', '', '管理自建 Hub')),
        h('p', '', '使用管理员专属的管理码连接。可以查看设备在线状态、分发邀请码或撤销一台电脑的访问权限。'),
        div('row', btn('输入管理码', hubLogin, 'primary', 'shield')),
      ),
      div('note', icon('info'), '日常使用无需管理码。加入网络请使用设备 A 或 B 的邀请码。'),
    ]
  const m = management
  const slots = m.Slots || []
  const list = slots.map((s) => {
    const active = s.Online
    const title = s.Name || '等待设备加入'
    return div(
      'card sub hubslot',
      div(
        'head',
        div('row', icon('overview'), h('h2', '', '设备 ' + s.Slot)),
        h('span', 'badge' + (active ? ' good' : ''), h('i', 'dot'), active ? '在线' : '离线'),
      ),
      div(
        'pad',
        div('row', h('b', 'grow truncate', title), h('code', 'good', s.Address)),
        div('pairStats', stat('发往对端', formatBytes(s.TxBytes)), stat('来自对端', formatBytes(s.RxBytes))),
        stat(
          '本次上线',
          active && s.Since ? new Date(s.Since * 1000).toLocaleString('zh-CN', { hour12: false }) : '—',
        ),
        div(
          '',
          h('small', '', '共享网段'),
          div('routes', ...(s.Shared?.length ? s.Shared.map((p) => h('code', '', p)) : ['暂无共享'])),
        ),
        div(
          'row',
          btn('查看邀请码', () => requestInvite(s.Slot), 'tiny', 'copy'),
          btn('重置邀请码', () => rotateInvite(s.Slot), 'tiny quiet red'),
        ),
      ),
    )
  })
  return [
    ...(managementError ? [div('warn', icon('info'), '刷新失败，以下是上次状态。' + managementError)] : []),
    div(
      'card',
      div(
        'stats hubStats',
        stat('Hub 地址', m.Host),
        stat('虚拟网段', m.Overlay),
        stat('设备在线', slots.filter((s) => s.Online).length + ' / ' + slots.length),
      ),
    ),
    div('columns', list),
    div(
      'note',
      icon('info'),
      '每 5 秒刷新。流量仅统计本次连接中由 Hub 成功中继的加密数据。离开此窗口时请退出管理。',
    ),
  ]
}
async function loadPreferences() {
  const id = ++settingsGeneration
  try {
    const p = await call('Preferences')
    try {
      p.Service = await call('ServiceStatus')
    } catch (e) {
      p.ServiceError = errorMessage(e)
    }
    if (id === settingsGeneration) {
      const changed = JSON.stringify(preferences?.Service) !== JSON.stringify(p.Service)
      preferences = p
      if (page === 'settings' || (changed && state?.Phase === 'idle')) render()
    }
  } catch (e) {
    if (id === settingsGeneration) {
      preferences = { Problem: errorMessage(e), failed: true }
      if (page === 'settings') render()
    }
  }
}
function serviceCard(p) {
  if (!p.Service) return div('warn', icon('info'), p.ServiceError || '无法读取系统服务')
  const installed = p.Service.Installed
  const service = p.Service
  const status =
    installed && service.Phase
      ? [
          service.Address,
          service.Phase === 'online'
            ? service.Path === 'direct'
              ? 'P2P 直连'
              : 'Hub 中继'
            : phases[service.Phase],
          service.Problem,
        ]
          .filter(Boolean)
          .join(' · ')
      : ''
  const action = installed ? '卸载服务' : '安装服务'
  const button = btn(
    action,
    () =>
      modal(
        action + '？',
        [
          hint(
            installed
              ? '将停止开机组网并清除服务授权。继续使用桌面组网时需重新输入邀请码。'
              : '服务将以系统身份在登录前自动加入已保存的网络，接替桌面端。更换网络或撤销权限时需先卸载服务。',
          ),
          !installed &&
            hint(
              p.RememberRoutes
                ? '本机已保存的共享、接入和映射会转交给服务。'
                : '只转交入网信息，不保存共享或接入。',
            ),
        ],
        action,
        async () => {
          try {
            await call('ServiceAction', installed ? 'uninstall' : 'install')
            toast(action + '成功')
          } finally {
            await loadPreferences()
          }
        },
        installed,
      ),
    'tiny',
  )
  button.disabled = !installed && !p.Remember
  return div(
    'card sub',
    div(
      'head',
      h('h2', '', 'Windows 开机服务'),
      h('small', p.Service.Running ? 'good' : '', p.Service.State),
    ),
    div(
      'item',
      div(
        'grow',
        status && h('b', '', status),
        hint(
          installed
            ? '服务独立运行。更换网络或修改共享前需先卸载服务。'
            : '以管理员身份运行，加入并记住网络后可启用。开机即可组网，无需登录。',
        ),
      ),
      button,
    ),
  )
}
function settingsView() {
  if (!preferences) return [div('card blank', '正在读取本机设置…')]
  const p = preferences
  const switchRow = (name, key, help) => {
    const box = h('input')
    box.type = 'checkbox'
    box.checked = !!p[key]
    box.disabled =
      (key === 'RememberRoutes' && !p.Remember) ||
      (['Remember', 'RememberRoutes'].includes(key) && p.Service?.Installed)
    box.setAttribute('aria-label', name)
    box.onchange = async () => {
      const next = { ...p, [key]: box.checked }
      for (const b of document.querySelectorAll('.switch input')) b.disabled = true
      try {
        await call(
          'SetPreferences',
          next.Remember,
          next.AutoStart,
          next.Tray,
          !!(next.Remember && next.RememberRoutes),
        )
        toast('设置已保存')
      } catch (err) {
        toast(errorMessage(err))
      }
      await loadPreferences()
    }
    return h('label', 'item switch', div('grow', h('b', '', name), hint(help)), box)
  }
  return [
    ...(p.Problem ? [div('warn', icon('info'), p.Problem)] : []),
    ...(p.failed
      ? [div('row', btn('重试', loadPreferences))]
      : [
          div(
            'card sub',
            div('head', h('h2', '', '连接与启动')),
            switchRow(
              '记住网络并自动加入',
              'Remember',
              '仅为当前 Windows 用户加密保存设备名称和邀请码。主动断开后会清除。',
            ),
            switchRow(
              '记住网段授权',
              'RememberRoutes',
              '同时保存当前及后续共享、接入和映射。重启后会再次向对端开放这些范围。',
            ),
            switchRow(
              '登录 Windows 后启动',
              'AutoStart',
              '以当前用户权限启动桌面端。创建虚拟网卡仍需管理员权限。',
            ),
            switchRow('关闭窗口时最小化到托盘', 'Tray', '保持组网连接。要结束程序，请从系统托盘选择退出。'),
          ),
          serviceCard(p),
          div('note', icon('info'), '主动断开将清除桌面端的入网信息和授权。Hub 管理码只在当前窗口使用。'),
        ]),
  ]
}
dialog.addEventListener('close', () => {
  if (!dialog.open) form.replaceChildren()
})
setInterval(() => hubUpdate(), 5000)

setInterval(() => {
  if (preferences?.Service?.Installed && !dialog.open) loadPreferences()
}, 5000)

loadPreferences()
