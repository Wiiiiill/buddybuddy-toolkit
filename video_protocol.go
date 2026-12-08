package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
)

// 文件互传协议（BBTV v1）
//
// 每一帧二维码承载一条二进制记录，结构如下：
//
//	[magic 4 "BBTV"][version 1][type 1][seq 4][total 4][payload ...][crc32 4]
//
// crc32 覆盖 magic 到 payload 的全部字节，采用 IEEE 多项式。
// 二维码内容统一做 base64，保证任何二维码库都以文本方式安全承载，
// 不会因为二进制字节被当成 UTF-8 处理而损坏。
//
// 帧有两类：
//   - meta：seq=0，payload 是文件元数据
//   - data：seq=1..total，payload 是文件分块数据
const (
	protoMagic      = "BBTV"
	protoVersion    = byte(1)
	frameTypeData   = byte(0)
	frameTypeMeta   = byte(1)
	frameHeaderSize = 14

	// meta 固定部分：nameLen(2) + origSize(8) + storedSize(8) + chunkSize(4) + flags(1) + sha256(32)
	metaFixedSize = 2 + 8 + 8 + 4 + 1 + 32
)

// videoMeta 描述被传输文件的元信息，放在 seq=0 的 meta 帧里。
type videoMeta struct {
	Name       string   // 原始文件名
	OrigSize   int64    // 原始文件大小
	StoredSize int64    // 压缩后实际分块的数据大小
	ChunkSize  int      // 每帧有效载荷字节数
	Compressed bool     // 是否经过 gzip 压缩
	SHA256     [32]byte // 原始文件 SHA-256
}

// marshal 把元信息编码为二进制 payload。
func (m *videoMeta) marshal() []byte {
	name := []byte(m.Name)
	buf := make([]byte, metaFixedSize+len(name))
	binary.BigEndian.PutUint16(buf[0:2], uint16(len(name)))
	copy(buf[2:], name)

	off := 2 + len(name)
	binary.BigEndian.PutUint64(buf[off:], uint64(m.OrigSize))
	off += 8
	binary.BigEndian.PutUint64(buf[off:], uint64(m.StoredSize))
	off += 8
	binary.BigEndian.PutUint32(buf[off:], uint32(m.ChunkSize))
	off += 4
	if m.Compressed {
		buf[off] = 1
	}
	off++
	copy(buf[off:], m.SHA256[:])
	return buf
}

// parseVideoMeta 解析 meta 帧 payload。
func parseVideoMeta(p []byte) (*videoMeta, error) {
	if len(p) < metaFixedSize {
		return nil, errors.New("meta 帧过短")
	}
	nameLen := int(binary.BigEndian.Uint16(p[0:2]))
	if len(p) < metaFixedSize+nameLen {
		return nil, errors.New("meta 帧缺少文件名")
	}
	name := string(p[2 : 2+nameLen])
	off := 2 + nameLen

	m := &videoMeta{Name: name}
	m.OrigSize = int64(binary.BigEndian.Uint64(p[off:]))
	off += 8
	m.StoredSize = int64(binary.BigEndian.Uint64(p[off:]))
	off += 8
	m.ChunkSize = int(binary.BigEndian.Uint32(p[off:]))
	off += 4
	m.Compressed = p[off] == 1
	off++
	copy(m.SHA256[:], p[off:off+32])
	return m, nil
}

// buildFrame 按协议拼出一帧原始字节（含 CRC）。
func buildFrame(typ byte, seq, total uint32, payload []byte) []byte {
	buf := make([]byte, frameHeaderSize+len(payload)+4)
	copy(buf[0:4], protoMagic)
	buf[4] = protoVersion
	buf[5] = typ
	binary.BigEndian.PutUint32(buf[6:10], seq)
	binary.BigEndian.PutUint32(buf[10:14], total)
	copy(buf[14:], payload)
	sum := crc32.ChecksumIEEE(buf[:frameHeaderSize+len(payload)])
	binary.BigEndian.PutUint32(buf[frameHeaderSize+len(payload):], sum)
	return buf
}

// frameToQRContent 生成可直接放进二维码的文本内容。
func frameToQRContent(typ byte, seq, total uint32, payload []byte) string {
	return base64.StdEncoding.EncodeToString(buildFrame(typ, seq, total, payload))
}

// videoFrame 是一帧解析后的结果。
type videoFrame struct {
	Type    byte
	Seq     uint32
	Total   uint32
	Payload []byte
}

// parseQRContent 把二维码扫出来的文本还原成帧。
func parseQRContent(s string) (*videoFrame, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("base64 解码失败")
	}
	if len(raw) < frameHeaderSize+4 {
		return nil, errors.New("帧过短")
	}
	if string(raw[0:4]) != protoMagic {
		return nil, errors.New("帧标识不匹配")
	}
	if raw[4] != protoVersion {
		return nil, errors.New("不支持的协议版本")
	}
	typ := raw[5]
	seq := binary.BigEndian.Uint32(raw[6:10])
	total := binary.BigEndian.Uint32(raw[10:14])
	body := raw[frameHeaderSize : len(raw)-4]
	want := binary.BigEndian.Uint32(raw[len(raw)-4:])
	if got := crc32.ChecksumIEEE(raw[:len(raw)-4]); got != want {
		return nil, errors.New("CRC 校验失败")
	}
	return &videoFrame{Type: typ, Seq: seq, Total: total, Payload: body}, nil
}

// sha256Sum 返回数据的 SHA-256。
func sha256Sum(data []byte) [32]byte {
	return sha256.Sum256(data)
}
