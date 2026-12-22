const modes = { balanced: 'Balanced (Auto)', bonded: 'Bonded (Max Speed)', redundant: 'Redundant' }
const modeHelp = {
  balanced: 'Shares traffic across connections and sends extra copies when quality drops.',
  bonded: 'Splits traffic across connections to favor speed.',
  redundant: 'Uses more data to send a copy over each active connection for reliability.'
}
const transports = { auto: 'Auto', tcp: 'TCP only', speed: 'UDP for speed', latency: 'UDP for low latency' }
const transportLabel = mode => 'Transport for ' + modes[mode].split(' ')[0]
const transportHelp = {
  auto: 'Uses UDP when available and falls back to TCP, including on Auto SOCKS links.',
  tcp: 'Uses TCP for both downloads and uploads, even when UDP is available.',
  speed: 'Allows longer queues on mobile links and falls back to TCP if UDP is unavailable.',
  latency: 'Keeps queues short to reduce delay and falls back to TCP if UDP is unavailable.'
}
const transportSaveError = 'Transport settings were not saved. Update LinkBond on the router and reload this page.'
const priorities = { primary: 'Primary', auto: 'Automatic', secondary: 'Secondary', backup: 'Backup', never: 'Never' }
const priorityHelp = {
  auto: 'Uses Secondary for modems and tethering, Primary for other links.',
  secondary: 'Helps when Primary links slow down or fail.',
  backup: 'Takes over only when no Primary or Secondary link works.',
  never: 'LinkBond skips this link and sends no heartbeats.'
}
const vpnFallbacks = { wan: 'Use normal WAN', block: 'Block selected VPNs' }
const vpnSaveError = 'VPN settings were not saved. Update LinkBond on the router and reload this page.'
const socksSaveError = 'Auto SOCKS settings were not saved. Update LinkBond on the router and reload this page.'
const clientsSaveError = 'Device settings were not saved. Update LinkBond on the router and reload this page.'
const maxClients = 64
const savedNotice = 'Settings saved.'
const linkNames = Object.assign(Object.create(null), { wan: 'WAN', secondwan: 'Second WAN', wwan: 'Wi-Fi repeater', tethering: 'Tethering' })
const linkName = name => linkNames[name] || name
const online = ['single', 'redundant', 'bonded']
const colors = { rx: '#4871ed', tx: '#dc781a', good: '#0b9974', waiting: '#be801b', bad: '#d34350' }
const ranges = { minute: 'Minute', hour: 'Hour', day: 'Day', week: '7 days' }
const rangeTitles = { hour: 'the last hour', day: 'the last day', week: 'the last 7 days' }
const seriesChoices = { rtt: 'Latency', jitter: 'Jitter', mos: 'Voice quality', late: 'Late heartbeats', traffic: 'Throughput' }
const historyError = 'Could not load connection history. Update LinkBond on the router if this continues.'
const lineColors = ['#7b4fd8', '#0f8a8f', '#c2408a', '#6b7a1f', '#a0522d', '#5f6f86', '#4871ed', '#dc781a']
const lineDashes = [null, '6 4', '2 3', '9 3 2 3']
const laneStates = { online: ['Online', colors.good], degraded: ['Degraded', colors.waiting], offline: ['Offline', colors.bad] }
const events = {
  up: ['▲', 'up', colors.good], down: ['▼', 'down', colors.bad], reconnect: ['↻', 'reconnected', colors.waiting],
  start: ['●', 'LinkBond started'], mode: ['◆', 'Mode changed'], server: ['■', 'Server changed']
}
const tunnelStates = { bonded: 'Bonded', redundant: 'Redundant', single: 'One link', waiting: 'Waiting for a WAN', off: 'Off or paused' }
const icons = {
  wan: 'M3 5h18v13h-6v2H9v-2H3z M7 6v4m3-4v4m4-4v4m3-4v4',
  tethering: 'M6 4q0-2 2-2h8q2 0 2 2v16q0 2-2 2H8q-2 0-2-2z M11 18h2',
  wwan: 'M2 8q10-9 20 0 M5.5 12q6.5-6 13 0 M9 16q3-3 6 0 M12 20v-.5',
  modem: 'M4 19v-3m5 3v-7m5 7V8m5 11V4',
  rx: 'M12 4v16m-7-7 7 7 7-7', tx: 'M12 20V4m-7 7 7-7 7 7',
  delay: 'M2 12h5l3-8 4 16 3-8h5'
}
const css = `
.lb { --lb-muted:var(--text-subtitle); color:var(--text-regular); line-height:1.5; overflow-wrap:anywhere; font-variant-numeric:tabular-nums }
.lb [hidden] { display:none }
.lb .lb-icon { width:18px; height:18px; vertical-align:-4px; margin-right:6px; flex-shrink:0 }
.lb .lb-status { flex:1 1 260px; min-width:0 }
.lb .lb-status .lb-large { padding-inline-start:18px; text-indent:-18px }
.lb .lb-status .lb-note { margin-inline-start:18px }
.lb .lb-actions > .lb-row { gap:10px }
.lb .lb-actions > .lb-tests + .lb-row { border-inline-start:1px solid var(--divider); padding-inline-start:20px }
.lb .lb-compare .lb-field { display:flex; flex-wrap:wrap; align-items:center; gap:6px 16px }
.lb .lb-compare .lb-field label { margin:0 }
.lb .lb-compare .el-input { width:auto; max-width:100% }
.lb .lb-results { width:100%; table-layout:fixed; border-collapse:collapse; margin-top:8px }
.lb .lb-results tr > * { text-align:start; padding:6px 0; vertical-align:top }
.lb .lb-results tr > * + * { padding-inline-start:16px }
.lb .lb-results thead, .lb .lb-results tbody th { color:var(--lb-muted) }
.lb .lb-results tbody tr:last-child > * { border-top:1px solid var(--divider); font-weight:600; color:var(--text-title); padding-top:10px }
.lb .lb-isp { font-size:12px; font-weight:400; white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
.lb .lb-track { background:var(--divider); margin-top:4px }
.lb .lb-track, .lb .lb-track > div { height:5px; border-radius:3px }
.lb .lb-tabs { display:flex; gap:24px; margin:8px 0 20px; border-bottom:1px solid var(--divider) }
.lb .lb-tab { font:inherit; color:var(--lb-muted); background:none; border:0; border-bottom:3px solid transparent; padding:10px 0; margin-bottom:-1px; min-height:44px; cursor:pointer }
.lb .lb-tab:hover { color:var(--text-title); border-color:var(--divider) }
.lb .lb-tab[aria-selected=true] { color:var(--text-nav); font-weight:600; border-color:var(--primary) }
.lb .lb-save { justify-content:flex-end }
.lb .lb-save .lb-muted { margin-right:auto }
.lb .lb-save .lb-button { min-width:94px }
.lb .lb-link strong { font-size:16px; font-weight:600 }
.lb .lb-link .lb-muted { font-size:13px }
.lb .lb-link .lb-icon { color:var(--text-nav) }
.lb .lb-link .lb-stats { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:8px; margin-top:12px }
.lb .lb-stat { font-weight:600 }
.lb .lb-stat .lb-icon { width:15px; height:15px; margin-right:3px; vertical-align:-2px }
.lb .lb-stat small { font-size:12px; font-weight:400 }
.lb .lb-direction { display:flex; align-items:center; font-weight:600 }
.lb .lb-rates .lb-muted { font-size:13px }
.lb .lb-rates > div + div { padding-inline-start:20px; border-inline-start:1px solid var(--divider) }
.lb .lb-empty { display:grid; place-items:center; height:172px; color:var(--lb-muted) }
.lb .lb-chart .lb-header .lb-muted, .lb .lb-links > .lb-header .lb-muted { font-size:13px }
.lb .lb-chart .lb-header, .lb .lb-links .lb-header { gap:4px 12px }
.lb .lb-card { margin-top:12px }
.lb .lb-row, .lb .lb-header { display:flex; align-items:center; flex-wrap:wrap; gap:10px 16px }
.lb .lb-header { justify-content:space-between }
.lb .lb-actions, .lb .lb-actions > .lb-row { margin-left:auto }
.lb .lb-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,220px),1fr)); gap:16px 24px }
.lb .lb-split { display:flex; gap:24px 36px; flex-wrap:wrap }
.lb .lb-split > * { flex:1 1 300px; min-width:0 }
.lb .lb-split > .lb-chart { flex:1.5 1 360px }
.lb .lb-split > .lb-links { flex-basis:340px }
.lb .lb-priority { display:flex; flex-direction:column }
.lb .lb-socks { display:flex; align-items:center; gap:8px; margin-top:auto; min-height:40px; cursor:pointer }
.lb .lb-socks input { width:16px; height:16px; margin:0; accent-color:var(--primary) }
.lb .lb-vpns .lb-header { min-height:36px; flex-wrap:nowrap }
.lb .lb-vpns .lb-row { flex-shrink:0 }
.lb .lb-rule { border-top:1px solid var(--divider); padding-top:16px; margin-top:16px }
.lb .lb-gap { margin-top:16px }
.lb .lb-note { margin-top:5px; color:var(--lb-muted); font-size:13px }
.lb .lb-muted { color:var(--lb-muted) }
.lb .lb-title { margin:0; font-weight:600; font-size:17px; line-height:1.4; color:var(--text-title) }
.lb .lb-large { font-size:21px }
.lb .lb-dot { display:inline-block; width:8px; height:8px; border-radius:50%; margin-right:7px; vertical-align:1px }
.lb .lb-large .lb-dot { width:10px; height:10px; margin-right:8px; vertical-align:3px }
.lb .lb-speed { font-size:30px; font-weight:600; line-height:1.35; color:var(--text-title) }
.lb .lb-speed small { font-size:15px; font-weight:500 }
.lb .lb-rates { display:grid; grid-template-columns:1fr 1fr; margin:18px 0 20px }
.lb .lb-plot { display:grid; grid-template-columns:auto minmax(0,1fr); gap:0 12px; font-size:12px; color:var(--lb-muted) }
.lb .lb-plot svg { width:100%; height:136px; margin:9px 0; overflow:visible; display:block; cursor:crosshair; touch-action:pan-y }
.lb .lb-plot .lb-header { grid-column:2; gap:2px 8px }
.lb .lb-range { display:flex; width:fit-content; max-width:100%; margin-bottom:12px; border:1px solid var(--divider); border-radius:6px; overflow:hidden }
.lb .lb-range button { flex:1; font:inherit; font-size:13px; color:inherit; background:none; border:0; padding:4px 14px; min-height:34px; cursor:pointer; white-space:nowrap }
.lb .lb-range button + button { border-inline-start:1px solid var(--divider) }
.lb .lb-range button:hover { color:var(--text-title); background:rgba(103,126,180,.1) }
.lb .lb-range [aria-pressed=true], .lb .lb-range [aria-pressed=true]:hover { background:#315ac9; color:white; font-weight:600 }
.lb .lb-card .lb-range button:focus-visible { outline-offset:-3px }
.lb .lb-history > .lb-header { align-items:flex-end; margin-bottom:4px }
.lb .lb-history .lb-field { flex:0 1 190px }
.lb .lb-legend { display:flex; flex-wrap:wrap; gap:2px 14px; font-size:12px; color:var(--lb-muted) }
.lb .lb-legend svg, .lb .lb-plot .lb-legend svg { display:inline; width:20px; height:10px; margin:0 5px 0 0; vertical-align:-1px; overflow:visible; cursor:auto }
.lb .lb-legend b { font-weight:400; margin-right:4px }
.lb .lb-yaxis { display:flex; flex-direction:column; justify-content:space-between; text-align:right; height:154px }
.lb .lb-axis, .lb .lb-marks { position:relative; height:18px; line-height:18px; white-space:nowrap }
.lb .lb-axis span, .lb .lb-marks span { position:absolute; transform:translateX(-50%) }
.lb .lb-axis .lb-first { transform:none }
.lb .lb-axis .lb-last { transform:translateX(-100%) }
.lb .lb-marks { margin-top:4px; font-size:10px }
.lb .lb-lane { margin-top:8px }
.lb .lb-lane .lb-header { justify-content:flex-start; gap:0 8px; font-size:13px }
.lb .lb-lane strong { color:var(--text-title); font-weight:600 }
.lb .lb-plot svg.lb-bar { height:18px; margin:2px 0 0 }
.lb .lb-readout { grid-column:2; margin-top:12px; font-size:13px; color:var(--text-regular) }
.lb .lb-readout > div + div { margin-top:4px }
.lb .lb-readout strong { color:var(--text-title); font-weight:600 }
.lb .lb-button { min-height:38px; margin:0 }
.lb .lb-field { min-width:0 }
.lb .lb-field label { display:block; margin:0 0 6px; font-weight:600; color:inherit }
.lb .lb-field .el-input__inner { width:100%; min-width:0; height:40px; appearance:auto; padding:0 10px; font-family:inherit; font-size:14px }
.lb .lb-steps { display:flex; align-items:center; justify-content:space-between; max-width:700px; margin:0 auto; padding:0; list-style:none; gap:12px }
.lb .lb-steps li { display:flex; gap:8px; align-items:center; color:var(--text-weak) }
.lb .lb-steps li + li { flex:1 }
.lb .lb-steps li + li::before { content:''; flex:1; border-top:1px solid var(--divider); margin-right:4px }
.lb .lb-steps b { display:grid; place-items:center; box-sizing:border-box; width:28px; height:28px; flex-shrink:0; border-radius:50%; border:1px solid currentColor }
.lb .lb-steps [aria-current] { font-weight:600; color:inherit }
.lb .lb-steps [aria-current] b { border:0; background:#315ac9; color:white }
.lb .lb-command { display:block; padding:12px 14px; margin:12px 0; background:rgba(103,126,180,.1); border-radius:5px; color:inherit; user-select:all; font-size:14px }
.lb .lb-alert { font-weight:600; margin-top:12px }
.lb summary { cursor:pointer; color:var(--text-nav); width:fit-content; font-weight:600; padding-block:5px }
.lb .lb-details { padding-top:10px; margin-top:18px }
.lb .lb-details .lb-header { margin-top:6px }
.lb .lb-details strong { color:var(--text-title) }
.lb .lb-details .lb-grid { margin-bottom:8px }
.lb .lb-card :focus-visible { outline:3px solid #527bd6; outline-offset:3px }
@media(max-width:640px) {
  .lb .lb-title { font-size:16px }
  .lb .lb-large { font-size:18px }
  .lb .lb-speed { font-size:24px }
  .lb .lb-speed small { font-size:13px }
  .lb .lb-tabs { gap:14px; justify-content:space-between; margin-bottom:16px }
  .lb .lb-tab { font-size:13px }
  .lb .lb-link .lb-header strong { font-size:15px }
  .lb .lb-save .lb-muted { flex-basis:100% }
  .lb .lb-save .lb-button { flex:1; min-width:0 }
  .lb .lb-connection { display:grid; grid-template-columns:minmax(0,1fr) auto }
  .lb .lb-connection .lb-actions { display:contents }
  .lb .lb-actions > .lb-tests { grid-column:1/-1; margin:0 }
  .lb .lb-actions > .lb-tests + .lb-row { grid-area:1/2; border:0; padding:0 }
  .lb .lb-tests .lb-button { flex:1; padding-inline:6px }
  .lb .lb-compare .lb-field { flex:1 1 130px }
  .lb .lb-compare .lb-header { align-items:flex-end; gap:8px }
  .lb .lb-results { font-size:13px }
  .lb .lb-results tr > * + * { padding-inline-start:6px }
  .lb .lb-rates > div + div { padding-inline-start:12px }
  .lb .lb-link .lb-stats { gap:4px }
  .lb .lb-link .lb-stats .lb-muted { font-size:12px }
  .lb .lb-stat { font-size:13px }
  .lb .lb-plot svg { height:108px }
  .lb .lb-yaxis { height:126px }
  .lb .lb-axis .lb-minor { display:none }
  .lb .lb-readout, .lb .lb-history .lb-legend { grid-column:1/-1 }
  .lb .lb-range button { min-height:44px; padding-inline:6px }
  .lb .lb-range { width:100% }
  .lb .lb-history .lb-field { flex-basis:100% }
  .lb .lb-empty { height:144px }
  .lb .lb-button, .lb .lb-field .el-input__inner, .lb .lb-socks, .lb .lb-vpns .lb-header { min-height:44px }
  .lb .lb-field .el-input__inner { font-size:16px }
  .lb .lb-steps { align-items:flex-start; gap:4px; font-size:13px }
  .lb .lb-steps li { flex:1; flex-direction:column; text-align:center; gap:6px }
  .lb .lb-steps li + li::before { display:none }
  .lb .lb-plot .lb-sample { grid-column:1/-1 }
  .lb .lb-actions { flex:1 1 100%; justify-content:space-between }
  .lb .lb-actions > .lb-row:only-child { margin-left:0 }
  .lb .lb-status { flex-basis:100% }
}
@media(max-width:360px) {
  .lb .lb-save .lb-button { padding-inline:8px }
  .lb .lb-tab { font-size:12px }
  .lb .lb-tabs { gap:8px }
  .lb .lb-speed { font-size:21px }
}
`

