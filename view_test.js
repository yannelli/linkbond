const assert = require('node:assert/strict')
const test = require('node:test')
const view = require('./view.js')

const code = 'LB1-' + 'a0_-'.repeat(12)
const tailscale = 'Route Tailscale over LinkBond'
const wireguard = 'Route GL.iNet WireGuard clients over LinkBond'
const fresh = { enabled: false, client: '', mode: 'redundant', profile: 'vps', paired: false, status: { state: 'off' },
  tailscale: false, wireguard: false, vpnFallback: 'wan' }
const off = { ...fresh, paired: true, status: { state: 'off', profile: 'vps', servers: { vps: 'My server' } } }
const totals = { tx: 0, rx: 0, txRate: 0, rxRate: 0, drops: 0, reconnects: 0 }

function dashboard(t, config = fresh) {
  const vm = {
    ...view.data(), ...view.methods,
    $refs: { label: { value: '', focus() {} }, code: { value: code, focus() {} } },
    $nextTick: fn => fn(),
    config, calls: [], reply: {},
    request(method, params) {
      if (method === 'get_config') return Promise.resolve(this.nextConfig || this.config)
      this.calls.push({ method, params })
      return Promise.resolve(Array.isArray(this.reply) ? this.reply.shift() : this.reply)
    },
    text() {
      this.actions = {}
      this.buttons = {}
      this.switches = {}
      this.checkboxes = {}
      this.fields = {}
      this.tabs = {}
      this.panels = {}
      this.barWidths = []
      this.ranges = {}
      this.lines = []
      this.rects = []
      return view.render.call(this, (tag, data, children) => {
        if (tag === 'style') return ''
        if (data?.style?.width) this.barWidths.push(data.style.width)
        if (data?.attrs?.['aria-pressed']) this.ranges[children] = data
        if (data?.attrs?.role === 'slider') this.slider = data
        if (data?.class === 'lb-line') this.lines.push(data.attrs.d)
        if (tag === 'rect') this.rects.push(data.attrs)
        if (data?.attrs?.role === 'tab') this.tabs[children] = data
        if (data?.attrs?.role === 'tabpanel') this.panels[data.attrs.id] = data.attrs
        if (tag === 'gl-switch') this.switches[data.attrs['aria-label']] = data
        if (tag === 'input' && ['checkbox', 'radio'].includes(data.attrs.type)) {
          this.checkboxes[data.attrs.id] = data
          this.actions[data.attrs.id] = checked => data.on.change({ target: { checked } })
        }
        if (tag === 'input' && data.domProps && 'value' in data.domProps) {
          this.fields[data.attrs.id] = data.domProps
          this.actions[data.attrs.id] = value => data.on.input({ target: { value } })
        }
        if (tag === 'select') {
          this.fields[data.attrs.id] = data.attrs
          this.actions[data.attrs.id] = value => data.on.change({ target: { value } })
        }
        if (tag === 'gl-button') {
          this.buttons[children] = data
          this.actions[children] = data.on.click
        }
        const content = children === undefined ? data : children
        return Array.isArray(content) ? content.join(' ') : typeof content === 'string' ? content : ''
      })
    }
  }
  vm.refresh = () => {
    clearTimeout(vm.timer)
    return view.methods.refresh.call(vm)
  }
  t.after(() => vm.stopPolling())
  return vm
}

test('only an explicit unpaired router starts setup', t => {
  const vm = dashboard(t, null)
  assert.match(vm.text(), /Loading/)
  vm.unavailable = true
  assert.match(vm.text(), /Retrying/)
  vm.unavailable = false
  vm.config = { ...fresh, setupError: 'Restore your backup.' }
  assert.match(vm.text(), /Restore your backup/)
  for (const paired of [undefined, true]) {
    vm.config = { ...off, paired }
    assert.match(vm.text(), /Disconnected/)
    assert.doesNotMatch(vm.text(), /Pair server/)
  }
  vm.config = fresh
  assert.match(vm.text(), /sudo sh setup.sh server/)
})

test('pair validates both fields, clears the code and keeps errors private', async t => {
  const vm = dashboard(t)
  for (const name of ['-invalid', 'x'.repeat(33), 'bad/name']) {
    vm.$refs.label.value = name
    await vm.pair()
  }
  vm.$refs.label.value = ''
  vm.$refs.code.value = code + 'x'
  await vm.pair()
  assert.equal(vm.calls.length, 0)
  vm.$refs.code.value = code
  vm.reply = { error: 'Rejected ' + code }
  await vm.pair()
  assert.equal(vm.$refs.code.value, '')
  assert.ok(!vm.text().includes(code))
  assert.match(vm.text(), /Could not pair/)
})

test('first pair waits for the server list, then enables Balanced for the selected device', async t => {
  const vm = dashboard(t, { ...fresh })
  vm.reply = { ok: true, profile: 'vps' }
  await vm.pair()
  assert.deepEqual(vm.calls, [{ method: 'pair', params: { code, label: 'My server' } }])
  assert.match(vm.text(), /Paired. Waiting/)
  vm.config = { ...off, devices: [{ name: 'Laptop', ip: '192.0.2.20', mac: '02:00:00:00:00:20' }] }
  await vm.refresh()
  assert.match(vm.text(), /Turn on LinkBond/)
  vm.edit({ scoped: true })
  assert.match(vm.text(), /Laptop/)
  vm.config.devices = {}
  assert.match(vm.text(), /No devices have a DHCP lease.*Add an IPv4 address or network/)
  await vm.submit('toggle', true, vm.draft)
  assert.equal(vm.calls.length, 1)
  vm.edit({ entry: ' 192.0.2.20 ' })
  vm.switches[tailscale].on.input(true)
  vm.text()
  vm.reply = { ok: true, tailscale: true }
  await vm.actions['Turn on LinkBond']()
  assert.deepEqual(vm.calls[1], { method: 'set_config', params: {
    client: '192.0.2.20', enabled: true, mode: 'balanced', profile: 'vps', tailscale: true
  } })
  assert.match(vm.text(), /Test connection/)
})

