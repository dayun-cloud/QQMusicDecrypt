package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "QQ 音乐解密器",
		Width:     880,
		Height:    660,
		MinWidth:  880,
		MinHeight: 660,
		// 去掉原生标题栏,由前端自绘(见 frontend 的 .topbar 与 .win-controls)。
		// 无边框时 Wails 内部会自动启用边缘拖拽缩放,无需额外设置。
		Frameless: true,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 18, G: 20, B: 26, A: 1},
		OnStartup:        app.startup,
		// 走 Alt+F4 / 任务栏关闭时也要收起正在运行的批次,避免残留注入器进程
		OnBeforeClose: app.beforeClose,
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		println("启动失败:", err.Error())
	}
}
