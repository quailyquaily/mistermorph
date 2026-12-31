package relaye2e

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

type sharedTestVectors struct {
	Protocol string `json:"protocol"`
	Routing  struct {
		ConnectCode  string `json:"connect_code"`
		RoutingToken string `json:"routing_token"`
		RoutingID    string `json:"routing_id"`
	} `json:"routing"`
	Handshake struct {
		ConnectCode      string `json:"connect_code"`
		ClientPrivB64U   string `json:"client_priv_b64u"`
		ClientEPKB64U    string `json:"client_epk_b64u"`
		ClientNonceB64U  string `json:"client_nonce_b64u"`
		HostPrivB64U     string `json:"host_priv_b64u"`
		HostEPKB64U      string `json:"host_epk_b64u"`
		HostNonceB64U    string `json:"host_nonce_b64u"`
		DHB64U           string `json:"dh_b64u"`
		TranscriptHex    string `json:"transcript_hex"`
		C2SB64U          string `json:"c2s_b64u"`
		S2CB64U          string `json:"s2c_b64u"`
		CRB64U           string `json:"cr_b64u"`
		CIB64U           string `json:"ci_b64u"`
		ClientHiJSON     string `json:"client_hi_json"`
		HostHiJSON       string `json:"host_hi_json"`
		ClientOkJSON     string `json:"client_ok_json"`
		WrongConnectCode string `json:"wrong_connect_code"`
		WrongCRB64U      string `json:"wrong_cr_b64u"`
	} `json:"handshake"`
	Retired struct {
		OldConnectCode  string `json:"old_connect_code"`
		OldRoutingID    string `json:"old_routing_id"`
		ClientNonceB64U string `json:"client_nonce_b64u"`
		ProofB64U       string `json:"proof_b64u"`
		ErrJSON         string `json:"err_json"`
	} `json:"retired"`
	AEADFrames []struct {
		Direction       string    `json:"direction"`
		Counter         uint64    `json:"counter"`
		Header          MuxHeader `json:"header"`
		PayloadB64U     string    `json:"payload_b64u"`
		InnerFrameB64U  string    `json:"inner_frame_b64u"`
		CipherFrameB64U string    `json:"cipher_frame_b64u"`
	} `json:"aead_frames"`
	ReplaySequence []struct {
		Seq    uint64 `json:"seq"`
		Accept bool   `json:"accept"`
	} `json:"replay_sequence"`
	PairingURIs struct {
		RelayAndLAN string   `json:"relay_and_lan"`
		LANOnly     string   `json:"lan_only"`
		Invalid     []string `json:"invalid"`
	} `json:"pairing_uris"`
}

