-- The server key is pinned at release. Never accept a key carried by an item.
local _, ns = ...
local sha512, hexBytes, check, canonical = ns.SHA512, ns.HexBytes, ns.VerifyEd25519, ns.ItemCanonical
local public = ns.HexBytes("d4453fbace03a801f0c0c16ceba14c8c867dd9ef7917b6860e8c4b76002c5fb0")
local cache, pending, generation = {}, {}, 0
local hooked = false

local function devices()
    RPBox_Config.guardDevices = RPBox_Config.guardDevices or {}
    return RPBox_Config.guardDevices
end

function ns.PairItemGuard(secret, clear)
    local keys = devices()
    if clear then
        RPBox_Config.guardDevices = {}
        print("|cffffcc44[RPBox]|r 已清除道具来源配对。未认证的道具仍可使用。")
    elseif not secret or secret == "" then
        print(("[RPBox] 已配对 %d 台客户端。在 RPBox 道具详情复制配对命令并粘贴执行，请勿转发。"):format(#keys))
        return
    elseif #secret == 32 and secret:match("^[0-9a-f]+$") then
        local digest = sha512(secret)
        for i=#keys,1,-1 do if keys[i] == digest then table.remove(keys,i) end end
        if #keys >= 4 then table.remove(keys,1) end
        keys[#keys+1] = digest
        print("|cff66df96[RPBox]|r 配对成功。现在可从该客户端复制道具，导入后在背包悬停查看来源。")
    else
        print("|cffff785f[RPBox]|r 命令格式有误，请从 RPBox 道具详情重新复制。")
        return
    end
    generation, cache = generation+1, {}
end

-- A nested item must be the very same object registered from the signed root.
local function owns(rootID,root,id,class)
    if id == rootID then return class == root end
    local function visit(parent,object,depth)
        if type(object)~="table" or depth>40 then return false end
        for _,key in ipairs({"IN","QE","ST"}) do
            for name,child in pairs(object[key] or {}) do
                local path = parent .. " " .. name
                if path==id and child==class then return true end
                if id:sub(1,#path+1)==path.." " and visit(path,child,depth+1) then return true end
            end
        end
        return false
    end
    return visit(rootID,root,0)
end

local function verify(raw,receipt,tick)
    local payload,nonce,audience,digest,sig = receipt:match(
        "^(rpbox1:%d+:%d+:([0-9a-f]+):([0-9a-f]+):([0-9a-f]+)):([0-9a-f]+)$")
    if not payload or #nonce~=32 or #audience~=32 or #digest~=128 or #sig~=128 then return "invalid" end
    if not check(public,payload,hexBytes(sig),tick) then return "invalid" end
    if sha512(raw,tick)~=digest then return "invalid" end
    for _,key in ipairs(devices()) do
        if sha512("RPBox/pair/v1;"..key..";"..nonce):sub(1,32)==audience then return "verified" end
    end
    return "foreign"
end

-- Split public-key verification and hashing over frames. Cache only an exact
-- match of content AND receipt. Never use a stored 'verified' field.
local function schedule(job)
    local start, steps
    local function tick()
        steps=steps+1
        if (start and debugprofilestop()-start>=3) or steps>=6 then coroutine.yield() end
    end
    local thread=coroutine.create(function() return verify(job.raw,job.receipt,tick) end)
    local function advance()
        start,steps=debugprofilestop and debugprofilestop(),0
        local ok,state=coroutine.resume(thread)
        if ok and coroutine.status(thread)~="dead" then C_Timer.After(0,advance); return end
        pending[job.root]=nil
        if not ok or job.generation~=generation then state="invalid" end
        if ok and job.generation==generation then
            if #cache>=4 then table.remove(cache,1) end
            cache[#cache+1]={raw=job.raw,receipt=job.receipt,state=state}
        end
        for _,handler in pairs(job.handlers) do
            local current=TRP3_DB.global[job.id]
            local valid,same=pcall(canonical,job.id,current)
            local status=(valid and current==job.root and same==job.raw and current.RPBOX_RECEIPT==job.receipt) and state or "invalid"
            handler(status=="verified",status)
        end
    end
    C_Timer.After(0,advance)
end

function ns.VerifyItemSignature(id,class,callback,channel)
    local rootID=TRP3_API.extended.getRootClassID(id)
    local root=TRP3_DB and TRP3_DB.global and TRP3_DB.global[rootID]
    if not root or root.RPBOX_RECEIPT==nil then return false,"unsigned" end
    local receipt=root.RPBOX_RECEIPT
    if type(receipt)~="string" or #receipt>400 then return false,"invalid" end
    local ok,raw=pcall(canonical,rootID,root)
    if not ok or not owns(rootID,root,id,class) then return false,"invalid" end
    for _,record in ipairs(cache) do
        if record.receipt==receipt and record.raw==raw then return record.state=="verified",record.state end
    end
    local job=pending[root]
    if not job then
        local count=0
        for _ in pairs(pending) do count=count+1 end
        if count>=4 then return false,"unsigned" end
        job={id=rootID,root=root,receipt=receipt,raw=raw,generation=generation,handlers={}}
        pending[root]=job
        schedule(job)
    elseif job.raw~=raw or job.receipt~=receipt then return false,"invalid" end
    if callback then job.handlers[channel or "report"]=callback end
    return false,"checking"
end

local labels={
    verified="|cff66df96RPBox 来源已认证|r",
    invalid="|cffff785fRPBox 签名校验失败，内容可能已更改|r",
    foreign="|cffb9bdc7RPBox 未认证（未配对或来自其他设备）|r",
    checking="|cffb9bdc7正在校验 RPBox 来源…|r",
}

function ns.InstallItemTooltip()
    local tip=TRP3_ItemTooltip
    if not tip or hooked then return end
    hooked=true
    local serial=0
    tip:HookScript("OnShow",function(self)
        serial=serial+1
        local ref=self.ref
        local slot=ref and ref.info
        if not slot or not slot.id or not ref.class then return end
        local token,index=serial,self:NumLines()+1
        local function update(_,status)
            if token~=serial or not self:IsShown() or self.ref~=ref or ref.info~=slot then return end
            local line=self.GetLeftLine and self:GetLeftLine(index) or _G["TRP3_ItemTooltipTextLeft"..index]
            if line then line:SetText(labels[status] or ""); self:Show() end
        end
        local _,status=ns.VerifyItemSignature(slot.id,ref.class,update,"tooltip")
        if labels[status] then self:AddLine(labels[status],1,1,1,true) end
    end)
end
