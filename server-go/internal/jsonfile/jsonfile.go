// Package jsonfile 封装 JSON 存档文件的读写。
//
// 读：文件不存在或内容损坏时返回空 map（服务端按“新存档”继续跑，不阻塞启动）。
// 写：先写同目录临时文件再 rename，避免进程中断留下半个 JSON；
// 目录不存在时自动创建。
package jsonfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Read 读取并解析 JSON 对象；失败返回空 map 与错误。
func Read(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// ReadMap 与 Read 相同，但丢弃错误——旧存档缺失属于正常路径，
// 调用方按默认值继续执行。
func ReadMap(path string) map[string]any {
	m, _ := Read(path)
	return m
}

// Write 以紧凑 JSON 原子写入 v（对象或数组均可）。
func Write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteRaw(path, b)
}

// WriteRaw 原子写入已序列化的字节。
func WriteRaw(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		os.Remove(name)
		return err
	}
	// Windows 上杀毒/索引器会短暂占用目标文件，rename 偶发 Access is denied；
	// 重试几次，避免一次扫描就把这次存档写丢（重试仍失败则照常返回错误）。
	var renameErr error
	for attempt := 0; attempt < 3; attempt++ {
		if renameErr = os.Rename(name, path); renameErr == nil {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	os.Remove(name)
	return renameErr
}
