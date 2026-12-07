package warmup

import "errors"

// 预热包的哨兵错误。
var (
	// ErrBadTarget 目标页面定义非法（路径/分组/热度）。
	ErrBadTarget = errors.New("预热目标非法")
	// ErrBadOption 预热参数非法。
	ErrBadOption = errors.New("预热参数非法")
	// ErrCheckpoint 断点读写失败。
	ErrCheckpoint = errors.New("断点读写失败")
)
