import jsQR from 'jsqr';

// 文件互传协议的浏览器端实现，与 Go 侧 video_protocol.go 保持一致。
// 帧格式：[magic 4 "BBTV"][ver 1][type 1][seq 4][total 4][payload][crc32 4]
const FRAME_TYPE_DATA = 0;
const FRAME_TYPE_META = 1;
const FRAME_HEADER = 14;

export interface DecodeProgress {
  frame: number;
  frameCount: number;
  received: number;
  total: number;
}

export interface DecodeResult {
  name: string;
  data: Uint8Array;
  hashVerified: boolean;
}

interface Frame {
  type: number;
  seq: number;
  total: number;
  payload: Uint8Array;
}

interface Meta {
  name: string;
  origSize: number;
  storedSize: number;
  chunkSize: number;
  compressed: boolean;
  sha256: Uint8Array;
}

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(data: Uint8Array): number {
  let c = 0xffffffff;
  for (let i = 0; i < data.length; i++) {
    c = CRC_TABLE[(c ^ data[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function readU32(d: Uint8Array, o: number): number {
  return ((d[o] << 24) | (d[o + 1] << 16) | (d[o + 2] << 8) | d[o + 3]) >>> 0;
}

function readU64(d: Uint8Array, o: number): number {
  // 文件大小远小于 2^53，用两次 32 位读取即可安全转换
  const hi = readU32(d, o);
  const lo = readU32(d, o + 4);
  return hi * 0x100000000 + lo;
}

function base64ToBytes(s: string): Uint8Array {
  const bin = atob(s);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function parseFrame(content: string): Frame | null {
  let raw: Uint8Array;
  try {
    raw = base64ToBytes(content);
  } catch {
    return null;
  }
  if (raw.length < FRAME_HEADER + 4) return null;
  if (raw[0] !== 0x42 || raw[1] !== 0x42 || raw[2] !== 0x54 || raw[3] !== 0x56) return null;
  if (raw[4] !== 1) return null;

  const type = raw[5];
  const seq = readU32(raw, 6);
  const total = readU32(raw, 10);
  const bodyEnd = raw.length - 4;
  const want = readU32(raw, bodyEnd);
  const got = crc32(raw.subarray(0, bodyEnd));
  if (want !== got) return null;

  return { type, seq, total, payload: raw.subarray(FRAME_HEADER, bodyEnd) };
}

function parseMeta(p: Uint8Array): Meta {
  const nameLen = (p[0] << 8) | p[1];
  const name = new TextDecoder().decode(p.subarray(2, 2 + nameLen));
  let off = 2 + nameLen;
  const origSize = readU64(p, off);
  off += 8;
  const storedSize = readU64(p, off);
  off += 8;
  const chunkSize = readU32(p, off);
  off += 4;
  const compressed = p[off] !== 0;
  off += 1;
  const sha256 = p.subarray(off, off + 32);
  return { name, origSize, storedSize, chunkSize, compressed, sha256 };
}

async function gunzip(data: Uint8Array): Promise<Uint8Array> {
  const DS = (globalThis as any).DecompressionStream;
  if (!DS) throw new Error('NO_GZIP');
  const stream = new Blob([data]).stream().pipeThrough(new DS('gzip'));
  return new Uint8Array(await new Response(stream).arrayBuffer());
}

async function sha256(data: Uint8Array): Promise<Uint8Array | null> {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) return null;
  try {
    const digest = await subtle.digest('SHA-256', data);
    return new Uint8Array(digest);
  } catch {
    return null;
  }
}

function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}

function reviveGIF(buf: ArrayBuffer): any {
  const Ctor = (globalThis as any).ImageDecoder;
  if (!Ctor) throw new Error('UNSUPPORTED');
  return new Ctor({ data: buf, type: 'image/gif' });
}

export async function decodeQRVideo(
  file: File,
  onProgress?: (p: DecodeProgress) => void,
): Promise<DecodeResult> {
  const decoder = reviveGIF(await file.arrayBuffer());
  await decoder.tracks.ready;

  let track = decoder.tracks.selectedTrack;
  if (!track || !track.frameCount) {
    await decoder.completed;
    track = decoder.tracks.selectedTrack;
  }
  const frameCount = track?.frameCount || 0;
  if (!frameCount) throw new Error('EMPTY_VIDEO');

  const canvas = document.createElement('canvas');
  let ctx: CanvasRenderingContext2D | null = null;
  let meta: Meta | null = null;
  let total = 0;
  const chunks = new Map<number, Uint8Array>();

  for (let i = 0; i < frameCount; i++) {
    const { image } = await decoder.decode({ frameIndex: i });
    if (!ctx) {
      canvas.width = image.displayWidth;
      canvas.height = image.displayHeight;
      ctx = canvas.getContext('2d', { willReadFrequently: true });
      if (!ctx) throw new Error('NO_CANVAS');
    }
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    image.close();

    const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height);
    const code = jsQR(pixels.data, canvas.width, canvas.height, {
      inversionAttempts: 'dontInvert',
    });
    if (code?.data) {
      const frame = parseFrame(code.data);
      if (frame) {
        if (frame.type === FRAME_TYPE_META) {
          if (!meta) {
            meta = parseMeta(frame.payload);
            total = frame.total;
          }
        } else if (frame.type === FRAME_TYPE_DATA) {
          total = frame.total;
          if (!chunks.has(frame.seq)) chunks.set(frame.seq, frame.payload.slice());
        }
      }
    }

    onProgress?.({ frame: i + 1, frameCount, received: chunks.size, total });
    if (i % 4 === 0) await new Promise((r) => setTimeout(r, 0));
  }

  if (!meta) throw new Error('NO_META');
  if (chunks.size < total) throw new Error('MISSING:' + (total - chunks.size));

  const merged = new Uint8Array(meta.storedSize);
  let offset = 0;
  for (let seq = 1; seq <= total; seq++) {
    const part = chunks.get(seq);
    if (!part) throw new Error('MISSING:' + seq);
    merged.set(part, offset);
    offset += part.length;
  }

  let data = merged;
  if (meta.compressed) data = await gunzip(merged);

  const sum = await sha256(data);
  const hashVerified = sum ? bytesEqual(sum, meta.sha256) : false;
  if (sum && !hashVerified) throw new Error('HASH_MISMATCH');

  return { name: meta.name, data, hashVerified };
}