test('adding a uniquely named server while off keeps the saved selection', async t => {
  const vm = dashboard(t, { ...off, enabled: true })
  vm.adding = true
  vm.$refs.label.value = 'Backup'
  await vm.pair()
  vm.config.enabled = false
  for (const name of ['', 'MY SERVER']) {
    vm.$refs.label.value = name
    await vm.pair()
  }
  assert.equal(vm.calls.length, 0)
  vm.$refs.label.value = 'Backup'
  vm.reply = { ok: true, profile: 'backup' }
  await vm.pair()
  vm.config.status = { ...off.status, servers: { ...off.status.servers, backup: 'Backup' } }
  await vm.refresh()
  assert.deepEqual(vm.calls, [{ method: 'pair', params: { code, label: 'Backup' } }])
  assert.equal(vm.config.profile, 'vps')
  assert.equal(vm.draft, null)
  assert.match(vm.text(), /Server added/)
})

const editable = { ...off, canEditProfile: true, status: { ...off.status, servers: { vps: 'Office', home: 'Home' },
  serverAddresses: { vps: '192.0.2.1', home: '192.0.2.2' } } }

test('server edits require a fresh OFF status with paired addresses and current RPC support', async t => {
  const vm = dashboard(t, editable)
  for (const config of [off, { ...editable, enabled: true }, { ...editable, canEditProfile: undefined },
    { ...editable, status: off.status }, { ...editable, status: { ...editable.status, state: 'single' } }]) {
    vm.config = config
    assert.doesNotMatch(vm.text(), /Edit server/)
  }
  vm.config = editable
  vm.text()
  vm.actions['Edit server']()
  vm.text()
  vm.actions['linkbond-label']('Branch')
  for (const config of [{ ...editable, enabled: true }, off,
    { ...editable, status: { ...editable.status, serverAddresses: { vps: '192.0.2.3' } } }]) {
    vm.nextConfig = config
    await vm.refresh()
    vm.text()
    assert.equal(vm.buttons['Save server'].props.disabled, true)
    assert.equal(vm.fields['linkbond-label'].value, 'Branch')
    await vm.actions['Save server']()
  }
  assert.equal(vm.calls.length, 0)
  vm.actions.Cancel()
  assert.equal(vm.editing, null)
})

test('editing another server preserves pending settings and the saved selection through polls, errors and reload', async t => {
  const vm = dashboard(t, editable)
  vm.text()
  vm.actions['linkbond-server']('home')
  vm.edit({ mode: 'balanced', entry: '192.0.2.70' })
  const draft = vm.draft
  vm.text()
  vm.actions['Edit server']()
  vm.text()
  assert.equal(vm.fields['linkbond-label'].value, 'Home')
  assert.equal(vm.fields['linkbond-address'].value, '192.0.2.2')
  assert.equal(vm.buttons['Save server'].props.disabled, true)
  for (const [label, address] of [['OFFICE', '192.0.2.9'], ['-bad', '192.0.2.9'], ['House', '192.0.2.1'], ['House', '192.0.2.09']]) {
    vm.actions['linkbond-label'](label)
    vm.actions['linkbond-address'](address)
    await vm.actions['Save server']()
  }
  assert.equal(vm.calls.length, 0)
  vm.actions['linkbond-address']('192.0.2.9')
  await vm.refresh()
  vm.reply = { error: 'Setup is already open.' }
  await vm.actions['Save server']()
  assert.match(vm.text(), /Setup is already open/)
  assert.equal(vm.fields['linkbond-address'].value, '192.0.2.9')
  vm.reply = { ok: true, profile: 'home' }
  vm.nextConfig = { ...off, status: { state: 'off' } }
  await vm.actions['Save server']()
  assert.deepEqual(vm.calls[1], { method: 'set_profile', params: { profile: 'home', label: 'House', address: '192.0.2.9',
    oldLabel: 'Home', oldAddress: '192.0.2.2' } })
  assert.match(vm.text(), /Waiting for the server list/)
  vm.nextConfig = { ...editable, status: { ...editable.status, servers: { vps: 'Office', home: 'House' },
    serverAddresses: { vps: '192.0.2.1', home: '192.0.2.9' } } }
  await vm.refresh()
  assert.match(vm.text(), /Server saved/)
  assert.equal(vm.config.profile, 'vps')
  assert.equal(vm.draft, draft)
  vm.actions['Edit server']()
  vm.text()
  assert.equal(vm.fields['linkbond-label'].value, 'House')
  assert.equal(vm.fields['linkbond-address'].value, '192.0.2.9')
  vm.actions.Cancel()
  assert.equal(vm.draft, draft)
})

test('settings tabs share a draft and return to General for a missing device', async t => {
  const vm = dashboard(t, { ...off, links: ['wan'] })
  function active(title) {
    vm.text()
    const tab = vm.tabs[title].attrs
    assert.equal(tab['aria-selected'], 'true')
    assert.equal(tab.tabindex, 0)
    const visible = Object.values(vm.panels).filter(panel => !panel.hidden)
    assert.deepEqual(visible.map(panel => panel.id), [tab['aria-controls']])
    assert.equal(visible[0]['aria-labelledby'], tab.id)
  }
  active('General')
  vm.actions['linkbond-scope-selected'](true)
  vm.tabs.General.on.keydown({ key: 'ArrowLeft', preventDefault() {} })
  active('Router VPN clients')
  vm.tabs['Link priorities'].on.click()
  active('Link priorities')
  vm.actions['linkbond-priority-wan']('backup')
  await vm.refresh()
  active('Link priorities')
  await vm.actions.Apply()
  active('General')
  assert.match(vm.text(), /Choose a device or add an IPv4 address or network/)
  assert.equal(vm.draft.priorityChanges.wan, 'backup')
  assert.equal(vm.calls.length, 0)
})

const leases = [
  { name: 'Laptop', ip: '192.0.2.20', mac: '02:00:00:00:00:20' },
  { name: '', ip: '192.0.2.21', mac: '02:00:00:00:00:21' }
]
const listed = { ...off, clients: {}, networks: ['192.0.2.0/24'], devices: leases, links: ['wan'] }