// The router encodes an empty list as an object.
const entriesOf = value => Array.isArray(value) ? value : value && typeof value === 'object' ? [] : null
const supportsClients = config => entriesOf(config.clients) !== null

// Routers without the list send one address in client.
function savedClients(config) {
  return entriesOf(config.clients) || config.client.split(' ').filter(Boolean)
}

function saved(config) {
  const { mode, profile } = config
  const clients = savedClients(config).join(' ')
  return { scoped: !!clients, clients, mode, profile, transportChanges: null, priorityChanges: null, socksChanges: null, vpnChanges: null }
}

const clientList = settings => settings.clients ? settings.clients.split(' ') : []

function ipv4(text) {
  const parts = text.split('.')
  if (parts.length !== 4 || !parts.every(part => /^(0|[1-9][0-9]{0,2})$/.test(part) && +part < 256)) return null
  return parts.reduce((value, part) => value * 256 + +part, 0)
}

function clientRange(entry) {
  const [address, bits, extra] = entry.split('/')
  const first = ipv4(address)
  const prefix = bits === undefined ? 32 : /^[1-9][0-9]?$/.test(bits) ? +bits : 0
  if (first === null || extra !== undefined || !prefix || prefix > 32) return null
  const size = 2 ** (32 - prefix)
  const network = [24, 16, 8, 0].map(shift => Math.floor((first - first % size) / 2 ** shift) % 256).join('.') + '/' + prefix
  return { entry: prefix === 32 ? address : entry, first, last: first + size - 1, network, aligned: first % size === 0 }
}

function newClient(text, clients, networks) {
  const range = clientRange(text)
  if (!range) return { error: 'Enter an IPv4 address or a network such as 192.168.8.64/26.' }
  if (!range.aligned) return { error: text + ' is not a network address. Use ' + range.network + '.' }
  const lans = networks.map(clientRange).filter(Boolean)
  const host = range.first === range.last
  if (lans.length && !lans.some(lan => range.first >= lan.first && range.last <= lan.last &&
      !(host && (range.first === lan.first || range.first === lan.last)))) {
    return { error: range.entry + ' is not a device or network on the main LAN.' }
  }
  const other = clients.map(clientRange).find(r => r && r.first <= range.last && range.first <= r.last)
  if (other) return { error: other.entry === range.entry ? range.entry + ' is already selected.' : range.entry + ' overlaps ' + other.entry + '.' }
  if (clients.length >= maxClients) return { error: 'Choose up to ' + maxClients + ' devices and networks.' }
  return { entry: range.entry }
}

function canEditProfile(config, profile) {
  const s = config.status
  return config.canEditProfile === true && config.paired === true && !config.setupError && !config.enabled && s.state === 'off' &&
    s.servers && typeof s.servers[profile] === 'string' && s.serverAddresses && typeof s.serverAddresses[profile] === 'string'
}

function supportsTransport(config) {
  return config.transport && Object.keys(modes).every(mode => transports[config.transport[mode]])
}

function supportsSocks(config) {
  return typeof config.hasAutoSocks === 'boolean' && !!config.socksLinks && typeof config.socksLinks === 'object'
}

function supportsVPN(config) {
  return typeof config.tailscale === 'boolean' && typeof config.wireguard === 'boolean' &&
    (config.vpnFallback === 'wan' || config.vpnFallback === 'block')
}

function changedFields(edits, name, value, current) {
  const changes = { ...edits, [name]: value }
  if (value === current) delete changes[name]
  return Object.keys(changes).length ? changes : null
}

function sameLinks(a, b) {
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object') return a === b
  const names = Object.keys(a)
  return names.length === Object.keys(b).length && names.every(name => a[name] === b[name])
}

function editedLinks(current, edits, reset) {
  const links = { ...current }
  for (const [name, value] of Object.entries(edits)) {
    if (value === reset) delete links[name]
    else links[name] = value
  }
  return links
}

function connection({ enabled, profile, mode, status: s }) {
  if (s.state === 'error') return 'error'
  if (!enabled) return s.state === 'off' ? 'off' : 'stopping'
  if (s.profile !== profile) return 'reconnecting'
  if (s.state === 'off') return 'connecting'
  if (online.includes(s.state) && mode !== 'balanced' && s.mode !== mode) return 'switching'
  return s.state
}

function format(value, units) {
  let i = 0
  while (value >= 1000 && i < units.length - 1) { value /= 1000; i++ }
  return Number(value.toFixed(i && value < 100 ? 1 : 0)) + ' ' + units[i]
}
const rate = bytes => format(bytes * 8, ['bps', 'Kbps', 'Mbps', 'Gbps'])
const total = bytes => format(bytes, ['B', 'KB', 'MB', 'GB', 'TB'])
const list = value => Array.isArray(value) ? value : []
const number = value => typeof value === 'number' && isFinite(value) ? value : null
const ms = value => (value < 10 ? Number(value.toFixed(1)) : Math.round(value)) + ' ms'
const clock = (time, seconds) => new Date(time * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: seconds ? '2-digit' : undefined })
const weekday = time => new Date(time * 1000).toLocaleDateString([], { weekday: 'short', day: 'numeric' })
const dropouts = count => count === 1 ? '1 dropout' : count + ' dropouts'
const muted = (h, text) => h('span', { class: 'lb-muted' }, text)
const dot = (h, color) => h('span', { class: 'lb-dot', style: { background: color } })

