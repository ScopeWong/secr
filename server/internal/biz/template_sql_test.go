package biz

import (
	"reflect"
	"testing"
)

// TestLookupContextPath 嵌套 / 数组下标 / 未命中
func TestLookupContextPath(t *testing.T) {
	ctx := map[string]any{
		"task_id": "tk_1",
		"metadata": map[string]any{
			"qa": "yes",
			"res": map[string]any{
				"status": map[string]any{"code": float64(200), "msg": "ok"},
				"items":  []any{map[string]any{"k": "v0"}, map[string]any{"k": "v1"}},
			},
		},
	}
	cases := []struct {
		path string
		want any
		ok   bool
	}{
		{"task_id", "tk_1", true},
		{"metadata.qa", "yes", true},
		{"metadata.res.status.code", float64(200), true},
		{"metadata.res.items.1.k", "v1", true},
		{"metadata.res.items.5.k", nil, false},
		{"metadata.no.such.field", nil, false},
		{"", nil, false},
		{"metadata..qa", nil, false}, // 空段
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			got, ok := LookupContextPath(ctx, c.path)
			if ok != c.ok {
				t.Fatalf("ok mismatch: got=%v want=%v", ok, c.ok)
			}
			if ok && !reflect.DeepEqual(got, c.want) {
				t.Fatalf("value mismatch: got=%v want=%v", got, c.want)
			}
		})
	}
}

// TestRenderSQLWithPayload ${path} → ? + args 顺序，${*} 整体 JSON
func TestRenderSQLWithPayload(t *testing.T) {
	ctx := map[string]any{
		"task_id": "tk_1",
		"name":    "qa",
		"state":   "succeeded",
		"metadata": map[string]any{
			"run_id": "12345",
			"res":    map[string]any{"status": map[string]any{"code": float64(0)}},
		},
	}

	t.Run("basic", func(t *testing.T) {
		tmpl := "INSERT INTO cb (id,run,code) VALUES (${task_id}, ${metadata.run_id}, ${metadata.res.status.code})"
		sqlOut, args, missing := RenderSQLWithPayload(tmpl, ctx)
		want := "INSERT INTO cb (id,run,code) VALUES (?, ?, ?)"
		if sqlOut != want {
			t.Fatalf("sql=%q want=%q", sqlOut, want)
		}
		if len(missing) != 0 {
			t.Fatalf("missing should be empty: %v", missing)
		}
		if !reflect.DeepEqual(args, []any{"tk_1", "12345", float64(0)}) {
			t.Fatalf("args mismatch: %v", args)
		}
	})

	t.Run("star whole payload", func(t *testing.T) {
		tmpl := "INSERT INTO cb (raw) VALUES (${*})"
		sqlOut, args, _ := RenderSQLWithPayload(tmpl, ctx)
		if sqlOut != "INSERT INTO cb (raw) VALUES (?)" {
			t.Fatalf("sql=%q", sqlOut)
		}
		if len(args) != 1 {
			t.Fatalf("args len=%d", len(args))
		}
		s, ok := args[0].(string)
		if !ok {
			t.Fatalf("arg should be JSON string, got=%T", args[0])
		}
		if s == "" || s[0] != '{' {
			t.Fatalf("arg JSON malformed: %q", s)
		}
	})

	t.Run("missing keeps literal", func(t *testing.T) {
		tmpl := "UPDATE x SET a=${nope}, b=${task_id} WHERE 1=1"
		sqlOut, args, missing := RenderSQLWithPayload(tmpl, ctx)
		want := "UPDATE x SET a=${nope}, b=? WHERE 1=1"
		if sqlOut != want {
			t.Fatalf("sql=%q want=%q", sqlOut, want)
		}
		if !reflect.DeepEqual(args, []any{"tk_1"}) {
			t.Fatalf("args=%v", args)
		}
		if !reflect.DeepEqual(missing, []string{"nope"}) {
			t.Fatalf("missing=%v", missing)
		}
	})

	t.Run("no dollar passthrough", func(t *testing.T) {
		tmpl := "SELECT 1"
		sqlOut, args, missing := RenderSQLWithPayload(tmpl, ctx)
		if sqlOut != tmpl || args != nil || missing != nil {
			t.Fatalf("unexpected: %q %v %v", sqlOut, args, missing)
		}
	})

	t.Run("dollar but no curly is literal", func(t *testing.T) {
		// 注意：MySQL 模板仅识别 ${...}；裸 $name 一律保留——避免误吞 SQL 注释 / 字面 $
		tmpl := "INSERT INTO x VALUES ($1, ${task_id})"
		sqlOut, _, _ := RenderSQLWithPayload(tmpl, ctx)
		want := "INSERT INTO x VALUES ($1, ?)"
		if sqlOut != want {
			t.Fatalf("sql=%q want=%q", sqlOut, want)
		}
	})
}

// TestPreviewSQLRendered 仅 UI 预览：字符串加引号、数字裸、未命中保留字面
func TestPreviewSQLRendered(t *testing.T) {
	ctx := map[string]any{
		"task_id": "tk_1",
		"metadata": map[string]any{
			"run_id": "12345",
			"code":   float64(0),
		},
	}
	tmpl := "INSERT INTO cb (id, code, miss) VALUES (${task_id}, ${metadata.code}, ${nope})"
	got, missing := PreviewSQLRendered(tmpl, ctx)
	want := "INSERT INTO cb (id, code, miss) VALUES ('tk_1', 0, ${nope})"
	if got != want {
		t.Fatalf("got=%q\nwant=%q", got, want)
	}
	if !reflect.DeepEqual(missing, []string{"nope"}) {
		t.Fatalf("missing=%v", missing)
	}
}

// TestPreviewSQLRendered_StringEscape 单引号转义
func TestPreviewSQLRendered_StringEscape(t *testing.T) {
	ctx := map[string]any{
		"name": "O'Brien",
	}
	tmpl := "INSERT INTO x (n) VALUES (${name})"
	got, _ := PreviewSQLRendered(tmpl, ctx)
	want := "INSERT INTO x (n) VALUES ('O''Brien')"
	if got != want {
		t.Fatalf("got=%q want=%q", got, want)
	}
}
