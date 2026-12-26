-- The server key is pinned at release. Never accept a key carried by an item.
local _, ns = ...
local sha512, hexBytes, check, canonical = ns.SHA512, ns.HexBytes, ns.VerifyEd25519, ns.ItemCanonical
local public = ns.HexBytes("d4453fbace03a801f0c0c16ceba14c8c867dd9ef7917b6860e8c4b76002c5fb0")
local cache, pending = {}, {}
local hooked = false

-- New exports carry the signature inside the class metadata. The first
-- beta's root receipt can also establish provenance, without device state.
local function signatureFor(root)
    if type(root) ~= "table" then return nil end
    local meta = type(root.MD)=="table" and root.MD or {}
    local signature = meta.RPBOX_SIGNATURE
    if signature ~= nil then
        if root.RPBOX_RECEIPT ~= nil or type(signature)~="string" or signature:sub(1,7)~="rpbox2:" then return false end
        return signature
    end
    local legacy = root.RPBOX_RECEIPT
    if legacy ~= nil and (type(legacy)~="string" or legacy:sub(1,7)~="rpbox1:") then return false end
    return legacy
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
    local payload,digest,sig = receipt:match("^(rpbox2:%d+:%d+:([0-9a-f]+)):([0-9a-f]+)$")
    if not payload then
        local nonce,audience
        payload,nonce,audience,digest,sig = receipt:match(
            "^(rpbox1:%d+:%d+:([0-9a-f]+):([0-9a-f]+):([0-9a-f]+)):([0-9a-f]+)$")
        if not payload or #nonce~=32 or #audience~=32 then return "invalid" end
    end
    if #digest~=128 or #sig~=128 then return "invalid" end
    if not check(public,payload,hexBytes(sig),tick) then return "invalid" end
    if sha512(raw,tick)~=digest then return "invalid" end
    return "verified"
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
        if not ok then state="invalid" end
        if ok then
            if #cache>=4 then table.remove(cache,1) end
            cache[#cache+1]={raw=job.raw,receipt=job.receipt,state=state}
        end
        for _,handler in pairs(job.handlers) do
            local current=TRP3_DB.global[job.id]
            local valid,same=pcall(canonical,job.id,current)
            local status=(valid and current==job.root and same==job.raw and signatureFor(current)==job.receipt) and state or "invalid"
            handler(status=="verified",status)
        end
    end
    C_Timer.After(0,advance)
end

function ns.VerifyItemSignature(id,class,callback,channel)
    local rootID=TRP3_API.extended.getRootClassID(id)
    local root=TRP3_DB and TRP3_DB.global and TRP3_DB.global[rootID]
    local receipt=signatureFor(root)
    if receipt==nil then return false,"unsigned" end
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
        job={id=rootID,root=root,receipt=receipt,raw=raw,handlers={}}
        pending[root]=job
        schedule(job)
    elseif job.raw~=raw or job.receipt~=receipt then return false,"invalid" end
    if callback then job.handlers[channel or "report"]=callback end
    return false,"checking"
end

local labels={
    verified="|cff66df96RPBox 来源已认证|r",
    invalid="|cffff785fRPBox 签名校验失败，内容可能已更改|r",
    checking="|cffb9bdc7正在校验 RPBox 来源…|r",
}

function ns.InstallItemTooltip()
    local tip=TRP3_ItemTooltip
    if not tip or hooked then return end
    hooked=true
    -- TRP3's importer copies MD into its own database before registering.
    -- Pre-verify that exact object after import. Hover still rechecks content.
    if hooksecurefunc and TRP3_API.extended.registerObject then
        hooksecurefunc(TRP3_API.extended,"registerObject",function(id,root)
            if not signatureFor(root) or TRP3_DB.global[id]~=root then return end
            C_Timer.After(0,function()
                if TRP3_DB.global[id]==root then ns.VerifyItemSignature(id,root) end
            end)
        end)
    end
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