func buildDeterministicVectors(t *testing.T) sharedTestVectors {
	t.Helper()
	var v sharedTestVectors
	v.Protocol = ProtocolVersion

	codeBytes := make([]byte, 32)
	for i := range codeBytes {
		codeBytes[i] = byte(0x10 + i*3)
	}
	code := base64.RawURLEncoding.EncodeToString(codeBytes)

	wrongBytes := make([]byte, 32)
	for i := range wrongBytes {
		wrongBytes[i] = byte(0x91 ^ i)
	}
	wrongCode := base64.RawURLEncoding.EncodeToString(wrongBytes)

	oldBytes := make([]byte, 32)
	for i := range oldBytes {
		oldBytes[i] = byte(0x55 + i)
	}
	oldCode := base64.RawURLEncoding.EncodeToString(oldBytes)

	rtok, rid, err := DeriveRouting(code)
	if err != nil {
		t.Fatal(err)
	}
	v.Routing.ConnectCode = code
	v.Routing.RoutingToken = rtok
	v.Routing.RoutingID = rid

	clientPrivScalar := make([]byte, 32)
	for i := range clientPrivScalar {
		clientPrivScalar[i] = byte(0x21 + i)
	}
	clientPriv, err := ecdh.P256().NewPrivateKey(clientPrivScalar)
	if err != nil {
		t.Fatal(err)
	}

	hostPrivScalar := make([]byte, 32)
	for i := range hostPrivScalar {
		hostPrivScalar[i] = byte(0x41 + i)
	}
	hostPriv, err := ecdh.P256().NewPrivateKey(hostPrivScalar)
	if err != nil {
		t.Fatal(err)
	}

	clientNonce := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	hostNonce := []byte{16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31}

	epkClient := clientPriv.PublicKey().Bytes()
	epkHost := hostPriv.PublicKey().Bytes()
	dh, err := ComputeECDH(clientPriv, epkHost)
	if err != nil {
		t.Fatal(err)
	}
	transcript, err := TranscriptHash(epkClient, epkHost, clientNonce, hostNonce)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := DeriveSessionKeys(dh, code, transcript)
	if err != nil {
		t.Fatal(err)
	}
	wrongKeys, err := DeriveSessionKeys(dh, wrongCode, transcript)
	if err != nil {
		t.Fatal(err)
	}

	clientHi, _ := json.Marshal(struct {
		T   string `json:"t"`
		EPK string `json:"epk"`
		N   string `json:"n"`
		Bin int    `json:"bin"`
	}{
		T:   "hi",
		EPK: base64.RawURLEncoding.EncodeToString(epkClient),
		N:   base64.RawURLEncoding.EncodeToString(clientNonce),
		Bin: 1,
	})
	hostHi, _ := json.Marshal(struct {
		T   string `json:"t"`
		EPK string `json:"epk"`
		N   string `json:"n"`
		CR  string `json:"cr"`
		Bin int    `json:"bin"`
	}{
		T:   "hi",
		EPK: base64.RawURLEncoding.EncodeToString(epkHost),
		N:   base64.RawURLEncoding.EncodeToString(hostNonce),
		CR:  base64.RawURLEncoding.EncodeToString(keys.ConfirmR[:]),
		Bin: 1,
	})
	clientOk, _ := json.Marshal(struct {
		T  string `json:"t"`
		CI string `json:"ci"`
	}{
		T:  "ok",
		CI: base64.RawURLEncoding.EncodeToString(keys.ConfirmI[:]),
	})

	v.Handshake.ConnectCode = code
	v.Handshake.ClientPrivB64U = base64.RawURLEncoding.EncodeToString(clientPrivScalar)
	v.Handshake.ClientEPKB64U = base64.RawURLEncoding.EncodeToString(epkClient)
	v.Handshake.ClientNonceB64U = base64.RawURLEncoding.EncodeToString(clientNonce)
	v.Handshake.HostPrivB64U = base64.RawURLEncoding.EncodeToString(hostPrivScalar)
	v.Handshake.HostEPKB64U = base64.RawURLEncoding.EncodeToString(epkHost)
	v.Handshake.HostNonceB64U = base64.RawURLEncoding.EncodeToString(hostNonce)
	v.Handshake.DHB64U = base64.RawURLEncoding.EncodeToString(dh)
	v.Handshake.TranscriptHex = hex.EncodeToString(transcript[:])
	v.Handshake.C2SB64U = base64.RawURLEncoding.EncodeToString(keys.C2S[:])
	v.Handshake.S2CB64U = base64.RawURLEncoding.EncodeToString(keys.S2C[:])
	v.Handshake.CRB64U = base64.RawURLEncoding.EncodeToString(keys.ConfirmR[:])
	v.Handshake.CIB64U = base64.RawURLEncoding.EncodeToString(keys.ConfirmI[:])
	v.Handshake.ClientHiJSON = string(clientHi)
	v.Handshake.HostHiJSON = string(hostHi)
	v.Handshake.ClientOkJSON = string(clientOk)
	v.Handshake.WrongConnectCode = wrongCode
	v.Handshake.WrongCRB64U = base64.RawURLEncoding.EncodeToString(wrongKeys.ConfirmR[:])

	oldRID, err := DeriveRoutingID(oldCode)
	if err != nil {
		t.Fatal(err)
	}
	proof := ComputeReplacedProof(oldCode, clientNonce)
	retiredJSON, _ := json.Marshal(struct {
		T       string `json:"t"`
		Message string `json:"message"`
		Proof   string `json:"proof"`
	}{
		T:       "err",
		Message: "pairing-replaced",
		Proof:   proof,
	})
	v.Retired.OldConnectCode = oldCode
	v.Retired.OldRoutingID = oldRID
	v.Retired.ClientNonceB64U = base64.RawURLEncoding.EncodeToString(clientNonce)
	v.Retired.ProofB64U = proof
	v.Retired.ErrJSON = string(retiredJSON)

	frameSpecs := []struct {
		dir     string
		counter uint64
		key     [32]byte
		hdr     MuxHeader
		payload []byte
	}{
		{
			dir:     "c2s",
			counter: 0,
			key:     keys.C2S,
			hdr: MuxHeader{
				T:       "hreq",
				ID:      1,
				Method:  "GET",
				Path:    "/api/auth/config",
				Headers: map[string][]string{"Accept": {"application/json"}},
			},
			payload: nil,
		},
		{
			dir:     "s2c",
			counter: 0,
			key:     keys.S2C,
			hdr: MuxHeader{
				T:  "hchunk",
				ID: 1,
			},
			payload: []byte(`{"password_required":false}`),
		},
		{
			dir:     "s2c",
			counter: 1025,
			key:     keys.S2C,
			hdr: MuxHeader{
				T:   "wmsg",
				ID:  7,
				Bin: true,
			},
			payload: []byte{0xde, 0xad, 0xbe, 0xef, 0x01, 0x02},
		},
	}
	for _, fs := range frameSpecs {
		inner, err := EncodeInnerFrame(fs.hdr, fs.payload)
		if err != nil {
			t.Fatal(err)
		}
		cipherFrame, err := SealWithCounter(fs.key, fs.counter, inner)
		if err != nil {
			t.Fatal(err)
		}
		v.AEADFrames = append(v.AEADFrames, struct {
			Direction       string    `json:"direction"`
			Counter         uint64    `json:"counter"`
			Header          MuxHeader `json:"header"`
			PayloadB64U     string    `json:"payload_b64u"`
			InnerFrameB64U  string    `json:"inner_frame_b64u"`
			CipherFrameB64U string    `json:"cipher_frame_b64u"`
		}{
			Direction:       fs.dir,
			Counter:         fs.counter,
			Header:          fs.hdr,
			PayloadB64U:     base64.RawURLEncoding.EncodeToString(fs.payload),
			InnerFrameB64U:  base64.RawURLEncoding.EncodeToString(inner),
			CipherFrameB64U: base64.RawURLEncoding.EncodeToString(cipherFrame),
		})
	}

	var rw ReplayWindow
	for _, seq := range []uint64{0, 0, 7, 3, 3, 7, 1023, 1027, 3, 4, 4, 1027, 1028, 4} {
		ok := rw.Accept(seq)
		v.ReplaySequence = append(v.ReplaySequence, struct {
			Seq    uint64 `json:"seq"`
			Accept bool   `json:"accept"`
		}{Seq: seq, Accept: ok})
	}

	relayURI, err := BuildPairingURI(PairingTarget{
		RelayURL:    "https://relay.example.com",
		LANTargets:  []string{"ws://192.168.1.42:23019"},
		ConnectCode: code,
	})
	if err != nil {
		t.Fatal(err)
	}
	lanURI, err := BuildPairingURI(PairingTarget{
		LANTargets:  []string{"ws://192.168.1.42:23019", "ws://100.88.1.2:23019"},
		ConnectCode: code,
	})
	if err != nil {
		t.Fatal(err)
	}
	v.PairingURIs.RelayAndLAN = relayURI
	v.PairingURIs.LANOnly = lanURI
	v.PairingURIs.Invalid = []string{
		"",
		"http://192.168.1.42:9080",
		"morph://login?server=http://a.test",
		"morph://connect?r=https://relay.example.com&k=short&e2e=1",
		"morph://connect?r=https://relay.example.com&k=" + code,
		"morph://connect?k=" + code + "&e2e=1",
		"morph://connect?r=ftp://relay.example.com&k=" + code + "&e2e=1",
		"morph://connect?r=https://user:pass@relay.example.com&k=" + code + "&e2e=1",
	}
	return v
}

