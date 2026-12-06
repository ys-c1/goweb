package api

import _ "embed"

// CSSPath 是演示样式表的同源分发路径。
const CSSPath = "/app.css"

// appCSS 是首屏 class→颜色投影所需的最小样式，随二进制分发。
//
//go:embed static/app.css
var appCSS string
