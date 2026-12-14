package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type HTTPSynthInput struct {
	UpstreamURL string
	UpstreamKey string
	ResourceID  string
	Text        string
	Voice       string
	RequestID   string
}

type HTTPTranscribeInput struct {
	UpstreamURL string
	UpstreamKey string
	ResourceID  string
	PCM         []byte
	RequestID   string
}

// SynthesizeHTTP runs one-shot TTS over WebSocket and returns audio bytes plus conversion mode.
func SynthesizeHTTP(ctx context.Context, in HTTPSynthInput) (audio []byte, mode string, err error) {
	mode = ConversionMode(in.UpstreamURL)
	header := http.Header{}
	if mode == ModeDirect {
		if in.UpstreamKey != "" {
			header.Set("X-Api-Key", in.UpstreamKey)
		}
	} else {
		resource := in.ResourceID
		if resource == "" {
			resource = "seed-tts-2.0"
		}
		header.Set("X-Api-Resource-Id", resource)
		header.Set("X-Api-Key", in.UpstreamKey)
		header.Set("X-Api-Request-Id", in.RequestID)
		header.Set("X-Api-Connect-Id", uuid.NewString())
	}
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, _, err := dialer.DialContext(ctx, in.UpstreamURL, header)
	if err != nil {
		return nil, mode, err
	}
	defer conn.Close()
	// 请求取消时关闭连接，让阻塞中的 ReadMessage 立刻返回。
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-stopWatch:
		}
	}()

	if mode == ModeDirect {
		audio, mode, err = synthesizeGateway(ctx, conn, in)
	} else {
		audio, mode, err = synthesizeVolc(ctx, conn, in)
	}
	return ttsWithAudio(audio, mode, err)
}

// ttsWithAudio 把「会话正常结束但没有音频」算作失败，否则 /v1/audio/speech 会返回 200 和空正文。
func ttsWithAudio(audio []byte, mode string, err error) ([]byte, string, error) {
	if err != nil {
		return nil, mode, err
	}
	if len(audio) == 0 {
		return nil, mode, errors.New("tts session finished without audio")
	}
	return audio, mode, nil
}

func synthesizeGateway(ctx context.Context, conn *websocket.Conn, in HTTPSynthInput) ([]byte, string, error) {
	voiceName := in.Voice
	if voiceName == "" {
		voiceName = "zh_female_vv_uranus_bigtts"
	}
	session, _ := json.Marshal(map[string]any{
		"user":      map[string]any{"uid": "tokenflux"},
		"namespace": "BidirectionalTTS",
		"req_params": map[string]any{
			"speaker": voiceName,
			"audio_params": map[string]any{
				"format": "mp3", "sample_rate": 24000, "enable_timestamp": true,
			},
		},
	})
	if err := conn.WriteMessage(websocket.TextMessage, session); err != nil {
		return nil, ModeDirect, err
	}
	for _, r := range []rune(in.Text) {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(string(r))); err != nil {
			return nil, ModeDirect, err
		}
	}
	if err := conn.WriteMessage(websocket.TextMessage, GatewayTTSEnd()); err != nil {
		return nil, ModeDirect, err
	}
	var audio []byte
	for {
		select {
		case <-ctx.Done():
			return audio, ModeDirect, ctx.Err()
		default:
		}
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if len(audio) > 0 {
				return audio, ModeDirect, nil
			}
			return nil, ModeDirect, err
		}
		if mt == websocket.BinaryMessage {
			audio = append(audio, data...)
			continue
		}
		var resp struct {
			Type          any     `json:"type"`
			Data          *string `json:"data"`
			IsLastPackage bool    `json:"is_last_package"`
			Code          int     `json:"code"`
			Event         int     `json:"event"`
		}
		_ = json.Unmarshal(data, &resp)
		if resp.Data != nil && *resp.Data != "" {
			// ignore decode errors; client may send non-audio JSON
		}
		if IsGatewayTTSEnd(data) || resp.IsLastPackage || resp.Code == 20000000 || resp.Event == TTSEventSessionFinished {
			return audio, ModeDirect, nil
		}
	}
}

// volcReadyTimeout 是等待服务端确认连接或会话的上限。
const volcReadyTimeout = 10 * time.Second

