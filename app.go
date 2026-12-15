package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"qqmusicdecrypt/internal/qq"
	appruntime "qqmusicdecrypt/internal/runtime"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// 前端文件状态
const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusOK      = "ok"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// EnvStatus 描述当前是否具备解密条件。
type EnvStatus struct {
	QQMusicRunning bool   `json:"qqMusicRunning"`
	PID            uint32 `json:"pid"`
	ExePath        string `json:"exePath"`
	ExeDir         string `json:"exeDir"`
	InjectorPath   string `json:"injectorPath"`
	Elevated       bool   `json:"elevated"`
	Error          string `json:"error"`
}

// FileItem 是界面上的一行待处理文件。
type FileItem struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	TargetExt string `json:"targetExt"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	Output    string `json:"output"`
	Elapsed   string `json:"elapsed"`
}

// ProbeInfo 是运行时诊断结果,用于界面的"环境检测"。
type ProbeInfo struct {
	OK          bool              `json:"ok"`
	Arch        string            `json:"arch"`
	PointerSize int               `json:"pointerSize"`
	ModuleBase  string            `json:"moduleBase"`
	Functions   map[string]string `json:"functions"`
	Missing     []string          `json:"missing"`
	Message     string            `json:"message"`
}

// StartRequest 是开始解密的参数。
type StartRequest struct {
	OutputDir string `json:"outputDir"`
	Overwrite bool   `json:"overwrite"`
}

// Summary 是批次结束后的统计。
type Summary struct {
	Total     int    `json:"total"`
	OK        int    `json:"ok"`
	Failed    int    `json:"failed"`
	Skipped   int    `json:"skipped"`
	OutputDir string `json:"outputDir"`
	Message   string `json:"message"`
}

// App 是暴露给前端的应用对象。
type App struct {
	ctx context.Context

	mu      sync.Mutex
	files   []FileItem
	running bool
	cancel  context.CancelFunc
	output  string
	pending []string

	// 用于关闭窗口前等待批次收尾,避免注入器进程变成孤儿
	batchWG sync.WaitGroup
}

// NewApp 创建应用实例。命令行传入的路径会在启动后自动加入列表,
// 便于从资源管理器"打开方式"或脚本直接拉起。
func NewApp() *App {
	a := &App{}
	if len(os.Args) > 1 {
		a.pending = append(a.pending, os.Args[1:]...)
	}
	return a
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if len(a.pending) > 0 {
		a.AddPaths(a.pending)
		a.pending = nil
	}
}

// AddPaths 批量加入文件或目录,供拖放与命令行参数使用。
func (a *App) AddPaths(paths []string) []FileItem {
	var found []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if isSupported(p) {
				found = append(found, p)
			}
			continue
		}
		_ = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if isSupported(path) {
				found = append(found, path)
			}
			return nil
		})
	}
	if len(found) == 0 {
		return a.Files()
	}
	return a.addPaths(found)
}

// Environment 报告 QQ 音乐与注入器的可用状态。
func (a *App) Environment() EnvStatus {
	st := EnvStatus{Elevated: qq.IsProcessElevated()}

	if path, err := appruntime.EnsureFridaInject(); err != nil {
		st.Error = err.Error()
	} else {
		st.InjectorPath = path
	}

	proc, err := qq.FindQQMusic()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.QQMusicRunning = true
	st.PID = proc.PID
	st.ExePath = proc.ExePath
	st.ExeDir = proc.Dir
	return st
}

// Probe 注入一次空任务,确认目标进程内的解密函数可用。
func (a *App) Probe() (ProbeInfo, error) {
	info := ProbeInfo{Functions: map[string]string{}}

	proc, err := qq.FindQQMusic()
	if err != nil {
		info.Message = err.Error()
		return info, nil
	}
	injector, err := appruntime.EnsureFridaInject()
	if err != nil {
		info.Message = err.Error()
		return info, nil
	}

	workDir, err := newRunDir("")
	if err != nil {
		info.Message = err.Error()
		return info, nil
	}
	defer os.RemoveAll(workDir)

	runner := &qq.Runner{
		FridaInject: injector,
		PID:         proc.PID,
		WorkDir:     workDir,
	}

	res, err := runner.Probe(a.ctx)
	if err != nil {
		info.Message = err.Error()
		return info, nil
	}

	info.Arch = res.Arch
	info.PointerSize = res.PointerSize
	info.ModuleBase = res.ModuleBase
	for k, v := range res.Functions {
		if v != nil {
			info.Functions[k] = *v
		}
	}
	for _, k := range []string{"ctor", "dtor", "open", "getSize", "read"} {
		if _, ok := info.Functions[k]; !ok {
			info.Missing = append(info.Missing, k)
		}
	}
	if res.Fatal != nil {
		info.Message = *res.Fatal
		return info, nil
	}
	if len(info.Missing) > 0 {
		info.Message = "缺少必需函数: " + strings.Join(info.Missing, ", ")
		return info, nil
	}
	info.OK = true
	info.Message = "解密链路可用"
	return info, nil
}

// PickFiles 弹出文件选择框。
func (a *App) PickFiles() ([]FileItem, error) {
	paths, err := wruntime.OpenMultipleFilesDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "选择 QQ 音乐加密文件",
		Filters: []wruntime.FileFilter{
			{DisplayName: "QQ音乐加密文件 (*.mflac;*.mgg;*.mmp4)", Pattern: "*.mflac;*.mgg;*.mmp4"},
			{DisplayName: "全部文件", Pattern: "*.*"},
		},
	})
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	return a.addPaths(paths), nil
}

// PickFolder 选择文件夹并扫描其中的加密文件。
func (a *App) PickFolder(recursive bool) ([]FileItem, error) {
	dir, err := wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{Title: "选择包含加密文件的文件夹"})
	if err != nil || dir == "" {
		return nil, err
	}
	return a.ScanFolder(dir, recursive)
}

// ScanFolder 扫描目录下的受支持文件。
func (a *App) ScanFolder(dir string, recursive bool) ([]FileItem, error) {
	if dir == "" {
		return nil, fmt.Errorf("目录为空")
	}
	var found []string

	walk := func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if !recursive && path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if isSupported(path) {
			found = append(found, path)
		}
		return nil
	}
	if err := filepath.WalkDir(dir, walk); err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("该目录下没有找到 .mflac / .mgg / .mmp4 文件")
	}
	return a.addPaths(found), nil
}

// PickOutputDir 选择输出目录。
func (a *App) PickOutputDir() (string, error) {
	dir, err := wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{Title: "选择输出目录"})
	if err != nil || dir == "" {
		return "", err
	}
	a.SetOutputDir(dir)
	return dir, nil
}

// SetOutputDir 直接设置输出目录。
func (a *App) SetOutputDir(dir string) {
	a.mu.Lock()
	a.output = dir
	a.mu.Unlock()
}

// DefaultOutputDir 返回默认输出目录。
func (a *App) DefaultOutputDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Music", "QQMusicDecrypted")
	}
	return filepath.Join(os.TempDir(), "QQMusicDecrypted")
}

// RemoveFile 从列表移除一项。
func (a *App) RemoveFile(id string) []FileItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.files[:0]
	for _, f := range a.files {
		if f.ID != id {
			out = append(out, f)
		}
	}
	a.files = out
	return a.cloneLocked()
}

// ClearFiles 清空列表。
func (a *App) ClearFiles() []FileItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.files = nil
	return []FileItem{}
}

// Files 返回当前列表。
func (a *App) Files() []FileItem {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cloneLocked()
}

// RevealPath 在资源管理器中定位文件。
func (a *App) RevealPath(path string) {
	if path == "" {
		return
	}
	_ = exec.Command("explorer", "/select,"+path).Start()
}

// OpenPath 用资源管理器打开路径。
func (a *App) OpenPath(path string) {
	if path == "" {
		return
	}
	_ = exec.Command("explorer", path).Start()
}

// Cancel 取消正在执行的批次。
func (a *App) Cancel() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// IsRunning 报告是否有批次在执行。
func (a *App) IsRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

// Start 启动解密批次,立即返回,进度通过事件推送。
func (a *App) Start(req StartRequest) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("已有任务在执行")
	}
	pending := 0
	for _, f := range a.files {
		if f.Status != StatusOK {
			pending++
		}
	}
	if pending == 0 {
		a.mu.Unlock()
		return fmt.Errorf("没有待处理的文件")
	}
	if req.OutputDir == "" {
		a.mu.Unlock()
		return fmt.Errorf("请先选择输出目录")
	}
	a.running = true
	a.output = req.OutputDir
	a.mu.Unlock()

	a.batchWG.Add(1)
	go a.runBatch(req)
	return nil
}

// QuitApp 供自绘标题栏的关闭按钮调用:先收起批次再退出。
func (a *App) QuitApp() {
	a.shutdownBatch()
	wruntime.Quit(a.ctx)
}

// beforeClose 处理 Alt+F4 / 任务栏关闭等原生关闭路径。
func (a *App) beforeClose(ctx context.Context) bool {
	a.shutdownBatch()
	return false
}

// shutdownBatch 取消正在运行的批次并短暂等待其清理完毕。
//
// 注入器是子进程,若不等待就直接退出,它的清理逻辑(defer 里杀掉 frida-inject)
// 不会执行,QQ 音乐进程里会留下一个已加载的脚本。
func (a *App) shutdownBatch() {
	a.Cancel()

	done := make(chan struct{})
	go func() {
		a.batchWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

func (a *App) runBatch(req StartRequest) {
	defer a.batchWG.Done()
	defer func() {
		a.mu.Lock()
		a.running = false
		a.cancel = nil
		a.mu.Unlock()
	}()

	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()
	defer cancel()

	summary := Summary{OutputDir: req.OutputDir}
	fail := func(msg string) {
		summary.Message = msg
		wruntime.EventsEmit(a.ctx, "batch:done", summary)
	}

	if err := os.MkdirAll(req.OutputDir, 0o755); err != nil {
		fail("无法创建输出目录: " + err.Error())
		return
	}

	proc, err := qq.FindQQMusic()
	if err != nil {
		fail(err.Error())
		return
	}
	injector, err := appruntime.EnsureFridaInject()
	if err != nil {
		fail(err.Error())
		return
	}

	workDir, err := newRunDir(req.OutputDir)
	if err != nil {
		fail("无法创建临时工作目录: " + err.Error())
		return
	}
	// 暂存文件、注入脚本、结果文件全部落在这一次运行的独立目录里,结束后整体删除
	defer os.RemoveAll(workDir)

	jobs, cleanups := a.prepareJobs(req, workDir, &summary)
	defer func() {
		for _, c := range cleanups {
			c()
		}
	}()

	if len(jobs) == 0 {
		summary.Message = "没有需要解密的文件"
		wruntime.EventsEmit(a.ctx, "batch:done", summary)
		return
	}

	runner := &qq.Runner{
		FridaInject: injector,
		PID:         proc.PID,
		WorkDir:     workDir,
		OnProgress: func(rec qq.JobRecord) {
			a.updateFile(rec.ID, func(f *FileItem) {
				f.Elapsed = fmt.Sprintf("%.2fs", rec.Elapsed)
				f.Output = rec.Dst
				if rec.Status == "ok" {
					f.Status = StatusRunning
					f.Message = "正在校验输出"
				} else {
					f.Status = StatusFailed
					f.Message = rec.Message
				}
			})
		},
	}

	res, err := runner.Run(ctx, jobs)
	if err != nil {
		for _, j := range jobs {
			a.updateFile(j.ID, func(f *FileItem) {
				if f.Status != StatusOK {
					f.Status = StatusFailed
					f.Message = err.Error()
				}
			})
		}
		fail(err.Error())
		return
	}
	if res.Fatal != nil {
		for _, j := range jobs {
			a.updateFile(j.ID, func(f *FileItem) {
				if f.Status != StatusOK {
					f.Status = StatusFailed
					f.Message = *res.Fatal
				}
			})
		}
		fail(*res.Fatal)
		return
	}

	a.finishJobs(res, &summary)
	summary.Message = fmt.Sprintf("完成:成功 %d,失败 %d,跳过 %d", summary.OK, summary.Failed, summary.Skipped)
	wruntime.EventsEmit(a.ctx, "batch:done", summary)
}

// prepareJobs 组装任务清单,按需把非 ASCII 路径暂存到工作目录。
func (a *App) prepareJobs(req StartRequest, workDir string, summary *Summary) ([]qq.Job, []func()) {
	a.mu.Lock()
	snapshot := a.cloneLocked()
	a.mu.Unlock()

	jobs := make([]qq.Job, 0, len(snapshot))
	cleanups := make([]func(), 0)

	for _, f := range snapshot {
		if f.Status == StatusOK {
			continue
		}
		summary.Total++

		base := strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
		dst := filepath.Join(req.OutputDir, base+"."+f.TargetExt)

		if filepath.Clean(dst) == filepath.Clean(f.Path) {
			a.updateFile(f.ID, func(it *FileItem) {
				it.Status = StatusFailed
				it.Message = "输出路径与源文件相同"
			})
			summary.Failed++
			continue
		}
		if !req.Overwrite {
			if _, err := os.Stat(dst); err == nil {
				a.updateFile(f.ID, func(it *FileItem) {
					it.Status = StatusSkipped
					it.Message = "输出文件已存在"
					it.Output = dst
				})
				summary.Skipped++
				continue
			}
		}

		staged, didStage, cleanup, err := qq.StageIfNeeded(f.Path, workDir)
		if err != nil {
			a.updateFile(f.ID, func(it *FileItem) {
				it.Status = StatusFailed
				it.Message = err.Error()
			})
			summary.Failed++
			continue
		}
		if didStage {
			cleanups = append(cleanups, cleanup)
		}

		a.updateFile(f.ID, func(it *FileItem) {
			it.Status = StatusRunning
			it.Message = "等待客户端读取"
			it.Output = dst
		})
		jobs = append(jobs, qq.Job{
			ID:  f.ID,
			Src: staged,
			Dst: dst,
			Tmp: qq.TempOutputPath(workDir, dst),
		})
	}
	return jobs, cleanups
}

// finishJobs 校验 payload 产出的临时文件,通过后改名为最终路径。
func (a *App) finishJobs(res *qq.PayloadResult, summary *Summary) {
	for _, rec := range res.Jobs {
		fail := func(msg string) {
			summary.Failed++
			_ = os.Remove(rec.Tmp)
			a.updateFile(rec.ID, func(f *FileItem) {
				f.Status = StatusFailed
				f.Message = msg
				f.Output = ""
			})
		}

		if rec.Status != "ok" {
			fail(rec.Message)
			continue
		}

		container := qq.DetectContainer(rec.Tmp)
		if err := qq.Validate(rec.Tmp, container); err != nil {
			fail(err.Error())
			continue
		}
		if err := qq.MoveFile(rec.Tmp, rec.Dst); err != nil {
			fail("写入输出文件失败: " + err.Error())
			continue
		}

		summary.OK++
		a.updateFile(rec.ID, func(f *FileItem) {
			f.Status = StatusOK
			f.Message = fmt.Sprintf("解密成功(%s,%.1f MB)", strings.ToUpper(container), float64(rec.Read)/(1024*1024))
			f.Output = rec.Dst
		})
	}
}

// ---------- 内部辅助 ----------

func (a *App) addPaths(paths []string) []FileItem {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, p := range paths {
		if _, exists := a.indexOfLocked(p); exists {
			continue
		}
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		a.files = append(a.files, FileItem{
			ID:        p,
			Path:      p,
			Name:      filepath.Base(p),
			Size:      info.Size(),
			TargetExt: qq.DefaultTargetExt(filepath.Ext(p)),
			Status:    StatusPending,
		})
	}
	return a.cloneLocked()
}

func (a *App) indexOfLocked(path string) (int, bool) {
	for i, f := range a.files {
		if f.Path == path {
			return i, true
		}
	}
	return -1, false
}

func (a *App) updateFile(id string, mutate func(*FileItem)) {
	a.mu.Lock()
	idx, ok := a.indexOfLocked(id)
	if !ok {
		a.mu.Unlock()
		return
	}
	mutate(&a.files[idx])
	item := a.files[idx]
	a.mu.Unlock()
	wruntime.EventsEmit(a.ctx, "file:update", item)
}

func (a *App) cloneLocked() []FileItem {
	out := make([]FileItem, len(a.files))
	copy(out, a.files)
	return out
}

func isSupported(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mflac", ".mgg", ".mmp4":
		return true
	}
	return false
}

// newRunDir 为一次运行创建独立的 ASCII 工作目录。
//
// 每次运行单独一个子目录、结束后整体删除,这样注入脚本、结果文件和暂存的
// 源文件副本都不会残留在磁盘上。目录必须是纯 ASCII:payload 与客户端 DLL
// 都无法处理非 ASCII 路径。
func newRunDir(hint string) (string, error) {
	dir := filepath.Join(qq.PickWorkDir(hint), fmt.Sprintf("run_%d", time.Now().UnixNano()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}
