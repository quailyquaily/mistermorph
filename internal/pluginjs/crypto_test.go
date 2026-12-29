package pluginjs

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"golang.org/x/crypto/curve25519"
)

const cryptoTestModule = `
export async function run() {}
export async function call(host, req) {
  return await host.crypto[req.method](...(req.args || []));
}
export function shape(host) {
  return { frozen: Object.isFrozen(host.crypto), methods: Object.keys(host.crypto).sort() };
}
`

type cryptoHostOptions struct {
	// channel makes the module the plugin's channel module; otherwise it is a plain module.
	channel      bool
	maxFileBytes int64
	noCacheDir   bool
	// cacheDir is the file cache folder to give the host as it is, in place of a new one.
	cacheDir string
}

// startCryptoHost starts a module whose call hook runs one host.crypto method, and returns the
// host with the file cache folder it was given.
func startCryptoHost(t *testing.T, o cryptoHostOptions) (*Host, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "cryptotest")
	manifest := `{"name":"cryptotest"}`
	if o.channel {
		manifest = fmt.Sprintf(`{"name":"cryptotest","channel":{"id":"crypto_chan","entry":"mod.js","contact_prefixes":["cryptochan:"],"max_file_bytes":%d,"capabilities":["dm","files"]}}`, o.maxFileBytes)
	}
	writeTestPluginFile(t, filepath.Join(root, plugins.NativeManifest), manifest)
	writeTestPluginFile(t, filepath.Join(root, "mod.js"), cryptoTestModule)
	p, err := plugins.Load(root, plugins.LoadOptions{DataDir: filepath.Join(t.TempDir(), "data")})
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := o.cacheDir
	if !o.noCacheDir && cacheDir == "" {
		// The cache is reached through a symlink, as on a machine whose temporary folder is one.
		realCache := filepath.Join(t.TempDir(), "real-cache")
		if err := os.MkdirAll(realCache, 0o700); err != nil {
			t.Fatal(err)
		}
		cacheDir = filepath.Join(t.TempDir(), "cache")
		if err := os.Symlink(realCache, cacheDir); err != nil {
			t.Fatal(err)
		}
	}
	opts := Options{Plugin: p, FileCacheDir: cacheDir, StateFile: "crypto_state.json"}
	if !o.channel {
		opts.Entry = "mod.js"
	}
	host, err := Start(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	return host, cacheDir
}

func cryptoCall(host *Host, out any, method string, args ...any) error {
	return host.CallHook(context.Background(), "call", map[string]any{"method": method, "args": args}, out)
}

func mustCryptoString(t *testing.T, host *Host, method string, args ...any) string {
	t.Helper()
	var out string
	if err := cryptoCall(host, &out, method, args...); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func wantCryptoError(t *testing.T, host *Host, wantText, method string, args ...any) {
	t.Helper()
	var out any
	err := cryptoCall(host, &out, method, args...)
	if err == nil {
		t.Fatalf("%s = %v, want an error with %q", method, out, wantText)
	}
	if !strings.Contains(err.Error(), wantText) {
		t.Fatalf("%s error = %q, want it to contain %q", method, err.Error(), wantText)
	}
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func b64Input(data []byte) map[string]any { return map[string]any{"base64": b64(data)} }

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	out, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	out, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("not standard base64: %q: %v", s, err)
	}
	return out
}

func TestHostCryptoShape(t *testing.T) {
	want := []string{
		"aesDecryptBase64", "aesDecryptCacheFile", "aesEncryptBase64", "aesEncryptCacheFile",
		"ed25519PrivateToX25519Base64", "ed25519PublicToX25519Base64", "ed25519SignBase64",
		"gunzipBase64", "gunzipText", "gzipBase64", "hmacSha256Base64", "hmacSha256Hex",
		"md5Hex", "randomHex", "sha256Base64URL", "sha256Hex", "x25519SharedKeyBase64",
	}
	hostDTS, err := os.ReadFile(filepath.Join("..", "..", "assets", "schema", "morph-plugin-host.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, channel := range []bool{false, true} {
		host, _ := startCryptoHost(t, cryptoHostOptions{channel: channel})
		var shape struct {
			Frozen  bool     `json:"frozen"`
			Methods []string `json:"methods"`
		}
		if err := host.CallHook(context.Background(), "shape", nil, &shape); err != nil {
			t.Fatal(err)
		}
		if !shape.Frozen {
			t.Errorf("channel=%v: host.crypto is not frozen", channel)
		}
		if strings.Join(shape.Methods, ",") != strings.Join(want, ",") {
			t.Errorf("channel=%v: host.crypto methods = %v, want %v", channel, shape.Methods, want)
		}
	}
	// Every method the runtime gives is declared, and nothing else is.
	start := strings.Index(string(hostDTS), "export interface HostCrypto {")
	if start < 0 {
		t.Fatal("morph-plugin-host.d.ts has no HostCrypto interface")
	}
	body := string(hostDTS)[start:]
	body = body[:strings.Index(body, "\n}\n")]
	var declared []string
	for _, m := range regexp.MustCompile(`(?m)^  ([A-Za-z0-9]+)\(`).FindAllStringSubmatch(body, -1) {
		declared = append(declared, m[1])
	}
	for _, name := range want {
		if !strings.Contains(body, "\n  "+name+"(") {
			t.Errorf("morph-plugin-host.d.ts HostCrypto does not declare %s", name)
		}
	}
	if len(declared) != len(want) {
		t.Errorf("morph-plugin-host.d.ts HostCrypto declares %v, the runtime gives %v", declared, want)
	}
}

func TestHostCryptoDigestsAndHMAC(t *testing.T) {
	host, _ := startCryptoHost(t, cryptoHostOptions{})
	binary := []byte{0x00, 0xff, 0x80, 0x0a, 0xc3, 0x28}
	binarySHA := sha256.Sum256(binary)
	binaryMD5 := md5.Sum(binary)
	rfc4231Key1 := bytes.Repeat([]byte{0x0b}, 20)
	const rfc4231Mac1 = "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7"
	const rfc4231Mac2 = "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"

	cases := []struct {
		name   string
		method string
		args   []any
		want   string
	}{
		{"sha256 empty text", "sha256Hex", []any{""}, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"sha256 abc", "sha256Hex", []any{"abc"}, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"sha256 abc as base64", "sha256Hex", []any{b64Input([]byte("abc"))}, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"sha256 empty base64", "sha256Hex", []any{map[string]any{"base64": ""}}, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"sha256 utf-8 text", "sha256Hex", []any{"héllo ✓"}, hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte("héllo ✓")); return s[:] }())},
		{"sha256 binary", "sha256Hex", []any{b64Input(binary)}, hex.EncodeToString(binarySHA[:])},
		{"sha256 binary, base64url without padding", "sha256Hex", []any{map[string]any{"base64": base64.RawURLEncoding.EncodeToString(binary)}}, hex.EncodeToString(binarySHA[:])},
		{"sha256 of padded base64", "sha256Hex", []any{map[string]any{"base64": "YWJj"}}, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
		{"sha256 of one byte, padded", "sha256Hex", []any{map[string]any{"base64": "+w=="}}, hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte{0xfb}); return s[:] }())},
		{"sha256 of one byte, unpadded", "sha256Hex", []any{map[string]any{"base64": "+w"}}, hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte{0xfb}); return s[:] }())},
		{"sha256 of one byte, base64url padded", "sha256Hex", []any{map[string]any{"base64": " -w== "}}, hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte{0xfb}); return s[:] }())},
		{"sha256 of two bytes, padded", "sha256Hex", []any{map[string]any{"base64": "YWI="}}, hex.EncodeToString(func() []byte { s := sha256.Sum256([]byte("ab")); return s[:] }())},
		{"md5 abc", "md5Hex", []any{"abc"}, "900150983cd24fb0d6963f7d28e17f72"},
		{"md5 empty", "md5Hex", []any{""}, "d41d8cd98f00b204e9800998ecf8427e"},
		{"md5 binary", "md5Hex", []any{b64Input(binary)}, hex.EncodeToString(binaryMD5[:])},
		{"hmac rfc4231 case 1, binary key", "hmacSha256Hex", []any{b64Input(rfc4231Key1), "Hi There"}, rfc4231Mac1},
		{"hmac rfc4231 case 2, text key", "hmacSha256Hex", []any{"Jefe", "what do ya want for nothing?"}, rfc4231Mac2},
		{"hmac rfc4231 case 2, all base64", "hmacSha256Hex", []any{b64Input([]byte("Jefe")), b64Input([]byte("what do ya want for nothing?"))}, rfc4231Mac2},
		{"hmac base64 rfc4231 case 1", "hmacSha256Base64", []any{b64Input(rfc4231Key1), "Hi There"}, b64(mustHex(t, rfc4231Mac1))},
		{"hmac base64 rfc4231 case 2", "hmacSha256Base64", []any{"Jefe", "what do ya want for nothing?"}, b64(mustHex(t, rfc4231Mac2))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mustCryptoString(t, host, tc.method, tc.args...); got != tc.want {
				t.Fatalf("%s = %q, want %q", tc.method, got, tc.want)
			}
		})
	}
	if got := mustCryptoString(t, host, "hmacSha256Base64", "Jefe", "what do ya want for nothing?"); !strings.HasSuffix(got, "=") {
		t.Errorf("hmacSha256Base64 = %q, want standard base64 with padding", got)
	}

	// The two older methods are as they were.
	wantURL := sha256.Sum256([]byte("abc"))
	if got := mustCryptoString(t, host, "sha256Base64URL", "abc"); got != base64.RawURLEncoding.EncodeToString(wantURL[:]) {
		t.Errorf("sha256Base64URL = %q", got)
	}
	if got := mustCryptoString(t, host, "randomHex"); len(got) != 32 {
		t.Errorf("randomHex() = %q, want 16 bytes", got)
	}
	if got := mustCryptoString(t, host, "randomHex", 4); len(got) != 8 {
		t.Errorf("randomHex(4) = %q, want 4 bytes", got)
	}

	errorCases := []struct {
		name   string
		method string
		args   []any
		want   string
	}{
		{"number", "sha256Hex", []any{42}, "data must be a string or { base64 }"},
		{"missing", "md5Hex", nil, "data must be a string or { base64 }"},
		{"object without base64", "sha256Hex", []any{map[string]any{"hex": "00"}}, "data must be a string or { base64 }"},
		{"bad base64", "sha256Hex", []any{map[string]any{"base64": "!!!"}}, "data is not valid base64"},
		{"padding alone", "sha256Hex", []any{map[string]any{"base64": "==="}}, "data is not valid base64"},
		{"one pad alone", "sha256Hex", []any{map[string]any{"base64": "="}}, "data is not valid base64"},
		{"too little padding", "sha256Hex", []any{map[string]any{"base64": "+w="}}, "data is not valid base64"},
		{"too much padding", "sha256Hex", []any{map[string]any{"base64": "YWI=="}}, "data is not valid base64"},
		{"padding on whole groups", "sha256Hex", []any{map[string]any{"base64": "YWJj="}}, "data is not valid base64"},
		{"padding inside", "md5Hex", []any{map[string]any{"base64": "YW=I"}}, "data is not valid base64"},
		{"hmac key of padding alone", "hmacSha256Hex", []any{map[string]any{"base64": "=="}, "x"}, "key is not valid base64"},
		{"hmac without key", "hmacSha256Hex", []any{nil, "x"}, "key must be a string or { base64 }"},
		{"hmac bad key", "hmacSha256Base64", []any{map[string]any{"base64": "a"}, "x"}, "key is not valid base64"},
	}
	for _, tc := range errorCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			wantCryptoError(t, host, tc.want, tc.method, tc.args...)
		})
	}
}