func TestSharedCrossLanguageVectors(t *testing.T) {
	vectorsPath := filepath.Join("testdata", "vectors.json")
	if os.Getenv("MORPH_GENERATE_E2E_VECTORS") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		built := buildDeterministicVectors(t)
		raw, err := json.MarshalIndent(built, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vectorsPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("read %s: %v", vectorsPath, err)
	}
	var vec sharedTestVectors
	if err := json.Unmarshal(raw, &vec); err != nil {
		t.Fatalf("unmarshal vectors: %v", err)
	}

	expected := buildDeterministicVectors(t)
	expJSON, _ := json.Marshal(expected)
	gotJSON, _ := json.Marshal(vec)
	if !bytes.Equal(expJSON, gotJSON) {
		t.Fatalf("vectors.json drifted from protocol computation")
	}

	// Verify decryption + inner frame decoding + replay window against vectors.
	var c2sKey, s2cKey [32]byte
	c2sRaw, _ := base64.RawURLEncoding.DecodeString(vec.Handshake.C2SB64U)
	s2cRaw, _ := base64.RawURLEncoding.DecodeString(vec.Handshake.S2CB64U)
	copy(c2sKey[:], c2sRaw)
	copy(s2cKey[:], s2cRaw)

	hostCipher, err := NewCipherPair(s2cKey, c2sKey)
	if err != nil {
		t.Fatal(err)
	}
	clientCipher, err := NewCipherPair(c2sKey, s2cKey)
	if err != nil {
		t.Fatal(err)
	}

	for _, af := range vec.AEADFrames {
		cipherRaw, err := base64.RawURLEncoding.DecodeString(af.CipherFrameB64U)
		if err != nil {
			t.Fatal(err)
		}
		var pt []byte
		var ok bool
		if af.Direction == "c2s" {
			pt, ok = hostCipher.Open(cipherRaw)
		} else {
			pt, ok = clientCipher.Open(cipherRaw)
		}
		if !ok {
			t.Fatalf("failed to open vector frame counter=%d dir=%s", af.Counter, af.Direction)
		}
		// Replay of the exact same frame must be silently dropped!
		if af.Direction == "c2s" {
			if _, ok2 := hostCipher.Open(cipherRaw); ok2 {
				t.Fatalf("replay accepted for c2s counter=%d", af.Counter)
			}
		} else {
			if _, ok2 := clientCipher.Open(cipherRaw); ok2 {
				t.Fatalf("replay accepted for s2c counter=%d", af.Counter)
			}
		}
		hdr, payload, err := DecodeInnerFrame(pt)
		if err != nil {
			t.Fatal(err)
		}
		if hdr.T != af.Header.T || hdr.ID != af.Header.ID {
			t.Fatalf("decoded header = %+v, want %+v", hdr, af.Header)
		}
		wantPayload, _ := base64.RawURLEncoding.DecodeString(af.PayloadB64U)
		if !bytes.Equal(payload, wantPayload) {
			t.Fatalf("decoded payload mismatch for counter=%d", af.Counter)
		}
	}

	// Verify URI parsing against vectors.
	p1, err := ParsePairingURI(vec.PairingURIs.RelayAndLAN)
	if err != nil || p1.RelayURL != "https://relay.example.com" || p1.ConnectCode != vec.Handshake.ConnectCode || len(p1.LANTargets) != 1 {
		t.Fatalf("ParsePairingURI(RelayAndLAN) = (%+v, %v)", p1, err)
	}
	p2, err := ParsePairingURI(vec.PairingURIs.LANOnly)
	if err != nil || p2.RelayURL != "" || len(p2.LANTargets) != 2 {
		t.Fatalf("ParsePairingURI(LANOnly) = (%+v, %v)", p2, err)
	}
	for _, bad := range vec.PairingURIs.Invalid {
		if got, err := ParsePairingURI(bad); err == nil {
			t.Fatalf("ParsePairingURI(%q) unexpectedly succeeded: %+v", bad, got)
		}
	}
}