test('device lists combine leases, networks and offline entries across polling and tabs', async t => {
  const vm = dashboard(t, { ...listed })
  assert.doesNotMatch(vm.text(), /Laptop/)
  vm.actions['linkbond-scope-selected'](true)
  assert.match(vm.text(), /Devices on the main LAN.*Laptop 192.0.2.20.*Unnamed device 192.0.2.21 · 02:00:00:00:00:21/)
  assert.match(vm.text(), /Use addresses in 192.0.2.0\/24/)
  vm.actions['linkbond-client-192.0.2.20'](true)
  const rejected = {
    '192.0.2.65/26': '192.0.2.65/26 is not a network address. Use 192.0.2.64/26.',
    '198.51.100.1': '198.51.100.1 is not a device or network on the main LAN.',
    '192.0.2.255': '192.0.2.255 is not a device or network on the main LAN.',
    '192.0.2.20/32': '192.0.2.20 is already selected.',
    '192.0.2.0/27': '192.0.2.0/27 overlaps 192.0.2.20.',
    '192.0.2.010': 'Enter an IPv4 address or a network such as 192.168.8.64/26.',
    '192.0.2.0/0': 'Enter an IPv4 address or a network such as 192.168.8.64/26.'
  }
  for (const [entry, error] of Object.entries(rejected)) {
    vm.edit({ entry })
    vm.text()
    vm.actions.Add()
    assert.equal(vm.clientError, error)
  }
  vm.edit({ entry: '192.0.2.64/26' })
  vm.text()
  vm.actions.Add()
  assert.equal(vm.clientError, '')
  assert.equal(vm.draft.clients, '192.0.2.20 192.0.2.64/26')
  vm.edit({ entry: '192.0.2.30' })
  vm.nextConfig = { ...listed, devices: [leases[1], { name: 'Camera', ip: '192.0.2.70', mac: '02:00:00:00:00:70' }] }
  await vm.refresh()
  vm.tabs['Link priorities'].on.click()
  vm.text()
  vm.tabs.General.on.click()
  const text = vm.text()
  assert.match(text, /Camera 192.0.2.70 · in 192.0.2.64\/26/)
  assert.equal(vm.checkboxes['linkbond-client-192.0.2.70'].attrs.disabled, true)
  assert.equal(vm.checkboxes['linkbond-client-192.0.2.70'].domProps.checked, true)
  assert.match(text, /Other selected addresses 192.0.2.20 +· No current lease Remove 192.0.2.64\/26 +Remove/)
  vm.reply = { ok: true, clients: ['192.0.2.20', '192.0.2.64/26', '192.0.2.30'] }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[0].params, { enabled: false, client: '192.0.2.20 192.0.2.64/26 192.0.2.30', mode: 'redundant',
    profile: 'vps', clients: ['192.0.2.20', '192.0.2.64/26', '192.0.2.30'] })
  assert.equal(vm.draft, null)
  assert.match(vm.text(), /Settings saved/)
  vm.text()
  vm.buttons.Remove.on.click()
  assert.equal(vm.draft.clients, '192.0.2.20 192.0.2.64/26')
  vm.text()
  vm.actions.Cancel()
  assert.equal(vm.draft, null)
  vm.text()
  vm.actions['linkbond-scope-all'](true)
  vm.text()
  vm.reply = { ok: true, clients: {} }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params, { enabled: false, client: '', mode: 'redundant', profile: 'vps', clients: [] })
  assert.match(vm.text(), /Settings saved/)
})

test('a device list holds up to 64 entries and an older router RPC never silently accepts one', async t => {
  const full = Array.from({ length: 64 }, (_, i) => '192.0.2.' + (i + 100))
  const vm = dashboard(t, { ...listed, clients: full })
  vm.text()
  vm.edit({ entry: '192.0.2.30' })
  vm.text()
  vm.actions.Add()
  assert.equal(vm.clientError, 'Choose up to 64 devices and networks.')
  vm.actions.Cancel()
  vm.config = { ...listed, clients: ['192.0.2.20'] }
  vm.text()
  vm.actions['linkbond-client-192.0.2.21'](true)
  vm.text()
  vm.reply = { ok: true }
  await vm.actions.Apply()
  assert.match(vm.text(), /Device settings were not saved.*Update LinkBond/)
  assert.deepEqual(vm.config.clients, ['192.0.2.20'])
  assert.equal(vm.draft.clients, '192.0.2.20 192.0.2.21')
  vm.config = { ...off, client: '192.0.2.20', networks: undefined }
  vm.text()
  await vm.actions.Apply()
  assert.equal(vm.calls.length, 1)
  assert.match(vm.text(), /Device settings were not saved/)
  vm.edit({ clients: '192.0.2.21' })
  vm.text()
  vm.reply = { ok: true }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params, { enabled: false, client: '192.0.2.21', mode: 'redundant', profile: 'vps' })
  assert.match(vm.text(), /Settings saved/)
})

const transport = { balanced: 'auto', bonded: 'speed', redundant: 'tcp' }

test('transport follows the selected mode and saves edits across modes, tabs and polling', async t => {
  const vm = dashboard(t, { ...off, mode: 'balanced', transport })
  assert.match(vm.text(), /Transport for Balanced.*Uses UDP when available/)
  vm.actions['linkbond-transport']('latency')
  assert.match(vm.text(), /Keeps queues short/)
  vm.actions['linkbond-mode']('bonded')
  assert.match(vm.text(), /Transport for Bonded.*Allows longer queues/)
  vm.actions['linkbond-transport']('auto')
  vm.tabs['Router VPN clients'].on.click()
  vm.nextConfig = { ...vm.config, transport: { ...transport, redundant: 'latency' } }
  await vm.refresh()
  vm.text()
  vm.tabs.General.on.click()
  vm.actions['linkbond-mode']('balanced')
  assert.match(vm.text(), /Transport for Balanced.*Keeps queues short/)
  vm.reply = { ok: true, transport: { balanced: 'latency', bonded: 'auto' } }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[0].params, { enabled: false, client: '', mode: 'balanced', profile: 'vps', transport: vm.reply.transport })
  assert.deepEqual(vm.config.transport, { balanced: 'latency', bonded: 'auto', redundant: 'latency' })
  assert.match(vm.text(), /Settings saved/)
  vm.actions['linkbond-transport']('tcp')
  vm.text()
  vm.actions.Cancel()
  assert.match(vm.text(), /Keeps queues short/)
  vm.actions['linkbond-transport']('speed')
  vm.text()
  vm.actions['linkbond-transport']('latency')
  assert.equal(vm.draft, null)
})

