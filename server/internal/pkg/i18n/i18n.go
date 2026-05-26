package i18n

import (
	"context"
	"embed"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed locales/*.yaml
var localeFS embed.FS

type ctxKey struct{}

type Bundle struct {
	defaultLang string
	mu          sync.RWMutex
	langs       map[string]map[string]string // lang -> key -> message
}

// New 创建 Bundle 并加载内置语言资源
func New(defaultLang string) (*Bundle, error) {
	b := &Bundle{defaultLang: defaultLang, langs: map[string]map[string]string{}}
	entries, err := localeFS.ReadDir("locales")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := localeFS.ReadFile("locales/" + e.Name())
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		if err := yaml.Unmarshal(data, &m); err != nil {
			return nil, err
		}
		lang := strings.TrimSuffix(e.Name(), ".yaml")
		b.langs[lang] = m
	}
	if _, ok := b.langs[defaultLang]; !ok {
		b.defaultLang = "zh-CN"
	}
	return b, nil
}

// T 翻译给定 key
func (b *Bundle) T(lang, key string) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	lang = b.normalize(lang)
	if m, ok := b.langs[lang]; ok {
		if v, ok := m[key]; ok {
			return v
		}
	}
	if m, ok := b.langs[b.defaultLang]; ok {
		if v, ok := m[key]; ok {
			return v
		}
	}
	return key
}

// normalize 将 Accept-Language 头部规范化为已支持的 lang code
func (b *Bundle) normalize(lang string) string {
	if lang == "" {
		return b.defaultLang
	}
	// 简单匹配：从 "zh-CN,zh;q=0.9" 取第一段
	first := strings.SplitN(lang, ",", 2)[0]
	first = strings.TrimSpace(first)
	if _, ok := b.langs[first]; ok {
		return first
	}
	// 容错 zh -> zh-CN, en -> en-US
	switch strings.ToLower(strings.SplitN(first, "-", 2)[0]) {
	case "zh":
		if _, ok := b.langs["zh-CN"]; ok {
			return "zh-CN"
		}
	case "en":
		if _, ok := b.langs["en-US"]; ok {
			return "en-US"
		}
	}
	return b.defaultLang
}

// WithLang 把语言放入 ctx
func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, ctxKey{}, lang)
}

// FromCtx 从 ctx 取语言
func FromCtx(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(string)
	return v
}
