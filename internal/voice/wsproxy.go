package voice

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// Session describes an authenticated Eva-facing voice WebSocket session.
type Session struct {
	Kind          string // asr | tts
	ClientModel   string
	UpstreamURL   string
	UpstreamKey   string
	ResourceID    string
	AppKey        string
	AccessKey     string
	AuthMode      string // apikey | appToken
	ProviderName  string
	UpstreamModel string
	Log           *slog.Logger
	RequestID     string
}

// Result summarizes one voice session for usage / trace.
type Result struct {
	Mode             string
	ClientProtocol   string
	UpstreamProtocol string
	Provider         string
	UpstreamModel    string
	Error            string
	BytesIn          int64
	BytesOut         int64
}

// ProxyEvaSession upgrades the client connection and bridges to upstream.
func ProxyEvaSession(w http.ResponseWriter, r *http.Request, sess Session) Result {
	log := sess.Log
	if log == nil {
		log = slog.Default()
	}
	mode := ConversionMode(sess.UpstreamURL)
	clientProto := "eva_gateway_" + sess.Kind
	upProto := "gateway_" + sess.Kind
	if mode == ModeConvert {
		upProto = "volcengine_" + sess.Kind
	}
	out := Result{
		Mode: mode, ClientProtocol: clientProto, UpstreamProtocol: upProto,
		Provider: sess.ProviderName, UpstreamModel: sess.UpstreamModel,
	}

	client, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer client.Close()

	header := http.Header{}
	if mode == ModeDirect {
		if sess.UpstreamKey != "" {
			header.Set("X-Api-Key", sess.UpstreamKey)
		}
	} else {
		resource := sess.ResourceID
		if resource == "" {
			resource = sess.UpstreamModel
		}
		if resource == "" {
			if sess.Kind == KindASR {
				resource = "volc.seedasr.sauc.duration"
			} else {
				resource = "seed-tts-2.0"
			}
		}
		header.Set("X-Api-Resource-Id", resource)
		header.Set("X-Api-Request-Id", sess.RequestID)
		header.Set("X-Api-Connect-Id", uuid.NewString())
		if sess.AuthMode == "appToken" {
			header.Set("X-Api-App-Key", sess.AppKey)
			header.Set("X-Api-Access-Key", sess.AccessKey)
		} else if sess.UpstreamKey != "" {
			header.Set("X-Api-Key", sess.UpstreamKey)
		}
	}

	upURL := withModelID(sess.UpstreamURL, sess.ClientModel)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	upstream, resp, err := dialer.Dial(upURL, header)
	if err != nil {
		msg := err.Error()
		if resp != nil {
			msg = fmt.Sprintf("upstream dial status=%d err=%v", resp.StatusCode, err)
		}
		_ = client.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`{"code":502,"payload_msg":{"error":%q}}`, msg)))
		out.Error = msg
		return out
	}
	defer upstream.Close()

	if mode == ModeDirect {
		return pipeDirect(client, upstream, &out)
	}
	if sess.Kind == KindASR {
		return bridgeASR(client, upstream, &out, log)
	}
	return bridgeTTS(client, upstream, &out, log)
}

func withModelID(raw, model string) string {
	if model == "" || IsOfficialVolcURL(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	if q.Get("model_id") == "" {
		q.Set("model_id", model)
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func pipeDirect(client, upstream *websocket.Conn, out *Result) Result {
	var wg sync.WaitGroup
	var once sync.Once
	errCh := make(chan string, 2)
	copyDir := func(dst, src *websocket.Conn, toUpstream bool) {
		defer wg.Done()
		for {
			mt, data, err := src.ReadMessage()
			if err != nil {
				once.Do(func() { errCh <- err.Error() })
				_ = dst.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
			if toUpstream {
				out.BytesIn += int64(len(data))
			} else {
				out.BytesOut += int64(len(data))
			}
			if err := dst.WriteMessage(mt, data); err != nil {
				once.Do(func() { errCh <- err.Error() })
				return
			}
		}
	}
	wg.Add(2)
	go copyDir(upstream, client, true)
	go copyDir(client, upstream, false)
	wg.Wait()
	select {
	case e := <-errCh:
		if e != "" && !strings.Contains(e, "close") {
			out.Error = e
		}
	default:
	}
	return *out
}

func bridgeASR(client, upstream *websocket.Conn, out *Result, log *slog.Logger) Result {
	seq := int32(1)
	gotConfig := false
	var wg sync.WaitGroup
	done := make(chan struct{})
	var closeOnce sync.Once
	finish := func() { closeOnce.Do(func() { close(done) }) }

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer finish()
		for {
			mt, data, err := upstream.ReadMessage()
			if err != nil {
				return
			}
			if mt != websocket.BinaryMessage {
				continue
			}
			frame, err := DecodeVolcAsrFrame(data)
			if err != nil {
				log.Warn("decode volc asr", "err", err)
				continue
			}
			text, err := GatewayASRFromVolc(frame)
			if err != nil {
				continue
			}
			out.BytesOut += int64(len(text))
			if err := client.WriteMessage(websocket.TextMessage, text); err != nil {
				return
			}
			if frame.Last || frame.Type == VolcError {
				return
			}
		}
	}()

	for {
		select {
		case <-done:
			wg.Wait()
			return *out
		default:
		}
		mt, data, err := client.ReadMessage()
		if err != nil {
			finish()
			wg.Wait()
			return *out
		}
		out.BytesIn += int64(len(data))
		switch mt {
		case websocket.TextMessage:
			if !gotConfig {
				payload, err := VolcASRConfigPayload(data)
				if err != nil {
					out.Error = err.Error()
					finish()
					wg.Wait()
					return *out
				}
				frame, err := EncodeVolcAsrFrame(VolcFullClient, FlagPosSeq, seq, payload)
				if err != nil {
					out.Error = err.Error()
					finish()
					wg.Wait()
					return *out
				}
				if err := upstream.WriteMessage(websocket.BinaryMessage, frame); err != nil {
					out.Error = err.Error()
					finish()
					wg.Wait()
					return *out
				}
				gotConfig = true
				continue
			}
			if IsGatewayASREnd(data) {
				seq++
				frame, err := EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagNegSeq, -seq, nil)
				if err == nil {
					_ = upstream.WriteMessage(websocket.BinaryMessage, frame)
				}
				finish()
				wg.Wait()
				return *out
			}
		case websocket.BinaryMessage:
			_, pcm, err := DecodeGatewayAudioFrame(data)
			if err != nil {
				out.Error = err.Error()
				finish()
				wg.Wait()
				return *out
			}
			seq++
			frame, err := EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagPosSeq, seq, pcm)
			if err != nil {
				out.Error = err.Error()
				finish()
				wg.Wait()
				return *out
			}
			if err := upstream.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				out.Error = err.Error()
				finish()
				wg.Wait()
				return *out
			}
		}
	}
}

