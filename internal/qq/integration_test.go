package qq

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	appruntime "qqmusicdecrypt/internal/runtime"
)

// TestRunnerDecryptRealFile 是端到端集成测试:需要 QQ 音乐正在运行,
// 并通过 QKDECRYPT_SAMPLE 指向一个该账号已下载的 .mgg / .mflac 文件。
//
// 客户端更新后可用它快速确认解密链路是否还通:
//
//	QKDECRYPT_SAMPLE="D:\QQ音乐\VipSongsDownload\某首歌.mgg" go test ./internal/qq -run RealFile -v
func TestRunnerDecryptRealFile(t *testing.T) {
	sample := os.Getenv("QKDECRYPT_SAMPLE")
	if sample == "" {
		t.Skip("未设置 QKDECRYPT_SAMPLE,跳过")
	}
	if _, err := os.Stat(sample); err != nil {
		t.Fatalf("样本文件不可访问: %v", err)
	}

	proc, err := FindQQMusic()
	if err != nil {
		t.Skipf("QQ 音乐未运行: %v", err)
	}
	injector, err := appruntime.EnsureFridaInject()
	if err != nil {
		t.Fatalf("注入器不可用: %v", err)
	}

	workDir := t.TempDir()
	if !IsASCIIPath(workDir) {
		t.Skip("临时目录含非 ASCII 字符,无法用于注入")
	}

	staged, _, cleanup, err := StageIfNeeded(sample, workDir)
	if err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	defer cleanup()

	dst := filepath.Join(workDir, "out.ogg")
	job := Job{
		ID:  sample,
		Src: staged,
		Dst: dst,
		Tmp: TempOutputPath(workDir, dst),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var records []JobRecord
	runner := &Runner{
		FridaInject: injector,
		PID:         proc.PID,
		WorkDir:     workDir,
		OnProgress:  func(r JobRecord) { records = append(records, r) },
	}

	res, err := runner.Run(ctx, []Job{job})
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if res.Fatal != nil {
		t.Fatalf("payload 报错: %s", *res.Fatal)
	}
	if len(res.Jobs) != 1 {
		t.Fatalf("期望 1 条结果,实际 %d", len(res.Jobs))
	}

	rec := res.Jobs[0]
	if rec.Status != "ok" {
		t.Fatalf("解密失败: %s", rec.Message)
	}
	if rec.Read <= 0 {
		t.Fatalf("读取字节数为 %d", rec.Read)
	}

	container := DetectContainer(rec.Tmp)
	if container == ContainerBin {
		t.Fatalf("输出不是可识别的音频容器")
	}
	if err := Validate(rec.Tmp, container); err != nil {
		t.Fatalf("输出校验失败: %v", err)
	}

	t.Logf("成功: %s, %d 字节, 容器 %s, 耗时 %.2fs",
		filepath.Base(sample), rec.Read, container, rec.Elapsed)
}

// TestProbeFindsFunctions 确认目标进程内能找到全部必需导出函数。
func TestProbeFindsFunctions(t *testing.T) {
	proc, err := FindQQMusic()
	if err != nil {
		t.Skipf("QQ 音乐未运行: %v", err)
	}
	injector, err := appruntime.EnsureFridaInject()
	if err != nil {
		t.Fatalf("注入器不可用: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	runner := &Runner{FridaInject: injector, PID: proc.PID, WorkDir: t.TempDir()}
	res, err := runner.Probe(ctx)
	if err != nil {
		t.Fatalf("探测失败: %v", err)
	}
	if res.Fatal != nil {
		t.Fatalf("探测报错: %s", *res.Fatal)
	}
	for _, name := range []string{"ctor", "dtor", "open", "getSize", "read"} {
		if res.Functions[name] == nil {
			t.Errorf("缺少函数 %s", name)
		}
	}
	t.Logf("架构 %s, 模块基址 %s", res.Arch, res.ModuleBase)
}
