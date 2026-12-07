package warmup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Status 是单个页面在断点中的状态。
type Status string

const (
	// StatusPending 待预热（含上次进程崩溃时仍在途、未落终态的页）。
	StatusPending Status = "pending"
	// StatusDone 已预热成功，续跑时跳过。
	StatusDone Status = "done"
	// StatusFailed 尝试到上限仍失败，续跑时重新尝试。
	StatusFailed Status = "failed"
)

// PageState 是单页的断点记录。
type PageState struct {
	Status    Status    `json:"status"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Progress 是一次预热运行的断点快照，按页面路径索引。
type Progress struct {
	RunID     string               `json:"run_id"`
	Revision  int                  `json:"revision"`
	CreatedAt time.Time            `json:"created_at"`
	UpdatedAt time.Time            `json:"updated_at"`
	Pages     map[string]PageState `json:"pages"`
}

// NewProgress 建一份全 pending 的断点。
func NewProgress(runID string, paths []string, now time.Time) *Progress {
	p := &Progress{RunID: runID, CreatedAt: now, UpdatedAt: now, Pages: map[string]PageState{}}
	for _, pth := range paths {
		p.Pages[pth] = PageState{Status: StatusPending, UpdatedAt: now}
	}
	return p
}

// Done 返回已完成页数。
func (p *Progress) Done() int {
	n := 0
	for _, st := range p.Pages {
		if st.Status == StatusDone {
			n++
		}
	}
	return n
}

// CheckpointStore 是断点持久化接口；生产用 FileCheckpoint，测试用 MemoryCheckpoint。
type CheckpointStore interface {
	// Load 读取 runID 的断点；不存在时返回 (nil, nil)。
	Load(ctx context.Context, runID string) (*Progress, error)
	// Save 原子写入断点。
	Save(ctx context.Context, p *Progress) error
}

// MemoryCheckpoint 是进程内断点，主要用于测试与演示。
type MemoryCheckpoint struct {
	mu sync.Mutex
	p  *Progress
}

// NewMemoryCheckpoint 建内存断点。
func NewMemoryCheckpoint() *MemoryCheckpoint { return &MemoryCheckpoint{} }

// Load 实现 CheckpointStore。
func (m *MemoryCheckpoint) Load(_ context.Context, runID string) (*Progress, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.p == nil || m.p.RunID != runID {
		return nil, nil
	}
	cp := *m.p
	cp.Pages = make(map[string]PageState, len(m.p.Pages))
	for k, v := range m.p.Pages {
		cp.Pages[k] = v
	}
	return &cp, nil
}

// Save 实现 CheckpointStore。
func (m *MemoryCheckpoint) Save(_ context.Context, p *Progress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *p
	cp.Pages = make(map[string]PageState, len(p.Pages))
	for k, v := range p.Pages {
		cp.Pages[k] = v
	}
	m.p = &cp
	return nil
}

// FileCheckpoint 把断点写成单个 JSON 文件，采用“临时文件 + rename”原子替换，
// 进程在任意时刻崩溃都不会留下半截 JSON。
type FileCheckpoint struct {
	path string
	mu   sync.Mutex
}

// NewFileCheckpoint 绑定断点文件路径（目录会在 Save 时创建）。
func NewFileCheckpoint(path string) *FileCheckpoint {
	return &FileCheckpoint{path: path}
}

// Path 返回断点文件路径。
func (f *FileCheckpoint) Path() string { return f.path }

// Load 实现 CheckpointStore。
func (f *FileCheckpoint) Load(ctx context.Context, runID string) (*Progress, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(f.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: 读取 %s: %v", ErrCheckpoint, f.path, err)
	}
	var p Progress
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: 解析 %s: %v", ErrCheckpoint, f.path, err)
	}
	if p.RunID != runID {
		// 清单变了（RunID 由内容哈希决定，正常不会发生），旧断点不属于本次运行。
		return nil, nil
	}
	if p.Pages == nil {
		p.Pages = map[string]PageState{}
	}
	return &p, nil
}

// Save 实现 CheckpointStore：同进程串行化，先写同目录临时文件再原子 rename。
func (f *FileCheckpoint) Save(ctx context.Context, p *Progress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("%w: 创建目录 %s: %v", ErrCheckpoint, dir, err)
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: 编码: %v", ErrCheckpoint, err)
	}
	tmp, err := os.CreateTemp(dir, ".warmup-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: 建临时文件: %v", ErrCheckpoint, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // rename 成功后 Remove 一个不存在的文件，无副作用

	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: 写临时文件: %v", ErrCheckpoint, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: fsync: %v", ErrCheckpoint, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: 关闭临时文件: %v", ErrCheckpoint, err)
	}
	if err := os.Rename(tmpName, f.path); err != nil {
		return fmt.Errorf("%w: 原子替换: %v", ErrCheckpoint, err)
	}
	return nil
}