func bridgeTTS(client, upstream *websocket.Conn, out *Result, log *slog.Logger) Result {
	sessionID := uuid.NewString()
	started := false
	var wg sync.WaitGroup
	done := make(chan struct{})
	var closeOnce sync.Once
	finish := func() { closeOnce.Do(func() { close(done) }) }
	// 服务端确认连接（50）和会话开始（150）之后才能发下一帧，由读协程通知。
	connReady := make(chan struct{})
	sessionReady := make(chan struct{})
	var connOnce, sessionOnce sync.Once

	// Start connection event.
	startConn := EncodeVolcTtsEvent(TTSEventStartConnection, "", []byte(`{}`))
	if err := upstream.WriteMessage(websocket.BinaryMessage, startConn); err != nil {
		out.Error = err.Error()
		return *out
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer finish()
		for {
			mt, data, err := upstream.ReadMessage()
			if err != nil {
				return
			}
			if mt != websocket.BinaryMessage {
				continue
			}
			frame, err := DecodeVolcTtsFrame(data)
			if err != nil {
				log.Warn("decode volc tts", "err", err)
				continue
			}
			if frame.Type == VolcError {
				msg, _ := json.Marshal(map[string]any{"code": frame.ErrorCode, "message": "volc tts error"})
				_ = client.WriteMessage(websocket.TextMessage, msg)
				return
			}
			switch frame.Event {
			case TTSEventConnectionAck:
				connOnce.Do(func() { close(connReady) })
			case TTSEventSessionStarted:
				sessionOnce.Do(func() { close(sessionReady) })
			case TTSEventTTSResponse:
				if len(frame.Payload) > 0 {
					out.BytesOut += int64(len(frame.Payload))
					if err := client.WriteMessage(websocket.BinaryMessage, GatewayTTSAudioBinary(frame.Payload)); err != nil {
						return
					}
				}
			case TTSEventSessionFinished, TTSEventTTSEnded:
				_ = client.WriteMessage(websocket.TextMessage, GatewayTTSEndJSON())
				return
			}
		}
	}()

	for {
		select {
		case <-done:
			wg.Wait()
			return *out
		default:
		}
		mt, data, err := client.ReadMessage()
		if err != nil {
			finish()
			wg.Wait()
			return *out
		}
		if mt != websocket.TextMessage {
			continue
		}
		out.BytesIn += int64(len(data))
		if !started && IsGatewayTTSSession(data) {
			if err := volcWaitReady(connReady, done); err != nil {
				out.Error = err.Error()
				finish()
				wg.Wait()
				return *out
			}
			var sess map[string]any
			_ = json.Unmarshal(data, &sess)
			payload, _ := json.Marshal(sess)
			frame := EncodeVolcTtsEvent(TTSEventStartSession, sessionID, payload)
			if err := upstream.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				out.Error = err.Error()
				finish()
				wg.Wait()
				return *out
			}
			started = true
			continue
		}
		if IsGatewayTTSEnd(data) {
			frame := EncodeVolcTtsEvent(TTSEventFinishSession, sessionID, []byte(`{}`))
			_ = upstream.WriteMessage(websocket.BinaryMessage, frame)
			finish()
			wg.Wait()
			return *out
		}
		// Plain text chunk. 文本必须放在 req_params.text，否则会话结束但没有音频。
		if err := volcWaitReady(sessionReady, done); err != nil {
			out.Error = err.Error()
			finish()
			wg.Wait()
			return *out
		}
		frame := EncodeVolcTtsEvent(TTSEventTaskRequest, sessionID, volcTaskText(string(data)))
		if err := upstream.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			out.Error = err.Error()
			finish()
			wg.Wait()
			return *out
		}
	}
}

// volcWaitReady 等待上游就绪，上游断开或超时都返回错误。
func volcWaitReady(ready, done <-chan struct{}) error {
	select {
	case <-ready:
		return nil
	case <-done:
		return fmt.Errorf("volc tts upstream closed before ready")
	case <-time.After(volcReadyTimeout):
		return fmt.Errorf("volc tts upstream not ready")
	}
}