function icon(h, name, color) {
  return h('svg', {
    class: 'lb-icon', attrs: { viewBox: '0 0 24 24', fill: 'none', stroke: color || 'currentColor', 'stroke-width': 2,
      'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': true }
  }, [h('path', { attrs: { d: icons[name] } })])
}

function speedValue(h, bytes) {
  const [value, unit] = rate(bytes).split(' ')
  return [value + ' ', h('small', unit)]
}

function speedPaths(status) {
  if (!Array.isArray(status.paths)) return []
  return status.paths.filter(p => p.device && p.online && p.priority !== 'never')
}

function sameSpeedPaths(a, b) {
  const paths = speedPaths(a), previous = speedPaths(b)
  return paths.length === previous.length && paths.every((p, i) => {
    const old = previous[i]
    return p.device === old.device && p.name === old.name && p.priority === old.priority &&
      p.reconnects === old.reconnects && !!p.autoSocks === !!old.autoSocks
  })
}

function speedTable(h, rows, paths) {
  const column = (direction, color) => {
    const peak = Math.max(...rows.map(row => typeof row[direction] === 'number' ? row[direction] : 0))
    return row => {
      const value = row[direction]
      if (typeof value !== 'number') return h('td', [muted(h, value || '–')])
      const mbps = value * 8 / 1000000
      const label = mbps >= 1000 ? Number((mbps / 1000).toFixed(3)) + ' Gbps' :
        (mbps < 0.1 ? '<0.1' : mbps.toFixed(1)) + ' Mbps'
      return h('td', [label,
        h('div', { class: 'lb-track' }, [h('div', { style: { width: 100 * value / peak + '%', background: color } })])])
    }
  }
  const download = column('download', colors.rx)
  const upload = column('upload', colors.tx)
  return h('table', { class: 'lb-results', attrs: { 'aria-label': 'Speed comparison' } }, [
    h('thead', [h('tr', ['Path', 'Download', 'Upload'].map(title => h('th', { attrs: { scope: 'col' } }, title)))]),
    h('tbody', rows.map(row => {
      const path = paths.find(p => p.device === row.device)
      const name = path && path.isp ? [row.name, h('div', { class: 'lb-isp', attrs: { title: path.isp } }, path.isp)] : row.name
      return h('tr', { key: row.device }, [h('th', { attrs: { scope: 'row' } }, name), download(row), upload(row)])
    }))
  ])
}

function timeSpan(seconds) {
  const s = Math.round(seconds), minutes = Math.floor(s / 60) % 60
  if (s < 60) return s + ' s'
  if (s < 3600) return minutes + ' min' + (s % 60 ? ' ' + s % 60 + ' s' : '')
  return Math.floor(s / 3600) + ' h' + (minutes ? ' ' + minutes + ' min' : '')
}

function niceMax(value) {
  const step = 10 ** Math.floor(Math.log10(value))
  return Math.ceil(value / step) * step
}

function linePath(points) {
  return points.map((p, i) => {
    if (!p) return ''
    const joined = i > 0 && points[i - 1]
    return (joined ? 'L' : 'M') + p.join(',') + (joined || points[i + 1] ? '' : 'h0')
  }).join('')
}

function bandPath(tops, bottoms) {
  let d = ''
  tops.forEach((top, i) => {
    if (!top || (i > 0 && tops[i - 1])) return
    let j = i
    while (tops[j + 1]) j++
    if (j > i) d += 'M' + [...tops.slice(i, j + 1), ...bottoms.slice(i, j + 1).reverse()].map(p => p.join(',')).join('L') + 'Z'
  })
  return d
}

function historySeries(key, data, paths) {
  if (key === 'traffic') {
    const time = data.tunnel.time && typeof data.tunnel.time === 'object' ? Object.values(data.tunnel.time) : []
    const seconds = i => time.reduce((sum, values) => sum + (number(list(values)[i]) || 0), 0)
    return [['rx', 'Download', 'peakRx', null], ['tx', 'Upload', 'peakTx', '5 4']].map(([field, name, peak, dash]) => {
      const value = i => seconds(i) > 0 ? (number(list(data.tunnel[field])[i]) || 0) / seconds(i) : null
      return { name, color: colors[field], dash, value, low: value, high: i => seconds(i) > 0 ? number(list(data.tunnel[peak])[i]) : null }
    })
  }
  const [field, low, high] = { rtt: ['rtt', 'rtt', 'rttMax'], jitter: ['jitter', 'jitter', 'jitterMax'],
    mos: ['mos', 'mosMin', 'mos'], late: ['late'] }[key]
  const read = (p, name) => i => number(list(p[name])[i])
  return paths.map((p, index) => ({
    name: linkName(p.name), color: lineColors[index % lineColors.length], dash: lineDashes[index % lineDashes.length],
    value: read(p, field), low: low && read(p, low), high: high && read(p, high)
  }))
}

function timeTicks(range, from, end) {
  const minutes = { hour: 10, day: 240, week: 1440 }[range]
  const date = new Date(from * 1000)
  date.setHours(0, Math.ceil((date.getHours() * 60 + date.getMinutes() + date.getSeconds() / 60) / minutes) * minutes, 0, 0)
  const ticks = []
  while (date.getTime() <= end * 1000) {
    ticks.push(date.getTime() / 1000)
    if (range === 'week') date.setDate(date.getDate() + 1)
    else date.setMinutes(date.getMinutes() + minutes)
  }
  return ticks
}

function button(h, label, click, disabled, primary, loading, attrs) {
  return h('gl-button', {
    key: label, class: 'lb-button', attrs, props: { type: primary ? 'primary' : 'default', disabled, loading }, on: { click }
  }, label)
}

function switchControl(h, label, value, change, disabled) {
  return h('div', { class: 'lb-row' }, [value ? 'On' : 'Off', h('gl-switch', {
    props: { size: 'small', value, disabled },
    attrs: { role: 'switch', 'aria-label': label, 'aria-checked': String(value), 'aria-disabled': String(disabled), tabindex: disabled ? -1 : 0 },
    on: { input: change }, nativeOn: { keydown: event => {
      if (!disabled && (event.key === ' ' || event.key === 'Enter')) {
        event.preventDefault()
        if (!event.repeat) event.currentTarget.click()
      }
    } }
  })])
}

function field(h, id, label, input, note) {
  return h('div', { key: id, class: 'lb-field' }, [
    h('label', { attrs: { for: id } }, label), h('div', { class: 'el-input' }, [input]),
    note ? h('div', { class: 'lb-note', attrs: { id: id + '-note' } }, note) : null
  ])
}

function select(h, id, label, value, choices, change, disabled, note) {
  return field(h, id, label, h('select', {
    class: 'el-input__inner', ref: id,
    attrs: { id, disabled, 'aria-describedby': note ? id + '-note' : null },
    on: { change: event => change(event.target.value) }
  }, Object.entries(choices).map(([key, text]) => h('option', {
    key, attrs: { value: key, disabled: key === '' }, domProps: { selected: value === key }
  }, text))), note)
}

