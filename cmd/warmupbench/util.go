package main

import "os"

// removeFile 忽略“文件不存在”，用于演示前清理断点。
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
