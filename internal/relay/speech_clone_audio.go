package relay

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// Voice-clone sample probing (design §4.2). This file is pure content
// recognition and duration parsing: it never touches SQL, HTTP or the
// filesystem. The browser mirrors the same format/size/duration bounds for
// presentation only; the server stays authoritative.

const (
	speechCloneSampleMaxBytes = 20000000
	speechCloneSampleMinMS    = 10000
	speechCloneSampleMaxMS    = 300000
	speechCloneDemoTextMax    = 10000
	speechCloneDisplayMax     = 64
)

type speechCloneSample struct {
	Format     string
	DurationMS int64
	Bytes      int64
	SHA256     string
}

// speechCloneSampleError is the product code for a rejected sample, or "" when
// the bytes are an acceptable MP3/M4A/WAV within the frozen bounds.
func speechCloneSampleError(data []byte) (speechCloneSample, string) {
	sample := speechCloneSample{Bytes: int64(len(data))}
	if len(data) == 0 {
		return sample, "speech_clone_sample_required"
	}
	if len(data) > speechCloneSampleMaxBytes {
		return sample, "speech_clone_sample_too_large"
	}
	format, duration, ok := speechCloneProbe(data)
	if !ok {
		return sample, "speech_clone_sample_format_invalid"
	}
	sample.Format = format
	sample.DurationMS = duration
	switch {
	case duration < speechCloneSampleMinMS:
		return sample, "speech_clone_sample_too_short"
	case duration > speechCloneSampleMaxMS:
		return sample, "speech_clone_sample_too_long"
	}
	return sample, ""
}

// speechCloneProbe identifies the container by content and returns the real
// duration in milliseconds. A false result means the bytes are not a supported,
// structurally valid sample; extension and MIME are never consulted.
func speechCloneProbe(data []byte) (string, int64, bool) {
	switch {
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WAVE")):
		duration, ok := wavDuration(data)
		return "wav", duration, ok
	case len(data) >= 8 && (bytes.HasPrefix(data, []byte("ID3")) || isMPEGSync(data[0], data[1])):
		duration, ok := mp3Duration(data)
		return "mp3", duration, ok
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		duration, ok := m4aDuration(data)
		return "m4a", duration, ok
	}
	return "", 0, false
}

