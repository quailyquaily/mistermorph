package jsvm

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"filippo.io/edwards25519"
	"github.com/MoeForge/moejs"
	"github.com/quailyquaily/mistermorph/internal/filecache"
	"golang.org/x/crypto/curve25519"
)

const (
	// maxCryptoBufferBytes caps what host.crypto's in-memory methods take or return: the bytes
	// given to gzipBase64 and the AES buffer methods, and what gunzip may produce.
	maxCryptoBufferBytes = 8 << 20
	// maxCryptoCacheFileBytes caps a cache file the AES file methods read when the channel sets
	// no maxFileBytes of its own.
	maxCryptoCacheFileBytes = 100 << 20

	gcmNonceSize = 12
	gcmTagSize   = 16
	// gcmFileChunkBytes is the most plaintext one record of the chunked cache-file GCM format holds.
	gcmFileChunkBytes = 64 << 10
	// streamBlockBytes is how much of a cache file the ECB and CBC file ciphers hold at a time;
	// a multiple of the AES block size.
	streamBlockBytes = 64 << 10
)

// ProcessedCacheFile describes the file an AES cache-file method wrote. The digests are of the
// bytes written.
type ProcessedCacheFile struct {
	Path      string `json:"path"`
	FileName  string `json:"fileName"`
	Size      int64  `json:"size"`
	MD5Hex    string `json:"md5Hex"`
	SHA256Hex string `json:"sha256Hex"`
}

// decodeFlexibleBase64 decodes standard or URL-safe base64, with its padding or with none. Padding
// that is there must be right: "QQ==" and "QQ" are the same byte, "QQ=" and "===" are not base64.
func decodeFlexibleBase64(value string) ([]byte, error) {
	value = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimSpace(value))
	encoding := base64.RawStdEncoding
	if strings.Contains(value, "=") {
		encoding = base64.StdEncoding
	}
	decoded, err := encoding.DecodeString(value)
	if err != nil {
		return nil, errors.New("invalid base64")
	}
	return decoded, nil
}

func decodeBase64Field(name, value string) ([]byte, error) {
	decoded, err := decodeFlexibleBase64(value)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid base64", name)
	}
	return decoded, nil
}

// decodeCryptoInput reads a CryptoInput as the prelude passes it: "s" and the text, or "b" and
// the base64 of the bytes.
func decodeCryptoInput(name, tagged string) ([]byte, error) {
	if tagged == "" {
		return nil, fmt.Errorf("%s must be a string or { base64 }", name)
	}
	switch tagged[0] {
	case 's':
		return []byte(tagged[1:]), nil
	case 'b':
		return decodeBase64Field(name, tagged[1:])
	default:
		return nil, fmt.Errorf("%s must be a string or { base64 }", name)
	}
}

func (h *Host) cryptoInputArg(args []moejs.Value, idx int, name string) ([]byte, error) {
	tagged, err := h.stringArg(args, idx)
	if err != nil {
		return nil, fmt.Errorf("%s must be a string or { base64 }", name)
	}
	return decodeCryptoInput(name, tagged)
}

func (h *Host) nativeDigestHex(newHash func() hash.Hash) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		data, err := h.cryptoInputArg(args, 0, "data")
		if err != nil {
			return moejs.Value{}, err
		}
		sum := newHash()
		sum.Write(data)
		return h.rt.FromGo(hex.EncodeToString(sum.Sum(nil)))
	}
}

func (h *Host) nativeHMACSHA256(encode func([]byte) string) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		key, err := h.cryptoInputArg(args, 0, "key")
		if err != nil {
			return moejs.Value{}, err
		}
		data, err := h.cryptoInputArg(args, 1, "data")
		if err != nil {
			return moejs.Value{}, err
		}
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return h.rt.FromGo(encode(mac.Sum(nil)))
	}
}

