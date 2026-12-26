-- Keep risk decisions in native WoW dialogs, independent of the log theme.
local _, ns = ...
local Guard = ns.ItemGuard
local red, gold, green, gray = "|cffff785f", "|cffffd100", "|cff66df96", "|cffb9bdc7"

local function window(name, title, width, height, strata)
    local f = CreateFrame("Frame", name, UIParent, "BasicFrameTemplateWithInset")
    f:SetSize(width, height)
    f:SetPoint("CENTER")
    f:SetFrameStrata(strata)
    f:SetClampedToScreen(true)
    f:SetMovable(true)
    f:EnableMouse(true)
    f:RegisterForDrag("LeftButton")
    f:SetScript("OnDragStart", f.StartMoving)
    f:SetScript("OnDragStop", f.StopMovingOrSizing)
    f.TitleText:SetText(title)
    f:Hide()
    table.insert(UISpecialFrames, name)
    return f
end

local function label(parent, x, y, width, font)
    local l = parent:CreateFontString(nil, "OVERLAY", font or "GameFontHighlight")
    l:SetPoint("TOPLEFT", x, -y)
    l:SetWidth(width)
    l:SetJustifyH("LEFT")
    l:SetWordWrap(false)
    return l
end

local function button(parent, caption, width, onClick)
    local b = CreateFrame("Button", nil, parent, "UIPanelButtonTemplate")
    b:SetSize(width, 25)
    b:SetText(caption)
    b:SetScript("OnClick", onClick)
    return b
end

local function rule(parent, y)
    local line = parent:CreateTexture(nil, "ARTWORK")
    line:SetColorTexture(0.89, 0.72, 0.36, 0.32)
    line:SetPoint("TOPLEFT", 20, -y)
    line:SetPoint("TOPRIGHT", -20, -y)
    line:SetHeight(1)
end

local function finish(f, showKept, ok, err)
    if ok then
        if Guard.center then
            Guard.center.showKept = showKept
            Guard.center.page = 1
        end
        f:Hide()
    else
        f.notice:SetText(red .. err .. "|r")
    end
    Guard:RefreshCenter()
end

local function makeConfirm(f)
    local overlay = CreateFrame("Frame", nil, f)
    overlay:SetFrameLevel(f:GetFrameLevel()+20)
    overlay:SetAllPoints(f)
    overlay:EnableMouse(true)
    local shade = overlay:CreateTexture(nil, "BACKGROUND")
    shade:SetAllPoints(overlay)
    shade:SetColorTexture(0, 0, 0, 0.76)
    local box = CreateFrame("Frame", nil, overlay, "BasicFrameTemplateWithInset")
    box:SetSize(428, 204)
    box:SetPoint("CENTER")
    box.TitleText:SetText("确定要保留这个道具吗？")
    overlay.name = label(box, 22, 43, 384, "GameFontNormalLarge")
    overlay.warning = label(box, 22, 77, 384)
    overlay.warning:SetWordWrap(true)
    overlay.accept = button(box, "确定保留", 130, function()
        local item = f.item
        if not item or not item.confirmAfter or GetTime() < item.confirmAfter then return end
        local ok, err = Guard:Keep(item)
        overlay:Hide()
        finish(f, true, ok, err)
    end)
    overlay.accept:SetPoint("BOTTOMRIGHT", -18, 14)
    local function cancel() overlay:Hide() end
    box.CloseButton:SetScript("OnClick", cancel)
    button(box, "取消", 90, cancel):SetPoint("RIGHT", overlay.accept, "LEFT", -8, 0)
    overlay:SetScript("OnHide", function(self)
        self:SetScript("OnUpdate", nil)
        if f.item then f.item.confirmAfter = nil end
    end)
    overlay:Hide()
    return overlay
end

