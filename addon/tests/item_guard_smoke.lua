-- Run with Lua 5.1 from the repo root. Optional argument: totalRP3_Extended folder.
-- Only synthetic items. Use TRP3's real slot dispatcher, compiler and removal API.
local timer = assert(loadfile("addon/tests/main_frame_playback_smoke.lua"))("ui-host")
local ref = arg and arg[1] or "refs/Total-RP-3-Extended/totalRP3_Extended"
local function noop() end
local function contains(s, part) assert(s:find(part, 1, true), s .. " missing " .. part) end
local function click(b)
    assert(b:IsShown() and b:IsEnabled() and b._scripts.OnClick)
    b._scripts.OnClick(b)
end
local function copy(to, from) for k,v in pairs(from) do to[k] = v end end
local profile = { inventory = { init = true, content = {} } }
local profileID = "current"
local callbacks, events = {}, setmetatable({}, { __index = function(_, k) return k end })
local db = {}
local function lookup(id) return db[id] end
local function register(_, event, fn) callbacks[event] = fn end
TRP3_DB = { global = db, inner = {}, types = { ITEM = "IT" } }
TRP3_Addon = { Events = events, RegisterCallback = register }
TRP3_Extended = { Events = events, TriggerEvent = function(_, event, ...)
    if callbacks[event] then callbacks[event](event, ...) end
end }
TRP3_API = {
    globals = { empty = {} }, loc = { SEC_SCRIPT_ERROR = "%s", SEC_MISSING_SCRIPT = "%s" },
    Log = noop, register = {}, RegisterCallback = register,
    security = { SECURITY_LEVEL = { HIGH = 1 } },
    utils = { table = { copy = copy }, str = {}, message = { displayMessage = error } },
    profile = { getPlayerCurrentProfile = function() return profile end,
        getPlayerCurrentProfileID = function() return profileID end },
    extended = { getClass = lookup, classExists = lookup, ID_SEPARATOR = " ",
        getRootClassID = function(id) return id:match("^[^ ]+") end },
    inventory = {
        isContainerByClassID = function(id) return id == "main" or db[id] and db[id].BA.CT end,
        isUsableByClass = function(c) return c.BA.US end, getItemLink = function(c) return c.BA.NA end,
        initInventoryPage = noop, initLootFrame = noop, closeBags = noop,
    },
}
TRP3_DropSearchFrame, TRP3_InspectionFrame, TRP3_ExchangeFrame = {init=noop}, {init=noop}, {init=noop}
StackSplitFrame = {SetScript=noop}
assert(loadfile(ref .. "/Script/ScriptGeneration.lua"))()
assert(loadfile(ref .. "/Inventory/Inventory.lua"))()
local executed, destroyed = 0, 0
local effects = {
    text = { method = function() executed = executed+1 end },
    item_add = { method = function() executed = executed+1 end },
    run_workflow = { method = function() executed = executed+1 end },
    destroy = { method = function() destroyed = destroyed+1 end },
}
TRP3_API.script.getEffect = function(id) return effects[id] end
TRP3_API.script.registerEffects = noop
TRP3_API.inventory.onStart()
local ns = {}
for _, suffix in ipairs({"Lua", "Scan", "", "UI"}) do
    assert(loadfile("addon/RPBox_Addon/ItemGuard" .. suffix .. ".lua"))("RPBox_Addon", ns)
end
local guard = ns.ItemGuard
local function fx(id, ...) return { id=id, args={...} } end
local function flow(...)
    return { ST = { ["1"] = { t="list", e={...} } } }
end
local function item(...)
    return { TY="IT", BA={ NA="|cffff3333测试|r", US=true }, US={SC="use"}, SC={use=flow(...)} }
