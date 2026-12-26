'use strict'
const $ = (id) => document.getElementById(id)
const call = (method, ...args) => window.mygo.call('Panel.' + method, ...args)
const paths = {
  mesh: 'M12 2a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM5 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM19 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM10 8l-4 8m8-8 4 8M8 19h8',
  hub: 'M5 3h14a2 2 0 0 1 2 2v5H3V5a2 2 0 0 1 2-2ZM3 14h18v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM7 6.5h.1M7 17.5h.1M11 6.5h6M11 17.5h6',
  settings:
    'M3 7h8M16 7h5M3 17h4M12 17h9M16 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0M12 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0',
  overview: 'M6 3h12a2 2 0 0 1 2 2v9H4V5a2 2 0 0 1 2-2ZM12 14v4m-5 2h10',
  network: 'M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4M6 16v-4h12v4',
  ai: 'M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM7 9l3 3-3 3m6 0h4',
  laptop: 'M5 16V5h14v11m-16 0h18l1 3H2z',
  shield: 'M12 2 4 5v6q0 7 8 11 8-4 8-11V5ZM8.5 12l2.5 2.5 5-5',
  link: 'M10 14l4-4M9 7l2-2a5.7 5.7 0 0 1 8 8l-2 2M7 9l-2 2a5.7 5.7 0 0 0 8 8l2-2',
  plus: 'M5 12h14M12 5v14',
  up: 'M12 16V3m-5 5 5-5 5 5M4 13v7h16v-7',
  down: 'M12 3v13m-5-5 5 5 5-5M4 13v7h16v-7',
  copy: 'M9 9h11v12H9ZM5 15H3V3h11v2',
  info: 'M22 12a10 10 0 1 0-20 0 10 10 0 0 0 20 0ZM12 11v5M12 7v.5',
  off: 'M12 2v9M6 5a9 9 0 1 0 12 0',
  refresh: 'M21 5v6h-6M3 19v-6h6M4 9a8.5 8.5 0 0 1 16-1l1 3M3 13l1 3a8.5 8.5 0 0 0 16-1',
}
function icon(name) {
  const ns = 'http://www.w3.org/2000/svg',
    svg = document.createElementNS(ns, 'svg'),
    p = document.createElementNS(ns, 'path')
  svg.setAttribute('viewBox', '0 0 24 24')
  svg.setAttribute('class', 'i')
  svg.setAttribute('aria-hidden', 'true')
  p.setAttribute('d', paths[name])
  svg.append(p)
  return svg
}
function h(tag, cls, ...kids) {
  const e = document.createElement(tag)
  if (cls) e.className = cls
  e.append(...kids.flat(Infinity).filter((x) => x != null && x !== false))
  return e
}
const div = (cls, ...kids) => h('div', cls, ...kids)
function btn(label, action, cls = '', pic) {
  const b = h('button', cls, pic && icon(pic), label)
  b.type = 'button'
  b.onclick = action
  return b
}
const dialog = $('dialog'),
  form = $('form')
const pages = {
  overview: '网络概览',
  mesh: '多设备组网',
  network: '共享网段',
  ai: 'AI 调度',
  hub: 'Hub 管理',
  settings: '设置',
}
const phases = {
  idle: '未加入网络',
  connecting: '连接中',
  waiting: '等待对端',
  verifying: '验证隧道中',
  online: '已连接',
  retry: '正在重连',
  denied: '凭据已失效',
}
let chosen = '',
  page = 'overview',
  state,
  peers = null,
  timer,
  refreshing = false,
  loading = false