func TestHostCryptoGzip(t *testing.T) {
	host, _ := startCryptoHost(t, cryptoHostOptions{})
	gunzipGo := func(t *testing.T, encoded string) []byte {
		t.Helper()
		zr, err := gzip.NewReader(bytes.NewReader(mustB64(t, encoded)))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := out.ReadFrom(zr); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	gzipGo := func(data []byte) []byte {
		var out bytes.Buffer
		zw := gzip.NewWriter(&out)
		_, _ = zw.Write(data)
		_ = zw.Close()
		return out.Bytes()
	}
	binary := make([]byte, 3000)
	if _, err := rand.Read(binary); err != nil {
		t.Fatal(err)
	}
	const frame = `{"id":"1","action":"LIST_PENDING_MESSAGES","text":"héllo ✓"}`

	inputs := []struct {
		name  string
		input any
		want  []byte
	}{
		{"text", frame, []byte(frame)},
		{"empty", "", nil},
		{"binary", b64Input(binary), binary},
		{"repetitive", strings.Repeat("abc", 20000), []byte(strings.Repeat("abc", 20000))},
	}
	for _, tc := range inputs {
		t.Run("round trip "+tc.name, func(t *testing.T) {
			zipped := mustCryptoString(t, host, "gzipBase64", tc.input)
			if got := gunzipGo(t, zipped); !bytes.Equal(got, tc.want) {
				t.Fatalf("gzipBase64 output does not gunzip to its input (%d bytes, want %d)", len(got), len(tc.want))
			}
			if got := mustB64(t, mustCryptoString(t, host, "gunzipBase64", zipped)); !bytes.Equal(got, tc.want) {
				t.Fatalf("gunzipBase64 round trip gave %d bytes, want %d", len(got), len(tc.want))
			}
		})
	}

	zippedFrame := b64(gzipGo([]byte(frame)))
	if got := mustCryptoString(t, host, "gunzipText", zippedFrame); got != frame {
		t.Errorf("gunzipText = %q, want %q", got, frame)
	}
	if got := mustCryptoString(t, host, "gunzipText", base64.RawURLEncoding.EncodeToString(gzipGo([]byte(frame)))); got != frame {
		t.Errorf("gunzipText of base64url = %q, want %q", got, frame)
	}
	if got := mustCryptoString(t, host, "gunzipText", zippedFrame, len(frame)); got != frame {
		t.Errorf("gunzipText at exactly maxBytes = %q, want %q", got, frame)
	}

	wantCryptoError(t, host, fmt.Sprintf("decompressed data exceeds %d bytes", len(frame)-1), "gunzipText", zippedFrame, len(frame)-1)
	wantCryptoError(t, host, "decompressed data exceeds 10 bytes", "gunzipBase64", zippedFrame, 10)
	wantCryptoError(t, host, "invalid gzip data", "gunzipBase64", b64([]byte("not gzip at all")))
	wantCryptoError(t, host, "gzip data is not valid base64", "gunzipText", "!!!")
	wantCryptoError(t, host, "not UTF-8 text", "gunzipText", b64(gzipGo([]byte{0xff, 0xfe, 0x00})))
	cut := gzipGo([]byte(frame))
	wantCryptoError(t, host, "invalid gzip data", "gunzipBase64", b64(cut[:len(cut)-6]))

	// A small input that inflates past the 8 MB ceiling is refused, also when a larger maxBytes is asked for.
	bomb := b64(gzipGo(make([]byte, (8<<20)+1)))
	if len(bomb) > 64<<10 {
		t.Fatalf("test input is %d bytes of base64, expected a small one", len(bomb))
	}
	wantCryptoError(t, host, "decompressed data exceeds 8388608 bytes", "gunzipBase64", bomb)
	wantCryptoError(t, host, "decompressed data exceeds 8388608 bytes", "gunzipText", bomb, 1<<30)
	atLimit := b64(gzipGo(make([]byte, 8<<20)))
	if got := mustCryptoString(t, host, "gunzipBase64", atLimit); len(got) != base64.StdEncoding.EncodedLen(8<<20) {
		t.Errorf("gunzipBase64 of exactly 8 MB gave %d characters", len(got))
	}
}

func aesReq(algorithm string, key []byte, extra map[string]any) map[string]any {
	req := map[string]any{"algorithm": algorithm, "keyBase64": b64(key)}
	for k, v := range extra {
		req[k] = v
	}
	return req
}

func TestHostCryptoAESBuffers(t *testing.T) {
	host, _ := startCryptoHost(t, cryptoHostOptions{})
	key16 := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	key32 := append(append([]byte(nil), key16...), mustHex(t, "101112131415161718191a1b1c1d1e1f")...)
	iv16 := mustHex(t, "f0e0d0c0b0a090807060504030201000")
	nonce := mustHex(t, "cafebabefacedbaddecaf888")
	aad := []byte("header")
	long := make([]byte, 100003)
	if _, err := rand.Read(long); err != nil {
		t.Fatal(err)
	}

	// FIPS-197 appendix C.1: one block, then the block of padding.
	fips := mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{
		"data": b64Input(mustHex(t, "00112233445566778899aabbccddeeff")),
	})))
	if len(fips) != 32 || hex.EncodeToString(fips[:16]) != "69c4e0d86a7b0430d8cdb78070b4c55a" {
		t.Fatalf("aes-128-ecb of the FIPS-197 block = %x", fips)
	}

	algorithms := []struct {
		name string
		key  []byte
		// extra is given to both encrypt and decrypt; overhead is what encrypting adds to n bytes.
		extra    map[string]any
		overhead func(n int) int
	}{
		{"aes-128-ecb", key16, nil, func(n int) int { return 16 - n%16 }},
		{"aes-256-ecb", key32, nil, func(n int) int { return 16 - n%16 }},
		{"aes-128-cbc", key16, nil, func(n int) int { return 16 + 16 - n%16 }},
		{"aes-256-cbc", key32, nil, func(n int) int { return 16 + 16 - n%16 }},
		{"aes-256-cbc", key32, map[string]any{"ivBase64": b64(iv16)}, func(n int) int { return 16 - n%16 }},
		{"aes-128-gcm", key16, nil, func(n int) int { return 12 + 16 }},
		{"aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "aadBase64": b64(aad)}, func(n int) int { return 16 }},
		{"aes-256-gcm", key32, map[string]any{"aadBase64": b64(aad)}, func(n int) int { return 12 + 16 }},
	}
	plains := [][]byte{nil, []byte("a"), []byte("exactly 16 bytes"), []byte("héllo ✓ wörld, longer than a block"), long}
	for _, alg := range algorithms {
		name := alg.name
		if alg.extra["ivBase64"] != nil {
			name += " with iv"
		}
		if alg.extra["aadBase64"] != nil {
			name += " with aad"
		}
		t.Run(name, func(t *testing.T) {
			for _, plain := range plains {
				enc := aesReq(alg.name, alg.key, alg.extra)
				enc["data"] = b64Input(plain)
				sealed := mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", enc))
				if want := len(plain) + alg.overhead(len(plain)); len(sealed) != want {
					t.Fatalf("%d bytes encrypt to %d, want %d", len(plain), len(sealed), want)
				}
				dec := aesReq(alg.name, alg.key, alg.extra)
				dec["data"] = b64Input(sealed)
				if got := mustB64(t, mustCryptoString(t, host, "aesDecryptBase64", dec)); !bytes.Equal(got, plain) {
					t.Fatalf("round trip of %d bytes gave %d bytes", len(plain), len(got))
				}
				if len(plain) == 0 {
					continue
				}
				// Any changed byte is refused: by the tag under GCM, by the padding otherwise
				// (changing the last block's bytes until the padding breaks).
				tampered := append([]byte(nil), sealed...)
				tampered[len(tampered)-1] ^= 0x01
				dec["data"] = b64Input(tampered)
				var out string
				err := cryptoCall(host, &out, "aesDecryptBase64", dec)
				if strings.HasSuffix(alg.name, "-gcm") {
					if err == nil || !strings.Contains(err.Error(), "authentication failed") {
						t.Fatalf("tampered GCM ciphertext: out=%q err=%v", out, err)
					}
				} else if err == nil && bytes.Equal(mustB64(t, out), plain) {
					t.Fatalf("tampered ciphertext decrypted to the original text")
				}
			}
		})
	}

	// Text data is its UTF-8 bytes.
	textReq := aesReq("aes-256-cbc", key32, map[string]any{"ivBase64": b64(iv16), "data": "héllo"})
	bytesReq := aesReq("aes-256-cbc", key32, map[string]any{"ivBase64": b64(iv16), "data": b64Input([]byte("héllo"))})
	if a, b := mustCryptoString(t, host, "aesEncryptBase64", textReq), mustCryptoString(t, host, "aesEncryptBase64", bytesReq); a != b {
		t.Errorf("text and base64 data encrypt differently: %q, %q", a, b)
	}
	// Without an IV, each call makes its own.
	randomReq := aesReq("aes-128-gcm", key16, map[string]any{"data": "same"})
	if a, b := mustCryptoString(t, host, "aesEncryptBase64", randomReq), mustCryptoString(t, host, "aesEncryptBase64", randomReq); a == b {
		t.Errorf("two GCM encryptions without an IV are equal: %q", a)
	}

	gcmSealed := mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "aadBase64": b64(aad), "data": "secret"}))
	cbcSealed := mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"ivBase64": b64(iv16), "data": "secret"})))
	// A block that decrypts to bytes ending in 0x00 has no valid padding.
	badPadding := mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": b64Input(make([]byte, 16))})))[:16]

	errorCases := []struct {
		name   string
		method string
		req    any
		want   string
	}{
		{"no request", "aesEncryptBase64", nil, "takes a request object"},
		{"no algorithm", "aesEncryptBase64", map[string]any{"keyBase64": b64(key16), "data": "x"}, "algorithm is required"},
		{"unknown algorithm", "aesEncryptBase64", aesReq("aes-128-ctr", key16, map[string]any{"data": "x"}), `unsupported algorithm "aes-128-ctr"`},
		{"empty key", "aesEncryptBase64", map[string]any{"algorithm": "aes-128-ecb", "keyBase64": "", "data": "x"}, "keyBase64 is required"},
		{"bad key base64", "aesEncryptBase64", map[string]any{"algorithm": "aes-128-ecb", "keyBase64": "!!", "data": "x"}, "keyBase64 is not valid base64"},
		{"key of the wrong size", "aesEncryptBase64", aesReq("aes-256-cbc", key16, map[string]any{"data": "x"}), "aes-256-cbc needs a 32-byte key, got 16 bytes"},
		{"long key for 128", "aesDecryptBase64", aesReq("aes-128-gcm", key32, map[string]any{"data": "x"}), "aes-128-gcm needs a 16-byte key, got 32 bytes"},
		{"iv with ecb", "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"ivBase64": b64(iv16), "data": "x"}), "ivBase64 is not used with ECB"},
		{"aad with cbc", "aesEncryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"aadBase64": b64(aad), "data": "x"}), "aadBase64 is used with GCM only"},
		{"aad with ecb", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"aadBase64": b64(aad), "data": "x"}), "aadBase64 is used with GCM only"},
		{"short cbc iv", "aesEncryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"ivBase64": b64(nonce), "data": "x"}), "ivBase64 must be 16 bytes, got 12 bytes"},
		{"long gcm iv", "aesEncryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(iv16), "data": "x"}), "ivBase64 must be 12 bytes, got 16 bytes"},
		{"bad iv base64", "aesEncryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"ivBase64": "*", "data": "x"}), "ivBase64 is not valid base64"},
		{"no data", "aesEncryptBase64", aesReq("aes-128-ecb", key16, nil), "data must be a string or { base64 }"},
		{"bad data base64", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": map[string]any{"base64": "@@"}}), "data is not valid base64"},
		{"empty ecb ciphertext", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": ""}), "not a whole number of 16-byte blocks"},
		{"cut ecb ciphertext", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": b64Input(fips[:20])}), "not a whole number of 16-byte blocks"},
		{"bad padding", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": b64Input(badPadding)}), "invalid padding"},
		{"cbc without its iv header", "aesDecryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"data": b64Input(cbcSealed[:8])}), "ciphertext is too short"},
		{"cbc iv header only", "aesDecryptBase64", aesReq("aes-128-cbc", key16, map[string]any{"data": b64Input(cbcSealed)}), "not a whole number of 16-byte blocks"},
		{"gcm shorter than a tag", "aesDecryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "data": b64Input(make([]byte, 15))}), "ciphertext is too short"},
		{"gcm without its nonce header", "aesDecryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"data": b64Input(make([]byte, 11))}), "ciphertext is too short"},
		{"gcm wrong aad", "aesDecryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "aadBase64": b64([]byte("other")), "data": map[string]any{"base64": gcmSealed}}), "authentication failed"},
		{"gcm missing aad", "aesDecryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "data": map[string]any{"base64": gcmSealed}}), "authentication failed"},
		{"gcm wrong key", "aesDecryptBase64", aesReq("aes-128-gcm", iv16, map[string]any{"ivBase64": b64(nonce), "aadBase64": b64(aad), "data": map[string]any{"base64": gcmSealed}}), "authentication failed"},
		{"gcm wrong nonce", "aesDecryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"ivBase64": b64(iv16[:12]), "aadBase64": b64(aad), "data": map[string]any{"base64": gcmSealed}}), "authentication failed"},
		{"bad data padding", "aesDecryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": map[string]any{"base64": "==="}}), "data is not valid base64"},
		{"bad key padding", "aesEncryptBase64", map[string]any{"algorithm": "aes-128-ecb", "keyBase64": b64(key16) + "=", "data": "x"}, "keyBase64 is not valid base64"},
		{"data over 8 MB", "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": strings.Repeat("x", (8<<20)+1)}), "data exceeds 8388608 bytes"},
	}
	for _, tc := range errorCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			wantCryptoError(t, host, tc.want, tc.method, tc.req)
		})
	}
	// Ciphertext made elsewhere may be within the size the data is held to and still hold more
	// than 8 MB of plaintext, when the caller gives the IV apart: the plaintext is what is capped.
	t.Run("rejects plaintext over 8 MB", func(t *testing.T) {
		over := bytes.Repeat([]byte("z"), (8<<20)+1)
		block, err := aes.NewCipher(key32)
		if err != nil {
			t.Fatal(err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			t.Fatal(err)
		}
		gcmOver := aead.Seal(nil, nonce, over, nil)
		wantCryptoError(t, host, "decrypted data exceeds 8388608 bytes", "aesDecryptBase64",
			aesReq("aes-256-gcm", key32, map[string]any{"ivBase64": b64(nonce), "data": b64Input(gcmOver)}))
		// The same with the nonce in front, and for as much over as the data's own limit lets in.
		gcmOver16 := aead.Seal(append([]byte(nil), nonce...), nonce, append(over, make([]byte, 3)...), nil)
		wantCryptoError(t, host, "decrypted data exceeds 8388608 bytes", "aesDecryptBase64",
			aesReq("aes-256-gcm", key32, map[string]any{"data": b64Input(gcmOver16)}))

		padded := append(append([]byte(nil), over...), bytes.Repeat([]byte{15}, 15)...)
		cbcOver := make([]byte, len(padded))
		cipher.NewCBCEncrypter(block, iv16).CryptBlocks(cbcOver, padded)
		wantCryptoError(t, host, "decrypted data exceeds 8388608 bytes", "aesDecryptBase64",
			aesReq("aes-256-cbc", key32, map[string]any{"ivBase64": b64(iv16), "data": b64Input(cbcOver)}))
		ecbOver := make([]byte, len(padded))
		for i := 0; i < len(padded); i += 16 {
			block.Encrypt(ecbOver[i:i+16], padded[i:i+16])
		}
		wantCryptoError(t, host, "decrypted data exceeds 8388608 bytes", "aesDecryptBase64",
			aesReq("aes-256-ecb", key32, map[string]any{"data": b64Input(ecbOver)}))

		// Exactly 8 MB with the IV given apart still goes through, in every mode.
		exact := strings.Repeat("y", 8<<20)
		for _, tc := range []struct {
			algorithm string
			extra     map[string]any
		}{
			{"aes-256-gcm", map[string]any{"ivBase64": b64(nonce)}},
			{"aes-256-cbc", map[string]any{"ivBase64": b64(iv16)}},
			{"aes-256-cbc", map[string]any{}},
			{"aes-256-ecb", map[string]any{}},
		} {
			enc := aesReq(tc.algorithm, key32, map[string]any{"data": exact})
			dec := aesReq(tc.algorithm, key32, nil)
			for k, v := range tc.extra {
				enc[k], dec[k] = v, v
			}
			dec["data"] = map[string]any{"base64": mustCryptoString(t, host, "aesEncryptBase64", enc)}
			if got := mustCryptoString(t, host, "aesDecryptBase64", dec); got != b64([]byte(exact)) {
				t.Errorf("%s: 8 MB round trip differs", tc.algorithm)
			}
		}
	})

	// Exactly 8 MB goes through, and so does its ciphertext on the way back.
	big := strings.Repeat("y", 8<<20)
	sealedBig := mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-256-gcm", key32, map[string]any{"data": big}))
	if got := mustCryptoString(t, host, "aesDecryptBase64", aesReq("aes-256-gcm", key32, map[string]any{"data": map[string]any{"base64": sealedBig}})); got != b64([]byte(big)) {
		t.Errorf("8 MB GCM round trip differs")
	}
}

type processedFile struct {
	Path      string `json:"path"`
	FileName  string `json:"fileName"`
	Size      int64  `json:"size"`
	MD5Hex    string `json:"md5Hex"`
	SHA256Hex string `json:"sha256Hex"`
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// checkProcessedFile checks what a cache-file method reports against the file it wrote.
func checkProcessedFile(t *testing.T, cacheDir string, res processedFile, wantName string) []byte {
	t.Helper()
	dir := filepath.Join(cacheDir, "crypto_chan")
	if filepath.Dir(res.Path) != dir {
		t.Fatalf("output %q is not in %q", res.Path, dir)
	}
	if res.FileName != wantName {
		t.Fatalf("fileName = %q, want %q", res.FileName, wantName)
	}
	if !regexp.MustCompile(`^[0-9a-f]{12}_` + regexp.QuoteMeta(wantName) + `$`).MatchString(filepath.Base(res.Path)) {
		t.Fatalf("output name %q is not a random hex prefix and %q", filepath.Base(res.Path), wantName)
	}
	info, err := os.Lstat(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("output mode = %v, want a regular file of mode 0600", info.Mode())
	}
	data, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Size != int64(len(data)) {
		t.Fatalf("size = %d, the file has %d bytes", res.Size, len(data))
	}
	gotMD5, gotSHA := md5.Sum(data), sha256.Sum256(data)
	if res.MD5Hex != hex.EncodeToString(gotMD5[:]) || res.SHA256Hex != hex.EncodeToString(gotSHA[:]) {
		t.Fatalf("digests %s / %s are not those of the file written", res.MD5Hex, res.SHA256Hex)
	}
	return data
}

func TestHostCryptoAESCacheFiles(t *testing.T) {
	host, cacheDir := startCryptoHost(t, cryptoHostOptions{channel: true, maxFileBytes: 4 << 20})
	chanDir := filepath.Join(cacheDir, "crypto_chan")
	if err := os.MkdirAll(chanDir, 0o700); err != nil {
		t.Fatal(err)
	}
	key16 := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	key32 := append(append([]byte(nil), key16...), mustHex(t, "101112131415161718191a1b1c1d1e1f")...)
	iv16 := mustHex(t, "f0e0d0c0b0a090807060504030201000")
	nonce := mustHex(t, "cafebabefacedbaddecaf888")
	aad := []byte("media-1")

	writeInput := func(t *testing.T, name string, data []byte) string {
		t.Helper()
		path := filepath.Join(chanDir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	run := func(t *testing.T, method string, req map[string]any) processedFile {
		t.Helper()
		var res processedFile
		if err := cryptoCall(host, &res, method, req); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return res
	}

	algorithms := []struct {
		name  string
		key   []byte
		extra map[string]any
		// encryptedSize is the size of the encrypted file of n bytes.
		encryptedSize func(n int) int
	}{
		{"aes-128-ecb", key16, nil, func(n int) int { return n + 16 - n%16 }},
		{"aes-256-cbc", key32, nil, func(n int) int { return 16 + n + 16 - n%16 }},
		{"aes-256-cbc", key32, map[string]any{"ivBase64": b64(iv16)}, func(n int) int { return n + 16 - n%16 }},
		{"aes-128-gcm", key16, nil, func(n int) int {
			chunks := (n + (64 << 10) - 1) / (64 << 10)
			if chunks == 0 {
				chunks = 1
			}
			return 12 + n + chunks*(4+16)
		}},
		{"aes-128-gcm", key16, map[string]any{"ivBase64": b64(nonce), "aadBase64": b64(aad)}, nil},
		{"aes-256-gcm", key32, map[string]any{"aadBase64": b64(aad)}, nil},
	}
	sizes := []int{0, 1, 15, 16, 17, 4096, 64 << 10, (64 << 10) + 1, 128 << 10, 3*(64<<10) + 777}
	for _, alg := range algorithms {
		name := alg.name
		if alg.extra["ivBase64"] != nil {
			name += " with iv"
		}
		if alg.extra["aadBase64"] != nil {
			name += " with aad"
		}
		t.Run(name, func(t *testing.T) {
			for _, size := range sizes {
				plain := make([]byte, size)
				if _, err := rand.Read(plain); err != nil {
					t.Fatal(err)
				}
				// The input is named as host.downloadToCache names a file.
				input := writeInput(t, "0123456789ab_photo.jpg", plain)
				enc := aesReq(alg.name, alg.key, alg.extra)
				enc["inputPath"] = input
				enc["fileName"] = "photo.jpg.enc"
				sealedRes := run(t, "aesEncryptCacheFile", enc)
				sealed := checkProcessedFile(t, cacheDir, sealedRes, "photo.jpg.enc")
				if alg.encryptedSize != nil && len(sealed) != alg.encryptedSize(size) {
					t.Fatalf("%d bytes encrypt to a file of %d, want %d", size, len(sealed), alg.encryptedSize(size))
				}
				if size >= 16 && bytes.Contains(sealed, plain[:16]) {
					t.Fatalf("the encrypted file holds plaintext")
				}

				dec := aesReq(alg.name, alg.key, alg.extra)
				dec["inputPath"] = sealedRes.Path
				dec["fileName"] = "../../evil dir/phöto.jpg"
				plainRes := run(t, "aesDecryptCacheFile", dec)
				if got := checkProcessedFile(t, cacheDir, plainRes, "ph_to.jpg"); !bytes.Equal(got, plain) {
					t.Fatalf("round trip of %d bytes gave %d bytes", size, len(got))
				}

				// ECB, and CBC with the caller's IV, write what the buffer method returns.
				if !strings.HasSuffix(alg.name, "-gcm") && (alg.extra["ivBase64"] != nil || strings.HasSuffix(alg.name, "-ecb")) {
					bufReq := aesReq(alg.name, alg.key, alg.extra)
					bufReq["data"] = b64Input(plain)
					if got := mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", bufReq)); !bytes.Equal(got, sealed) {
						t.Fatalf("the file and buffer ciphers differ for %d bytes", size)
					}
				}
				for _, p := range []string{sealedRes.Path, plainRes.Path} {
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}

	t.Run("default file name and relative path", func(t *testing.T) {
		writeInput(t, "0123456789ab_voice.silk", []byte("voice bytes"))
		res := run(t, "aesEncryptCacheFile", aesReq("aes-128-ecb", key16, map[string]any{"inputPath": "crypto_chan/0123456789ab_voice.silk"}))
		checkProcessedFile(t, cacheDir, res, "voice.silk")
		back := run(t, "aesDecryptCacheFile", aesReq("aes-128-ecb", key16, map[string]any{"inputPath": res.Path}))
		if got := checkProcessedFile(t, cacheDir, back, "voice.silk"); string(got) != "voice bytes" {
			t.Fatalf("decrypted %q", got)
		}
		if back.Path == res.Path {
			t.Fatal("the output replaced its input")
		}
	})

	// From here on, every call must fail and leave no file behind.
	plain := make([]byte, 3*(64<<10)+100)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	plainPath := writeInput(t, "plain.bin", plain)
	sealedFor := func(t *testing.T, algorithm string, key []byte, extra map[string]any) []byte {
		t.Helper()
		req := aesReq(algorithm, key, extra)
		req["inputPath"] = plainPath
		res := run(t, "aesEncryptCacheFile", req)
		data := checkProcessedFile(t, cacheDir, res, "plain.bin")
		if err := os.Remove(res.Path); err != nil {
			t.Fatal(err)
		}
		return data
	}
	ecb := sealedFor(t, "aes-128-ecb", key16, nil)
	cbc := sealedFor(t, "aes-256-cbc", key32, nil)
	gcm := sealedFor(t, "aes-128-gcm", key16, map[string]any{"aadBase64": b64(aad)})
	flip := func(data []byte, at int) []byte {
		out := append([]byte(nil), data...)
		if at < 0 {
			at += len(out)
		}
		out[at] ^= 0x01
		return out
	}
	// The second GCM record starts after the nonce and the first record.
	gcmRecord := 4 + (64 << 10) + 16
	swapped := append([]byte(nil), gcm[:12]...)
	swapped = append(swapped, gcm[12+gcmRecord:12+2*gcmRecord]...)
	swapped = append(swapped, gcm[12:12+gcmRecord]...)
	swapped = append(swapped, gcm[12+2*gcmRecord:]...)
	// A block of zeros decrypts under ECB to bytes that end in no valid padding.
	badPadding := append(append([]byte(nil), ecb[:len(ecb)-16]...), mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": b64Input(make([]byte, 16))})))[:16]...)

	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, ecb, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(cacheDir), "sibling.bin"), ecb, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(chanDir, "link.bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(chanDir, "linkdir")); err != nil {
		t.Fatal(err)
	}
	gcmAAD := map[string]any{"aadBase64": b64(aad)}

	failures := []struct {
		name      string
		method    string
		algorithm string
		key       []byte
		extra     map[string]any
		// input is written to a cache file and given as inputPath, unless inputPath is set.
		input     []byte
		inputPath string
		want      string
	}{
		{name: "ecb changed last block", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, input: badPadding, want: "invalid padding"},
		{name: "ecb cut mid-block", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, input: ecb[:len(ecb)-5], want: "not a whole number of 16-byte blocks"},
		{name: "ecb empty file", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, input: []byte{}, want: "not a whole number of 16-byte blocks"},
		{name: "cbc cut mid-block", method: "aesDecryptCacheFile", algorithm: "aes-256-cbc", key: key32, input: cbc[:len(cbc)-1], want: "not a whole number of 16-byte blocks"},
		{name: "cbc shorter than its iv", method: "aesDecryptCacheFile", algorithm: "aes-256-cbc", key: key32, input: cbc[:9], want: "ciphertext is too short"},
		{name: "cbc iv only", method: "aesDecryptCacheFile", algorithm: "aes-256-cbc", key: key32, input: cbc[:16], want: "not a whole number of 16-byte blocks"},
		{name: "gcm changed first record", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: flip(gcm, 12+4+10), want: "authentication failed"},
		{name: "gcm changed last byte", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: flip(gcm, -1), want: "authentication failed"},
		{name: "gcm changed nonce", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: flip(gcm, 0), want: "authentication failed"},
		{name: "gcm record length made shorter", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: flip(gcm, 12+1), want: "authentication failed"},
		{name: "gcm changed record length", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: flip(gcm, 12+3), want: "cut short"},
		{name: "gcm last record dropped", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: gcm[:12+3*gcmRecord], want: "authentication failed"},
		{name: "gcm cut mid-record", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: gcm[:len(gcm)-7], want: "cut short"},
		{name: "gcm cut mid-length", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: gcm[:12+gcmRecord+2], want: "cut short"},
		{name: "gcm records swapped", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: swapped, want: "authentication failed"},
		{name: "gcm nonce only", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: gcm[:12], want: "cut short"},
		{name: "gcm empty file", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: gcmAAD, input: []byte{}, want: "cut short"},
		{name: "gcm wrong aad", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: map[string]any{"aadBase64": b64([]byte("media-2"))}, input: gcm, want: "authentication failed"},
		{name: "gcm no aad", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, input: gcm, want: "authentication failed"},
		{name: "gcm wrong key", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: iv16, extra: gcmAAD, input: gcm, want: "authentication failed"},
		{name: "gcm iv that is not the file's", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: map[string]any{"aadBase64": b64(aad), "ivBase64": b64(nonce)}, input: gcm, want: "ivBase64 does not match"},
		{name: "gcm buffer format", method: "aesDecryptCacheFile", algorithm: "aes-128-gcm", key: key16, input: mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-gcm", key16, map[string]any{"data": "a single-shot buffer, not a chunked file"}))), want: "cut short"},

		{name: "absolute path outside", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: outside, want: "outside file_cache_dir"},
		{name: "traversal", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: "crypto_chan/../../sibling.bin", want: "outside file_cache_dir"},
		{name: "absolute traversal", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: filepath.Join(cacheDir, "..", "sibling.bin"), want: "outside file_cache_dir"},
		{name: "symlink to a file outside", method: "aesDecryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: filepath.Join(chanDir, "link.bin"), want: "outside file_cache_dir"},
		{name: "symlinked folder outside", method: "aesEncryptCacheFile", algorithm: "aes-128-gcm", key: key16, inputPath: "crypto_chan/linkdir/outside.bin", want: "outside file_cache_dir"},
		{name: "missing file", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: filepath.Join(chanDir, "nope.bin"), want: "no such file"},
		{name: "a folder", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: chanDir, want: "is a directory"},
		{name: "no inputPath", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, inputPath: " ", want: "inputPath is required"},
		{name: "file over the channel's limit", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, input: make([]byte, (4<<20)+1), want: "file too large"},

		{name: "unknown algorithm", method: "aesEncryptCacheFile", algorithm: "des-ecb", key: key16, inputPath: plainPath, want: `unsupported algorithm "des-ecb"`},
		{name: "key of the wrong size", method: "aesEncryptCacheFile", algorithm: "aes-256-gcm", key: key16, inputPath: plainPath, want: "aes-256-gcm needs a 32-byte key, got 16 bytes"},
		{name: "iv with ecb", method: "aesEncryptCacheFile", algorithm: "aes-128-ecb", key: key16, extra: map[string]any{"ivBase64": b64(iv16)}, inputPath: plainPath, want: "ivBase64 is not used with ECB"},
		{name: "aad with cbc", method: "aesEncryptCacheFile", algorithm: "aes-128-cbc", key: key16, extra: gcmAAD, inputPath: plainPath, want: "aadBase64 is used with GCM only"},
		{name: "iv of the wrong size", method: "aesEncryptCacheFile", algorithm: "aes-128-gcm", key: key16, extra: map[string]any{"ivBase64": b64(iv16)}, inputPath: plainPath, want: "ivBase64 must be 12 bytes"},
	}
	for _, tc := range failures {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			inputPath := tc.inputPath
			if inputPath == "" {
				inputPath = writeInput(t, "case.bin", tc.input)
			}
			before := listDir(t, chanDir)
			req := aesReq(tc.algorithm, tc.key, tc.extra)
			req["inputPath"] = inputPath
			wantCryptoError(t, host, tc.want, tc.method, req)
			if after := listDir(t, chanDir); strings.Join(after, "\n") != strings.Join(before, "\n") {
				t.Fatalf("a failed call changed the cache folder:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
	wantCryptoError(t, host, "takes a request object", "aesEncryptCacheFile")
	if got, err := os.ReadFile(outside); err != nil || !bytes.Equal(got, ecb) {
		t.Fatalf("the file outside the cache changed: %v", err)
	}

	t.Run("exactly the channel's limit", func(t *testing.T) {
		input := writeInput(t, "limit.bin", make([]byte, 4<<20))
		res := run(t, "aesEncryptCacheFile", aesReq("aes-128-gcm", key16, map[string]any{"inputPath": input}))
		checkProcessedFile(t, cacheDir, res, "limit.bin")
		// What it wrote is over the limit, and so cannot be read back.
		wantCryptoError(t, host, "file too large", "aesDecryptCacheFile", aesReq("aes-128-gcm", key16, map[string]any{"inputPath": res.Path}))
	})
}

// The channel's folder of the cache may already be there as a symlink. One that leads out of the
// cache gets nothing written through it: not ciphertext, and not the plaintext of a decryption.
func TestHostCryptoCacheFileOutputStaysInTheCache(t *testing.T) {
	key16 := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	plain := []byte("what the file holds once it is decrypted")

	for _, method := range []string{"aesEncryptCacheFile", "aesDecryptCacheFile"} {
		t.Run(method+" with the channel folder linked outside", func(t *testing.T) {
			host, cacheDir := startCryptoHost(t, cryptoHostOptions{channel: true, maxFileBytes: 1 << 20})
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.MkdirAll(outside, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(cacheDir, "crypto_chan")); err != nil {
				t.Fatal(err)
			}
			// The input is a file of the cache proper; only the output folder is the link.
			data := plain
			if method == "aesDecryptCacheFile" {
				data = mustB64(t, mustCryptoString(t, host, "aesEncryptBase64", aesReq("aes-128-ecb", key16, map[string]any{"data": string(plain)})))
			}
			input := filepath.Join(cacheDir, "input.bin")
			if err := os.WriteFile(input, data, 0o600); err != nil {
				t.Fatal(err)
			}
			wantCryptoError(t, host, "outside file_cache_dir", method, aesReq("aes-128-ecb", key16, map[string]any{"inputPath": input}))
			if got := listDir(t, outside); len(got) != 0 {
				t.Fatalf("files were written outside the cache: %v", got)
			}
			if got := listDir(t, cacheDir); strings.Join(got, ",") != "crypto_chan,input.bin" {
				t.Fatalf("cache folder = %v, want it unchanged", got)
			}
		})
	}

	t.Run("a dangling link is not followed", func(t *testing.T) {
		host, cacheDir := startCryptoHost(t, cryptoHostOptions{channel: true, maxFileBytes: 1 << 20})
		outside := filepath.Join(t.TempDir(), "not-there")
		if err := os.Symlink(outside, filepath.Join(cacheDir, "crypto_chan")); err != nil {
			t.Fatal(err)
		}
		input := filepath.Join(cacheDir, "input.bin")
		if err := os.WriteFile(input, plain, 0o600); err != nil {
			t.Fatal(err)
		}
		var out any
		if err := cryptoCall(host, &out, "aesEncryptCacheFile", aesReq("aes-128-ecb", key16, map[string]any{"inputPath": input})); err == nil {
			t.Fatalf("aesEncryptCacheFile = %v, want an error", out)
		}
		if _, err := os.Lstat(outside); !os.IsNotExist(err) {
			t.Fatalf("the link's target was made outside the cache: %v", err)
		}
	})

	t.Run("a link to a folder inside the cache is used", func(t *testing.T) {
		host, cacheDir := startCryptoHost(t, cryptoHostOptions{channel: true, maxFileBytes: 1 << 20})
		if err := os.MkdirAll(filepath.Join(cacheDir, "elsewhere"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("elsewhere", filepath.Join(cacheDir, "crypto_chan")); err != nil {
			t.Fatal(err)
		}
		input := filepath.Join(cacheDir, "input.bin")
		if err := os.WriteFile(input, plain, 0o600); err != nil {
			t.Fatal(err)
		}
		var res processedFile
		if err := cryptoCall(host, &res, "aesEncryptCacheFile", aesReq("aes-128-ecb", key16, map[string]any{"inputPath": input})); err != nil {
			t.Fatal(err)
		}
		checkProcessedFile(t, cacheDir, res, "input.bin")
		if got := listDir(t, filepath.Join(cacheDir, "elsewhere")); len(got) != 1 || got[0] != filepath.Base(res.Path) {
			t.Fatalf("linked folder = %v, want the output %q", got, filepath.Base(res.Path))
		}
	})
}

// With a relative file_cache_dir the path a cache-file method returns is absolute all the same:
// given back as inputPath, a relative one would be joined to the cache a second time.
func TestHostCryptoCacheFileRelativeCacheDir(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	if err := os.MkdirAll(filepath.Join(work, "rel-cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	host, _ := startCryptoHost(t, cryptoHostOptions{channel: true, maxFileBytes: 1 << 20, cacheDir: "rel-cache"})
	key16 := mustHex(t, "000102030405060708090a0b0c0d0e0f")
	plain := []byte("round trip through a relative cache")
	if err := os.WriteFile(filepath.Join(work, "rel-cache", "in.bin"), plain, 0o600); err != nil {
		t.Fatal(err)
	}

	var sealed processedFile
	if err := cryptoCall(host, &sealed, "aesEncryptCacheFile", aesReq("aes-128-gcm", key16, map[string]any{"inputPath": "in.bin"})); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(sealed.Path) {
		t.Fatalf("path = %q, want an absolute path", sealed.Path)
	}
	checkProcessedFile(t, filepath.Join(work, "rel-cache"), sealed, "in.bin")

	// The returned path is the next call's input.
	var opened processedFile
	if err := cryptoCall(host, &opened, "aesDecryptCacheFile", aesReq("aes-128-gcm", key16, map[string]any{"inputPath": sealed.Path, "fileName": "out.bin"})); err != nil {
		t.Fatalf("decrypting the returned path: %v", err)
	}
	if got := checkProcessedFile(t, filepath.Join(work, "rel-cache"), opened, "out.bin"); !bytes.Equal(got, plain) {
		t.Fatalf("round trip = %q, want %q", got, plain)
	}
}

func TestHostCryptoCacheFilesNeedAChannelAndACache(t *testing.T) {
	key := b64(make([]byte, 16))
	req := map[string]any{"algorithm": "aes-128-ecb", "keyBase64": key, "inputPath": "x.bin"}

	plain, cacheDir := startCryptoHost(t, cryptoHostOptions{})
	if err := os.WriteFile(filepath.Join(cacheDir, "x.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantCryptoError(t, plain, "aesEncryptCacheFile is available to channel modules only", "aesEncryptCacheFile", req)
	wantCryptoError(t, plain, "aesDecryptCacheFile is available to channel modules only", "aesDecryptCacheFile", req)
	if got := listDir(t, cacheDir); len(got) != 1 {
		t.Fatalf("cache folder = %v, want x.bin alone", got)
	}

	channel, _ := startCryptoHost(t, cryptoHostOptions{channel: true, noCacheDir: true})
	wantCryptoError(t, channel, "file_cache_dir is not configured", "aesEncryptCacheFile", req)
	wantCryptoError(t, channel, "file_cache_dir is not configured", "aesDecryptCacheFile", req)
	// The buffer methods work without either.
	if got := mustCryptoString(t, channel, "sha256Hex", ""); !strings.HasPrefix(got, "e3b0c442") {
		t.Fatalf("sha256Hex = %q", got)
	}
}

// mixinCurvePrivate is how internal/mixinapi (curveKeyPair) turns an Ed25519 key into its
// Curve25519 private key.
func mixinCurvePrivate(key ed25519.PrivateKey) []byte {
	digest := sha512.Sum512(key.Seed())
	digest[0] &= 248
	digest[31] &= 127
	digest[31] |= 64
	return append([]byte(nil), digest[:32]...)
}

func TestHostCryptoEd25519AndX25519(t *testing.T) {
	host, _ := startCryptoHost(t, cryptoHostOptions{})

	// RFC 8032 section 7.1, test 1 (an empty message) and test 2 (one byte).
	rfcSeed := mustHex(t, "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60")
	rfcPublic := mustHex(t, "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
	const rfcSig = "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b"
	if got := mustCryptoString(t, host, "ed25519SignBase64", map[string]any{"privateKeyBase64": b64(rfcSeed), "data": ""}); got != b64(mustHex(t, rfcSig)) {
		t.Fatalf("RFC 8032 test 1 signature = %x", mustB64(t, got))
	}
	rfcSeed2 := mustHex(t, "4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb")
	const rfcSig2 = "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00"
	if got := mustCryptoString(t, host, "ed25519SignBase64", map[string]any{"privateKeyBase64": b64(rfcSeed2), "data": b64Input([]byte{0x72})}); got != b64(mustHex(t, rfcSig2)) {
		t.Fatalf("RFC 8032 test 2 signature = %x", mustB64(t, got))
	}

	alicePublic, alicePrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bobPublic, bobPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const jwtInput = "eyJhbGciOiJFZERTQSJ9.eyJ1aWQiOiJoZWxsbyDinJMifQ"

	keyForms := []struct {
		name string
		key  string
	}{
		{"seed", b64(alicePrivate.Seed())},
		{"64-byte key", b64(alicePrivate)},
		{"seed, base64url", base64.RawURLEncoding.EncodeToString(alicePrivate.Seed())},
		{"64-byte key, base64url", base64.URLEncoding.EncodeToString(alicePrivate)},
	}
	for _, form := range keyForms {
		t.Run("sign with "+form.name, func(t *testing.T) {
			sig := mustCryptoString(t, host, "ed25519SignBase64", map[string]any{"privateKeyBase64": form.key, "data": jwtInput})
			if !ed25519.Verify(alicePublic, []byte(jwtInput), mustB64(t, sig)) {
				t.Fatalf("signature %q does not verify", sig)
			}
			urlSig := mustCryptoString(t, host, "ed25519SignBase64", map[string]any{"privateKeyBase64": form.key, "data": b64Input([]byte(jwtInput)), "urlSafe": true})
			raw, err := base64.RawURLEncoding.DecodeString(urlSig)
			if err != nil || !ed25519.Verify(alicePublic, []byte(jwtInput), raw) {
				t.Fatalf("urlSafe signature %q is not unpadded base64url of a valid signature: %v", urlSig, err)
			}
			if got := mustCryptoString(t, host, "ed25519PrivateToX25519Base64", form.key); got != b64(mixinCurvePrivate(alicePrivate)) {
				t.Fatalf("ed25519PrivateToX25519Base64 = %q, want mixinapi's %q", got, b64(mixinCurvePrivate(alicePrivate)))
			}
		})
	}

	// The converted public key is the X25519 public key of the converted private key, for the
	// RFC key and for fresh ones.
	for _, key := range []ed25519.PrivateKey{ed25519.NewKeyFromSeed(rfcSeed), alicePrivate, bobPrivate} {
		curvePrivate := mixinCurvePrivate(key)
		wantPublic, err := curve25519.X25519(curvePrivate, curve25519.Basepoint)
		if err != nil {
			t.Fatal(err)
		}
		public := key.Public().(ed25519.PublicKey)
		if got := mustCryptoString(t, host, "ed25519PublicToX25519Base64", b64(public)); got != b64(wantPublic) {
			t.Fatalf("ed25519PublicToX25519Base64 = %q, want %q", got, b64(wantPublic))
		}
		if got := mustCryptoString(t, host, "ed25519PublicToX25519Base64", base64.RawURLEncoding.EncodeToString(public)); got != b64(wantPublic) {
			t.Fatalf("ed25519PublicToX25519Base64 of base64url = %q, want %q", got, b64(wantPublic))
		}
		// X25519 with the base point gives the same public key.
		if got := mustCryptoString(t, host, "x25519SharedKeyBase64", map[string]any{"privateKeyBase64": b64(curvePrivate), "publicKeyBase64": b64(curve25519.Basepoint)}); got != b64(wantPublic) {
			t.Fatalf("x25519SharedKeyBase64 with the base point = %q, want %q", got, b64(wantPublic))
		}
	}
	if !bytes.Equal(ed25519.NewKeyFromSeed(rfcSeed).Public().(ed25519.PublicKey), rfcPublic) {
		t.Fatal("the RFC 8032 seed does not give its public key")
	}

	// Two parties agree on one key, each from its own private key and the other's public key,
	// all converted from their Ed25519 keys by the host.
	aliceCurve := mustCryptoString(t, host, "ed25519PrivateToX25519Base64", b64(alicePrivate))
	bobCurve := mustCryptoString(t, host, "ed25519PrivateToX25519Base64", b64(bobPrivate.Seed()))
	aliceCurvePublic := mustCryptoString(t, host, "ed25519PublicToX25519Base64", b64(alicePublic))
	bobCurvePublic := mustCryptoString(t, host, "ed25519PublicToX25519Base64", b64(bobPublic))
	sharedA := mustCryptoString(t, host, "x25519SharedKeyBase64", map[string]any{"privateKeyBase64": aliceCurve, "publicKeyBase64": bobCurvePublic})
	sharedB := mustCryptoString(t, host, "x25519SharedKeyBase64", map[string]any{"privateKeyBase64": bobCurve, "publicKeyBase64": aliceCurvePublic})
	if sharedA != sharedB || len(mustB64(t, sharedA)) != 32 {
		t.Fatalf("shared keys differ or are not 32 bytes: %q, %q", sharedA, sharedB)
	}
	wantShared, err := curve25519.X25519(mixinCurvePrivate(alicePrivate), mustB64(t, bobCurvePublic))
	if err != nil {
		t.Fatal(err)
	}
	if sharedA != b64(wantShared) {
		t.Fatalf("shared key = %q, want %q", sharedA, b64(wantShared))
	}
	// RFC 7748 section 6.1.
	rfcShared := mustCryptoString(t, host, "x25519SharedKeyBase64", map[string]any{
		"privateKeyBase64": b64(mustHex(t, "77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a")),
		"publicKeyBase64":  b64(mustHex(t, "de9edb7d7b7dc1b4d35b61c2ece435373f8343c85b78674dadfc7e146f882b4f")),
	})
	if hex.EncodeToString(mustB64(t, rfcShared)) != "4a5d9d5ba4ce2de1728e3bf480350f25e07e21c947d19e3376f09b3c1e161742" {
		t.Fatalf("RFC 7748 shared key = %x", mustB64(t, rfcShared))
	}

	mismatched := append(append([]byte(nil), alicePrivate.Seed()...), bobPublic...)
	// y = 2 is on no point of the curve.
	offCurve := make([]byte, 32)
	offCurve[0] = 2
	// The points of small order. The identity is y = 1, for which (1 + y) / (1 - y) divides by
	// zero; the others map to the u values X25519 refuses.
	lowOrder := map[string]string{
		"the identity":                 "0100000000000000000000000000000000000000000000000000000000000000",
		"the identity, y not reduced":  "eeffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
		"the identity with a set sign": "0100000000000000000000000000000000000000000000000000000000000080",
		"the point of order 2":         "ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
		"a point of order 4":           "0000000000000000000000000000000000000000000000000000000000000000",
		"the other point of order 4":   "0000000000000000000000000000000000000000000000000000000000000080",
		"a point of order 8":           "26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05",
		"another point of order 8":     "c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a",
	}
	for name, encoded := range lowOrder {
		t.Run("rejects public conversion of "+name, func(t *testing.T) {
			wantCryptoError(t, host, "low-order point", "ed25519PublicToX25519Base64", b64(mustHex(t, encoded)))
		})
	}
	errorCases := []struct {
		name   string
		method string
		args   []any
		want   string
	}{
		{"sign without a request", "ed25519SignBase64", nil, "takes a request object"},
		{"sign without a key", "ed25519SignBase64", []any{map[string]any{"data": "x"}}, "privateKeyBase64 is required"},
		{"sign with a short key", "ed25519SignBase64", []any{map[string]any{"privateKeyBase64": b64(make([]byte, 31)), "data": "x"}}, "must be a 32-byte seed or a 64-byte Ed25519 private key, got 31 bytes"},
		{"sign with bad base64", "ed25519SignBase64", []any{map[string]any{"privateKeyBase64": "%%%", "data": "x"}}, "privateKeyBase64 is not valid base64"},
		{"sign with a key whose halves differ", "ed25519SignBase64", []any{map[string]any{"privateKeyBase64": b64(mismatched), "data": "x"}}, "public half does not match its seed"},
		{"sign without data", "ed25519SignBase64", []any{map[string]any{"privateKeyBase64": b64(rfcSeed)}}, "data must be a string or { base64 }"},
		{"private conversion of 33 bytes", "ed25519PrivateToX25519Base64", []any{b64(make([]byte, 33))}, "got 33 bytes"},
		{"private conversion of nothing", "ed25519PrivateToX25519Base64", []any{""}, "privateKeyBase64 is required"},
		{"public conversion of a short key", "ed25519PublicToX25519Base64", []any{b64(make([]byte, 31))}, "must be a 32-byte Ed25519 public key, got 31 bytes"},
		{"public conversion off the curve", "ed25519PublicToX25519Base64", []any{b64(offCurve)}, "not a point on the Ed25519 curve"},
		{"public conversion with bad padding", "ed25519PublicToX25519Base64", []any{b64(alicePublic) + "="}, "publicKeyBase64 is not valid base64"},
		{"public conversion of nothing", "ed25519PublicToX25519Base64", []any{""}, "publicKeyBase64 is required"},
		{"shared key without a request", "x25519SharedKeyBase64", nil, "takes a request object"},
		{"shared key with a short private key", "x25519SharedKeyBase64", []any{map[string]any{"privateKeyBase64": b64(make([]byte, 16)), "publicKeyBase64": bobCurvePublic}}, "privateKeyBase64 must be a 32-byte X25519 private key, got 16 bytes"},
		{"shared key with a long public key", "x25519SharedKeyBase64", []any{map[string]any{"privateKeyBase64": aliceCurve, "publicKeyBase64": b64(alicePrivate)}}, "publicKeyBase64 must be a 32-byte X25519 public key, got 64 bytes"},
		{"shared key with no public key", "x25519SharedKeyBase64", []any{map[string]any{"privateKeyBase64": aliceCurve}}, "publicKeyBase64 must be a 32-byte X25519 public key, got 0 bytes"},
		{"shared key with a low-order point", "x25519SharedKeyBase64", []any{map[string]any{"privateKeyBase64": aliceCurve, "publicKeyBase64": b64(make([]byte, 32))}}, "not a usable X25519 public key"},
	}
	for _, tc := range errorCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			wantCryptoError(t, host, tc.want, tc.method, tc.args...)
		})
	}

	// A failed call leaves the host working.
	var out json.RawMessage
	if err := cryptoCall(host, &out, "sha256Hex", "abc"); err != nil {
		t.Fatal(err)
	}
}
