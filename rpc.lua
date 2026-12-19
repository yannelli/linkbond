local uci = require 'uci'
local json = require 'cjson'
local M = {}
local modes = { redundant = true, bonded = true, balanced = true }
local priorities = { primary = true, auto = true, secondary = true, backup = true, never = true }

local function valid_link(name)
    return type(name) == 'string' and #name <= 32 and name:match('^[A-Za-z0-9][A-Za-z0-9_.-]*$')
end

local function saved_priorities(c)
    local result = {}
    local saved = c:get('linkbond', 'main', 'priorities')
    if type(saved) ~= 'string' then return result end
    for entry in saved:gmatch('%S+') do
        local name, priority = entry:match('^([^:]+):(.+)$')
        if valid_link(name) and priorities[priority] then result[name] = priority end
    end
    return result
end

local function saved_socks_links(c)
    local result = {}
    local saved = c:get('linkbond', 'main', 'socks_links')
    if type(saved) ~= 'string' then return result end
    for name in saved:gmatch('%S+') do
        if valid_link(name) then result[name] = true end
    end
    return result
end

local function encode_links(values, choices)
    if type(values) ~= 'table' then return nil end
    local names = {}
    for name, value in pairs(values) do
        if #names >= 32 or not valid_link(name) then return nil end
        if choices then
            if not choices[value] then return nil end
        elseif value ~= true then return nil end
        names[#names + 1] = name
    end
    table.sort(names)
    if choices then
        for i, name in ipairs(names) do names[i] = name .. ':' .. values[name] end
    end
    return table.concat(names, ' ')
end

local function save_links(c, option, encoded)
    if not encoded then return true end
    if encoded ~= '' then return c:set('linkbond', 'main', option, encoded) end
    return not c:get('linkbond', 'main', option) or c:delete('linkbond', 'main', option)
end

local function links(c)
    local names, seen = {}, {}
    local function add(name)
        if valid_link(name) and not seen[name] then
            names[#names + 1] = name
            seen[name] = true
        end
    end
    for _, name in ipairs({'wan', 'secondwan', 'wwan', 'tethering'}) do
        if c:get('network', name, 'proto') then add(name) end
    end
    local file = io.open('/proc/gl-kmwan/status', 'r')
    if file then
        for line in file:lines() do
            local name, index = line:match('^%s*(%S+)%s+%S+%s+(%S+)')
            if tonumber(index) then add(name) end
        end
        file:close()
    end
    return names
end

local function ipv4(address)
    if type(address) ~= 'string' or #address > 15 or not address:match('^%d+%.%d+%.%d+%.%d+$') then return nil end
    local value = 0
    for part in address:gmatch('%d+') do
        if tonumber(part) > 255 or (#part > 1 and part:sub(1, 1) == '0') then return nil end
        value = value * 256 + tonumber(part)
    end
    return value
end

local function valid_client(c, client)
    if client == '' then return true end
    local ip = ipv4(client)
    local lan = c:get('network', 'lan', 'ipaddr')
    if type(lan) == 'table' then lan = lan[1] end
    if not ip or type(lan) ~= 'string' then return false end
    local address, prefix = lan:match('^([^/]+)/(%d%d?)$')
    local router = ipv4(address or lan)
    local mask = ipv4(c:get('network', 'lan', 'netmask'))
    if prefix then
        if tonumber(prefix) > 32 then return false end
        mask = 2^32 - 2^(32 - tonumber(prefix))
    end
    if not router or ip == router or not mask or mask == 0 then return false end
    local size = 2^32 - mask
    local network = router - router % size
    return 2^32 % size == 0 and ip > network and ip < network + size - 1
end

local function status(enabled)
    local file = io.open('/var/run/linkbond.json', 'r')
    if file then
        local ok, s = pcall(json.decode, file:read('*a'))
        file:close()
        if ok and type(s) == 'table' and type(s.updated) == 'number' and math.abs(os.time() - s.updated) < 10 then
            return s
        end
    end
    if not enabled then return { state = 'off' } end
    return { state = 'error', message = 'Waiting for a status update from the LinkBond service.' }
end

local function saved_profile(c)
    return c:get('linkbond', 'main', 'profile') or 'vps'
end

local function present(name)
    local f = io.open('/etc/linkbond/' .. name, 'r')
    if not f then return false end
    f:close()
    return true
end

local function devices(c)
    local list = {}
    local f = io.open('/tmp/dhcp.leases', 'r')
    if not f then return list end
    for line in f:lines() do
        local expires, ip, name = line:match('^(%d+)%s+%S+%s+(%S+)%s+(%S+)')
        if ip and (expires == '0' or tonumber(expires) > os.time()) and valid_client(c, ip) then
            list[#list + 1] = { ip = ip, name = name ~= '*' and name or '' }
        end
    end
    f:close()
    return list
end

function M.get_config()
    local c = uci.cursor()
    local enabled = c:get('linkbond', 'main', 'enabled') == '1'
    local mode = c:get('linkbond', 'main', 'mode')
    local socks_port = c:get('autosocks', 'main', 'port')
    local server, peer = present('server'), present('peer.pem')
    local key, cert = present('key.pem'), present('local.pem')
    local incomplete = server ~= peer or key ~= cert or (server and not key)
    return {
        paired = server and peer and key and cert,
        setupError = incomplete and 'Some pairing files are missing. Restore your LinkBond backup before continuing.' or '',
        devices = devices(c),
        links = links(c),
        priorities = saved_priorities(c),
        hasAutoSocks = type(socks_port) == 'string',
        socksLinks = saved_socks_links(c),
        enabled = enabled,
        tailscale = c:get('linkbond', 'main', 'tailscale') == '1',
        wireguard = c:get('linkbond', 'main', 'wireguard') == '1',
        vpnFallback = c:get('linkbond', 'main', 'vpn_fallback') == 'block' and 'block' or 'wan',
        client = c:get('linkbond', 'main', 'client') or '',
        mode = modes[mode] and mode or 'redundant',
        profile = saved_profile(c),
        status = status(enabled)
    }
end

function M.pair(p)
    if type(p) ~= 'table' or type(p.code) ~= 'string' or #p.code ~= 52
        or not p.code:match('^LB1%-[A-Za-z0-9_-]+$') then
        return { error = 'Paste the entire code from the server, starting with LB1-.' }
    end
    if p.label ~= nil and (type(p.label) ~= 'string' or #p.label > 32) then
        return { error = 'Use a server name of up to 32 characters.' }
    end
    if uci.cursor():get('linkbond', 'main', 'enabled') == '1' then
        return { error = 'Turn off LinkBond before pairing another server.' }
    end
    local proc = ngx.pipe.spawn({ '/usr/bin/linkbond', 'router-pair' }, { stdout_read_timeout = 17000 })
    if not proc then return { error = 'Could not start pairing. Reload the page and try again.' } end
    local request = json.encode({ code = p.code, label = p.label or '' }) .. '\n'
    if not proc:write(request) then return { error = 'Could not send the code. Try again.' } end
    local data = proc:stdout_read_all()
    local ok = proc:wait()
    local valid, result = pcall(json.decode, data)
    if ok and valid and type(result) == 'table' then return result end
    return { error = 'Could not confirm pairing. Reload this page and check the server.' }
end

function M.set_config(p)
    if type(p) ~= 'table' or type(p.enabled) ~= 'boolean' or type(p.client) ~= 'string'
        or (p.mode ~= nil and not modes[p.mode])
        or (p.profile ~= nil and type(p.profile) ~= 'string') then
        return { error = 'Check the LinkBond settings.' }
    end
    if (p.tailscale ~= nil and type(p.tailscale) ~= 'boolean')
        or (p.wireguard ~= nil and type(p.wireguard) ~= 'boolean')
        or (p.vpnFallback ~= nil and p.vpnFallback ~= 'wan' and p.vpnFallback ~= 'block') then
        return { error = 'Check the VPN routing settings.' }
    end
    local encoded, socks
    if p.priorities ~= nil then
        encoded = encode_links(p.priorities, priorities)
        if not encoded then return { error = 'Choose valid priorities for up to 32 links.' } end
    end
    if p.socksLinks ~= nil then
        socks = encode_links(p.socksLinks)
        if not socks then return { error = 'Choose up to 32 valid links for Auto SOCKS.' } end
    end
    local c = uci.cursor()
    local profile = p.profile
    if not p.enabled and profile == saved_profile(c) then profile = nil end
    if profile then
        local servers = status(p.enabled).servers
        if type(servers) ~= 'table' or type(servers[profile]) ~= 'string' then
            return { error = 'Choose an available LinkBond server.' }
        end
    end
    local previous = c:get('linkbond', 'main', 'client')
    if (p.enabled or p.client ~= previous) and not valid_client(c, p.client) then
        return { error = 'Enter a device IPv4 address on the main LAN.' }
    end
    if p.client == '' then
        if previous and not c:delete('linkbond', 'main', 'client') then
            return { error = 'Could not clear the client address.' }
        end
    elseif not c:set('linkbond', 'main', 'client', p.client) then
        return { error = 'Could not save the client address.' }
    end
    if not save_links(c, 'priorities', encoded) then
        return { error = 'Could not save link priorities.' }
    end
    if not save_links(c, 'socks_links', socks) then
        return { error = 'Could not save Auto SOCKS links.' }
    end
    if not c:set('linkbond', 'main', 'enabled', p.enabled and '1' or '0')
        or (p.mode and not c:set('linkbond', 'main', 'mode', p.mode))
        or (profile and not c:set('linkbond', 'main', 'profile', profile))
        or (p.tailscale ~= nil and not c:set('linkbond', 'main', 'tailscale', p.tailscale and '1' or '0'))
        or (p.wireguard ~= nil and not c:set('linkbond', 'main', 'wireguard', p.wireguard and '1' or '0'))
        or (p.vpnFallback and not c:set('linkbond', 'main', 'vpn_fallback', p.vpnFallback))
        or not c:commit('linkbond') then
        return { error = 'Could not save LinkBond settings.' }
    end
    return { ok = true, tailscale = p.tailscale, wireguard = p.wireguard, vpnFallback = p.vpnFallback, socksLinks = p.socksLinks }
end

local function active_status()
    local config = M.get_config()
    local s = config.status
    local active = s.state == 'single' or s.state == 'redundant' or s.state == 'bonded'
    local settled = config.mode == 'balanced' or config.mode == s.mode
    if config.enabled and active and settled and config.profile == s.profile and ipv4(s.server) then
        return s, config
    end
end

local function speed_paths(s, device)
    if not s or type(s.paths) ~= 'table' then return end
    local paths, allowed = {}, false
    for _, path in ipairs(s.paths) do
        if path.online and path.priority ~= 'never' then
            if not path.standby and (device == 'tunbond' or path.device == device) then allowed = true end
            paths[#paths + 1] = table.concat({path.name, path.device, path.priority, path.reconnects, path.autoSocks and 1 or 0}, ':')
        end
    end
    if allowed then return table.concat(paths, ',') end
end

function M.speed(p)
    local changed = {ok = false, stop = true, message = 'The connection changed. Run the speed test again.'}
    if type(p) ~= 'table' or not valid_link(p.device) or (p.direction ~= 'download' and p.direction ~= 'upload') then
        return {ok = false, stop = true, message = 'Choose an active link and a test direction.'}
    end
    local s, config = active_status()
    local paths = speed_paths(s, p.device)
    if not paths or not s.since or s.since ~= p.since or s.profile ~= p.profile then return changed end
    local proc = ngx.pipe.spawn({ '/usr/bin/linkbond', 'router-speed', p.device, p.direction }, { stdout_read_timeout = 9000 })
    if not proc then return {ok = false, stop = true, message = 'Could not start the speed test.'} end
    local data = proc:stdout_read_all()
    local ok = proc:wait()
    local current, saved = active_status()
    if speed_paths(current, p.device) ~= paths or current.since ~= s.since or current.profile ~= s.profile
        or current.server ~= s.server or current.mode ~= s.mode or saved.mode ~= config.mode then return changed end
    if data and data:match('^busy%s*$') then
        return {ok = false, stop = true, message = 'Another test or setup is running. Try again later.'}
    end
    local rate = tonumber(data)
    if not ok or not rate or rate <= 0 then return {ok = false, message = 'Could not measure this transfer.'} end
    return {ok = true, bytesPerSecond = rate}
end

function M.test()
    local s, config = active_status()
    if not s then
        return { ok = false, message = 'Connect LinkBond before running the test.' }
    end
    local proc = ngx.pipe.spawn({ '/usr/bin/curl', '-4', '--interface', 'tunbond', '--max-time', '8',
        '-fsS', 'https://ip.openmptcprouter.com' }, { stdout_read_timeout = 10000 })
    if not proc then return { ok = false, message = 'Could not start the connection test.' } end
    local data = proc:stdout_read_all()
    local ok = proc:wait()
    local current, saved = active_status()
    if not current or current.profile ~= s.profile or current.server ~= s.server or current.since ~= s.since
        or config.tailscale ~= saved.tailscale or config.wireguard ~= saved.wireguard or config.vpnFallback ~= saved.vpnFallback then
        return { ok = false, message = 'The connection changed. Run the test again.' }
    end
    local address = data and data:match('^%s*([%d.]+)%s*$')
    if not ok or not ipv4(address) then return { ok = false, message = 'Could not verify the public IPv4 address.' } end
    local first, second = s.server:match('^(%d+)%.(%d+)%.')
    local lan = first == '10' or (first == '192' and second == '168')
        or (first == '172' and tonumber(second) >= 16 and tonumber(second) <= 31)
    if lan then
        return { ok = true, message = 'The paired server reached the internet. Public IPv4: ' .. address .. '.' }
    end
    if address ~= s.server then return { ok = false, message = 'The public IPv4 address differs from the server address.' } end
    return { ok = true, message = 'The public IPv4 address matches the server (' .. address .. ').' }
end

return M
