package agent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// 编辑已有的 Harness 文件时保留权限和符号链接，只有内容变化才备份和替换。
func editHarnessFile(path string, edit func([]byte) ([]byte, error)) (bool, error) {
	backup := path + ".vibe-bak"
	mode := os.FileMode(0600)
	var before []byte
	info, err := os.Lstat(path)
	exists := err == nil
	if exists {
		if info.Mode()&os.ModeSymlink != 0 {
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return false, err
			}
			info, err = os.Stat(path)
			if err != nil {
				return false, err
			}
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("配置路径 %s 不是常规文件", path)
		}
		mode = info.Mode().Perm()
		before, err = os.ReadFile(path)
		if err != nil {
			return false, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	after, err := edit(before)
	if err != nil || bytes.Equal(before, after) {
		return false, err
	}
	if exists {
		if err := backupOnce(backup, before); err != nil {
			return false, fmt.Errorf("备份原始配置失败：%w", err)
		}
	}
	if err := replaceFile(path, after, mode); err != nil {
		return false, err
	}
	return true, nil
}

func backupOnce(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if err := writeAndClose(file, data); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeAndClose(file *os.File, data []byte) error {
	_, err := file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func replaceFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vibe-agent-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := writeAndClose(tmp, data); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
