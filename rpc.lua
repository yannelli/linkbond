local uci = require 'uci'
local json = require 'cjson'
local M = {}
local modes = { redundant = true, bonded = true, balanced = true }
local transports = { auto = true, tcp = true, speed = true, latency = true }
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

local max_clients = 64

local function main_lan(c)
    local lan = c:get('network', 'lan', 'ipaddr')
    if type(lan) == 'table' then lan = lan[1] end
    if type(lan) ~= 'string' then return nil end
    local address, prefix = lan:match('^([^/]+)/(%d%d?)$')
    local router = ipv4(address or lan)
    local mask = ipv4(c:get('network', 'lan', 'netmask'))
    if prefix then
        if tonumber(prefix) > 32 then return nil end
        mask = 2^32 - 2^(32 - tonumber(prefix))
    end
    if not router or not mask or mask == 0 then return nil end
    local size = 2^32 - mask
    if 2^32 % size ~= 0 then return nil end
    return router - router % size, size, router
end

local function network_name(first, size)
    local parts, bits = {}, 32
    for i = 3, 0, -1 do parts[#parts + 1] = math.floor(first / 256^i) % 256 end
    while size > 1 do size, bits = size / 2, bits - 1 end
    return table.concat(parts, '.') .. '/' .. bits
end

local function lan_networks(c)
    local network, size = main_lan(c)
    return network and { network_name(network, size) } or {}
end

-- Returns canonical entries, or nil and a message. Hosts and networks must be on the main LAN.
local function parse_clients(c, entries)
    local count = 0
    for _ in pairs(entries) do count = count + 1 end
    if count ~= #entries or count > max_clients then
        return nil, 'Choose up to ' .. max_clients .. ' devices and networks.'
    end
    local network, size, router = main_lan(c)
    local list, ranges = {}, {}
    for _, entry in ipairs(entries) do
        if type(entry) ~= 'string' then return nil, 'Check the device list.' end
        local address, bits = entry:match('^([%d.]+)/([1-9]%d?)$')
        local first = ipv4(address or entry)
        bits = tonumber(bits) or 32
        if not first or bits > 32 then return nil, entry .. ' is not an IPv4 address or network.' end
        local length = 2^(32 - bits)
        if first % length ~= 0 then
            return nil, entry .. ' is not a network address. Use ' .. network_name(first - first % length, length) .. '.'
        end
        if not network or first < network or first + length > network + size
            or (bits == 32 and (first == router or first == network or first == network + size - 1)) then
            return nil, entry .. ' is not a device or network on the main LAN.'
        end
        local canonical = bits == 32 and (address or entry) or entry
        for _, other in ipairs(ranges) do
            if first < other.last and other.first < first + length then
                return nil, canonical .. ' overlaps ' .. other.entry .. '.'
            end
        end
        ranges[#ranges + 1] = { first = first, last = first + length, entry = canonical }
        list[#list + 1] = canonical
    end
    return list
end

-- 1.13 saves the list and repeats it in client, which 1.12 and earlier reject.
-- A different client value means an older package changed the scope.
local function saved_clients(c)
    local client = c:get('linkbond', 'main', 'client') or ''
    local list = c:get('linkbond', 'main', 'clients')
    if type(list) == 'table' and table.concat(list, ' ') == client then return list end
    local entries = {}
    for entry in client:gmatch('%S+') do entries[#entries + 1] = entry end
    return entries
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
        local expires, mac, ip, name = line:match('^(%d+)%s+(%S+)%s+(%S+)%s+(%S+)')
        if ip and (expires == '0' or tonumber(expires) > os.time()) and parse_clients(c, { ip }) then
            list[#list + 1] = { ip = ip, name = name ~= '*' and name or '', mac = mac }
        end
    end
    f:close()
    return list
end

function M.get_config()
    local c = uci.cursor()
    local enabled = c:get('linkbond', 'main', 'enabled') == '1'
    local mode = c:get('linkbond', 'main', 'mode')
    local transport = {}
    for name in pairs(modes) do
        local choice = c:get('linkbond', 'main', 'transport_' .. name)
        transport[name] = transports[choice] and choice or 'auto'
    end
    local socks_port = c:get('autosocks', 'main', 'port')
    local server, peer = present('server'), present('peer.pem')
    local key, cert = present('key.pem'), present('local.pem')
    local incomplete = server ~= peer or key ~= cert or (server and not key)
    local clients = saved_clients(c)
    local s = status(enabled)
    return {
        paired = server and peer and key and cert,
        canEditProfile = type(s.serverAddresses) == 'table',
        setupError = incomplete and 'Some pairing files are missing. Restore your LinkBond backup before continuing.' or '',
        devices = devices(c),
        networks = lan_networks(c),
        links = links(c),
        priorities = saved_priorities(c),
        hasAutoSocks = type(socks_port) == 'string',
        socksLinks = saved_socks_links(c),
        enabled = enabled,
        tailscale = c:get('linkbond', 'main', 'tailscale') == '1',
        wireguard = c:get('linkbond', 'main', 'wireguard') == '1',
        vpnFallback = c:get('linkbond', 'main', 'vpn_fallback') == 'block' and 'block' or 'wan',
        client = table.concat(clients, ' '),
        clients = clients,
        mode = modes[mode] and mode or 'redundant',
        transport = transport,
        profile = saved_profile(c),
        status = s
    }
end

local function setup_result(proc, failure)
    local data = proc:stdout_read_all()
    local ok = proc:wait()
    local valid, result = pcall(json.decode, data)
    if ok and valid and type(result) == 'table' then return result end
    return { error = failure }
end

function M.set_profile(p)
    if type(p) ~= 'table' or type(p.profile) ~= 'string' or #p.profile > 32 or not p.profile:match('^[a-z][a-z0-9_-]*$')
        or type(p.label) ~= 'string' or #p.label > 32 or not p.label:match('^[A-Za-z0-9][A-Za-z0-9 ._-]*$')
        or not ipv4(p.address) then
        return { error = 'Check the server name and IPv4 address.' }
    end
    if uci.cursor():get('linkbond', 'main', 'enabled') ~= '0' then
        return { error = 'Turn off LinkBond before editing a server.' }
    end
    local s = status(false)
    if s.state ~= 'off' or type(s.servers) ~= 'table' or type(s.serverAddresses) ~= 'table'
        or type(s.servers[p.profile]) ~= 'string' or not ipv4(s.serverAddresses[p.profile]) then
        return { error = 'Wait for the router to load the server list and try again.' }
    end
    local label, address = s.servers[p.profile], s.serverAddresses[p.profile]
    if (p.oldLabel ~= nil and p.oldLabel ~= label) or (p.oldAddress ~= nil and p.oldAddress ~= address) then
        return { error = 'This server changed. Cancel and open it again.' }
    end
    local proc = ngx.pipe.spawn({ '/usr/bin/linkbond', 'router-profile' }, { stdout_read_timeout = 17000 })
    local request = json.encode({ profile = p.profile, label = p.label, address = p.address,
        oldLabel = label, oldAddress = address }) .. '\n'
    if not proc or not proc:write(request) then return { error = 'Could not send the change. Try again.' } end
    return setup_result(proc, 'Could not confirm the change. Reload this page and check the server.')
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
    return setup_result(proc, 'Could not confirm pairing. Reload this page and check the server.')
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
    if p.transport ~= nil then
        if type(p.transport) ~= 'table' then return { error = 'Check the transport settings.' } end
        for mode, choice in pairs(p.transport) do
            if not modes[mode] or not transports[choice] then
                return { error = 'Choose a valid transport for each bonding mode.' }
            end
        end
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
    -- Older dashboards send only client, with one address or none.
    local entries = p.clients
    if entries == nil then
        entries = {}
        for entry in p.client:gmatch('%S+') do entries[#entries + 1] = entry end
    elseif type(entries) ~= 'table' then
        return { error = 'Check the device list.' }
    end
    local previous = saved_clients(c)
    local clients, message = parse_clients(c, entries)
    if not clients then
        local same = #entries == #previous
        for i, entry in ipairs(previous) do same = same and entries[i] == entry end
        if p.enabled or not same then return { error = message } end
        clients = previous
    end
    if #clients == 0 then
        for _, option in ipairs({ 'clients', 'client' }) do
            if c:get('linkbond', 'main', option) and not c:delete('linkbond', 'main', option) then
                return { error = 'Could not clear the device list.' }
            end
        end
    elseif not c:set('linkbond', 'main', 'clients', clients)
        or not c:set('linkbond', 'main', 'client', table.concat(clients, ' ')) then
        return { error = 'Could not save the device list.' }
    end
    if not save_links(c, 'priorities', encoded) then
        return { error = 'Could not save link priorities.' }
    end
    if not save_links(c, 'socks_links', socks) then
        return { error = 'Could not save Auto SOCKS links.' }
    end
    for mode, choice in pairs(p.transport or {}) do
        if not c:set('linkbond', 'main', 'transport_' .. mode, choice) then
            return { error = 'Could not save transport settings.' }
        end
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
    return { ok = true, clients = clients, transport = p.transport, tailscale = p.tailscale,
        wireguard = p.wireguard, vpnFallback = p.vpnFallback, socksLinks = p.socksLinks }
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
    if data and data:match('^rate%-limited%s*$') then
        return {ok = false, stop = true, keepResults = true, message = 'Cloudflare paused speed tests for this connection. Try again later.'}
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

local history_ranges = { hour = true, day = true, week = true }

function M.history(p)
    if type(p) ~= 'table' or not history_ranges[p.range] then
        return { error = 'Choose a valid history range.' }
    end
    local file = io.open('/var/run/linkbond-history-' .. p.range .. '.json', 'r')
    if not file then return { error = 'Waiting for connection history from the LinkBond service.' } end
    local data = file:read(524288)
    file:close()
    local ok, h = pcall(json.decode, data or '')
    if not ok or type(h) ~= 'table' or h.range ~= p.range or type(h.start) ~= 'number' or type(h.width) ~= 'number'
        or type(h.tunnel) ~= 'table' or type(h.paths) ~= 'table' or type(h.events) ~= 'table' then
        return { error = 'Could not read the connection history.' }
    end
    h.now = os.time()
    return h
end

return M
