package relaye2e

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync"
)

const (
	ProtocolVersion    = "morph-relay-e2e/v1"
	RoutingSalt        = "morph-relay-e2e/v1/routing"
	ReplacedHMACPrefix = "morph-pairing-replaced"

	ConnectCodeBytes         = 32
	ConnectCodeLen           = 43
	RoutingTokenBytes        = 16
	RoutingIDHexLen          = 64
	HandshakeNonceBytes      = 16
	P256UncompressedPubBytes = 65

	AEADKeyBytes   = 32
	AEADNonceBytes = 12
	AEADTagBytes   = 16

	ReplayWindowBits  = 1024
	replayWindowWords = ReplayWindowBits / 64
)

var (
	ErrInvalidConnectCode = errors.New("relaye2e: invalid connect code")
	ErrInvalidPublicKey   = errors.New("relaye2e: invalid P-256 public key")
	ErrInvalidNonce       = errors.New("relaye2e: invalid handshake nonce")
	ErrCounterExhausted   = errors.New("relaye2e: AEAD counter exhausted")
)

// GenerateConnectCode returns 32 cryptographically random bytes encoded as 43-char unpadded base64url.
func GenerateConnectCode() (string, error) {
	buf := make([]byte, ConnectCodeBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ValidConnectCode reports whether code is a canonical 43-char unpadded base64url encoding of 32 bytes.
func ValidConnectCode(code string) bool {
	if len(code) != ConnectCodeLen {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(raw) != ConnectCodeBytes {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(raw) == code
}

// ValidRoutingID reports whether rid is a 64-character lowercase hexadecimal routing ID.
func ValidRoutingID(rid string) bool {
	if len(rid) != RoutingIDHexLen {
		return false
	}
	for i := 0; i < len(rid); i++ {
		c := rid[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// DeriveRouting computes the zero-knowledge relay routingToken and 64-hex routingID from connectCode.
//
//	routingToken = base64url(HKDF-SHA256(ikm=utf8(connectCode), salt="morph-relay-e2e/v1/routing", info="", len=16))
//	routingID    = hex(SHA-256(utf8(routingToken)))
func DeriveRouting(connectCode string) (routingToken string, routingID string, err error) {
	if !ValidConnectCode(connectCode) {
		return "", "", ErrInvalidConnectCode
	}
	tokBytes, err := hkdf.Key(sha256.New, []byte(connectCode), []byte(RoutingSalt), "", RoutingTokenBytes)
	if err != nil {
		return "", "", fmt.Errorf("relaye2e: derive routing token: %w", err)
	}
	routingToken = base64.RawURLEncoding.EncodeToString(tokBytes)
	sum := sha256.Sum256([]byte(routingToken))
	routingID = hex.EncodeToString(sum[:])
	return routingToken, routingID, nil
}

// DeriveRoutingID returns only the 64-hex routingID for connectCode.
func DeriveRoutingID(connectCode string) (string, error) {
	_, rid, err := DeriveRouting(connectCode)
	return rid, err
}

// TranscriptHash computes SHA-256("morph-relay-e2e/v1" || epkClient || epkHost || nonceClient || nonceHost).
func TranscriptHash(epkClient, epkHost, nonceClient, nonceHost []byte) ([32]byte, error) {
	var zero [32]byte
	if len(epkClient) != P256UncompressedPubBytes || len(epkHost) != P256UncompressedPubBytes {
		return zero, ErrInvalidPublicKey
	}
	if len(nonceClient) != HandshakeNonceBytes || len(nonceHost) != HandshakeNonceBytes {
		return zero, ErrInvalidNonce
	}
	h := sha256.New()
	h.Write([]byte(ProtocolVersion))
	h.Write(epkClient)
	h.Write(epkHost)
	h.Write(nonceClient)
	h.Write(nonceHost)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

// SessionKeys holds the four 32-byte keys derived from ECDH + connectCode + transcript.
type SessionKeys struct {
	C2S      [AEADKeyBytes]byte
	S2C      [AEADKeyBytes]byte
	ConfirmR [AEADKeyBytes]byte
	ConfirmI [AEADKeyBytes]byte
}

// DeriveSessionKeys derives c2s, s2c, cr, and ci via HKDF-SHA256(ikm=dh, salt=utf8(connectCode), info=prefix||transcript).
func DeriveSessionKeys(dh []byte, connectCode string, transcript [32]byte) (SessionKeys, error) {
	var out SessionKeys
	if len(dh) != 32 {
		return out, errors.New("relaye2e: invalid ECDH shared secret length")
	}
	if !ValidConnectCode(connectCode) {
		return out, ErrInvalidConnectCode
	}
	salt := []byte(connectCode)
	derive := func(prefix string, dst *[AEADKeyBytes]byte) error {
		info := make([]byte, len(prefix)+len(transcript))
		copy(info, prefix)
		copy(info[len(prefix):], transcript[:])
		k, err := hkdf.Key(sha256.New, dh, salt, string(info), AEADKeyBytes)
		if err != nil {
			return err
		}
		copy(dst[:], k)
		return nil
	}
	if err := derive("c2s|", &out.C2S); err != nil {
		return out, err
	}
	if err := derive("s2c|", &out.S2C); err != nil {
		return out, err
	}
	if err := derive("confirm-r|", &out.ConfirmR); err != nil {
		return out, err
	}
	if err := derive("confirm-i|", &out.ConfirmI); err != nil {
		return out, err
	}
	return out, nil
}

// ComputeECDH performs P-256 ECDH between priv and peerUncompressedPub (65 bytes).
func ComputeECDH(priv *ecdh.PrivateKey, peerUncompressedPub []byte) ([]byte, error) {
	if priv == nil || len(peerUncompressedPub) != P256UncompressedPubBytes || peerUncompressedPub[0] != 0x04 {
		return nil, ErrInvalidPublicKey
	}
	pub, err := ecdh.P256().NewPublicKey(peerUncompressedPub)
	if err != nil {
		return nil, ErrInvalidPublicKey
	}
	return priv.ECDH(pub)
}

// ComputeReplacedProof computes base64url(HMAC-SHA256(key=utf8(oldCode), "morph-pairing-replaced" || clientNonceRaw)).
func ComputeReplacedProof(oldCode string, clientNonceRaw []byte) string {
	mac := hmac.New(sha256.New, []byte(oldCode))
	mac.Write([]byte(ReplacedHMACPrefix))
	mac.Write(clientNonceRaw)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyReplacedProof constant-time verifies a pairing-replaced HMAC proof.
func VerifyReplacedProof(oldCode string, clientNonceRaw []byte, proofB64U string) bool {
	if !ValidConnectCode(oldCode) || len(clientNonceRaw) != HandshakeNonceBytes {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(proofB64U)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	if base64.RawURLEncoding.EncodeToString(got) != proofB64U {
		return false
	}
	mac := hmac.New(sha256.New, []byte(oldCode))
	mac.Write([]byte(ReplacedHMACPrefix))
	mac.Write(clientNonceRaw)
	want := mac.Sum(nil)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ReplayWindow is a 1024-bit DTLS-style sliding replay bitmap.
// Bit offset d (0 <= d < 1024) represents sequence number (highest - d):
// word = d / 64, bit = d % 64.
type ReplayWindow struct {
	initialized bool
	highest     uint64
	words       [replayWindowWords]uint64
}

// Accept checks whether seq is new and within the 1024-packet sliding window, advancing the bitmap
// when accepted. Callers MUST invoke Accept only after AEAD tag verification succeeds.
func (w *ReplayWindow) Accept(seq uint64) bool {
	if !w.initialized {
		w.initialized = true
		w.highest = seq
		w.words = [replayWindowWords]uint64{}
		w.words[0] = 1
		return true
	}
	if seq > w.highest {
		shift := seq - w.highest
		w.shiftLeft(shift)
		w.highest = seq
		w.words[0] |= 1
		return true
	}
	diff := w.highest - seq
	if diff >= ReplayWindowBits {
		return false
	}
	wordIdx := diff / 64
	bitMask := uint64(1) << (diff % 64)
	if w.words[wordIdx]&bitMask != 0 {
		return false
	}
	w.words[wordIdx] |= bitMask
	return true
}

func (w *ReplayWindow) shiftLeft(shift uint64) {
	if shift >= ReplayWindowBits {
		w.words = [replayWindowWords]uint64{}
		return
	}
	wordShift := int(shift / 64)
	bitShift := uint(shift % 64)
	var next [replayWindowWords]uint64
	for i := 0; i < replayWindowWords; i++ {
		src := i - wordShift
		if src < 0 {
			continue
		}
		v := w.words[src] << bitShift
		if bitShift > 0 && src-1 >= 0 {
			v |= w.words[src-1] >> (64 - bitShift)
		}
		next[i] = v
	}
	w.words = next
}

// CipherPair manages directional AES-256-GCM encryption (monotonic counter from 0)
// and decryption (GCM verification followed by 1024-bit sliding replay window).
type CipherPair struct {
	sendMu      sync.Mutex
	sendAEAD    cipher.AEAD
	sendCounter uint64
	sendClosed  bool

	recvMu   sync.Mutex
	recvAEAD cipher.AEAD
	replay   ReplayWindow
}

// NewCipherPair initializes AES-256-GCM directional ciphers for sendKey and recvKey.
func NewCipherPair(sendKey, recvKey [AEADKeyBytes]byte) (*CipherPair, error) {
	sendBlock, err := aes.NewCipher(sendKey[:])
	if err != nil {
		return nil, err
	}
	sendAEAD, err := cipher.NewGCM(sendBlock)
	if err != nil {
		return nil, err
	}
	recvBlock, err := aes.NewCipher(recvKey[:])
	if err != nil {
		return nil, err
	}
	recvAEAD, err := cipher.NewGCM(recvBlock)
	if err != nil {
		return nil, err
	}
	return &CipherPair{
		sendAEAD: sendAEAD,
		recvAEAD: recvAEAD,
	}, nil
}

// SealWithCounter encrypts plaintext using an explicit counter (used for deterministic test vectors).
func SealWithCounter(key [AEADKeyBytes]byte, counter uint64, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, AEADNonceBytes, AEADNonceBytes+len(plaintext)+AEADTagBytes)
	binary.BigEndian.PutUint64(out[4:12], counter)
	out = aead.Seal(out, out[:AEADNonceBytes], plaintext, nil)
	return out, nil
}

// Seal encrypts plaintext into nonce(12B: 0x00000000 || uint64_be(counter)) || ciphertext || tag(16B).
func (c *CipherPair) Seal(plaintext []byte) ([]byte, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.sendClosed {
		return nil, ErrCounterExhausted
	}
	seq := c.sendCounter
	if seq == math.MaxUint64 {
		c.sendClosed = true
	} else {
		c.sendCounter++
	}
	out := make([]byte, AEADNonceBytes, AEADNonceBytes+len(plaintext)+AEADTagBytes)
	binary.BigEndian.PutUint64(out[4:12], seq)
	out = c.sendAEAD.Seal(out, out[:AEADNonceBytes], plaintext, nil)
	return out, nil
}

// Open verifies and decrypts a binary AEAD frame. Invalid, forged, replayed, or out-of-window frames
// return (nil, false) and never advance the replay window on tag failure or tear down the session.
func (c *CipherPair) Open(frame []byte) ([]byte, bool) {
	if len(frame) < AEADNonceBytes+AEADTagBytes {
		return nil, false
	}
	// First 4 bytes of the 12-byte nonce must be 0x00000000.
	if frame[0] != 0 || frame[1] != 0 || frame[2] != 0 || frame[3] != 0 {
		return nil, false
	}
	nonce := frame[:AEADNonceBytes]
	seq := binary.BigEndian.Uint64(nonce[4:12])

	c.recvMu.Lock()
	defer c.recvMu.Unlock()

	plaintext, err := c.recvAEAD.Open(nil, nonce, frame[AEADNonceBytes:], nil)
	if err != nil {
		return nil, false
	}
	if !c.replay.Accept(seq) {
		return nil, false
	}
	return plaintext, true
}
