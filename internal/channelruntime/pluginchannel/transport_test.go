package pluginchannel

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/websocket"
)

const transportManifest = `{
  "name": "test-transport",
  "description": "test transport primitives",
  "channel": {
    "id": "test_transport",
    "entry": "channel.js",
    "contact_prefixes": ["test_transport:"],
    "capabilities": ["dm", "files"]
  }
}`

// startTransportHost starts a channel module whose only work is the test's own functions.
func startTransportHost(t *testing.T, module string) (*jsHost, string) {
	t.Helper()
	plugin, _ := writeTestPlugin(t, transportManifest, map[string]string{"channel.js": module})
	cacheDir := t.TempDir()
	host, err := startJSHost(context.Background(), jsHostOptions{
		Plugin:       plugin,
		Config:       map[string]any{},
		FileCacheDir: cacheDir,
	})
	if err != nil {
		t.Fatalf("startJSHost: %v", err)
	}
	t.Cleanup(func() { host.Close() })
	return host, cacheDir
}

// A WebSocket asks for its subprotocols and says which one the server took, and a binary frame
// goes out and comes back byte for byte; text frames are read as they always were.
func TestJSHostWebSocketSubprotocolsAndBinaryFrames(t *testing.T) {
	type received struct {
		Type    int
		Payload []byte
	}
	var mu sync.Mutex
	var offered []string
	var frames []received

	upgrader := websocket.Upgrader{
		CheckOrigin:  func(*http.Request) bool { return true },
		Subprotocols: []string{"Mixin-Blaze-1"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		offered = append(offered, r.Header.Get("Sec-WebSocket-Protocol"))
		mu.Unlock()
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			mu.Lock()
			frames = append(frames, received{Type: mt, Payload: append([]byte(nil), msg...)})
			mu.Unlock()
			_ = conn.WriteMessage(mt, msg)
		}
	}))
	defer srv.Close()

	host, _ := startTransportHost(t, `
async function failure(work) {
  try {
    await work();
    return "";
  } catch (err) {
    return String(err && err.message || err);
  }
}

export default {
  async run(host) {},
  async exercise(host, req) {
    const wsUrl = req.baseUrl.replace(/^http/, "ws") + "/ws";

    const plain = await host.openWebSocket(wsUrl);
    await plain.send("hello");
    let plainReply = "";
    for await (const frame of plain) {
      plainReply = frame;
      break;
    }

    const ws = await host.openWebSocket(wsUrl, { protocols: ["x-unknown", "Mixin-Blaze-1"], binaryFrames: "object" });
    await ws.sendBinary("gP8A/g==");
    const binaryFrame = await ws.nextFrame();
    await ws.send("text one");
    const textFrame = await ws.nextFrame();
    // URL-safe and without padding: the same four bytes.
    await ws.sendBinary("gP8A_g");
    await ws.send({ kind: "json" });
    await ws.sendBinary("");
    const iterated = [];
    for await (const frame of ws) {
      iterated.push(frame);
      if (iterated.length === 3) break;
    }
    const afterBreak = await ws.nextFrame();

    const other = await host.openWebSocket(wsUrl, { protocols: ["Mixin-Blaze-1"] });
    const notBase64 = await failure(() => other.sendBinary("not base64!"));
    const mixed = await failure(() => other.sendBinary("gP8A_g+/"));
    const notString = await failure(() => other.sendBinary([128, 255]));
    await other.close();
    const emptyName = await failure(() => host.openWebSocket(wsUrl, { protocols: ["Mixin-Blaze-1", " "] }));

    return {
      plainReply,
      plainProtocol: plain.protocol,
      protocol: ws.protocol,
      frozen: Object.isFrozen(ws),
      binaryFrame,
      binaryFrameKeys: Object.keys(binaryFrame).sort(),
      textFrame,
      iterated,
      afterBreak,
      notBase64,
      mixed,
      notString,
      emptyName,
    };
  }
};
`)

	var out struct {
		PlainReply      string         `json:"plainReply"`
		PlainProtocol   *string        `json:"plainProtocol"`
		Protocol        string         `json:"protocol"`
		Frozen          bool           `json:"frozen"`
		BinaryFrame     map[string]any `json:"binaryFrame"`
		BinaryFrameKeys []string       `json:"binaryFrameKeys"`
		TextFrame       map[string]any `json:"textFrame"`
		Iterated        []any          `json:"iterated"`
		AfterBreak      map[string]any `json:"afterBreak"`
		NotBase64       string         `json:"notBase64"`
		Mixed           string         `json:"mixed"`
		NotString       string         `json:"notString"`
		EmptyName       string         `json:"emptyName"`
	}
	if err := host.CallHook(context.Background(), "exercise", map[string]any{"baseUrl": srv.URL}, &out); err != nil {
		t.Fatalf("CallHook(exercise): %v", err)
	}

	if out.PlainReply != "hello" {
		t.Errorf("a text frame read by for await = %q, want the string hello", out.PlainReply)
	}
	if out.PlainProtocol == nil || *out.PlainProtocol != "" {
		t.Errorf("protocol of a connection that asked for none = %v, want an empty string", out.PlainProtocol)
	}
	if out.Protocol != "Mixin-Blaze-1" {
		t.Errorf("protocol = %q, want Mixin-Blaze-1", out.Protocol)
	}
	if !out.Frozen {
		t.Error("the connection is not frozen")
	}

	want := []byte{0x80, 0xff, 0x00, 0xfe}
	if got := strings.Join(out.BinaryFrameKeys, ","); got != "binary,dataBase64,done" {
		t.Errorf("a binary frame's fields = %s, want binary,dataBase64,done", got)
	}
	if out.BinaryFrame["done"] != false || out.BinaryFrame["binary"] != true {
		t.Errorf("binary frame = %v", out.BinaryFrame)
	}
	encoded, _ := out.BinaryFrame["dataBase64"].(string)
	if got, err := base64.StdEncoding.DecodeString(encoded); err != nil || !bytes.Equal(got, want) {
		t.Errorf("binary frame carries %x (%v), want %x", got, err, want)
	}
	if out.TextFrame["done"] != false || out.TextFrame["data"] != "text one" || out.TextFrame["binary"] != false {
		t.Errorf("text frame = %v, want {done:false, data:\"text one\", binary:false}", out.TextFrame)
	}
	if _, has := out.TextFrame["dataBase64"]; has {
		t.Errorf("a text frame has dataBase64: %v", out.TextFrame)
	}

	if len(out.Iterated) != 3 {
		t.Fatalf("for await read %d frames, want 3: %v", len(out.Iterated), out.Iterated)
	}
	first, _ := out.Iterated[0].(map[string]any)
	if len(first) != 2 || first["binary"] != true || first["dataBase64"] != "gP8A/g==" {
		t.Errorf("for await gave %v for a binary frame, want {binary:true, dataBase64:\"gP8A/g==\"}", out.Iterated[0])
	}
	if out.Iterated[1] != `{"kind":"json"}` {
		t.Errorf("for await gave %v for a text frame, want the string", out.Iterated[1])
	}
	third, _ := out.Iterated[2].(map[string]any)
	if third["binary"] != true || third["dataBase64"] != "" {
		t.Errorf("for await gave %v for an empty binary frame", out.Iterated[2])
	}
	if out.AfterBreak["done"] != true {
		t.Errorf("after the loop was left, nextFrame = %v, want done", out.AfterBreak)
	}

	if !strings.Contains(out.NotBase64, "base64") {
		t.Errorf("sendBinary of text that is not base64 failed with %q", out.NotBase64)
	}
	if !strings.Contains(out.Mixed, "base64") {
		t.Errorf("sendBinary of mixed alphabets failed with %q", out.Mixed)
	}
	if !strings.Contains(out.NotString, "base64 string") {
		t.Errorf("sendBinary of an array failed with %q", out.NotString)
	}
	if !strings.Contains(out.EmptyName, "empty name") {
		t.Errorf("an empty subprotocol name failed with %q", out.EmptyName)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(offered) != 3 || offered[0] != "" || strings.ReplaceAll(offered[1], ", ", ",") != "x-unknown,Mixin-Blaze-1" || offered[2] != "Mixin-Blaze-1" {
		t.Errorf("Sec-WebSocket-Protocol of the dials = %q", offered)
	}
	wantFrames := []received{
		{websocket.TextMessage, []byte("hello")},
		{websocket.BinaryMessage, want},
		{websocket.TextMessage, []byte("text one")},
		{websocket.BinaryMessage, want},
		{websocket.TextMessage, []byte(`{"kind":"json"}`)},
		{websocket.BinaryMessage, nil},
	}
	if len(frames) != len(wantFrames) {
		t.Fatalf("the server read %d frames, want %d: %v", len(frames), len(wantFrames), frames)
	}
	for i, f := range frames {
		if f.Type != wantFrames[i].Type || !bytes.Equal(f.Payload, wantFrames[i].Payload) {
			t.Errorf("frame %d = type %d %x, want type %d %x", i, f.Type, f.Payload, wantFrames[i].Type, wantFrames[i].Payload)
		}
	}
	// The dialer every connection shares was not given this connection's subprotocols.
	if len(websocket.DefaultDialer.Subprotocols) != 0 {
		t.Errorf("the shared dialer now has subprotocols %v", websocket.DefaultDialer.Subprotocols)
	}
}

