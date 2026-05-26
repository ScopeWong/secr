// Copyright (c) Secr.
//
// web_embed.go — 把前端 SPA（web/dist）以 //go:embed 方式嵌入 server 二进制。
//
// 目录约定：
//   - embed 源固定为 server/cmd/server/webdist/，由 Makefile 在 build 前
//     `cp -r web/dist webdist/` 同步过来（不入 git，.gitignore 已忽略）。
//   - 若 webdist/ 为空（如 `go build` 未走 Makefile），仅留一个占位 .gitkeep；
//     embedFS.ReadDir(".") 会得到空集，BuildStaticHandler 通过 hasEmbeddedWeb()
//     判断后回退到 cfg.Server.WebDir 磁盘模式。
//
// 运行时优先级（在 BuildStaticHandler 内）：
//  1. cfg.Server.WebDir 非空 → 走磁盘 FileServer（开发模式 `web_dir: ../web/dist`）
//  2. 否则 embed FS 非空 → 走嵌入 FS（生产 `make build` 出的单文件二进制）
//  3. 都没有 → 返回 nil，不挂载 NotFoundHandler，纯 API 模式
package main

import (
	"embed"
	"io/fs"
)

// embeddedWebFS 在编译期把 webdist/ 目录全量嵌入二进制。
// `all:` 前缀确保以 `_`/`.` 开头的隐藏资源也被打包。
//
//go:embed all:webdist
var embeddedWebFS embed.FS

// webDistSub 提供以 webdist/ 为根的 sub fs，方便 http.FS 直接挂载。
// 调用方应通过 hasEmbeddedWeb 判空，避免拿到一个只含 .gitkeep 的 \"假\" FS。
func webDistSub() (fs.FS, error) {
	return fs.Sub(embeddedWebFS, "webdist")
}

// hasEmbeddedWeb 判断 embed 是否真的拿到了 SPA 产物。
//
// 判定方式：检查 webdist/index.html 是否存在。
// 仅 .gitkeep 占位时返回 false，让 BuildStaticHandler 回退磁盘 / 跳过装配。
func hasEmbeddedWeb() bool {
	sub, err := webDistSub()
	if err != nil {
		return false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return false
	}
	return true
}
