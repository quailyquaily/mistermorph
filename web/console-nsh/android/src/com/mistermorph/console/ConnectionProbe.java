package com.mistermorph.console;

import java.net.ConnectException;
import java.net.HttpURLConnection;
import java.net.NoRouteToHostException;
import java.net.PortUnreachableException;
import java.net.SocketTimeoutException;
import java.net.URL;
import java.net.UnknownHostException;
import java.util.HashMap;
import java.util.Map;
import javax.net.ssl.SSLException;

/**
 * Why nothing answers at an address (`morph.net.diagnose`): the console's `fetch` (nsh's Net.java)
 * fails with an exception's words alone, which the console must not read to decide anything. This
 * tries the address once itself and answers with the kind of failure, told by the exception's
 * type: the name did not resolve ("dns"), the connection timed out ("timeout"), nothing took it
 * ("refused"), or it was not trusted ("tls"); "http" with the status when the server answers after
 * all, and "unknown" for anything else. The exception's own words go along as `detail`, for the
 * console to show folded away, never to branch on.
 *
 * <p>No Android in it: scripts/android-host.sh test runs it on the JDK.
 */
final class ConnectionProbe {
    private ConnectionProbe() {}

    static final String DNS = "dns";
    static final String TIMEOUT = "timeout";
    static final String REFUSED = "refused";
    static final String TLS = "tls";
    static final String HTTP = "http";
    static final String UNKNOWN = "unknown";

    /** How long the attempt waits to connect, and then for the answer's first line. */
    static final int TIMEOUT_MS = 8_000;

    /**
     * The kind of a failed connection, from the exception's type, or else from its causes' (the
     * outermost that says: Android wraps what a socket threw in an IOException of its own at times).
     */
    static String kindOf(Throwable error) {
        int depth = 0;
        for (Throwable at = error; at != null && depth < 8; at = at.getCause(), depth++) {
            if (at instanceof UnknownHostException) return DNS;
            if (at instanceof SocketTimeoutException) return TIMEOUT;
            if (at instanceof ConnectException || at instanceof NoRouteToHostException || at instanceof PortUnreachableException) return REFUSED;
            if (at instanceof SSLException) return TLS;
        }
        return UNKNOWN;
    }

    /** The answer for a failure: its kind, and the exception's type and words as the detail. */
    static Map<String, Object> failure(Throwable error) {
        Map<String, Object> answer = new HashMap<>();
        answer.put("kind", kindOf(error));
        String words = error.getMessage();
        answer.put("detail", error.getClass().getName() + (words == null || words.isEmpty() ? "" : ": " + words));
        return answer;
    }

    /** Tries `url` once (a GET whose body is not read) and answers what came of it. */
    static Map<String, Object> diagnose(String url, int timeoutMillis) {
        HttpURLConnection connection = null;
        try {
            connection = (HttpURLConnection) new URL(url).openConnection();
            connection.setConnectTimeout(timeoutMillis);
            connection.setReadTimeout(timeoutMillis);
            connection.setInstanceFollowRedirects(false);
            connection.setUseCaches(false);
            connection.setRequestMethod("GET");
            int status = connection.getResponseCode();
            Map<String, Object> answer = new HashMap<>();
            answer.put("kind", HTTP);
            answer.put("status", status);
            return answer;
        } catch (Exception | LinkageError error) {
            // A URL that is none, a scheme without a handler: not a connection's failure, so unknown.
            return failure(error);
        } finally {
            if (connection != null) connection.disconnect();
        }
    }
}
