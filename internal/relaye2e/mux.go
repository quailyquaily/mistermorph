package relaye2e

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	InnerFrameVersion byte = 0x00
	MaxInnerHeaderLen      = 256 * 1024

	MuxChunkSize     = 32 * 1024
	MuxInitialWindow = 256 * 1024
)

// MuxHeader is the JSON header of a binary inner multiplexer frame:
//
//	0x00 (1B) || headerLen (uint32_be, 4B) || headerJSON || rawPayload
type MuxHeader struct {
	T         string              `json:"t"`
	ID        uint32              `json:"id"`
	Method    string              `json:"method,omitempty"`
	Path      string              `json:"path,omitempty"`
	Headers   map[string][]string `json:"headers,omitempty"`
	Status    int                 `json:"status,omitempty"`
	N         int                 `json:"n,omitempty"`
	Protocols []string            `json:"protocols,omitempty"`
	Protocol  string              `json:"protocol,omitempty"`
	Bin       bool                `json:"bin,omitempty"`
	Code      int                 `json:"code,omitempty"`
	Reason    string              `json:"reason,omitempty"`
	Err       string              `json:"err,omitempty"`
}

// EncodeInnerFrame serializes hdr and rawPayload into 0x00 || uint32_be(len(headerJSON)) || headerJSON || rawPayload.
func EncodeInnerFrame(hdr MuxHeader, payload []byte) ([]byte, error) {
	hdrBytes, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	if len(hdrBytes) > MaxInnerHeaderLen {
		return nil, fmt.Errorf("relaye2e: inner header too large (%d bytes)", len(hdrBytes))
	}
	out := make([]byte, 5+len(hdrBytes)+len(payload))
	out[0] = InnerFrameVersion
	binary.BigEndian.PutUint32(out[1:5], uint32(len(hdrBytes)))
	copy(out[5:5+len(hdrBytes)], hdrBytes)
	copy(out[5+len(hdrBytes):], payload)
	return out, nil
}

// DecodeInnerFrame parses a binary inner frame into its MuxHeader and rawPayload slice.
func DecodeInnerFrame(frame []byte) (MuxHeader, []byte, error) {
	var hdr MuxHeader
	if len(frame) < 5 {
		return hdr, nil, errors.New("relaye2e: inner frame too short")
	}
	if frame[0] != InnerFrameVersion {
		return hdr, nil, fmt.Errorf("relaye2e: unsupported inner frame version 0x%02x", frame[0])
	}
	hdrLen := binary.BigEndian.Uint32(frame[1:5])
	if hdrLen == 0 || hdrLen > MaxInnerHeaderLen || uint64(5)+uint64(hdrLen) > uint64(len(frame)) {
		return hdr, nil, errors.New("relaye2e: invalid inner frame header length")
	}
	if err := json.Unmarshal(frame[5:5+hdrLen], &hdr); err != nil {
		return hdr, nil, fmt.Errorf("relaye2e: invalid inner frame JSON: %w", err)
	}
	payload := frame[5+hdrLen:]
	return hdr, payload, nil
}
