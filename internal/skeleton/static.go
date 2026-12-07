package skeleton

import _ "embed"

// RuntimeJS 是浏览器端首屏运行时 firstscreen.js 的原文，随 Go 二进制分发，
// 由 api 的 /static/firstscreen.js 同源提供，也被 Go 测试用 node 真实执行。
//
//go:embed static/firstscreen.js
var RuntimeJS string