// wavDuration validates the RIFF/WAVE chunk list and computes duration from the
// declared byte rate. Uncompressed PCM and IEEE float are accepted; compressed
// or malformed containers are rejected rather than estimated.
func wavDuration(data []byte) (int64, bool) {
	if len(data) < 12 {
		return 0, false
	}
	position := 12
	var byteRate, dataBytes, format uint32
	var sampleRate, blockAlign, bitsPerSample uint16
	foundFormat, foundData := false, false
	for position+8 <= len(data) {
		id := data[position : position+4]
		size := binary.LittleEndian.Uint32(data[position+4 : position+8])
		position += 8
		if uint64(size) > uint64(len(data)-position) {
			return 0, false
		}
		body := data[position : position+int(size)]
		switch string(id) {
		case "fmt ":
			if len(body) < 16 || foundFormat {
				return 0, false
			}
			format = uint32(binary.LittleEndian.Uint16(body[0:2]))
			sampleRate = binary.LittleEndian.Uint16(body[4:6])
			byteRate = binary.LittleEndian.Uint32(body[8:12])
			blockAlign = binary.LittleEndian.Uint16(body[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(body[14:16])
			foundFormat = true
		case "data":
			if foundData {
				return 0, false
			}
			dataBytes = size
			foundData = true
		}
		position += int(size)
		if size%2 == 1 {
			position++
		}
	}
	if !foundFormat || !foundData || dataBytes == 0 || sampleRate == 0 || byteRate == 0 || blockAlign == 0 || bitsPerSample == 0 {
		return 0, false
	}
	if format != 1 && format != 3 {
		return 0, false
	}
	return int64(dataBytes) * 1000 / int64(byteRate), true
}

// isMPEGSync reports an MPEG audio frame sync: eleven set bits.
func isMPEGSync(first, second byte) bool {
	return first == 0xff && second&0xe0 == 0xe0
}

var (
	mpegBitratesV1L3 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpegBitratesV2L3 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mpegSampleRates  = [3][3]int{{44100, 48000, 32000}, {22050, 24000, 16000}, {11025, 12000, 8000}}
)

// mp3Duration walks every MPEG frame and sums its sample count. CBR and VBR are
// both handled because each frame's own header is read; no bitrate estimate or
// file-size arithmetic is used. Non-frame bytes before the first header are only
// tolerated as an ID3v2 tag, and only a trailing ID3v1 tag is ignored.
func mp3Duration(data []byte) (int64, bool) {
	position := 0
	if bytes.HasPrefix(data, []byte("ID3")) {
		if len(data) < 10 {
			return 0, false
		}
		size := int(data[6])<<21 | int(data[7])<<14 | int(data[8])<<7 | int(data[9])
		position = 10 + size
		if position > len(data) {
			return 0, false
		}
	}
	// Skip any zero padding between an ID3 tag and the first frame only.
	for position < len(data) && data[position] == 0 {
		position++
	}
	var samples int64
	var sampleRate int
	frames := 0
	for position+4 <= len(data) {
		remaining := data[position:]
		if len(remaining) >= 128 && bytes.Equal(remaining[:3], []byte("TAG")) && len(remaining) == 128 {
			position += 128
			break
		}
		if !isMPEGSync(remaining[0], remaining[1]) {
			return 0, false
		}
		frameLength, frameSamples, rate, ok := mpegFrame(remaining)
		if !ok || frameLength > len(remaining) {
			return 0, false
		}
		if sampleRate != 0 && rate != sampleRate {
			return 0, false
		}
		sampleRate = rate
		samples += int64(frameSamples)
		frames++
		position += frameLength
	}
	if frames == 0 || sampleRate == 0 || position != len(data) {
		return 0, false
	}
	return samples * 1000 / int64(sampleRate), true
}

// mpegFrame decodes one frame header and returns its total byte length, sample
// count and sample rate.
func mpegFrame(frame []byte) (int, int, int, bool) {
	if len(frame) < 4 || !isMPEGSync(frame[0], frame[1]) {
		return 0, 0, 0, false
	}
	versionBits := (frame[1] >> 3) & 0x3 // 0=2.5, 2=2, 3=1
	layerBits := (frame[1] >> 1) & 0x3   // 1=III, 2=II, 3=I
	if versionBits == 1 || layerBits == 0 {
		return 0, 0, 0, false
	}
	bitrateIndex := int(frame[2] >> 4)
	sampleIndex := int((frame[2] >> 2) & 0x3)
	padding := int((frame[2] >> 1) & 0x1)
	if bitrateIndex == 0 || bitrateIndex == 15 || sampleIndex == 3 {
		return 0, 0, 0, false
	}
	version := 0 // 0 = MPEG 1, 1 = MPEG 2, 2 = MPEG 2.5
	switch versionBits {
	case 3:
		version = 0
	case 2:
		version = 1
	case 0:
		version = 2
	}
	sampleRate := mpegSampleRates[version][sampleIndex]
	bitrate := 0
	switch layerBits {
	case 1: // Layer III
		if version == 0 {
			bitrate = mpegBitratesV1L3[bitrateIndex]
		} else {
			bitrate = mpegBitratesV2L3[bitrateIndex]
		}
	case 2: // Layer II
		bitrate = mpegBitratesV1L3[bitrateIndex]
	case 3: // Layer I
		bitrate = mpegBitratesV1L3[bitrateIndex]
	}
	if bitrate == 0 || sampleRate == 0 {
		return 0, 0, 0, false
	}
	samples := 1152
	length := 144*bitrate*1000/sampleRate + padding
	switch layerBits {
	case 1:
		if version != 0 {
			samples = 576
			length = 72*bitrate*1000/sampleRate + padding
		}
	case 2:
		samples = 1152
	case 3:
		samples = 384
		length = (12*bitrate*1000/sampleRate + padding) * 4
	}
	if length <= 4 {
		return 0, 0, 0, false
	}
	return length, samples, sampleRate, true
}

// m4aDuration validates the ISO base media file format and requires one audio
// track. It reads the movie timescale and duration from the first sound track's
// mdhd; a video-only MP4 (isom/mp41/mp42 brands) is rejected because the
// provider sample must be an audio container.
func m4aDuration(data []byte) (int64, bool) {
	brands, ok := m4aBrands(data)
	if !ok || !brands {
		return 0, false
	}
	moov, ok := findBox(data, "moov")
	if !ok {
		return 0, false
	}
	position := 0
	for position+8 <= len(moov) {
		size := int(binary.BigEndian.Uint32(moov[position : position+4]))
		kind := string(moov[position+4 : position+8])
		header := 8
		if size == 1 {
			if position+16 > len(moov) {
				return 0, false
			}
			size = int(binary.BigEndian.Uint64(moov[position+8 : position+16]))
			header = 16
		}
		if size < header || position+size > len(moov) {
			return 0, false
		}
		if kind == "trak" {
			if duration, ok := m4aTrackDuration(moov[position+header : position+size]); ok {
				return duration, true
			}
		}
		position += size
	}
	return 0, false
}

// m4aBrands reports whether the ftyp major or compatible brands identify an
// audio container (M4A/M4B family). Plain MP4 video brands are rejected.
func m4aBrands(data []byte) (bool, bool) {
	ftyp, ok := findBox(data, "ftyp")
	if !ok || len(ftyp) < 8 {
		return false, false
	}
	major := string(ftyp[0:4])
	allowed := func(brand string) bool {
		switch brand {
		case "M4A ", "M4B ", "M4A", "M4B", "m4a ", "m4b ":
			return true
		}
		return false
	}
	if allowed(major) {
		return true, true
	}
	for position := 8; position+4 <= len(ftyp); position += 4 {
		if allowed(string(ftyp[position : position+4])) {
			return true, true
		}
	}
	return false, true
}

// m4aTrackDuration inspects one trak box: it must contain an audio ('soun')
// handler and an mdhd with a positive timescale and duration.
func m4aTrackDuration(trak []byte) (int64, bool) {
	mdia, ok := findBox(trak, "mdia")
	if !ok {
		return 0, false
	}
	hdlr, ok := findBox(mdia, "hdlr")
	if !ok || len(hdlr) < 12 || string(hdlr[8:12]) != "soun" {
		return 0, false
	}
	mdhd, ok := findBox(mdia, "mdhd")
	if !ok {
		return 0, false
	}
	if len(mdhd) < 20 {
		return 0, false
	}
	var timescale, duration uint64
	switch mdhd[0] {
	case 0:
		timescale = uint64(binary.BigEndian.Uint32(mdhd[12:16]))
		duration = uint64(binary.BigEndian.Uint32(mdhd[16:20]))
	case 1:
		if len(mdhd) < 32 {
			return 0, false
		}
		timescale = uint64(binary.BigEndian.Uint32(mdhd[20:24]))
		duration = binary.BigEndian.Uint64(mdhd[24:32])
	default:
		return 0, false
	}
	if timescale == 0 || duration == 0 {
		return 0, false
	}
	return int64(duration * 1000 / timescale), true
}

// findBox returns the body of the first child box with the given type.
func findBox(data []byte, kind string) ([]byte, bool) {
	position := 0
	for position+8 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[position : position+4]))
		name := string(data[position+4 : position+8])
		header := 8
		if size == 1 {
			if position+16 > len(data) {
				return nil, false
			}
			size = int(binary.BigEndian.Uint64(data[position+8 : position+16]))
			header = 16
		}
		if size < header || position+size > len(data) {
			return nil, false
		}
		if name == kind {
			return data[position+header : position+size], true
		}
		position += size
	}
	return nil, false
}

var errSpeechCloneSample = errors.New("speech clone sample invalid")
