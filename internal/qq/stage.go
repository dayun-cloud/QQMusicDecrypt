package qq

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// IsASCIIPath 报告路径是否只含 ASCII 字符。
//
// 实测该客户端旧链在非 ASCII 路径上会 Open 失败(参考项目 issue #1 里的
// "Error: No such file or directory" 即由此而来),所以源路径必须过一遍这里。
func IsASCIIPath(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] > 0x7F {
			return false
		}
	}
	return true
}

// PickWorkDir 返回一个纯 ASCII 的工作目录。
//
// 优先使用应用自身的缓存目录,避免在磁盘根目录留下痕迹;只有当用户配置目录
// 本身含非 ASCII 字符(例如中文用户名)时,才退回到盘根或系统临时目录——因为
// 注入的 payload 与客户端 DLL 都无法处理非 ASCII 路径。
func PickWorkDir(hint string) string {
	candidates := make([]string, 0, 4)
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		candidates = append(candidates, filepath.Join(base, "QQMusicDecrypt", "work"))
	}
	if hint != "" {
		if vol := filepath.VolumeName(hint); vol != "" {
			candidates = append(candidates, vol+string(os.PathSeparator)+"QQMusicDecrypt_work")
		}
	}
	candidates = append(candidates, filepath.Join(os.TempDir(), "QQMusicDecrypt_work"))

	for _, c := range candidates {
		if c == "" || !IsASCIIPath(c) {
			continue
		}
		if err := os.MkdirAll(c, 0o755); err == nil {
			return c
		}
	}
	return os.TempDir()
}

// StageIfNeeded 在源路径含非 ASCII 字符时把文件复制到 ASCII 路径。
//
// 返回可直接交给客户端的路径、是否发生了复制,以及清理函数(总是可安全调用)。
// 路径本身已是 ASCII 时不做任何复制,避免无谓的双倍磁盘写入。
func StageIfNeeded(src, workDir string) (string, bool, func(), error) {
	noop := func() {}
	if IsASCIIPath(src) {
		return src, false, noop, nil
	}

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", false, noop, fmt.Errorf("创建暂存目录失败: %w", err)
	}

	sum := md5.Sum([]byte(src))
	name := "qqsrc_" + hex.EncodeToString(sum[:]) + filepath.Ext(src)
	dst := filepath.Join(workDir, name)

	if err := copyFile(src, dst); err != nil {
		return "", false, noop, fmt.Errorf("暂存源文件失败: %w", err)
	}
	return dst, true, func() { _ = os.Remove(dst) }, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	st, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

// MoveFile 把 src 移到 dst。跨盘时 os.Rename 会失败,退化为复制后删除。
func MoveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
