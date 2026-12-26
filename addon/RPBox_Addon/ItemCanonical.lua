-- Shared between the Go reviewer (gopher-lua) and the WoW verifier.
-- Only immutable class data is signed. TRP3 Security.lua reconstructs these
-- two root fields locally. The runtime slot, count and vars are never inputs.
local _, ns = ...
local skip = {RPBOX_RECEIPT=true, securityLevel=true, details=true}

local function less(a,b)
    if type(a) ~= type(b) then return type(a) == "number" end
    if type(a) == "number" then return a < b end
    -- Lua 5.1 string ordering can be locale-dependent.
    for i=1,math.min(#a,#b) do
        local x,y = a:byte(i),b:byte(i)
        if x ~= y then return x < y end
    end
    return #a < #b
end

function ns.ItemCanonical(id, root)
    local chunks, seen, n, bytes = {"RPBox/item/v1;"}, {}, 0, 0
    local function add(s)
        bytes = bytes + #s
        if bytes > 3145728 then error("item too large") end
        chunks[#chunks+1] = s
    end
    local function write(v, depth)
        n = n + 1
        if n > 60000 or depth > 40 then error("item budget exceeded") end
        local kind = type(v)
        if kind == "string" then
            add("s" .. #v .. ":")
            add(v)
        elseif kind == "number" then
            if v ~= v or math.abs(v) == math.huge then error("invalid number") end
            local number = v == 0 and "0" or ("%.17e"):format(v):gsub(",", "."):gsub("e([+-])0+", "e%1")
            add("n"..number..";")
        elseif kind == "boolean" then
            add(v and "t" or "f")
        elseif kind == "table" and not seen[v] and not getmetatable(v) then
            seen[v] = true
            local keys = {}
            for k in pairs(v) do
                -- Omit only the root metadata's signature, never identically
                -- named fields in a workflow, child, or linked document.
                if not (depth == 0 and skip[k]) and not (depth == 1 and v == root.MD and k == "RPBOX_SIGNATURE") then
                    if (type(k) ~= "string" and type(k) ~= "number") or #keys >= 30000
                        or (type(k)=="string" and #k>1024) then error("invalid key") end
                    keys[#keys+1] = k
                end
            end
            table.sort(keys, less)
            add("{")
            for _,k in ipairs(keys) do write(k,depth+1); write(v[k],depth+1) end
            add("}")
            seen[v] = nil
        else
            error("invalid item field")
        end
    end
    write(id,0)
    write(root,0)
    return table.concat(chunks)
end
