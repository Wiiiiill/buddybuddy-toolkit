package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var errFrameSize = errors.New("二维码帧尺寸与画布不匹配")

// VideoEncodeOptions 控制二维码视频的生成参数。
type VideoEncodeOptions struct {
	ChunkSize int    `json:"chunkSize"` // 每帧有效载荷字节数
	FPS       int    `json:"fps"`       // 播放帧率
	Scale     int    `json:"scale"`     // 每个二维码模块的像素数
	Margin    int    `json:"margin"`    // 二维码静区宽度（模块数）
	ECC       string `json:"ecc"`       // 纠错等级 L / M / Q / H
	Compress  bool   `json:"compress"`  // 是否先 gzip 压缩
}

// VideoEncodeResult 是编码完成后的统计信息。
type VideoEncodeResult struct {
	OutputPath    string `json:"outputPath"`
	Frames        int    `json:"frames"`
	OriginalBytes int64  `json:"originalBytes"`
	StoredBytes   int64  `json:"storedBytes"`
	VideoBytes    int64  `json:"videoBytes"`
	Compressed    bool   `json:"compressed"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
}

func normalizeEncodeOptions(o VideoEncodeOptions) VideoEncodeOptions {
	if o.ChunkSize <= 0 || o.ChunkSize > 1200 {
		o.ChunkSize = 800
	}
	if o.FPS <= 0 || o.FPS > 30 {
		o.FPS = 15
	}
	if o.Scale <= 0 {
		o.Scale = 6
	}
	if o.Scale > 16 {
		o.Scale = 16
	}
	if o.Margin < 0 {
		o.Margin = 4
	}
	if o.Margin > 10 {
		o.Margin = 10
	}
	if o.ECC == "" {
		o.ECC = "M"
	}
	return o
}

func eccLevel(s string) qr.ErrorCorrectionLevel {
	switch strings.ToUpper(s) {
	case "L":
		return qr.L
	case "Q":
		return qr.Q
	case "H":
		return qr.H
	default:
		return qr.M
	}
}

// qrModuleCount 返回某段内容生成二维码后的模块边长。
func qrModuleCount(content string, level qr.ErrorCorrectionLevel) (int, error) {
	code, err := qr.Encode(content, level, qr.Auto)
	if err != nil {
		return 0, err
	}
	return code.Bounds().Dx(), nil
}

// drawQR 把二维码模块矩阵放大画到 Paletted 画布上，白色背景、黑色模块。
func drawQR(dst *image.Paletted, code barcode.Barcode, scale, margin int) {
	// 先整帧刷白
	for i := range dst.Pix {
		dst.Pix[i] = 1
	}

	b := code.Bounds()
	n := b.Dx()
	for y := 0; y < n; y++ {
		py := margin*scale + y*scale
		if py+scale > dst.Rect.Dy() {
			break
		}
		for x := 0; x < n; x++ {
			r, _, _, _ := code.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if r != 0 {
				continue // 白色模块无需绘制
			}
			px := margin*scale + x*scale
			if px+scale > dst.Rect.Dx() {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				row := (py+dy)*dst.Stride + px
				for dx := 0; dx < scale; dx++ {
					dst.Pix[row+dx] = 0
				}
			}
		}
	}
}

// EncodeFileToVideo 把任意文件编码成一段循环播放的二维码 GIF。
func (a *App) EncodeFileToVideo(inputPath, outputPath string, opts VideoEncodeOptions) (VideoEncodeResult, error) {
	result := VideoEncodeResult{OutputPath: outputPath}
	if inputPath == "" {
		return result, errors.New("未选择源文件")
	}
	if outputPath == "" {
		return result, errors.New("未选择输出位置")
	}
	opts = normalizeEncodeOptions(opts)
	result.Width = 0
	result.Height = 0

	data, err := os.ReadFile(inputPath)
	if err != nil {
		return result, fmt.Errorf("读取文件失败: %w", err)
	}
	result.OriginalBytes = int64(len(data))

	stored := data
	compressed := false
	if opts.Compress && len(data) > 0 {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err == nil {
			if _, err = zw.Write(data); err == nil {
				if err = zw.Close(); err == nil && buf.Len() < len(data) {
					stored = buf.Bytes()
					compressed = true
				}
			}
		}
	}
	result.StoredBytes = int64(len(stored))
	result.Compressed = compressed

	chunkSize := opts.ChunkSize
	total := (len(stored) + chunkSize - 1) / chunkSize

	meta := &videoMeta{
		Name:       filepath.Base(inputPath),
		OrigSize:   int64(len(data)),
		StoredSize: int64(len(stored)),
		ChunkSize:  chunkSize,
		Compressed: compressed,
		SHA256:     sha256Sum(data),
	}
	metaContent := frameToQRContent(frameTypeMeta, 0, uint32(total), meta.marshal())

	level := eccLevel(opts.ECC)

	// 用满载数据帧估算二维码最大模块数，保证所有帧能放进同一张画布。
	sample := frameToQRContent(frameTypeData, 1, uint32(total), make([]byte, chunkSize))
	maxModules, err := qrModuleCount(sample, level)
	if err != nil {
		return result, fmt.Errorf("内容过大，二维码无法生成（请减小块大小）: %w", err)
	}
	if n, err := qrModuleCount(metaContent, level); err == nil && n > maxModules {
		maxModules = n
	}

	side := (maxModules + 2*opts.Margin) * opts.Scale
	result.Width = side
	result.Height = side

	f, err := os.Create(outputPath)
	if err != nil {
		return result, fmt.Errorf("创建输出文件失败: %w", err)
	}

	delayCs := 100 / opts.FPS
	if delayCs < 2 {
		delayCs = 2
	}
	gw := newGIFStreamWriter(f, side, side, delayCs)

	totalFrames := total + 1 // meta 帧 + 数据帧

	// 预生成每一帧的二维码内容
	contents := make([]string, totalFrames)
	contents[0] = metaContent
	for i := 0; i < total; i++ {
		start := i * chunkSize
		end := start + chunkSize
		if end > len(stored) {
			end = len(stored)
		}
		contents[i+1] = frameToQRContent(frameTypeData, uint32(i+1), uint32(total), stored[start:end])
	}

	// 多核并行渲染帧，再按序号顺序写入 GIF，兼顾速度与流式写盘。
	type frameResult struct {
		data []byte
		err  error
	}
	results := make([]chan frameResult, totalFrames)
	for i := range results {
		results[i] = make(chan frameResult, 1)
	}

	workers := goruntime.NumCPU()
	if workers > totalFrames {
		workers = totalFrames
	}
	if workers < 1 {
		workers = 1
	}

	palette := []color.Color{color.Black, color.White}
	bounds := image.Rect(0, 0, side, side)
	tasks := make(chan int, workers*2)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			canvas := image.NewPaletted(bounds, palette)
			for idx := range tasks {
				code, err := qr.Encode(contents[idx], level, qr.Auto)
				if err != nil {
					results[idx] <- frameResult{err: fmt.Errorf("第 %d 帧生成失败: %w", idx+1, err)}
					continue
				}
				drawQR(canvas, code, opts.Scale, opts.Margin)
				data, err := encodeFrameBytes(canvas, delayCs)
				results[idx] <- frameResult{data: data, err: err}
			}
		}()
	}
	go func() {
		for i := 0; i < totalFrames; i++ {
			tasks <- i
		}
		close(tasks)
	}()

	writeErr := func() error {
		for i := 0; i < totalFrames; i++ {
			r := <-results[i]
			if r.err != nil {
				return r.err
			}
			if err := gw.WriteRaw(r.data); err != nil {
				return err
			}
			if i%5 == 0 || i == totalFrames-1 {
				a.emitProgress("encode", i+1, totalFrames)
			}
		}
		return gw.Close()
	}()
	wg.Wait()

	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(outputPath)
		return result, writeErr
	}
	if closeErr != nil {
		return result, closeErr
	}

	result.Frames = totalFrames
	if st, err := os.Stat(outputPath); err == nil {
		result.VideoBytes = st.Size()
	}
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "video:done", result)
	}
	return result, nil
}

// emitProgress 向前端推送进度，phase 用于区分编码/解码。
func (a *App) emitProgress(phase string, done, total int) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "video:progress", map[string]any{
		"phase": phase,
		"done":  done,
		"total": total,
	})
}
