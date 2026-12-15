// Package runtime 负责提供并释放随程序分发的 Frida 运行时。
//
// 这里选择嵌入 frida-inject.exe 而不是链接 frida-go,原因是 frida-go 需要 cgo 加
// frida-core-devkit,而官方 devkit 是 MSVC 格式(含 __chkstk、sprintf_s 等 MSVC
// 专有符号),MinGW 无法链接;frida-go 自用的 mingw 版 devkit 只在 CI 产物里,没有
// 公开下载。改用官方独立注入器子进程后,整个项目是纯 Go,无需 cgo。
package runtime

import (
	"embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

//go:embed frida-inject.exe
var embedded embed.FS

const exeName = "frida-inject.exe"

// EnsureFridaInject 把内置的 frida-inject.exe 释放到磁盘并返回其路径。
// 已存在且大小一致时直接复用,避免每次启动都写 68MB。
func EnsureFridaInject() (string, error) {
	data, err := embedded.ReadFile(exeName)
	if err != nil {
		return "", fmt.Errorf("读取内置注入器失败: %w", err)
	}

	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建运行时目录失败: %w", err)
	}

	target := filepath.Join(dir, exeName)
	if st, err := os.Stat(target); err == nil && st.Size() == int64(len(data)) {
		return target, nil
	}

	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return "", fmt.Errorf("释放注入器失败: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		// 目标可能正被占用,直接退回临时文件路径
		if _, statErr := os.Stat(tmp); statErr == nil {
			return tmp, nil
		}
		return "", fmt.Errorf("释放注入器失败: %w", err)
	}
	return target, nil
}

// CacheDir 返回运行时缓存目录,供调用方放置临时文件。
func CacheDir() (string, error) { return cacheDir() }

func cacheDir() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "QQMusicDecrypt"), nil
}

// CopyTo 把注入器复制到指定路径,用于分发或调试。
func CopyTo(dst string) error {
	src, err := EnsureFridaInject()
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
