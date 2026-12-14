package voice

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// ModeDirect / ModeConvert describe how TokenFlux talks to the voice upstream.
const (
	ModeDirect  = "direct"
	ModeConvert = "convert"
)

// KindASR / KindTTS select the voice path.
const (
	KindASR = "asr"
	KindTTS = "tts"
)

// UpstreamDialect classifies the upstream wire protocol.
func UpstreamDialect(url string) string {
	if IsOfficialVolcURL(url) {
		return "volcengine"
	}
	return "gateway"
}

// ConversionMode returns direct or convert for Eva-facing gateway dialect clients.
func ConversionMode(upstreamURL string) string {
	if IsOfficialVolcURL(upstreamURL) {
		return ModeConvert
	}
	return ModeDirect
}

// GatewayAsrLastPackage is Eva's end signal.
func GatewayAsrLastPackage() []byte {
	return []byte(`{"is_last_package":1}`)
}

// GatewayTTSEnd is Eva's TTS end signal.
func GatewayTTSEnd() []byte {
	return []byte(`{"type":"end"}`)
}

// IsGatewayASREnd reports whether a text frame ends ASR.
func IsGatewayASREnd(text []byte) bool {
	var m struct {
		IsLastPackage int `json:"is_last_package"`
	}
	if json.Unmarshal(text, &m) != nil {
		return false
	}
	return m.IsLastPackage == 1
}

// IsGatewayTTSEnd reports whether a text frame ends TTS.
func IsGatewayTTSEnd(text []byte) bool {
	var m struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(text, &m) != nil {
		return false
	}
	return m.Type == "end"
}

// IsGatewayTTSSession reports BidirectionalTTS session JSON.
func IsGatewayTTSSession(text []byte) bool {
	var m struct {
		Namespace string `json:"namespace"`
	}
	if json.Unmarshal(text, &m) != nil {
		return false
	}
	return m.Namespace == "BidirectionalTTS"
}

// GatewayASRFromVolc turns an official ASR decode into Eva dialect JSON text.
func GatewayASRFromVolc(frame *VolcAsrDecoded) ([]byte, error) {
	if frame == nil {
		return nil, fmt.Errorf("nil frame")
	}
	out := map[string]any{
		"code":            0,
		"is_last_package": boolToInt(frame.Last),
	}
	if frame.Type == VolcError {
		out["code"] = frame.ErrorCode
		out["payload_msg"] = map[string]any{"error": fmt.Sprintf("volc asr error %d", frame.ErrorCode)}
		out["is_last_package"] = 1
		return json.Marshal(out)
	}
	if frame.RawJSON != nil {
		var payload any
		if json.Unmarshal(frame.RawJSON, &payload) == nil {
			out["payload_msg"] = payload
			out["payload_size"] = len(frame.RawJSON)
		}
	}
	return json.Marshal(out)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// GatewayTTSAudioBinary returns raw audio bytes for Eva (preferred binary path).
func GatewayTTSAudioBinary(audio []byte) []byte {
	return audio
}

// GatewayTTSAudioJSON wraps audio as Eva-compatible base64 JSON.
func GatewayTTSAudioJSON(audio []byte) []byte {
	b, _ := json.Marshal(map[string]any{
		"data": base64.StdEncoding.EncodeToString(audio),
	})
	return b
}

// GatewayTTSEndJSON is the terminal text frame Eva accepts.
func GatewayTTSEndJSON() []byte {
	b, _ := json.Marshal(map[string]any{"type": "end", "code": 20000000})
	return b
}

// VolcASRConfigPayload builds the official ASR full-client JSON.
func VolcASRConfigPayload(gatewayConfig []byte) ([]byte, error) {
	var src map[string]any
	if err := json.Unmarshal(gatewayConfig, &src); err != nil {
		return nil, err
	}
	audio, _ := src["audio"].(map[string]any)
	rate := 16000
	bits := 16
	channel := 1
	if audio != nil {
		if v, ok := asInt(audio["sample_rate"]); ok {
			rate = v
		}
		if v, ok := asInt(audio["bits"]); ok {
			bits = v
		}
		if v, ok := asInt(audio["channel"]); ok {
			channel = v
		}
	}
	out := map[string]any{
		"user": map[string]any{"uid": "eva-voice"},
		"audio": map[string]any{
			"format": "pcm", "codec": "raw", "rate": rate, "bits": bits, "channel": channel,
		},
		"request": map[string]any{"model_name": "bigmodel", "enable_itn": true, "enable_punc": true},
	}
	return json.Marshal(out)
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

// TTS session event numbers used by Doubao bidirectional TTS.
const (
	TTSEventStartConnection  = 1
	TTSEventFinishConnection = 2
	TTSEventStartSession     = 100
	TTSEventFinishSession    = 102
	TTSEventTaskRequest      = 200
	TTSEventTTSResponse      = 352
	TTSEventSessionFinished  = 152
	TTSEventTTSEnded         = 153
	// 服务端确认连接和会话已建立的事件，发出下一帧之前必须等到它们。
	TTSEventConnectionAck  = 50
	TTSEventSessionStarted = 150
)
