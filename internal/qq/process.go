package qq

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessInfo 描述一个目标进程。
type ProcessInfo struct {
	PID     uint32
	Name    string
	ExePath string
	Dir     string
}

// FindQQMusic 在进程快照中查找 QQMusic.exe。
func FindQQMusic() (*ProcessInfo, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("枚举进程失败: %w", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("枚举进程失败: %w", err)
	}

	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "QQMusic.exe") {
			info := &ProcessInfo{PID: entry.ProcessID, Name: name}
			info.ExePath = queryExePath(entry.ProcessID)
			if info.ExePath != "" {
				info.Dir = parentDir(info.ExePath)
			}
			return info, nil
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return nil, fmt.Errorf("未找到 QQMusic.exe,请先启动并登录 QQ 音乐")
}

func queryExePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func parentDir(p string) string {
	i := strings.LastIndexAny(p, `\/`)
	if i <= 0 {
		return ""
	}
	return p[:i]
}

// IsProcessElevated 报告当前进程是否以管理员身份运行。
func IsProcessElevated() bool {
	var sid *windows.SID
	if err := windows.AllocateAndInitializeSid(
		&windows.SECURITY_NT_AUTHORITY, 2,
		windows.SECURITY_BUILTIN_DOMAIN_RID, windows.DOMAIN_ALIAS_RID_ADMINS,
		0, 0, 0, 0, 0, 0, &sid); err != nil {
		return false
	}
	defer windows.FreeSid(sid)
	token := windows.Token(0)
	member, err := token.IsMember(sid)
	return err == nil && member
}
