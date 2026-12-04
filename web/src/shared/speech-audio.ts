// 样音本地预检（issue #182, 设计 §4.2）：与 Go 的 speech_clone_audio.go 同一组
// 格式/时长/大小边界，仅用于在提交前给字段级提示。服务端按真实容器/帧重新
// 解析并保持权威；这里不读取扩展名或 MIME。

export const SAMPLE_MAX_BYTES = 20000000;
export const SAMPLE_MIN_MS = 10000;
export const SAMPLE_MAX_MS = 300000;

export interface SampleProbe {
  format: 'mp3' | 'm4a' | 'wav';
  durationMs: number;
  bytes: number;
}

export type SampleCheck =
  | { ok: true; sample: SampleProbe }
  | { ok: false; code: string };

function u16le(data: Uint8Array, offset: number): number {
  return data[offset] | (data[offset + 1] << 8);
}
function u32le(data: Uint8Array, offset: number): number {
  return (data[offset] | (data[offset + 1] << 8) | (data[offset + 2] << 16) | (data[offset + 3] << 24)) >>> 0;
}
function u32be(data: Uint8Array, offset: number): number {
  return ((data[offset] << 24) | (data[offset + 1] << 16) | (data[offset + 2] << 8) | data[offset + 3]) >>> 0;
}
function ascii(data: Uint8Array, offset: number, length: number): string {
  let value = '';
  for (let index = 0; index < length && offset + index < data.length; index += 1) {
    value += String.fromCharCode(data[offset + index]);
  }
  return value;
}

function wavDuration(data: Uint8Array): number | null {
  if (data.length < 12 || ascii(data, 0, 4) !== 'RIFF' || ascii(data, 8, 4) !== 'WAVE') return null;
  let position = 12;
  let byteRate = 0;
  let dataBytes = 0;
  let format = 0;
  let blockAlign = 0;
  let bits = 0;
  let foundFormat = false;
  let foundData = false;
  while (position + 8 <= data.length) {
    const id = ascii(data, position, 4);
    const size = u32le(data, position + 4);
    position += 8;
    if (size > data.length - position) return null;
    if (id === 'fmt ') {
      if (size < 16 || foundFormat) return null;
      format = u16le(data, position);
      byteRate = u32le(data, position + 8);
      blockAlign = u16le(data, position + 12);
      bits = u16le(data, position + 14);
      foundFormat = true;
    } else if (id === 'data') {
      if (foundData) return null;
      dataBytes = size;
      foundData = true;
    }
    position += size + (size % 2);
  }
  if (!foundFormat || !foundData || !dataBytes || !byteRate || !blockAlign || !bits) return null;
  if (format !== 1 && format !== 3) return null;
  return Math.floor((dataBytes * 1000) / byteRate);
}

const bitratesV1 = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0];
const bitratesV2 = [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0];
const sampleRates = [
  [44100, 48000, 32000],
  [22050, 24000, 16000],
  [11025, 12000, 8000],
];

function mp3Duration(data: Uint8Array): number | null {
  let position = 0;
  if (ascii(data, 0, 3) === 'ID3') {
    if (data.length < 10) return null;
    const size = (data[6] << 21) | (data[7] << 14) | (data[8] << 7) | data[9];
    position = 10 + size;
    if (position > data.length) return null;
  }
  while (position < data.length && data[position] === 0) position += 1;
  let samples = 0;
  let rate = 0;
  let frames = 0;
  while (position + 4 <= data.length) {
    const remaining = data.length - position;
    if (remaining === 128 && ascii(data, position, 3) === 'TAG') {
      position += 128;
      break;
    }
    if (data[position] !== 0xff || (data[position + 1] & 0xe0) !== 0xe0) return null;
    const versionBits = (data[position + 1] >> 3) & 0x3;
    const layerBits = (data[position + 1] >> 1) & 0x3;
    if (versionBits === 1 || layerBits === 0) return null;
    const bitrateIndex = data[position + 2] >> 4;
    const sampleIndex = (data[position + 2] >> 2) & 0x3;
    const padding = (data[position + 2] >> 1) & 0x1;
    if (bitrateIndex === 0 || bitrateIndex === 15 || sampleIndex === 3) return null;
    const version = versionBits === 3 ? 0 : versionBits === 2 ? 1 : 2;
    const bitrate = version === 0 || layerBits !== 1 ? bitratesV1[bitrateIndex] : bitratesV2[bitrateIndex];
    const sampleRate = sampleRates[version][sampleIndex];
    if (!bitrate || !sampleRate) return null;
    let frameSamples = 1152;
    let length = Math.floor((144 * bitrate * 1000) / sampleRate) + padding;
    if (layerBits === 1 && version !== 0) {
      frameSamples = 576;
      length = Math.floor((72 * bitrate * 1000) / sampleRate) + padding;
    } else if (layerBits === 2) {
      frameSamples = 1152;
    } else if (layerBits === 3) {
      frameSamples = 384;
      length = (Math.floor((12 * bitrate * 1000) / sampleRate) + padding) * 4;
    }
    if (length <= 4 || length > remaining) return null;
    if (rate && sampleRate !== rate) return null;
    rate = sampleRate;
    samples += frameSamples;
    frames += 1;
    position += length;
  }
  if (!frames || !rate || position !== data.length) return null;
  return Math.floor((samples * 1000) / rate);
}

