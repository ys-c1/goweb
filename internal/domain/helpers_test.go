package domain

import (
	"encoding/json"
	"os"
)

// writeJSON 供测试写配置文件。
func writeJSON(path string, cfg Config) error {
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