test('an older router RPC cannot silently discard transport edits', async t => {
  const vm = dashboard(t, { ...off, transport })
  vm.text()
  vm.actions['linkbond-transport']('speed')
  for (const reply of [{ ok: true }, { ok: true, transport: { redundant: 'tcp' } }]) {
    vm.reply = reply
    vm.text()
    await vm.actions.Apply()
    assert.match(vm.text(), /Transport settings were not saved.*Update LinkBond/)
    assert.equal(vm.draft.transportChanges.redundant, 'speed')
    assert.equal(vm.config.transport.redundant, 'tcp')
  }
  vm.nextConfig = { ...off }
  await vm.refresh()
  vm.text()
  assert.equal(vm.fields['linkbond-transport'], undefined)
  await vm.actions.Apply()
  assert.equal(vm.calls.length, 2)
  vm.actions.Cancel()
  vm.actions['linkbond-mode']('bonded')
  vm.text()
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[2].params, { enabled: false, client: '', mode: 'bonded', profile: 'vps' })
})

test('link edits survive polling, merge with saved links and reset to Primary', async t => {
  const vm = dashboard(t, { ...off, links: ['wan', 'secondwan'], priorities: { unplugged: 'never' } })
  assert.match(vm.text(), /Link priorities.*WAN.*Second WAN.*unplugged/)
  vm.actions['linkbond-priority-wan']('secondary')
  assert.match(vm.text(), /Helps when Primary/)
  vm.actions['linkbond-priority-wan']('primary')
  assert.equal(vm.draft, null)
  vm.text()
  vm.actions['linkbond-priority-secondwan']('backup')
  vm.nextConfig = { ...off, links: {}, priorities: { unplugged: 'never', modem_1: 'auto' } }
  await vm.refresh()
  assert.match(vm.text(), /Second WAN.*Takes over/)
  vm.actions['linkbond-priority-unplugged']('primary')
  vm.edit({ mode: 'balanced' })
  vm.text()
  vm.reply = { ok: true }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[0].params, { enabled: false, client: '', profile: 'vps', mode: 'balanced',
    priorities: { modem_1: 'auto', secondwan: 'backup' } })
  assert.equal(vm.draft, null)
  vm.text()
  vm.actions['linkbond-priority-modem_1']('primary')
  vm.text()
  vm.actions.Cancel()
  assert.equal(vm.draft, null)
  assert.equal(vm.calls.length, 1)
  assert.match(vm.text(), /Uses Secondary for modems/)
})

test('Auto SOCKS edits follow logical links across polling, unplugging, tab changes and cancel', async t => {
  const vm = dashboard(t, { ...off, links: ['wan'], hasAutoSocks: false, socksLinks: [] })
  const id = 'linkbond-socks-wan'
  assert.doesNotMatch(vm.text(), /Require Auto SOCKS/)
  vm.nextConfig = { ...vm.config, hasAutoSocks: true }
  await vm.refresh()
  vm.text()
  vm.tabs['Link priorities'].on.click()
  assert.match(vm.text(), /Require Auto SOCKS.*selected WAN.*saved port.*saved address.*gateway.*plugin is off.*never connects directly/)
  assert.equal(vm.checkboxes[id].attrs['aria-label'], 'Require Auto SOCKS on WAN')
  assert.equal(vm.checkboxes[id].domProps.checked, false)
  vm.actions[id](true)
  vm.text()
  vm.actions[id](false)
  assert.equal(vm.draft, null)
  vm.text()
  vm.actions[id](true)
  vm.tabs.General.on.click()
  vm.nextConfig = { ...vm.config, links: [], socksLinks: { unplugged: true } }
  await vm.refresh()
  vm.text()
  vm.tabs['Link priorities'].on.click()
  vm.text()
  assert.equal(vm.checkboxes[id].domProps.checked, true)
  assert.equal(vm.checkboxes['linkbond-socks-unplugged'].domProps.checked, true)
  vm.actions['linkbond-priority-wan']('secondary')
  vm.text()
  vm.reply = { ok: true, socksLinks: { wan: true, unplugged: true } }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[0].params, { enabled: false, client: '', profile: 'vps', mode: 'redundant',
    priorities: { wan: 'secondary' }, socksLinks: { wan: true, unplugged: true } })
  assert.equal(vm.draft, null)
  assert.match(vm.text(), /Settings saved/)
  vm.nextConfig = { ...vm.config, hasAutoSocks: false, socksLinks: { wan: true } }
  await vm.refresh()
  assert.match(vm.text(), /Reinstall Auto SOCKS/)
  assert.doesNotMatch(vm.text(), /Settings saved/)
  vm.actions[id](false)
  vm.text()
  vm.actions.Cancel()
  vm.text()
  assert.equal(vm.checkboxes[id].domProps.checked, true)
  vm.actions[id](false)
  vm.text()
  vm.reply = { ok: true, socksLinks: [] }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params.socksLinks, {})
  assert.equal(vm.draft, null)
  assert.doesNotMatch(vm.text(), /Require Auto SOCKS/)
})

