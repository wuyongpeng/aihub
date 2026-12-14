package voice

import (
	"encoding/json"
	"testing"
)

func TestGatewayAudioRoundTrip(t *testing.T) {
	pcm := []byte{1, 2, 3, 4, 5, 6}
	frame, err := EncodeGatewayAudioFrame(2, pcm)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 12+len(pcm) {
		t.Fatalf("len=%d", len(frame))
	}
	seq, audio, err := DecodeGatewayAudioFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 2 || string(audio) != string(pcm) {
		t.Fatalf("seq=%d audio=%v", seq, audio)
	}
}

func TestVolcAsrFrameRoundTrip(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"user": map[string]any{"uid": "eva-voice"},
		"audio": map[string]any{"format": "pcm", "codec": "raw", "rate": 16000, "bits": 16, "channel": 1},
		"request": map[string]any{"model_name": "bigmodel", "enable_punc": true},
	})
	frame, err := EncodeVolcAsrFrame(VolcFullClient, FlagPosSeq, 1, payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeVolcAsrFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != VolcFullClient || decoded.Sequence != 1 {
		t.Fatalf("decoded=%+v", decoded)
	}
	m, ok := decoded.Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload type %T", decoded.Payload)
	}
	req, _ := m["request"].(map[string]any)
	if req["model_name"] != "bigmodel" {
		t.Fatalf("payload=%v", m)
	}
}

func TestVolcAsrAudioAndNegSeq(t *testing.T) {
	frame, err := EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagPosSeq, 2, []byte{9, 8, 7})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeVolcAsrFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != VolcAudioOnlyClient || decoded.Sequence != 2 {
		t.Fatalf("%+v", decoded)
	}
	end, err := EncodeVolcAsrFrame(VolcAudioOnlyClient, FlagNegSeq, -3, nil)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := DecodeVolcAsrFrame(end)
	if err != nil {
		t.Fatal(err)
	}
	if d2.Sequence != -3 {
		t.Fatalf("seq=%d", d2.Sequence)
	}
}

func TestVolcTtsEventFrame(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"speaker": "zh_female_vv_uranus_bigtts"})
	frame := EncodeVolcTtsEvent(100, "sess-1", payload)
	decoded, err := DecodeVolcTtsFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Event != 100 {
		t.Fatalf("event=%d", decoded.Event)
	}
	var m map[string]any
	if err := json.Unmarshal(decoded.Payload, &m); err != nil {
		t.Fatal(err)
	}
	if m["speaker"] != "zh_female_vv_uranus_bigtts" {
		t.Fatalf("%v", m)
	}
}

func TestIsOfficialVolcURL(t *testing.T) {
	if !IsOfficialVolcURL("wss://openspeech.bytedance.com/api/v3/sauc/bigmodel") {
		t.Fatal("expected official")
	}
	if IsOfficialVolcURL("wss://ai-gateway.example/v1/passthrough/aigc/websocket") {
		t.Fatal("expected gateway dialect")
	}
}
