package com.mistermorph.console;

import java.io.IOException;
import java.io.OutputStream;
import java.net.ConnectException;
import java.net.InetAddress;
import java.net.NoRouteToHostException;
import java.net.ServerSocket;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.net.UnknownHostException;
import java.nio.charset.StandardCharsets;
import java.util.Map;
import javax.net.ssl.SSLHandshakeException;

/** Runs on the JDK alone (scripts/android-host.sh test): what `morph.net.diagnose` answers. */
public final class ConnectionProbeTest {
    private static void check(boolean ok, String what) {
        if (!ok) throw new AssertionError(what);
    }

    private static void kind(String wanted, Throwable error) {
        check(wanted.equals(ConnectionProbe.kindOf(error)), error + " is " + ConnectionProbe.kindOf(error) + ", wanted " + wanted);
    }

    public static void main(String[] args) throws Exception {
        // The exception's type decides, whatever it says.
        kind("dns", new UnknownHostException("Unable to resolve host \"nest.example.ts.net\": No address associated with hostname"));
        kind("dns", new UnknownHostException());
        kind("timeout", new SocketTimeoutException("failed to connect to /10.0.0.1 (port 9080) after 8000ms"));
        kind("refused", new ConnectException("Connection refused"));
        kind("refused", new ConnectException("anything else it may say"));
        kind("refused", new NoRouteToHostException("No route to host"));
        kind("tls", new SSLHandshakeException("Trust anchor for certification path not found."));
        kind("unknown", new IOException("Cleartext HTTP traffic to example.com not permitted"));
        kind("unknown", new IOException("Connection refused")); // the words alone decide nothing
        kind("unknown", new RuntimeException("timeout"));
        // A cause tells when the outer exception does not; the outer one when it does.
        kind("timeout", new IOException("wrapped", new SocketTimeoutException("timeout")));
        kind("tls", new SSLHandshakeException("wrapped").initCause(new SocketTimeoutException("Read timed out")));
        kind("tls", new SSLHandshakeException("handshake failed").initCause(new IOException("reset")));
        kind("dns", new RuntimeException(new IOException(new UnknownHostException("x"))));
        // A cause that is the exception itself, or a very long chain, ends.
        Throwable deep = new UnknownHostException("deep");
        for (int i = 0; i < 20; i++) deep = new IOException(deep);
        kind("unknown", deep);

        Map<String, Object> said = ConnectionProbe.failure(new UnknownHostException("no such host"));
        check("dns".equals(said.get("kind")), "a failure's kind: " + said);
        check("java.net.UnknownHostException: no such host".equals(said.get("detail")), "its type and words are the detail: " + said);
        check("java.net.ConnectException".equals(ConnectionProbe.failure(new ConnectException()).get("detail")), "no words: the type alone");

        // A name that cannot resolve (RFC 6761's .invalid).
        Map<String, Object> dns = ConnectionProbe.diagnose("http://console.invalid:9080/api/auth/config", 2000);
        check("dns".equals(dns.get("kind")), "an unresolvable name: " + dns);

        // A port nothing listens on.
        int free;
        try (ServerSocket taken = new ServerSocket(0, 1, InetAddress.getLoopbackAddress())) {
            free = taken.getLocalPort();
        }
        Map<String, Object> refused = ConnectionProbe.diagnose("http://127.0.0.1:" + free + "/api/auth/config", 2000);
        check("refused".equals(refused.get("kind")), "a closed port: " + refused);

        // A server that takes the connection and never answers.
        try (ServerSocket silent = new ServerSocket(0, 1, InetAddress.getLoopbackAddress())) {
            Map<String, Object> timeout = ConnectionProbe.diagnose("http://127.0.0.1:" + silent.getLocalPort() + "/api/auth/config", 300);
            check("timeout".equals(timeout.get("kind")), "no answer in time: " + timeout);
        }

        // A server that answers, whatever its status: the connection is fine.
        for (int status : new int[] {200, 401, 502}) {
            try (ServerSocket server = new ServerSocket(0, 1, InetAddress.getLoopbackAddress())) {
                Thread answering = new Thread(() -> {
                    try (Socket peer = server.accept()) {
                        peer.getInputStream().read(new byte[4096]);
                        OutputStream out = peer.getOutputStream();
                        out.write(("HTTP/1.1 " + status + " X\r\nContent-Length: 0\r\nConnection: close\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
                        out.flush();
                    } catch (IOException ignored) {
                        // The check below fails then.
                    }
                });
                answering.setDaemon(true);
                answering.start();
                Map<String, Object> answered = ConnectionProbe.diagnose("http://127.0.0.1:" + server.getLocalPort() + "/api/auth/config", 2000);
                check("http".equals(answered.get("kind")) && Integer.valueOf(status).equals(answered.get("status")), "an answer of " + status + ": " + answered);
                answering.join(2000);
            }
        }

        // A plain HTTP server asked over TLS: the handshake fails.
        try (ServerSocket plain = new ServerSocket(0, 1, InetAddress.getLoopbackAddress())) {
            Thread answering = new Thread(() -> {
                try (Socket peer = plain.accept()) {
                    peer.getOutputStream().write("HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n".getBytes(StandardCharsets.US_ASCII));
                    peer.getOutputStream().flush();
                } catch (IOException ignored) {
                    // The check below fails then.
                }
            });
            answering.setDaemon(true);
            answering.start();
            Map<String, Object> tls = ConnectionProbe.diagnose("https://127.0.0.1:" + plain.getLocalPort() + "/api/auth/config", 2000);
            check("tls".equals(tls.get("kind")), "TLS to a server without it: " + tls);
            answering.join(2000);
        }

        // Not an address at all: unknown, never a thrown exception.
        check("unknown".equals(ConnectionProbe.diagnose("not a url", 500).get("kind")), "no URL");
        check("unknown".equals(ConnectionProbe.diagnose("ftp://example.invalid/x", 500).get("kind")), "another scheme");
        System.out.println("ConnectionProbeTest: ok");
    }
}
