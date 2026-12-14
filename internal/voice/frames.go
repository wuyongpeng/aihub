package voice

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// Gateway (Eva) dialect and official Doubao (volcengine) binary frames.

const (
	VolcFullClient      = 0b0001
	VolcAudioOnlyClient = 0b0010
	VolcFullServer      = 0b1001
	VolcAudioOnlyServer = 0b1011
	VolcError           = 0b1111
	FlagPosSeq          = 0b0001
	FlagNegSeq          = 0b0011
	FlagWithEvent       = 0b0100
	SerJSON             = 0b0001
	CompGzip            = 0b0001
)

var ttsConnectionEvents = map[int32]bool{1: true, 2: true, 50: true, 51: true, 52: true}

// EncodeGatewayAudioFrame builds Eva dialect 12-byte-header PCM frame.
func EncodeGatewayAudioFrame(seq int32, audio []byte) ([]byte, error) {
	if seq == 0 {
		return nil, fmt.Errorf("audio sequence must not be 0")
	}
	flags := byte(0x01)
	if seq < 0 {
		flags = 0x03
	}
	frame := make([]byte, 12+len(audio))
	frame[0] = 0x11
	frame[1] = 0x20 | flags
	frame[2] = 0x00
	frame[3] = 0x00
	binary.BigEndian.PutUint32(frame[4:8], uint32(seq))
	binary.BigEndian.PutUint32(frame[8:12], uint32(len(audio)))
	copy(frame[12:], audio)
	return frame, nil
}

// DecodeGatewayAudioFrame extracts sequence and raw PCM from Eva dialect.
func DecodeGatewayAudioFrame(frame []byte) (seq int32, audio []byte, err error) {
	if len(frame) < 12 {
		return 0, nil, fmt.Errorf("gateway audio frame too short")
	}
	seq = int32(binary.BigEndian.Uint32(frame[4:8]))
	size := binary.BigEndian.Uint32(frame[8:12])
	if int(size) > len(frame)-12 {
		return 0, nil, fmt.Errorf("gateway audio frame size overflow")
	}
	return seq, append([]byte(nil), frame[12:12+size]...), nil
}

func gzipBytes(in []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(in); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipBytes(in []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(in))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func volcHeader(msgType, flags, serialization, compression byte) []byte {
	return []byte{0x11, (msgType << 4) | flags, (serialization << 4) | compression, 0x00}
}

// EncodeVolcAsrFrame builds official Doubao ASR frame (4-byte header + seq + gzip payload).
func EncodeVolcAsrFrame(msgType, flags byte, seq int32, payload []byte) ([]byte, error) {
	body, err := gzipBytes(payload)
	if err != nil {
		return nil, err
	}
	ser := byte(0)
	if msgType == VolcFullClient {
		ser = SerJSON
	}
	out := make([]byte, 0, 4+4+4+len(body))
	out = append(out, volcHeader(msgType, flags, ser, CompGzip)...)
	var seqBuf [4]byte
	binary.BigEndian.PutUint32(seqBuf[:], uint32(seq))
	out = append(out, seqBuf[:]...)
	var sizeBuf [4]byte
	binary.BigEndian.PutUint32(sizeBuf[:], uint32(len(body)))
	out = append(out, sizeBuf[:]...)
	out = append(out, body...)
	return out, nil
}

// VolcAsrDecoded is a parsed official ASR response frame.
type VolcAsrDecoded struct {
	Type      byte
	Flags     byte
	Sequence  int32
	ErrorCode uint32
	Payload   any
	Last      bool
	RawJSON   []byte
}

func DecodeVolcAsrFrame(data []byte) (*VolcAsrDecoded, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("volc asr frame too short")
	}
	headerSize := int(data[0]&0x0f) * 4
	msgType := data[1] >> 4
	flags := data[1] & 0x0f
	compression := data[2] & 0x0f
	offset := headerSize
	out := &VolcAsrDecoded{Type: msgType, Flags: flags, Last: flags&0x02 != 0}
	if msgType == VolcError {
		if offset+4 > len(data) {
			return out, nil
		}
		out.ErrorCode = binary.BigEndian.Uint32(data[offset:])
		offset += 4
	} else if flags&0x01 != 0 {
		if offset+4 > len(data) {
			return out, nil
		}
		out.Sequence = int32(binary.BigEndian.Uint32(data[offset:]))
		offset += 4
	}
	if offset+4 > len(data) {
		return out, nil
	}
	size := int(binary.BigEndian.Uint32(data[offset:]))
	offset += 4
	if offset+size > len(data) {
		return nil, fmt.Errorf("volc asr payload overflow")
	}
	payload := data[offset : offset+size]
	if compression == CompGzip && len(payload) > 0 {
		if raw, err := gunzipBytes(payload); err == nil {
			payload = raw
		}
	}
	out.RawJSON = append([]byte(nil), payload...)
	var v any
	if json.Unmarshal(payload, &v) == nil {
		out.Payload = v
	} else {
		out.Payload = string(payload)
	}
	return out, nil
}

