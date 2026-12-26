// Mesh authorizations are local to one pinned peer. Device cards never include a relay credential.
const meshCall = (...args) => call('Mesh', args)
const meshApply = async (...args) => {
  const result = await meshCall(...args)
  if (state) {
    state.Mesh = result
    render()
  }
  await refresh()
}
function meshField(value, placeholder) {
  const input = h('input')
  input.value = value
  input.placeholder = placeholder
  input.required = true
  input.autocomplete = 'off'
  return input
}
function initMesh() {
  const name = meshField(state.Name, '本机名称')
  name.maxLength = 32
  const ip = meshField('', '例如 10.89.0.1')
  const port = meshField('16007', '本地 UDP 端口')
  modal(
    '创建本机身份',
    [
      field('设备名称', name),
      field('固定虚拟 IP', ip),
      hint('每台设备选一个不同的地址，范围 10.89.0.1 到 10.89.0.254。'),
      field('本机直连端口 · UDP', port),
      hint('私钥只在本机保存。启动网络后才创建虚拟网卡并监听。'),
    ],
    '创建身份',
    () => meshApply('init', name.value.trim(), ip.value.trim(), port.value.trim()),
  )
}
async function ownCard(m) {
  try {
    const card = h('textarea')
    card.value = (await meshCall('card')).Card
    card.readOnly = true
    card.rows = 6
    card.className = 'mono'
    modal(
      '我的设备卡',
      [
        h('code', '', m.Name + ' · ' + m.Address),
        card,
        hint('公钥指纹 ' + m.Fingerprint),
        hint('设备卡包含公钥和直连地址。与对方互换设备卡并核对指纹，双方都添加后才能连接。'),
      ],
      '复制设备卡',
      async () => {
        try {
          await navigator.clipboard.writeText(card.value)
          toast('已复制设备卡')
        } catch {
          card.select()
          throw Error('请按 Ctrl+C 复制')
        }
      },
    )
    card.select()
  } catch (e) {
    toast(errorMessage(e))
  }
}
function importMesh(relay) {
  const code = h('textarea')
  code.rows = 5
  code.required = true
  code.spellcheck = false
  code.autocomplete = 'off'
  code.placeholder = relay ? '粘贴 xnr1. 开头的中继码' : '粘贴 xnp1. 开头的设备卡'
  modal(
    relay ? '添加中继' : '添加设备',
    [
      code,
      hint(
        relay
          ? '无法直连的两台设备需要添加同一个中继。中继码仅用于转发，不授予设备访问权。'
          : '仅添加可信设备。新设备可访问本机虚拟 IP 上已开放的服务，网段授权需单独开启。',
      ),
    ],
    relay ? '添加中继' : '核对设备',
    async () => {
      const value = code.value.trim()
      if (relay) return meshApply('relay', 'add', value)
      const preview = (await meshCall('preview', value)).Peers[0]
      dialog.close()
      modal(
        '核对设备身份',
        [
          h('b', '', preview.Name),
          h('code', '', preview.Address),
          h('code', '', '指纹 ' + preview.Fingerprint),
          hint('请与对方的「我的设备卡」核对。重复导入同一身份将更新直连地址并保留已有授权。'),
        ],
        '确认添加',
        () => meshApply('add', value),
      )
    },
  )
}
function meshConfirm(label, description, cmd, danger = false) {
  modal(
    label + '？',
    [hint(description), hint('网络运行中更改设备或授权会短暂重连。')],
    label,
    () => meshApply(...cmd),
    danger,
  )
}
function meshShare(p) {
  const input = meshField('', '192.168.252.17 或 192.168.252.0/24')
  const candidates = state.Candidates || []
  const list = h('datalist')
  list.id = 'lan-choices'
  input.setAttribute('list', list.id)
  for (const c of candidates) {
    const opt = h('option')
    opt.value = c.CIDR
    opt.label = c.Gateway ? '经网关 ' + c.Gateway : c.Interface
    list.append(opt)
  }
  modal(
    '向 ' + p.Name + ' 共享网段',
    [
      h('code', '', p.Address),
      field('选择或输入内网目标', input),
      list,
      hint('仅此设备可经本机访问该范围。单 IP 按 /32 处理。授权会保存并在多设备网络启动时生效。'),
    ],
    '确认共享',
    () => {
      const v = input.value.trim()
      return meshApply('share', p.Address, v.includes('/') ? v : v + '/32')
    },
  )
}
function meshPeerRow(p) {
  const offers = [...new Set([...(p.Offered || []), ...(p.Accepted || [])])]
  const grants = (p.Shared || []).map((c) =>
    div(
      'meshgrant',
      h('small', '', '发给对方'),
      h('code', 'grow', c),
      btn(
        '撤销',
        () => meshConfirm('撤销共享', p.Name + ' · ' + c, ['unshare', p.Address, c], true),
        'tiny quiet red',
      ),
    ),
  )
  const inbound = offers.map((c) => {
    const accepted = p.Accepted?.includes(c),
      active = p.Active?.includes(c)
    const label = accepted ? '取消接入' : '接入'
    return div(
      'meshgrant',
      h('small', active ? 'good' : '', active ? '已接入' : accepted ? '待恢复' : '对方共享'),
      h('code', 'grow', c),
      btn(
        label,
        () =>
          meshConfirm(
            label,
            p.Name + ' · ' + c + '，接入范围会保存在本机。',
            [accepted ? 'drop' : 'accept', p.Address, c],
            !!accepted,
          ),
        'tiny quiet',
      ),
    )
  })
  const status = p.Path === 'direct' ? '直连' : p.Path === 'relay' ? '中继' : '离线'
  const ping = btn(
    'Ping',
    async () => {
      try {
        await apply('ping', p.Address)
        toast(p.Address + ' 已回应')
      } catch (e) {
        toast(errorMessage(e))
      }
    },
    'tiny',
  )
  ping.disabled = !p.Online
  return div(
    'meshpeer',
    div(
      'row',
      div('pic meshpic' + (p.Online ? ' live' : ''), icon('laptop')),
      div(
        'grow',
        div(
          'row',
          h('b', 'truncate', p.Name),
          address(p.Address),
          h('span', 'badge' + (p.Online ? ' good' : ''), h('i', 'dot'), status),
        ),
        h('small', 'mono', '指纹 ' + p.Fingerprint),
      ),
      ping,
      btn('共享网段', () => meshShare(p), 'tiny'),
      btn(
        '移除',
        () =>
          meshConfirm(
            '移除设备',
            p.Name + ' · ' + p.Address + ' 的本机信任和网段授权将一起移除。',
            ['remove', p.Address],
            true,
          ),
        'tiny quiet red',
      ),
    ),
    ...grants,
    ...inbound,
  )
}
function meshScreen(m, overview) {
  if (!m.Address) {
    $('actions').replaceChildren(btn('创建身份', initMesh, 'primary', 'plus'))
    return [
      m.Problem && div('warn', icon('info'), m.Problem),
      div(
        'card sub',
        div('head', h('h2', '', '多设备组网')),
        ...[
          '每台设备创建自己的密钥和固定虚拟 IP。',
          '两两交换设备卡，无需 Hub 即可直连。',
          '跨网络无法直连时，添加同一个 TCP 中继。',
          '按设备共享内网地址，也可只连接虚拟 IP。',
        ].map((s, i) => div('item', h('b', 'good', '0' + (i + 1)), s)),
      ),
    ].filter(Boolean)
  }
  const peers = m.Peers || [],
    relays = m.Relays || []
  const running = m.Running
  const on = peers.filter((p) => p.Online).length
  const runBtn = running
    ? btn(
        '停止网络',
        () =>
          meshConfirm(
            '停止网络',
            '停止全部多设备连接并取消自动启动，设备和网段授权继续保存在本机。',
            ['down'],
            true,
          ),
        '',
        'off',
      )
    : btn(
        '启动网络',
        async () => {
          try {
            await meshApply('up')
          } catch (e) {
            toast(errorMessage(e))
          }
        },
        'primary',
        'link',
      )
  $('actions').replaceChildren(
    btn('我的设备卡', () => ownCard(m), '', 'copy'),
    runBtn,
  )
  const enabled = h('input')
  enabled.type = 'checkbox'
  enabled.checked = m.AutoStart
  enabled.disabled = !running
  enabled.onchange = async () => {
    try {
      await meshApply('autostart', enabled.checked ? 'on' : 'off')
    } catch (e) {
      enabled.checked = m.AutoStart
      toast(errorMessage(e))
    }
  }
  const list = div(
    'card sub',
    div(
      'head',
      div('row', h('h2', '', '可信设备'), h('small', '', on + ' / ' + peers.length + ' 在线')),
      btn('添加设备', () => importMesh(false), 'tiny', 'plus'),
    ),
    ...(peers.length ? peers.map(meshPeerRow) : [div('blank', '互换设备卡并核对指纹，即可添加第一台设备。')]),
  )
  const addEP = () => {
    const ip = meshField('', '例如 192.168.10.25:16007')
    modal(
      '添加直连地址',
      [field('IPv4 地址与 UDP 端口', ip), hint('修改后将新的设备卡交给对方重新导入。')],
      '添加地址',
      () => meshApply('endpoint', 'add', ip.value.trim()),
    )
  }
  const info = div(
    'card sub',
    div(
      'head',
      div('row', h('h2', 'truncate', m.Name), address(m.Address)),
      h(
        'span',
        'badge' + (m.VirtualReady ? ' good' : ''),
        h('i', 'dot'),
        m.VirtualReady ? '网卡就绪' : running ? '网卡异常' : '已停止',
      ),
    ),
    div(
      'item',
      div(
        'grow',
        h('small', 'mono', '指纹 ' + m.Fingerprint),
        h(
          'small',
          '',
          'UDP ' +
            m.Listen.slice(1) +
            ' · ' +
            (relays.length ? relays.filter((r) => r.Online).length + ' 个中继在线' : '无中继'),
        ),
      ),
      h('label', 'row switch meshauto', '随客户端启动', enabled),
    ),
  )
  return [
    m.Problem && div('warn', icon('info'), m.Problem),
    state.Phase !== 'idle' && div('warn', icon('info'), '请先在网络概览断开双端网络，再启动多设备网络。'),
    info,
    list,
    overview
      ? btn('管理直连地址和中继', () => navigate('mesh'), 'quiet tiny')
      : div(
          'columns',
          div(
            'card sub',
            div('head', h('h2', '', '本机直连地址'), btn('添加地址', addEP, 'tiny', 'plus')),
            ...(m.Endpoints || []).map((ep) =>
              div(
                'item',
                h('code', 'grow', ep),
                btn(
                  '移除',
                  () =>
                    meshConfirm('移除地址', ep + '，请重新分发设备卡。', ['endpoint', 'remove', ep], true),
                  'tiny quiet red',
                ),
              ),
            ),
            !m.Endpoints?.length && div('blank', '尚未提供直连地址'),
          ),
          div(
            'card sub',
            div(
              'head',
              h('h2', '', 'TCP 中继'),
              btn('添加中继', () => importMesh(true), 'tiny', 'plus'),
            ),
            ...relays.map((r) =>
              div(
                'item',
                div(
                  'grow',
                  h('code', '', r.Host),
                  h('small', r.Online ? 'good' : '', r.Online ? '在线' : '未连接'),
                ),
                btn(
                  '移除',
                  () => meshConfirm('移除中继', r.Host, ['relay', 'remove', r.Host], true),
                  'tiny quiet red',
                ),
              ),
            ),
            !relays.length && div('blank', '仅使用直连'),
          ),
        ),
    div('note', icon('info'), '设备与授权保存在本机。运行中更改授权会短暂重连。请仅与可信设备互换设备卡。'),
  ].filter(Boolean)
}
