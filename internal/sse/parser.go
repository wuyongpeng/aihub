// Package sse 是旁路 SSE 解析器。
//
// 它按行缓冲，因此一次 Read 可以落在行中间、事件中间，或一次带上多个事件。
// 透传路径把原始字节直接写给客户端，解析器只观察同一份字节；
// 需要剥离 usage chunk 时，则按事件边界取出 Raw，Raw 与上游字节一致（含换行与空行）。
package sse

import "bytes"

type Event struct {
	Raw     []byte
	Event   string
	Data    string
	Comment bool
}

type Parser struct {
	buf     []byte
	cur     []byte
	data    []string
	event   string
	hasLine bool
}

func (p *Parser) Feed(chunk []byte) []Event {
	if len(chunk) == 0 {
		return nil
	}
	p.buf = append(p.buf, chunk...)
	var out []Event
	for {
		line, rawLine, ok := nextLine(p.buf)
		if !ok {
			break
		}
		p.buf = p.buf[len(rawLine):]
		if len(line) == 0 {
			if p.hasLine {
				out = append(out, p.finish(rawLine))
			} else {
				// 孤立空行没有字段，原样作为一个注释事件交出去，避免 strip 模式吞字节。
				out = append(out, Event{Raw: append([]byte(nil), rawLine...), Comment: true})
			}
			continue
		}
		p.cur = append(p.cur, rawLine...)
		p.hasLine = true
		field, value, isComment := splitField(line)
		if isComment {
			continue
		}
		switch field {
		case "data":
			p.data = append(p.data, value)
		case "event":
			p.event = value
		}
	}
	return out
}

// Finish 在上游 EOF 时把尚未以空行结束的尾巴解析出来，仅用于观察 usage。
// 返回的事件 Raw 可能包含为了收尾而补上的换行，转发时不要使用它。
func (p *Parser) Finish() []Event {
	if len(p.buf) == 0 && !p.hasLine {
		return nil
	}
	return p.Feed([]byte("\n\n"))
}

// Pending 返回尚未形成完整事件的原始字节，用于 EOF 时原样转发。
func (p *Parser) Pending() []byte {
	if len(p.cur) == 0 && len(p.buf) == 0 {
		return nil
	}
	out := make([]byte, 0, len(p.cur)+len(p.buf))
	out = append(out, p.cur...)
	out = append(out, p.buf...)
	return out
}

func (p *Parser) finish(blank []byte) Event {
	raw := make([]byte, 0, len(p.cur)+len(blank))
	raw = append(raw, p.cur...)
	raw = append(raw, blank...)
	ev := Event{
		Raw:     raw,
		Event:   p.event,
		Data:    joinData(p.data),
		Comment: len(p.data) == 0 && p.event == "",
	}
	p.cur = nil
	p.data = nil
	p.event = ""
	p.hasLine = false
	return ev
}

func joinData(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	b := make([]byte, 0, n)
	for i, l := range lines {
		if i > 0 {
			b = append(b, '\n')
		}
		b = append(b, l...)
	}
	return string(b)
}

// nextLine 识别 \n、\r\n 和单独的 \r。缓冲区以 \r 结尾时继续等待，避免把 \r\n 拆开。
func nextLine(buf []byte) (line, raw []byte, ok bool) {
	for i := 0; i < len(buf); i++ {
		switch buf[i] {
		case '\n':
			line = buf[:i]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			return line, buf[:i+1], true
		case '\r':
			if i+1 == len(buf) {
				return nil, nil, false
			}
			if buf[i+1] == '\n' {
				return buf[:i], buf[:i+2], true
			}
			return buf[:i], buf[:i+1], true
		}
	}
	return nil, nil, false
}

func splitField(line []byte) (field, value string, comment bool) {
	if len(line) > 0 && line[0] == ':' {
		return "", "", true
	}
	i := bytes.IndexByte(line, ':')
	if i < 0 {
		return string(line), "", false
	}
	field = string(line[:i])
	v := line[i+1:]
	if len(v) > 0 && v[0] == ' ' {
		v = v[1:]
	}
	return field, string(v), false
}
