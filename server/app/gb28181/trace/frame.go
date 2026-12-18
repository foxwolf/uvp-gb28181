package trace

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo/sip"
)

const (
	DefaultMaxFrameBytes = 1024 * 1024
	maxHeaderBytes       = 64 * 1024
	// Bound all retained partial frames to the previous 4096 × 64 KiB budget.
	maxBufferedBytes = 256 * 1024 * 1024
	FrameBufferFull  = "SIP stream buffer capacity exhausted"
)

// NewSIPParser keeps the UA and trace decoders on the same complete-message
// limit as stream framing, without changing sipgo's process-wide defaults.
func NewSIPParser() *sip.Parser {
	p := sip.NewParser()
	p.MaxMessageLength = DefaultMaxFrameBytes
	return p
}

type Frame struct {
	Props     sip.TransportReadProps
	Data      []byte
	Malformed bool
	Error     string
}

type frameStream struct {
	buffer       []byte
	resync       bool
	discard      int // remaining bytes of a rejected frame with known Content-Length
	lastActivity time.Time
}

type FrameAssembler struct {
	mu          sync.Mutex
	maxSize     int
	maxBuffered int
	buffered    int
	idleTTL     time.Duration
	streams     map[string]*frameStream
}

func NewFrameAssembler(maxSize int) *FrameAssembler {
	if maxSize <= 0 {
		maxSize = DefaultMaxFrameBytes
	}
	return &FrameAssembler{maxSize: maxSize, maxBuffered: maxBufferedBytes, idleTTL: 2 * time.Minute, streams: make(map[string]*frameStream)}
}

func (a *FrameAssembler) Push(props sip.TransportReadProps, data []byte) []Frame {
	if !strings.EqualFold(props.Transport, "TCP") && !strings.EqualFold(props.Transport, "TLS") {
		return []Frame{{Props: props, Data: append([]byte(nil), data...)}}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key := connectionKey(props)
	stream := a.streams[key]
	if stream == nil {
		stream = &frameStream{lastActivity: time.Now()}
		a.streams[key] = stream
	}
	a.buffered -= cap(stream.buffer)
	stream.lastActivity = time.Now()
	if stream.discard > 0 {
		skip := min(stream.discard, len(data))
		stream.discard -= skip
		data = data[skip:]
	}
	stream.buffer = append(stream.buffer, data...)
	headerLimit := min(maxHeaderBytes, a.maxSize)
	frames := make([]Frame, 0, 2)

	for len(stream.buffer) > 0 {
		if stream.resync {
			next := findSIPStart(stream.buffer, 0)
			if next < 0 {
				if len(stream.buffer) > headerLimit {
					stream.buffer = nil
				}
				break
			}
			stream.buffer = stream.buffer[next:]
			stream.resync = false
		}
		if start := findSIPStart(stream.buffer, 0); start != 0 {
			if start > 0 {
				prefix := stream.buffer[:start]
				if _, ok := classifyTransportPayload(prefix); ok {
					frames = append(frames, Frame{Props: props, Data: append([]byte(nil), prefix...)})
				} else {
					frames = append(frames, malformedFrame(props, prefix, "invalid SIP start line"))
				}
				stream.buffer = stream.buffer[start:]
				continue
			}
			if _, ok := classifyTransportPayload(stream.buffer); ok {
				frames = append(frames, Frame{Props: props, Data: append([]byte(nil), stream.buffer...)})
				stream.buffer = nil
				continue
			}
			if bytes.Contains(stream.buffer, []byte("\r\n\r\n")) || len(stream.buffer) > headerLimit {
				frames = append(frames, malformedFrame(props, stream.buffer, "invalid SIP start line"))
				stream.buffer = nil
				stream.resync = true
			}
			break
		}

		headerEnd := bytes.Index(stream.buffer, []byte("\r\n\r\n"))
		if headerEnd < 0 || headerEnd+4 > headerLimit {
			if len(stream.buffer) > headerLimit {
				frames = append(frames, malformedFrame(props, stream.buffer, "SIP header exceeds frame limit"))
				stream.buffer = nil
				stream.resync = true
			}
			break
		}
		headerEnd += 4

		contentLength, err := parseContentLength(stream.buffer[:headerEnd])
		if err != nil {
			next := findSIPStart(stream.buffer, headerEnd)
			malformedEnd := headerEnd
			if next >= 0 {
				malformedEnd = next
			}
			frames = append(frames, malformedFrame(props, stream.buffer[:malformedEnd], "invalid Content-Length"))
			stream.buffer = stream.buffer[malformedEnd:]
			stream.resync = next < 0
			continue
		}
		if contentLength > a.maxSize-headerEnd {
			// The body is opaque: searching it for SIP methods would split one
			// rejected message into arbitrary frames. Skip it without buffering it.
			frames = append(frames, malformedFrame(props, stream.buffer[:headerEnd], "SIP frame exceeds frame limit"))
			bodyRead := min(contentLength, len(stream.buffer)-headerEnd)
			stream.discard = contentLength - bodyRead
			stream.buffer = stream.buffer[headerEnd+bodyRead:]
			if stream.discard > 0 {
				stream.buffer = nil
			}
			continue
		}
		totalSize := headerEnd + contentLength
		if len(stream.buffer) < totalSize {
			break
		}

		frames = append(frames, Frame{Props: props, Data: append([]byte(nil), stream.buffer[:totalSize]...)})
		stream.buffer = stream.buffer[totalSize:]
	}

	// A short tail after a complete frame otherwise pins the entire backing
	// allocation, even though the remaining slice reports a small capacity.
	if len(frames) > 0 && len(stream.buffer) > 0 {
		stream.buffer = bytes.Clone(stream.buffer)
	}
	if len(stream.buffer) > 0 && cap(stream.buffer) > a.maxBuffered-a.buffered {
		// The receiver closes this stream rather than guessing the next boundary.
		frames = append(frames, malformedFrame(props, nil, FrameBufferFull))
		delete(a.streams, key)
	} else if len(stream.buffer) == 0 && stream.discard == 0 {
		delete(a.streams, key)
	} else {
		a.buffered += cap(stream.buffer)
	}
	return frames
}

func (a *FrameAssembler) Forget(props sip.TransportReadProps) {
	a.mu.Lock()
	key := connectionKey(props)
	if stream := a.streams[key]; stream != nil {
		a.buffered -= cap(stream.buffer)
		delete(a.streams, key)
	}
	a.mu.Unlock()
}

// SweepIdle removes incomplete streams that stopped sending data. It is
// explicit so callers can use a lifecycle ticker or deterministic test clock.
func (a *FrameAssembler) SweepIdle(now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := 0
	for key, stream := range a.streams {
		if a.idleTTL > 0 && now.Sub(stream.lastActivity) >= a.idleTTL {
			a.buffered -= cap(stream.buffer)
			delete(a.streams, key)
			removed++
		}
	}
	return removed
}

func (a *FrameAssembler) StreamCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.streams)
}