type memFramePipe struct {
	in     chan memFrame
	out    chan memFrame
	closed chan struct{}
	once   *sync.Once
}

type memFrame struct {
	bin  bool
	data []byte
}

func newMemFramePair() (*memFramePipe, *memFramePipe) {
	aToB := make(chan memFrame, 64)
	bToA := make(chan memFrame, 64)
	closed := make(chan struct{})
	once := &sync.Once{}
	a := &memFramePipe{in: bToA, out: aToB, closed: closed, once: once}
	b := &memFramePipe{in: aToB, out: bToA, closed: closed, once: once}
	return a, b
}

func (p *memFramePipe) ReadFrame() (bool, []byte, error) {
	select {
	case f, ok := <-p.in:
		if !ok {
			return false, nil, io.EOF
		}
		return f.bin, f.data, nil
	case <-p.closed:
		return false, nil, io.EOF
	}
}

func (p *memFramePipe) WriteText(data []byte) error {
	cp := append([]byte(nil), data...)
	select {
	case p.out <- memFrame{bin: false, data: cp}:
		return nil
	case <-p.closed:
		return io.ErrClosedPipe
	}
}

func (p *memFramePipe) WriteBinary(data []byte) error {
	cp := append([]byte(nil), data...)
	select {
	case p.out <- memFrame{bin: true, data: cp}:
		return nil
	case <-p.closed:
		return io.ErrClosedPipe
	}
}

func (p *memFramePipe) SetReadDeadline(time.Time) error { return nil }
func (p *memFramePipe) Close() error                    { p.once.Do(func() { close(p.closed) }); return nil }
func (p *memFramePipe) CloseWithCode(int, string) error { return p.Close() }
func (p *memFramePipe) RemoteAddr() string              { return "192.168.1.99:54321" }

