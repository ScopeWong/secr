package biz

import (
	"encoding/json"
	"strings"
	"unicode"
)

// renderTemplate 用 metadata 渲染模板字符串。
//
// 支持以下两种变量语法（任意一种命中即替换）：
//   - $name        // 简单语法：以 $ 起始，后接 [a-zA-Z0-9_-]+
//   - ${name}      // 大括号语法：花括号内可包含连字符等
//
// 行为：
//   - 仅用 metadata 顶层字段；命中则替换为该字段的字符串形式（数字/布尔走 fmt 默认）。
//   - 未命中（或 metadata 不可解析）则**保留原字面量**（与需求 6"不存在则跳过"一致）。
//   - metadata 为空字符串时直接返回原字符串。
//   - 非法 JSON 时也直接返回原字符串。
func renderTemplate(tmpl, metadata string) string {
	if tmpl == "" || metadata == "" {
		return tmpl
	}
	if !strings.ContainsRune(tmpl, '$') {
		return tmpl
	}
	kv := parseMetadataKV(metadata)
	if len(kv) == 0 {
		return tmpl
	}
	var b strings.Builder
	b.Grow(len(tmpl))
	i := 0
	for i < len(tmpl) {
		c := tmpl[i]
		if c != '$' {
			b.WriteByte(c)
			i++
			continue
		}
		// $$  -> 转义为字面 $
		if i+1 < len(tmpl) && tmpl[i+1] == '$' {
			b.WriteByte('$')
			i += 2
			continue
		}
		// ${name}
		if i+1 < len(tmpl) && tmpl[i+1] == '{' {
			end := strings.IndexByte(tmpl[i+2:], '}')
			if end < 0 {
				// 无关闭花括号，按原样输出
				b.WriteByte(c)
				i++
				continue
			}
			name := tmpl[i+2 : i+2+end]
			if v, ok := kv[name]; ok {
				b.WriteString(v)
			} else {
				b.WriteString(tmpl[i : i+2+end+1])
			}
			i += 2 + end + 1
			continue
		}
		// $name
		j := i + 1
		for j < len(tmpl) && isVarRune(rune(tmpl[j])) {
			j++
		}
		if j == i+1 {
			b.WriteByte(c)
			i++
			continue
		}
		name := tmpl[i+1 : j]
		if v, ok := kv[name]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(tmpl[i:j])
		}
		i = j
	}
	return b.String()
}

func isVarRune(r rune) bool {
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	if r == '_' || r == '-' {
		return true
	}
	return false
}

// parseMetadataKV 把 metadata JSON 解析为 map[string]string（顶层字段）。
// 非 object 或 invalid JSON 都返回 nil。
func parseMetadataKV(metadata string) map[string]string {
	metadata = strings.TrimSpace(metadata)
	if metadata == "" {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(metadata), &raw); err != nil {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = stringifyAny(v)
	}
	return out
}