test('Auto SOCKS changes require RPC support and an exact acknowledgement, including clears', async t => {
  const vm = dashboard(t, { ...off, links: ['wan'], hasAutoSocks: true, socksLinks: { wan: true } })
  vm.text()
  vm.actions['linkbond-socks-wan'](false)
  vm.text()
  vm.reply = { ok: true }
  await vm.actions.Apply()
  assert.match(vm.text(), /Auto SOCKS settings were not saved.*Update LinkBond/)
  assert.equal(vm.config.socksLinks.wan, true)
  assert.equal(vm.checkboxes['linkbond-socks-wan'].domProps.checked, false)
  vm.nextConfig = { ...off, links: ['wan'] }
  await vm.refresh()
  assert.doesNotMatch(vm.text(), /Require Auto SOCKS/)
  await vm.actions.Apply()
  assert.equal(vm.calls.length, 1)
  vm.actions.Cancel()
  vm.actions['linkbond-priority-wan']('backup')
  vm.text()
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params.priorities, { wan: 'backup' })
  assert.ok(!('socksLinks' in vm.calls[1].params))
})

test('VPN edits survive polling, save only changed fields and cancel independently of LAN scope', async t => {
  const vm = dashboard(t, { ...off, client: '192.0.2.10', links: ['wan'] })
  assert.match(vm.text(), /Router VPN clients.*Tailscale.*WireGuard.*If LinkBond disconnects/)
  assert.equal(vm.fields['linkbond-vpn-fallback'].disabled, true)
  const toggle = vm.switches[tailscale]
  assert.equal(toggle.attrs.role, 'switch')
  assert.equal(toggle.attrs['aria-checked'], 'false')
  assert.equal(toggle.attrs.tabindex, 0)
  let prevented = false
  toggle.nativeOn.keydown({ key: ' ', preventDefault() { prevented = true }, currentTarget: { click: () => toggle.on.input(true) } })
  assert.ok(prevented)
  vm.text()
  assert.equal(vm.fields['linkbond-vpn-fallback'].disabled, false)
  vm.switches[tailscale].on.input(false)
  assert.equal(vm.draft, null)
  vm.text()
  vm.switches[tailscale].on.input(true)
  vm.text()
  vm.actions['linkbond-vpn-fallback']('block')
  vm.nextConfig = { ...vm.config, wireguard: true }
  await vm.refresh()
  assert.match(vm.text(), /While LinkBond is on/)
  assert.equal(vm.switches[tailscale].attrs['aria-checked'], 'true')
  assert.equal(vm.switches[wireguard].props.value, true)
  vm.actions['linkbond-priority-wan']('secondary')
  vm.text()
  vm.reply = { ok: true, tailscale: true, vpnFallback: 'block' }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[0].params, { enabled: false, client: '192.0.2.10', profile: 'vps', mode: 'redundant',
    priorities: { wan: 'secondary' }, tailscale: true, vpnFallback: 'block' })
  assert.equal(vm.draft, null)
  vm.text()
  vm.switches[wireguard].on.input(false)
  vm.text()
  vm.actions.Cancel()
  vm.text()
  assert.equal(vm.switches[wireguard].props.value, true)
  assert.equal(vm.calls.length, 1)
  vm.switches[wireguard].on.input(false)
  vm.text()
  vm.reply = { ok: true, wireguard: false }
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params, { enabled: false, client: '192.0.2.10', profile: 'vps', mode: 'redundant', wireguard: false })
  assert.match(vm.text(), /Settings saved/)
  vm.nextConfig = { ...vm.config, wireguard: true }
  await vm.refresh()
  assert.doesNotMatch(vm.text(), /Settings saved/)
})

test('an older router RPC never silently accepts VPN changes', async t => {
  const vm = dashboard(t, { ...off })
  vm.text()
  vm.switches[wireguard].on.input(true)
  vm.text()
  vm.reply = { ok: true }
  await vm.actions.Apply()
  assert.match(vm.text(), /VPN settings were not saved.*Update LinkBond/)
  assert.equal(vm.config.wireguard, false)
  assert.equal(vm.switches[wireguard].props.value, true)
  vm.nextConfig = { ...off, tailscale: undefined, wireguard: undefined, vpnFallback: undefined }
  await vm.refresh()
  assert.match(vm.text(), /Update LinkBond/)
  assert.equal(vm.switches[wireguard], undefined)
  await vm.actions.Apply()
  assert.equal(vm.calls.length, 1)
  vm.actions.Cancel()
  vm.actions['linkbond-mode']('bonded')
  vm.text()
  await vm.actions.Apply()
  assert.deepEqual(vm.calls[1].params, { enabled: false, client: '', profile: 'vps', mode: 'bonded' })
})

test('polling changed VPN settings clears stale and pending connection tests', async t => {
  const vm = dashboard(t, { ...off, enabled: true, tailscale: true, status: { ...off.status, state: 'single', mode: 'redundant' } })
  let finish
  vm.reply = new Promise(resolve => { finish = resolve })
  const pending = vm.submit('test', true, vm.config)
  vm.text()
  assert.equal(vm.switches[wireguard].attrs['aria-disabled'], 'true')
  assert.equal(vm.switches[wireguard].attrs.tabindex, -1)
  assert.equal(vm.fields['linkbond-vpn-fallback'].disabled, true)
  vm.nextConfig = { ...vm.config, vpnFallback: 'block' }
  await vm.refresh()
  finish({ ok: true, message: 'Success' })
  await pending
  assert.equal(vm.result, '')
  vm.result = 'Test passed.'
  vm.nextConfig = { ...vm.config, tailscale: false }
  await vm.refresh()
  assert.equal(vm.result, '')
})

const wan = { ...totals, name: 'wan', device: 'eth0', online: true, priority: 'primary' }
const second = { ...wan, name: 'secondwan', device: 'eth1' }
const measured = { ok: true, bytesPerSecond: 1500000 }

function comparison(t, paths = [wan]) {
  const status = { ...off.status, ...totals, paths, state: paths.length === 1 ? 'single' : 'redundant', mode: 'redundant',
    since: 10, updated: 12, duplicates: 0, remoteDuplicates: 0 }
  const vm = dashboard(t, { ...off, enabled: true, status })
  vm.text()
  vm.actions['Speed test']()
  vm.text()
  return vm
}

