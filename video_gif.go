package main

import (
	"bufio"
	"bytes"
	"compress/lzw"
	"image"
	"io"
)

// gifStreamWriter 逐帧写出一个黑白动画 GIF。
//
// 标准库 image/gif 的 EncodeAll 需要把全部帧同时放在内存里，传输大文件时
// 帧数可达数千，内存会被撑爆。这里直接按 GIF89a 规范手写字节流，每写完
// 一帧就释放，内存占用只跟单帧有关。
type gifStreamWriter struct {
	bw      *bufio.Writer
	width   int
	height  int
	delayCs int // 每帧延迟，单位 1/100 秒
	started bool
	err     error
}

func newGIFStreamWriter(w io.Writer, width, height, delayCs int) *gifStreamWriter {
	return &gifStreamWriter{
		bw:      bufio.NewWriterSize(w, 256*1024),
		width:   width,
		height:  height,
		delayCs: delayCs,
	}
}

func (g *gifStreamWriter) write(p []byte) {
	if g.err != nil {
		return
	}
	_, g.err = g.bw.Write(p)
}

func (g *gifStreamWriter) writeByte(b byte) {
	if g.err != nil {
		return
	}
	g.err = g.bw.WriteByte(b)
}

func writeU16LE(g *gifStreamWriter, v int) {
	g.write([]byte{byte(v), byte(v >> 8)})
}

// Start 写 GIF 文件头、全局调色板（黑/白）和循环扩展。
func (g *gifStreamWriter) Start() error {
	if g.started || g.err != nil {
		return g.err
	}
	g.started = true

	g.write([]byte("GIF89a"))

	// Logical Screen Descriptor
	writeU16LE(g, g.width)
	writeU16LE(g, g.height)
	// 有全局调色板、8 位色彩分辨率、2 个颜色
	g.writeByte(0x80 | 0x70 | 0x00)
	g.writeByte(0x00) // 背景色索引
	g.writeByte(0x00) // 像素宽高比

	// 全局调色板：索引 0 = 黑，索引 1 = 白
	g.write([]byte{
		0x00, 0x00, 0x00,
		0xFF, 0xFF, 0xFF,
	})

	// NETSCAPE2.0 扩展：无限循环
	g.write([]byte{0x21, 0xFF, 0x0B})
	g.write([]byte("NETSCAPE2.0"))
	g.write([]byte{0x03, 0x01, 0x00, 0x00, 0x00})

	return g.err
}

// WriteFrame 追加一帧黑白位图。img 的调色板索引 0 表示黑、1 表示白。
func (g *gifStreamWriter) WriteFrame(img *image.Paletted) error {
	if img.Rect.Dx() != g.width || img.Rect.Dy() != g.height {
		return errFrameSize
	}
	data, err := encodeFrameBytes(img, g.delayCs)
	if err != nil {
		return err
	}
	return g.WriteRaw(data)
}

// WriteRaw 追加一段已经编码好的帧数据（由 encodeFrameBytes 生成）。
func (g *gifStreamWriter) WriteRaw(data []byte) error {
	if err := g.Start(); err != nil {
		return err
	}
	g.write(data)
	return g.err
}

// encodeFrameBytes 把一帧位图编码成 GIF 的帧字节块，可不依赖 writer 并行调用。
func encodeFrameBytes(img *image.Paletted, delayCs int) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(img.Stride*img.Rect.Dy()/2 + 1024)

	// Graphic Control Extension：disposal = 1（不处置）
	buf.Write([]byte{0x21, 0xF9, 0x04, 0x04})
	buf.Write([]byte{byte(delayCs), byte(delayCs >> 8)})
	buf.Write([]byte{0x00, 0x00})

	// Image Descriptor：无局部调色板、不交错
	w := img.Rect.Dx()
	h := img.Rect.Dy()
	buf.WriteByte(0x2C)
	buf.Write([]byte{
		0x00, 0x00, // left
		0x00, 0x00, // top
		byte(w), byte(w >> 8),
		byte(h), byte(h >> 8),
		0x00, // packed
	})

	// LZW 数据：最小码宽 2
	buf.WriteByte(2)
	blocks := &gifSubBlocks{w: &buf}
	enc := lzw.NewWriter(blocks, lzw.LSB, 2)
	for y := 0; y < h; y++ {
		start := y * img.Stride
		if _, err := enc.Write(img.Pix[start : start+w]); err != nil {
			return nil, err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if err := blocks.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Close 写文件结束符并刷新缓冲。
func (g *gifStreamWriter) Close() error {
	if g.err == nil && !g.started {
		if err := g.Start(); err != nil {
			return err
		}
	}
	g.writeByte(0x3B)
	if g.err != nil {
		return g.err
	}
	return g.bw.Flush()
}

// gifSubBlocks 把 LZW 输出切成 GIF 规定的每块最多 255 字节的数据块。
type gifSubBlocks struct {
	w   io.Writer
	buf [255]byte
	n   int
}

func (s *gifSubBlocks) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		if s.n == 255 {
			if err := s.emit(); err != nil {
				return 0, err
			}
		}
		n := copy(s.buf[s.n:], p)
		s.n += n
		p = p[n:]
	}
	return total, nil
}

func (s *gifSubBlocks) emit() error {
	if s.n == 0 {
		return nil
	}
	if _, err := s.w.Write([]byte{byte(s.n)}); err != nil {
		return err
	}
	if _, err := s.w.Write(s.buf[:s.n]); err != nil {
		return err
	}
	s.n = 0
	return nil
}

func (s *gifSubBlocks) Close() error {
	if err := s.emit(); err != nil {
		return err
	}
	_, err := s.w.Write([]byte{0x00})
	return err
}
