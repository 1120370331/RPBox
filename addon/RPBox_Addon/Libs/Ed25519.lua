-- Ed25519 verification only, port of the public domain TweetNaCl.js nacl.js
-- (dchest/tweetnacl-js, e6141a20553498697e9e7d92fbc4517994caff52).
-- Only public values are processed here. The caller pins the public key.
local _, ns = ...
local sha512 = ns.SHA512
local floor, byte, char = math.floor, string.byte, string.char
local D = {0x78a3,0x1359,0x4dca,0x75eb,0xd8ab,0x4141,0x0a4d,0x0070,0xe898,0x7779,0x4079,0x8cc7,0xfe73,0x2b6f,0x6cee,0x5203}
local D2 = {0xf159,0x26b2,0x9b94,0xebd6,0xb156,0x8283,0x149a,0x00e0,0xd130,0xeef3,0x80f2,0x198e,0xfce7,0x56df,0xd9dc,0x2406}
local X = {0xd51a,0x8f25,0x2d60,0xc956,0xa7b2,0x9525,0xc760,0x692c,0xdc5c,0xfdd6,0xe231,0xc0a4,0x53fe,0xcd6e,0x36d3,0x2169}
local Y = {0x6658,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666,0x6666}
local I = {0xa0b0,0x4a0e,0x1b27,0xc4ee,0xe478,0xad2f,0x1806,0x2f43,0xd7a7,0x3dfb,0x0099,0x2b4d,0xdf0b,0x4fc1,0x2480,0x2b83}
local L = {0xed,0xd3,0xf5,0x5c,0x1a,0x63,0x12,0x58,0xd6,0x9c,0xf7,0xa2,0xde,0xf9,0xde,0x14,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,16}
local zero, one = {}, {}
for i=1,16 do zero[i],one[i]=0,0 end
one[1]=1

local function carry(x)
    for i=1,16 do
        local c=floor(x[i]/65536)
        x[i]=x[i]-c*65536
        if i==16 then x[1]=x[1]+38*c else x[i+1]=x[i+1]+c end
    end
end

local function encode(x)
    local t,m,out={},{},{}
    for i=1,16 do t[i]=x[i] end
    carry(t); carry(t); carry(t)
    for pass=1,2 do
        local borrow=0
        for i=1,16 do
            local v=t[i]-(i==1 and 65517 or i==16 and 32767 or 65535)-borrow
            m[i],borrow=v%65536,v<0 and 1 or 0
        end
        if borrow==0 then t,m=m,t end
    end
    for i=1,16 do out[i]=char(t[i]%256,floor(t[i]/256)) end
    return table.concat(out)
end

local function plus(a,b)
    local r={}
    for i=1,16 do r[i]=a[i]+b[i] end
    return r
end

local function minus(a,b)
    local r={}
    for i=1,16 do r[i]=a[i]-b[i] end
    return r
end

local function mul(a,b)
    local t={}
    for i=1,31 do t[i]=0 end
    for i=1,16 do
        local x=a[i]
        for j=1,16 do t[i+j-1]=t[i+j-1]+x*b[j] end
    end
    for i=1,15 do t[i]=t[i]+38*t[i+16] end
    carry(t); carry(t)
    return t
end

local function power(x, inverse)
    local c=x
    for i=inverse and 253 or 250,0,-1 do
        c=mul(c,c)
        if (inverse and i~=2 and i~=4) or (not inverse and i~=1) then c=mul(c,x) end
    end
    return c
end

local function add(p,q)
    local a=mul(minus(p[2],p[1]),minus(q[2],q[1]))
    local b=mul(plus(p[1],p[2]),plus(q[1],q[2]))
    local c=mul(mul(p[4],q[4]),D2)
    local z=mul(p[3],q[3])
    local d=plus(z,z)
    local e,f,g,h=minus(b,a),minus(d,c),plus(d,c),plus(b,a)
    return {mul(e,f),mul(h,g),mul(g,f),mul(e,h)}
end

local function pointBytes(p)
    local z=power(p[3],true)
    local x,y=encode(mul(p[1],z)),encode(mul(p[2],z))
    return y:sub(1,31)..char(byte(y,32)+128*(byte(x)%2))
end

local function unpackNeg(key)
    local y={}
    for i=1,16 do y[i]=byte(key,i*2-1)+256*byte(key,i*2) end
    y[16]=y[16]%32768
    local yy=mul(y,y)
    local num,den=minus(yy,one),plus(one,mul(yy,D))
    local d2=mul(den,den)
    local d6=mul(mul(d2,d2),d2)
    local x=power(mul(mul(d6,num),den),false)
    x=mul(mul(mul(mul(x,num),den),den),den)
    local function valid() return encode(mul(mul(x,x),den))==encode(num) end
    if not valid() then x=mul(x,I) end
    if not valid() then return end
    if byte(encode(x))%2==floor(byte(key,32)/128) then x=minus(zero,x) end
    return {x,y,one,mul(x,y)}
end

local function reduce(hash)
    local x={byte(hash,1,64)}
    for i=64,33,-1 do
        local c=0
        for j=i-32,i-13 do
            x[j]=x[j]+c-16*x[i]*L[j-i+33]
            c=floor((x[j]+128)/256)
            x[j]=x[j]-c*256
        end
        x[i-12]=x[i-12]+c
        x[i]=0
    end
    local c,high=0,floor(x[32]/16)
    for i=1,32 do
        x[i]=x[i]+c-high*L[i]
        c=floor(x[i]/256)
        x[i]=x[i]%256
    end
    for i=1,32 do x[i]=x[i]-c*L[i] end
    for i=1,32 do
        x[i+1]=x[i+1]+floor(x[i]/256)
        x[i]=x[i]%256
    end
    return x
end

local function multiply(q,s,tick)
    local p={zero,one,one,zero}
    for i=255,0,-1 do
        local swap=floor(s[floor(i/8)+1]/2^(i%8))%2==1
        if swap then p,q=q,p end
        q,p=add(q,p),add(p,p)
        if swap then p,q=q,p end
        if tick and i%4==0 then tick() end
    end
    return p
end

local function hexBytes(hex)
    return (hex:gsub("%x%x",function(x) return char(tonumber(x,16)) end))
end
ns.HexBytes = hexBytes

function ns.VerifyEd25519(key,message,sig,tick)
    if #key~=32 or #sig~=64 then return false end
    local s={byte(sig,33,64)}
    for i=32,1,-1 do
        if s[i]<L[i] then break end
        if s[i]>L[i] or i==1 then return false end
    end
    local q=unpackNeg(key)
    if not q then return false end
    if tick then tick() end
    local r=sig:sub(1,32)
    local digest=hexBytes(sha512(r..key..message))
    local a=multiply(q,reduce(digest),tick)
    local b=multiply({X,Y,one,mul(X,Y)},s,tick)
    return r==pointBytes(add(a,b))
end