// volcTaskText 是任务帧的正文。官方协议要求文本放在 req_params.text，
// 写成顶层 {"text": ...} 时会话会正常结束但不返回任何音频。
func volcTaskText(text string) []byte {
	b, _ := json.Marshal(map[string]any{"req_params": map[string]any{"text": text}})
	return b
}

// waitVolcEvent 读到指定事件为止。连接确认（50）和会话开始（150）之前发后续帧会被服务端丢弃。
func waitVolcEvent(conn *websocket.Conn, want int32) error {
	_ = conn.SetReadDeadline(time.Now().Add(volcReadyTimeout))
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if mt != websocket.BinaryMessage {
			continue
		}
		frame, err := DecodeVolcTtsFrame(data)
		if err != nil {
			continue
		}
		if frame.Type == VolcError {
			return fmt.Errorf("volc tts error %d", frame.ErrorCode)
		}
		if frame.Event == want {
			return nil
		}
	}
}

func synthesizeVolc(ctx context.Context, conn *websocket.Conn, in HTTPSynthInput) ([]byte, string, error) {
	sessionID := uuid.NewString()
	if err := conn.WriteMessage(websocket.BinaryMessage, EncodeVolcTtsEvent(TTSEventStartConnection, "", []byte(`{}`))); err != nil {
		return nil, ModeConvert, err
	}
	if err := waitVolcEvent(conn, TTSEventConnectionAck); err != nil {
		return nil, ModeConvert, fmt.Errorf("volc tts connection not ready: %w", err)
	}
	voiceName := in.Voice
	if voiceName == "" {
		voiceName = "zh_female_vv_uranus_bigtts"
	}
	startPayload, _ := json.Marshal(map[string]any{
		"user":      map[string]any{"uid": "tokenflux"},
		"namespace": "BidirectionalTTS",
		"req_params": map[string]any{
			"speaker":      voiceName,
			"audio_params": map[string]any{"format": "mp3", "sample_rate": 24000},
		},
	})
	if err := conn.WriteMessage(websocket.BinaryMessage, EncodeVolcTtsEvent(TTSEventStartSession, sessionID, startPayload)); err != nil {
		return nil, ModeConvert, err
	}
	if err := waitVolcEvent(conn, TTSEventSessionStarted); err != nil {
		return nil, ModeConvert, fmt.Errorf("volc tts session not ready: %w", err)
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, EncodeVolcTtsEvent(TTSEventTaskRequest, sessionID, volcTaskText(in.Text))); err != nil {
		return nil, ModeConvert, err
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, EncodeVolcTtsEvent(TTSEventFinishSession, sessionID, []byte(`{}`))); err != nil {
		return nil, ModeConvert, err
	}
	_ = conn.SetReadDeadline(time.Time{})
	var audio []byte
	for {
		select {
		case <-ctx.Done():
			return audio, ModeConvert, ctx.Err()
		default:
		}
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if len(audio) > 0 {
				return audio, ModeConvert, nil
			}
			return nil, ModeConvert, err
		}
		if mt != websocket.BinaryMessage {
			continue
		}
		frame, err := DecodeVolcTtsFrame(data)
		if err != nil {
			continue
		}
		if frame.Type == VolcError {
			return nil, ModeConvert, fmt.Errorf("volc tts error %d", frame.ErrorCode)
		}
		if frame.Event == TTSEventTTSResponse && len(frame.Payload) > 0 {
			audio = append(audio, frame.Payload...)
		}
		if frame.Event == TTSEventSessionFinished || frame.Event == TTSEventTTSEnded {
			return audio, ModeConvert, nil
		}
	}
}

// TranscribeHTTP runs one-shot ASR over WebSocket.
func TranscribeHTTP(ctx context.Context, in HTTPTranscribeInput) (text string, mode string, err error) {
	mode = ConversionMode(in.UpstreamURL)
	header := http.Header{}
	if mode == ModeDirect {
		if in.UpstreamKey != "" {
			header.Set("X-Api-Key", in.UpstreamKey)
		}
	} else {
		resource := in.ResourceID
		if resource == "" {
			resource = "volc.seedasr.sauc.duration"
		}
		header.Set("X-Api-Resource-Id", resource)
		header.Set("X-Api-Key", in.UpstreamKey)
		header.Set("X-Api-Request-Id", in.RequestID)
		header.Set("X-Api-Connect-Id", uuid.NewString())
	}
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, _, err := dialer.DialContext(ctx, in.UpstreamURL, header)
	if err != nil {
		return "", mode, err
	}
	defer conn.Close()

	if mode == ModeDirect {
		return transcribeGateway(ctx, conn, in.PCM)
	}
	return transcribeVolc(ctx, conn, in.PCM)
}