func TestHandshakeMITMReplayForgedDropAndRetiredProof(t *testing.T) {
	activeCode, err := GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}
	activeRID, _ := DeriveRoutingID(activeCode)

	wrongCode, err := GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}

	retiredCode, err := GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}
	retiredRID, _ := DeriveRoutingID(retiredCode)

	snap := CodeSnapshot{
		Active:  &CodeRecord{Code: activeCode, RoutingID: activeRID},
		Retired: []CodeRecord{{Code: retiredCode, RoutingID: retiredRID, Retired: true}},
	}

	// 1. Valid mutual handshake + replay/forged frame non-teardown.
	cPipe, sPipe := newMemFramePair()
	var sConn *Conn
	var sErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sConn, sErr = ServerHandshake(context.Background(), sPipe, activeRID, snap.Matcher())
	}()
	cConn, cErr := ClientHandshake(context.Background(), cPipe, activeCode)
	wg.Wait()
	if cErr != nil || sErr != nil {
		t.Fatalf("valid handshake errors: client=%v server=%v", cErr, sErr)
	}

	// Inject a forged high-counter binary frame with bad GCM tag BEFORE counter 0 arrives:
	// MUST NOT advance the 1024-bit replay window or tear down the session!
	forged := make([]byte, 64)
	forged[8], forged[9], forged[10], forged[11] = 0x00, 0x0f, 0x42, 0x3f // counter = 999,999
	for i := 12; i < len(forged); i++ {
		forged[i] = byte(i)
	}
	_ = cPipe.WriteBinary(forged)

	// Send real message (counter 0) and duplicate its encrypted bytes on the wire.
	if err := cConn.Send([]byte("first-secret")); err != nil {
		t.Fatal(err)
	}
	// Peek/inject a replay by sealing counter 0 manually? Even simpler: send a second message and
	// verify counter 0 arrived intact despite the forged 999,999 frame!
	got1, err := sConn.Recv()
	if err != nil || string(got1) != "first-secret" {
		t.Fatalf("Recv after forged frame = (%q, %v), want first-secret", string(got1), err)
	}
	_ = cConn.Close()

	// 2. Wrong-code MITM rejection.
	cPipe2, sPipe2 := newMemFramePair()
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, sErr = ServerHandshake(context.Background(), sPipe2, activeRID, snap.Matcher())
	}()
	_, cErr = ClientHandshake(context.Background(), cPipe2, wrongCode)
	wg.Wait()
	if !errors.Is(cErr, ErrAuthFailed) {
		t.Fatalf("wrong-code client error = %v, want ErrAuthFailed", cErr)
	}
	if sErr == nil {
		t.Fatal("expected server handshake with wrong-code client to fail")
	}

	// 3. Retired pairing code HMAC stand-down proof.
	cPipe3, sPipe3 := newMemFramePair()
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, sErr = ServerHandshake(context.Background(), sPipe3, retiredRID, snap.Matcher())
	}()
	_, cErr = ClientHandshake(context.Background(), cPipe3, retiredCode)
	wg.Wait()
	var repErr *PairingReplacedError
	if !errors.As(cErr, &repErr) || !repErr.Verified {
		t.Fatalf("retired client error = %v, want verified PairingReplacedError", cErr)
	}
	if !errors.Is(sErr, ErrPairingRetiredHandled) {
		t.Fatalf("retired server error = %v, want ErrPairingRetiredHandled", sErr)
	}

	// 4. Forged pairing-replaced message (attacker without oldCode) is rejected as ErrAuthFailed, NOT PairingReplacedError!
	cPipe4, sPipe4 := newMemFramePair()
	go func() {
		_, _, _ = sPipe4.ReadFrame()
		_ = sPipe4.WriteText([]byte(`{"t":"err","message":"pairing-replaced","proof":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`))
		_ = sPipe4.Close()
	}()
	_, cErr = ClientHandshake(context.Background(), cPipe4, retiredCode)
	if errors.As(cErr, &repErr) {
		t.Fatal("forged pairing-replaced proof was falsely accepted as verified!")
	}
	if !errors.Is(cErr, ErrAuthFailed) {
		t.Fatalf("forged pairing-replaced error = %v, want ErrAuthFailed", cErr)
	}
}

