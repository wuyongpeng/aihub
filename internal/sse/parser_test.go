package sse

import (
	"bytes"
	"strings"
	"testing"
)

func TestFeedSplitsAndJoins(t *testing.T) {
	payload := "event: message_start\ndata: {\"type\":\"message_start\"}\n\n" +
		"data: {\"a\":1}\n\n" +
		"data: line1\ndata: line2\n\n"
	cuts := []int{1, 2, 3, 5, 7, len(payload)}
	for _, n := range cuts {
		t.Run(itoa(n), func(t *testing.T) {
			var p Parser
			var got []Event
			for i := 0; i < len(payload); i += n {
				j := i + n
				if j > len(payload) {
					j = len(payload)
				}
				got = append(got, p.Feed([]byte(payload[i:j]))...)
			}
			got = append(got, p.Finish()...)
			if len(got) != 3 {
				t.Fatalf("events=%d", len(got))
			}
			if got[0].Event != "message_start" || !strings.Contains(got[0].Data, "message_start") {
				t.Fatalf("event0 %+v", got[0])
			}
			if got[1].Data != `{"a":1}` {
				t.Fatalf("event1 %q", got[1].Data)
			}
			if got[2].Data != "line1\nline2" {
				t.Fatalf("event2 %q", got[2].Data)
			}
			var raw []byte
			for _, ev := range got {
				raw = append(raw, ev.Raw...)
			}
			if !bytes.Equal(raw, []byte(payload)) {
				t.Fatalf("raw mismatch\n got %q\nwant %q", raw, payload)
			}
		})
	}
}

func TestCRLFAndComment(t *testing.T) {
	var p Parser
	evs := p.Feed([]byte(": keepalive\r\n\r\ndata: hi\r\n\r\n"))
	if len(evs) != 2 {
		t.Fatalf("len %d", len(evs))
	}
	if !evs[0].Comment {
		t.Fatal("expected comment")
	}
	if evs[1].Data != "hi" {
		t.Fatalf("data %q", evs[1].Data)
	}
	var raw []byte
	for _, ev := range evs {
		raw = append(raw, ev.Raw...)
	}
	if string(raw) != ": keepalive\r\n\r\ndata: hi\r\n\r\n" {
		t.Fatalf("raw %q", raw)
	}
}

func TestPartialLineStaysBuffered(t *testing.T) {
	var p Parser
	if evs := p.Feed([]byte("data: hel")); len(evs) != 0 {
		t.Fatal(evs)
	}
	evs := p.Feed([]byte("lo\n\n"))
	if len(evs) != 1 || evs[0].Data != "hello" {
		t.Fatalf("%+v", evs)
	}
}

func itoa(n int) string {
	return strings.Repeat("c", 0) + strconvItoa(n)
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
