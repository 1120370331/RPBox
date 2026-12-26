-- Only inspect the actual inventory class and workflows reachable from its
-- entry points. A sibling, abandoned editor draft or author is not a verdict.
local _, ns = ...
local KIB = 1024

local function tableOrEmpty(value)
    if type(value) == "table" then return value end
    return {}
end

-- TRP3 fields are player input. Keep them on one line, outside WoW markup.
function ns.GuardText(value, fallback)
    if type(value) ~= "string" then return fallback end
    local text = value:sub(1, 256):gsub("|c%x%x%x%x%x%x%x%x", ""):gsub("|r", "")
        :gsub("|T.-|t", ""):gsub("|A.-|a", ""):gsub("[|%c]", " "):match("^%s*(.-)%s*$")
    if text == "" then return fallback end
    if #text > 120 then
        local cut = 121
        while cut > 1 and text:byte(cut) >= 128 and text:byte(cut) < 192 do cut = cut - 1 end
        text = text:sub(1, cut-1) .. "…"
    end
    return text
end

-- Bound the inspection itself, including tables with shared/cyclic children.
local function measure(value, stats, active, depth)
    stats.nodes = stats.nodes + 1
    if depth > 40 or stats.nodes > 60000 or active[value] then
        return "嵌套超过 40 层、节点超过 6 万或存在循环引用。读取或保存时可能耗尽调用栈和内存。"
    end
    if type(value) == "string" then
        stats.bytes = stats.bytes + #value
        stats.largest = math.max(stats.largest, #value)
        if stats.bytes > 2 * 1024 * KIB then
            return ("文本合计已超过 2 MiB（至少 %.1f MiB）。加载和写入存档时可能卡死或崩溃。"):format(stats.bytes / 1048576)
        end
    elseif type(value) == "table" then
        active[value] = true
        for k, v in pairs(value) do
            local why = measure(k, stats, active, depth+1) or measure(v, stats, active, depth+1)
            if why then return why end
        end
        active[value] = nil
    end
end

-- Compact local change detector for manual decisions only. Never used to
-- issue a badge. No source or user data is copied into SavedVariables.
local function revision(data)
    local a, b, nodes, bytes, active = 1, 0, 0, 0, {}
    local function add(s)
        bytes = bytes + #s
        if bytes > 8 * 1024 * KIB then return false end
        for i = 1, #s do
            local x = s:byte(i)
            a = (a * 131 + x) % 2147483647
            b = (b * 257 + x) % 2147483629
        end
        return true
    end
    local function visit(v, depth)
        nodes = nodes + 1
        if nodes > 120000 or depth > 64 or active[v] then return false end
        if type(v) ~= "table" then
            local s = tostring(v)
            return add(type(v) .. #s .. ":") and add(s)
        end
        active[v] = true
        local keys = {}
        for k in pairs(v) do
            if #keys > 60000 or (type(k) ~= "string" and type(k) ~= "number") then return false end
            keys[#keys+1] = k
        end
        table.sort(keys, function(x, y)
            if type(x) ~= type(y) then return type(x) < type(y) end
            return x < y
        end)
        add("{")
        for _, k in ipairs(keys) do
            if not visit(k, depth+1) or not visit(v[k], depth+1) then return false end
        end
        active[v] = nil
        return add("}")
    end
    if visit(data, 1) then return a .. "-" .. b .. "-" .. bytes end
end

local function inspectEffect(effect, node, unconditional, report, document)
    local id, args = effect.id, tableOrEmpty(effect.args)
    if id == "run_workflow" and (args[1] or "o") == "o" and args[2] then
        node.calls[#node.calls+1] = { target = args[2], direct = unconditional }
    elseif id == "document_show" and type(args[1]) == "string" then
        document(args[1])
    elseif id == "item_add" then
        local count = tonumber(args[2] or 1)
        if count and count > 1000 then
            report("一次生成大量道具", ("尝试一次添加 %.0f 件物品。背包溢出后还可能生成地面掉落，使存档迅速膨胀。"):format(count))
        end
        node.writes["背包"] = count and ("每次尝试添加 %.0f 件道具，背包满后还可能写入地面掉落。"):format(count)
            or "反复添加道具，数量由运行时决定。"
    elseif id == "item_loot" then
        node.writes["战利品"] = "重复生成战利品或地面掉落记录。"
    elseif (id == "var_object" and (args[1] == "o" or args[1] == "c"))
        or (id == "var_operand" and (args[2] == "o" or args[2] == "c")) or id == "aura_var_set" then
        node.writes["变量"] = "重复写入道具、战役或光环变量，增长的数据可能拖慢保存。"
    elseif id == "script" and type(args[1]) == "string" then
        ns.ScanItemLua(args[1], report)
    elseif id == "secure_macro" and type(args[1]) == "string" then
        for line in args[1]:gmatch("[^\r\n]+") do
            local lua = line:match("^%s*/run%s+(.+)") or line:match("^%s*/script%s+(.+)")
            if lua then ns.ScanItemLua(lua, report) end
        end
    end
end

-- Step links expand synchronously in TRP3's compiler, even across a delay.
-- Workflow calls, in contrast, may have real conditions or timer boundaries.
local function inspectWorkflows(class, extra, report, document)
    local scripts, nodes, queue = tableOrEmpty(class.SC), {}, {}
    local function enqueue(id, origin)
        if id and type(scripts[id]) == "table" and not nodes[id] then
            nodes[id] = { origin = origin, writes = {}, calls = {} }
            queue[#queue+1] = id
        end
    end
    local links = tableOrEmpty(class.LI)
    if class.TY == "DO" then
        enqueue(links.OO, "打开文档")
        enqueue(links.OC, "关闭文档")
    else
        enqueue(links.OU or tableOrEmpty(class.US).SC, "使用")
        enqueue(links.OD, "摧毁")
    end
    enqueue(extra, "执行")
    local expanded, budget = 0, 0
    for _, id in ipairs(queue) do
        local node, steps, active, seen = nodes[id], tableOrEmpty(scripts[id].ST), {}, {}
        local function finding(title, message, review)
            report(title, node.origin .. "时 · " .. ns.GuardText(id, "工作流") .. "\n" .. message, review)
        end
        local function walk(key, direct, depth)
            local step = steps[key] or steps[tonumber(key)]
            if type(step) ~= "table" then return end
            if active[step] then
                finding("步骤连接成环", "TRP3 编译时会不断展开相同的步骤，可能造成栈溢出。")
                return
            end
            if depth > 128 or expanded > 4096 then
                finding("工作流展开过大", "编译深度超过 128 层或需展开超过 4096 个步骤，可能导致界面卡死。")
                return
            end
            expanded, active[step] = expanded+1, true
            if step.t == "branch" then
                for _, branch in pairs(tableOrEmpty(step.b)) do
                    if type(branch) == "table" then
                        local always = not branch.cond or #tableOrEmpty(branch.cond) == 0
                        if branch.n then walk(branch.n, always and direct, depth+1) end
                        if not always then enqueue(branch.failWorkflow, node.origin) end
                    end
                    if expanded > 4096 then break end
                end
            elseif step.t == "list" or step.t == "delay" then
                local rank = direct == true and 3 or direct and 2 or 1
                if step.t == "list" and (seen[step] or 0) < rank then
                    seen[step] = rank
                    for _, effect in pairs(tableOrEmpty(step.e)) do
                        if type(effect) == "table" then
                            budget = budget + 1
                            if budget > 8192 then break end
                            inspectEffect(effect, node, #tableOrEmpty(effect.cond) == 0 and direct, finding, document)
                        end
                    end
                end
                if direct and step.t == "delay" then direct = "timer" end
                if step.n then walk(step.n, direct, depth+1) end
            end
            active[step] = nil
        end
        walk("1", true, 1)
        if budget > 8192 or expanded > 4096 then
            finding("执行规模过大", "连续展开超过 4096 步或 8192 个效果，可能耗尽游戏脚本执行时间。")
            break
        end
        for _, edge in ipairs(node.calls) do enqueue(edge.target, node.origin) end
    end

    local path, index, done, delayed = {}, {}, {}, {}
    local function follow(id)
        local node = nodes[id]
        if not node or done[id] then return end
        if index[id] then
            local writes, chain, timer = {}, {}, false
            for i = index[id], #path do
                local current = path[i]
                timer = timer or delayed[i]
                if #chain < 6 then chain[#chain+1] = ns.GuardText(current, "工作流") end
                for kind, text in pairs(nodes[current].writes) do writes[kind] = text end
            end
            chain[#chain+1] = ns.GuardText(id, "工作流")
            -- A repeating timer alone is common in ordinary RP items.
            if timer and not writes["背包"] and not writes["战利品"] then return end
            report(timer and "定时循环生成物品" or "工作流无条件递归",
                node.origin .. "时 · " .. table.concat(chain, " → ") .. "\n"
                .. (timer and "每次延时后都会重新安排同一流程，没有发现停止条件。"
                    or "没有发现停止条件。反复调用可能耗尽调用栈、卡死游戏。"))
            for kind, text in pairs(writes) do
                report("循环写入" .. kind, text .. " 反复写入可能耗尽内存，导致数据保存失败。")
            end
            return
        end
        if #path >= 128 then
            report("连续调用过深", "工作流连续调用超过 128 层，可能耗尽调用栈。")
            return
        end
        path[#path+1], index[id] = id, #path+1
        for _, edge in ipairs(node.calls) do
            if edge.direct then
                delayed[#path] = edge.direct == "timer"
                follow(edge.target)
            end
        end
        index[id], path[#path], done[id] = nil, nil, true
    end
    for _, id in ipairs(queue) do follow(id) end
end

function ns.ScanGuardItem(class, extra, vars, lookup)
    local result, seen = { risks = {} }, {}
    local function report(title, body, review)
        if not review then result.high = true end
        if not seen[title] and #result.risks < 16 then
            seen[title] = true
            result.risks[#result.risks+1] = { title = title, body = body }
        end
    end
    local documents, ids = {}, {}
    local function linkDocument(id)
        if not lookup or documents[id] then return end
        if #ids >= 64 then
            report("关联文档过多", "使用流程涉及超过 64 份文档，已停止展开其余内容。", true)
            return
        end
        local doc = lookup(id)
        if doc and doc.TY == "DO" then
            documents[id], ids[#ids+1] = doc, id
        end
    end
    local stats = { nodes = 0, largest = 0, bytes = 0 }
    local reason = measure(class, stats, {}, 1)
    if reason then
        report("道具数据规模异常", reason)
    elseif stats.largest > 512 * KIB then
        report("单段数据过大", ("单段文本达 %.1f KiB，超过 512 KiB。解析、显示或保存时可能造成内存激增和游戏崩溃。"):format(stats.largest / KIB))
    else
        inspectWorkflows(class, extra, report, linkDocument)
        local docStats = { nodes = 0, largest = 0, bytes = 0 }
        for _, id in ipairs(ids) do
            local doc = documents[id]
            local why = measure(doc, docStats, {}, 1)
            if why or docStats.largest > 512 * KIB then
                report("关联文档过大", why or ("打开的文档含有 %.1f KiB 的单段文本，排版时可能使游戏卡死。"):format(docStats.largest / KIB))
                break
            end
            inspectWorkflows(doc, nil, report, linkDocument)
        end
    end
    local largeVars
    if type(vars) == "table" then
        local sizes = { nodes = 0, largest = 0, bytes = 0 }
        local why = measure(vars, sizes, {}, 1)
        if why or sizes.largest > 512 * KIB then
            largeVars = vars
            report("存档变量过大", why or "单个变量超过 512 KiB，读写时可能造成内存激增或存档保存失败。")
        end
    end
    if #result.risks > 0 and not ns.ReviewOnly then result.revision = revision({ class, largeVars, documents }) end
    return result
end