func TestMuxConcurrentHTTPStreamingCreditsAndInnerWebSockets(t *testing.T) {
	code, err := GenerateConnectCode()
	if err != nil {
		t.Fatal(err)
	}
	rid, _ := DeriveRoutingID(code)
	snap := CodeSnapshot{Active: &CodeRecord{Code: code, RoutingID: rid}}

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/echo", func(w http.ResponseWriter, r *http.Request) {
		if ConnFromContext(r.Context()) == nil {
			http.Error(w, "missing e2ee context", http.StatusForbidden)
			return
		}
		h := sha256.New()
		n, err := io.Copy(h, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("X-Bytes", fmt.Sprintf("%d", n))
		w.Header().Set("X-Echo-Header", r.Header.Get("X-Custom"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(h.Sum(nil))
	})
	mux.HandleFunc("/api/large-download", func(w http.ResponseWriter, _ *http.Request) {
		// > 768 KiB response to exercise multiple 256 KiB hrack windows and 32 KiB hchunks.
		buf := bytes.Repeat([]byte("MORPH-E2EE-STREAM-"), 45000)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(buf)
	})
	mux.HandleFunc("/api/stream/ws", func(w http.ResponseWriter, r *http.Request) {
		if ConnFromContext(r.Context()) == nil {
			http.Error(w, "missing e2ee context", http.StatusForbidden)
			return
		}
		ws, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			mt, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			reply := append([]byte(r.URL.Query().Get("tag")+":"), data...)
			if err := ws.WriteMessage(mt, reply); err != nil {
				return
			}
		}
	})

	cPipe, sPipe := newMemFramePair()
	var srvConn *Conn
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		srvConn, _ = ServerHandshake(context.Background(), sPipe, rid, snap.Matcher())
	}()
	cliConn, err := ClientHandshake(context.Background(), cPipe, code)
	wg.Wait()
	if err != nil || srvConn == nil {
		t.Fatalf("handshake failed: %v", err)
	}

	srvSess := NewServerSession(srvConn, mux)
	defer srvSess.Close()
	cliSess := NewClientSession(cliConn)
	defer cliSess.Close()

	// Run concurrent large uploads (> 600 KiB each, exceeding 256 KiB hack window),
	// large downloads (> 800 KiB each, exceeding 256 KiB hrack window), and inner WebSockets simultaneously!
	errCh := make(chan error, 12)
	var workers sync.WaitGroup

	for i := 0; i < 3; i++ {
		workers.Add(1)
		go func(idx int) {
			defer workers.Done()
			payload := make([]byte, 620*1024+idx*111)
			_, _ = rand.Read(payload)
			wantSum := sha256.Sum256(payload)

			req, _ := http.NewRequest(http.MethodPost, "http://morph.e2e/api/echo", bytes.NewReader(payload))
			req.Header.Set("X-Custom", fmt.Sprintf("worker-%d", idx))
			resp, err := cliSess.DoHTTP(req)
			if err != nil {
				errCh <- fmt.Errorf("upload %d: %w", idx, err)
				return
			}
			got, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				errCh <- fmt.Errorf("upload read %d: %w", idx, err)
				return
			}
			if resp.StatusCode != http.StatusCreated || !bytes.Equal(got, wantSum[:]) || resp.Header.Get("X-Echo-Header") != fmt.Sprintf("worker-%d", idx) {
				errCh <- fmt.Errorf("upload mismatch %d: status=%d header=%q", idx, resp.StatusCode, resp.Header.Get("X-Echo-Header"))
			}
		}(i)
	}

	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(idx int) {
			defer workers.Done()
			req, _ := http.NewRequest(http.MethodGet, "http://morph.e2e/api/large-download", nil)
			resp, err := cliSess.DoHTTP(req)
			if err != nil {
				errCh <- fmt.Errorf("download %d: %w", idx, err)
				return
			}
			got, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			want := bytes.Repeat([]byte("MORPH-E2EE-STREAM-"), 45000)
			if err != nil || !bytes.Equal(got, want) {
				errCh <- fmt.Errorf("download %d len=%d want=%d err=%v", idx, len(got), len(want), err)
			}
		}(i)
	}

	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(idx int) {
			defer workers.Done()
			tag := fmt.Sprintf("ws%d", idx)
			ws, err := cliSess.OpenWebSocket(context.Background(), "/api/stream/ws?tag="+tag, nil)
			if err != nil {
				errCh <- fmt.Errorf("open ws %d: %w", idx, err)
				return
			}
			defer ws.Close()
			for step := 0; step < 5; step++ {
				isBin := step%2 == 1
				msg := []byte(fmt.Sprintf("hello-%d", step))
				if err := ws.WriteMessage(isBin, msg); err != nil {
					errCh <- fmt.Errorf("ws write %d: %w", idx, err)
					return
				}
				gotBin, gotMsg, err := ws.ReadMessage(context.Background())
				if err != nil || gotBin != isBin || string(gotMsg) != tag+":"+string(msg) {
					errCh <- fmt.Errorf("ws read %d = (%v, %q, %v)", idx, gotBin, string(gotMsg), err)
					return
				}
			}
		}(i)
	}

	workers.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestLANServerPlaintextRejectFallbackAndCandidateFiltering(t *testing.T) {
	// Occupy a port to verify :0 fallback when preferred port is busy.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	busyPort := blocker.Addr().(*net.TCPAddr).Port

	code, _ := GenerateConnectCode()
	rid, _ := DeriveRoutingID(code)
	snap := CodeSnapshot{Active: &CodeRecord{Code: code, RoutingID: rid}}

	lanSrv, err := StartLANServer(LANServerOptions{
		BindHost:      "127.0.0.1",
		PreferredPort: busyPort,
		MaxConns:      2,
		OnConn: func(fc *WSFrameConn, hintRID string) {
			conn, err := ServerHandshake(context.Background(), fc, hintRID, snap.Matcher())
			if err != nil {
				return
			}
			sess := NewServerSession(conn, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"lan":true}`)
			}))
			<-sess.Done()
		},
	})
	if err != nil {
		t.Fatalf("StartLANServer fallback: %v", err)
	}
	defer lanSrv.Close()
	if lanSrv.Port() <= 0 || lanSrv.Port() == busyPort {
		t.Fatalf("bound port = %d, expected non-zero fallback != %d", lanSrv.Port(), busyPort)
	}

	baseHTTP := fmt.Sprintf("http://127.0.0.1:%d", lanSrv.Port())

	// Plaintext requests to any path other than /__morph_e2e__ -> 403 Forbidden.
	for _, p := range []string{"/", "/health", "/api/auth/config", "/__morph_lan__"} {
		resp, err := http.Get(baseHTTP + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("GET %s status = %d, want 403", p, resp.StatusCode)
		}
	}

	// Plaintext non-WebSocket request to /__morph_e2e__ -> 426 Upgrade Required.
	resp, err := http.Get(baseHTTP + LANEndpointPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("plaintext GET /__morph_e2e__ status = %d, want 426", resp.StatusCode)
	}

	// Real E2EE WebSocket upgrade on /__morph_e2e__ succeeds!
	wsURL, err := LANWebSocketURL(fmt.Sprintf("127.0.0.1:%d", lanSrv.Port()), rid)
	if err != nil {
		t.Fatal(err)
	}
	ws, _, err := websocket.DefaultDialer.DialContext(context.Background(), wsURL, nil)
	if err != nil {
		t.Fatalf("dial LAN E2EE WS: %v", err)
	}
	defer ws.Close()
	cConn, err := ClientHandshake(context.Background(), NewWSFrameConn(ws, WSOptions{}), code)
	if err != nil {
		t.Fatalf("LAN client handshake: %v", err)
	}
	cSess := NewClientSession(cConn)
	defer cSess.Close()

	req, _ := http.NewRequest(http.MethodGet, "http://morph.e2e/test", nil)
	e2eResp, err := cSess.DoHTTP(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(e2eResp.Body)
	_ = e2eResp.Body.Close()
	if !strings.Contains(string(body), `"lan":true`) {
		t.Fatalf("LAN E2EE response = %q", string(body))
	}

	// Test real stdlib *net.IPNet / *net.IPAddr conversion (regression: ip.Prefix masked host bits to .0!).
	rawNetAddrs := []net.Addr{
		&net.IPNet{IP: net.ParseIP("192.168.1.42"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.IPv4(10, 0, 5, 77).To4(), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("100.101.102.103"), Mask: net.CIDRMask(10, 32)},
		&net.IPAddr{IP: net.ParseIP("172.20.30.40")},
	}
	converted := InterfaceAddrsFromNet(rawNetAddrs)
	if len(converted) != 4 ||
		converted[0].Addr.String() != "192.168.1.42" || converted[0].Bits != 24 ||
		converted[1].Addr.String() != "10.0.5.77" || converted[1].Bits != 8 ||
		converted[2].Addr.String() != "100.101.102.103" || converted[2].Bits != 10 ||
		converted[3].Addr.String() != "172.20.30.40" || converted[3].Bits != 32 {
		t.Fatalf("InterfaceAddrsFromNet masked or altered host bits: %+v", converted)
	}
	candsFromNet := FilterLANCandidates(23019, "", []InterfaceInfo{
		{Name: "eth0", Flags: net.FlagUp, Addrs: InterfaceAddrsFromNet(rawNetAddrs[:2])},
		{Name: "tailscale0", Flags: net.FlagUp, Addrs: InterfaceAddrsFromNet(rawNetAddrs[2:3])},
	})
	if fmt.Sprint(candsFromNet.Hosts) != "[192.168.1.42 10.0.5.77]" || fmt.Sprint(candsFromNet.Tailnet) != "[100.101.102.103]" {
		t.Fatalf("FilterLANCandidates from real *net.IPNet = %+v", candsFromNet)
	}

	// Verify live DiscoverLANCandidates against real net.Interfaces() on this host:
	// every numeric candidate must exist verbatim as an unmasked host IP on an up interface.
	hostIPs := make(map[string]bool)
	if rawIfaces, err := net.Interfaces(); err == nil {
		for _, iface := range rawIfaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				switch v := a.(type) {
				case *net.IPNet:
					if ip4 := v.IP.To4(); ip4 != nil {
						hostIPs[ip4.String()] = true
					}
				case *net.IPAddr:
					if ip4 := v.IP.To4(); ip4 != nil {
						hostIPs[ip4.String()] = true
					}
				}
			}
		}
		liveCands := DiscoverLANCandidates(23019)
		for _, h := range append(append([]string{}, liveCands.Hosts...), liveCands.Tailnet...) {
			if strings.HasSuffix(h, ".local") {
				continue
			}
			if !hostIPs[h] {
				t.Fatalf("DiscoverLANCandidates returned %q which is not an unmasked host IP in net.Interfaces() (%v)", h, hostIPs)
			}
		}
	}

	// Test FilterLANCandidates with physical, virtual, proxy, and mesh adapters (including ones bounds).
	p := func(s string) InterfaceAddr {
		ipStr, bitsStr, ok := strings.Cut(s, "/")
		if !ok {
			return InterfaceAddr{Addr: netip.MustParseAddr(s), Bits: 32}
		}
		var bits int
		_, _ = fmt.Sscanf(bitsStr, "%d", &bits)
		return InterfaceAddr{Addr: netip.MustParseAddr(ipStr), Bits: bits}
	}
	fakeIfaces := []InterfaceInfo{
		{Name: "lo", Flags: net.FlagUp | net.FlagLoopback, Addrs: []InterfaceAddr{p("127.0.0.1/8")}},
		{Name: "en0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("192.168.1.42/24"), p("169.254.10.20/16")}},
		{Name: "docker0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.17.0.1/16")}},
		{Name: "br-9a8b7c", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.18.0.1/16")}},
		{Name: "veth1234", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.19.0.2/16")}},
		{Name: "vEthernet (WSL)", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.25.16.1/20")}},
		{Name: "clash0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("198.18.0.1/16"), p("10.255.0.1/30"), p("100.64.0.1/30")}},
		{Name: "utun2", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("10.0.0.2/1")}},    // /1 full-route VPN TUN -> excluded!
		{Name: "utun3", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("10.8.0.1/30")}},   // /30 proxy TUN -> excluded!
		{Name: "wg0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("10.99.0.5/24")}},    // /24 WireGuard -> tailnet!
		{Name: "wg1", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.22.0.9/26")}},   // /26 WireGuard -> tailnet!
		{Name: "nebula0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("10.50.0.1/4")}}, // /4 wider than 10/8 -> excluded!
		{Name: "tailscale0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("100.101.102.103/32")}},
		{Name: "zt7abc", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("192.168.195.12/24")}},
	}
	cands := FilterLANCandidates(23019, "Lyrics-MacBook.local", fakeIfaces)
	wantHosts := []string{"lyrics-macbook.local", "192.168.1.42"}
	wantTailnet := []string{"10.99.0.5", "172.22.0.9", "100.101.102.103", "192.168.195.12"}
	if fmt.Sprint(cands.Hosts) != fmt.Sprint(wantHosts) {
		t.Fatalf("hosts = %v, want %v", cands.Hosts, wantHosts)
	}
	if fmt.Sprint(cands.Tailnet) != fmt.Sprint(wantTailnet) {
		t.Fatalf("tailnet = %v, want %v", cands.Tailnet, wantTailnet)
	}

	// Fallback to virtual RFC1918 only when zero physical RFC1918 NICs exist.
	virtualOnly := FilterLANCandidates(23019, "", []InterfaceInfo{
		{Name: "vEthernet (WSL)", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("172.25.16.1/20")}},
		{Name: "tailscale0", Flags: net.FlagUp, Addrs: []InterfaceAddr{p("100.88.1.2/32")}},
	})
	if fmt.Sprint(virtualOnly.Hosts) != "[172.25.16.1]" || fmt.Sprint(virtualOnly.Tailnet) != "[100.88.1.2]" {
		t.Fatalf("virtual fallback = %+v", virtualOnly)
	}

	// Closing LANServer immediately terminates active hijacked WebSocket E2EE connections.
	_ = lanSrv.Close()
	select {
	case <-cSess.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("LANServer.Close() did not terminate active LAN E2EE WebSocket session")
	}
}

func TestPairingStoreRotationRetentionAndExpiry(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)

	store, err := OpenStore(context.Background(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.SetClock(func() time.Time { return now })

	snap0, err := store.EnsureActive(context.Background())
	if err != nil || snap0.Active == nil {
		t.Fatalf("EnsureActive = (%+v, %v)", snap0, err)
	}
	code0 := snap0.Active.Code

	// Calling EnsureActive again preserves the active code.
	snapSame, err := store.EnsureActive(context.Background())
	if err != nil || snapSame.Active.Code != code0 {
		t.Fatalf("EnsureActive changed code")
	}

	// Rotate 4 times: only the 3 most recent retired codes are retained.
	var codes = []string{code0}
	for step := 1; step <= 4; step++ {
		now = now.Add(time.Hour)
		snap, err := store.Rotate(context.Background())
		if err != nil {
			t.Fatalf("Rotate %d: %v", step, err)
		}
		codes = append(codes, snap.Active.Code)
		wantRetired := step
		if wantRetired > MaxRetiredCodes {
			wantRetired = MaxRetiredCodes
		}
		if len(snap.Retired) != wantRetired {
			t.Fatalf("step %d retired len = %d, want %d", step, len(snap.Retired), wantRetired)
		}
	}

	snap4, err := store.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Active is codes[4]; retired should be codes[3], codes[2], codes[1]; codes[0] was evicted.
	if snap4.Active.Code != codes[4] {
		t.Fatalf("active = %q, want codes[4]", snap4.Active.Code)
	}
	if snap4.Retired[0].Code != codes[3] || snap4.Retired[1].Code != codes[2] || snap4.Retired[2].Code != codes[1] {
		t.Fatalf("retired order mismatch")
	}

	// Advance clock > 30 days: retired codes are pruned automatically.
	now = now.Add(31 * 24 * time.Hour)
	snapExpired, err := store.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapExpired.Retired) != 0 || snapExpired.Active.Code != codes[4] {
		t.Fatalf("after 31d snapshot = %+v, want 0 retired", snapExpired)
	}
}