func gzipBytes(data []byte) ([]byte, error) {
	if len(data) > maxCryptoBufferBytes {
		return nil, fmt.Errorf("data exceeds %d bytes", maxCryptoBufferBytes)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// gunzipBytes decompresses at most limit bytes (maxCryptoBufferBytes when limit is not positive
// or is larger), and fails when there are more.
func gunzipBytes(compressed []byte, limit int64) ([]byte, error) {
	if limit <= 0 || limit > maxCryptoBufferBytes {
		limit = maxCryptoBufferBytes
	}
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("invalid gzip data: %w", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return nil, fmt.Errorf("invalid gzip data: %w", err)
	}
	if int64(len(out)) > limit {
		return nil, fmt.Errorf("decompressed data exceeds %d bytes", limit)
	}
	return out, nil
}

func (h *Host) nativeGzipBase64(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	data, err := h.cryptoInputArg(args, 0, "data")
	if err != nil {
		return moejs.Value{}, err
	}
	out, err := gzipBytes(data)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.rt.FromGo(base64.StdEncoding.EncodeToString(out))
}

func (h *Host) nativeGunzip(asText bool) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		encoded, err := h.stringArg(args, 0)
		if err != nil {
			return moejs.Value{}, errors.New("gzip data must be a base64 string")
		}
		compressed, err := decodeBase64Field("gzip data", encoded)
		if err != nil {
			return moejs.Value{}, err
		}
		var limit float64
		_ = h.rt.Unmarshal(moejs.Arg(args, 1), &limit)
		if limit != limit || limit > maxCryptoBufferBytes {
			limit = 0
		}
		out, err := gunzipBytes(compressed, int64(limit))
		if err != nil {
			return moejs.Value{}, err
		}
		if asText {
			if !utf8.Valid(out) {
				return moejs.Value{}, errors.New("decompressed data is not UTF-8 text")
			}
			return h.rt.FromGo(string(out))
		}
		return h.rt.FromGo(base64.StdEncoding.EncodeToString(out))
	}
}

type aesMode int

const (
	aesModeECB aesMode = iota
	aesModeCBC
	aesModeGCM
)

type aesSpec struct {
	Algorithm string `json:"algorithm"`
	KeyBase64 string `json:"keyBase64"`
	IVBase64  string `json:"ivBase64"`
	AADBase64 string `json:"aadBase64"`
}

// aesParams is a checked AES request: iv is nil when the caller gave none.
type aesParams struct {
	mode  aesMode
	block cipher.Block
	iv    []byte
	aad   []byte
}

func parseAESParams(spec aesSpec) (*aesParams, error) {
	var keyLen int
	p := &aesParams{}
	switch strings.ToLower(strings.TrimSpace(spec.Algorithm)) {
	case "aes-128-ecb":
		keyLen, p.mode = 16, aesModeECB
	case "aes-256-ecb":
		keyLen, p.mode = 32, aesModeECB
	case "aes-128-cbc":
		keyLen, p.mode = 16, aesModeCBC
	case "aes-256-cbc":
		keyLen, p.mode = 32, aesModeCBC
	case "aes-128-gcm":
		keyLen, p.mode = 16, aesModeGCM
	case "aes-256-gcm":
		keyLen, p.mode = 32, aesModeGCM
	case "":
		return nil, errors.New("algorithm is required")
	default:
		return nil, fmt.Errorf("unsupported algorithm %q", spec.Algorithm)
	}
	if strings.TrimSpace(spec.KeyBase64) == "" {
		return nil, errors.New("keyBase64 is required")
	}
	key, err := decodeBase64Field("keyBase64", spec.KeyBase64)
	if err != nil {
		return nil, err
	}
	if len(key) != keyLen {
		return nil, fmt.Errorf("%s needs a %d-byte key, got %d bytes", strings.ToLower(strings.TrimSpace(spec.Algorithm)), keyLen, len(key))
	}
	if strings.TrimSpace(spec.IVBase64) != "" {
		wantIV := aes.BlockSize
		switch p.mode {
		case aesModeECB:
			return nil, errors.New("ivBase64 is not used with ECB")
		case aesModeGCM:
			wantIV = gcmNonceSize
		}
		iv, err := decodeBase64Field("ivBase64", spec.IVBase64)
		if err != nil {
			return nil, err
		}
		if len(iv) != wantIV {
			return nil, fmt.Errorf("ivBase64 must be %d bytes, got %d bytes", wantIV, len(iv))
		}
		p.iv = iv
	}
	if strings.TrimSpace(spec.AADBase64) != "" {
		if p.mode != aesModeGCM {
			return nil, errors.New("aadBase64 is used with GCM only")
		}
		aad, err := decodeBase64Field("aadBase64", spec.AADBase64)
		if err != nil {
			return nil, err
		}
		p.aad = aad
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	p.block = block
	return p, nil
}

func randomBytes(n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func pkcs7Pad(data []byte) []byte {
	pad := aes.BlockSize - len(data)%aes.BlockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = byte(pad)
	}
	return out
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("invalid padding")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, errors.New("invalid padding")
	}
	for _, b := range data[len(data)-pad:] {
		if int(b) != pad {
			return nil, errors.New("invalid padding")
		}
	}
	return data[:len(data)-pad], nil
}

