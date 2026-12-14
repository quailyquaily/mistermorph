// A test entry (tests/insight_stream_socket_after_switch.test.tsx): the console with a stand-in for
// the global `WebSocket`, since a headless app reaches no server. Each socket made, and each one
// closed, is told to the host (`morph.fixture.socket`: { id, url, event: "open" | "close" }).
import { host } from "nsh";
import "../App";

let made = 0;
const liveSockets = new Map<number, FakeSocket>();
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
    liveSockets.set(this.id, this);
    host.post("morph.fixture.socket", { id: this.id, url, event: "open" });
  }
  send() {}
  close() {
    if (this.readyState === 3) return;
    this.readyState = 3;
    liveSockets.delete(this.id);
    host.post("morph.fixture.socket", { id: this.id, url: this.url, event: "close" });
    this.onclose?.();
  }
}
(globalThis as any).WebSocket = FakeSocket;

host.on("morph.fixture.socket.frame", (payload) => {
  const { frame } = (payload ?? {}) as { frame?: unknown };
  const data = JSON.stringify(frame ?? {});
  for (const sock of [...liveSockets.values()]) {
    sock.onmessage?.({ data });
  }
});

let frozenRafId = 0;
host.on("morph.fixture.freezeRaf", () => {
  (globalThis as any).requestAnimationFrame = () => ++frozenRafId;
  (globalThis as any).cancelAnimationFrame = () => {};
});
