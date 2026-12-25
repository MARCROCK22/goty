package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A stream reads and writes LSP base protocol messages: a Content-Length
// header, an empty line and a JSON body.
type stream struct {
	r  *bufio.Reader
	mu sync.Mutex // serializes writes
	w  io.Writer

	trace     *tracer // if not nil, logs every message
	traceName string
}

// A tracer logs messages, one per line.
type tracer struct {
	mu sync.Mutex
	w  io.Writer
}

func (t *tracer) log(prefix string, body []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Fprintf(t.w, "%s %s %s\n", time.Now().Format("15:04:05.000000"), prefix, body)
}

func newStream(r io.Reader, w io.Writer) *stream {
	return &stream{r: bufio.NewReaderSize(r, 64<<10), w: w}
}

// read returns the body of the next message.
func (s *stream) read() ([]byte, error) {
	length := -1
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			if err == io.EOF && line == "" && length < 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("reading message header: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("invalid message header %q", line)
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("invalid Content-Length %q", value)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("message without Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(s.r, body); err != nil {
		return nil, fmt.Errorf("reading message body: %w", err)
	}
	if s.trace != nil {
		s.trace.log(s.traceName+" ->", body)
	}
	return body, nil
}

// write sends one message.
func (s *stream) write(body []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trace != nil {
		s.trace.log("-> "+s.traceName, body)
	}
	var buf bytes.Buffer
	buf.Grow(len(body) + 32)
	fmt.Fprintf(&buf, "Content-Length: %d\r\n\r\n", len(body))
	buf.Write(body)
	_, err := s.w.Write(buf.Bytes())
	return err
}

// writeJSON encodes v and sends it.
func (s *stream) writeJSON(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.write(body)
}

// A message is the envelope of a JSON-RPC message: a request has an ID and a
// method, a notification only a method, a response only an ID.
type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

// parseMessage reads the envelope of a message. Like json.Unmarshal into a
// message, it keeps the last of repeated fields; unlike it, it matches field
// names exactly, as JSON-RPC names them, and it only checks the structure of
// the values it keeps raw, which the other side parses anyway: goty-lsp
// passes every message on, and decoding all of a large one in full would
// make it wait noticeably longer.
func parseMessage(body []byte) (message, error) {
	var m message
	var method []byte // the last one: those before it can be anything
	i := skipSpace(body, 0)
	if i == len(body) || body[i] != '{' {
		return m, errors.New("not a JSON object")
	}
	i = skipSpace(body, i+1)
	if i < len(body) && body[i] == '}' {
		return m, checkEnd(body, i+1)
	}
	for {
		keyEnd, err := skipValue(body, i)
		if err != nil {
			return m, err
		}
		if body[i] != '"' {
			return m, fmt.Errorf("invalid field name at offset %d", i)
		}
		key := body[i:keyEnd]
		i = skipSpace(body, keyEnd)
		if i == len(body) || body[i] != ':' {
			return m, fmt.Errorf("missing ':' at offset %d", i)
		}
		i = skipSpace(body, i+1)
		end, err := skipValue(body, i)
		if err != nil {
			return m, err
		}
		value := body[i:end]
		var name string
		if bytes.IndexByte(key, '\\') < 0 {
			name = string(key[1 : len(key)-1])
		} else if err := json.Unmarshal(key, &name); err != nil {
			return m, err
		}
		switch name {
		case "id":
			m.ID = json.RawMessage(value)
		case "method":
			method = value
		case "params":
			m.Params = json.RawMessage(value)
		case "result":
			m.Result = json.RawMessage(value)
		case "error":
			m.Error = json.RawMessage(value)
		}
		i = skipSpace(body, end)
		if i == len(body) {
			return m, errors.New("unterminated object")
		}
		switch body[i] {
		case ',':
			i = skipSpace(body, i+1)
		case '}':
			if method != nil && string(method) != "null" {
				if err := json.Unmarshal(method, &m.Method); err != nil {
					return m, fmt.Errorf("method: %w", err)
				}
			}
			return m, checkEnd(body, i+1)
		default:
			return m, fmt.Errorf("unexpected %q at offset %d", body[i], i)
		}
	}
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// checkEnd checks that only white space follows offset i.
func checkEnd(b []byte, i int) error {
	if i = skipSpace(b, i); i != len(b) {
		return fmt.Errorf("data after the object at offset %d", i)
	}
	return nil
}

// skipValue returns the end of the JSON value at offset i. It counts
// brackets and finds the ends of strings, but checks nothing else.
// skipString returns the offset just past the string that starts at b[i].
func skipString(b []byte, i int) (int, error) {
	for j := i + 1; ; {
		k := bytes.IndexByte(b[j:], '"')
		if k < 0 {
			return 0, errors.New("unterminated string")
		}
		q := j + k
		// The quote ends the string unless an odd number of backslashes
		// escapes it.
		n := 0
		for p := q - 1; p > i && b[p] == '\\'; p-- {
			n++
		}
		if n%2 == 0 {
			return q + 1, nil
		}
		j = q + 1
	}
}

func skipValue(b []byte, i int) (int, error) {
	if i >= len(b) {
		return 0, errors.New("missing value")
	}
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(b); j++ {
			switch b[j] {
			case '"':
				end, err := skipString(b, j)
				if err != nil {
					return 0, err
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, nil
				}
			}
		}
		return 0, errors.New("unterminated object or array")
	}
	j := i
loop:
	for ; j < len(b); j++ {
		switch b[j] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			break loop
		}
	}
	if j == i {
		return 0, fmt.Errorf("missing value at offset %d", i)
	}
	return j, nil
}

func (m *message) isRequest() bool      { return m.Method != "" && len(m.ID) > 0 }
func (m *message) isNotification() bool { return m.Method != "" && len(m.ID) == 0 }
func (m *message) isResponse() bool     { return m.Method == "" && len(m.ID) > 0 }

// request is an outgoing request or notification.
type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

func notification(method string, params any) request {
	return request{JSONRPC: "2.0", Method: method, Params: params}
}
