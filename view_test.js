const assert = require('node:assert/strict')
const test = require('node:test')
const view = require('./view.js')

const code = 'LB1-' + 'a0_-'.repeat(12)
const tailscale = 'Route Tailscale over LinkBond'
const wireguard = 'Route GL.iNet WireGuard clients over LinkBond'
const fresh = { enabled: false, client: '', mode: 'redundant', profile: 'vps', paired: false, status: { state: 'off' },
  tailscale: false, wireguard: false, vpnFallback: 'wan' }
const off = { ...fresh, paired: true, status: { state: 'off', profile: 'vps', servers: { vps: 'My server' } } }

function dashboard(t, config = fresh) {
  const vm = {
    ...view.data(), ...view.methods,
    $refs: { label: { value: '', focus() {} }, code: { value: code, focus() {} } },
    $nextTick: fn => fn(),
    config, calls: [], reply: {},
    request(method, params) {
      if (method === 'get_config') return Promise.resolve(this.nextConfig || this.config)
      this.calls.push({ method, params })
      return Promise.resolve(this.reply)
    },
    text() {
      this.actions = {}
      this.switches = {}
      this.fields = {}
      this.tabs = {}
      this.panels = {}
      return view.render.call(this, (tag, data, children) => {
        if (tag === 'style') return ''
        if (data?.attrs?.role === 'tab') this.tabs[children] = data
        if (data?.attrs?.role === 'tabpanel') this.panels[data.attrs.id] = data.attrs
        if (tag === 'gl-switch') this.switches[data.attrs['aria-label']] = data
        if (tag === 'select') {
          this.fields[data.attrs.id] = data.attrs
          this.actions[data.attrs.id] = value => data.on.change({ target: { value } })
        }
        if (tag === 'gl-button') this.actions[children] = data.on.click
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
  vm.config = { ...off, devices: [{ name: 'Laptop', ip: '192.0.2.20' }] }
  await vm.refresh()
  assert.match(vm.text(), /Turn on LinkBond/)
  vm.edit({ single: true })
  assert.match(vm.text(), /Laptop/)
  vm.config.devices = {}
  assert.match(vm.text(), /Device IPv4 address/)
  await vm.submit('toggle', true, vm.draft)
  assert.equal(vm.calls.length, 1)
  vm.edit({ client: ' 192.0.2.20 ' })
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
  vm.actions['linkbond-scope']('one')
  vm.tabs.General.on.keydown({ key: 'ArrowLeft', preventDefault() {} })
  active('Router VPN clients')
  vm.tabs['Link priorities'].on.click()
  active('Link priorities')
  vm.actions['linkbond-priority-wan']('backup')
  await vm.refresh()
  active('Link priorities')
  await vm.actions.Apply()
  active('General')
  assert.match(vm.text(), /Choose a device or enter its IPv4 address/)
  assert.equal(vm.draft.priorityChanges.wan, 'backup')
  assert.equal(vm.calls.length, 0)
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

test('single link status distinguishes standby, Never and path errors', t => {
  const totals = { tx: 0, rx: 0, txRate: 0, rxRate: 0, drops: 0, reconnects: 0 }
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
