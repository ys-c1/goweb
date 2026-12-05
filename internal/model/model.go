// Package model 放全栈链路共用的页面、表单、会话与聚合类型。
package model

import (
	"errors"
	"time"
)

var (
	ErrBadOption = errors.New("参数非法")

	// 会话校验必须区分三态，三态各有归宿：
	//   ErrNoSession      → 未登录，去登录页；
	//   ErrSessionExpired → 已过期，去登录页并说明原因；
	//   ErrSessionCheck   → 校验失败，原地重试，不能当未登录处理。
	ErrNoSession      = errors.New("未登录")
	ErrSessionExpired = errors.New("会话已过期")
	ErrSessionCheck   = errors.New("会话校验失败")

	ErrBudget = errors.New("聚合超出预算")
)

// Page 是一次渲染的页面数据。
type Page struct {
	Name  string
	Title string
	Data  map[string]any
	Forms []Field
	Errs  map[string]string
}

// Field 描述一个表单字段及其校验规则。
// Rule 支持 required / email / len:min:max / int / oneof:a|b
type Field struct {
	Name  string
	Label string
	Rule  string
}

// Session 是服务端会话。
type Session struct {
	ID      string
	User    string
	Expires time.Time
}

// Call 是一次待聚合的下游调用。
type Call struct {
	Name string
	Fn   func() (string, error)
}

// Result 是聚合结果，Err 非空表示该路失败。
type Result struct {
	Name string
	Out  string
	Err  error
}
