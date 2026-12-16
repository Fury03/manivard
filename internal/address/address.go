// Package address derives Manivard deposit addresses: CAP-84 muxed contract
// addresses ("W..."), made of the deposit contract id and a per-user uint64 id.
//
// Encoding (CAP-84 / SEP-23): base32 (RFC 4648, no padding) of
// [version byte 0xb0][32-byte contract id][8-byte big-endian id][CRC16-XModem, little endian].
package address

import (
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	versionContract      byte = 2 << 3  // 0x10, "C..." contract id
	versionMuxedContract byte = 22 << 3 // 0xb0, "W..." muxed contract
	contractIDLen             = 32
)

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrInvalid is wrapped by every decoding failure.
var ErrInvalid = errors.New("invalid address")

// Derive returns the W... address for a deposit contract ("C..." strkey) and a user id.
func Derive(contract string, userID uint64) (string, error) {
	id, err := DecodeContract(contract)
	if err != nil {
		return "", err
	}
	return EncodeMuxed(id, userID), nil
}

// EncodeMuxed encodes a raw contract id and mux id as a W... strkey.
func EncodeMuxed(contractID [contractIDLen]byte, userID uint64) string {
	payload := make([]byte, 0, contractIDLen+8)
	payload = append(payload, contractID[:]...)
	payload = binary.BigEndian.AppendUint64(payload, userID)
	return encode(versionMuxedContract, payload)
}

// Parse splits a W... address into its contract ("C...") and mux id.
func Parse(w string) (contract string, userID uint64, err error) {
	payload, err := decode(versionMuxedContract, w, contractIDLen+8)
	if err != nil {
		return "", 0, err
	}
	return encode(versionContract, payload[:contractIDLen]), binary.BigEndian.Uint64(payload[contractIDLen:]), nil
}

// DecodeContract decodes a C... strkey into the raw 32-byte contract id.
func DecodeContract(c string) ([contractIDLen]byte, error) {
	var id [contractIDLen]byte
	payload, err := decode(versionContract, c, contractIDLen)
	if err != nil {
		return id, err
	}
	copy(id[:], payload)
	return id, nil
}

func encode(version byte, payload []byte) string {
	raw := append([]byte{version}, payload...)
	sum := crc16(raw)
	raw = append(raw, byte(sum), byte(sum>>8)) // little endian
	return enc.EncodeToString(raw)
}

func decode(version byte, s string, payloadLen int) ([]byte, error) {
	raw, err := enc.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%w: base32: %v", ErrInvalid, err)
	}
	if len(raw) != 1+payloadLen+2 {
		return nil, fmt.Errorf("%w: length %d", ErrInvalid, len(raw))
	}
	if raw[0] != version {
		return nil, fmt.Errorf("%w: version byte 0x%02x", ErrInvalid, raw[0])
	}
	body, sum := raw[:len(raw)-2], raw[len(raw)-2:]
	want := crc16(body)
	if sum[0] != byte(want) || sum[1] != byte(want>>8) {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrInvalid)
	}
	// Reject non-canonical encodings (stray trailing bits) so one address has one string.
	if enc.EncodeToString(raw) != s {
		return nil, fmt.Errorf("%w: non-canonical encoding", ErrInvalid)
	}
	return body[1:], nil
}

// crc16 is CRC16-XModem (poly 0x1021, init 0).
func crc16(b []byte) uint16 {
	var crc uint16
	for _, v := range b {
		crc ^= uint16(v) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
