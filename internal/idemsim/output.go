package idemsim

import (
	"os"
	"path/filepath"
)

// writeFile 确保目录存在后写文件。
func writeFile(path string, b []byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, b, 0o644)
}

// WriteMarkdown 写消融表 Markdown。
func WriteMarkdown(path string, m *Metrics) error {
	return writeFile(path, []byte(RenderMarkdown(m)))
}
