package voice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// volcTTSMock 按官方双向 TTS 的时序应答：先确认连接，再确认会话，最后才返回音频。
type volcTTSMock struct {
	sendAudio bool
	delayAck  time.Duration

	mu               sync.Mutex
	ackSent          bool
	sessionBeforeAck bool
	taskPayloads     []string
}

func (m *volcTTSMock) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.BinaryMessage {
			continue
		}
		frame, err := DecodeVolcTtsFrame(data)
		if err != nil {
			continue
		}
		switch frame.Event {
		case TTSEventStartConnection:
			time.Sleep(m.delayAck)
			m.mu.Lock()
			m.ackSent = true
			m.mu.Unlock()
			_ = conn.WriteMessage(websocket.BinaryMessage, volcServerFrame(TTSEventConnectionAck, "", []byte("{\"connection_id\":\"conn-1\"}")))
		case TTSEventStartSession:
			m.mu.Lock()
			if !m.ackSent {
				m.sessionBeforeAck = true
			}
			m.mu.Unlock()
			_ = conn.WriteMessage(websocket.BinaryMessage, volcServerFrame(TTSEventSessionStarted, "sid", []byte("{}")))
		case TTSEventTaskRequest:
			m.mu.Lock()
			m.taskPayloads = append(m.taskPayloads, string(frame.Payload))
			m.mu.Unlock()
			if m.sendAudio {
				_ = conn.WriteMessage(websocket.BinaryMessage, volcServerFrame(TTSEventTTSResponse, "sid", []byte("ID3-mp3-audio")))
			}
		case TTSEventFinishSession:
			_ = conn.WriteMessage(websocket.BinaryMessage, volcServerFrame(TTSEventSessionFinished, "sid", []byte("{}")))
			return
		}
	}
}

// volcServerFrame 模拟服务端帧：连接事件带 connection id，会话事件带 session id。
func volcServerFrame(event int32, sessionID string, payload []byte) []byte {
	parts := [][]byte{volcHeader(VolcFullServer, FlagWithEvent, SerJSON, 0)}
	var ev [4]byte
	binary.BigEndian.PutUint32(ev[:], uint32(event))
	parts = append(parts, ev[:])
	if !ttsConnectionEvents[event] {
		parts = append(parts, volcLen(sessionID), []byte(sessionID))
	} else if event == TTSEventConnectionAck {
		parts = append(parts, volcLen("conn-1"), []byte("conn-1"))
	}
	parts = append(parts, volcLen(string(payload)), payload)
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func volcLen(s string) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(len(s)))
	return b[:]
}

func dialMock(t *testing.T, mock *volcTTSMock) (*websocket.Conn, *volcTTSMock) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(mock.handler))
	t.Cleanup(ts.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, mock
}

func taskText(t *testing.T, payload string) string {
	t.Helper()
	var m struct {
		ReqParams struct {
			Text string `json:"text"`
		} `json:"req_params"`
		Text *string `json:"text"`
	}
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		t.Fatalf("task payload %s: %v", payload, err)
	}
	if m.Text != nil {
		t.Fatalf("task payload must not use top-level text: %s", payload)
	}
	return m.ReqParams.Text
}

func TestSynthesizeVolcWaitsForReadyAndUsesReqParamsText(t *testing.T) {
	mock := &volcTTSMock{sendAudio: true, delayAck: 200 * time.Millisecond}
	conn, _ := dialMock(t, mock)
	audio, mode, err := synthesizeVolc(context.Background(), conn, HTTPSynthInput{Text: "你好", Voice: "zh_female_vv_uranus_bigtts"})
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeConvert || string(audio) != "ID3-mp3-audio" {
		t.Fatalf("mode %s audio %q", mode, audio)
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.sessionBeforeAck {
		t.Fatal("StartSession was sent before the connection ack")
	}
	if len(mock.taskPayloads) != 1 || taskText(t, mock.taskPayloads[0]) != "你好" {
		t.Fatalf("task payloads %v", mock.taskPayloads)
	}
}

func TestSynthesizeVolcWithoutAudioIsAnError(t *testing.T) {
	conn, _ := dialMock(t, &volcTTSMock{})
	audio, _, err := synthesizeVolc(context.Background(), conn, HTTPSynthInput{Text: "你好"})
	if err != nil || len(audio) != 0 {
		t.Fatalf("audio %q err %v", audio, err)
	}
	if _, _, err := ttsWithAudio(audio, ModeConvert, nil); err == nil {
		t.Fatal("a finished session without audio must be reported as a failure")
	}
	if _, _, err := ttsWithAudio([]byte("mp3"), ModeConvert, nil); err != nil {
		t.Fatal(err)
	}
}

func TestBridgeTTSWaitsForSessionAndUsesReqParamsText(t *testing.T) {
	mock := &volcTTSMock{sendAudio: true, delayAck: 200 * time.Millisecond}
	upstream, _ := dialMock(t, mock)

	// 模拟 Eva 客户端：服务端只负责升级连接，读取和写入都由测试自己控制。
	serverConn := make(chan *websocket.Conn, 1)
	clientServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			serverConn <- conn
		}
	}))
	t.Cleanup(clientServer.Close)
	clientConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(clientServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clientConn.Close() })
	bridgeConn := <-serverConn
	t.Cleanup(func() { bridgeConn.Close() })

	var audio []byte
	ended := make(chan struct{})
	go func() {
		for {
			mt, data, err := clientConn.ReadMessage()
			if err != nil {
				return
			}
			if mt == websocket.BinaryMessage {
				audio = append(audio, data...)
			} else if IsGatewayTTSEnd(data) {
				close(ended)
				return
			}
		}
	}()
	go func() {
		_ = clientConn.WriteMessage(websocket.TextMessage, []byte("{\"namespace\":\"BidirectionalTTS\",\"user\":{},\"req_params\":{}}"))
		_ = clientConn.WriteMessage(websocket.TextMessage, []byte("你好"))
		_ = clientConn.WriteMessage(websocket.TextMessage, []byte("{\"type\":\"end\"}"))
	}()

	out := bridgeTTS(bridgeConn, upstream, &Result{}, nil)
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatalf("client did not receive the end signal: %+v", out)
	}
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	if string(audio) != "ID3-mp3-audio" {
		t.Fatalf("client audio %q result %+v", audio, out)
	}
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.sessionBeforeAck {
		t.Fatal("StartSession was sent before the connection ack")
	}
	if len(mock.taskPayloads) != 1 || taskText(t, mock.taskPayloads[0]) != "你好" {
		t.Fatalf("task payloads %v", mock.taskPayloads)
	}
}
