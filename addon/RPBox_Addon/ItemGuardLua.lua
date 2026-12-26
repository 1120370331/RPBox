-- Read Lua as data. Strings retain their byte length for string.rep, but their
-- contents (including examples of code in manuals) never become instructions.
local _, ns = ...

local function tokensFor(code)
    local tokens, pos = {}, 1
    while pos <= #code do
        if #tokens >= 100000 then return nil end
        local c = code:sub(pos, pos)
        local comment = code:sub(pos, pos + 1) == "--"
        local start = comment and pos + 2 or pos
        local eq = (comment or c == "[") and code:match("^%[(=*)%[", start)
        if eq then
            local body = start + #eq + 2
            local first, last = code:find("]" .. eq .. "]", body, true)
            if not first then break end
            if not comment then tokens[#tokens + 1] = "#" .. (first - body) end
            pos = last + 1
        elseif comment then
            pos = (code:find("[\r\n]", start) or #code) + 1
        elseif c == '"' or c == "'" then
            local i, size = pos + 1, 0
            while i <= #code and code:sub(i, i) ~= c do
                if code:sub(i, i) == "\\" then
                    i = i + 1
                    local digits = code:match("^%d%d?%d?", i)
                    if digits then i = i + #digits - 1 end
                end
                size, i = size + 1, i + 1
            end
            tokens[#tokens + 1], pos = "#" .. size, i + 1
        elseif c:match("%s") then
            pos = code:find("%S", pos) or #code + 1
        else
            local word = code:match("^[%a_][%w_]*", pos) or code:match("^%d+%.?%d*", pos) or c
            if c:match("%d") then
                local exponent = code:match("^[eE][+-]?%d+", pos + #word)
                if exponent then word = word .. exponent end
            end
            tokens[#tokens + 1], pos = word, pos + #word
        end
    end
    return tokens
end

local function constantLoop(t, i)
    if t[i] == "while" then
        local j = i + 1
        while t[j] == "(" do j = j + 1 end
        if t[j] ~= "true" and t[j] ~= "1" then return end
        j = j + 1
        while t[j] == ")" do j = j + 1 end
        if t[j] == "do" then return math.huge end
    elseif t[i] == "for" and t[i+2] == "=" and t[i+4] == "," then
        local first, last = tonumber(t[i+3]), tonumber(t[i+5])
        local step, j = 1, i + 6
        if t[j] == "," then
            j = j + 1
            local negative = t[j] == "-"
            if negative then j = j + 1 end
            step, j = tonumber(t[j]), j + 1
            if negative and step then step = -step end
        end
        if first and last and step and t[j] == "do" then
            if step == 0 then return math.huge end
            return math.floor((last - first) / step) + 1
        end
    end
end

local function functionName(t, i)
    if t[i+2] == "(" then return t[i+1] end
    if t[i-1] == "=" and t[i+1] == "(" then return t[i-2] end
end

-- A return inside a nested function cannot terminate the caller's loop.
-- Treat conditional recursion and loops with exits as inconclusive.
local function inspect(code, report)
    local function writeRisk()
        report("Lua 重复写入数据", "循环或递归中调用了变量写入操作。若持续增加变量或拼接旧值，可能耗尽内存并使存档膨胀。")
    end
    local t = tokensFor(code)
    if not t then
        report("脚本过于复杂", "单段脚本超过 10 万个词法单元，已停止分析。编译时可能导致界面卡顿。", true)
        return
    end
    local stack, recursive = {}, {}
    for i, word in ipairs(t) do
        local top = stack[#stack]
        if #stack > 128 then
            report("脚本嵌套过深", "代码嵌套超过 128 层，编译时可能耗尽调用栈。")
            return
        end
        if word == "while" or word == "for" or word == "repeat" then
            stack[#stack+1] = { loop = true, pending = word ~= "repeat", count = constantLoop(t, i) }
        elseif word == "function" then
            stack[#stack+1] = { func = true, name = functionName(t, i) }
        elseif word == "if" then
            stack[#stack+1] = {}
        elseif word == "do" then
            if top and top.pending then top.pending = false else stack[#stack+1] = {} end
        elseif word == "break" or word == "return" then
            for j = #stack, 1, -1 do
                local parent = stack[j]
                if parent.func then
                    if t[i+1] ~= parent.name or t[i+2] ~= "(" then parent.exit = true end
                    break
                end
                if parent.loop then
                    parent.exit = true
                    if word == "break" then break end
                end
            end
        elseif word == "end" or word == "until" then
            if top and not top.exit then
                local count = top.count
                if word == "until" and t[i+1] == "false" and t[i+2] ~= "or" and t[i+2] ~= "=" and t[i+2] ~= "~" then
                    count = math.huge
                end
                if count == math.huge then
                    report("Lua 循环没有退出条件", "循环条件恒定，未找到能退出这一层的 break 或 return。脚本可能持续占用游戏主线程，导致画面卡死。")
                elseif count and count > 1000000 then
                    report("单次循环超过 100 万次", ("脚本计划连续执行 %.0f 次，可能长时间冻结界面并触发脚本超时。"):format(count))
                elseif top.func and top.callsSelf then
                    recursive[top.name] = top
                end
                if count and count > 1000000 and top.writes then writeRisk() end
            end
            stack[#stack] = nil
        elseif t[i+1] == "(" and t[i-1] ~= "." and t[i-1] ~= ":" and t[i-1] ~= "function" then
            if top and top.func and top.name == word then top.callsSelf = true end
            if word == "setVar" then
                for j = #stack, 1, -1 do
                    local parent = stack[j]
                    if parent.loop or parent.func then parent.writes = true end
                    if parent.func then break end
                end
            end
            if recursive[word] then
                report("Lua 函数无条件调用自身", "脚本调用了没有终止分支的递归函数，可能耗尽调用栈或一直占用游戏主线程。")
                if recursive[word].writes then writeRisk() end
            end
            if word == "wipe" and t[i+3] == ")" and
                (t[i+2] == "TRP3_DB" or t[i+2] == "TRP3_Tools_DB" or t[i+2] == "TRP3_Profiles" or t[i+2] == "TRP3_Exchange_DB") then
                report("清空 TRP3 数据", "脚本尝试清空 " .. t[i+2] .. "。如果具有相应权限，道具或人物卡数据可能丢失。")
            end
        elseif word == "string" and t[i+1] == "." and t[i+2] == "rep" and t[i+3] == "("
            and t[i+5] == "," and t[i+7] == ")" then
            local size = tonumber(t[i+4]:match("^#(%d+)$"))
            local count = tonumber(t[i+6])
            if size and count and size * count > 2097152 then
                report("一次分配超大字符串", ("string.rep 将生成约 %.1f MiB 文本，可能耗尽插件内存或使存档急剧增大。"):format(size * count / 1048576))
            end
        end
    end
end

-- Several slots can share a large authored script. Cache only exact, clean
-- source strings, with a fixed ceiling. Changed source is always rechecked.
local clean, nextSlot = {}, 1
function ns.ScanItemLua(code, report)
    for _, source in ipairs(clean) do if source == code then return end end
    local flagged = false
    inspect(code, function(...)
        flagged = true
        report(...)
    end)
    if not flagged and #code >= 4096 then
        clean[nextSlot] = code
        nextSlot = nextSlot % 8 + 1
    end
end
