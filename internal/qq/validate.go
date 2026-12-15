package qq

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// 解密后的真实容器类型。
const (
	ContainerFLAC = "flac"
	ContainerOGG  = "ogg"
	ContainerM4A  = "m4a"
	ContainerMP3  = "mp3"
	ContainerWAV  = "wav"
	ContainerBin  = "bin"
)

// ContainerExt 给出容器对应的文件扩展名。
func ContainerExt(c string) string {
	if c == ContainerBin {
		return ""
	}
	return c
}

// DefaultTargetExt 按加密源文件后缀推断解密后的容器扩展名。
//
// mflac 内含 FLAC;mgg 是 OGG;mmp4 是 MP4/M4A 容器。
func DefaultTargetExt(srcExt string) string {
	switch normalizeExt(srcExt) {
	case "mflac":
		return ContainerFLAC
	case "mgg":
		return ContainerOGG
	case "mmp4":
		return ContainerM4A
	default:
		return ContainerFLAC
	}
}

func normalizeExt(ext string) string {
	if len(ext) > 0 && ext[0] == '.' {
		ext = ext[1:]
	}
	out := make([]byte, 0, len(ext))
	for i := 0; i < len(ext); i++ {
		c := ext[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out = append(out, c)
	}
	return string(out)
}

// DetectContainer 通过文件头魔数识别容器类型。
func DetectContainer(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ContainerBin
	}
	defer f.Close()

	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	head = head[:n]

	switch {
	case len(head) >= 4 && string(head[0:4]) == "fLaC":
		return ContainerFLAC
	case len(head) >= 4 && string(head[0:4]) == "OggS":
		return ContainerOGG
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return ContainerM4A
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		return ContainerWAV
	case len(head) >= 3 && string(head[0:3]) == "ID3":
		return ContainerMP3
	case len(head) >= 2 && head[0] == 0xFF && (head[1]&0xE0) == 0xE0:
		return ContainerMP3
	default:
		return ContainerBin
	}
}

// Validate 对解密结果做结构校验,而不只是看魔数。
//
// 参考实现只检查文件大于 1024 字节,导致"显示解密成功但文件损坏"的情况会漏过去
// (见其 issue #1)。这里对 FLAC 校验 STREAMINFO 块、对 OGG 校验首页编码头,并额外
// 抽样确认数据不是填充常量。
func Validate(path string, container string) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("无法读取输出文件: %w", err)
	}
	if st.Size() == 0 {
		return fmt.Errorf("输出文件为空")
	}

	switch container {
	case ContainerFLAC:
		if err := validateFLAC(path); err != nil {
			return err
		}
	case ContainerOGG:
		if err := validateOGG(path); err != nil {
			return err
		}
	case ContainerM4A:
		if err := validateM4A(path); err != nil {
			return err
		}
	case ContainerBin:
		return fmt.Errorf("输出数据不是可识别的音频容器")
	}

	return ensureNotFiller(path, st.Size())
}

func validateFLAC(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 8)
	if _, err := io.ReadFull(f, buf); err != nil {
		return fmt.Errorf("文件过短,无法构成 FLAC")
	}
	if string(buf[0:4]) != "fLaC" {
		return fmt.Errorf("缺少 fLaC 标识")
	}
	// 元数据块头:bit7 为最后一块标志,低 7 位为块类型
	blockType := buf[4] & 0x7F
	blockLen := int(buf[5])<<16 | int(buf[6])<<8 | int(buf[7])
	if blockType != 0 {
		return fmt.Errorf("首个元数据块不是 STREAMINFO(实际类型 %d)", blockType)
	}
	if blockLen != 34 {
		return fmt.Errorf("STREAMINFO 长度异常: %d", blockLen)
	}
	return nil
}

func validateOGG(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	// 首页头部 27 字节 + 段表,再往后是编解码器标识
	head := make([]byte, 27+255+8)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if n < 28 {
		return fmt.Errorf("文件过短,无法构成 OGG")
	}
	if string(head[0:4]) != "OggS" {
		return fmt.Errorf("缺少 OggS 标识")
	}
	if head[4] != 0 {
		return fmt.Errorf("OGG 版本号异常: %d", head[4])
	}
	segCount := int(head[26])
	if 27+segCount > n {
		return fmt.Errorf("OGG 段表长度异常")
	}
	body := head[27+segCount:]
	if !contains(body, []byte("OpusHead")) && !contains(body, []byte{0x01, 'v', 'o', 'r', 'b', 'i', 's'}) {
		return fmt.Errorf("未找到 Opus/Vorbis 编码头")
	}
	return nil
}

func validateM4A(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 12)
	if _, err := io.ReadFull(f, buf); err != nil {
		return fmt.Errorf("文件过短,无法构成 MP4")
	}
	if string(buf[4:8]) != "ftyp" {
		return fmt.Errorf("缺少 ftyp box")
	}
	brand := string(buf[8:12])
	if brand == "\x00\x00\x00\x00" {
		return fmt.Errorf("ftyp brand 为空")
	}
	return nil
}

func contains(haystack, needle []byte) bool {
	if len(needle) == 0 || len(haystack) < len(needle) {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// ensureNotFiller 抽样检查文件中部数据,拦截"整块零填充"这类伪成功。
func ensureNotFiller(path string, size int64) error {
	if size < 4096 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := f.Seek(size/2, io.SeekStart); err != nil {
		return nil
	}
	sample := make([]byte, 2048)
	n, _ := io.ReadFull(f, sample)
	sample = sample[:n]
	if n == 0 {
		return nil
	}

	var seen [256]bool
	distinct := 0
	for _, b := range sample {
		if !seen[b] {
			seen[b] = true
			distinct++
		}
	}
	if distinct <= 2 {
		return fmt.Errorf("音频数据区几乎为常量填充,解密结果无效")
	}
	_ = binary.LittleEndian
	return nil
}