test('speed test compares active links in order, then LinkBond, only after Start', async t => {
  const vm = comparison(t, [wan, second, { ...wan, device: 'eth2', standby: true },
    { ...wan, device: 'eth3', online: false }, { ...wan, device: 'eth4', priority: 'never' }])
  assert.match(vm.text(), /Test connection.*Speed test.*Each active link.*Start test.*directly, then LinkBond/)
  assert.match(vm.text(), /Each path uses four concurrent streams to Cloudflare.*6 GB total, plus tunnel overhead and extra copies/)
  assert.equal(vm.buttons['Speed test'].attrs['aria-expanded'], 'true')
  assert.equal(vm.calls.length, 0)
  vm.reply = measured
  const pending = vm.actions['Start test']()
  assert.match(vm.text(), /Stop.*1 of 6 · WAN download/)
  assert.equal(vm.calls.length, 1)
  assert.equal(vm.fields['linkbond-speed-device'].disabled, true)
  assert.equal(vm.buttons['Test connection'].props.disabled, true)
  await pending
  const phases = device => ['download', 'upload'].map(direction => ({
    method: 'speed', params: { device, direction, since: 10, profile: 'vps' }
  }))
  assert.deepEqual(vm.calls, [...phases('eth0'), ...phases('eth1'), ...phases('tunbond')])
  assert.match(vm.text(), /Test complete.*WAN 12.0 Mbps.*Second WAN 12.0 Mbps.*LinkBond 12.0 Mbps/)
  vm.actions['linkbond-speed-device']('eth1')
  assert.match(vm.text(), /Second WAN directly, then LinkBond.*4 GB/)
  assert.doesNotMatch(vm.text(), /12.0 Mbps/)
  await vm.actions['Start test']()
  assert.deepEqual(vm.calls.slice(6), [...phases('eth1'), ...phases('tunbond')])
})

test('speed bars compare Mbps and Gbps on the same scale in each direction', async t => {
  const vm = comparison(t)
  vm.reply = [500, 1234, 2500, 617].map(mbps => ({ ok: true, bytesPerSecond: mbps * 125000 }))
  await vm.actions['Start test']()
  assert.match(vm.text(), /WAN 500\.0 Mbps.*1\.234 Gbps.*LinkBond 2\.5 Gbps.*617\.0 Mbps/)
  assert.deepEqual(vm.barWidths, ['20%', '100%', '100%', '50%'])
})

test('Stop lets only the current measurement finish while polling continues', async t => {
  const vm = comparison(t)
  assert.equal(vm.fields['linkbond-speed-device'], undefined)
  let finish
  vm.reply = new Promise(resolve => { finish = resolve })
  const pending = vm.actions['Start test']()
  await vm.refresh()
  assert.match(vm.text(), /1 of 4 · WAN download/)
  vm.actions.Stop()
  assert.match(vm.text(), /Stopping after this measurement/)
  finish(measured)
  await pending
  assert.equal(vm.calls.length, 1)
  assert.match(vm.text(), /Start test.*Test stopped.*WAN 12.0 Mbps/)
  vm.actions['linkbond-mode']('bonded')
  vm.text()
  assert.equal(vm.buttons['Start test'].props.disabled, true)
})

test('a provider rate limit stops the comparison and keeps completed measurements', async t => {
  const vm = comparison(t)
  vm.reply = [measured, { ok: false, stop: true, keepResults: true, message: 'Try again later.' }]
  await vm.actions['Start test']()
  assert.equal(vm.calls.length, 2)
  assert.match(vm.text(), /Try again later.*WAN 12.0 Mbps/)
})

test('speed comparison shows measurement errors and stops on a rejected session or RPC failure', async t => {
  const vm = comparison(t)
  vm.reply = [{ ok: false, message: 'Timed out.' }, measured, { ok: true, bytesPerSecond: 0 }, { ok: true, bytesPerSecond: 12500 }]
  await vm.actions['Start test']()
  assert.match(vm.text(), /WAN Timed out.*12.0 Mbps.*LinkBond Failed.*0.1 Mbps/)
  vm.reply = [measured, { ok: false, stop: true, message: 'The connection changed.' }]
  await vm.actions['Start test']()
  assert.equal(vm.calls.length, 6)
  assert.match(vm.text(), /The connection changed/)
  assert.doesNotMatch(vm.text(), /12.0 Mbps/)
  vm.reply = Promise.reject(new Error('timeout'))
  await vm.actions['Start test']()
  assert.match(vm.text(), /Could not finish/)
  assert.equal(vm.buttons['Start test'].props.disabled, false)
})

test('a secondary link can help the tunnel under load without restarting the comparison', async t => {
  const standby = { ...second, priority: 'secondary', standby: true }
  const vm = comparison(t, [wan, standby])
  const poll = active => {
    const status = { ...vm.config.status, state: active ? 'redundant' : 'single', paths: [wan, { ...standby, standby: !active }] }
    vm.nextConfig = { ...vm.config, status }
    return vm.refresh()
  }
  await poll(false)
  let finish
  vm.reply = [measured, measured, new Promise(resolve => { finish = resolve }), measured]
  const pending = vm.actions['Start test']()
  await new Promise(resolve => setImmediate(resolve))
  assert.match(vm.text(), /3 of 4 · LinkBond download/)
  await poll(true)
  assert.match(vm.text(), /4 GB.*3 of 4/)
  finish(measured)
  await pending
  await poll(false)
  assert.match(vm.text(), /Test complete.*WAN 12.0 Mbps.*LinkBond 12.0 Mbps/)
  assert.deepEqual(vm.calls.map(call => call.params.device), ['eth0', 'eth0', 'tunbond', 'tunbond'])
})

