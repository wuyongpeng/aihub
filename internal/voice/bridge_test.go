package voice

import (
	"encoding/json"
	"testing"
)

func TestGatewayASRFromVolc(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"result": map[string]any{"text": "你好"},
	})
	frame := &VolcAsrDecoded{Type: VolcFullServer, Last: true, RawJSON: payload}
	out, err := GatewayASRFromVolc(frame)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	if m["is_last_package"].(float64) != 1 {
		t.Fatalf("%s", out)
	}
	pm := m["payload_msg"].(map[string]any)
	res := pm["result"].(map[string]any)
	if res["text"] != "你好" {
		t.Fatalf("%s", out)
	}
}

func TestVolcASRConfigFromGateway(t *testing.T) {
	cfg := GatewayAsrConfig()
	out, err := VolcASRConfigPayload(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	audio := m["audio"].(map[string]any)
	if audio["rate"].(float64) != 16000 {
		t.Fatalf("%v", m)
	}
}

func TestGatewayEndSignals(t *testing.T) {
	if !IsGatewayASREnd([]byte(`{"is_last_package":1}`)) {
		t.Fatal("asr end")
	}
	if !IsGatewayTTSEnd([]byte(`{"type":"end"}`)) {
		t.Fatal("tts end")
	}
	if !IsGatewayTTSSession([]byte(`{"namespace":"BidirectionalTTS","user":{}}`)) {
		t.Fatal("tts session")
	}
	if ConversionMode("wss://openspeech.bytedance.com/api/v3/tts/bidirection") != ModeConvert {
		t.Fatal("convert")
	}
	if ConversionMode("wss://gw.example/v1/passthrough/aigc/websocket") != ModeDirect {
		t.Fatal("direct")
	}
}