local function startConfirmation(f)
    f.keep:Hide()
    local overlay = f.confirm
    overlay.name:SetText(f.item.name)
    local scope = f.item.scan.revision and "当前人物卡将放行此版本的同类道具。"
        or "数据超出检查上限，仅本次登录放行这一件。"
    overlay.warning:SetText(red .. "道具仍可能导致游戏卡死或存档损坏。|r\n\n" .. scope
        .. "确认后不会自动使用，可在道具防护中心再次拉黑。")
    f.item.confirmAfter = GetTime() + 3
    overlay.accept:SetEnabled(false)
    local function update(self)
        local left = math.ceil(f.item.confirmAfter - GetTime())
        if left > 0 then
            self.accept:SetText("确定保留 (" .. left .. ")")
        else
            self.accept:SetEnabled(true)
            self.accept:SetText("确定保留")
            self:SetScript("OnUpdate", nil)
        end
    end
    overlay:Show()
    update(overlay)
    overlay:SetScript("OnUpdate", update)
end

local function makeDialog()
    local f = window("RPBoxGuardReport", "RPBox · TRP3 道具防护盾", 556, 460, "DIALOG")
    local icon = f:CreateTexture(nil, "ARTWORK")
    icon:SetTexture("Interface\\Icons\\INV_Shield_06")
    icon:SetSize(44, 44)
    icon:SetPoint("TOPLEFT", 25, -44)
    local border = f:CreateTexture(nil, "OVERLAY")
    border:SetTexture("Interface\\Buttons\\UI-Quickslot2")
    border:SetSize(76, 76)
    border:SetPoint("CENTER", icon, "CENTER")
    f.name = label(f, 86, 43, 447, "GameFontNormalLarge")
    f.status = label(f, 86, 72, 445)
    f.author = label(f, 23, 103, 340)
    label(f, 366, 103, 175):SetText(red .. "可伪造，未经核实|r")
    f.signature = label(f, 23, 127, 510)
    rule(f, 154)
    f.summary = label(f, 23, 167, 510, "GameFontNormal")
    local scroll = CreateFrame("ScrollFrame", nil, f, "UIPanelScrollFrameTemplate")
    scroll:SetPoint("TOPLEFT", 24, -194)
    scroll:SetPoint("BOTTOMRIGHT", -46, 100)
    local body = CreateFrame("Frame", nil, scroll)
    body:SetSize(480, 1)
    scroll:SetScrollChild(body)
    f.detail = label(body, 0, 0, 478)
    f.detail:SetWordWrap(true)
    f.detail:SetNonSpaceWrap(true)
    f.body, f.scroll = body, scroll
    rule(f, 374)
    f.notice = label(f, 23, 386, 512, "GameFontHighlightSmall")
    f.close = button(f, "保持隔离", 108, function() f:Hide() end)
    f.close:SetPoint("BOTTOMLEFT", 20, 17)
    f.more = button(f, "更多 ▼", 86, function()
        if f.keep:IsShown() then f.keep:Hide() else f.keep:Show() end
    end)
    f.more:SetPoint("BOTTOMRIGHT", -20, 17)
    f.remove = button(f, "删除道具", 122, function() finish(f, false, Guard:Delete(f.item)) end)
    f.remove:SetPoint("RIGHT", f.more, "LEFT", -3, 0)
    f.keep = button(f, "保留并标记安全…", 166, function() startConfirmation(f) end)
    f.keep:SetPoint("TOPRIGHT", f.more, "BOTTOMRIGHT", 0, -2)
    f.keep:Hide()
    f.block = button(f, "再次拉黑", 115, function() finish(f, false, Guard:Block(f.item)) end)
    f.block:SetPoint("BOTTOMRIGHT", -20, 17)
    f.confirm = makeConfirm(f)
    f:SetScript("OnHide", function()
        f.confirm:Hide()
        f.keep:Hide()
        f.item = nil
    end)
    return f
end

