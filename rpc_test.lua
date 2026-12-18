-- Run without a router, using only in-memory UCI, lease and process fixtures.
local enabled, paired = '0', false
local values = { mode = 'balanced', profile = 'vps' }
local cursor = {}
function cursor:get(config, section, option)
    if config == 'network' then
        return ({ipaddr = '192.0.2.1', netmask = '255.255.255.0'})[option]
    end
    if option == 'enabled' then return enabled end
    return values[option]
end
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
io.open = function(path)
    if path == '/tmp/dhcp.leases' then
        return { close = function() end, lines = function()
            local leases = {'0 mac 192.0.2.10 Work *', '1 mac 192.0.2.12 Old *', '0 mac 198.51.100.5 Guest *'}
            local i = 0
            return function() i = i + 1; return leases[i] end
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
print('Router pairing, lease filtering and connection tests passed.')