// EncodeVolcTtsEvent builds official bidirectional TTS event frame.
func EncodeVolcTtsEvent(event int32, sessionID string, payload []byte) []byte {
	parts := [][]byte{volcHeader(VolcFullClient, FlagWithEvent, SerJSON, 0)}
	var ev [4]byte
	binary.BigEndian.PutUint32(ev[:], uint32(event))
	parts = append(parts, ev[:])
	if !ttsConnectionEvents[event] {
		sid := []byte(sessionID)
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(sid)))
		parts = append(parts, n[:], sid)
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(payload)))
	parts = append(parts, size[:], payload)
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// VolcTtsDecoded is a parsed official TTS frame.
type VolcTtsDecoded struct {
	Type      byte
	Flags     byte
	Event     int32
	ErrorCode uint32
	Payload   []byte
}

func DecodeVolcTtsFrame(data []byte) (*VolcTtsDecoded, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("volc tts frame too short")
	}
	headerSize := int(data[0]&0x0f) * 4
	msgType := data[1] >> 4
	flags := data[1] & 0x0f
	compression := data[2] & 0x0f
	offset := headerSize
	out := &VolcTtsDecoded{Type: msgType, Flags: flags}
	if msgType == VolcError {
		if offset+4 > len(data) {
			return out, nil
		}
		out.ErrorCode = binary.BigEndian.Uint32(data[offset:])
		offset += 4
	}
	if flags&FlagWithEvent != 0 {
		if offset+4 > len(data) {
			return out, nil
		}
		out.Event = int32(binary.BigEndian.Uint32(data[offset:]))
		offset += 4
		if !ttsConnectionEvents[out.Event] {
			if offset+4 > len(data) {
				return out, nil
			}
			sidLen := int(binary.BigEndian.Uint32(data[offset:]))
			offset += 4 + sidLen
		} else if out.Event == 50 || out.Event == 51 || out.Event == 52 {
			if offset+4 <= len(data) {
				cidLen := int(binary.BigEndian.Uint32(data[offset:]))
				offset += 4 + cidLen
			}
		}
	} else if flags&0x01 != 0 && msgType != VolcError {
		offset += 4
	}
	if offset+4 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[offset:]))
		offset += 4
		if offset+size <= len(data) {
			out.Payload = append([]byte(nil), data[offset:offset+size]...)
		}
	}
	if compression == CompGzip && len(out.Payload) > 0 {
		if raw, err := gunzipBytes(out.Payload); err == nil {
			out.Payload = raw
		}
	}
	return out, nil
}

// GatewayAsrConfig is the first JSON text frame Eva sends.
func GatewayAsrConfig() []byte {
	b, _ := json.Marshal(map[string]any{
		"user":  map[string]any{"uid": "eva-voice"},
		"audio": map[string]any{"format": "pcm", "sample_rate": 16000, "bits": 16, "channel": 1, "codec": "raw"},
		"request": map[string]any{"model_name": "bigmodel", "enable_punc": true},
	})
	return b
}

// IsOfficialVolcURL reports whether upstream is Doubao openspeech official endpoint.
func IsOfficialVolcURL(raw string) bool {
	return bytes.Contains([]byte(raw), []byte("openspeech.bytedance.com"))
}
