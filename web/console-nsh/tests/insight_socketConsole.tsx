// A test entry (tests/insight_stream_socket_after_switch.test.tsx): the console with a stand-in for
// the global `WebSocket`, since a headless app reaches no server. Each socket made, and each one
// closed, is told to the host (`morph.fixture.socket`: { id, url, event: "open" | "close" }).
import { host } from "nsh";
import "../App";

let made = 0;
class FakeSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;
  readyState = 1;
  onmessage: ((event: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onopen: (() => void) | null = null;
  readonly id = ++made;
  constructor(readonly url: string) {
    host.post("morph.fixture.socket", { id: this.id, url, event: "open" });
  }
  send() {}
  close() {
    if (this.readyState === 3) return;
    this.readyState = 3;
    host.post("morph.fixture.socket", { id: this.id, url: this.url, event: "close" });
    this.onclose?.();
  }
}
(globalThis as any).WebSocket = FakeSocket;
