package boot

import _ "embed"

// RuntimeJS 是浏览器端水合运行时 boot.js 的原文，随 Go 二进制分发，
// 由 api Server 的 /boot.js 同源提供，也可被测试直接读取。
//
//go:embed static/boot.js
var RuntimeJS string
