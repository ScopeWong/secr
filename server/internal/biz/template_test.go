package biz

import "testing"

func TestRenderTemplate(t *testing.T) {
	cases := []struct {
		name string
		tmpl string
		md   string
		want string
	}{
		{"empty md keeps tmpl", "$name x", "", "$name x"},
		{"missing key kept", "hello $foo end", `{"name":"abc"}`, "hello $foo end"},
		{"basic substitute", "name=$name", `{"name":"abc"}`, "name=abc"},
		{"brace substitute", "name=${user-name}", `{"user-name":"u1"}`, "name=u1"},
		{"int value", "n=$n", `{"n":42}`, "n=42"},
		{"bool value", "ok=$ok", `{"ok":true}`, "ok=true"},
		{"escape dollar", "price=$$100", `{"a":"x"}`, "price=$100"},
		{"unclosed brace kept", "x=${oops", `{"oops":"y"}`, "x=${oops"},
		{"trailing dollar kept", "trailing $", `{"x":"y"}`, "trailing $"},
		{"chinese keep", "task=$name done", `{"name":"测试任务"}`, "task=测试任务 done"},
		{"invalid json keeps", "$x", `{not-json`, "$x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := renderTemplate(c.tmpl, c.md)
			if got != c.want {
				t.Fatalf("got=%q want=%q", got, c.want)
			}
		})
	}
}