test('speed results survive updated metrics and ISP names but expire on path changes and reconnects', async t => {
  const vm = comparison(t)
  const poll = path => {
    vm.nextConfig = { ...vm.config, status: { ...vm.config.status, paths: [path] } }
    return vm.refresh()
  }
  vm.reply = measured
  await vm.actions['Start test']()
  await poll({ ...wan, rxRate: 1500, isp: 'Example Fiber' })
  assert.match(vm.text(), /Test complete.*WAN Example Fiber 12.0 Mbps/)
  await poll({ ...wan, reconnects: 1 })
  assert.doesNotMatch(vm.text(), /Test complete|12.0 Mbps/)
  let finish
  vm.reply = new Promise(resolve => { finish = resolve })
  const pending = vm.actions['Start test']()
  await poll({ ...wan, reconnects: 1, device: 'eth1' })
  finish(measured)
  await pending
  assert.equal(vm.calls.length, 5)
  assert.doesNotMatch(vm.text(), /12.0 Mbps/)
  assert.match(vm.text(), /The connection changed/)
})

test('Auto SOCKS status and speed comparisons follow the actual path, including an offline proxy', async t => {
  const proxy = { ...wan, autoSocks: true, mptcp: true, isp: 'Example Mobile' }
  const vm = comparison(t, [proxy, { ...second, online: false, autoSocks: true, mptcp: true }])
  vm.config.hasAutoSocks = true
  vm.config.socksLinks = []
  const text = vm.text()
  assert.equal(vm.checkboxes['linkbond-socks-wan'].domProps.checked, false)
  assert.match(text, /WAN through Auto SOCKS, then LinkBond/)
  assert.match(text, /Primary · Auto SOCKS · Example Mobile.*Second WAN.*Offline.*Primary · Auto SOCKS/)
  assert.match(text, /Technical details.*Transport Auto SOCKS · TCP.*Transport Auto SOCKS · Offline/)
  assert.doesNotMatch(text, /MPTCP|TCP fallback/)
  vm.reply = measured
  const pending = vm.actions['Start test']()
  vm.text()
  assert.equal(vm.checkboxes['linkbond-socks-wan'].attrs.disabled, true)
  await pending
  assert.match(vm.text(), /Test complete/)
  vm.nextConfig = { ...vm.config, status: { ...vm.config.status, paths: [{ ...proxy, autoSocks: false }] } }
  await vm.refresh()
  assert.doesNotMatch(vm.text(), /Test complete|12.0 Mbps|Primary · Auto SOCKS/)
  assert.match(vm.text(), /Transport MPTCP/)
  vm.nextConfig = { ...vm.config, status: { ...vm.config.status, paths: [{ ...proxy, autoSocks: false, udp: true }] } }
  await vm.refresh()
  assert.match(vm.text(), /Transport UDP/)
})

test('live transport distinguishes saved mode, negotiated policy and TCP fallback from a draft', t => {
  const paths = [{ ...wan, transportPolicy: 'auto', udp: true, mptcp: true }, { ...second, transportPolicy: 'speed' }]
  const status = { ...off.status, ...totals, paths, state: 'redundant', mode: 'redundant', since: 1, updated: 2,
    duplicates: 0, remoteDuplicates: 0 }
  const vm = dashboard(t, { ...off, enabled: true, mode: 'balanced', transport: { ...transport, balanced: 'speed' }, status })
  assert.match(vm.text(), /Active mode Redundant Transport for Balanced UDP for speed.*Transport UDP Effective policy Auto.*Transport TCP fallback Effective policy UDP for speed/)
  vm.actions['linkbond-transport']('tcp')
  assert.match(vm.text(), /Transport TCP fallback.*Transport for Balanced.*Uses TCP for both.*reconnects affected links/)
  paths[0] = { ...wan, transportPolicy: 'tcp', autoSocks: true }
  paths[1] = { ...second, transportPolicy: 'tcp', mptcp: true }
  assert.match(vm.text(), /Auto SOCKS · TCP fallback Effective policy TCP only.*MPTCP \(TCP fallback\)/)
  vm.actions.Cancel()
  vm.config.mode = 'redundant'
  assert.match(vm.text(), /Auto SOCKS · TCP Effective policy TCP only.*Transport MPTCP Effective policy TCP only/)
  paths[1].mptcp = false
  assert.match(vm.text(), /Transport TCP Effective policy TCP only/)
  assert.doesNotMatch(vm.text(), /TCP fallback/)
})

test('single link status distinguishes standby, Never and path errors', t => {
  const error = 'Upgrade the LinkBond server to 1.5 or later for Secondary and Backup.'
  const paths = [
    { ...totals, name: 'wan', online: true, priority: 'primary', isp: 'Example Fiber', rtt: 31.2, jitter: 1, mos: 4.3 },
    { ...totals, name: 'modem_1', online: true, priority: 'auto', effectivePriority: 'secondary', standby: true, isp: 'Example Mobile' },
    { ...totals, name: 'secondwan', priority: 'backup', isp: 'Old ISP', error },
    { ...totals, name: 'tethering', priority: 'never' }
  ]
  const status = { ...off.status, ...totals, paths, state: 'single', mode: 'redundant', since: 1, updated: 2,
    duplicates: 0, remoteDuplicates: 0 }
  const vm = dashboard(t, { ...off, enabled: true, status })
  const text = vm.text()
  assert.match(text, /2 of 3 online.*WAN.*Primary · Example Fiber.*modem_1.*Standby.*Secondary · Example Mobile/)
  assert.match(text, /Example Fiber.*31.2 ms.*Quality 4.30.*modem_1.*Quality –.*Technical details/)
  assert.doesNotMatch(text, /Old ISP/)
  delete paths[0].isp
  assert.doesNotMatch(vm.text(), /Example Fiber|Primary ·/)
  assert.match(text, /Upgrade the LinkBond server.*Technical details/)
  assert.match(text, /Tethering.*Never.*Excluded from LinkBond/)
  assert.equal(text.match(/Retrying/g).length, 1)
  assert.ok(vm.actions['linkbond-priority-wan'])
})

