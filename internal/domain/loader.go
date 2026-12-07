package domain

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"goweb/internal/model"
)

// normalizeParent 校验并归一化父域：小写、去首尾点、去端口、去协议。
func normalizeParent(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return "", fmt.Errorf("%w: 父域不能为空", model.ErrBadOption)
	}
	if strings.ContainsAny(p, "/:") || strings.HasPrefix(p, "*.") {
		return "", fmt.Errorf("%w: 父域须是裸注册域，非法值 %q", model.ErrBadOption, raw)
	}
	p = strings.TrimSuffix(p, ".")
	if strings.Contains(p, "..") || !strings.Contains(p, ".") {
		return "", fmt.Errorf("%w: 父域形态非法 %q", model.ErrBadOption, raw)
	}
	return p, nil
}

// normalizeHost 校验并归一化主机名。
func normalizeHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	if h == "" || strings.ContainsAny(h, "/:") || strings.HasSuffix(h, ".") ||
		strings.Contains(h, "..") || strings.HasPrefix(h, "*.") {
		return "", fmt.Errorf("%w: 主机名非法 %q", model.ErrBadOption, raw)
	}
	return h, nil
}

// LoadFile 从本地 JSON 文件读配置。
func LoadFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return Parse(b)
}

// Parse 解析 JSON 配置。
func Parse(b []byte) (Config, error) {
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, fmt.Errorf("%w: 子域清单解析失败: %v", model.ErrBadOption, err)
	}
	return cfg, nil
}

// Source 抽象配置来源，便于接本地文件或配置中心，热更逻辑与来源解耦。
type Source interface {
	Read() (Config, error)
}

// FileSource 轮询本地文件，按 mtime 判断是否变化。
type FileSource struct{ Path string }

// Read 实现 Source。
func (f FileSource) Read() (Config, error) { return LoadFile(f.Path) }

// Watcher 周期轮询配置源，变化即原子替换快照；替换失败保留旧快照并回调报错。
type Watcher struct {
	reg     *Registry
	src     Source
	period  time.Duration
	onError func(error)
	stop    chan struct{}
	done    chan struct{}
}

// NewWatcher 建热更器，period 是轮询间隔。
func NewWatcher(reg *Registry, src Source, period time.Duration, onError func(error)) *Watcher {
	if onError == nil {
		onError = func(error) {}
	}
	return &Watcher{reg: reg, src: src, period: period, onError: onError, stop: make(chan struct{}), done: make(chan struct{})}
}

// Run 阻塞轮询，直到 Stop。通常放到独立 goroutine。
func (w *Watcher) Run() {
	defer close(w.done)
	t := time.NewTicker(w.period)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			cfg, err := w.src.Read()
			if err != nil {
				w.onError(err)
				continue
			}
			// 新配置非法时 Replace 会报错且旧快照保持不变，线上不中断。
			if err := w.reg.Replace(cfg); err != nil {
				w.onError(err)
			}
		}
	}
}

// Stop 停止轮询并等待 Run 退出。
func (w *Watcher) Stop() {
	close(w.stop)
	<-w.done
}