func stringifyAny(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		// json 数字默认 float64；如果是整数就打成整数
		if x == float64(int64(x)) {
			return formatInt(int64(x))
		}
		return formatFloat(x)
	default:
		// 复杂结构序列化回 JSON
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func formatInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func formatFloat(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// ----------------------------------------------------------------------------
// M10：CallbackPayload 模板能力扩展（仅 MySQL 回调使用，HTTP 回调维持原 renderTemplate）
//
// 设计要点：
//   - "context" 是任意 JSON 可序列化对象（biz.CallbackPayload marshal 后的 map[string]any）。
//   - 占位语法只接受花括号形式 ${path}，path 用 . 分割层级；空路径 ${} 被视作非占位、原样保留。
//   - 特殊占位 ${*} 表示"整个 context 序列化为 JSON 字符串"。
//   - 数组下标支持 numeric 索引：${list.0.code}（与 metadata.res.0.status.code 一致）。
//   - 未命中的占位整体保留原字面量（与 renderTemplate 行为一致），便于人眼定位错配。
//
// 安全：本文件 _不_ 把展开值拼回 SQL，只输出参数列表 + 占位 ?，由调用方走 db.Exec 参数化。
// ----------------------------------------------------------------------------

// LookupContextPath 从 ctx 按点路径取值；命中返回 (value, true)，否则 (nil, false)。
//
// 数组下标用纯数字段表示；越界 / 非对象不可索引时返回 not-found。
func LookupContextPath(ctx any, path string) (any, bool) {
	if path == "" {
		return nil, false
	}
	parts := strings.Split(path, ".")
	cur := ctx
	for _, seg := range parts {
		if seg == "" {
			return nil, false
		}
		switch v := cur.(type) {
		case map[string]any:
			next, ok := v[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			// 仅纯数字段才解释为数组索引
			idx, err := atoiStrict(seg)
			if err != nil || idx < 0 || idx >= len(v) {
				return nil, false
			}
			cur = v[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// atoiStrict 等价于 strconv.Atoi，但避免拉入 strconv（保持本文件 import 极简）。
// 仅接受 [0-9]+，不接受负号。
func atoiStrict(s string) (int, error) {
	if s == "" {
		return 0, errBadInt
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errBadInt
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

type tmplErr string

func (e tmplErr) Error() string { return string(e) }

const errBadInt tmplErr = "not a non-negative integer"

// RenderSQLWithPayload 把 SQL 模板里的 ${path} 占位替换为 "?"，并按出现顺序收集对应参数值。
//
// 行为：
//   - "${*}" → 整个 ctx 序列化成 JSON 字符串作为一个参数。
//   - "${a.b.c}" → LookupContextPath(ctx, "a.b.c")；命中：取出值（复杂结构序列化为 JSON）；未命中：保留 "${a.b.c}" 字面量、不计入参数。
//   - 其它字符按原文输出。
//   - 不识别的 $name 形式（无花括号）一律按字面量保留——避免与用户 SQL 中的 `$$` / 字符串字面量冲突。
//
// 返回 (sqlWithPlaceholders, args, missingPaths)：
//   - sqlWithPlaceholders 永远以 "?" 替代命中占位；
//   - args 顺序与 sqlWithPlaceholders 中 "?" 顺序一致；
//   - missingPaths 用于让前端 UI 提示"哪些占位没命中"——不会阻断执行。
func RenderSQLWithPayload(tmpl string, ctx any) (string, []any, []string) {
	if tmpl == "" {
		return tmpl, nil, nil
	}
	if !strings.ContainsRune(tmpl, '$') {
		return tmpl, nil, nil
	}

	var (
		out     strings.Builder
		args    []any
		missing []string
	)
	out.Grow(len(tmpl))
	i := 0
	for i < len(tmpl) {
		c := tmpl[i]
		// 仅处理 "${...}"；其余原样输出（包含单独的 $）
		if c != '$' || i+1 >= len(tmpl) || tmpl[i+1] != '{' {
			out.WriteByte(c)
			i++
			continue
		}
		end := strings.IndexByte(tmpl[i+2:], '}')
		if end < 0 {
			// 无关闭，按字面量
			out.WriteByte(c)
			i++
			continue
		}
		path := tmpl[i+2 : i+2+end]
		full := tmpl[i : i+2+end+1] // "${path}"
		i += 2 + end + 1

		// 空路径 ${} 不当作占位
		if path == "" {
			out.WriteString(full)
			continue
		}

		if path == "*" {
			// 整体 JSON 字符串
			b, err := json.Marshal(ctx)
			if err != nil {
				out.WriteString(full)
				missing = append(missing, "*")
				continue
			}
			out.WriteByte('?')
			args = append(args, string(b))
			continue
		}

		v, ok := LookupContextPath(ctx, path)
		if !ok {
			// 未命中：保留字面量，便于 preview 高亮
			out.WriteString(full)
			missing = append(missing, path)
			continue
		}

		out.WriteByte('?')
		args = append(args, normalizeSQLArg(v))
	}
	return out.String(), args, missing
}

// normalizeSQLArg 把 LookupContextPath 命中的值规范化为 driver 友好的实参：
//   - string / 数值 / bool 直接透传；
//   - nil 透传（驱动转 NULL）；
//   - 复杂对象（map / slice）序列化为 JSON 字符串。
func normalizeSQLArg(v any) any {
	switch x := v.(type) {
	case nil, string, bool:
		return x
	case float64, float32, int, int32, int64, uint, uint32, uint64:
		return x
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// PreviewSQLRendered 仅用于 UI 预览：把 ${path} 替换为人眼可读的字面量
// （字符串加 '...'、其它走 fmt 默认）。**绝不**用于真实 DB 执行，
// 因为这会被 SQL 注入。生产执行必须走 RenderSQLWithPayload + db.Exec(?, args...)。
func PreviewSQLRendered(tmpl string, ctx any) (string, []string) {
	if tmpl == "" {
		return tmpl, nil
	}
	if !strings.ContainsRune(tmpl, '$') {
		return tmpl, nil
	}

	var out strings.Builder
	var missing []string
	out.Grow(len(tmpl))

	i := 0
	for i < len(tmpl) {
		c := tmpl[i]
		if c != '$' || i+1 >= len(tmpl) || tmpl[i+1] != '{' {
			out.WriteByte(c)
			i++
			continue
		}
		end := strings.IndexByte(tmpl[i+2:], '}')
		if end < 0 {
			out.WriteByte(c)
			i++
			continue
		}
		path := tmpl[i+2 : i+2+end]
		full := tmpl[i : i+2+end+1]
		i += 2 + end + 1

		if path == "" {
			out.WriteString(full)
			continue
		}

		if path == "*" {
			b, err := json.Marshal(ctx)
			if err != nil {
				out.WriteString(full)
				missing = append(missing, "*")
				continue
			}
			out.WriteByte('\'')
			out.WriteString(escapeSQLString(string(b)))
			out.WriteByte('\'')
			continue
		}

		v, ok := LookupContextPath(ctx, path)
		if !ok {
			out.WriteString(full)
			missing = append(missing, path)
			continue
		}
		out.WriteString(formatPreviewLiteral(v))
	}
	return out.String(), missing
}

// formatPreviewLiteral 仅用于 UI 预览；把任意值打成"看起来像 SQL 字面量"的字符串。
func formatPreviewLiteral(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		return "'" + escapeSQLString(x) + "'"
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		if x == float64(int64(x)) {
			return formatInt(int64(x))
		}
		return formatFloat(x)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "''"
		}
		return "'" + escapeSQLString(string(b)) + "'"
	}
}

// escapeSQLString 仅用于 UI 预览的字符串转义（单引号 doubled），不保证用作真实 SQL 安全。
func escapeSQLString(s string) string {
	if !strings.ContainsAny(s, "'\\") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for _, r := range s {
		switch r {
		case '\'':
			b.WriteString("''")
		case '\\':
			b.WriteString("\\\\")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
