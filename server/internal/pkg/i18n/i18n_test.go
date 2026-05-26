package i18n

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBundle_T(t *testing.T) {
	b, err := New("zh-CN")
	assert.NoError(t, err)

	// 中文
	assert.Equal(t, "节点不存在", b.T("zh-CN", "node.not_found"))
	// 英文
	assert.Equal(t, "Node not found", b.T("en-US", "node.not_found"))
	// 容错：zh -> zh-CN
	assert.Equal(t, "节点不存在", b.T("zh", "node.not_found"))
	// 容错：en -> en-US
	assert.Equal(t, "Node not found", b.T("en", "node.not_found"))
	// Accept-Language 头部格式
	assert.Equal(t, "节点不存在", b.T("zh-CN,zh;q=0.9", "node.not_found"))
	// 未知 lang 回退默认
	assert.Equal(t, "节点不存在", b.T("fr", "node.not_found"))
	// 未知 key 返回 key 本身
	assert.Equal(t, "no.such.key", b.T("zh-CN", "no.such.key"))
}

func TestBundle_DefaultFallback(t *testing.T) {
	b, err := New("not-exist")
	assert.NoError(t, err)
	assert.Equal(t, "zh-CN", b.defaultLang)
}
