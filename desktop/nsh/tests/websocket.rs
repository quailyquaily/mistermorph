//! Solo uses the global JavaScript WebSocket. Exercise the desktop engine with
//! its native transport (GPUI leaves `EngineConfig::websocket` unset).

use std::{
    net::TcpListener,
    sync::mpsc::{self, Sender},
    thread,
    time::{Duration, Instant},
};

use nsh_core::{ApproxTextEngine, MountBatch, MountItem};
use nsh_engine::{Bundle, Engine, EngineConfig, MountSink};
use tungstenite::Message;

const TIMEOUT: Duration = Duration::from_secs(5);

struct ReplySink(Sender<Result<String, String>>);

impl MountSink for ReplySink {
    fn submit(&self, batch: MountBatch) {
        for item in batch.items {
            if let MountItem::Text { text, .. } = item {
                let _ = self.0.send(Ok(text.text.clone()));
            }
        }
    }

    fn report_error(&self, message: &str) {
        let _ = self.0.send(Err(message.to_owned()));
    }
}

#[test]
fn native_websocket_mounts_each_partial_before_final() {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = listener.local_addr().unwrap();
    let frames = [
        ("First partial", false),
        ("Second partial", false),
        ("Final reply", true),
    ];
    let (ack_tx, ack_rx) = mpsc::channel();
    let server = thread::spawn(move || {
        listener.set_nonblocking(true).unwrap();
        let deadline = Instant::now() + TIMEOUT;
        let stream = loop {
            match listener.accept() {
                Ok((stream, _)) => break stream,
                Err(err)
                    if err.kind() == std::io::ErrorKind::WouldBlock
                        && Instant::now() < deadline =>
                {
                    thread::sleep(Duration::from_millis(5));
                }
                Err(err) => panic!("no WebSocket connection: {err}"),
            }
        };
        stream.set_nonblocking(false).unwrap();
        stream.set_read_timeout(Some(TIMEOUT)).unwrap();
        stream.set_write_timeout(Some(TIMEOUT)).unwrap();
        let mut socket = tungstenite::accept(stream).unwrap();
        for (text, done) in frames {
            socket
                .send(Message::Text(
                    format!(r#"{{"text":"{text}","done":{done}}}"#).into(),
                ))
                .unwrap();
            // Don't send the next frame until the engine mounts this one.
            ack_rx.recv_timeout(TIMEOUT).unwrap();
        }
    });

    let source = r#"
        import { mount, signal } from "nsh";
        import { element, insert } from "nsh:rt";
        const reply = signal("Waiting");
        mount(() => {
            const row = element("text");
            insert(row, () => reply());
            return row;
        });
        const socket = new WebSocket("ws://ADDRESS/api/stream/ws");
        socket.onerror = () => { throw new Error("test task socket failed"); };
        socket.onmessage = (event) => {
            const frame = JSON.parse(event.data);
            reply.set(frame.text);
            if (frame.done) socket.close();
        };
    "#;
    let bundle = Bundle::source(source.replace("ADDRESS", &address.to_string()))
        .with_capabilities_json(Some(r#"{"network":{"hosts":["127.0.0.1"]}}"#))
        .unwrap();
    let (tx, rx) = mpsc::channel();
    let _engine = Engine::start(
        EngineConfig::new(bundle),
        || ApproxTextEngine,
        ReplySink(tx),
    )
    .unwrap();
    for (expected, _) in frames {
        let deadline = Instant::now() + TIMEOUT;
        loop {
            let text = rx
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
                .expect("no reply text was mounted")
                .expect("JavaScript runtime error");
            if text == "Waiting" {
                continue;
            }
            assert_eq!(text, expected);
            ack_tx.send(()).unwrap();
            break;
        }
    }
    server.join().unwrap();
}
