-- Run without a router, using only in-memory UCI, lease and process fixtures.
local enabled, paired = '0', false
local values = { mode = 'balanced', profile = 'vps' }
local cursor, writes = {}, 0
function cursor:get(config, section, option)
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
        encode = function(p) assert(p.code == code and p.label == 'Office'); return 'request' end,
        decode = function(data)
            if data == 'status' then return status end
            assert(data == 'paired')
            return {ok = true, profile = 'vps'}
        end
    }
end
local files = {
    ['/tmp/dhcp.leases'] = {'0 mac 192.0.2.10 Work *', '1 mac 192.0.2.12 Old *', '0 mac 198.51.100.5 Guest *'}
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
local calls = 0
ngx = { pipe = { spawn = function(argv)
    calls = calls + 1
    local test = argv[1] == '/usr/bin/curl'
    if not test then assert(#argv == 2 and argv[2] == 'router-pair') end
    return {
        write = function(_, data) assert(data == 'request\n'); return #data end,
        stdout_read_all = function() return test and '203.0.113.10' or 'paired' end,
        wait = function() return true end
    }
end } }
local rpc = dofile('rpc.lua')
local cfg = rpc.get_config()
assert(not cfg.paired and #cfg.devices == 1 and cfg.devices[1].name == 'Work')
assert(not next(cfg.priorities) and table.concat(cfg.links, ' ') == 'wan secondwan')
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
many.wan33 = nil
assert(save(many).ok)
assert(save({wan = 'primary', secondwan = 'secondary', modem_1 = 'auto', ['usb.0-b'] = 'never', lost = 'backup'}).ok)
assert(values.priorities == 'lost:backup modem_1:auto secondwan:secondary usb.0-b:never wan:primary')
assert(save(nil).ok)
cfg = rpc.get_config()
assert(cfg.priorities.lost == 'backup' and cfg.priorities['usb.0-b'] == 'never' and cfg.priorities.modem_1 == 'auto')
assert(save({}).ok and values.priorities == nil and save({}).ok)
assert(rpc.pair({code = 'invalid'}).error and calls == 0)
enabled = '1'
local pair = {code = code, label = 'Office'}
assert(rpc.pair(pair).error and calls == 0)
enabled = '0'
assert(rpc.pair(pair).ok and calls == 1)
paired, enabled = true, '1'
assert(rpc.get_config().paired and rpc.test().ok)
status.server = '203.0.113.11'
assert(not rpc.test().ok)
status.server = '192.168.10.11'
assert(rpc.test().ok)
print('Router pairing, lease filtering, priorities and connection tests passed.')
