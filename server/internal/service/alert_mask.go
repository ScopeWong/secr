// Copyright (c) Secr.
//
// alert_mask.go — M8.5：告警渠道配置敏感字段在 API 边界做脱敏 / 还原。
//
// 设计目标：
//   - 后端 DB 中仍以"明文 JSON"形式存储 alert_channels.config（保留诊断 / 直连
//     SMTP / 企微 hook 的可读性，避免引入密钥派生 / 轮换 / 解密失败的复杂性）。
//   - 在所有"对外暴露 channel 详情"的入口（List / Get / 单条返回）前，
//     调用 MaskChannelConfig 把 SMTP.password / WeCom.webhook_url 替换为占位符
//     SecretMask = "••••••"，确保前端永远拿不到真实凭证。
//   - 在 Update 入口接收配置时，调用 MergeChannelConfigSecret 检测占位符；
//     若占位符未被用户改动，则用 DB 中的真值替换回去，避免"开了一次编辑窗口
//     就把 password 洗成 ••••••"。
//
// 之所以不做对称加密：本服务部署形态以"单实例 + SQLite/MySQL"为主，密钥需要
// 与 DB 同环境保存，加密只能防"DB 文件被冷拷贝"，不能防"server 进程被攻破"，
// 收益 ≪ 接口边界脱敏。后续若上 KMS / Vault 再升级到落库加密，本层依然适用。

package service

import (
	"encoding/json"
)

// SecretMask 敏感字段对外返回时使用的占位符。
//
// 选用 6 个 U+2022 BULLET：
//   - 长度暗示"这里是被遮蔽的密钥"而非真实空字符串
//   - 不与任何合法密码 / URL 重叠（含非 ASCII 字符）
//   - 字符串等值比较即可识别（见 MergeChannelConfigSecret）
const SecretMask = "••••••"

// MaskChannelConfig 把 raw JSON 中的敏感字段替换为 SecretMask。
//
// 行为：
//   - rawConfig 为空 → 原样返回（兼容旧数据 / 测试桩）
//   - JSON 解析失败 → 原样返回（不应在 API 边界吞掉解析错误，由上层校验）
//   - 按 channelType 路由：
//   - "smtp":  password
//   - "wecom": webhook_url
//   - 其它类型：原样返回
//
// 返回值为新串；原入参不会被修改（gorm 取出的 *data.AlertChannel 由调用方按需复制）。
func MaskChannelConfig(channelType, rawConfig string) string {
	if rawConfig == "" {
		return rawConfig
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(rawConfig), &m); err != nil {
		return rawConfig
	}
	changed := false
	switch channelType {
	case "smtp":
		if v, ok := m["password"]; ok {
			if s, _ := v.(string); s != "" {
				m["password"] = SecretMask
				changed = true
			}
		}
	case "wecom":
		if v, ok := m["webhook_url"]; ok {
			if s, _ := v.(string); s != "" {
				m["webhook_url"] = SecretMask
				changed = true
			}
		}
	}
	if !changed {
		return rawConfig
	}
	b, err := json.Marshal(m)
	if err != nil {
		return rawConfig
	}
	return string(b)
}

// MergeChannelConfigSecret 在 Update 入口把 incoming 中"未变化的占位符"还原成
// DB 现存真值，避免编辑流把 SecretMask 当做新密码写回去。
//
// 行为：
//   - incoming 为空 → 原样返回（视为"未修改 config"，由调用方决定是否落库）
//   - existing 为空 → 原样返回（新建 / 上游已校验为非脱敏值，按字面值落库）
//   - 任一 JSON 解析失败 → 原样返回 incoming（不替换，由 biz 层校验拦截）
//   - 仅当 incoming.<field> == SecretMask 且 existing.<field> 非空时，
//     用 existing.<field> 替换 incoming.<field>；其它字段保持 incoming 不动。
//
// 设计原因：前端编辑表单显示 SecretMask 占位符给用户看，用户未触发改动直接
// 提交时，POST body 中带的 password / webhook_url 仍是 SecretMask；若直接落库
// 会把真实凭证替换为 6 个 BULLET，下次告警发送即失效。
func MergeChannelConfigSecret(channelType, incoming, existing string) string {
	if incoming == "" || existing == "" {
		return incoming
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(incoming), &in); err != nil {
		return incoming
	}
	var ex map[string]any
	if err := json.Unmarshal([]byte(existing), &ex); err != nil {
		return incoming
	}
	key := ""
	switch channelType {
	case "smtp":
		key = "password"
	case "wecom":
		key = "webhook_url"
	default:
		return incoming
	}
	if v, ok := in[key]; ok {
		if s, _ := v.(string); s == SecretMask {
			if ev, ok := ex[key]; ok {
				if es, _ := ev.(string); es != "" {
					in[key] = es
					b, err := json.Marshal(in)
					if err != nil {
						return incoming
					}
					return string(b)
				}
			}
		}
	}
	return incoming
}
