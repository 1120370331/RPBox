package trp3

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	rules "github.com/rpbox/guard"
	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

const receiptField = "RPBOX_RECEIPT"

// Finding contains human-readable diagnostics, never executable source.
type Finding struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Report is stored privately. Only moderator endpoints expose it.
type Report struct {
	Hash      string    `json:"hash"`
	Rules     string    `json:"rules"`
	Status    string    `json:"status"`
	Findings  []Finding `json:"findings"`
	ScannedAt time.Time `json:"scanned_at"`
	Digest    string    `json:"digest,omitempty"`
}

var ruleID = fmt.Sprintf("4.1-%x", sha256.Sum256([]byte(rules.Lua+rules.Scan+rules.Canonical)))[:16]
var slots = make(chan struct{}, 3)
var compiled = sync.OnceValues(func() ([]*lua.FunctionProto, error) {
	var out []*lua.FunctionProto
	for _, source := range []string{rules.Lua, rules.Scan, rules.Canonical, inspectClasses} {
		tree, err := parse.Parse(strings.NewReader(source), "guard")
		if err != nil {
			return nil, err
		}
		fn, err := lua.Compile(tree, "guard")
		if err != nil {
			return nil, err
		}
		out = append(out, fn)
	}
	return out, nil
})

// Never compile a player string. Only these bundled rules run in the VM.
const inspectClasses = `
local _, ns = ...
function ns.inspect(id,root)
    local classes, count, high, findings = {}, 0, false, {}
    local function collect(k,c)
        count=count+1
        if count>512 or classes[k] or type(c)~="table" then error("bad object tree") end
        classes[k]=c
        for _,group in ipairs({"IN","QE","ST"}) do
            for name,child in pairs(c[group] or {}) do collect(k.." "..name,child) end
        end
    end
    collect(id,root)
    local function lookup(key)
        if not classes[key] and #findings<16 then
            findings[#findings+1]={title="外部文档需要复核",body="引用的文档未包含在本次导出中，无法核验其内容。"}
        end
        return classes[key]
    end
    for key,c in pairs(classes) do
        if c.TY=="IT" or c.TY=="DO" then
            local result=ns.ScanGuardItem(c,nil,nil,lookup)
            if result.high then high=true end
            for _,risk in ipairs(result.risks) do
                if #findings<16 then
                    if key~=id then risk.body=ns.GuardText(key,"子对象").." · "..risk.body end
                    findings[#findings+1]=risk
                end
            end
        elseif #findings<16 then
            findings[#findings+1]={title="子对象需要复核",body="包含未覆盖的对象类型，不能自动签发。"}
        end
    end
    if #findings>0 then return high and "high" or "review", findings, "" end
    return "pass",findings,ns.ItemCanonical(id,root)
end
`

// literalDecoder decodes a bounded AceSerializer tree, including typed keys.
// No loadstring, expression evaluation or table coercion is involved.
type literalDecoder struct {
	cells int
	raw   string
	nodes int
}

func (d *literalDecoder) value(depth int) (lua.LValue, error) {
	d.nodes++
	if d.nodes > 60000 || depth > 40 || len(d.raw) < 2 {
		return nil, errFormat
	}
	if strings.HasPrefix(d.raw, "^T") {
		d.raw = d.raw[2:]
		t := &lua.LTable{Metatable: lua.LNil}
		maxIndex := 0
		for !strings.HasPrefix(d.raw, "^t") {
			k, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			switch key := k.(type) {
			case lua.LString:
				if len(key) > 1024 {
					return nil, errFormat
				}
			case lua.LNumber:
				if key > lua.LNumber(maxIndex) {
					if key > 60000 {
						return nil, errFormat
					}
					d.cells += int(key) - maxIndex
					if d.cells > 120000 {
						return nil, errFormat
					}
					maxIndex = int(key)
				}
				if key > 60000 || key < -60000 || math.Trunc(float64(key)) != float64(key) {
					return nil, errFormat
				}
			default:
				return nil, errFormat
			}
			if t.RawGet(k) != lua.LNil {
				return nil, errFormat
			}
			v, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			t.RawSet(k, v)
		}
		d.raw = d.raw[2:]
		return t, nil
	}
	n, err := consume(d.raw, depth)
	if err != nil {
		return nil, err
	}
	token := d.raw[:n]
	d.raw = d.raw[n:]
	switch token[1] {
	case 'S':
		if n == 2 {
			return lua.LString(""), nil
		}
		s, err := stringValue(token)
		return lua.LString(s), err
	case 'B', 'b':
		return lua.LBool(token[1] == 'B'), nil
	case 'F', 'N':
		val, exp, scaled := strings.Cut(token[2:], "^f")
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return nil, errFormat
		}
		if scaled {
			e, err := strconv.Atoi(exp)
			if err != nil || e > 1024 || e < -1074 {
				return nil, errFormat
			}
			f = math.Ldexp(f, e)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errFormat
		}
		return lua.LNumber(f), nil
	}
	return nil, errFormat
}