function toast(t) {
  $('toast').textContent = t
  clearTimeout(timer)
  timer = setTimeout(() => ($('toast').textContent = ''), 3500)
}
function modal(title, children, label, action, danger = false) {
  const submit = h('button', danger ? 'danger' : 'primary', label),
    error = div('err')
  submit.type = 'submit'
  form.replaceChildren(
    h('h2', '', title),
    ...children,
    error,
    div(
      'end',
      btn('取消', () => dialog.close()),
      submit,
    ),
  )
  form.onsubmit = async (e) => {
    e.preventDefault()
    submit.disabled = true
    try {
      await action()
      if (form.contains(submit)) dialog.close()
      await refresh()
    } catch (e) {
      error.textContent = e.message || String(e)
    } finally {
      submit.disabled = false
    }
  }
  dialog.showModal()
}
function field(label, el) {
  return h('label', '', label, el)
}
const apply = (...args) => call('Apply', args)
function join() {
  const name = h('input'),
    code = h('textarea')
  name.value = state.Name
  name.required = true
  name.maxLength = 32
  code.rows = 4
  code.required = true
  code.placeholder = '粘贴以 xn1. 开头的邀请码'
  code.spellcheck = false
  code.autocomplete = 'off'
  modal(
    '加入网络',
    [
      field('本机名称', name),
      field('Hub 邀请码', code),
      hint(
        '两端分别使用 A 码和 B 码。加入后会自动创建虚拟网卡，对端可通过虚拟 IP 访问本机允许的服务。Windows 需要管理员权限。',
      ),
    ],
    '加入网络',
    () => apply('join', name.value, code.value.trim()),
  )
  code.focus()
}
const hint = (text) => h('p', 'hint', text)
function disconnect() {
  modal(
    '断开网络？',
    [hint('这将中断连接、移除临时路由并清除已保存的入网码和本次网段授权。')],
    '断开网络',
    () => apply('disconnect'),
    true,
  )
}
function share(cidr = '') {
  const input = h('input')
  input.value = cidr
  input.placeholder = '192.168.252.17 或 192.168.252.0/24'
  input.required = true
  modal(
    '共享本机网段',
    [
      field('IPv4 私网地址 / 前缀长度', input),
      hint(
        '允许持有另一枚邀请码的设备经本机访问此范围内的 TCP、UDP 服务并发起 Ping。单个 IP 自动按 /32 共享。',
      ),
      hint('修改共享会短暂重连。请仅共享你有权开放的地址。'),
    ],
    '确认共享',
    () => {
      const v = input.value.trim()
      return apply('share', v.includes('/') ? v : v + '/32')
    },
  )
}
function testService(prefix, local) {
  const address = h('input'),
    port = h('input')
  address.required = port.required = true
  address.placeholder = prefix.split('/')[0]
  if (prefix.endsWith('/32')) address.value = address.placeholder
  port.type = 'number'
  port.min = 1
  port.max = 65535
  port.placeholder = '填写实际服务端口'
  modal(
    '验证 TCP 服务',
    [
      hint((local ? '从本机访问共享网段 ' : '经隧道访问接入网段 ') + prefix + '，只连接填写的地址和端口。'),
      field('目标 IPv4 地址', address),
      field('TCP 端口', port),
    ],
    '验证连接',
    async () => {
      const r = await call('Probe', address.value.trim(), port.value)
      if (!r.Reachable) throw Error(r.Problem)
      toast(r.Target + ' 连接成功 · ' + r.ElapsedMS + ' ms')
    },
  )
}
function change(cmd, p) {
  if (cmd === 'accept') {
    const alias = h('input')
    alias.value = state.Suggested?.[p] || ''
    alias.placeholder = '留空使用对端真实地址'
    modal(
      '接入远端网段',
      [
        h('code', '', p),
        alias.value && hint('发现本地网段重叠，已建议映射。接入后请使用映射地址访问远端。'),
        field('本机映射网段（可选）', alias),
        hint('前缀长度须相同，主机编号保持不变。接入时会短暂重连。'),
      ],
      '确认接入',
      () => apply('accept', p, ...(alias.value.trim() ? [alias.value.trim()] : [])),
    )
    return
  }
  const [title, text, label] = {
    unshare: ['停止共享', '对端将无法再通过本机访问该网段。', '停止共享'],
    drop: ['取消接入', '移除此网段的临时路由与接入授权。', '取消接入'],
  }[cmd]
  modal(
    title,
    [h('code', '', p), hint(text + ' 连接将短暂中断。')],
    label,
    () => apply(cmd, p),
    cmd !== 'accept',
  )
}
function navigate(next) {
  page = next
  if (page === 'settings') loadPreferences()
  if (page === 'hub') hubUpdate()
  render()
  $('view').scrollTop = 0
}
const virtualUp = (s) => s.Phase === 'online' && s.VirtualReady && s.PeerReady
function summary(s) {
  if (s.Phase !== 'online') return phases[s.Phase]
  if (s.Userspace) return '仅共享模式'
  if (!s.VirtualReady) return '本机网卡未就绪'
  if (!s.PeerReady) return '对端网卡未就绪'
  return '虚拟网络已连接'
}
function address(ip) {
  const b = btn(
    ip,
    async () => {
      try {
        await navigator.clipboard.writeText(ip)
        toast('已复制 ' + ip)
      } catch {
        toast('虚拟 IP 为 ' + ip)
      }
    },
    'tiny addr mono',
  )
  b.title = '复制虚拟 IP'
  b.append(icon('copy'))
  return b
}
const stat = (key, v) => div('', h('small', '', key), h('strong', 'truncate', v))
function topology(s) {
  const online = s.Phase === 'online',
    idle = s.Phase === 'idle'
  const node = (pic, name, subtitle, on) =>
    div(
      'device',
      div('pic' + (on ? ' live' : ''), icon(pic)),
      h('b', 'truncate', name),
      subtitle && /^\d+\./.test(subtitle) ? address(subtitle) : h('small', 'mono', subtitle),
    )
  return div(
    'card',
    div(
      'graph',
      div(
        'head',
        h('span', 'badge' + (virtualUp(s) ? ' good' : ''), h('i', 'dot'), summary(s)),
        h(
          'small',
          '',
          online ? (s.Path === 'direct' ? 'WireGuard · P2P 直连' : 'WireGuard · Hub 中继') : '双向组网',
        ),
      ),
      div(
        'path',
        div('flow' + (online ? ' linked' : '')),
        node('laptop', s.Name, s.Address || '本机', s.VirtualReady || idle),
        div(
          'middle',
          div('pic' + (online ? ' live' : ''), icon(online ? 'shield' : 'link')),
          online ? h('b', 'good', '隧道 ' + s.RTT + ' ms') : h('small', '', idle ? '等待加入' : '等待连接'),
        ),
        node('overview', s.PeerName || '远端设备', s.PeerAddress || '尚未连接', s.PeerReady),
      ),
    ),
    div(
      'stats',
      stat('Hub 地址', s.Hub || '未配置'),
      stat('虚拟网段', s.Overlay || '待分配'),
      stat('本机共享', s.Shared.length + ' 个网段'),
      stat('远端接入', s.Active.length + ' 个网段'),
    ),
  )
}
function subnets(s, local, full) {
  const accepted = s.Accepted,
    items = local
      ? [...new Set([...s.Shared, ...s.Candidates.map((c) => c.CIDR)])]
      : [...new Set([...s.Offered, ...accepted])]
  const rows = items.map((p) => {
    const enabled = local ? s.Shared.includes(p) : accepted.includes(p)
    const active = s.Active.includes(p)
    const candidate = s.Candidates.find((c) => c.CIDR === p)
    const alias = !local && s.Mappings?.find((m) => m.Remote === p)?.Local
    const via =
      candidate &&
      (candidate.Gateway ? '经网关 ' + candidate.Gateway + ' · ' : '直连 · ') + candidate.Interface
    const detail = local
      ? enabled
        ? '共享中'
        : via || '手动添加'
      : active
        ? '已接入'
        : enabled
          ? s.Problem
            ? '接入失败'
            : '等待接入'
          : s.VirtualReady
            ? s.Suggested?.[p]
              ? '本地网段重叠 · 可映射接入'
              : '可接入'
            : '未接入'
    const action = local ? (enabled ? '停止共享' : '共享') : enabled ? '取消接入' : '接入'
    const b = btn(
      action,
      () => (local && !enabled ? share(p) : change(local ? 'unshare' : enabled ? 'drop' : 'accept', p)),
      'tiny',
    )
    b.disabled = s.Phase === 'idle' || (!local && !enabled && (!s.VirtualReady || s.Phase !== 'online'))
    return div(
      'item',
      icon('network'),
      div(
        'grow',
        h('code', '', alias ? p + ' → ' + alias : p),
        h('small', active || (enabled && local) ? 'good' : '', detail),
        full && local && enabled && h('small', '', via || '手动添加'),
      ),
      full &&
        (local ? enabled : active) &&
        btn('验证服务', () => testService(alias || p, local), 'tiny quiet', 'link'),
      b,
    )
  })
  const extra = local && full ? btn('添加网段', () => share(), 'tiny', 'plus') : null
  if (extra) extra.disabled = s.Phase === 'idle'
  return div(
    'card sub',
    div(
      'head',
      div('row', icon(local ? 'up' : 'down'), h('h2', '', local ? '本机可共享网段' : '远端网段')),
      extra || h('small', '', local ? s.Shared.length + ' 已共享' : s.Active.length + ' 已接入'),
    ),
    rows.length
      ? full
        ? rows
        : rows.slice(0, 3)
      : div('blank', icon(local ? 'network' : 'down'), local ? '未检测到可共享的私网' : '对端尚未共享网段'),
    !full &&
      rows.length > 3 &&
      div(
        'item',
        btn('查看全部 ' + rows.length + ' 个网段', () => navigate('network'), 'tiny quiet'),
      ),
  )
}
function snippet(text, code) {
  return div(
    '',
    h('h3', '', text),
    div(
      'snip',
      h('code', '', code),
      btn(
        '复制',
        async () => {
          try {
            await navigator.clipboard.writeText(code)
            toast('命令已复制')
          } catch {
            toast('请选中命令手动复制')
          }
        },
        'tiny quiet',
        'copy',
      ),
    ),
  )
}
async function listPeers() {
  loading = true
  render()
  try {
    chosen = ''
    peers = (await call('Peers')) || []
  } catch (e) {
    toast(e.message || String(e))
  } finally {
    loading = false
    render()
  }
}
function aiView() {
  const b = btn(loading ? '读取中…' : peers ? '刷新设备' : '读取已配对设备', listPeers, 'tiny', 'refresh')
  b.disabled = loading
  const example = chosen || peers?.find((p) => /^[A-Za-z0-9][\w.-]*$/.test(p.Name))?.Name || 'office-pc'
  return [
    div(
      'card sub',
      div('head', h('h2', '', 'Agent CLI X'), b),
      peers?.length
        ? peers.map((p) =>
            div(
              'item',
              icon('overview'),
              h('b', 'grow truncate', p.Name),
              h('small', '', p.OS || '未知系统'),
              /^[A-Za-z0-9][\w.-]*$/.test(p.Name) &&
                btn(
                  p.Name === example ? '已选为示例' : '用于示例',
                  () => {
                    chosen = p.Name
                    render()
                  },
                  'tiny',
                ),
            ),
          )
        : div(
            'blank',
            icon('ai'),
            peers ? '尚无已配对设备' : '读取本机的 Agent CLI X 配对记录，最多显示 50 台。',
          ),
    ),
    div(
      'card pad',
      h('h2', '', '在终端或 AI 工具中调用'),
      hint('沿用 Agent CLI X 的设备和工作区权限。加入网络不会自动授予任务执行或文件访问权限。'),
      virtualUp(state) &&
        div(
          '',
          snippet(
            '通过虚拟 IP 配对 · ' + state.PeerAddress,
            '.\\x-net.exe ai pair xnet-peer sha256:替换为对端指纹',
          ),
          hint(
            '在对端运行 x-net.exe ai fingerprint 核对指纹。通过管道传入 Agent CLI X 令牌，默认端口 47821。',
          ),
        ),
      state.Mesh?.Running &&
        state.Mesh.VirtualReady && [
          ...(state.Mesh.Peers || [])
            .filter((p) => p.Online)
            .map((p) =>
              snippet(
                '配对 ' + p.Name + ' · ' + p.Address,
                '.\\x-net.exe ai pair-mesh ' +
                  p.Address +
                  ' xnet-' +
                  p.Address.split('.').pop() +
                  ' sha256:替换为对端指纹',
              ),
            ),
          hint('使用对端 x-net.exe ai fingerprint 显示的 Agent CLI X 指纹。通过标准输入传入独立令牌。'),
        ],
      snippet('查看组网状态', '.\\x-net.exe status'),
      snippet('执行任务示例', '.\\x-net.exe ai --json exec ' + example + ' "hostname"'),
      snippet('发送文件示例', '.\\x-net.exe ai put ' + example + ' ./report.txt work:report.txt'),
      snippet('取回文件示例', '.\\x-net.exe ai get ' + example + ' work:report.txt ./received.txt'),
      snippet('获取 AI 操作说明', '.\\x-net.exe skill'),
    ),
  ]
}
async function testIP(e) {
  const b = e.currentTarget
  b.disabled = true
  try {
    await apply('ping', state.PeerAddress)
    toast('已收到 ' + state.PeerAddress + ' 的 ICMP 回应')
  } catch (error) {
    toast(error.message || String(error))
  } finally {
    b.disabled = false
  }
}
function render() {
  if (!state) return
  const s = state,
    idle = s.Phase === 'idle'
  const service = idle && preferences?.Service?.Installed ? preferences.Service : null
  $('title').textContent = pages[page]
  $('nav').replaceChildren(
    ...Object.entries(pages).map(([k, t]) => btn(t, () => navigate(k), k === page ? 'current' : '', k)),
  )
  $('self').replaceChildren(
    h('i', 'dot' + (s.Mesh?.VirtualReady || virtualUp(s) || service?.Phase === 'online' ? ' good' : '')),
    div(
      '',
      s.Mesh?.Running ? s.Mesh.Name : service ? '开机服务' : s.Name,
      h(
        'small',
        '',
        s.Mesh?.Running
          ? s.Mesh.Address
          : service
            ? service.Address || service.State
            : s.VirtualReady
              ? s.Address
              : summary(s),
      ),
    ),
  )
  $('actions').replaceChildren(
    ...(page === 'overview' && virtualUp(s) ? [btn('Ping 对端', testIP, '', 'link')] : []),
    ...(page === 'ai'
      ? []
      : [idle ? btn('加入网络', join, 'primary', 'plus') : btn('断开网络', disconnect, '', 'off')]),
  )
  const items = []
  if (page === 'mesh' || (s.Mesh?.Running && ['network', 'overview'].includes(page))) {
    items.push(...meshScreen(s.Mesh || {}, page === 'overview'))
  } else if (page === 'hub') {
    $('actions').replaceChildren(
      ...(management
        ? [btn('刷新', () => hubUpdate(true), '', 'refresh'), btn('退出管理', hubLogout, '', 'off')]
        : []),
    )
    items.push(...hubView())
  } else if (page === 'settings') {
    $('actions').replaceChildren()
    items.push(...settingsView())
  } else if (page === 'ai') items.push(...aiView())
  else if (service) {
    $('actions').replaceChildren(btn('服务设置', () => navigate('settings'), '', 'settings'))
    items.push(
      div(
        'card sub',
        div(
          'head',
          h('h2', '', 'Windows 服务已接管组网'),
          h('small', service.Running ? 'good' : '', service.State),
        ),
        div(
          'stats',
          stat('本机虚拟地址', service.Address || '—'),
          stat('对端虚拟地址', service.PeerAddress || '—'),
          stat('组网状态', phases[service.Phase] || '待核实'),
          stat(
            '连接方式',
            service.Phase === 'online' ? (service.Path === 'direct' ? 'P2P 直连' : 'Hub 中继') : '—',
          ),
        ),
      ),
      service.Problem && div('warn', icon('info'), service.Problem),
      div(
        'note',
        icon('info'),
        '开机服务独立运行。请使用安装服务的管理员账户查看详情。更换网络或修改共享范围时，请先卸载服务。',
      ),
    )
  } else {
    if (s.Problem)
      items.push(
        div('warn', icon('info'), s.Problem, s.Phase === 'denied' && btn('更换邀请码', join, 'tiny')),
      )
    if (page === 'overview')
      items.push(
        topology(s),
        div(
          'section',
          h('h2', '', '网段管理'),
          btn('管理网段', () => navigate('network'), 'quiet tiny', 'network'),
        ),
        div('columns', subnets(s, true, false), subnets(s, false, false)),
      )
    else items.push(subnets(s, true, true), subnets(s, false, true))
    const help =
      page === 'network'
        ? '候选来自网卡和路由表。若仅有默认网关，请手动添加目标。需要重启后保留授权时，在设置中开启「记住网段授权」。'
        : idle
          ? '两台设备各使用一枚邀请码加入同一网络。通过虚拟 IP 互访无需共享子网。'
          : s.Phase === 'waiting'
            ? '请在另一台电脑使用配套的邀请码。等待期间可以先选择本机共享范围。'
            : '点击虚拟 IP 即可复制。访问对方局域网的其他设备时，再共享并接入相应网段。'
    items.push(div('note', icon('info'), help))
  }
  $('view').replaceChildren(...items)
}
async function refresh() {
  if (refreshing) return
  refreshing = true
  try {
    const data = await call('Status')
    for (const k of ['Shared', 'Offered', 'Active', 'Accepted', 'Candidates']) data[k] ??= []
    if (JSON.stringify({ ...data, RTT: 0 }) !== JSON.stringify({ ...state, RTT: 0 })) {
      state = data
      render()
    } else {
      state = data
      const rtt = document.querySelector('.middle b')
      if (rtt) rtt.textContent = '隧道 ' + data.RTT + ' ms'
    }
  } catch (e) {
    toast(e.message || String(e))
  } finally {
    refreshing = false
  }
}
refresh()
setInterval(refresh, 1200)
