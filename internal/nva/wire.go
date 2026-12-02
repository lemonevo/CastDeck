package nva

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
)

const (
	ByteSendCmd byte = 0xe0
	ByteRetCmd  byte = 0xc0
	BytePing    byte = 0xe4
)

var commandMagic = []byte("Command")

// Frame represents one decoded NVA binary protocol packet.
type Frame struct {
	Type    byte
	Counter uint32
	Method  string
	Params  map[string]any
}

// EncodePing builds an NVA heartbeat ping frame.
func EncodePing(counter uint32) []byte {
	buf := make([]byte, 6)
	buf[0] = BytePing
	buf[1] = 0
	binary.BigEndian.PutUint32(buf[2:6], counter)
	return buf
}

// EncodeResponse builds an NVA response frame with optional JSON payload.
func EncodeResponse(counter uint32, payload any) ([]byte, error) {
	if payload == nil {
		buf := make([]byte, 6)
		buf[0] = ByteRetCmd
		buf[1] = 0
		binary.BigEndian.PutUint32(buf[2:6], counter)
		return buf, nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 10+len(raw))
	buf[0] = ByteRetCmd
	buf[1] = 1
	binary.BigEndian.PutUint32(buf[2:6], counter)
	binary.BigEndian.PutUint32(buf[6:10], uint32(len(raw)))
	copy(buf[10:], raw)
	return buf, nil
}

// EncodeCommand builds an NVA command frame with method name and optional JSON payload.
func EncodeCommand(counter uint32, method string, payload any) ([]byte, error) {
	if len(method) == 0 || len(method) > 255 {
		return nil, errors.New("invalid NVA method length")
	}
	var raw []byte
	var err error
	hasPayload := payload != nil
	if hasPayload {
		raw, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}

	var b bytes.Buffer
	b.WriteByte(ByteSendCmd)
	if hasPayload {
		b.WriteByte(3)
	} else {
		b.WriteByte(2)
	}
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], counter)
	b.Write(u32[:])
	b.WriteByte(1)
	b.WriteByte(byte(len(commandMagic)))
	b.Write(commandMagic)
	b.WriteByte(byte(len(method)))
	b.WriteString(method)
	if hasPayload {
		binary.BigEndian.PutUint32(u32[:], uint32(len(raw)))
		b.Write(u32[:])
		b.Write(raw)
	}
	return b.Bytes(), nil
}

// ParseFrames decodes as many complete NVA frames as possible from data,
// returning the decoded frames and any trailing incomplete bytes.
func ParseFrames(data []byte) ([]Frame, []byte) {
	var frames []Frame
	i := 0
	n := len(data)

	for i < n {
		if n-i < 6 {
			break
		}
		hdr := data[i]
		if hdr != ByteSendCmd && hdr != ByteRetCmd {
			i++
			continue
		}
		allL := data[i+1]
		counter := binary.BigEndian.Uint32(data[i+2 : i+6])

		if hdr == ByteSendCmd {
			if allL != 2 && allL != 3 {
				i++
				continue
			}
			if n-i < 16 {
				break
			}
			if data[i+6] != 1 || data[i+7] != 7 || !bytes.Equal(data[i+8:i+15], commandMagic) {
				i++
				continue
			}
			methodLen := int(data[i+15])
			if allL == 2 {
				if n-i < 16+methodLen {
					break
				}
				method := string(data[i+16 : i+16+methodLen])
				frames = append(frames, Frame{Type: ByteSendCmd, Counter: counter, Method: method})
				i += 16 + methodLen
			} else {
				if n-i < 20+methodLen {
					break
				}
				method := string(data[i+16 : i+16+methodLen])
				paramLen := int(binary.BigEndian.Uint32(data[i+16+methodLen : i+20+methodLen]))
				if n-i < 20+methodLen+paramLen {
					break
				}
				raw := data[i+20+methodLen : i+20+methodLen+paramLen]
				var params map[string]any
				if json.Unmarshal(raw, &params) == nil {
					frames = append(frames, Frame{Type: ByteSendCmd, Counter: counter, Method: method, Params: params})
				}
				i += 20 + methodLen + paramLen
			}
		} else {
			if allL != 0 && allL != 1 {
				i++
				continue
			}
			if allL == 0 {
				frames = append(frames, Frame{Type: ByteRetCmd, Counter: counter})
				i += 6
			} else {
				if n-i < 10 {
					break
				}
				paramLen := int(binary.BigEndian.Uint32(data[i+6 : i+10]))
				if n-i < 10+paramLen {
					break
				}
				raw := data[i+10 : i+10+paramLen]
				var params map[string]any
				if json.Unmarshal(raw, &params) == nil {
					frames = append(frames, Frame{Type: ByteRetCmd, Counter: counter, Params: params})
				}
				i += 10 + paramLen
			}
		}
	}

	if i >= n {
		return frames, nil
	}
	rem := make([]byte, n-i)
	copy(rem, data[i:])
	return frames, rem
}
