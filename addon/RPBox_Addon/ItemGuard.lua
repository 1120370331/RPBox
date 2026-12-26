-- The guard owns decisions, never TRP3 class definitions or user templates.
local _, ns = ...
local Guard = {}
ns.ItemGuard = Guard
local text = ns.GuardText
local installed = false
-- Invalid graphs and very large data cannot be fingerprinted within the
-- inspection budget. Allow keeping just that instance until reload/replacement.
local sessionKept = setmetatable({}, { __mode = "k" })

local function getClass(id)
    if type(id) ~= "string" then return end
    local class = TRP3_DB and TRP3_DB.global and TRP3_DB.global[id]
    if not class and TRP3_API.extended.getClass then class = TRP3_API.extended.getClass(id) end
    if type(class) == "table" and not class.missing then return class end
end

local function profileID()
    local api = TRP3_API.profile
    return api and api.getPlayerCurrentProfileID and api.getPlayerCurrentProfileID() or "default"
end

local function decisions()
    local profiles = RPBox_ItemGuardDB.profiles
    local profile = profileID()
    profiles[profile] = profiles[profile] or {}
    return profiles[profile]
end

-- 3.x replaced icons and removed BA.US. Restore only fields still bearing
-- that marker and only when we have the original values for the exact ID.
local function restoreLegacy()
    local db = RPBox_ItemGuardDB
    if db.version == 4 then return end
    local function restore(id, saved)
        local class = getClass(id)
        local ba = class and class.BA
        if type(ba) == "table" and ba.IC == "ui-engineering-90-remote-close-icon" and ba.US == nil then
            ba.IC = saved.originalIcon
            ba.US = saved.originalUsable
        end
    end
    for id, record in pairs(db.quarantined or {}) do
        if record.hadIcon ~= nil then restore(id, record) end
        for child, saved in pairs(record.visualStates or {}) do restore(child, saved) end
    end
    db.quarantined, db.ignored, db.findings = nil, nil, nil
    db.version = 4
end

local function metadata(class)
    return class and type(class.MD) == "table" and class.MD or {}
end

function Guard:Inspect(slot, container, key, workflow)
    if type(slot) ~= "table" or not slot.id then return end
    local class = getClass(slot.id)
    if not class or class.TY ~= "IT" then return end
    local scan = ns.ScanGuardItem(class, workflow, slot.vars, getClass)
    if #scan.risks == 0 then return end
    local saved = decisions()
    local rootID = TRP3_API.extended.getRootClassID(slot.id)
    local root = getClass(rootID)
    local author = text(metadata(class).CB, text(metadata(root).CB, "未填写"))
    local ba = type(class.BA) == "table" and class.BA or {}
    local kept = scan.revision ~= nil and saved[slot.id] == scan.revision
        or scan.revision == nil and sessionKept[slot] == class
    if not kept and saved[slot.id] then
        saved[slot.id] = nil
        if TRP3_API.script.clearCompilation then TRP3_API.script.clearCompilation(slot.id) end
    end
    return {
        id = slot.id, slot = slot, container = container, key = key, count = tonumber(slot.count) or 1,
        class = class, name = text(ba.NA, "未命名道具"), profile = profileID(),
        author = author, maker = text(slot.madeBy),
        kept = kept, scan = scan, workflow = workflow,
    }
end

