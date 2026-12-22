// Package trp3 reads Extended item exports as data. Workflow text and typed
// table keys are copied byte-for-byte when updating the distribution envelope.
package trp3

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789()"
const maxDecoded = 10 << 20
const shortLimit = 500000 // Extended's SUPPOSED_SERIAL_SIZE_LIMIT

var errFormat = errors.New("请提供完整的 TRP3 Extended 道具导出代码")
var ErrCurrent = errors.New("道具已适配此版本或更新版本")

type Identity struct {
	Root, Creator string
	Revision      int
}

type Export struct {
	Identity
	tuple, meta       map[string]string
	class             map[string]string
	build, savedBuild int
}

func unpack(code string) (string, error) {
	code = strings.TrimSpace(code)
	if len(code) > maxDecoded || len(code) < 2 {
		return "", errFormat
	}
	if strings.HasPrefix(code, "^1") {
		return code, nil
	}
	if code[0] != '!' || len(code) >= shortLimit {
		return "", errFormat
	}
	data := make([]byte, 0, len(code)*3/4)
	var bits, n uint
	for i := 1; i < len(code); i++ {
		v := strings.IndexByte(alphabet, code[i])
		if v < 0 {
			return "", errFormat
		}
		bits |= uint(v) << n
		n += 6
		if n >= 8 {
			data = append(data, byte(bits))
			bits >>= 8
			n -= 8
		}
	}
	if n >= 6 || bits != 0 {
		return "", errFormat
	}
	r := flate.NewReader(bytes.NewReader(data))
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, maxDecoded+1))
	if err != nil || len(raw) > maxDecoded {
		return "", errFormat
	}
	return string(raw), nil
}

func pack(raw string) (string, error) {
	var compressed bytes.Buffer
	w, err := flate.NewWriter(&compressed, flate.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err = w.Write([]byte(raw)); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteByte('!')
	var bits, n uint
	for _, v := range compressed.Bytes() {
		bits |= uint(v) << n
		n += 8
		for n >= 6 {
			out.WriteByte(alphabet[bits&63])
			bits >>= 6
			n -= 6
		}
	}
	if n > 0 {
		out.WriteByte(alphabet[bits&63])
	}
	if out.Len() >= shortLimit {
		return "", errors.New("更新后的字串超过游戏导入长度限制")
	}
	return out.String(), nil
}

// consume scans one AceSerializer value without coercing keys or re-encoding
// nested tables, floats, escaped strings, or scripts.
func consume(s string, depth int) (int, error) {
	if depth > 128 || len(s) < 2 || s[0] != '^' {
		return 0, errFormat
	}
	switch s[1] {
	case 'T':
		i := 2
		for !strings.HasPrefix(s[i:], "^t") {
			for j := 0; j < 2; j++ {
				n, err := consume(s[i:], depth+1)
				if err != nil {
					return 0, err
				}
				i += n
			}
		}
		return i + 2, nil
	case 'B', 'b':
		return 2, nil
	case 'N', 'S', 'F':
		end := strings.IndexByte(s[2:], '^')
		if end < 0 {
			return 0, errFormat
		}
		end += 2
		if s[1] != 'S' {
			number := s[2:end]
			if _, err := strconv.ParseFloat(number, 64); err != nil && number != "1.#INF" && number != "-1.#INF" {
				return 0, errFormat
			}
		}
		if s[1] == 'F' {
			if !strings.HasPrefix(s[end:], "^f") {
				return 0, errFormat
			}
			exponentEnd := strings.IndexByte(s[end+2:], '^')
			if exponentEnd < 1 {
				return 0, errFormat
			}
			if _, err := strconv.Atoi(s[end+2 : end+2+exponentEnd]); err != nil {
				return 0, errFormat
			}
			end += 2 + exponentEnd
		}
		return end, nil
	default:
		return 0, errFormat
	}
}

func fields(table string) (map[string]string, error) {
	if !strings.HasPrefix(table, "^T") {
		return nil, errFormat
	}
	m := make(map[string]string)
	for i := 2; i < len(table); {
		if table[i:] == "^t" {
			return m, nil
		}
		kn, err := consume(table[i:], 0)
		if err != nil {
			return nil, err
		}
		k := table[i : i+kn]
		i += kn
		vn, err := consume(table[i:], 0)
		if err != nil {
			return nil, err
		}
		if _, dup := m[k]; dup || len(m) > 4096 {
			return nil, errFormat
		}
		m[k] = table[i : i+vn]
		i += vn
	}
	return nil, errFormat
}

func integer(token string) (int, error) {
	if !strings.HasPrefix(token, "^N") {
		return 0, errFormat
	}
	n, err := strconv.ParseInt(token[2:], 10, 32)
	if err != nil || n < 0 || n >= 2147483647 {
		return 0, errFormat
	}
	return int(n), nil
}

func stringValue(token string) (string, error) {
	if !strings.HasPrefix(token, "^S") || len(token) < 3 {
		return "", errFormat
	}
	var result strings.Builder
	raw := strings.ReplaceAll(token[2:], "||", "|")
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '~' {
			i++
			if i >= len(raw) {
				return "", errFormat
			}
			switch c = raw[i]; c {
			case 'z':
				c = 30
			case '{':
				c = 127
			case '|':
				c = '~'
			case '}':
				c = '^'
			default:
				if c < 64 || c > 96 {
					return "", errFormat
				}
				c -= 64
			}
		}
		result.WriteByte(c)
	}
	return result.String(), nil
}

