package task

import (
	"os"
	"testing"
)

// readSource 读同目录源文件（用于断言「某个保护分支还在」这类结构性质）。
func readSource(t *testing.T, name string) (string, error) {
	t.Helper()
	b, err := os.ReadFile(name)
	return string(b), err
}