// blockCrypter turns whole blocks from src into dst; a CBC cipher.BlockMode or ecbCrypter.
type blockCrypter interface {
	CryptBlocks(dst, src []byte)
}

type ecbCrypter struct {
	block   cipher.Block
	decrypt bool
}

func (e ecbCrypter) CryptBlocks(dst, src []byte) {
	for i := 0; i+aes.BlockSize <= len(src); i += aes.BlockSize {
		if e.decrypt {
			e.block.Decrypt(dst[i:i+aes.BlockSize], src[i:i+aes.BlockSize])
		} else {
			e.block.Encrypt(dst[i:i+aes.BlockSize], src[i:i+aes.BlockSize])
		}
	}
}

func (p *aesParams) crypter(iv []byte, decrypt bool) blockCrypter {
	switch {
	case p.mode == aesModeECB:
		return ecbCrypter{block: p.block, decrypt: decrypt}
	case decrypt:
		return cipher.NewCBCDecrypter(p.block, iv)
	default:
		return cipher.NewCBCEncrypter(p.block, iv)
	}
}

// aesEncryptBuffer encrypts in memory. Without an IV from the caller, CBC and GCM make a random
// one and put it before the ciphertext.
func aesEncryptBuffer(p *aesParams, plain []byte) ([]byte, error) {
	if len(plain) > maxCryptoBufferBytes {
		return nil, fmt.Errorf("data exceeds %d bytes", maxCryptoBufferBytes)
	}
	var out []byte
	iv := p.iv
	if iv == nil && p.mode != aesModeECB {
		size := aes.BlockSize
		if p.mode == aesModeGCM {
			size = gcmNonceSize
		}
		var err error
		if iv, err = randomBytes(size); err != nil {
			return nil, err
		}
		out = append(out, iv...)
	}
	if p.mode == aesModeGCM {
		aead, err := cipher.NewGCM(p.block)
		if err != nil {
			return nil, err
		}
		return aead.Seal(out, iv, plain, p.aad), nil
	}
	padded := pkcs7Pad(plain)
	p.crypter(iv, false).CryptBlocks(padded, padded)
	return append(out, padded...), nil
}

// aesDecryptBuffer decrypts in memory. The data may be longer than maxCryptoBufferBytes by what
// encryption adds (an IV, padding or a tag); the plaintext may not be.
func aesDecryptBuffer(p *aesParams, data []byte) ([]byte, error) {
	if len(data) > maxCryptoBufferBytes+aes.BlockSize+gcmTagSize {
		return nil, fmt.Errorf("data exceeds %d bytes", maxCryptoBufferBytes)
	}
	errPlainTooLong := fmt.Errorf("decrypted data exceeds %d bytes", maxCryptoBufferBytes)
	iv := p.iv
	if iv == nil && p.mode != aesModeECB {
		size := aes.BlockSize
		if p.mode == aesModeGCM {
			size = gcmNonceSize
		}
		if len(data) < size {
			return nil, errors.New("ciphertext is too short")
		}
		iv, data = data[:size], data[size:]
	}
	if p.mode == aesModeGCM {
		if len(data) < gcmTagSize {
			return nil, errors.New("ciphertext is too short")
		}
		if len(data)-gcmTagSize > maxCryptoBufferBytes {
			return nil, errPlainTooLong
		}
		aead, err := cipher.NewGCM(p.block)
		if err != nil {
			return nil, err
		}
		plain, err := aead.Open(nil, iv, data, p.aad)
		if err != nil {
			return nil, errors.New("authentication failed: wrong key, IV or AAD, or the data was changed")
		}
		return plain, nil
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("ciphertext is not a whole number of 16-byte blocks")
	}
	// Padding is at least one byte, so data of more than a block over the limit cannot fit.
	if len(data) > maxCryptoBufferBytes+aes.BlockSize {
		return nil, errPlainTooLong
	}
	plain := make([]byte, len(data))
	p.crypter(iv, true).CryptBlocks(plain, data)
	plain, err := pkcs7Unpad(plain)
	if err != nil {
		return nil, err
	}
	if len(plain) > maxCryptoBufferBytes {
		return nil, errPlainTooLong
	}
	return plain, nil
}

