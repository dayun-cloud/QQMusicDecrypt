package qq

import (
	"bytes"
	"context"
	"crypto/md5"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

//go:embed payload.js
var payloadSource string

const manifestToken = "__QQDECRYPT_MANIFEST__"

// Job 是一次待解密的单文件任务。
//
// Dst 是用户期望的最终路径(可能含中文),Tmp 是 payload 实际写入的纯 ASCII
// 临时路径;payload 受限于 Frida 的 File API 只能写 ASCII,所以由宿主侧负责改名。
type Job struct {
	ID  string `json:"id"`
	Src string `json:"src"`
	Dst string `json:"dst"`
	Tmp string `json:"tmp"`
}

// TempOutputPath 为给定的最终输出路径生成一个纯 ASCII 的临时落盘路径。
func TempOutputPath(workDir, dst string) string {
	sum := md5.Sum([]byte(dst))
	return filepath.Join(workDir, "out_"+hex.EncodeToString(sum[:])+".bin")
}

type manifest struct {
	ResultPath string `json:"resultPath"`
	Jobs       []Job  `json:"jobs"`
}

// JobRecord 是 payload 对单个文件的处理结果。
type JobRecord struct {
	ID        string  `json:"id"`
	Src       string  `json:"src"`
	Dst       string  `json:"dst"`
	Tmp       string  `json:"tmp"`
	Status    string  `json:"status"`
	Message   string  `json:"message"`
	Size      int64   `json:"size"`
	Read      int64   `json:"read"`
	Container string  `json:"container"`
	Elapsed   float64 `json:"elapsed"`
}

// PayloadResult 是 payload 写回的完整结果,含运行时诊断信息。
type PayloadResult struct {
	Fatal       *string             `json:"fatal"`
	Arch        string              `json:"arch"`
	PointerSize int                 `json:"pointerSize"`
	ModuleBase  string              `json:"moduleBase"`
	Functions   map[string]*string  `json:"functions"`
	Jobs        []JobRecord         `json:"jobs"`
	Finished    bool                `json:"finished"`
}

// Runner 负责把 payload 注入目标进程并收集结果。
//
// 采用 frida-inject 子进程而非进程内绑定:注入器是官方独立可执行文件,不需要
// cgo,也不需要把 Frida 的崩溃风险带进本进程。脚本自己把结果写成文件,宿主轮询,
// 因为 frida-inject 不会把 send() 消息输出到 stdout。
type Runner struct {
	FridaInject string
	PID         uint32
	WorkDir     string

	// OnProgress 在每个文件完成后被调用(可能在轮询 goroutine 中)。
	OnProgress func(JobRecord)
	// OnDiagnostics 在 payload 首次报告运行时信息时被调用一次。
	OnDiagnostics func(PayloadResult)

	mu       sync.Mutex
	lastSeen int
	diagSent bool
}

// Probe 只做环境探测:枚举导出函数,不处理任何文件。
func (r *Runner) Probe(ctx context.Context) (*PayloadResult, error) {
	return r.run(ctx, nil, 30*time.Second)
}

// Run 解密给定的文件列表。
func (r *Runner) Run(ctx context.Context, jobs []Job) (*PayloadResult, error) {
	timeout := 60*time.Second + time.Duration(len(jobs))*120*time.Second
	return r.run(ctx, jobs, timeout)
}

func (r *Runner) run(ctx context.Context, jobs []Job, timeout time.Duration) (*PayloadResult, error) {
	if r.FridaInject == "" {
		return nil, fmt.Errorf("未配置 frida-inject 路径")
	}
	if err := os.MkdirAll(r.WorkDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建工作目录失败: %w", err)
	}

	resultPath := filepath.Join(r.WorkDir, "result.json")
	scriptPath := filepath.Join(r.WorkDir, "payload.js")
	_ = os.Remove(resultPath)

	if jobs == nil {
		jobs = []Job{}
	}
	m := manifest{ResultPath: resultPath, Jobs: jobs}
	rawManifest, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("序列化任务清单失败: %w", err)
	}

	script := bytes.Replace([]byte(payloadSource), []byte(manifestToken), rawManifest, 1)
	if err := os.WriteFile(scriptPath, script, 0o644); err != nil {
		return nil, fmt.Errorf("写入注入脚本失败: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.Command(r.FridaInject, "-p", strconv.FormatUint(uint64(r.PID), 10), "-s", scriptPath)
	// frida-inject 是控制台程序。GUI 版本若不抑制,每次解密都会闪出一个 cmd 窗口。
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动注入器失败: %w", err)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	// 无论走哪条路径都要终止注入器:它加载脚本后会一直挂在目标进程上。
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
		}
	}()

	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	var last *PayloadResult
	for {
		select {
		case <-ctx.Done():
			if last != nil {
				return last, nil
			}
			return nil, fmt.Errorf("解密超时或已取消")
		case err := <-exited:
			// 注入器提前退出,再读一次结果文件看是否有内容
			if res := r.readResult(resultPath); res != nil {
				r.emit(res)
				return res, nil
			}
			msg := stderr.String()
			if msg == "" {
				msg = "注入器无输出"
			}
			if err != nil {
				return nil, fmt.Errorf("注入器异常退出: %v: %s", err, trim(msg))
			}
			return nil, fmt.Errorf("注入器异常退出: %s", trim(msg))
		case <-ticker.C:
			res := r.readResult(resultPath)
			if res == nil {
				continue
			}
			last = res
			r.emit(res)
			if res.Finished {
				return res, nil
			}
		}
	}
}

// readResult 读取并解析结果文件;文件正在写入导致解析失败时返回 nil,下轮重试。
func (r *Runner) readResult(path string) *PayloadResult {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var res PayloadResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}
	return &res
}

// emit 只把新增的文件结果推给回调,避免重复上报。
func (r *Runner) emit(res *PayloadResult) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.diagSent && (res.ModuleBase != "" || res.Fatal != nil) {
		r.diagSent = true
		if r.OnDiagnostics != nil {
			r.OnDiagnostics(*res)
		}
	}
	if r.OnProgress == nil {
		return
	}
	for i := r.lastSeen; i < len(res.Jobs); i++ {
		r.OnProgress(res.Jobs[i])
	}
	if len(res.Jobs) > r.lastSeen {
		r.lastSeen = len(res.Jobs)
	}
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 600 {
		s = s[:600]
	}
	return s
}