func ParseExport(code string) (*Export, error) {
	raw, err := unpack(code)
	if err != nil {
		return nil, err
	}
	// AceSerializer ignores unescaped ASCII whitespace in pasted exports.
	if strings.IndexFunc(raw, func(r rune) bool { return r <= 32 }) >= 0 {
		var compact strings.Builder
		compact.Grow(len(raw))
		for i := 0; i < len(raw); i++ {
			if raw[i] > 32 {
				compact.WriteByte(raw[i])
			}
		}
		raw = compact.String()
	}
	if !strings.HasPrefix(raw, "^1^T") || !strings.HasSuffix(raw, "^t^^") {
		return nil, errFormat
	}
	tuple, err := fields(raw[2 : len(raw)-2])
	if err != nil {
		return nil, err
	}
	if len(tuple) != 3 && !(len(tuple) == 4 && strings.HasPrefix(tuple["^N4"], "^S")) {
		return nil, errFormat
	}
	class, err := fields(tuple["^N3"])
	if err != nil || class["^STY"] != "^SIT" || !strings.HasPrefix(class["^SBA"], "^T") {
		return nil, errFormat
	}
	meta, err := fields(class["^SMD"])
	if err != nil {
		return nil, err
	}
	root, err := stringValue(tuple["^N2"])
	if err != nil {
		return nil, err
	}
	creator, err := stringValue(meta["^SCB"])
	if err != nil {
		return nil, err
	}
	revision := 0 // Legacy objects without MD.V import as revision zero in Extended.
	if token, ok := meta["^SV"]; ok {
		revision, err = integer(token)
		if err != nil {
			return nil, err
		}
	}
	build, err := integer(tuple["^N1"])
	if err != nil || build == 0 {
		return nil, errFormat
	}
	saved := 0
	if token, ok := meta["^StV"]; ok {
		saved, err = integer(token)
		if err != nil {
			return nil, err
		}
	}
	return &Export{Identity: Identity{root, creator, revision}, tuple: tuple, class: class, meta: meta, build: build, savedBuild: saved}, nil
}

func tableWith(m map[string]string, updates map[string]string) string {
	keys := make([]string, 0, len(m)+len(updates))
	for k := range m {
		keys = append(keys, k)
	}
	for k := range updates {
		if _, ok := m[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out strings.Builder
	out.WriteString("^T")
	for _, k := range keys {
		v, ok := updates[k]
		if !ok {
			v = m[k]
		}
		out.WriteString(k)
		out.WriteString(v)
	}
	out.WriteString("^t")
	return out.String()
}

// Upgrade mirrors the version fields written by Extended's editor save and
// short export. The private upload supplies identity and a revision floor;
// only the player's existing payload is ever distributed.
func (e *Export) Upgrade(source Identity, build int, version string) (string, error) {
	if e.Root != source.Root || e.Creator != source.Creator {
		return "", errors.New("完整代码与玩家字串的道具 ID 或创建者不同")
	}
	sameDisplay := func(token string) bool { return strings.TrimPrefix(strings.TrimPrefix(token, "^S"), "v") == version }
	if build < e.build || build < e.savedBuild || (build == e.build && build == e.savedBuild && sameDisplay(e.tuple["^N4"]) && sameDisplay(e.meta["^SdV"])) {
		return "", ErrCurrent
	}
	revision := max(e.Revision, source.Revision) + 1
	if revision >= 2147483647 {
		return "", errors.New("道具修订号已达上限")
	}
	n := fmt.Sprintf("^N%d", build)
	display := "^S" + version
	metadata := tableWith(e.meta, map[string]string{"^StV": n, "^SdV": display, "^SV": fmt.Sprintf("^N%d", revision)})
	class := tableWith(e.class, map[string]string{"^SMD": metadata})
	return pack("^1" + tableWith(e.tuple, map[string]string{"^N1": n, "^N3": class, "^N4": display}) + "^^")
}
