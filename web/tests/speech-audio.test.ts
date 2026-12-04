import { describe, expect, it } from 'vitest';
import { SAMPLE_MAX_BYTES, probeSpeechSample } from '../src/shared/speech-audio';

// 与 Go speech_clone_audio.go 同一组边界语料：格式按内容识别，时长按真实容器
// 计算；扩展名与 MIME 不参与判断。

function wav(milliseconds: number): Uint8Array {
  const rate = 8000;
  const dataBytes = (rate * milliseconds) / 1000;
  const bytes = new Uint8Array(44 + dataBytes);
  const view = new DataView(bytes.buffer);
  const ascii = (offset: number, text: string) => {
    for (let index = 0; index < text.length; index += 1) bytes[offset + index] = text.charCodeAt(index);
  };
  ascii(0, 'RIFF');
  view.setUint32(4, 36 + dataBytes, true);
  ascii(8, 'WAVE');
  ascii(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate, true);
  view.setUint16(32, 1, true);
  view.setUint16(34, 8, true);
  ascii(36, 'data');
  view.setUint32(40, dataBytes, true);
  bytes.fill(0x80, 44);
  return bytes;
}

function mp3(milliseconds: number): Uint8Array {
  const frameBytes = 417;
  const frames = Math.ceil((44100 * milliseconds) / 1000 / 1152);
  const bytes = new Uint8Array(frames * frameBytes);
  for (let index = 0; index < frames; index += 1) {
    const offset = index * frameBytes;
    bytes[offset] = 0xff;
    bytes[offset + 1] = 0xfb;
    bytes[offset + 2] = 0x90;
    bytes[offset + 3] = 0x64;
  }
  return bytes;
}

function box(kind: string, body: Uint8Array): Uint8Array {
  const bytes = new Uint8Array(8 + body.length);
  const view = new DataView(bytes.buffer);
  view.setUint32(0, bytes.length, false);
  for (let index = 0; index < 4; index += 1) bytes[4 + index] = kind.charCodeAt(index);
  bytes.set(body, 8);
  return bytes;
}

function concat(...parts: Uint8Array[]): Uint8Array {
  const total = parts.reduce((sum, part) => sum + part.length, 0);
  const bytes = new Uint8Array(total);
  let offset = 0;
  for (const part of parts) {
    bytes.set(part, offset);
    offset += part.length;
  }
  return bytes;
}

function m4a(milliseconds: number): Uint8Array {
  const ftyp = new Uint8Array(16);
  ftyp.set([0x4d, 0x34, 0x41, 0x20], 0);
  ftyp.set([0x4d, 0x34, 0x41, 0x20], 8);
  const mdhd = new Uint8Array(24);
  new DataView(mdhd.buffer).setUint32(12, 1000, false);
  new DataView(mdhd.buffer).setUint32(16, milliseconds, false);
  const hdlr = new Uint8Array(24);
  hdlr.set([0x73, 0x6f, 0x75, 0x6e], 8);
  const mdia = box('mdia', concat(box('mdhd', mdhd), box('hdlr', hdlr)));
  return concat(box('ftyp', ftyp), box('moov', box('trak', mdia)));
}

describe('speech sample probe', () => {
  it('accepts the exact duration and format boundaries', () => {
    for (const [name, bytes] of [
      ['wav 10s', wav(10000)],
      ['wav 300s', wav(300000)],
      ['mp3 10s', mp3(10000)],
      ['m4a 10s', m4a(10000)],
    ] as const) {
      const result = probeSpeechSample(bytes);
      expect(result.ok, name).toBe(true);
      if (result.ok) {
        expect(result.sample.durationMs).toBeGreaterThanOrEqual(10000);
        expect(result.sample.durationMs).toBeLessThanOrEqual(300000);
      }
    }
  });

  it('rejects too short, too long, empty, oversize and non-audio content', () => {
    expect(probeSpeechSample(wav(9999))).toEqual({ ok: false, code: 'speech_clone_sample_too_short' });
    expect(probeSpeechSample(wav(300001))).toEqual({ ok: false, code: 'speech_clone_sample_too_long' });
    expect(probeSpeechSample(new Uint8Array())).toEqual({ ok: false, code: 'speech_clone_sample_required' });
    expect(probeSpeechSample(new Uint8Array(SAMPLE_MAX_BYTES + 1))).toEqual({ ok: false, code: 'speech_clone_sample_too_large' });
    expect(probeSpeechSample(new TextEncoder().encode('definitely not an audio container'))).toEqual({ ok: false, code: 'speech_clone_sample_format_invalid' });
  });

  it('rejects a video-brand MP4 and a truncated WAV', () => {
    const video = concat(box('ftyp', new Uint8Array([0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 0])), box('moov', new Uint8Array(0)));
    expect(probeSpeechSample(video).ok).toBe(false);
    const truncated = wav(10000).slice(0, 40);
    expect(probeSpeechSample(truncated).ok).toBe(false);
  });
});