func (h *Host) nativeAESBuffer(decrypt bool) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		raw, err := h.stringArg(args, 0)
		if err != nil {
			return moejs.Value{}, err
		}
		var spec struct {
			aesSpec
			Data string `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return moejs.Value{}, errors.New("invalid AES request")
		}
		p, err := parseAESParams(spec.aesSpec)
		if err != nil {
			return moejs.Value{}, err
		}
		data, err := decodeCryptoInput("data", spec.Data)
		if err != nil {
			return moejs.Value{}, err
		}
		var out []byte
		if decrypt {
			out, err = aesDecryptBuffer(p, data)
		} else {
			out, err = aesEncryptBuffer(p, data)
		}
		if err != nil {
			return moejs.Value{}, err
		}
		return h.rt.FromGo(base64.StdEncoding.EncodeToString(out))
	}
}

// ctxReader fails a read once its context is done or more than limit bytes have been read, so a
// file cipher stops with the call and never reads past the size its input was checked against.
type ctxReader struct {
	ctx   context.Context
	r     io.Reader
	left  int64
	limit int64
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return 0, fmt.Errorf("file exceeds %d bytes", c.limit)
	}
	return n, err
}

// readChunk fills buf as far as the input goes: n < len(buf) means the input ended.
func readChunk(r io.Reader, buf []byte) (int, error) {
	n, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return n, nil
	}
	return n, err
}

// encryptBlockStream writes src to dst under ECB or CBC with PKCS#7 padding. CBC without an IV
// from the caller makes a random one and writes it first.
func encryptBlockStream(p *aesParams, dst io.Writer, src io.Reader) error {
	iv := p.iv
	if p.mode == aesModeCBC && iv == nil {
		var err error
		if iv, err = randomBytes(aes.BlockSize); err != nil {
			return err
		}
		if _, err := dst.Write(iv); err != nil {
			return err
		}
	}
	crypter := p.crypter(iv, false)
	buf := make([]byte, streamBlockBytes)
	for {
		n, err := readChunk(src, buf)
		if err != nil {
			return err
		}
		if n == len(buf) {
			crypter.CryptBlocks(buf, buf)
			if _, err := dst.Write(buf); err != nil {
				return err
			}
			continue
		}
		last := pkcs7Pad(buf[:n])
		crypter.CryptBlocks(last, last)
		_, err = dst.Write(last)
		return err
	}
}

// decryptBlockStream is the reverse of encryptBlockStream. It holds back the last block until
// the input ends, so the padding is checked before that block is written.
func decryptBlockStream(p *aesParams, dst io.Writer, src io.Reader) error {
	iv := p.iv
	if p.mode == aesModeCBC && iv == nil {
		iv = make([]byte, aes.BlockSize)
		if n, err := readChunk(src, iv); err != nil {
			return err
		} else if n != len(iv) {
			return errors.New("ciphertext is too short")
		}
	}
	crypter := p.crypter(iv, true)
	buf := make([]byte, streamBlockBytes)
	var held []byte
	for {
		n, err := readChunk(src, buf)
		if err != nil {
			return err
		}
		if n%aes.BlockSize != 0 {
			return errors.New("ciphertext is not a whole number of 16-byte blocks")
		}
		if n > 0 {
			crypter.CryptBlocks(buf[:n], buf[:n])
			if held != nil {
				if _, err := dst.Write(held); err != nil {
					return err
				}
			} else {
				held = make([]byte, aes.BlockSize)
			}
			if _, err := dst.Write(buf[:n-aes.BlockSize]); err != nil {
				return err
			}
			copy(held, buf[n-aes.BlockSize:n])
		}
		if n < len(buf) {
			break
		}
	}
	if held == nil {
		return errors.New("ciphertext is not a whole number of 16-byte blocks")
	}
	last, err := pkcs7Unpad(held)
	if err != nil {
		return err
	}
	_, err = dst.Write(last)
	return err
}

// The chunked GCM format of a cache file: the 12-byte base nonce, then records of a 4-byte
// big-endian length and that many bytes of ciphertext with its tag, each holding at most
// gcmFileChunkBytes of plaintext. Record n (from 0) is sealed with the base nonce whose last four
// bytes are XORed with n, and with the caller's AAD followed by n and a byte that is 1 for the
// last record: records cannot be reordered, dropped or cut off the end unnoticed.

func gcmChunkNonce(base []byte, counter uint32) []byte {
	nonce := append([]byte(nil), base...)
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], counter)
	for i := range c {
		nonce[gcmNonceSize-4+i] ^= c[i]
	}
	return nonce
}

func gcmChunkAAD(aad []byte, counter uint32, final bool) []byte {
	out := make([]byte, 0, len(aad)+5)
	out = append(out, aad...)
	out = binary.BigEndian.AppendUint32(out, counter)
	if final {
		return append(out, 1)
	}
	return append(out, 0)
}

func encryptGCMStream(p *aesParams, dst io.Writer, src io.Reader) error {
	aead, err := cipher.NewGCM(p.block)
	if err != nil {
		return err
	}
	base := p.iv
	if base == nil {
		if base, err = randomBytes(gcmNonceSize); err != nil {
			return err
		}
	}
	if _, err := dst.Write(base); err != nil {
		return err
	}
	cur := make([]byte, gcmFileChunkBytes)
	next := make([]byte, gcmFileChunkBytes)
	n, err := readChunk(src, cur)
	if err != nil {
		return err
	}
	record := make([]byte, 0, 4+gcmFileChunkBytes+gcmTagSize)
	for counter := uint32(0); ; counter++ {
		// A full chunk is the last one only when nothing follows it.
		nextN := 0
		if n == len(cur) {
			if nextN, err = readChunk(src, next); err != nil {
				return err
			}
		}
		final := nextN == 0
		record = binary.BigEndian.AppendUint32(record[:0], uint32(n+gcmTagSize))
		record = aead.Seal(record, gcmChunkNonce(base, counter), cur[:n], gcmChunkAAD(p.aad, counter, final))
		if _, err := dst.Write(record); err != nil {
			return err
		}
		if final {
			return nil
		}
		if counter == ^uint32(0) {
			return errors.New("file has too many chunks")
		}
		cur, next, n = next, cur, nextN
	}
}

func decryptGCMStream(p *aesParams, dst io.Writer, src io.Reader) error {
	aead, err := cipher.NewGCM(p.block)
	if err != nil {
		return err
	}
	errTruncated := errors.New("encrypted file is cut short or not in the chunked GCM file format")
	base := make([]byte, gcmNonceSize)
	if n, err := readChunk(src, base); err != nil {
		return err
	} else if n != len(base) {
		return errTruncated
	}
	if p.iv != nil && subtle.ConstantTimeCompare(p.iv, base) != 1 {
		return errors.New("ivBase64 does not match the nonce the file starts with")
	}
	var head [4]byte
	readHead := func() (int, error) {
		n, err := readChunk(src, head[:])
		if err != nil {
			return 0, err
		}
		if n != 0 && n != len(head) {
			return 0, errTruncated
		}
		return n, nil
	}
	if n, err := readHead(); err != nil {
		return err
	} else if n == 0 {
		return errTruncated
	}
	record := make([]byte, gcmFileChunkBytes+gcmTagSize)
	plain := make([]byte, 0, gcmFileChunkBytes)
	for counter := uint32(0); ; counter++ {
		size := int(binary.BigEndian.Uint32(head[:]))
		if size < gcmTagSize || size > len(record) {
			return errTruncated
		}
		if n, err := readChunk(src, record[:size]); err != nil {
			return err
		} else if n != size {
			return errTruncated
		}
		more, err := readHead()
		if err != nil {
			return err
		}
		final := more == 0
		plain, err = aead.Open(plain[:0], gcmChunkNonce(base, counter), record[:size], gcmChunkAAD(p.aad, counter, final))
		if err != nil {
			return errors.New("authentication failed: wrong key or AAD, or the file was changed or cut short")
		}
		if _, err := dst.Write(plain); err != nil {
			return err
		}
		if final {
			return nil
		}
		if counter == ^uint32(0) {
			return errTruncated
		}
	}
}

var cachePrefixPattern = regexp.MustCompile(`^[0-9a-f]{12}_`)

// openCacheOutput makes a new 0600 file named by a random prefix and fileName in the channel's
// folder of the cache, and returns it with its absolute path and a function that removes it.
//
// The folder and the file are opened under an os.Root of the cache, which follows no symlink out
// of it: a <cache>/<channel> that is a link to somewhere else gets no file written through it.
func openCacheOutput(cacheRoot, channelID, fileName string) (*os.File, string, func(), error) {
	cacheAbs, err := filepath.Abs(cacheRoot)
	if err != nil {
		return nil, "", nil, err
	}
	if channelID == "" || !filepath.IsLocal(channelID) {
		return nil, "", nil, fmt.Errorf("channel id %q does not name a folder of file_cache_dir", channelID)
	}
	root, err := os.OpenRoot(cacheAbs)
	if err != nil {
		return nil, "", nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(channelID, 0o700); err != nil {
		return nil, "", nil, cacheOutputError(cacheAbs, channelID, err)
	}
	// Say so plainly when the folder is a link out of the cache; the root is what enforces it.
	if err := checkInsideCache(cacheAbs, filepath.Join(cacheAbs, channelID)); err != nil {
		return nil, "", nil, err
	}
	prefix, err := randomBytes(6)
	if err != nil {
		return nil, "", nil, err
	}
	rel := filepath.Join(channelID, hex.EncodeToString(prefix)+"_"+fileName)
	out, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", nil, cacheOutputError(cacheAbs, channelID, err)
	}
	targetPath := filepath.Join(cacheAbs, rel)
	// The file is removed by its path under a root of its own, opened when it is needed: this
	// one is closed by then.
	remove := func() {
		if root, err := os.OpenRoot(cacheAbs); err == nil {
			_ = root.Remove(rel)
			_ = root.Close()
		}
	}
	return out, targetPath, remove, nil
}

func cacheOutputError(cacheAbs, channelID string, err error) error {
	if insideErr := checkInsideCache(cacheAbs, filepath.Join(cacheAbs, channelID)); insideErr != nil {
		return insideErr
	}
	return err
}

// checkInsideCache fails when path, with its symlinks followed, is not inside the cache with its
// symlinks followed. A path that does not exist, or cannot be followed, passes: the caller's
// own step fails on it.
func checkInsideCache(cacheAbs, path string) error {
	cacheResolved, err := filepath.EvalSymlinks(cacheAbs)
	if err != nil {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(cacheResolved, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("refusing to write a file outside file_cache_dir: the channel's folder %s leads to %s", path, resolved)
	}
	return nil
}

// aesCacheFile encrypts or decrypts the cache file at inputPath into a new file of the channel's
// folder in the cache, reading and writing a block at a time. No output is left behind when it fails.
func aesCacheFile(ctx context.Context, cacheRoot, channelID string, limit int64, p *aesParams, inputPath, fileName string, decrypt bool) (ProcessedCacheFile, error) {
	var none ProcessedCacheFile
	if limit <= 0 {
		limit = maxCryptoCacheFileBytes
	}
	resolved, err := filecache.ResolveFile(cacheRoot, strings.TrimSpace(inputPath), limit)
	if err != nil {
		return none, err
	}
	in, err := os.Open(resolved)
	if err != nil {
		return none, err
	}
	defer in.Close()

	fileName = strings.TrimSpace(fileName)
	if fileName == "" {
		fileName = cachePrefixPattern.ReplaceAllString(filepath.Base(resolved), "")
	}
	fileName = filecache.SanitizeFilename(fileName)

	out, targetPath, removeOutput, err := openCacheOutput(cacheRoot, channelID, fileName)
	if err != nil {
		return none, err
	}

	md5Sum, shaSum := md5.New(), sha256.New()
	counter := &countingWriter{w: io.MultiWriter(out, md5Sum, shaSum)}
	src := &ctxReader{ctx: ctx, r: in, left: limit, limit: limit}
	switch {
	case p.mode == aesModeGCM && decrypt:
		err = decryptGCMStream(p, counter, src)
	case p.mode == aesModeGCM:
		err = encryptGCMStream(p, counter, src)
	case decrypt:
		err = decryptBlockStream(p, counter, src)
	default:
		err = encryptBlockStream(p, counter, src)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		removeOutput()
		return none, err
	}
	return ProcessedCacheFile{
		Path:      targetPath,
		FileName:  fileName,
		Size:      counter.n,
		MD5Hex:    hex.EncodeToString(md5Sum.Sum(nil)),
		SHA256Hex: hex.EncodeToString(shaSum.Sum(nil)),
	}, nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (h *Host) nativeAESCacheFile(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	callID := h.uint64Arg(args, 0)
	op, err := h.stringArg(args, 1)
	if err != nil {
		return moejs.Value{}, err
	}
	raw, err := h.stringArg(args, 2)
	if err != nil {
		return moejs.Value{}, err
	}
	decrypt := op == "decrypt"
	method := "aesEncryptCacheFile"
	if decrypt {
		method = "aesDecryptCacheFile"
	}
	return h.asyncJSONPromiseForCall(callID, func(ctx context.Context) (any, int, error) {
		if h.channel == nil {
			return nil, 0, fmt.Errorf("%s is available to channel modules only", method)
		}
		cacheRoot := strings.TrimSpace(h.opts.FileCacheDir)
		if cacheRoot == "" {
			return nil, 0, errors.New("file_cache_dir is not configured")
		}
		var spec struct {
			aesSpec
			InputPath string `json:"inputPath"`
			FileName  string `json:"fileName"`
		}
		if err := json.Unmarshal([]byte(raw), &spec); err != nil {
			return nil, 0, errors.New("invalid AES request")
		}
		p, err := parseAESParams(spec.aesSpec)
		if err != nil {
			return nil, 0, err
		}
		if strings.TrimSpace(spec.InputPath) == "" {
			return nil, 0, errors.New("inputPath is required")
		}
		res, err := aesCacheFile(ctx, cacheRoot, h.channel.ID, h.channel.MaxFileBytes, p, spec.InputPath, spec.FileName, decrypt)
		if err != nil {
			return nil, 0, err
		}
		return res, 0, nil
	}), nil
}

// ed25519PrivateKey reads a 32-byte seed or a 64-byte private key (the seed and its public key).
func ed25519PrivateKey(encoded string) (ed25519.PrivateKey, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, errors.New("privateKeyBase64 is required")
	}
	raw, err := decodeBase64Field("privateKeyBase64", encoded)
	if err != nil {
		return nil, err
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		key := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
		if subtle.ConstantTimeCompare(key, raw) != 1 {
			return nil, errors.New("privateKeyBase64 is not a valid Ed25519 private key: its public half does not match its seed")
		}
		return key, nil
	default:
		return nil, fmt.Errorf("privateKeyBase64 must be a 32-byte seed or a 64-byte Ed25519 private key, got %d bytes", len(raw))
	}
}

// ed25519PrivateToX25519 is the X25519 private scalar of an Ed25519 key: the clamped first half
// of the SHA-512 of its seed.
func ed25519PrivateToX25519(key ed25519.PrivateKey) []byte {
	digest := sha512.Sum512(key.Seed())
	digest[0] &= 248
	digest[31] &= 127
	digest[31] |= 64
	return append([]byte(nil), digest[:32]...)
}

// ed25519PublicToX25519 maps an Edwards point to its Montgomery u coordinate, (1 + y) / (1 - y).
// The eight points of small order are refused: the identity (y = 1) has no u at all, and the
// rest map to the u values X25519 gives an all-zero secret for, so none is a public key.
func ed25519PublicToX25519(public []byte) ([]byte, error) {
	if len(public) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("publicKeyBase64 must be a 32-byte Ed25519 public key, got %d bytes", len(public))
	}
	point, err := new(edwards25519.Point).SetBytes(public)
	if err != nil {
		return nil, errors.New("publicKeyBase64 is not a point on the Ed25519 curve")
	}
	if new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 1 {
		return nil, errors.New("publicKeyBase64 is a low-order point, which has no usable X25519 public key")
	}
	return point.BytesMontgomery(), nil
}

func (h *Host) nativeEd25519Sign(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		PrivateKeyBase64 string `json:"privateKeyBase64"`
		Data             string `json:"data"`
		URLSafe          bool   `json:"urlSafe"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, errors.New("invalid Ed25519 request")
	}
	key, err := ed25519PrivateKey(spec.PrivateKeyBase64)
	if err != nil {
		return moejs.Value{}, err
	}
	data, err := decodeCryptoInput("data", spec.Data)
	if err != nil {
		return moejs.Value{}, err
	}
	sig := ed25519.Sign(key, data)
	if spec.URLSafe {
		return h.rt.FromGo(base64.RawURLEncoding.EncodeToString(sig))
	}
	return h.rt.FromGo(base64.StdEncoding.EncodeToString(sig))
}