// host.uploadFile sends a cached file as the whole body of a request, with its length, and
// refuses a file that is not in the file cache.
func TestJSHostUploadFile(t *testing.T) {
	type upload struct {
		Method, ContentType, Token string
		ContentLength              int64
		Chunked                    bool
		Body                       []byte
	}
	var mu sync.Mutex
	var uploads []upload

	payload := bytes.Repeat([]byte{0x80, 0xff, 0x00, 0xfe, 'm', 'o', 'r', 'p', 'h'}, 30000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file.bin":
			_, _ = w.Write(payload)
		case "/empty.bin":
		case "/moved":
			http.Redirect(w, r, "/put", http.StatusTemporaryRedirect)
		case "/put":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploads = append(uploads, upload{
				Method:        r.Method,
				ContentType:   r.Header.Get("Content-Type"),
				Token:         r.Header.Get("X-Upload-Token"),
				ContentLength: r.ContentLength,
				Chunked:       len(r.TransferEncoding) > 0,
				Body:          body,
			})
			n := len(uploads)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Upload-Id", "up-1")
			if r.URL.Query().Get("fail") != "" {
				w.WriteHeader(http.StatusForbidden)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"n": n, "size": len(body)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, []byte("not for sending"), 0o600); err != nil {
		t.Fatal(err)
	}

	host, cacheDir := startTransportHost(t, `
async function failure(work) {
  try {
    await work();
    return "";
  } catch (err) {
    return String(err && err.message || err);
  }
}

export default {
  async run(host) {},
  async exercise(host, req) {
    const dl = await host.downloadToCache(req.baseUrl + "/file.bin", { fileName: "video.mp4" });
    const empty = await host.downloadToCache(req.baseUrl + "/empty.bin", { fileName: "empty.bin" });
    const put = await host.uploadFile(req.baseUrl + "/put", {
      method: "put",
      headers: { "X-Upload-Token": "tok-1" },
      filePath: dl.path,
      contentType: "video/mp4",
      timeoutMs: 20000,
    });
    const post = await host.uploadFile(req.baseUrl + "/put", { filePath: dl.path });
    const typed = await host.uploadFile(req.baseUrl + "/put", {
      headers: { "content-type": "image/png" },
      filePath: dl.path,
    });
    const moved = await host.uploadFile(req.baseUrl + "/moved", { method: "PUT", filePath: dl.path });
    const none = await host.uploadFile(req.baseUrl + "/put", { filePath: empty.path });
    const refused = await host.uploadFile(req.baseUrl + "/put?fail=1", { filePath: dl.path });
    return {
      put: { ok: put.ok, status: put.status, headers: put.headers, json: put.json(), text: put.text },
      post: post.json(),
      typed: typed.json(),
      moved: moved.json(),
      none: none.json(),
      refused: { ok: refused.ok, status: refused.status },
      outside: await failure(() => host.uploadFile(req.baseUrl + "/put", { filePath: req.outside })),
      link: await failure(() => host.uploadFile(req.baseUrl + "/put", { filePath: req.link })),
      folder: await failure(() => host.uploadFile(req.baseUrl + "/put", { filePath: req.folder })),
      missing: await failure(() => host.uploadFile(req.baseUrl + "/put", {})),
    };
  }
};
`)
	// A link in the file cache to a file outside it is a file outside it.
	link := filepath.Join(cacheDir, "link.bin")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	var out struct {
		Put struct {
			OK      bool              `json:"ok"`
			Status  int               `json:"status"`
			Headers map[string]string `json:"headers"`
			JSON    struct {
				N    int `json:"n"`
				Size int `json:"size"`
			} `json:"json"`
			Text string `json:"text"`
		} `json:"put"`
		Refused struct {
			OK     bool `json:"ok"`
			Status int  `json:"status"`
		} `json:"refused"`
		Outside string `json:"outside"`
		Link    string `json:"link"`
		Folder  string `json:"folder"`
		Missing string `json:"missing"`
	}
	req := map[string]any{"baseUrl": srv.URL, "outside": outside, "link": link, "folder": cacheDir}
	if err := host.CallHook(context.Background(), "exercise", req, &out); err != nil {
		t.Fatalf("CallHook(exercise): %v", err)
	}

	if !out.Put.OK || out.Put.Status != 200 || out.Put.JSON.N != 1 || out.Put.JSON.Size != len(payload) {
		t.Errorf("the response of the PUT = %+v", out.Put)
	}
	if out.Put.Headers["x-upload-id"] != "up-1" || out.Put.Headers["content-type"] != "application/json" {
		t.Errorf("the response's headers = %v, want them with names in lower case", out.Put.Headers)
	}
	if !strings.Contains(out.Put.Text, `"size"`) {
		t.Errorf("the response's text = %q", out.Put.Text)
	}
	if out.Refused.OK || out.Refused.Status != http.StatusForbidden {
		t.Errorf("a refused upload = %+v, want ok false and 403", out.Refused)
	}
	for name, got := range map[string]string{"a file outside the file cache": out.Outside, "a link out of the file cache": out.Link} {
		if !strings.Contains(got, "outside file_cache_dir") {
			t.Errorf("%s failed with %q", name, got)
		}
	}
	if !strings.Contains(out.Folder, "directory") {
		t.Errorf("a folder failed with %q", out.Folder)
	}
	if !strings.Contains(out.Missing, "file path is required") {
		t.Errorf("no filePath failed with %q", out.Missing)
	}

	mu.Lock()
	defer mu.Unlock()
	// The redirect is followed by sending the file again, so "moved" is one upload.
	want := []upload{
		{Method: "PUT", ContentType: "video/mp4", Token: "tok-1", ContentLength: int64(len(payload)), Body: payload},
		{Method: "POST", ContentType: "application/octet-stream", ContentLength: int64(len(payload)), Body: payload},
		{Method: "POST", ContentType: "image/png", ContentLength: int64(len(payload)), Body: payload},
		{Method: "PUT", ContentType: "application/octet-stream", ContentLength: int64(len(payload)), Body: payload},
		{Method: "POST", ContentType: "application/octet-stream", ContentLength: 0, Body: []byte{}},
		{Method: "POST", ContentType: "application/octet-stream", ContentLength: int64(len(payload)), Body: payload},
	}
	if len(uploads) != len(want) {
		t.Fatalf("the server took %d uploads, want %d", len(uploads), len(want))
	}
	for i, got := range uploads {
		w := want[i]
		if got.Method != w.Method || got.ContentType != w.ContentType || got.Token != w.Token ||
			got.ContentLength != w.ContentLength || got.Chunked || !bytes.Equal(got.Body, w.Body) {
			t.Errorf("upload %d = %s %q token %q length %d chunked %v, %d bytes; want %s %q token %q length %d, %d bytes (the same: %v)",
				i, got.Method, got.ContentType, got.Token, got.ContentLength, got.Chunked, len(got.Body),
				w.Method, w.ContentType, w.Token, w.ContentLength, len(w.Body), bytes.Equal(got.Body, w.Body))
		}
	}
}

// host.downloadToCache says what the file's digests are, and keeps no file whose digest is not
// the one that was expected.
func TestJSHostDownloadToCacheDigests(t *testing.T) {
	payload := bytes.Repeat([]byte{0x80, 0xff, 0x00, 0xfe, 'd', 'i', 'g'}, 20000)
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		switch r.URL.Path {
		case "/file.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		case "/empty.bin":
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	shaSum := sha256.Sum256(payload)
	md5Sum := md5.Sum(payload)
	wantSHA, wantMD5 := hex.EncodeToString(shaSum[:]), hex.EncodeToString(md5Sum[:])
	wrongSHA, wrongMD5 := strings.Repeat("0", 64), strings.Repeat("f", 32)

	host, cacheDir := startTransportHost(t, `
async function failure(work) {
  try {
    await work();
    return "";
  } catch (err) {
    return String(err && err.message || err);
  }
}

export default {
  async run(host) {},
  async exercise(host, req) {
    const url = req.baseUrl + "/file.bin";
    const plain = await host.downloadToCache(url, { fileName: "a.bin" });
    const empty = await host.downloadToCache(req.baseUrl + "/empty.bin", { fileName: "empty.bin" });
    const matched = await host.downloadToCache(url, {
      fileName: "b.bin",
      expectedSha256: req.sha.toUpperCase(),
      expectedMd5: " " + req.md5.toUpperCase() + " ",
    });
    return {
      plain,
      empty,
      matched,
      wrongSha: await failure(() => host.downloadToCache(url, { fileName: "c.bin", expectedSha256: req.wrongSha })),
      wrongMd5: await failure(() => host.downloadToCache(url, { fileName: "d.bin", expectedMd5: req.wrongMd5 })),
      wrongMd5RightSha: await failure(() => host.downloadToCache(url, { fileName: "e.bin", expectedSha256: req.sha, expectedMd5: req.wrongMd5 })),
      shortSha: await failure(() => host.downloadToCache(url, { fileName: "f.bin", expectedSha256: req.sha.slice(0, 40) })),
      notHexMd5: await failure(() => host.downloadToCache(url, { fileName: "g.bin", expectedMd5: "z".repeat(32) })),
      emptySha: await failure(() => host.downloadToCache(url, { fileName: "h.bin", expectedSha256: "" })),
      blankMd5: await failure(() => host.downloadToCache(url, { fileName: "i.bin", expectedMd5: "   " })),
      emptyMd5RightSha: await failure(() => host.downloadToCache(url, { fileName: "j.bin", expectedSha256: req.sha, expectedMd5: "" })),
      nullSha: await failure(() => host.downloadToCache(url, { fileName: "k.bin", expectedSha256: null })),
      numberMd5: await failure(() => host.downloadToCache(url, { fileName: "l.bin", expectedMd5: 5 })),
      undefinedBoth: await host.downloadToCache(url, { fileName: "m.bin", expectedSha256: undefined, expectedMd5: undefined }),
    };
  }
};
`)

	var out struct {
		Plain            DownloadedMedia `json:"plain"`
		Empty            DownloadedMedia `json:"empty"`
		Matched          DownloadedMedia `json:"matched"`
		WrongSHA         string          `json:"wrongSha"`
		WrongMD5         string          `json:"wrongMd5"`
		WrongMD5RightSHA string          `json:"wrongMd5RightSha"`
		ShortSHA         string          `json:"shortSha"`
		NotHexMD5        string          `json:"notHexMd5"`
		EmptySHA         string          `json:"emptySha"`
		BlankMD5         string          `json:"blankMd5"`
		EmptyMD5RightSHA string          `json:"emptyMd5RightSha"`
		NullSHA          string          `json:"nullSha"`
		NumberMD5        string          `json:"numberMd5"`
		UndefinedBoth    DownloadedMedia `json:"undefinedBoth"`
	}
	req := map[string]any{"baseUrl": srv.URL, "sha": wantSHA, "md5": wantMD5, "wrongSha": wrongSHA, "wrongMd5": wrongMD5}
	if err := host.CallHook(context.Background(), "exercise", req, &out); err != nil {
		t.Fatalf("CallHook(exercise): %v", err)
	}

	for name, got := range map[string]DownloadedMedia{"with nothing expected": out.Plain, "with both digests expected": out.Matched, "with both digests undefined": out.UndefinedBoth} {
		if got.SHA256 != wantSHA || got.MD5 != wantMD5 || got.Size != int64(len(payload)) {
			t.Errorf("a download %s = sha256 %q md5 %q size %d, want %q %q %d", name, got.SHA256, got.MD5, got.Size, wantSHA, wantMD5, len(payload))
		}
		if onDisk, err := os.ReadFile(got.Path); err != nil || !bytes.Equal(onDisk, payload) {
			t.Errorf("a download %s is not on the disk as it was sent (%v)", name, err)
		}
	}
	// The digests of no bytes at all.
	if out.Empty.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" || out.Empty.MD5 != "d41d8cd98f00b204e9800998ecf8427e" {
		t.Errorf("an empty download = sha256 %q md5 %q", out.Empty.SHA256, out.Empty.MD5)
	}

	if !strings.Contains(out.WrongSHA, "sha256 mismatch") || !strings.Contains(out.WrongSHA, wrongSHA) || !strings.Contains(out.WrongSHA, wantSHA) {
		t.Errorf("a wrong sha256 failed with %q, want a mismatch that names both digests", out.WrongSHA)
	}
	if !strings.Contains(out.WrongMD5, "md5 mismatch") || !strings.Contains(out.WrongMD5, wrongMD5) || !strings.Contains(out.WrongMD5, wantMD5) {
		t.Errorf("a wrong md5 failed with %q, want a mismatch that names both digests", out.WrongMD5)
	}
	if !strings.Contains(out.WrongMD5RightSHA, "md5 mismatch") {
		t.Errorf("a wrong md5 beside a right sha256 failed with %q", out.WrongMD5RightSHA)
	}
	if !strings.Contains(out.ShortSHA, "expectedSha256 must be 64 hex characters") {
		t.Errorf("a short sha256 failed with %q", out.ShortSHA)
	}
	if !strings.Contains(out.NotHexMD5, "expectedMd5 must be 32 hex characters") {
		t.Errorf("an md5 that is not hex failed with %q", out.NotHexMD5)
	}

	// A digest that is given but empty, blank, null or not a string is no digest: it is refused
	// like any other malformed one, and is not read as "nothing to check".
	for name, c := range map[string][2]string{
		"an empty sha256":                    {out.EmptySHA, "expectedSha256 must be 64 hex characters"},
		"a blank md5":                        {out.BlankMD5, "expectedMd5 must be 32 hex characters"},
		"an empty md5 beside a right sha256": {out.EmptyMD5RightSHA, "expectedMd5 must be 32 hex characters"},
		"a null sha256":                      {out.NullSHA, "expectedSha256 must be 64 hex characters"},
		"an md5 that is a number":            {out.NumberMD5, "expectedMd5 must be 32 hex characters"},
	} {
		if !strings.Contains(c[0], c[1]) {
			t.Errorf("%s failed with %q, want %q", name, c[0], c[1])
		}
	}

	// Only the four downloads that passed are kept; a digest that cannot be one is not fetched.
	entries, err := os.ReadDir(filepath.Join(cacheDir, "test_transport"))
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, e := range entries {
		_, name, _ := strings.Cut(e.Name(), "_")
		kept = append(kept, name)
	}
	if got := strings.Join(kept, ","); len(kept) != 4 || !strings.Contains(got, "a.bin") || !strings.Contains(got, "b.bin") || !strings.Contains(got, "empty.bin") || !strings.Contains(got, "m.bin") {
		t.Errorf("the file cache keeps %v, want a.bin, b.bin, empty.bin and m.bin only", kept)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 7 {
		t.Errorf("the server was asked %d times, want 7 (a malformed digest asks for nothing)", requests)
	}
}

// The declaration file has what the host gives a channel module for these transports.
func TestChannelDeclarationHasTransportAdditions(t *testing.T) {
	declared, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "schema", "morph-plugin-channel.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	prelude, err := os.ReadFile(filepath.Join("..", "..", "pluginjs", "jsvm", "host.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"uploadFile(url: string, init: RawUploadInit)", "uploadFile: async (url, init = {})"},
		{"export interface RawUploadInit", `json:"contentType"`},
		{"protocols?: string[]", `json:"protocols"`},
		{`binaryFrames?: "object"`, `json:"binaryFrames"`},
		{"readonly protocol: string", "protocol: typeof protocol"},
		{"sendBinary(dataBase64: string): Promise<void>", "sendBinary: async (dataBase64)"},
		{"export interface WebSocketBinaryFrame", `"dataBase64":`},
		{"expectedSha256?: string", `json:"expectedSha256"`},
		{"expectedMd5?: string", `json:"expectedMd5"`},
		{"sha256?: string", `json:"sha256,omitempty"`},
		{"md5?: string", `json:"md5,omitempty"`},
	} {
		if !strings.Contains(string(declared), pair[0]) {
			t.Errorf("morph-plugin-channel.d.ts does not have %q", pair[0])
		}
		source := string(prelude)
		if strings.HasSuffix(pair[1], `omitempty"`) {
			events, err := os.ReadFile(filepath.Join("..", "..", "pluginjs", "jsvm", "events.go"))
			if err != nil {
				t.Fatal(err)
			}
			source = string(events)
		}
		if !strings.Contains(source, pair[1]) {
			t.Errorf("the host does not have %q, which the declaration file's %q stands for", pair[1], pair[0])
		}
	}
}