function findBox(data: Uint8Array, kind: string, start = 0, end = data.length): Uint8Array | null {
  let position = start;
  while (position + 8 <= end) {
    let size = u32be(data, position);
    const name = ascii(data, position + 4, 4);
    let header = 8;
    if (size === 1) {
      if (position + 16 > end) return null;
      size = u32be(data, position + 8) * 0x100000000 + u32be(data, position + 12);
      header = 16;
    }
    if (size < header || position + size > end) return null;
    if (name === kind) return data.subarray(position + header, position + size);
    position += size;
  }
  return null;
}

function m4aDuration(data: Uint8Array): number | null {
  const ftyp = findBox(data, 'ftyp');
  if (!ftyp || ftyp.length < 8) return null;
  const brands = [ascii(ftyp, 0, 4)];
  for (let position = 8; position + 4 <= ftyp.length; position += 4) brands.push(ascii(ftyp, position, 4));
  const audio = brands.some(brand => brand === 'M4A ' || brand === 'M4B ' || brand === 'M4A' || brand === 'M4B' || brand === 'm4a ' || brand === 'm4b ');
  if (!audio) return null;
  const moov = findBox(data, 'moov');
  if (!moov) return null;
  let position = 0;
  while (position + 8 <= moov.length) {
    const size = u32be(moov, position);
    const kind = ascii(moov, position + 4, 4);
    if (size < 8 || position + size > moov.length) return null;
    if (kind === 'trak') {
      const mdia = findBox(moov, 'mdia', position + 8, position + size);
      if (mdia) {
        const hdlr = findBox(mdia, 'hdlr');
        const mdhd = findBox(mdia, 'mdhd');
        if (hdlr && mdhd && ascii(hdlr, 8, 4) === 'soun' && mdhd.length >= 20 && mdhd[0] === 0) {
          const timescale = u32be(mdhd, 12);
          const duration = u32be(mdhd, 16);
          if (timescale && duration) return Math.floor((duration * 1000) / timescale);
        }
      }
    }
    position += size;
  }
  return null;
}

export function probeSpeechSample(data: Uint8Array): SampleCheck {
  const bytes = data.length;
  if (bytes === 0) return { ok: false, code: 'speech_clone_sample_required' };
  if (bytes > SAMPLE_MAX_BYTES) return { ok: false, code: 'speech_clone_sample_too_large' };
  let format: 'mp3' | 'm4a' | 'wav' | null = null;
  let duration: number | null = null;
  if (bytes >= 12 && ascii(data, 0, 4) === 'RIFF' && ascii(data, 8, 4) === 'WAVE') {
    format = 'wav';
    duration = wavDuration(data);
  } else if (bytes >= 8 && (ascii(data, 0, 3) === 'ID3' || (data[0] === 0xff && (data[1] & 0xe0) === 0xe0))) {
    format = 'mp3';
    duration = mp3Duration(data);
  } else if (bytes >= 12 && ascii(data, 4, 4) === 'ftyp') {
    format = 'm4a';
    duration = m4aDuration(data);
  }
  if (!format || duration === null) return { ok: false, code: 'speech_clone_sample_format_invalid' };
  if (duration < SAMPLE_MIN_MS) return { ok: false, code: 'speech_clone_sample_too_short' };
  if (duration > SAMPLE_MAX_MS) return { ok: false, code: 'speech_clone_sample_too_long' };
  return { ok: true, sample: { format, durationMs: duration, bytes } };
}