func transcribeGateway(ctx context.Context, conn *websocket.Conn, pcm []byte) (string, string, error) {
	if err := conn.WriteMessage(websocket.TextMessage, GatewayAsrConfig()); err != nil {
		return "", ModeDirect, err
	}
	seq := int32(1)
	const segment = 6400 // 200ms @ 16k 16bit mono
	for start := 0; start < len(pcm); start += segment {
		end := start + segment
		if end > len(pcm) {
			end = len(pcm)
		}
		seq++
		frame, err := EncodeGatewayAudioFrame(seq, pcm[start:end])
		if err != nil {
			return "", ModeDirect, err
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			return "", ModeDirect, err
		}
	}
	if err := conn.WriteMessage(websocket.TextMessage, GatewayAsrLastPackage()); err != nil {
		return "", ModeDirect, err
	}
	var last string
	for {
		select {
		case <-ctx.Done():
			return last, ModeDirect, ctx.Err()
		default:
		}
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if last != "" {
				return last, ModeDirect, nil
			}
			return "", ModeDirect, err
		}
		if mt != websocket.TextMessage {
			continue
		}
		var resp struct {
			IsLastPackage bool            `json:"is_last_package"`
			Code          int             `json:"code"`
			PayloadMsg    json.RawMessage `json:"payload_msg"`
		}
		_ = json.Unmarshal(data, &resp)
		if len(resp.PayloadMsg) > 0 {
			var payload struct {
				Result struct {
					Text string `json:"text"`
				} `json:"result"`
			}
			if json.Unmarshal(resp.PayloadMsg, &payload) == nil && payload.Result.Text != "" {
				last = payload.Result.Text
			}
		}
		if resp.IsLastPackage || resp.Code != 0 {
			return last, ModeDirect, nil
		}
	}
}

func transcribeVolc(ctx context.Context, conn *websocket.Conn, pcm []byte) (string, string, error) {
	cfg, err := VolcASRConfigPayload(GatewayAsrConfig())
	if err != nil {
		return "", ModeConvert, err
	}
	seq := int32(1)
	frame, err := EncodeVolcAsrFrame(VolcFullClient, FlagPosSeq, seq, cfg)
	if err != nil {
		return "", ModeConvert, err
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		return "", ModeConvert, err
	}
	const segment = 6400
	for start := 0; start < len(pcm); start += segment {
		end := start + segment
		if end > len(pcm) {
			end = len(pcm)
		}
		seq++
		frame, err = EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagPosSeq, seq, pcm[start:end])
		if err != nil {
			return "", ModeConvert, err
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			return "", ModeConvert, err
		}
	}
	seq++
	endFrame, err := EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagNegSeq, -seq, nil)
	if err != nil {
		return "", ModeConvert, err
	}
	if err := conn.WriteMessage(websocket.BinaryMessage, endFrame); err != nil {
		return "", ModeConvert, err
	}
	var last string
	for {
		select {
		case <-ctx.Done():
			return last, ModeConvert, ctx.Err()
		default:
		}
		mt, data, err := conn.ReadMessage()
		if err != nil {
			if last != "" {
				return last, ModeConvert, nil
			}
			return "", ModeConvert, err
		}
		if mt != websocket.BinaryMessage {
			continue
		}
		decoded, err := DecodeVolcAsrFrame(data)
		if err != nil {
			continue
		}
		if decoded.Type == VolcError {
			return "", ModeConvert, fmt.Errorf("volc asr error %d", decoded.ErrorCode)
		}
		if m, ok := decoded.Payload.(map[string]any); ok {
			if result, ok := m["result"].(map[string]any); ok {
				if text, ok := result["text"].(string); ok && text != "" {
					last = text
				}
			}
		}
		if decoded.Last {
			return last, ModeConvert, nil
		}
	}
}

// Silence unused.
var _ = strings.Contains
