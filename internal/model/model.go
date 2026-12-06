// Package model 放全栈链路共用的页面、表单、会话与聚合类型。
package model

import (
	"errors"
	"time"
)

var (
	ErrBadOption = errors.New("参数非法")
	ErrNoSession = errors.New("会话不存在或已过期")
	ErrBudget    = errors.New("聚合超出预算")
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
	// Data 是会话内的小型服务端状态（如下单流程锚定的幂等令牌）。
	Data map[string]string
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
