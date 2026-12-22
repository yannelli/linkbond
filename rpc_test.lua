-- Run without a router, using only in-memory UCI, lease and process fixtures.
local enabled, paired = '0', false
local values = { mode = 'balanced', profile = 'vps' }
local cursor, writes = {}, 0
local socks_port
function cursor:get(config, section, option)
    if config == 'autosocks' then
        assert(section == 'main' and option == 'port')
        return socks_port
    end
    if config == 'network' then
        if option == 'proto' then return ({wan = 'dhcp', secondwan = 'dhcp'})[section] end
        return ({ipaddr = '192.0.2.1', netmask = '255.255.255.0'})[option]
    end
    if option == 'enabled' then return enabled end
    return values[option]
end
function cursor:set(config, section, option, value)
    assert(config == 'linkbond' and section == 'main')
    writes = writes + 1
    if option == 'enabled' then enabled = value else values[option] = value end
    return true
end
function cursor:delete(config, section, option)
    assert(values[option] ~= nil)
    return self:set(config, section, option, nil)
end
function cursor:commit(config) return config == 'linkbond' end
package.preload.uci = function() return { cursor = function() return cursor end } end
local code = 'LB1-' .. string.rep('a_', 24)
local status = { state = 'single', profile = 'vps', server = '203.0.113.10', updated = os.time(), since = 1 }
package.preload.cjson = function()
    return {
        encode = function(p)
            if p.profile then
                assert(p.profile == 'home' and p.label == 'House' and p.address == '192.0.2.9')
                assert(p.oldLabel == 'Home' and p.oldAddress == '192.0.2.2')
                return 'profile'
            end
            assert(p.code == code and p.label == 'Office')
            return 'request'
        end,
        decode = function(data)
            if data == 'status' then return status end
            if data == 'saved' then return {ok = true, profile = 'home'} end
            assert(data == 'paired')
            return {ok = true, profile = 'vps'}
        end
    }
end
local files = {
    ['/tmp/dhcp.leases'] = {'0 02:00:00:00:00:10 192.0.2.10 Work *', '1 02:00:00:00:00:12 192.0.2.12 Old *',
        '0 02:00:00:00:00:05 198.51.100.5 Guest *', '0 02:00:00:00:00:01 192.0.2.1 Router *'}
}
io.open = function(path)
    if files[path] then
        return { close = function() end, lines = function()
            local i = 0
            return function() i = i + 1; return files[path][i] end
        end }
    end
    if paired then
        return { close = function() end, read = function() return 'status' end }
    end