module.exports = {
  name: 'LinkBond',
  data() {
    return {
      config: null, unavailable: false, draft: null, pending: '', notice: '', result: '', tab: 'general',
      adding: false, editing: null, setup: false, waiting: '', history: [], hover: null, timer: null, generation: 0,
      speedOpen: false, speedDevice: '', speed: null, clientError: '',
      range: 'minute', series: 'rtt', stored: null, storedError: '', storedAt: 0, storedToken: 0, storedHover: null
    }
  },
  mounted() {
    this.refresh()
  },
  beforeDestroy() {
    this.stopPolling()
  },
  methods: {
    request(method, params) {
      return window.$request('call', ['sid', 'linkbond', method, params], {
        timeout: method === 'pair' || method === 'set_profile' ? 20000 : 12000, isCancel: false
      })
    },
    stopPolling() {
      clearTimeout(this.timer)
      this.generation++
      this.invalidateSpeed()
    },
    focus(ref) {
      this.$nextTick(() => {
        if (this.$refs[ref]) this.$refs[ref].focus()
      })
    },
    invalidateSpeed() {
      this.speedDevice = ''
      this.speed = null
      if (this.pending === 'speed') {
        this.pending = ''
        this.speed = { message: 'The connection changed. Run the test again.' }
      }
    },
    invalidateResult() {
      this.result = ''
      if (this.pending === 'test') {
        this.generation++
        this.pending = ''
      }
    },
    async refresh() {
      const generation = this.generation
      try {
        const config = await this.request('get_config', {})
        if (generation !== this.generation) return
        const s = config.status
        if (!s || typeof s.state !== 'string' || typeof config.enabled !== 'boolean' ||
            typeof config.client !== 'string' || typeof config.profile !== 'string' || !modes[config.mode]) {
          throw new Error('Missing settings')
        }
        const old = this.config || {}
        const previous = old.status || {}
        const sameSession = s.since === previous.since && s.profile === previous.profile && s.server === previous.server
        if (!s.since || !sameSession || s.profile !== config.profile) {
          this.history = []
          this.hover = null
        }
        if (s.since && s.updated && s.profile === config.profile) {
          this.history = this.history.filter(p => p.at >= s.updated - 60 && p.at < s.updated)
          this.history.push({ at: s.updated, rx: s.rxRate, tx: s.txRate })
        }
        const vpnChanged = config.tailscale !== old.tailscale || config.wireguard !== old.wireguard || config.vpnFallback !== old.vpnFallback
        const socksChanged = !sameLinks(config.socksLinks, old.socksLinks)
        const transportChanged = !sameLinks(config.transport, old.transport)
        if ((vpnChanged || socksChanged || transportChanged) && this.notice === savedNotice) this.notice = ''
        const changed = !sameSession || transportChanged || config.enabled !== old.enabled || config.profile !== old.profile ||
          config.client !== old.client || config.mode !== old.mode || vpnChanged || socksChanged || !sameLinks(config.priorities, old.priorities)
        if (changed || s.state !== previous.state) this.invalidateResult()
        if ((this.speed || this.speedDevice) && (changed || !online.includes(s.state) || s.mode !== previous.mode || !sameSpeedPaths(s, previous))) {
          this.invalidateSpeed()
        } else if (this.pending !== 'speed' && this.speedDevice && !speedPaths(s).some(p => p.device === this.speedDevice && !p.standby)) {
          this.speedDevice = ''
        }
        if (this.waiting && config.paired && s.servers && typeof s.servers[this.waiting] === 'string') {
          this.waiting = ''
          this.focus('heading')
          if (!this.setup) this.notice = 'Server added. Select it under Server and choose Apply to switch.'
        }
        if (config.enabled || config.setupError) this.adding = false
        this.config = config
        this.unavailable = false
        if (this.range !== 'minute' && config.enabled && s.since && Date.now() - this.storedAt >= 30000) this.loadStored()
      } catch {
        if (generation !== this.generation) return
        this.invalidateResult()
        this.invalidateSpeed()
        this.unavailable = true
      }
      this.timer = setTimeout(this.refresh, 2000)
    },
    chooseRange(range) {
      if (range === this.range) return
      this.range = range
      this.storedHover = null
      this.storedError = ''
      this.storedToken++
      this.loadStored()
    },
    async loadStored() {
      const range = this.range
      if (range === 'minute') return
      const token = ++this.storedToken
      this.storedAt = Date.now()
      try {
        const result = await this.request('history', { range })
        if (token !== this.storedToken) return
        if (result && result.range === range && number(result.start) !== null && number(result.width) > 0 &&
            result.tunnel && Array.isArray(result.tunnel.rx)) {
          this.stored = result
          this.storedError = ''
        } else {
          this.storedError = result && typeof result.error === 'string' ? result.error : historyError
        }
      } catch {
        if (token === this.storedToken) this.storedError = historyError
      }
    },
    edit(changes) {
      const current = saved(this.config)
      const draft = { ...current, ...this.draft, ...changes }
      this.draft = draft.entry || Object.keys(current).some(key => current[key] !== draft[key]) ? draft : null
      this.notice = ''
      this.result = ''
      this.clientError = ''
    },
    validServerName(label, profile) {
      const servers = this.config.status.servers || {}
      if (!/^[A-Za-z0-9][A-Za-z0-9 ._-]{0,31}$/.test(label)) {
        this.notice = 'Start the name with a letter or number. Use up to 32 letters, numbers, spaces, dots, hyphens or underscores.'
      } else if (Object.entries(servers).some(([id, name]) => id !== profile && name.trim().toLowerCase() === label.toLowerCase())) {
        this.notice = 'That name is already in use. Choose another name.'
      } else return true
      this.focus('label')
      return false
    },
    async pair() {
      if (this.unavailable || this.pending || this.waiting || this.config.enabled || this.config.setupError) return
      const first = this.config.paired === false
      if (!first && !(this.adding && this.config.paired === true)) return
      const label = this.$refs.label.value.trim() || (first ? 'My server' : '')
      const code = this.$refs.code.value.trim()
      if (!this.validServerName(label)) return
      if (!/^LB1-[A-Za-z0-9_-]{48}$/.test(code)) {
        this.notice = 'Paste all 52 characters of the code, including LB1-.'
        this.focus('code')
        return
      }
      this.stopPolling()
      const generation = this.generation
      this.pending = 'pair'
      this.notice = ''
      this.$refs.code.value = ''
      try {
        const result = await this.request('pair', { code, label })
        if (generation !== this.generation) return
        if (result.ok && result.profile) {
          this.waiting = result.profile
          this.adding = false
          this.setup = first
          this.tab = 'general'
          if (first) this.edit({ mode: 'balanced', profile: result.profile })
        } else {
          this.notice = result.error && !result.error.includes(code) ? result.error : 'Could not pair. Get a new code from the server and try again.'
        }
      } catch {
        if (generation === this.generation) this.notice = 'Could not confirm pairing. Check the server terminal before trying again.'
      } finally {
        if (generation === this.generation) {
          this.pending = ''
          if (!this.waiting) this.focus('code')
          this.refresh()
        }
      }
    },
    editProfile(profile) {
      if (this.unavailable || this.pending || this.waiting || !canEditProfile(this.config, profile)) return
      const { servers, serverAddresses } = this.config.status
      const label = servers[profile], address = serverAddresses[profile]
      this.editing = { profile, label, address, oldLabel: label, oldAddress: address }
      this.notice = ''
      this.focus('label')
    },
    profileError() {
      const { profile, oldLabel, oldAddress } = this.editing
      if (this.config.enabled) return 'Turn off LinkBond before editing a server.'
      if (!canEditProfile(this.config, profile)) return 'Wait for the router to load the server list and try again.'
      const { servers, serverAddresses } = this.config.status
      if (oldLabel !== servers[profile] || oldAddress !== serverAddresses[profile]) return 'This server changed. Cancel and open it again.'
      return ''
    },
    async saveProfile() {
      if (!this.editing || this.unavailable || this.pending || this.profileError()) return
      const { profile, oldLabel, oldAddress } = this.editing
      const label = this.editing.label.trim(), address = this.editing.address.trim()
      if (label === oldLabel && address === oldAddress) return
      if (!this.validServerName(label, profile)) return
      const invalid = ipv4(address) === null
      if (invalid || Object.entries(this.config.status.serverAddresses).some(([id, ip]) => id !== profile && ip === address)) {
        this.notice = invalid ? 'Enter the server’s IPv4 address.' : 'That IPv4 address is already in use.'
        this.focus('address')
        return
      }
      this.stopPolling()
      const generation = this.generation
      this.pending = 'set_profile'
      this.notice = ''
      const failure = 'Could not confirm the change. Check the server and try again.'
      try {
        const result = await this.request('set_profile', { profile, label, address, oldLabel, oldAddress })
        if (generation !== this.generation) return
        if (result.ok && result.profile === profile) {
          this.editing = null
          this.notice = 'Server saved.'
          this.focus('linkbond-server')
        } else this.notice = result.error || failure
      } catch {
        if (generation === this.generation) this.notice = failure
      } finally {
        if (generation === this.generation) {
          this.pending = ''
          this.refresh()
        }
      }
    },
    addClient(settings) {
      const result = newClient((settings.entry || '').trim(), clientList(settings), this.config.networks || [])
      this.tab = 'general'
      this.focus('client-entry')
      if (result.error) {
        this.clientError = result.error
        return false
      }
      this.edit({ clients: [...clientList(settings), result.entry].join(' '), entry: '' })
      return true
    },
    async submit(action, enabled, settings) {
      if (!this.config || this.unavailable || this.pending) return
      const testing = action === 'test'
      if (!testing && settings.scoped && settings.entry && settings.entry.trim()) {
        if (!this.addClient(settings)) return
        settings = this.draft
      }
      const clients = settings.scoped ? clientList(settings) : []
      if (settings.transportChanges && !supportsTransport(this.config)) {
        this.notice = transportSaveError
        return
      }
      if (settings.vpnChanges && !supportsVPN(this.config)) {
        this.notice = vpnSaveError
        return
      }
      if (settings.socksChanges && !supportsSocks(this.config)) {
        this.notice = socksSaveError
        return
      }
      if (!supportsClients(this.config) && (clients.length > 1 || clients.some(entry => entry.includes('/')))) {
        this.notice = clientsSaveError
        return
      }
      const changes = { enabled, client: clients.join(' '), mode: settings.mode, ...settings.vpnChanges }
      if (supportsClients(this.config)) changes.clients = clients
      if (action === 'apply' || enabled) changes.profile = settings.profile
      if (settings.transportChanges) changes.transport = settings.transportChanges
      if (settings.priorityChanges) changes.priorities = editedLinks(this.config.priorities, settings.priorityChanges, 'primary')
      if (settings.socksChanges) changes.socksLinks = editedLinks(this.config.socksLinks, settings.socksChanges, false)
      if (!testing && settings.scoped && !clients.length) {
        this.tab = 'general'
        this.notice = 'Choose a device or add an IPv4 address or network.'
        this.focus('client-entry')
        return
      }
      if (!testing) this.stopPolling()
      const generation = this.generation
      this.pending = action
      this.notice = ''
      this.result = ''
      try {
        const result = await (testing ? this.request('test', {}) : this.request('set_config', changes))
        if (generation !== this.generation) return
        if (testing) {
          this.result = (result.ok ? 'Test passed. ' : 'Test failed. ') + result.message
          if (result.ok) this.setup = false
        } else if (result.ok && changes.clients && (entriesOf(result.clients) || [null]).join(' ') !== changes.client) {
          this.notice = clientsSaveError
        } else if (result.ok && changes.transport && !sameLinks(changes.transport, result.transport)) {
          this.notice = transportSaveError
        } else if (result.ok && changes.socksLinks && !sameLinks(changes.socksLinks, result.socksLinks)) {
          this.notice = socksSaveError
        } else if (result.ok && settings.vpnChanges && Object.keys(settings.vpnChanges).some(key => result[key] !== changes[key])) {
          this.notice = vpnSaveError
        } else if (result.ok) {
          Object.assign(this.config, changes.transport ? {
            ...changes, transport: { ...this.config.transport, ...changes.transport }
          } : changes)
          this.draft = null
          if (!enabled) this.setup = false
          if (action === 'apply') this.notice = savedNotice
        } else {
          this.notice = result.error || 'Could not save the settings.'
        }
      } catch {
        if (generation === this.generation) {
          if (testing) this.result = 'Could not run the test. Try again.'
          else this.notice = 'Could not confirm the change. Check the settings and try again.'
        }
      } finally {
        if (generation === this.generation) {
          this.pending = ''
          if (!testing) this.refresh()
          if (action === 'toggle' && !this.notice) this.focus('heading')
        }
      }
    },
    profileForm(h) {
      const edit = this.editing, busy = !!this.pending
      const error = this.profileError()
      const unchanged = edit.label.trim() === edit.oldLabel && edit.address.trim() === edit.oldAddress
      const input = (name, title) => field(h, 'linkbond-' + name, title, h('input', {
        class: 'el-input__inner', ref: name,
        attrs: { id: 'linkbond-' + name, disabled: busy, autocomplete: 'off', autocapitalize: 'off', spellcheck: false },
        domProps: { value: edit[name] }, on: { input: event => { edit[name] = event.target.value; this.notice = '' } }
      }))
      return h('div', { on: { keydown: event => {
        if (event.key === 'Enter' && event.target.tagName === 'INPUT') this.saveProfile()
      } } }, [
        h('h2', { class: 'lb-title lb-large' }, 'Edit server'),
        h('div', { class: 'lb-grid lb-gap' }, [input('label', 'Server name'), input('address', 'Server IPv4 address')]),
        h('div', { attrs: { role: 'alert' }, class: { 'lb-alert': !!(error || this.notice) } }, error || this.notice),
        h('div', { class: 'lb-row lb-rule lb-save' }, [
          button(h, 'Save server', () => this.saveProfile(), busy || !!error || unchanged, true, busy),
          button(h, 'Cancel', () => {
            this.editing = null
            this.notice = ''
            this.focus('linkbond-server')
          }, busy)
        ])
      ])
    },
    pairForm(h, first) {
      const busy = !!this.pending
      const input = (id, label, attrs) => field(h, 'linkbond-' + id, label, h('input', {
        class: 'el-input__inner', ref: id, attrs: { id: 'linkbond-' + id, disabled: busy, autocomplete: 'off', spellcheck: false, ...attrs }
      }))
      return h('div', { class: 'lb-split' }, [
        h('div', [
          h('h2', { class: 'lb-title lb-large' }, first ? 'Pair your Linux server' : 'Pair another Linux server'),
          h('div', { class: 'lb-note' }, first ? 'LinkBond combines your internet connections through this server.' : 'Your current server will stay selected.'),
          h('div', { class: 'lb-gap' }, 'On the server, open a terminal in the extracted LinkBond folder and run:'),
          h('code', { class: 'lb-command' }, 'sudo sh setup.sh server'),
          'Keep the terminal open. Copy the pairing code here within 10 minutes.'
        ]),
        h('div', { on: { keydown: event => {
          if (event.key === 'Enter' && event.target.tagName === 'INPUT') this.pair()
        } } }, [
          input('label', first ? 'Server name (optional)' : 'Server name', { placeholder: first ? 'My server' : 'Choose a unique name' }),
          h('div', { class: 'lb-gap' }, [input('code', 'Pairing code', {
            type: 'password', autocomplete: 'one-time-code', autocapitalize: 'off', placeholder: 'Paste the code starting with LB1-'
          })]),
          h('div', { attrs: { role: 'alert' }, class: { 'lb-alert': !!this.notice } }, this.notice),
          h('div', { class: 'lb-row lb-gap' }, [
            button(h, busy ? 'Pairing…' : 'Pair server', this.pair, busy, true, busy),
            first ? null : button(h, 'Cancel', () => {
              this.adding = false
              this.notice = ''
              this.focus('heading')
            }, busy)
          ])
        ])
      ])
    },
    async startSpeed(paths, selected) {
      if (this.pending || !selected.length) return
      const { since, profile } = this.config.status
      const rows = [...selected, { name: 'LinkBond', device: 'tunbond' }].map(p => ({
        name: linkName(p.name), device: p.device, download: null, upload: null
      }))
      const run = this.speed = { paths, rows, stopping: false, message: '' }
      this.pending = 'speed'
      let step = 0, failed = false
      try {
        for (const row of rows) {
          for (const direction of ['download', 'upload']) {
            run.message = `${++step} of ${rows.length * 2} · ${row.name} ${direction}`
            const result = await this.request('speed', { device: row.device, direction, since, profile })
            if (this.speed !== run) return
            if (result.stop) {
              if (!result.keepResults) run.rows = []
              run.message = result.message
              return
            }
            const bytes = result.bytesPerSecond
            if (result.ok && Number.isFinite(bytes) && bytes > 0) row[direction] = bytes
            else {
              row[direction] = result.message || 'Failed'
              failed = true
            }
            if (run.stopping) {
              run.message = 'Test stopped.'
              return
            }
          }
        }
        run.message = failed ? 'Some measurements failed. Try again.' : 'Test complete.'
      } catch {
        run.message = 'Could not finish the speed test. Try again.'
      } finally {
        if (this.speed === run) this.pending = ''
      }
    },
    speedPanel(h, ready) {
      const run = this.speed
      const running = this.pending === 'speed'
      const onlinePaths = speedPaths(this.config.status)
      const paths = running ? run.paths : onlinePaths.filter(p => !p.standby)
      const selected = paths.filter(p => !this.speedDevice || p.device === this.speedDevice)
      const choices = { all: 'Each active link' }
      for (const path of paths) choices[path.device] = linkName(path.name)
      const choose = device => {
        this.speedDevice = device === 'all' ? '' : device
        this.speed = null
      }
      const stop = () => {
        run.stopping = true
        run.message = 'Stopping after this measurement…'
      }
      const target = selected.length === 1 ? linkName(selected[0].name) : 'each active link'
      const route = selected.some(p => p.autoSocks) ?
        (selected.length === 1 ? 'through Auto SOCKS' : 'with its current proxy settings') : 'directly'
      const budgetGB = 2 * (selected.length + 1)
      return h('div', { class: 'lb-rule lb-compare' }, [
        h('div', { class: 'lb-header' }, [
          paths.length > 1 ? select(h, 'linkbond-speed-device', 'Compare with LinkBond', this.speedDevice || 'all',
            choices, choose, !!this.pending) : h('strong', paths.length ? 'Compare ' + linkName(paths[0].name) + ' with LinkBond' : 'Speed test'),
          running ? button(h, 'Stop', stop, run.stopping) :
            button(h, 'Start test', () => this.startSpeed(paths, selected), !ready || !selected.length || !!this.pending, true)
        ]),
        h('div', { class: 'lb-note' }, this.draft ? 'Apply or cancel your changes to run a speed test.' : !ready || !selected.length ?
          'Connect LinkBond with an active link to run a speed test.' :
          `The router tests ${target} ${route}, then LinkBond. Each path uses four concurrent streams to Cloudflare. Up to ${budgetGB} GB total, plus tunnel overhead and extra copies.`),
        h('div', { attrs: { role: 'status' }, class: { 'lb-note': !!run } }, run && run.message),
        run && run.rows && run.rows.length ? speedTable(h, run.rows, onlinePaths) : null
      ])
    },
    controls(h, settings, servers, selected, heading) {
      const { enabled, profile, mode, status: s, setupError } = this.config
      const state = connection(this.config)
      const connected = online.includes(state)
      const titles = {
        off: 'Disconnected', connecting: 'Connecting…', switching: 'Switching to ' + modes[s.state === 'switching' && s.targetMode || mode] + '…',
        reconnecting: 'Reconnecting…', paused: 'Paused', error: 'Connection error', stopping: 'Disconnecting…'
      }
      const messages = {
        off: 'Turn on LinkBond to connect to the selected server.',
        connecting: s.message || 'Check your internet connections and the server.',
        single: 'One connection is carrying traffic.',
        redundant: (mode === 'balanced' ? 'Balanced' : 'Redundant') + ' · Sending copies over each active link',
        bonded: (mode === 'balanced' ? 'Balanced' : 'Bonded') + ' · Sharing traffic across active links',
        switching: 'Waiting for the server to confirm the change.',
        reconnecting: 'Waiting for the selected server to respond.'
      }
      const busy = !!this.pending
      const disabled = busy || (!enabled && (!selected || !!setupError))
      const toggle = value => this.submit('toggle', value, value ? settings : saved(this.config))
      const color = connected ? colors.good : state === 'error' ? colors.bad : enabled ? colors.waiting : 'var(--text-weak)'
      return h('div', [
        h('div', { class: enabled ? 'lb-header lb-connection' : 'lb-header' }, [
          h('div', { class: 'lb-status', attrs: { role: 'status' } }, [
            heading([dot(h, color), connected ? 'Connected to ' + (servers[profile] || s.server) : titles[state] || 'Waiting for status…']),
            setupError || (state === 'off' && !selected) ? null : h('div', { class: 'lb-note' },
              this.setup && connected ? 'Choose Test connection to check that internet traffic goes through this server.' : messages[state] || s.message)
          ]),
          h('div', { class: 'lb-row lb-actions' }, [
            enabled ? h('div', { class: 'lb-row lb-tests' }, [
              button(h, 'Test connection', () => this.submit('test', true, settings),
                busy || !connected || !selected || !!this.draft, this.setup, this.pending === 'test'),
              button(h, 'Speed test', () => { this.speedOpen = !this.speedOpen }, busy, false, false,
                { 'aria-expanded': String(this.speedOpen), 'aria-controls': 'linkbond-speed' })
            ]) : null,
            switchControl(h, 'Enable LinkBond', enabled, toggle, disabled)
          ])
        ]),
        h('div', { attrs: { role: 'status' }, class: { 'lb-alert': !!this.result } }, this.result),
        enabled ? h('div', { attrs: { id: 'linkbond-speed' } }, [this.speedOpen ?
          this.speedPanel(h, connected && selected && !!s.since && !this.draft) : null]) : null,
        setupError ? h('div', { class: 'lb-alert', attrs: { role: 'alert' } }, setupError) : null,
        this.notice && (setupError || !Object.keys(servers).length) ? h('div', { class: 'lb-alert', attrs: { role: 'alert' } }, this.notice) : null
      ])
    },
    priorityFields(h, { priorityChanges, socksChanges }, disabled) {
      const { links, status, hasAutoSocks, socksLinks } = this.config
      const current = Object.assign(Object.create(null), this.config.priorities)
      const selected = Object.assign(Object.create(null), current, priorityChanges)
      const socks = { ...socksLinks, ...socksChanges }
      const showSocks = supportsSocks(this.config) && (hasAutoSocks || Object.keys(socks).length > 0)
      const names = new Set(Array.isArray(links) ? links : [])
      if (Array.isArray(status.paths)) for (const path of status.paths) names.add(path.name)
      for (const name of Object.keys(selected)) names.add(name)
      for (const name of Object.keys(socks)) names.add(name)
      if (!names.size) return null
      const change = (name, value) => {
        this.edit({ priorityChanges: changedFields(priorityChanges, name, value, current[name] || 'primary') })
      }
      const requireSocks = (name, value) => {
        this.edit({ socksChanges: changedFields(socksChanges, name, value, socksLinks[name] === true) })
      }
      return h('div', [
        h('div', { class: 'lb-note' }, 'Standby links still send heartbeats. Normal WAN traffic can use any link.'),
        h('div', { class: 'lb-grid lb-gap' }, [...names].map(name => {
          const value = selected[name] || 'primary'
          const field = select(h, 'linkbond-priority-' + name, linkName(name), value, priorities,
            priority => change(name, priority), disabled, priorityHelp[value])
          if (!showSocks) return field
          const id = 'linkbond-socks-' + name
          return h('div', { key: id, class: 'lb-priority' }, [field,
            h('label', { class: 'lb-socks' }, [h('input', {
              attrs: { type: 'checkbox', id, disabled, 'aria-label': 'Require Auto SOCKS on ' + linkName(name),
                'aria-describedby': 'linkbond-socks-note' },
              domProps: { checked: socks[name] === true }, on: { change: event => requireSocks(name, event.target.checked) }
            }), 'Require Auto SOCKS'])
          ])
        })),
        showSocks ? h('div', { class: 'lb-note', attrs: { id: 'linkbond-socks-note' } },
          'By default, LinkBond uses Auto SOCKS on the plugin’s selected WAN when the plugin is on. ' +
          'Checked links use the saved port at the saved address or the link’s gateway, even when the plugin is off. ' +
          'LinkBond never connects directly on a checked link.') : null,
        showSocks && !hasAutoSocks ? h('div', { class: 'lb-note' }, 'Reinstall Auto SOCKS or uncheck the links to use them with LinkBond.') : null
      ])
    },
    vpnFields(h, edits, disabled) {
      if (!supportsVPN(this.config)) {
        return this.notice === vpnSaveError ? null : h('div', { class: 'lb-note' }, 'Update LinkBond on the router to change VPN settings.')
      }
      const values = { ...this.config, ...edits }
      const change = (name, value) => this.edit({ vpnChanges: changedFields(edits, name, value, this.config[name]) })
      const client = (name, label) => h('div', { class: 'lb-header' }, [h('strong', label),
        switchControl(h, 'Route ' + label + ' over LinkBond', values[name], value => change(name, value), disabled)
      ])
      const selected = values.tailscale || values.wireguard
      return h('div', [
        h('div', { class: 'lb-note' }, 'Selected VPNs use LinkBond for public IPv4, even on devices outside the Devices setting.'),
        h('div', { class: 'lb-split lb-gap' }, [
          h('div', { class: 'lb-vpns' }, [client('tailscale', 'Tailscale'), client('wireguard', 'GL.iNet WireGuard clients')]),
          select(h, 'linkbond-vpn-fallback', 'If LinkBond disconnects', values.vpnFallback, vpnFallbacks,
            value => change('vpnFallback', value), disabled || !selected, selected && values.vpnFallback === 'block' ?
              'While LinkBond is on, block public IPv4 for these VPNs until it reconnects and public IPv6 at all times.' : null)
        ])
      ])
    },
    clientFields(h, settings, disabled) {
      const devices = Array.isArray(this.config.devices) ? this.config.devices : []
      const networks = Array.isArray(this.config.networks) ? this.config.networks : []
      const list = clientList(settings)
      const ranges = list.map(clientRange).filter(Boolean)
      const known = new Set(devices.map(device => device.ip))
      const others = list.filter(entry => !known.has(entry))
      const set = clients => this.edit({ clients: clients.join(' ') })
      const check = (ip, checked) => {
        if (!checked) return set(list.filter(entry => entry !== ip))
        const result = newClient(ip, list, [])
        if (result.error) this.clientError = result.error
        else set([...list, ip])
      }
      const device = ({ ip, name, mac }) => {
        const value = ipv4(ip)
        const network = ranges.find(r => r.first < r.last && r.first <= value && value <= r.last)
        const id = 'linkbond-client-' + ip
        return h('label', { key: id, class: 'lb-socks' }, [
          h('input', {
            attrs: { type: 'checkbox', id, disabled: disabled || !!network },
            domProps: { checked: !!network || list.includes(ip) }, on: { change: event => check(ip, event.target.checked) }
          }),
          h('span', [name || 'Unnamed device', h('div', { class: 'lb-muted' },
            network ? ip + ' · in ' + network.entry : name ? ip : ip + ' · ' + mac)])
        ])
      }
      const remove = entry => {
        set(list.filter(item => item !== entry))
        this.focus('client-entry')
      }
      const describedBy = ['linkbond-client-entry-note', this.clientError ? 'linkbond-client-entry-error' : ''].join(' ').trim()
      return h('div', { class: 'lb-split lb-gap' }, [
        h('div', { attrs: { role: 'group', 'aria-labelledby': 'linkbond-client-devices' } }, [
          h('strong', { attrs: { id: 'linkbond-client-devices' } }, 'Devices on the main LAN'),
          devices.length ? h('div', { class: 'lb-grid' }, devices.map(device)) :
            h('div', { class: 'lb-note' }, 'No devices have a DHCP lease right now. Add their addresses instead.')
        ]),
        h('div', [
          h('div', { class: 'lb-field' }, [
            h('label', { attrs: { for: 'linkbond-client-entry' } }, 'Add an IPv4 address or network'),
            h('div', { class: 'lb-row' }, [
              h('div', { class: 'el-input', style: { flex: '1 1 180px' } }, [h('input', {
                class: 'el-input__inner', ref: 'client-entry',
                attrs: { id: 'linkbond-client-entry', disabled, inputmode: 'decimal', autocomplete: 'off', spellcheck: false,
                  placeholder: '192.168.8.20 or 192.168.8.64/26', 'aria-invalid': String(!!this.clientError), 'aria-describedby': describedBy },
                domProps: { value: settings.entry || '' },
                on: { input: event => this.edit({ entry: event.target.value }), keydown: event => {
                  if (event.key === 'Enter') {
                    event.preventDefault()
                    this.addClient(settings)
                  }
                } }
              })]),
              button(h, 'Add', () => this.addClient(settings), disabled)
            ]),
            h('div', { class: 'lb-note', attrs: { id: 'linkbond-client-entry-note' } },
              (networks.length ? 'Use addresses in ' + networks.join(', ') + '. ' : '') +
              'Reserve each device’s address in LAN settings so its rule stays with it.'),
            h('div', { class: { 'lb-alert': !!this.clientError }, attrs: { id: 'linkbond-client-entry-error', role: 'alert' } }, this.clientError)
          ]),
          others.length ? h('div', { class: 'lb-gap', attrs: { role: 'group', 'aria-labelledby': 'linkbond-client-others' } }, [
            h('strong', { attrs: { id: 'linkbond-client-others' } }, 'Other selected addresses'),
            ...others.map(entry => h('div', { key: entry, class: 'lb-header' }, [
              h('span', [entry, entry.includes('/') ? null : muted(h, ' · No current lease')]),
              button(h, 'Remove', () => remove(entry), disabled, false, false, { 'aria-label': 'Remove ' + entry })
            ]))
          ]) : null
        ])
      ])
    },
    settingsTabs(h, general, links, vpn) {
      const tabs = [
        { id: 'general', title: 'General', content: general },
        { id: 'links', title: 'Link priorities', content: links },
        { id: 'vpn', title: 'Router VPN clients', content: vpn }
      ].filter(tab => tab.content)
      const active = tabs.some(t => t.id === this.tab) ? this.tab : 'general'
      const navigate = (event, index) => {
        const n = tabs.length
        const position = { ArrowLeft: (index + n - 1) % n, ArrowRight: (index + 1) % n, Home: 0, End: n - 1 }[event.key]
        if (typeof position !== 'number') return
        event.preventDefault()
        this.tab = tabs[position].id
        this.focus('tab-' + this.tab)
      }
      return [
        h('div', { class: 'lb-tabs', attrs: { role: 'tablist', 'aria-label': 'Connection settings' } }, tabs.map(({ id, title }, i) =>
          h('button', {
            key: id, ref: 'tab-' + id, class: 'lb-tab',
            attrs: { type: 'button', role: 'tab', id: 'linkbond-tab-' + id, tabindex: id === active ? 0 : -1,
              'aria-selected': String(id === active), 'aria-controls': 'linkbond-panel-' + id },
            on: { click: () => { this.tab = id }, keydown: event => navigate(event, i) }
          }, title))),
        ...tabs.map(({ id, content }) => h('div', {
          key: id, attrs: { role: 'tabpanel', id: 'linkbond-panel-' + id, 'aria-labelledby': 'linkbond-tab-' + id,
            hidden: id !== active, tabindex: id === 'general' ? null : 0 }
        }, [content]))
      ]
    },
    settingsForm(h, settings, servers, selected, heading) {
      const { enabled, paired, profile } = this.config
      const busy = !!this.pending
      const start = this.setup && !enabled
      const switching = enabled && settings.profile !== profile
      const { mode, transportChanges } = settings
      const choice = supportsTransport(this.config) && { ...this.config.transport, ...transportChanges }[mode]
      const reconnect = enabled && choice && choice !== this.config.transport[this.config.mode]
      const changeTransport = value => this.edit({ transportChanges: changedFields(transportChanges, mode, value, this.config.transport[mode]) })
      const help = enabled && !switching && paired ?
        (this.config.canEditProfile ? 'Turn off LinkBond to add or edit a server.' : 'Turn off LinkBond to add a server.') : null
      const editable = !start && !this.waiting && selected && canEditProfile(this.config, settings.profile)
      const title = start ? heading('Choose how to connect') : h('h2', { class: 'lb-title' }, 'Connection settings')
      const add = () => {
        this.adding = true
        this.notice = ''
        this.focus('label')
      }
      const general = h('div', [
        h('div', { class: 'lb-grid' }, [
          h('div', [
            select(h, 'linkbond-server', 'Server', selected ? settings.profile : '',
              selected ? servers : { '': 'Choose a server', ...servers }, profile => this.edit({ profile }), busy, help),
            editable ? h('div', { class: 'lb-note' }, [button(h, 'Edit server', () => this.editProfile(settings.profile), busy)]) : null
          ]),
          select(h, 'linkbond-mode', 'Bonding mode', settings.mode, modes, mode => this.edit({ mode }), busy, modeHelp[settings.mode]),
          choice ? select(h, 'linkbond-transport', transportLabel(mode), choice, transports, changeTransport, busy, transportHelp[choice]) : null,
          h('div', { key: 'linkbond-scope', attrs: { role: 'radiogroup', 'aria-labelledby': 'linkbond-scope', 'aria-describedby': 'linkbond-scope-note' } }, [
            h('div', { class: 'lb-field' }, [h('label', { attrs: { id: 'linkbond-scope' } }, 'Devices')]),
            ...Object.entries({ all: 'All main LAN devices', selected: 'Selected devices and networks' }).map(([value, text]) =>
              h('label', { key: value, class: 'lb-socks' }, [h('input', {
                attrs: { type: 'radio', name: 'linkbond-scope', id: 'linkbond-scope-' + value, disabled: busy },
                domProps: { checked: settings.scoped === (value === 'selected') },
                on: { change: () => this.edit({ scoped: value === 'selected', entry: '' }) }
              }), text])),
            h('div', { class: 'lb-note', attrs: { id: 'linkbond-scope-note' } }, 'Route public IPv4 traffic from these devices through LinkBond.')
          ])
        ]),
        settings.scoped ? this.clientFields(h, settings, busy) : null
      ])
      return h('div', [
        h('div', { class: 'lb-header' }, [title, paired === true && !start && !this.waiting && !enabled ?
          button(h, 'Add server', add, busy) : null]),
        ...this.settingsTabs(h, general, this.priorityFields(h, settings, busy), this.vpnFields(h, settings.vpnChanges, busy)),
        this.waiting ? h('div', { class: 'lb-gap', attrs: { role: 'status' } }, 'Paired. Waiting for the router to load the new server…') : null,
        h('div', { attrs: { role: 'status' }, class: { 'lb-alert': !!this.notice } }, this.notice),
        start || this.draft ? h('div', { class: 'lb-row lb-rule lb-save' }, [
          start ? null : muted(h, switching ? 'Switching servers reconnects LinkBond and changes your public IPv4 address.' :
            reconnect ? 'Changing the transport reconnects affected links.' : 'Unsaved changes'),
          button(h, start ? 'Turn on LinkBond' : 'Apply', () => this.submit(start ? 'toggle' : 'apply', start || enabled, settings),
            busy || !selected || (start && !!this.waiting), true, this.pending === (start ? 'toggle' : 'apply')),
          button(h, start ? 'Finish later' : 'Cancel', () => {
            this.draft = null
            this.notice = ''
            this.setup = false
            this.focus(start ? 'heading' : 'tab-' + this.tab)
          }, busy)
        ]) : null
      ])
    },
    graph(h) {
      const samples = this.history
      const end = samples[samples.length - 1].at
      const maxBits = Math.max(1000, ...samples.map(p => 8 * Math.max(p.rx, p.tx)))
      const step = 10 ** Math.floor(Math.log10(maxBits))
      const peak = Math.ceil(maxBits / step) * step / 8
      const x = p => (60 + p.at - end) * 10
      const series = ['rx', 'tx'].map(key => {
        let line = '', area = ''
        samples.forEach((p, i) => {
          const move = i === 0 || p.at - samples[i - 1].at > 5
          const point = x(p) + ',' + (100 - 100 * p[key] / peak).toFixed(2)
          line += (move ? 'M' : 'L') + point + (move ? 'h0' : '')
          if (move) area += 'M' + x(p) + ',100'
          area += 'L' + point
          if (i === samples.length - 1 || samples[i + 1].at - p.at > 5) area += 'V100Z'
        })
        return h('g', [
          h('path', { attrs: { d: area, fill: colors[key], 'fill-opacity': 0.10 } }),
          h('path', { attrs: {
            d: line, fill: 'none', stroke: colors[key], 'stroke-width': 2, 'stroke-linejoin': 'round',
            'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke', 'stroke-dasharray': key === 'tx' ? '5 4' : null
          } })
        ])
      })
      const index = this.hover === null ? -1 : samples.findIndex(p => p.at === this.hover)
      const selected = samples[index]
      const pick = event => {
        const rect = event.currentTarget.getBoundingClientRect()
        const at = end - 60 + (event.clientX - rect.left) * 60 / rect.width
        const match = samples.find(p => Math.abs(p.at - at) <= 1)
        this.hover = match ? match.at : null
      }
      const keydown = event => {
        const last = samples.length - 1
        const current = selected ? index : last
        const positions = { ArrowLeft: current - 1, ArrowDown: current - 1, ArrowRight: current + 1, ArrowUp: current + 1, Home: 0, End: last }
        if (typeof positions[event.key] === 'number') {
          event.preventDefault()
          this.hover = samples[Math.max(0, Math.min(last, positions[event.key]))].at
        }
      }
      const point = selected || samples[samples.length - 1]
      const age = end - point.at + 's ago'
      return h('div', { class: 'lb-plot' }, [
        h('div', { style: { display: 'flex', flexDirection: 'column', justifyContent: 'space-between', textAlign: 'right' } },
          [peak, peak / 2, 0].map(value => h('span', rate(value)))),
        h('div', {
          attrs: { role: 'slider', tabindex: 0, 'aria-label': 'Traffic over the last minute', 'aria-valuemin': 0,
            'aria-valuemax': samples.length - 1, 'aria-valuenow': selected ? index : samples.length - 1,
            'aria-valuetext': age + ', download ' + rate(point.rx) + ', upload ' + rate(point.tx) },
          on: { keydown, pointermove: pick, pointerdown: pick, blur: () => { this.hover = null },
            pointerleave: event => { if (event.pointerType !== 'touch') this.hover = null } }
        }, [h('svg', { attrs: { viewBox: '0 0 600 100', preserveAspectRatio: 'none', 'aria-hidden': true } }, [
          h('path', { attrs: { d: 'M0 0H600 M0 25H600 M0 50H600 M0 75H600 M0 100H600', stroke: 'var(--divider)', 'stroke-width': 1, 'vector-effect': 'non-scaling-stroke' } }),
          ...series,
          selected ? h('path', { attrs: { d: 'M' + x(selected) + ' 0v100', stroke: 'currentColor' } }) : null
        ])]),
        h('div', { class: selected ? 'lb-header lb-sample' : 'lb-header' }, (selected ? [age, '↓ ' + rate(point.rx), '↑ ' + rate(point.tx)]
          : ['60s ago', '30s ago', 'Now']).map(label => h('span', label)))
      ])
    },
    rangeButtons(h) {
      return h('div', { class: 'lb-range', attrs: { role: 'group', 'aria-label': 'Chart range' } }, Object.entries(ranges).map(([id, label]) =>
        h('button', { key: id, attrs: { type: 'button', 'aria-pressed': String(id === this.range) }, on: { click: () => this.chooseRange(id) } }, label)))
    },
    storedGraph(h) {
      const data = this.stored && this.stored.range === this.range ? this.stored : null
      const message = text => h('div', { class: 'lb-empty', attrs: { role: 'status' } }, text)
      if (!data) return message(this.storedError || 'Loading connection history…')
      const { start, width, tunnel } = data
      const n = list(tunnel.rx).length
      const end = number(data.now) || number(data.updated) || start + n * width
      const span = n * width, from = end - span
      const X = time => Math.min(600, Math.max(0, (time - from) * 600 / span))
      const center = i => X(start + (i + 0.5) * width).toFixed(1)
      const shown = [...Array(n).keys()].filter(i => start + (i + 0.5) * width >= from && start + i * width <= end)
      const live = list(this.config.status.paths).map(p => p.name)
      const rank = p => live.includes(p.name) ? live.indexOf(p.name) : live.length
      const paths = list(data.paths).filter(p => p && typeof p.name === 'string').sort((a, b) => rank(a) - rank(b) || (a.name < b.name ? -1 : 1))
      const seconds = (p, key, i) => number(list(p[key])[i]) || 0
      if (!shown.some(i => paths.some(p => Object.keys(laneStates).some(key => seconds(p, key, i) > 0)))) return message(this.storedError || 'Collecting connection history…')
      const index = shown.find(i => start + i * width === this.storedHover)
      const selected = index !== undefined

      const key = this.series
      const series = historySeries(key, data, paths)
      const format = { rtt: ms, jitter: ms, mos: v => v.toFixed(2), late: v => Number(v.toFixed(1)) + '%', traffic: rate }[key]
      // Throughput keeps its peaks in scale. Delay peaks above the averages run off the top.
      const values = shown.flatMap(i => series.flatMap(s => [s.value(i), key === 'traffic' && s.high(i)])).filter(v => typeof v === 'number')
      const [low, high] = key === 'mos' ? [1, 4.5] : key === 'traffic' ? [0, niceMax(Math.max(1000, ...values.map(v => 8 * v))) / 8]
        : [0, niceMax(Math.max(key === 'rtt' ? 10 : 5, ...values.map(v => 1.25 * v)))]
      const Y = v => (100 - 100 * (Math.min(high, Math.max(low, v)) - low) / (high - low)).toFixed(2)
      const point = (read, i) => {
        const v = read && read(i)
        return typeof v === 'number' ? [center(i), Y(v)] : null
      }
      const lines = series.flatMap(s => [
        s.low && s.high ? h('path', { attrs: {
          d: bandPath(shown.map(i => s.low(i) === null ? null : point(s.high, i)), shown.map(i => point(s.low, i))),
          fill: s.color, 'fill-opacity': 0.1
        } }) : null,
        h('path', { class: 'lb-line', attrs: {
          d: linePath(shown.map(i => point(s.value, i))), fill: 'none', stroke: s.color, 'stroke-width': 2, 'stroke-dasharray': s.dash,
          'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke'
        } })
      ])
      const cursor = height => selected ? h('path', { attrs: {
        d: 'M' + center(index) + ' 0v' + height, stroke: 'currentColor', 'vector-effect': 'non-scaling-stroke'
      } }) : null
      const rect = (x, y, w, height, fill) => h('rect', { attrs: { x, y, width: w, height, fill, 'shape-rendering': 'crispEdges' } })
      const rail = width => rect(0, 7, width, 3, colors.good)
      const swatch = shapes => h('svg', { attrs: { viewBox: '0 0 20 10', 'aria-hidden': true } }, shapes)
      const samples = {
        online: () => [rail(20)], degraded: () => [rail(20), rect(0, 3, 20, 4, colors.waiting)], offline: () => [rect(0, 0, 20, 5, colors.bad)],
        none: () => [rect(0, 9, 20, 1, 'var(--divider)')]
      }

      const marks = list(data.events).filter(e => e && events[e.kind] && number(e.at) !== null && e.at >= from && e.at <= end)
      const describe = e => e.link ? linkName(e.link) + ' ' + events[e.kind][1] : events[e.kind][1] + (e.kind === 'mode' && tunnelStates[e.state] ? ': ' + tunnelStates[e.state] : '')
      // Position shows the state without color: online along the bottom, degraded above it and
      // offline from the top. Heights grow with the square root of the share so short dropouts stay visible.
      const lane = p => {
        const shapes = []
        let base = null
        for (const i of shown) {
          const x0 = X(start + i * width), x1 = X(start + (i + 1) * width)
          const degraded = seconds(p, 'degraded', i), offline = seconds(p, 'offline', i)
          const up = seconds(p, 'online', i) + degraded, total = up + offline
          if (up && base && base.end === i) Object.assign(base, { x1, end: i + 1 })
          else if (up) shapes.push(base = { x0, x1, end: i + 1, y: 7, color: colors.good })
          if (degraded) shapes.push({ x0, x1, y: 5.5 - 3.5 * Math.sqrt(degraded / total), color: colors.waiting, bottom: 7 })
          if (offline) shapes.push({ x0, x1, y: 0, color: colors.bad, bottom: 2 + 4.5 * Math.sqrt(offline / total) })
        }
        const sum = field => shown.reduce((total, i) => total + seconds(p, field, i), 0)
        const up = sum('online') + sum('degraded'), covered = up + sum('offline')
        const share = value => Math.floor(1000 * value / covered) / 10 + '%'
        const summary = [share(up) + ' online', sum('degraded') ? share(sum('degraded')) + ' degraded' : '', dropouts(sum('downs'))]
        return h('div', { key: p.name, class: 'lb-lane' }, [
          h('div', { class: 'lb-header' }, [h('strong', linkName(p.name)), muted(h, covered ? summary.filter(Boolean).join(' · ') : 'No data')]),
          h('svg', { class: 'lb-bar', attrs: { viewBox: '0 0 600 10', preserveAspectRatio: 'none', 'aria-hidden': true } }, [
            rect(0, 9, 600, 1, 'var(--divider)'),
            ...shapes.map(s => rect(s.x0.toFixed(1), s.y.toFixed(2), (s.x1 - s.x0).toFixed(1), ((s.bottom || 10) - s.y).toFixed(2), s.color)),
            cursor(10)
          ])
        ])
      }
      const readout = i => {
        const t0 = start + i * width
        const time = tunnel.time && typeof tunnel.time === 'object' ? tunnel.time : {}
        const modes = Object.keys(tunnelStates).map(mode => [mode, number(list(time[mode])[i]) || 0]).filter(([, s]) => s > 0)
        const active = modes.reduce((total, [, s]) => total + s, 0)
        const traffic = active ? '↓ ' + rate((number(tunnel.rx[i]) || 0) / active) + ' ↑ ' + rate((number(list(tunnel.tx)[i]) || 0) / active) : ''
        const hour = this.range === 'hour'
        const lines = [['', (hour ? '' : weekday(t0) + ' ') + clock(t0, hour) + '–' + clock(t0 + width, hour)],
          ['LinkBond', [modes.sort((a, b) => b[1] - a[1]).map(([mode, s]) => tunnelStates[mode] + ' ' + timeSpan(s)).join(', ') || 'No data', traffic]]]
        for (const p of paths) {
          const parts = Object.keys(laneStates).filter(k => seconds(p, k, i) > 0).map(k => laneStates[k][0] + ' ' + timeSpan(seconds(p, k, i)))
          const rtt = number(list(p.rtt)[i]), mos = number(list(p.mos)[i]), late = number(list(p.late)[i])
          lines.push([linkName(p.name), parts.length ? [parts.join(', ') + (seconds(p, 'downs', i) ? ', ' + dropouts(seconds(p, 'downs', i)) : ''),
            rtt === null ? '' : ms(rtt) + ' average (' + ms(number(list(p.rttMin)[i]) || rtt).replace(' ms', '') + '–' + ms(number(list(p.rttMax)[i]) || rtt) + ')',
            mos === null ? '' : 'Quality ' + mos.toFixed(2), late === null ? '' : 'Late ' + Number(late.toFixed(1)) + '%'] : ['No data']])
        }
        const found = marks.filter(e => e.at >= t0 && e.at < t0 + width)
        if (found.length) lines.push(['Events', [found.map(e => clock(e.at, true) + ' ' + describe(e)).join(', ')]])
        return lines.map(([title, parts]) => [title, [].concat(parts).filter(Boolean).join(' · ')])
      }
      const pick = event => {
        const box = event.currentTarget.getBoundingClientRect()
        const i = Math.floor((from + (event.clientX - box.left) * span / box.width - start) / width)
        this.storedHover = shown.includes(i) ? start + i * width : null
      }
      const keydown = event => {
        const last = shown.length - 1
        const current = selected ? shown.indexOf(index) : last
        const target = { ArrowLeft: current - 1, ArrowDown: current - 1, ArrowRight: current + 1, ArrowUp: current + 1, Home: 0, End: last }[event.key]
        if (typeof target === 'number') {
          event.preventDefault()
          this.storedHover = start + shown[Math.max(0, Math.min(last, target))] * width
        }
      }
      const ticks = timeTicks(this.range, from, end)
      const details = readout(selected ? index : shown[shown.length - 1])
      const kinds = Object.keys(events).filter(kind => marks.some(e => e.kind === kind))

      return h('div', { class: 'lb-history' }, [
        h('div', { class: 'lb-header' }, [
          select(h, 'linkbond-series', 'Show', key, seriesChoices, value => { this.series = value }),
          h('div', { class: 'lb-legend' }, series.map(s => h('span', { key: s.name }, [swatch([h('path', { attrs: {
            d: 'M0 5H20', stroke: s.color, 'stroke-width': 2, 'stroke-dasharray': s.dash
          } })]), s.name])))
        ]),
        h('div', { class: 'lb-plot' }, [
          h('div', { class: 'lb-yaxis', attrs: { 'aria-hidden': true } }, [high, (high + low) / 2, low].map(v => h('span', format(v)))),
          h('div', {
            attrs: { role: 'slider', tabindex: 0, 'aria-label': seriesChoices[key] + ' and link states for ' + rangeTitles[this.range],
              'aria-valuemin': 0, 'aria-valuemax': shown.length - 1, 'aria-valuenow': selected ? shown.indexOf(index) : shown.length - 1,
              'aria-valuetext': details.map(([title, text]) => (title ? title + ': ' : '') + text).join('. ') },
            on: { keydown, pointermove: pick, pointerdown: pick, blur: () => { this.storedHover = null },
              pointerleave: event => { if (event.pointerType !== 'touch') this.storedHover = null } }
          }, [
            h('svg', { attrs: { viewBox: '0 0 600 100', preserveAspectRatio: 'none', 'aria-hidden': true } }, [
              h('path', { attrs: { d: 'M0 0H600 M0 50H600 M0 100H600', stroke: 'var(--divider)', 'stroke-width': 1, 'vector-effect': 'non-scaling-stroke' } }),
              ...lines, cursor(100)
            ]),
            marks.length ? h('div', { class: 'lb-marks', attrs: { 'aria-hidden': true } }, marks.map((e, i) => h('span', {
              key: i, style: { left: X(e.at) / 6 + '%', color: events[e.kind][2] }, attrs: { title: clock(e.at, true) + ' ' + describe(e) }
            }, events[e.kind][0]))) : null,
            ...paths.map(lane),
            h('div', { class: 'lb-axis lb-muted', attrs: { 'aria-hidden': true } }, ticks.map((time, i) => h('span', {
              key: time, class: { 'lb-minor': i % 2 === 1, 'lb-first': X(time) < 30, 'lb-last': X(time) > 570 }, style: { left: X(time) / 6 + '%' }
            }, this.range === 'week' ? weekday(time) : clock(time))))
          ]),
          h('div', { class: 'lb-readout' }, selected ? details.map(([title, text]) => h('div', [title ? h('strong', title + ' ') : null, text]))
            : [h('div', { class: 'lb-legend' }, [
              ...Object.entries(laneStates).map(([state, [label]]) => h('span', { key: state }, [swatch(samples[state]()), label])),
              h('span', { key: 'none' }, [swatch(samples.none()), 'No data']),
              ...kinds.map(kind => h('span', { key: kind }, [h('b', { style: { color: events[kind][2] } }, events[kind][0]),
                events[kind][1][0].toUpperCase() + events[kind][1].slice(1)]))
            ])]),
          this.storedError ? h('div', { class: 'lb-note lb-readout', attrs: { role: 'status' } }, this.storedError) : null
        ])
      ])
    },
    traffic(h, s) {
      const paths = Array.isArray(s.paths) ? s.paths : []
      const duration = Math.max(0, s.updated - s.since)
      const elapsed = [Math.floor(duration / 3600), Math.floor(duration / 60) % 60, duration % 60]
        .map(part => String(part).padStart(2, '0')).join(':')
      const included = paths.filter(p => p.priority !== 'never')
      const latency = (p, key) => p.online && p.rtt > 0 ? p[key].toFixed(1) + ' ms' : '–'
      const speed = (key, label) => h('div', [
        h('div', { class: 'lb-direction' }, [icon(h, key, colors[key]), label]),
        h('div', { class: 'lb-speed' }, speedValue(h, s[key + 'Rate'])), muted(h, total(s[key]) + ' this session')
      ])
      const mos = (p, scale = '') => p.online && p.mos > 0 ? p.mos.toFixed(2) + scale : '–'
      const stat = (key, label, value, note) => h('div', [
        h('div', { class: 'lb-stat' }, [
          h('span', { attrs: { role: 'img', 'aria-label': label, title: label } }, [icon(h, key, colors[key])]), value
        ]), muted(h, note)
      ])
      const path = p => {
        const excluded = p.priority === 'never'
        const color = excluded ? 'var(--text-weak)' : !p.online ? colors.bad : p.standby ? colors.waiting : colors.good
        const state = excluded ? 'Never' : !p.online ? 'Offline · Retrying…' : p.standby ? 'Standby' : 'Online'
        const device = p.name.startsWith('modem') ? 'modem' : p.name === 'tethering' || p.name === 'wwan' ? p.name : 'wan'
        const priority = priorities[p.effectivePriority || p.priority]
        const info = [priority, p.autoSocks && 'Auto SOCKS', p.online && p.isp, p.online && p.transportPolicy && transport(p)].filter(Boolean).join(' · ')
        return h('div', { class: 'lb-rule lb-link', key: p.device }, [
          h('div', { class: 'lb-header' }, [h('strong', [icon(h, device), linkName(p.name)]),
            h('span', [dot(h, color), state])]),
          excluded ? muted(h, 'Excluded from LinkBond') : info ? muted(h, info) : null,
          p.error ? h('div', { class: 'lb-note' }, p.error) : null,
          excluded ? null : h('div', { class: 'lb-stats' }, [
            stat('rx', 'Download', speedValue(h, p.rxRate), total(p.rx) + ' received'),
            stat('tx', 'Upload', speedValue(h, p.txRate), total(p.tx) + ' sent'),
            stat('delay', 'Round-trip delay', latency(p, 'rtt'), 'Quality ' + mos(p))
          ])
        ])
      }
      const metric = (label, value) => h('div', { class: 'lb-header' }, [muted(h, label), h('span', value)])
      const choice = this.config.transport && this.config.transport[this.config.mode]
      const transport = p => {
        if (!p.online) return 'Offline'
        if (p.udp) return 'UDP'
        const fallback = p.transportPolicy ? (choice || p.transportPolicy) !== 'tcp' : !p.mptcp && !p.autoSocks
        if (p.mptcp && !p.autoSocks) return fallback ? 'MPTCP (TCP fallback)' : 'MPTCP'
        return fallback ? 'TCP fallback' : 'TCP'
      }
      const details = p => h('div', { key: p.device }, [
        h('strong', linkName(p.name) + ' · ' + p.device),
        metric('Transport', (p.autoSocks ? 'Auto SOCKS · ' : '') + transport(p)),
        p.online && p.transportPolicy ? metric('Effective policy', transports[p.transportPolicy]) : null,
        metric('RTT', latency(p, 'rtt')), metric('Jitter', latency(p, 'jitter')),
        metric('Skipped copies', p.drops.toLocaleString()), metric('Reconnects', p.reconnects.toLocaleString()),
        metric('Voice quality (MOS)', mos(p, ' / 4.5'))
      ])
      return h('div', [
        h('div', { class: 'lb-split' }, [
          h('div', { class: 'lb-chart' }, [
            h('div', { class: 'lb-header' }, [h('h2', { class: 'lb-title' }, 'Live traffic'), muted(h, 'Session ' + elapsed)]),
            h('div', { class: 'lb-rates' }, [speed('rx', 'Download'), speed('tx', 'Upload')]),
            this.rangeButtons(h),
            this.range !== 'minute' ? this.storedGraph(h)
              : this.history.length > 1 ? this.graph(h) : h('div', { class: 'lb-empty' }, 'Collecting traffic data…')
          ]),
          h('div', { class: 'lb-links' }, [
            h('div', { class: 'lb-header' }, [h('h2', { class: 'lb-title' }, 'Internet connections'),
              included.length ? muted(h, included.filter(p => p.online).length + ' of ' + included.length + ' online') : null]),
            ...paths.map(path),
            paths.length ? null : h('div', { class: 'lb-note' }, 'Connect a WAN in the router’s Internet settings.')
          ])
        ]),
        h('details', { class: 'lb-rule lb-details' }, [
          h('summary', 'Technical details'),
          h('div', { class: 'lb-grid lb-gap' }, [h('div', [
            h('strong', 'Session'), metric('Server IPv4', s.server), metric('Active mode', modes[s.mode]),
            choice ? metric(transportLabel(this.config.mode), transports[choice]) : null,
            metric('Download duplicates', s.duplicates.toLocaleString()), metric('Upload duplicates', s.remoteDuplicates.toLocaleString()),
            h('div', { class: 'lb-note' }, s.message)
          ]), ...included.map(details)])
        ])
      ])
    }
  },
  render(h) {
    const card = (key, content) => h('gl-card', { key, class: 'lb-card' }, [content])
    const page = (...cards) => h('div', { class: 'lb' }, [
      h('style', css), h('gl-title', { props: { title: 'LinkBond' }, attrs: { role: 'heading', 'aria-level': '1' } }), ...cards
    ])
    const heading = text => h('h2', { class: 'lb-title lb-large', ref: 'heading', attrs: { tabindex: -1 } }, text)
    const status = text => card('status', h('div', { attrs: { role: 'status' } }, text))
    if (this.unavailable) return page(status('Could not reach LinkBond. Check the router connection. Retrying…'))
    if (!this.config) return page(status('Loading LinkBond…'))
    const { enabled, paired, setupError, status: s, profile } = this.config
    const servers = s.servers || {}
    const settings = this.draft || saved(this.config)
    const selected = typeof servers[settings.profile] === 'string'
    const first = paired === false && !enabled && !this.waiting && !setupError
    const step = first ? 1 : !this.setup || setupError ? 0 : enabled ? 3 : 2
    const progress = step ? card('steps', h('ol', { class: 'lb-steps', attrs: { 'aria-label': 'LinkBond setup' } },
      ['Pair server', 'Choose settings', 'Test connection'].map((text, i) => h('li', {
        attrs: { 'aria-current': i + 1 === step ? 'step' : null }
      }, [h('b', i + 1 < step ? '✓' : String(i + 1)), text])))) : null
    if (this.editing) return page(card('profile', this.profileForm(h)))
    if (first || this.adding) return page(progress, card('pair', this.pairForm(h, first)))
    const controls = step === 2 ? null : card('connection', this.controls(h, settings, servers, selected, heading))
    if (setupError) return page(controls)
    if (!Object.keys(servers).length) {
      const waiting = this.waiting ? 'Paired. Waiting for the router to load the server.' : 'Waiting for the server list.'
      return page(progress, controls, status(waiting + ' If it does not load, restart the LinkBond service on your router.'))
    }
    return page(progress, controls,
      enabled && s.profile === profile && s.since ? card('traffic', this.traffic(h, s)) : null,
      card('settings', this.settingsForm(h, settings, servers, selected, heading)))
  }
}
