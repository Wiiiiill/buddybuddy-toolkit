package main

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// PickFile 打开文件选择框，返回绝对路径；取消时返回空字符串。
func (a *App) PickFile(title, filterName, filterPattern string) string {
	if filterPattern == "" {
		filterPattern = "*.*"
	}
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   title,
		Filters: []runtime.FileFilter{{DisplayName: filterName, Pattern: filterPattern}},
	})
	if err != nil {
		return ""
	}
	return path
}

// PickSaveFile 打开保存对话框，返回目标路径；取消时返回空字符串。
func (a *App) PickSaveFile(title, defaultName, filterName, filterPattern string) string {
	if filterPattern == "" {
		filterPattern = "*.*"
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           title,
		DefaultFilename: defaultName,
		Filters:         []runtime.FileFilter{{DisplayName: filterName, Pattern: filterPattern}},
	})
	if err != nil {
		return ""
	}
	return path
}

// SaveFileFromBase64 把前端解码出的数据写入磁盘。
func (a *App) SaveFileFromBase64(path, dataBase64 string) error {
	if path == "" {
		return errors.New("未选择保存位置")
	}
	raw, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return errors.New("数据解码失败: " + err.Error())
	}
	return os.WriteFile(path, raw, 0o644)
}

// OpenPath 用系统默认程序打开文件（用于预览生成的视频）。
func (a *App) OpenPath(path string) error {
	if path == "" {
		return errors.New("路径为空")
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	return cmd.Start()
}