end
local calls, during_test, speed_args, speed_output = 0
ngx = { pipe = { spawn = function(argv)
    calls = calls + 1
    local test = argv[1] == '/usr/bin/curl'
    local speed = argv[2] == 'router-speed'
    local profile = argv[2] == 'router-profile'
    if speed then speed_args = table.concat(argv, ' ')
    elseif not test then assert(#argv == 2 and argv[1] == '/usr/bin/linkbond' and (profile or argv[2] == 'router-pair')) end
    return {
        write = function(_, data) assert(data == (profile and 'profile\n' or 'request\n')); return #data end,
        stdout_read_all = function()
            if speed then return speed_output end
            if profile then return 'saved' end
            return test and '203.0.113.10' or 'paired'
        end,
        wait = function()
            if (test or speed) and during_test then during_test() end
            return true
        end
    }
end } }
local rpc = dofile('rpc.lua')
local cfg = rpc.get_config()
assert(not cfg.paired and #cfg.devices == 1 and cfg.devices[1].name == 'Work' and cfg.devices[1].mac == '02:00:00:00:00:10')
assert(cfg.client == '' and #cfg.clients == 0 and #cfg.networks == 1 and cfg.networks[1] == '192.0.2.0/24')
assert(not next(cfg.priorities) and table.concat(cfg.links, ' ') == 'wan secondwan')
assert(cfg.hasAutoSocks == false and not next(cfg.socksLinks))
assert(cfg.tailscale == false and cfg.wireguard == false and cfg.vpnFallback == 'wan')
assert(cfg.transport.balanced == 'auto' and cfg.transport.bonded == 'auto' and cfg.transport.redundant == 'auto')
for _, invalid in ipairs({false, 'tcp', {'auto'}, {single = 'tcp'}, {balanced = true}, {bonded = 'udp'},
        {balanced = 'speed', redundant = ''}, {redundant = 'latency', other = 'auto'}}) do
    assert(rpc.set_config({enabled = false, client = '192.0.2.10', transport = invalid}).error and writes == 0)
end
for _, invalid in ipairs({{tailscale = '1'}, {wireguard = 0}, {tailscale = true, wireguard = {}},
        {vpnFallback = false}, {tailscale = true, wireguard = true, vpnFallback = 'allow'}}) do
    invalid.enabled, invalid.client, invalid.priorities = false, '192.0.2.10', {wan = 'backup'}
    assert(rpc.set_config(invalid).error and writes == 0)
end
files['/proc/gl-kmwan/status'] = {
    'Interface Netdev Ifindex State Track', ' wan eth0 2 up ping', 'modem_1 usb0 7 down ping', 'bad/name usb1 8 up ping'
}
assert(table.concat(rpc.get_config().links, ' ') == 'wan secondwan modem_1')
local function save(priorities)
    return rpc.set_config({enabled = false, client = '', priorities = priorities})
end
local many = {}
for i = 1, 33 do many['wan' .. i] = 'backup' end
for _, invalid in ipairs({false, 'wan:never', {'never'}, {wan = false}, {wan = 'other'}, {['-bad'] = 'never'},
        {['bad name'] = 'auto'}, {[string.rep('x', 33)] = 'primary'}, many}) do
    assert(save(invalid).error and writes == 0)
end
local function save_socks(links)
    return rpc.set_config({enabled = false, client = '192.0.2.10', priorities = {wan = 'backup'}, socksLinks = links})
end
local too_many = {}
for i = 1, 33 do too_many['wan' .. i] = true end
for _, invalid in ipairs({false, 'wan', {'wan'}, {wan = false}, {wan = 1}, {wan = 'true'}, {['-bad'] = true},
        {['bad name'] = true}, {[string.rep('x', 33)] = true}, too_many}) do
    assert(save_socks(invalid).error and writes == 0)
end
socks_port = '1080'
assert(rpc.get_config().hasAutoSocks == true)
too_many.wan33 = nil
assert(save_socks(too_many).ok)
local required = save_socks({wan = true, ['usb.0-b'] = true, modem_1 = true})
assert(required.ok and required.socksLinks.wan and values.socks_links == 'modem_1 usb.0-b wan')
assert(values.priorities == 'wan:backup' and values.client == '192.0.2.10')
socks_port = nil
local omitted = save(nil)
assert(omitted.ok and omitted.socksLinks == nil)
cfg = rpc.get_config()
assert(not cfg.hasAutoSocks and cfg.socksLinks['usb.0-b'] and cfg.socksLinks.modem_1 and cfg.socksLinks.wan)
local reset = save_socks({})
assert(reset.ok and not next(reset.socksLinks) and values.socks_links == nil and save_socks({}).ok)
many.wan33 = nil
assert(save(many).ok)
assert(save({wan = 'primary', secondwan = 'secondary', modem_1 = 'auto', ['usb.0-b'] = 'never', lost = 'backup'}).ok)
assert(values.priorities == 'lost:backup modem_1:auto secondwan:secondary usb.0-b:never wan:primary')
assert(save(nil).ok)
cfg = rpc.get_config()
assert(cfg.priorities.lost == 'backup' and cfg.priorities['usb.0-b'] == 'never' and cfg.priorities.modem_1 == 'auto')
assert(save({}).ok and values.priorities == nil and save({}).ok)
assert(values.tailscale == nil and values.wireguard == nil and values.vpn_fallback == nil)
local result = rpc.set_config({enabled = false, client = '', tailscale = true, wireguard = true, vpnFallback = 'block'})
assert(result.ok and result.tailscale and result.wireguard and result.vpnFallback == 'block')
assert(values.tailscale == '1' and values.wireguard == '1' and values.vpn_fallback == 'block')
assert(save(nil).ok)
cfg = rpc.get_config()
assert(cfg.tailscale and cfg.wireguard and cfg.vpnFallback == 'block')
result = rpc.set_config({enabled = false, client = '', tailscale = false})
assert(result.ok and result.tailscale == false and result.wireguard == nil and result.vpnFallback == nil)
assert(values.tailscale == '0' and values.wireguard == '1' and values.vpn_fallback == 'block')
assert(rpc.set_config({enabled = false, client = '', vpnFallback = 'wan'}).ok)
assert(values.tailscale == '0' and values.wireguard == '1' and values.vpn_fallback == 'wan')
assert(rpc.set_config({enabled = false, client = '', wireguard = false}).ok)
assert(values.wireguard == '0')
result = rpc.set_config({enabled = false, client = '', transport = {balanced = 'latency', bonded = 'speed', redundant = 'tcp'}})
assert(result.ok and result.transport.balanced == 'latency' and result.transport.bonded == 'speed' and result.transport.redundant == 'tcp')
assert(values.transport_balanced == 'latency' and values.transport_bonded == 'speed' and values.transport_redundant == 'tcp')
result = rpc.set_config({enabled = false, client = '', transport = {balanced = 'auto'}})
assert(result.ok and result.transport.balanced == 'auto' and result.transport.bonded == nil)
assert(save(nil).ok and values.transport_balanced == 'auto')
cfg = rpc.get_config()
assert(cfg.transport.balanced == 'auto' and cfg.transport.bonded == 'speed' and cfg.transport.redundant == 'tcp')
values.transport_redundant = 'unsupported'
assert(rpc.get_config().transport.redundant == 'auto')
values.transport_redundant = nil
local function scope(enable, clients, client)
    return rpc.set_config({enabled = enable, client = client or '', clients = clients})
end
local many_hosts, too_many_hosts = {}, {}
for i = 2, 66 do too_many_hosts[#too_many_hosts + 1] = '192.0.2.' .. i end
for i = 1, 64 do many_hosts[i] = too_many_hosts[i] end
writes = 0
for _, invalid in ipairs({'192.0.2.10', {'192.0.2.10', 'x'}, {bad = '192.0.2.10'}, {false}, {'192.0.2.1'}, {'192.0.2.0'},
        {'192.0.2.255'}, {'192.0.2.010'}, {'192.0.2.256'}, {'192.0.2.10/'}, {'192.0.2.0/024'}, {'192.0.2.0/0'},
        {'0.0.0.0/0'}, {'224.0.0.0/4'}, {'127.0.0.1'}, {'198.51.100.5'}, {'192.0.2.65/26'}, {'192.0.2.0/23'},
        {'192.0.2.10', '192.0.2.10'}, {'192.0.2.0/25', '192.0.2.10'}, {'192.0.2.10', '192.0.2.10/32'}, {'192.0.2.10 192.0.2.11'}, too_many_hosts}) do
    local result = scope(true, invalid)
    assert(result.error and writes == 0, tostring(invalid[1]))
end
assert(scope(true, too_many_hosts).error == 'Choose up to 64 devices and networks.')
assert(scope(true, {'192.0.2.65/26'}).error == '192.0.2.65/26 is not a network address. Use 192.0.2.64/26.')
assert(scope(true, {'192.0.2.0/25', '192.0.2.10/32'}).error == '192.0.2.10 overlaps 192.0.2.0/25.')
assert(scope(true, many_hosts).ok and #values.clients == 64)
result = scope(false, {'192.0.2.10', '192.0.2.64/26', '192.0.2.200/32', '192.0.2.128/30'})
assert(result.ok and table.concat(result.clients, ' ') == '192.0.2.10 192.0.2.64/26 192.0.2.200 192.0.2.128/30')
assert(table.concat(values.clients, ' ') == values.client and values.client == '192.0.2.10 192.0.2.64/26 192.0.2.200 192.0.2.128/30')
cfg = rpc.get_config()
assert(cfg.client == values.client and #cfg.clients == 4 and cfg.clients[2] == '192.0.2.64/26')
-- A cached older dashboard sends one address or none in client.
assert(rpc.set_config({enabled = false, client = '192.0.2.20'}).ok and values.client == '192.0.2.20' and #values.clients == 1)
assert(rpc.set_config({enabled = false, client = ''}).ok and values.client == nil and values.clients == nil)
assert(rpc.set_config({enabled = false, client = '192.0.2.10 192.0.2.64/26'}).ok and #values.clients == 2)
-- An older package changed client after the list was saved.
values.client = '192.0.2.30'
cfg = rpc.get_config()
assert(cfg.client == '192.0.2.30' and #cfg.clients == 1 and cfg.clients[1] == '192.0.2.30')
values.client = nil
assert(#rpc.get_config().clients == 0)
-- Saved entries outside a changed LAN block only a change or turning on.
values.client, values.clients = '198.51.100.5', nil
writes = 0
assert(rpc.set_config({enabled = false, client = '198.51.100.5'}).ok and values.clients[1] == '198.51.100.5')
assert(scope(true, {'198.51.100.5'}).error == '198.51.100.5 is not a device or network on the main LAN.')
assert(scope(false, {'198.51.100.6'}).error)
assert(scope(false, {}).ok and values.client == nil and values.clients == nil)
assert(rpc.pair({code = 'invalid'}).error and calls == 0)
enabled = '1'
local pair = {code = code, label = 'Office'}
assert(rpc.pair(pair).error and calls == 0)
enabled = '0'
assert(rpc.pair(pair).ok and calls == 1)
local edit = {profile = 'home', label = 'House', address = '192.0.2.9'}
assert(not rpc.get_config().canEditProfile and rpc.set_profile(edit).error)
paired = true
status.servers = {vps = 'Office', home = 'Home'}
status.serverAddresses = {vps = '203.0.113.10', home = '192.0.2.2'}
assert(rpc.set_profile(edit).error)
status.state, status.updated = 'off', os.time() - 20
assert(not rpc.get_config().canEditProfile and rpc.set_profile(edit).error)
status.updated, enabled = os.time(), '1'
assert(rpc.set_profile(edit).error)
enabled = '0'
for key, value in pairs({label = '-bad', address = '192.0.2.09', profile = '../home', oldLabel = 'Stale', oldAddress = '192.0.2.1'}) do
    local old = edit[key]
    edit[key] = value
    assert(rpc.set_profile(edit).error)
    edit[key] = old
end
assert(rpc.set_profile({profile = 'missing', label = 'House', address = '192.0.2.9'}).error and calls == 1)
local saved_writes = writes
assert(rpc.get_config().canEditProfile and rpc.set_profile(edit).profile == 'home' and calls == 2 and writes == saved_writes)
status.state, enabled = 'single', '1'
assert(rpc.get_config().paired and rpc.test().ok)
status.server = '203.0.113.11'
assert(not rpc.test().ok)
status.server = '192.168.10.11'
assert(rpc.test().ok)
during_test = function() values.tailscale = '1' end
assert(not rpc.test().ok)
during_test = nil
status.paths = {
    {device = 'eth0', name = 'wan', online = true, priority = 'primary', reconnects = 0},
    {device = 'usb0', name = 'tethering', online = true, priority = 'secondary', standby = true, reconnects = 0},
    {device = 'eth1', online = false}, {device = 'eth2', online = true, priority = 'never'}
}
local function speed(device, direction, since)
    return rpc.speed({profile = 'vps', since = since or 1, device = device, direction = direction})
end
local before = calls
for _, dev in ipairs({'usb0', 'eth1', 'eth2', 'lo', 'eth0;ls', 'br-lan'}) do
    assert(speed(dev, 'download').stop)
end
assert(speed('eth0', 'invalid').stop and speed('tunbond', 'upload', 2).stop)
enabled = '0'
assert(speed('eth0', 'download').stop and before == calls)
enabled, speed_output = '1', '3456000\n'
assert(speed('eth0', 'download').bytesPerSecond == 3456000)
assert(speed_args == '/usr/bin/linkbond router-speed eth0 download')
assert(speed('tunbond', 'upload').ok and speed_args == '/usr/bin/linkbond router-speed tunbond upload')
speed_output = 'rate-limited\n'
local limited = speed('tunbond', 'download')
assert(limited.stop and limited.keepResults and limited.message:match('Cloudflare'))
speed_output = 'busy\n'
assert(speed('eth0', 'upload').stop)
speed_output = ''
assert(not speed('tunbond', 'upload').ok)
speed_output = '1234\n'
during_test = function() status.paths[2].standby = false end
assert(speed('tunbond', 'download').ok)
during_test = function() status.paths[1].reconnects = 1 end
assert(speed('eth0', 'download').stop)
during_test = function() status.paths[1].autoSocks = true end
assert(speed('eth0', 'download').stop)
assert(speed('eth0', 'download').ok)
during_test = function() status.paths[1].autoSocks = false end
assert(speed('tunbond', 'upload').stop)
during_test = function() status.state = 'off' end
assert(speed('tunbond', 'download').stop)
local views, opened = {}, 0
local open = io.open
io.open = function(path, mode)
    if views[path] == nil then return open(path, mode) end
    opened = opened + 1
    local data = views[path]
    return data and { close = function() end, read = function(_, size) assert(size == 524288); return data end }
end
local cjson = require 'cjson'
local decode = cjson.decode
cjson.decode = function(data)
    local view = { start = 1700000000, width = 30, tunnel = {}, paths = {}, events = {} }
    if data == 'hour' or data == 'day' then view.range = data; return view end
    if data == 'partial' then return { range = 'week', start = 1 } end
    if data == 'truncated' then error('Expected value') end
    return decode(data)
end
views['/var/run/linkbond-history-hour.json'] = false
for _, invalid in ipairs({false, 'hour', {}, {range = 'minute'}, {range = 'year'}, {range = {}}}) do
    assert(rpc.history(invalid).error == 'Choose a valid history range.')
end
assert(opened == 0 and rpc.history({range = 'hour'}).error:match('^Waiting'))
views['/var/run/linkbond-history-hour.json'] = 'hour'
local history = rpc.history({range = 'hour'})
assert(history.range == 'hour' and history.width == 30 and math.abs(history.now - os.time()) <= 1)
views['/var/run/linkbond-history-day.json'] = 'hour'
views['/var/run/linkbond-history-week.json'] = 'partial'
assert(rpc.history({range = 'day'}).error and rpc.history({range = 'week'}).error)
views['/var/run/linkbond-history-week.json'] = 'truncated'
assert(rpc.history({range = 'week'}).error == 'Could not read the connection history.')
print('Router pairing, server edits, lease filtering, device lists, transport, priorities, Auto SOCKS, VPN settings, connection, speed tests and history passed.')