function Guard:ShowReport(item)
    self.dialog = self.dialog or makeDialog()
    local f = self.dialog
    f.confirm:Hide()
    f.keep:Hide()
    f.item = item
    f.name:SetText(item.name)
    local status = item.scan.high and "高风险" or "需复核"
    f.status:SetText(item.kept and green .. "手动标记安全|r  ·  " .. red .. status .. "仍存在|r"
        or red .. status .. "  ·  已隔离，本次未执行|r")
    f.author:SetText("制作人  " .. item.author .. (item.maker and "    制造者  " .. item.maker or ""))
    local function setSignature(verified, state)
        if f.item ~= item then return end
        if verified then
            f.signature:SetText(green .. "RPBox 签名已认证|r    " .. gray .. "仍需留意下方风险|r")
        elseif state == "invalid" then
            f.signature:SetText(red .. "RPBox 签名校验失败，内容可能已更改|r")
        elseif state == "checking" then
            f.signature:SetText(gray .. "正在校验 RPBox 来源…|r")
        elseif state == "foreign" then
            f.signature:SetText(gray .. "RPBox 未认证（未配对或来自其他设备）|r")
        else
            f.signature:SetText(gray .. "RPBox 签名未认证（可选，不影响使用）|r")
        end
    end
    if ns.VerifyItemSignature then
        setSignature(ns.VerifyItemSignature(item.id, item.class, setSignature))
    else
        setSignature(false)
    end
    f.summary:SetText(("扫描发现 %d 项风险"):format(#item.scan.risks))
    local parts = {}
    for i, risk in ipairs(item.scan.risks) do
        parts[i] = gold .. i .. ". " .. risk.title .. "|r\n" .. risk.body
    end
    f.detail:SetText(table.concat(parts, "\n\n"))
    f.body:SetHeight(f.detail:GetStringHeight() + 12)
    f.scroll:UpdateScrollChildRect()
    f.scroll:SetVerticalScroll(0)
    f.close:SetText(item.kept and "关闭" or "保持隔离")
    if item.kept then
        f.notice:SetText(gray .. "再次拉黑后，下次使用将重新提示。|r")
        f.block:Show()
        f.more:Hide()
        f.remove:Hide()
    else
        f.block:Hide()
        f.more:Show()
        f.remove:Show()
        f.remove:SetText(item.scan.high and "删除道具" or "删除此格道具")
        f.notice:SetText(("直接删除%s的 %s 件道具，无法撤销。不执行摧毁脚本。"):format(
            item.location or "当前格", tostring(item.count)))
    end
    f:Show()
end

local PAGE = 6
local function render(f)
    local list, blocked, kept = {}, 0, 0
    for _, item in ipairs(f.items) do
        if item.kept then kept = kept+1 else blocked = blocked+1 end
        if item.kept == f.showKept then list[#list+1] = item end
    end
    f.blocked:SetText("已隔离 (" .. blocked .. ")")
    f.kept:SetText("手动标记安全 (" .. kept .. ")")
    f.blocked:SetEnabled(f.showKept)
    f.kept:SetEnabled(not f.showKept)
    local pages = math.max(1, math.ceil(#list / PAGE))
    f.page = math.min(pages, math.max(1, f.page))
    f.prev:SetEnabled(f.page > 1)
    f.next:SetEnabled(f.page < pages)
    f.pageText:SetText(f.page .. " / " .. pages)
    for i, row in ipairs(f.rows) do
        local item = list[(f.page-1)*PAGE+i]
        row.item = item
        if item then
            row.name:SetText(item.name .. (item.count ~= 1 and " × " .. tostring(item.count) or ""))
            row.reason:SetText(gray .. item.location .. "|r   " .. (item.kept and green or red)
                .. (item.kept and "手动标记安全" or item.scan.risks[1].title) .. "|r")
            row.detail:SetText(item.kept and "查看详情" or "查看并处理")
            if item.kept then row.block:Show() else row.block:Hide() end
            row:Show()
        else
            row:Hide()
        end
    end
    f.empty:SetText(#list == 0 and (f.showKept and "还没有手动标记安全的道具" or "当前背包没有隔离中的道具") or "")
end

local function makeCenter()
    local f = window("RPBoxGuardCenter", "RPBox · 道具防护中心", 560, 464, "HIGH")
    f.page, f.showKept, f.items, f.rows = 1, false, {}, {}
    f.blocked = button(f, "已隔离", 118, function() f.page, f.showKept = 1, false; render(f) end)
    f.blocked:SetPoint("TOPLEFT", 20, -40)
    f.kept = button(f, "手动标记安全", 165, function() f.page, f.showKept = 1, true; render(f) end)
    f.kept:SetPoint("LEFT", f.blocked, "RIGHT", 5, 0)
    button(f, "重新扫描背包", 130, function() Guard:RefreshCenter() end):SetPoint("TOPRIGHT", -20, -40)
    f.status = label(f, 24, 79, 512, "GameFontHighlightSmall")
    rule(f, 104)
    f.empty = label(f, 30, 235, 500)
    f.empty:SetJustifyH("CENTER")
    for i = 1, PAGE do
        local row = CreateFrame("Frame", nil, f)
        row:SetSize(520, 50)
        row:SetPoint("TOPLEFT", 20, -106-(i-1)*50)
        row.name = label(row, 4, 6, 304, "GameFontNormal")
        row.reason = label(row, 4, 27, 304, "GameFontHighlightSmall")
        row.detail = button(row, "查看详情", 105, function() Guard:ShowReport(row.item) end)
        row.detail:SetPoint("LEFT", 309, 0)
        row.block = button(row, "再次拉黑", 100, function()
            local ok, err = Guard:Block(row.item)
            if ok then
                f.showKept, f.page = false, 1
                Guard:RefreshCenter()
            else
                f.status:SetText(red .. err .. "|r")
            end
        end)
        row.block:SetPoint("RIGHT")
        f.rows[i] = row
    end
    rule(f, 409)
    f.prev = button(f, "上一页", 90, function() f.page = f.page-1; render(f) end)
    f.next = button(f, "下一页", 90, function() f.page = f.page+1; render(f) end)
    f.prev:SetPoint("BOTTOM", -96, 16)
    f.next:SetPoint("BOTTOM", 96, 16)
    f.pageText = label(f, 233, 428, 94)
    f.pageText:SetJustifyH("CENTER")
    f:SetScript("OnHide", function()
        f.slots, f.items = nil, {}
        for _, row in ipairs(f.rows) do row.item = nil end
    end)
    return f
end

function Guard:RefreshCenter()
    local f = self.center
    if not f or not f:IsShown() then return end
    local slots, profile = self:Inventory()
    f.slots, f.items = slots, {}
    render(f)
    f.empty:SetText("")
    if not slots then
        f.status:SetText("请启用 TRP3 Extended 并等待人物卡加载完成。")
        return
    end
    local cursor, results = 1, {}
    local function batch()
        if f.slots ~= slots then return end
        local stop = math.min(#slots, cursor+5)
        for i = cursor, stop do
            local s = slots[i]
            local item = self:Inspect(s.slot, s.container, s.key)
            if item then
                item.location = s.location
                results[#results+1] = item
            end
        end
        cursor = stop+1
        if cursor <= #slots then
            f.status:SetText(("正在扫描当前背包  %d / %d"):format(stop, #slots))
            C_Timer.After(0, batch)
        else
            f.slots = nil
            table.sort(results, function(a,b) return a.location < b.location end)
            f.items = results
            if profile ~= f.profile or f.autoSelect then
                f.profile, f.autoSelect, f.page = profile, false, 1
                f.showKept = #results > 0
                for _, item in ipairs(results) do if not item.kept then f.showKept = false; break end end
            end
            f.status:SetText(RPBox_Config.itemGuardEnabled == false and red .. "防护盾已关闭，隔离和使用提示暂不生效。|r"
                or ("已检查当前背包 %d 格道具。保留仅对当前人物卡的同版道具生效。"):format(#slots))
            render(f)
        end
    end
    batch()
end

function Guard:QueueRefresh()
    local dialog = self.dialog
    local item = dialog and dialog.item
    if item and (item.slot.id ~= item.id or not item.container.content or item.container.content[item.key] ~= item.slot
        or (tonumber(item.slot.count) or 1) ~= item.count) then
        dialog:Hide()
    end
    local f = self.center
    if not f or not f:IsShown() or f.pending then return end
    f.pending = true
    C_Timer.After(0.15, function() f.pending = false; self:RefreshCenter() end)
end

function Guard:ShowCenter()
    self.center = self.center or makeCenter()
    self.center.autoSelect = true
    self.center:Show()
    self:RefreshCenter()
end