-- Only the current profile's actual inventory is shown. The workshop, exchange
-- cache and ground drops can outlive a deleted slot indefinitely.
function Guard:Inventory()
    local api = TRP3_API and TRP3_API.inventory
    if not installed or not api or not api.getInventory then return end
    local ok, inventory = pcall(api.getInventory)
    if not ok or type(inventory) ~= "table" then return end
    local slots, seen = {}, {}
    local function visit(container, depth, path)
        if seen[container] or depth > 40 or type(container.content) ~= "table" then return end
        seen[container] = true
        for key, slot in pairs(container.content) do
            if type(slot) == "table" and slot.id then
                local location = path .. " › " .. text(tostring(key), "?")
                slots[#slots+1] = { slot = slot, container = container, key = key, location = location }
                visit(slot, depth+1, location)
            end
        end
    end
    visit(inventory, 1, "背包")
    return slots, profileID()
end

local changed = "道具、数量或位置已改变，请重新检查。"
local function recheck(item)
    if not item or item.profile ~= profileID() or getClass(item.id) ~= item.class
        or item.slot.id ~= item.id or (tonumber(item.slot.count) or 1) ~= item.count then return end
    for _, entry in ipairs(Guard:Inventory() or {}) do
        if entry.container == item.container and entry.key == item.key and entry.slot == item.slot then
            local current = Guard:Inspect(item.slot, item.container, item.key, item.workflow)
            if current and current.scan.revision == item.scan.revision and current.kept == item.kept then
                return current
            end
            return
        end
    end
end

function Guard:Keep(item)
    if not item.confirmAfter or GetTime() < item.confirmAfter then return false, "请等待倒计时结束。" end
    item.confirmAfter = nil
    if not recheck(item) then return false, changed end
    decisions()[item.id] = item.scan.revision
    if not item.scan.revision then sessionKept[item.slot] = item.class end
    return true
end

function Guard:Block(item)
    if not recheck(item) then return false, changed end
    decisions()[item.id] = nil
    sessionKept[item.slot] = nil
    return true
end

function Guard:Delete(item)
    if not recheck(item) then return false, changed end
    local api = TRP3_API.inventory
    if type(item.slot.content) == "table" and next(item.slot.content) then
        return false, "容器内还有其他道具，请先移出后再删除。"
    end
    if api.isInTransaction and api.isInTransaction(item.slot) then return false, "交易中的道具无法删除。" end
    if not api.removeSlotContent then return false, "当前 TRP3 不支持安全删除。" end
    -- false suppresses the item's own on-destroy script. Never removeObject:
    -- a parent definition may also own innocent siblings or the author's work.
    local ok = pcall(api.removeSlotContent, item.container, item.key, item.slot, false)
    if not ok or item.container.content[item.key] ~= nil then return false, "TRP3 未能完成删除，请重新检查背包。" end
    for _, entry in ipairs(self:Inventory() or {}) do
        if entry.slot.id == item.id then return true end
    end
    decisions()[item.id] = nil
    return true
end

local function enabled()
    return RPBox_Config.itemGuardEnabled ~= false
end

function Guard:SetEnabled(value)
    RPBox_Config.itemGuardEnabled = not not value
    if not enabled() and self.dialog then self.dialog:Hide() end
    self:RefreshCenter()
end

local function stopUse(slot, container, key, workflow)
    local item = Guard:Inspect(slot, container, key, workflow)
    if item and not item.kept then
        Guard:ShowReport(item)
        return true
    end
end

local function install()
    if installed or not TRP3_Extended or not TRP3_Extended.Events or not TRP3_Extended.TriggerEvent
        or not TRP3_API or not TRP3_API.extended or not TRP3_API.inventory
        or not TRP3_API.script or not TRP3_API.script.executeClassScript then return end
    installed = true
    local events, script = TRP3_Extended.Events, TRP3_API.script
    local trigger, execute = TRP3_Extended.TriggerEvent, script.executeClassScript

    -- ON_SLOT_USE is a notification, not a cancellable callback. Inspect before
    -- dispatch so the inventory handler cannot consume or execute the item first.
    local checked
    function TRP3_Extended:TriggerEvent(event, ...)
        if event == events.ON_SLOT_USE and enabled() then
            local button, frame = ...
            local slot, container = button and button.info, frame and frame.info
            if slot and container and container.content then
                local key = button.slotID
                if container.content[key] ~= slot then key = tostring(key) end
                if container.content[key] ~= slot then return end
                if button.class and button.class.missing then return trigger(self, event, ...) end
                if getClass(slot.id) ~= button.class then
                    print("|cffffd100[RPBox] 道具已更新，请重新打开背包后再使用。|r")
                    return
                end
                if stopUse(slot, container, key) then return end
                checked = slot
                local ok, err = pcall(trigger, self, event, ...)
                checked = nil
                if not ok then error(err, 0) end
                return
            end
        end
        if event == events.ON_OBJECT_UPDATED then
            sessionKept = setmetatable({}, { __mode = "k" })
        end
        if event == events.REFRESH_BAG or event == events.ON_OBJECT_UPDATED then Guard:QueueRefresh() end
        return trigger(self, event, ...)
    end

    -- Shortcuts, other workflows and manual destruction can bypass the button.
    script.executeClassScript = function(workflow, scripts, args, id, ...)
        local slot, container = args and args.object, args and args.container
        if enabled() and slot and slot.id == id and container and container.content then
            if checked == slot then
                checked = nil
            else
                local key
                for k, value in pairs(container.content) do if value == slot then key = k; break end end
                if key then
                    local class = getClass(id)
                    if class and class.LI and workflow == class.LI.OD and not args.class then
                        -- The native delete has already been confirmed. Suppress
                        -- a quarantined destruction workflow, not the removal.
                        local item = Guard:Inspect(slot, container, key, workflow)
                        if item and not item.kept then return end
                    elseif stopUse(slot, container, key, workflow) then return end
                end
            end
        end
        return execute(workflow, scripts, args, id, ...)
    end

    -- TRP3's runWorkflow calls a private local executor. Bound its synchronous
    -- recursion even for a manually kept item or a dynamically resolved target.
    local run = script.runWorkflow
    if run then
        local depth = 0
        script.runWorkflow = function(args, ...)
            if not enabled() or not args or not args.object or not args.container then return run(args, ...) end
            if depth >= 48 then
                print("|cffff8020[RPBox] 工作流连续嵌套 48 层，已停止本次递归调用。|r")
                return
            end
            depth = depth + 1
            local ok, result = pcall(run, args, ...)
            depth = depth - 1
            if not ok then error(result, 0) end
            return result
        end
    end
end

function Guard:Initialize()
    RPBox_ItemGuardDB = RPBox_ItemGuardDB or {}
    RPBox_ItemGuardDB.profiles = RPBox_ItemGuardDB.profiles or {}
    install()
    local function ready()
        install()
        if installed and ns.InstallItemTooltip then ns.InstallItemTooltip() end
        if installed and TRP3_DB and TRP3_DB.global and next(TRP3_DB.global) then restoreLegacy() end
        Guard:QueueRefresh()
    end
    if TRP3_Addon and TRP3_Addon.RegisterCallback then
        TRP3_Addon.RegisterCallback(Guard, "REGISTER_PROFILES_LOADED", function()
            if Guard.dialog then Guard.dialog:Hide() end
            if Guard.center then Guard.center.slots = nil end
            C_Timer.After(0, ready)
        end)
    end
    C_Timer.After(0, ready)
end