func connectionKey(props sip.TransportReadProps) string {
	local := ""
	if props.LocalAddr != nil {
		local = props.LocalAddr.String()
	}
	remote := ""
	if props.RemoteAddr != nil {
		remote = props.RemoteAddr.String()
	}
	return strings.ToUpper(props.Transport) + "|" + local + "|" + remote
}

func parseContentLength(header []byte) (int, error) {
	lines := bytes.Split(header, []byte("\r\n"))
	value := -1
	for _, line := range lines[1:] {
		name, rawValue, ok := bytes.Cut(line, []byte(":"))
		if !ok {
			continue
		}
		if !bytes.EqualFold(bytes.TrimSpace(name), []byte("Content-Length")) &&
			!bytes.EqualFold(bytes.TrimSpace(name), []byte("l")) {
			continue
		}
		parsed, err := strconv.Atoi(string(bytes.TrimSpace(rawValue)))
		if err != nil || parsed < 0 {
			return 0, fmt.Errorf("invalid Content-Length")
		}
		if value >= 0 && value != parsed {
			return 0, fmt.Errorf("conflicting Content-Length")
		}
		value = parsed
	}
	if value < 0 {
		return 0, nil
	}
	return value, nil
}

func malformedFrame(props sip.TransportReadProps, data []byte, reason string) Frame {
	return Frame{Props: props, Data: append([]byte(nil), data...), Malformed: true, Error: reason}
}

func findSIPStart(data []byte, from int) int {
	starts := [][]byte{
		[]byte("REGISTER "), []byte("MESSAGE "), []byte("INVITE "), []byte("ACK "),
		[]byte("BYE "), []byte("SUBSCRIBE "), []byte("NOTIFY "), []byte("OPTIONS "),
		[]byte("CANCEL "), []byte("INFO "), []byte("PRACK "), []byte("UPDATE "),
		[]byte("REFER "), []byte("PUBLISH "), []byte("SIP/2.0 "),
	}
	for i := max(from, 0); i < len(data); i++ {
		for _, prefix := range starts {
			if bytes.HasPrefix(data[i:], prefix) {
				return i
			}
		}
	}
	return -1
}