func inspect(ctx context.Context, e *Export, report *Report) error {
	if e.Root == "" || len(e.Root) > 256 || strings.Contains(e.Root, " ") {
		return errFormat
	}
	raw := e.tuple["^N3"]
	if len(raw) > 4<<20 {
		report.Status = "high"
		report.Findings = []Finding{{"导出数据过大", "解压后的对象超过 4 MiB，已停止分析，可能造成内存激增。"}}
		return nil
	}
	decoder := literalDecoder{raw: raw}
	object, err := decoder.value(0)
	if err != nil || decoder.raw != "" {
		return errFormat
	}
	root, ok := object.(*lua.LTable)
	if !ok || root.RawGetString(receiptField) != lua.LNil {
		return errFormat
	}
	protos, err := compiled()
	if err != nil {
		return err
	}
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer L.Close()
	L.SetContext(ctx)
	for _, lib := range []lua.LGFunction{lua.OpenBase, lua.OpenString, lua.OpenMath, lua.OpenTable} {
		L.Push(L.NewFunction(lib))
		if err := L.PCall(0, 0, nil); err != nil {
			return err
		}
	}
	for _, k := range []string{"loadstring", "load", "loadfile", "dofile", "require", "module", "collectgarbage"} {
		L.SetGlobal(k, lua.LNil)
	}
	ns := L.NewTable()
	ns.RawSetString("ReviewOnly", lua.LTrue)
	for _, proto := range protos {
		if err := L.CallByParam(lua.P{Fn: L.NewFunctionFromProto(proto), Protect: true}, lua.LString("RPBox"), ns); err != nil {
			return err
		}
	}
	if err := L.CallByParam(lua.P{Fn: ns.RawGetString("inspect"), NRet: 3, Protect: true}, lua.LString(e.Root), object); err != nil {
		return err
	}
	report.Status = L.Get(-3).String()
	findings := L.Get(-2).(*lua.LTable)
	for i := 1; i <= findings.Len(); i++ {
		f := findings.RawGetInt(i).(*lua.LTable)
		report.Findings = append(report.Findings, Finding{f.RawGetString("title").String(), f.RawGetString("body").String()})
	}
	if report.Status == "pass" {
		report.Digest = fmt.Sprintf("%x", sha512.Sum512([]byte(L.Get(-1).String())))
	}
	return nil
}

// Scan reuses a report only for the identical player export and scanner build.
func Scan(code, previous string) *Report {
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(code)))
	var old Report
	if previous != "" && json.Unmarshal([]byte(previous), &old) == nil && old.Hash == hash && old.Rules == ruleID && old.Status != "error" {
		return &old
	}
	r := &Report{Hash: hash, Rules: ruleID, ScannedAt: time.Now().UTC(), Status: "error"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return r
	}
	e, err := ParseExport(code)
	if err == nil {
		err = inspect(ctx, e, r)
	}
	if err != nil {
		r.Status = "error"
		r.Findings = []Finding{{"扫描未完成", "无法完整解析或扫描超时。请核对玩家导入代码，未完成扫描的版本不会签发。"}}
	}
	return r
}

// Stored encodes the private snapshot for GORM.
func (r *Report) Stored() string {
	if r == nil {
		return ""
	}
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	return string(b)
}

// Issue binds the actual approved player export to one paired recipient.
// Recipient tags are per receipt. Neither the pairing secret nor user ID is exported.
func (r *Report) Issue(key ed25519.PrivateKey, code string, item, author uint, pairing string) (string, error) {
	if len(key) != ed25519.PrivateKeySize || len(pairing) != 128 || r == nil || r.Rules != ruleID || r.Status != "pass" || len(r.Digest) != 128 || r.Hash != fmt.Sprintf("%x", sha256.Sum256([]byte(code))) {
		return "", errFormat
	}
	if _, err := hex.DecodeString(pairing); err != nil {
		return "", errFormat
	}
	e, err := ParseExport(code)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	audience := sha512.Sum512([]byte(fmt.Sprintf("RPBox/pair/v1;%s;%x", pairing, nonce)))
	payload := fmt.Sprintf("rpbox1:%d:%d:%x:%x:%s", item, author, nonce, audience[:16], r.Digest)
	receipt := fmt.Sprintf("%s:%x", payload, ed25519.Sign(key, []byte(payload)))
	class := tableWith(e.class, map[string]string{"^S" + receiptField: "^S" + receipt})
	return pack("^1" + tableWith(e.tuple, map[string]string{"^N3": class}) + "^^")
}