func (h *Host) nativeEd25519PrivateToX25519(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	encoded, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, errors.New("privateKeyBase64 is required")
	}
	key, err := ed25519PrivateKey(encoded)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.rt.FromGo(base64.StdEncoding.EncodeToString(ed25519PrivateToX25519(key)))
}

func (h *Host) nativeEd25519PublicToX25519(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	encoded, err := h.stringArg(args, 0)
	if err != nil || strings.TrimSpace(encoded) == "" {
		return moejs.Value{}, errors.New("publicKeyBase64 is required")
	}
	public, err := decodeBase64Field("publicKeyBase64", encoded)
	if err != nil {
		return moejs.Value{}, err
	}
	out, err := ed25519PublicToX25519(public)
	if err != nil {
		return moejs.Value{}, err
	}
	return h.rt.FromGo(base64.StdEncoding.EncodeToString(out))
}

func (h *Host) nativeX25519SharedKey(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	raw, err := h.stringArg(args, 0)
	if err != nil {
		return moejs.Value{}, err
	}
	var spec struct {
		PrivateKeyBase64 string `json:"privateKeyBase64"`
		PublicKeyBase64  string `json:"publicKeyBase64"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return moejs.Value{}, errors.New("invalid X25519 request")
	}
	private, err := decodeBase64Field("privateKeyBase64", spec.PrivateKeyBase64)
	if err != nil {
		return moejs.Value{}, err
	}
	public, err := decodeBase64Field("publicKeyBase64", spec.PublicKeyBase64)
	if err != nil {
		return moejs.Value{}, err
	}
	if len(private) != curve25519.ScalarSize {
		return moejs.Value{}, fmt.Errorf("privateKeyBase64 must be a 32-byte X25519 private key, got %d bytes", len(private))
	}
	if len(public) != curve25519.PointSize {
		return moejs.Value{}, fmt.Errorf("publicKeyBase64 must be a 32-byte X25519 public key, got %d bytes", len(public))
	}
	shared, err := curve25519.X25519(private, public)
	if err != nil {
		return moejs.Value{}, errors.New("publicKeyBase64 is not a usable X25519 public key")
	}
	return h.rt.FromGo(base64.StdEncoding.EncodeToString(shared))
}

func (h *Host) cryptoNatives(rt *moejs.Runtime) map[string]any {
	return map[string]any{
		"sha256Hex":        rt.Function("sha256Hex", 1, h.nativeDigestHex(sha256.New)),
		"md5Hex":           rt.Function("md5Hex", 1, h.nativeDigestHex(md5.New)),
		"hmacSha256Hex":    rt.Function("hmacSha256Hex", 2, h.nativeHMACSHA256(hex.EncodeToString)),
		"hmacSha256Base64": rt.Function("hmacSha256Base64", 2, h.nativeHMACSHA256(base64.StdEncoding.EncodeToString)),
		"gzipBase64":       rt.Function("gzipBase64", 1, h.nativeGzipBase64),
		"gunzipBase64":     rt.Function("gunzipBase64", 2, h.nativeGunzip(false)),
		"gunzipText":       rt.Function("gunzipText", 2, h.nativeGunzip(true)),
		"aesEncryptBase64": rt.Function("aesEncryptBase64", 1, h.nativeAESBuffer(false)),
		"aesDecryptBase64": rt.Function("aesDecryptBase64", 1, h.nativeAESBuffer(true)),
		"aesCacheFile":     rt.Function("aesCacheFile", 3, h.nativeAESCacheFile),
		"ed25519Sign":      rt.Function("ed25519Sign", 1, h.nativeEd25519Sign),
		"ed25519PrivateToX25519": rt.Function("ed25519PrivateToX25519", 1,
			h.nativeEd25519PrivateToX25519),
		"ed25519PublicToX25519": rt.Function("ed25519PublicToX25519", 1,
			h.nativeEd25519PublicToX25519),
		"x25519SharedKey": rt.Function("x25519SharedKey", 1, h.nativeX25519SharedKey),
	}
}