end
local function scan(code) return ns.ScanGuardItem(item(fx("script", code))).risks end
for _, code in ipairs({
    "while true do return 1 end", "while true do if ok then break end end",
    "-- while true do end\nreturn 'repeat until false'", "--[=[while true do end]=]",
    "local function count(n) if n==0 then return 0 end return count(n-1) end count(10)",
    "for i=1,10 do print(i) end", "for i=1,2000000,1000 do print(i) end",
    "local example = [[string.rep('x', 9999999)]]",
}) do assert(#scan(code)==0, code) end
for _, code in ipairs({
    "while true do end", "repeat local a=0 until false",
    "while true do local function done() return end end",
    "local function f() return f() end f()", "string.rep('ab', 1100000)",
    "for i=1,2000000 do local x=i end",
}) do assert(#scan(code)>0, code) end
local draft = item(fx("script","while true do end"))
draft.LI, draft.SC.new = { OU="new" }, flow(fx("sound_id_self"), fx("item_add", "paper", "2"))
draft.SC.new.ST["2"] = { t="list", e={fx("run_workflow","o","new")} }
assert(#ns.ScanGuardItem(draft).risks==0)
local conditional = item(fx("run_workflow","o","use"))
conditional.SC.use.ST["1"].e[1].cond = {true}
assert(#ns.ScanGuardItem(conditional).risks==0)
local chain = item(fx("run_workflow","o","more"))
chain.SC.more = flow(fx("var_object","o","=","key","value"), fx("run_workflow","o","use"))
assert(#ns.ScanGuardItem(chain).risks==2)
local cycle = item()
cycle.SC.use.ST["1"].n="1"
assert(ns.ScanGuardItem(cycle).high)
local huge = item()
huge.BA.DE = string.rep("x", 524289)
assert(ns.ScanGuardItem(huge).high)
assert(ns.ScanGuardItem(item(), nil, {note=huge.BA.DE}).high)
db.doc = { TY="DO", PA={{TX=huge.BA.DE}} }
assert(ns.ScanGuardItem(item(fx("document_show","doc")),nil,nil,lookup).high)
assert(#scan("while true do setVar(args,'o','key',1) end")==2)
local delayed = item(fx("run_workflow","o","use"))
local steps = delayed.SC.use.ST
steps["2"], steps["1"] = steps["1"], {t="delay", d=1, n="2"}
assert(#ns.ScanGuardItem(delayed).risks==0)
steps["2"].e[2] = fx("item_add","paper","128")
assert(ns.ScanGuardItem(delayed).high)

local inventory, badID = profile.inventory, "root child"
local bad = item(fx("item_add",badID,"128"), fx("run_workflow","o","use"))
bad.LI, bad.SC.destroy = { OD="destroy" }, flow(fx("destroy"))
bad.MD = { RPBOX_SIGNATURE="existing user data" }
db.root, db[badID] = {MD={CB="|cffff0000作者|r\n|Tfake|t"}}, bad
db.safe = item(fx("text", "while true do end"))
db.safe.BA.IC, db.safe.BA.US = "ui-engineering-90-remote-close-icon", nil
RPBox_ItemGuardDB = {version=3, quarantined={safe={visualStates={safe={originalIcon="book",originalUsable=true}}}}}
guard:Initialize()
timer.drain()
assert(db.safe.BA.IC=="book" and db.safe.BA.US and not RPBox_ItemGuardDB.quarantined)
local slot = {id=badID,count=2,madeBy="工匠"}
inventory.content["1"], inventory.content["2"] = {id="safe"}, slot
local function use(key)
    local s = inventory.content[key]
    TRP3_Extended:TriggerEvent(events.ON_SLOT_USE, {slotID=key,info=s,class=db[s.id]}, {info=inventory})
end
use("1")
assert(executed==1 and not guard.dialog)
use("2")
local f = guard.dialog
assert(f:IsShown() and executed==1 and f.item.id==badID and bad.BA.US)
contains(f.name:GetText(),"测试")
contains(f.author:GetText(),"作者")
contains(f.author:GetText(),"工匠")
assert(not f.author:GetText():find("|",1,true))
assert(f.signature==nil and bad.MD.RPBOX_SIGNATURE=="existing user data")
contains(f.detail:GetText(),"128")
contains(f.detail:GetText(),"递归")
f:Hide()
TRP3_API.inventory.useContainerSlotID(inventory,"2")
assert(f:IsShown() and executed==1)
guard:ShowCenter()
local center = guard.center
assert(#center.items==1 and center.rows[1].item.slot==slot)
local function confirm()
    click(f.more); click(f.keep)
    assert(f.confirm:IsShown() and not f.confirm.accept:IsEnabled())
end
confirm()
timer.now = timer.now+2.99
f.confirm._scripts.OnUpdate(f.confirm)
assert(not f.confirm.accept:IsEnabled())
f.confirm.accept._scripts.OnClick(f.confirm.accept)
assert(f.confirm:IsShown() and not guard:Inspect(slot,inventory,"2").kept)
f:Hide()
use("2")
confirm()
timer.now = timer.now+3.01
f.confirm._scripts.OnUpdate(f.confirm)
click(f.confirm.accept)
assert(not f:IsShown() and executed==1 and center.items[1].kept and center.showKept)
use("2")
assert(not f:IsShown() and executed==3)
click(center.blocked)
assert(not center.rows[1]:IsShown())
click(center.kept)
assert(center.rows[1].block:IsShown())
click(center.rows[1].block)
assert(not center.items[1].kept and not center.showKept)
use("2")
assert(f:IsShown() and executed==3)
assert(f.signature==nil and bad.MD.RPBOX_SIGNATURE=="existing user data")
confirm()
timer.now = timer.now+4
f.confirm._scripts.OnUpdate(f.confirm)
click(f.confirm.accept)
bad.SC.use.ST["1"].e[1].args[2]="127"
use("2")
assert(f:IsShown() and not f.item.kept)
local replacement = {id=badID,count=2}
inventory.content["2"]=replacement
click(f.remove)
assert(inventory.content["2"]==replacement and f:IsShown())
use("2")
replacement.content = { ["3"] = {id="safe"} }
click(f.remove)
assert(replacement.content["3"])
replacement.content=nil
click(f.remove)
timer.drain()
assert(not inventory.content["2"] and inventory.content["1"] and db[badID]==bad)
assert(destroyed==0 and not f:IsShown() and #center.items==0)
assert(not next(RPBox_ItemGuardDB.profiles.current))

-- Only live stacks in this profile appear. Native deletion must also remove
-- rows even when the class and another copy still exist in the editor.
local bag = {id="bag",content={["1"]={id=badID},["2"]={id=badID}}}
db.bag = {TY="IT",BA={NA="包",CT=true}}
inventory.content["17"]=bag
for i=3,10 do inventory.content[tostring(i)]={id="safe"} end
TRP3_Extended:TriggerEvent(events.REFRESH_BAG,inventory)
timer.drain()
assert(#center.items==2 and not center.showKept)
contains(center.rows[1].reason:GetText(),"17 › 1")
click(center.rows[1].detail)
confirm()
timer.now=timer.now+3
f.confirm._scripts.OnUpdate(f.confirm)
click(f.confirm.accept)
timer.drain()
assert(center.showKept and #center.items==2 and center.items[2].kept)
TRP3_API.inventory.removeSlotContent(bag,"1",bag.content["1"],false)
timer.drain()
assert(#center.items==1 and center.items[1].slot==bag.content["2"])
local previous = profile
profile,profileID = {inventory={content={["1"]={id=badID}}}}, "other"
callbacks.REGISTER_PROFILES_LOADED()
timer.drain()
assert(#center.items==1 and not center.items[1].kept and not center.showKept)
profile,profileID = previous,"current"
callbacks.REGISTER_PROFILES_LOADED()
timer.drain()
assert(center.showKept and center.items[1].kept)
click(center.rows[1].detail)
assert(f:IsShown() and f.item.kept)
TRP3_API.inventory.removeSlotContent(bag,"2",bag.content["2"],false)
timer.drain()
assert(not f:IsShown() and #center.items==0 and not center.rows[1]:IsShown() and db[badID]==bad)
contains(center.kept:GetText(),"(0)")
contains(center.blocked:GetText(),"(0)")
bad.SC.use.ST["1"].e[1].args[2]="128"
bag.content["3"]={id=badID}
TRP3_API.loc.DR_DELETED = "removed %s x %d"
TRP3_API.utils.message.displayMessage = function(message) contains(message, "removed") end
TRP3_Extended:TriggerEvent(events.ON_SLOT_REMOVE,bag,"3",bag.content["3"],true)
timer.drain()
assert(not f:IsShown() and destroyed==0 and not bag.content["3"] and #center.items==0)
print("PASS item guard: native inventory/compiler, scan, keep, re-block, revision, safe removal")
