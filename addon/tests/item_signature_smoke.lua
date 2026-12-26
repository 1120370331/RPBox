-- Synthetic fixture exported through AceSerializer -> Go API -> LibDeflate.
-- Key and receipt are public test vectors. No signing key in the addon.
local timer=assert(loadfile("addon/tests/main_frame_playback_smoke.lua"))("ui-host")
local ns={}
local function loadModule(name)
    assert(loadfile("addon/RPBox_Addon/"..name..".lua"))("RPBox_Addon",ns)
end
loadModule("Libs/SHA512")
loadModule("Libs/Ed25519")
loadModule("ItemCanonical")
local public=ns.HexBytes("8ba4bcae8669c62494de9c715ca5a8e743af6460b58e803d6219fd29eb925c01")
local receipt="rpbox1:1:1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb:56c2e9fe32c701ca547754b5bfb32b7c:"
    .."b48c0ed71974e59c1214629abb6abec88e05c85297ee93e894799ecfc173d897ae4da9021fdd9347ef1abdd6a6c68d79f0e84d0244cb6f1c1df8d91fa6e49eca:"
    .."c154e7ad5e57231d709f80c5f1d957abce16c3e2e85c547572b9ca49e72ae8201f1f271a8618ed605a76e2220828ee1598b6480c1379d6dd5fd4c9a1e7dee804"
local verify=ns.VerifyEd25519
local v2=ns.HexBytes("d4fab12ea643fedf753706d9b09212d8442eeb12367a9a774a82458c52b0d664")
local signature="rpbox2:1:1:"..receipt:match(":(%x+):%x+$")..":"
    .."04150f96d75b5e9f7aff28ee22d40569d60e9ea65b7a2998a5e8de115c99f1925e8d9ef00a2e54f81c52c304a7c75b0bb527fece52806825da20d2a357154d0b"
ns.VerifyEd25519=function(_,message,sig,tick)
    return verify(message:match("^rpbox2:") and v2 or public,message,sig,tick)
end
loadModule("ItemSignature")
local effect={id="text",args={"星光指向北方。"}}
local root={TY="IT",BA={NA="星光罗盘",US=true,VA=0,WE=0.125,DE="|cffffff00示例|r"},
    MD={CB="示例作者-金色平原",V=12},US={SC="use"},SC={use={ST={["1"]={t="list",e={effect}}}}},
    IN={page={TY="DO",BA={NA="说明"},PA={{TX="册页"}}}},RPBOX_RECEIPT=receipt}
TRP3_DB={global={Oak=root,["Oak page"]=root.IN.page}}
TRP3_API={extended={getRootClassID=function(id) return id:match("^[^ ]+") end}}
local function status(expected)
    local complete
    local valid,state=ns.VerifyItemSignature("Oak",root,function(_,result) complete=result end)
    if state=="checking" then
        timer.drain()
        assert(complete==expected,complete)
        valid,state=ns.VerifyItemSignature("Oak",root)
    end
    assert(state==expected and valid==(expected=="verified"),state)
end
-- v1 still verifies as a source signature without install-specific state.
status("verified")
root.RPBOX_RECEIPT=nil
root.MD.RPBOX_SIGNATURE=signature
local registered,shown
TRP3_ItemTooltip={
    ref={info={id="Oak"},class=root},
    HookScript=function(_,event,fn) assert(event=="OnShow");shown=fn end,
    NumLines=function() return 0 end,
    AddLine=function(self,label) self.label=label end,
}
TRP3_API.extended.registerObject=function() end
hooksecurefunc=function(api,name,fn)
    assert(api==TRP3_API.extended and name=="registerObject")
    registered=fn
end
ns.InstallItemTooltip()
registered("Oak",root)
timer.drain()
shown(TRP3_ItemTooltip)
assert(TRP3_ItemTooltip.label:find("RPBox 来源已认证",1,true))
root.securityLevel,root.details=3,{other=true}
status("verified")
assert(ns.VerifyItemSignature("Oak page",root.IN.page))
assert(not ns.VerifyItemSignature("Oak page",{}))
root.MD.CB="伪造"
status("invalid")
root.MD.CB="示例作者-金色平原"
root.IN.page.PA[1].TX="改动"
status("invalid")
root.IN.page.PA[1].TX="册页"
effect.args[1]="替换"
status("invalid")
effect.args[1]="星光指向北方。"
root.MD.RPBOX_SIGNATURE=signature:sub(1,-2).."0"
status("invalid")
root.MD.RPBOX_SIGNATURE=signature
root.RPBOX_RECEIPT=receipt
status("invalid")
root.RPBOX_RECEIPT=nil
status("verified")
root.MD.RPBOX_SIGNATURE=nil
status("unsigned")
print("PASS automatic import, metadata signature, tooltip, tampering, legacy receipt and unsigned copy")