test('a changed connection discards a pending test and old traffic samples', async t => {
  const vm = dashboard(t, { ...off, enabled: true, status: { ...off.status, state: 'redundant', since: 10, updated: 12 } })
  await vm.refresh()
  assert.equal(vm.history.length, 1)
  let finish
  vm.reply = new Promise(resolve => { finish = resolve })
  const pending = vm.submit('test', true, vm.config)
  vm.nextConfig = { ...vm.config, status: { state: 'error', message: 'Check the server.' } }
  await vm.refresh()
  finish({ ok: true, message: 'Success' })
  await pending
  assert.equal(vm.result, '')
  assert.equal(vm.history.length, 0)
  assert.match(vm.text(), /Check the server/)
  await vm.submit('toggle', false, vm.config)
  assert.deepEqual(vm.calls[1], { method: 'set_config', params: { enabled: false, mode: 'redundant', client: '' } })
})

function storedView(range = 'hour') {
  const n = 120, width = 30, now = 1800000000, start = (Math.floor(now / width) - n + 1) * width
  const fill = value => Array(n).fill(value)
  const online = fill(0), offline = fill(0), downs = fill(0), rtt = fill(null)
  for (let i = 100; i < n; i++) {
    if (i !== 110) [online[i], rtt[i]] = [30, 40 + i % 3]
  }
  ;[online[105], offline[105], downs[105]] = [28, 2, 1]
  return {
    range, start, width, updated: now, now: now + 1,
    tunnel: { time: { bonded: online.map((v, i) => v + offline[i]) }, rx: fill(3e7), tx: fill(3e6), peakRx: fill(2e6), peakTx: fill(2e5) },
    paths: [{ name: 'wan', online, degraded: fill(0), offline, downs, rtt, rttMin: rtt, rttMax: rtt, jitter: rtt, jitterMax: rtt,
      mos: fill(null), mosMin: fill(null), late: fill(null), rx: fill(0), tx: fill(0) }],
    events: [{ at: start + 105 * width + 10, kind: 'down', link: 'wan' }, { at: start + 105 * width + 12, kind: 'up', link: 'wan' }]
  }
}
const settle = () => new Promise(resolve => setImmediate(resolve))

test('longer ranges load stored history on selection and every 30 seconds while Minute stays live', async t => {
  const vm = comparison(t)
  await vm.refresh()
  assert.match(vm.text(), /Collecting traffic data/)
  assert.equal(vm.ranges.Minute.attrs['aria-pressed'], 'true')
  vm.reply = storedView()
  vm.ranges.Hour.on.click()
  assert.match(vm.text(), /Loading connection history/)
  await settle()
  assert.deepEqual(vm.calls, [{ method: 'history', params: { range: 'hour' } }])
  assert.equal(vm.ranges.Hour.attrs['aria-pressed'], 'true')
  assert.match(vm.text(), /Show.*Latency.*WAN 99\.6% online · 1 dropout/)
  vm.actions['linkbond-series']('traffic')
  assert.match(vm.text(), /Download.*Upload/)
  await vm.refresh()
  await settle()
  assert.equal(vm.calls.length, 1)
  vm.storedAt -= 30000
  await vm.refresh()
  await settle()
  assert.equal(vm.calls.length, 2)
  vm.ranges.Minute.on.click()
  await vm.refresh()
  assert.equal(vm.calls.length, 2)
  assert.doesNotMatch(vm.text(), /online · 1 dropout/)
  assert.match(vm.text(), /Collecting traffic data/)
})

test('an older router RPC without history keeps the live chart and explains the update', async t => {
  const vm = comparison(t)
  vm.reply = Promise.reject(new Error('Method not found'))
  vm.ranges.Day.on.click()
  await settle()
  assert.match(vm.text(), /Could not load connection history\. Update LinkBond on the router/)
  vm.reply = { error: 'Waiting for connection history from the LinkBond service.' }
  vm.ranges['7 days'].on.click()
  await settle()
  assert.match(vm.text(), /Waiting for connection history/)
  vm.reply = {}
  vm.ranges.Hour.on.click()
  await settle()
  assert.match(vm.text(), /Could not load connection history/)
  vm.ranges.Minute.on.click()
  assert.match(vm.text(), /Live traffic.*Download.*Upload/)
  assert.doesNotMatch(vm.text(), /connection history/)
})

test('a slow history reply for an earlier range does not replace the current range', async t => {
  const vm = comparison(t)
  let finish
  vm.reply = new Promise(resolve => { finish = resolve })
  vm.ranges.Hour.on.click()
  vm.text()
  vm.reply = storedView('day')
  vm.ranges.Day.on.click()
  await settle()
  finish(storedView('hour'))
  await settle()
  assert.equal(vm.stored.range, 'day')
  assert.match(vm.text(), /WAN 99\.6% online/)
})

test('stored history draws gaps as no data and keeps a two second dropout visible', async t => {
  const vm = comparison(t)
  vm.reply = storedView()
  vm.ranges.Hour.on.click()
  await settle()
  vm.text()
  const key = name => vm.slider.on.keydown({ key: name, preventDefault() {} })
  key('End')
  vm.text()
  assert.equal(vm.lines[0].match(/M/g).length, 2)
  const lane = vm.rects.filter(r => r.width !== 600)
  const rails = lane.filter(r => r.fill === '#0b9974')
  const drop = lane.filter(r => r.fill === '#d34350')
  assert.equal(rails.length, 2)
  assert.equal(drop.length, 1)
  assert.ok(Number(drop[0].height) > 2 && Number(drop[0].height) < 4)
  for (let i = 0; i < 14; i++) {
    vm.text()
    key('ArrowLeft')
  }
  assert.match(vm.text(), /WAN +Online 28 s, Offline 2 s, 1 dropout · 40 ms average \(40–40 ms\).*Events .+ WAN down, .+ WAN up/)
  assert.match(vm.slider.attrs['aria-valuetext'], /WAN: Online 28 s, Offline 2 s, 1 dropout/)
  for (let i = 0; i < 5; i++) {
    vm.text()
    key('ArrowRight')
  }
  assert.match(vm.text(), /LinkBond +No data +WAN +No data/)
  vm.slider.on.blur()
  assert.match(vm.text(), /Online.*Degraded.*Offline.*No data.*Up.*Down/)
})
