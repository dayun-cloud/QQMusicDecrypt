# QQ 音乐解密器

一个专注 QQ 音乐加密文件(`.mflac` / `.mgg` / `.mmp4`)解密的 Windows 桌面工具,
用 Go + Wails 写成,产物是**单个 exe**,不需要 Python 运行时。

## 工作原理

本项目**不实现任何解密算法**,也不做密钥推导。核心思路是借用 QQ 音乐客户端
自己的解密能力:

`QQMusicCommon.dll` 导出了一个 C++ 类 `EncAndDesMediaFile`,是客户端用来读取
加密媒体文件的类,它的 `Open` / `Read` 在正常读取流程内部会透明完成解密。于是
只要把它的成员函数当普通文件读取器调用,就能拿到明文:

```
构造对象(0x28 字节)→ Open(obj, 路径, 1, 0) → GetSize(obj) → Read(obj, buf, size, 0)
```

实测该 DLL 是 32 位,成员函数用 `thiscall`(this 指针走 ECX),由 Frida 处理。

解密在**运行中的 QQMusic.exe 进程内**执行:

```
Go 进程 ──生成带路径的 JS──▶ frida-inject.exe ──注入──▶ QQMusic.exe
   ▲                                                        │
   └──────── 轮询结果文件(result.json) ◀── 脚本写盘 ──────────┘
```

## 前置条件

- QQ 音乐**正在运行且已登录**
- 待解密文件必须是该账号**下载过的**文件

第二点很关键:密钥(ekey)由客户端在登录态下取得并缓存,所以只能解密客户端
自己读得动的文件。实测**下载代理缓存**(`QQMusicCache/downloadproxyNew/` 下的
P2P 分片)没有可用密钥,`Open` 会直接失败;正式下载目录里的文件才正常。

## 构建

需要 Go 1.25+、Node.js、Wails v2、MinGW gcc(仅用于 Wails 的 webview 依赖)。

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
cd frontend && npm install && cd ..
wails build
```

产物:`build/bin/QQMusicDecrypt.exe`(单文件,约 78MB)。

`internal/runtime/frida-inject.exe`(Frida 官方独立注入器,约 68MB)被 `go:embed`
打进二进制,首次运行释放到 `%LOCALAPPDATA%\QQMusicDecrypt\`,因此分发时只需一个 exe。

## 使用

窗口使用自绘标题栏(`Frameless: true`,无原生标题栏):按住顶栏空白处可拖动窗口,
双击顶栏切换最大化,右上角是最小化 / 最大化 / 关闭。窗口四边仍可拖拽缩放,
关闭时会先收起正在运行的批次,避免留下注入器进程。

启动后会自动检测 QQ 音乐进程。三种方式加入文件:

- 「添加文件」/「添加文件夹」按钮
- 直接把文件或文件夹**拖进窗口**
- 命令行传路径:`QQMusicDecrypt.exe "D:\QQ音乐\VipSongsDownload"`

选择输出目录后点「开始解密」即可。默认输出到 `%USERPROFILE%\Music\QQMusicDecrypted`。

### 临时文件

每次运行会在 `%LOCALAPPDATA%\QQMusicDecrypt\work\run_<时间戳>\` 下建一个独立目录,
存放注入脚本、结果文件和(仅在源路径含非 ASCII 时产生的)暂存副本,
**运行结束后整个目录会被删除**,不留残留。

## 测试

内置集成测试会真正注入 QQ 音乐进程并解密一个真实文件:

```bash
QKDECRYPT_SAMPLE="D:\QQ音乐\VipSongsDownload\某首歌.mgg" go test ./internal/qq -run RealFile -v
go test ./internal/qq -run ProbeFinds -v      # 只检查导出函数是否齐全
```

QQ 音乐未运行或未设置 `QKDECRYPT_SAMPLE` 时自动跳过。客户端更新后可用它
快速确认解密链路是否仍然可用。

## 相比参考实现做的改进

参考项目 [QQKWKG-TriMusicDecrypt](https://github.com/Acooldog/QQKWKG-TriMusicDecrypt)
的 QQ 链路思路一致,本项目在其基础上做了几处修正:

| 问题 | 参考实现 | 本项目 |
|---|---|---|
| 非 ASCII 输出路径 | 未处理,Frida 的 `File` API 会抛 `Illegal byte sequence` | payload 只写 ASCII 临时路径,由 Go 改名为最终文件名 |
| 输出校验 | 仅检查文件 > 1024 字节 | FLAC 校验 STREAMINFO 块、OGG 校验编码头与段表、MP4 校验 ftyp,并抽样确认非填充数据 |
| 大文件读取 | 一次性 `Memory.alloc(整个文件)` | ≤64MB 整块读,超过则 8MB 分块 |
| 失败原因 | 只报"解密失败" | 区分"客户端拒绝打开(无密钥)"与"数据不是有效容器" |
| 临时文件 | 落在磁盘根目录(如 `C:\qqdecrypt_work`)且不清理 | 落在 `%LOCALAPPDATA%\QQMusicDecrypt\work` 下的独立目录,运行结束整体删除 |
| 子进程窗口 | — | 抑制 frida-inject 的控制台窗口,解密时不会闪 cmd 窗口 |
| 运行依赖 | Python + PyInstaller | 纯 Go 单 exe,无 Python 运行时 |

## 关于 frida-inject

`frida-inject.exe` 是 Frida 官方的**独立注入器**:给它一个 PID 和一个 JS 文件,
它就把这段 JS 加载进目标进程执行。

本项目必须把 JS 注入 QQMusic.exe 内部,因为要调用的 `EncAndDesMediaFile` 是
客户端进程里的 C++ 对象——解密密钥只存在于那个进程的内存中,从外部无法构造。

严格说它不是唯一方案:也可以用 `frida-go`(进程内绑定)或自己写注入器。选它是因为
`frida-go` 的 cgo 需要 MSVC 格式的 frida-core-devkit,MinGW 链接不了(缺
`__chkstk`、`sprintf_s` 等 MSVC 专有符号),而其 mingw 版 devkit 只在 CI 产物里
无法公开下载;自写注入器工作量大且更容易被安全软件拦截。用 frida-inject 的好处是
**整个项目保持纯 Go、不需要 cgo、不引入 Python 运行时**,代价是 exe 里要嵌 68MB。

## 已知限制

- **不能绕过权限**:解密上限严格等于官方客户端当前能读的范围。没有会员、
  或文件从没有过授权,都无法解密。
- **不会提升音质**:下载时是什么码率,解密出来就是什么码率。
- **依赖客户端内部结构**:靠 MSVC 修饰名匹配导出函数,并已同时兼容 x86
  (`QAE`)与 x64(`QEAA`)。若腾讯改动类名或签名,需要相应更新 `payload.js`。
- **需要 ASCII 源路径**:非 ASCII 源路径会被自动暂存到 ASCII 临时目录后再处理。

## 合规边界

本项目按 GPLv3 发布,仅面向学习、研究与本地文件处理场景。请只处理你本人拥有
合法访问权限的文件,并自行确认使用行为符合所在地法律、版权规则与平台协议。
作者不对非法或违规用途负责。

解密模型思路参考 [`luyikk/qqmusic_decrypt`](https://github.com/luyikk/qqmusic_decrypt)
与上述参考项目。
