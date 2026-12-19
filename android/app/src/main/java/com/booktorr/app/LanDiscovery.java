package com.booktorr.app;

import android.content.Context;
import android.net.wifi.WifiManager;
import android.os.SystemClock;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.UUID;

/**
 * Discovers BookTorr servers on the local network. Runs on a background thread
 * and exposes a polling result to the Web UI through BookTorrBridge, so it also
 * works when the Web UI itself was loaded from a remote BookTorr server.
 */
final class LanDiscovery {
    private static final String TAG = "BookTorr";
    private static final int DISCOVERY_PORT = 8097;
    private static final int PROTOCOL = 1;
    private static final int DEFAULT_TIMEOUT_MS = 2400;

    private final Context appContext;
    private final Object lock = new Object();

    private String state = "idle";
    private JSONArray servers = new JSONArray();
    private String error = "";
    private Thread thread;
    private volatile boolean cancelled = false;
    private volatile int timeoutMs = DEFAULT_TIMEOUT_MS;

    LanDiscovery(Context context) {
        this.appContext = context.getApplicationContext();
    }

    void start(int requestedTimeoutMs) {
        int timeout = requestedTimeoutMs;
        if (timeout <= 0) timeout = DEFAULT_TIMEOUT_MS;
        if (timeout < 800) timeout = 800;
        if (timeout > 6000) timeout = 6000;
        timeoutMs = timeout;
        synchronized (lock) {
            if ("scanning".equals(state) && thread != null && thread.isAlive()) {
                return;
            }
            state = "scanning";
            servers = new JSONArray();
            error = "";
            cancelled = false;
        }
        thread = new Thread(this::runScan, "booktorr-lan-scan");
        thread.setDaemon(true);
        thread.start();
    }

    void cancel() {
        cancelled = true;
    }

    String result() {
        synchronized (lock) {
            JSONObject out = new JSONObject();
            try {
                out.put("state", state);
                out.put("servers", servers);
                if (!error.isEmpty()) out.put("error", error);
            } catch (Exception ignored) {
            }
            return out.toString();
        }
    }

    private void finish(String finalState, JSONArray found, String message) {
        synchronized (lock) {
            state = finalState;
            servers = found == null ? new JSONArray() : found;
            error = message == null ? "" : message;
        }
    }

    private void runScan() {
        WifiManager.MulticastLock multicastLock = null;
        DatagramSocket socket = null;
        try {
            try {
                WifiManager wifi = (WifiManager) appContext.getSystemService(Context.WIFI_SERVICE);
                if (wifi != null) {
                    multicastLock = wifi.createMulticastLock("booktorr-lan-scan");
                    multicastLock.setReferenceCounted(false);
                    multicastLock.acquire();
                }
            } catch (Exception err) {
                Log.w(TAG, "cannot acquire multicast lock", err);
            }

            List<InetAddress> targets = collectTargets();
            if (targets.isEmpty()) {
                finish("done", new JSONArray(), "");
                return;
            }
            String nonce = UUID.randomUUID().toString().replace("-", "");
            byte[] probe = new JSONObject()
                    .put("app", "booktorr")
                    .put("protocol", PROTOCOL)
                    .put("type", "probe")
                    .put("nonce", nonce)
                    .toString()
                    .getBytes(StandardCharsets.UTF_8);

            socket = new DatagramSocket();
            socket.setBroadcast(true);
            socket.setSoTimeout(120);

            long deadline = SystemClock.elapsedRealtime() + timeoutMs;
            long nextSend = 0L;
            Map<String, JSONObject> found = new LinkedHashMap<>();
            byte[] buffer = new byte[4096];

            while (!cancelled && SystemClock.elapsedRealtime() < deadline) {
                long now = SystemClock.elapsedRealtime();
                if (now >= nextSend) {
                    for (InetAddress target : targets) {
                        try {
                            socket.send(new DatagramPacket(probe, probe.length, target, DISCOVERY_PORT));
                        } catch (Exception ignored) {
                        }
                    }
                    nextSend = now + 350L;
                }
                try {
                    DatagramPacket packet = new DatagramPacket(buffer, buffer.length);
                    socket.receive(packet);
                    if (packet.getLength() <= 0 || packet.getLength() >= buffer.length) continue;
                    String text = new String(buffer, 0, packet.getLength(), StandardCharsets.UTF_8);
                    JSONObject obj = new JSONObject(text);
                    if (!"booktorr".equals(obj.optString("app"))) continue;
                    if (obj.optInt("protocol", 0) != PROTOCOL) continue;
                    if (!"server".equals(obj.optString("type"))) continue;
                    if (!nonce.equals(obj.optString("nonce"))) continue;
                    int port = obj.optInt("port", 0);
                    InetAddress source = packet.getAddress();
                    if (port < 1 || port > 65535 || !(source instanceof Inet4Address)) continue;
                    String host = source.getHostAddress();
                    if (host == null || host.isEmpty()) continue;
                    String url = "http://" + host + ":" + port;
                    if (found.containsKey(url)) continue;
                    String name = obj.optString("name", "").trim();
                    if (name.isEmpty()) name = "BookTorr";
                    JSONObject server = new JSONObject();
                    server.put("id", obj.optString("id", ""));
                    server.put("name", name);
                    server.put("host", host);
                    server.put("port", port);
                    server.put("url", url);
                    server.put("auth_required", obj.optBoolean("auth_required", false));
                    server.put("version", obj.optString("version", ""));
                    server.put("platform", obj.optString("platform", ""));
                    found.put(url, server);
                } catch (SocketTimeoutException ignored) {
                } catch (Exception err) {
                    if (!cancelled) Log.d(TAG, "lan scan packet: " + err);
                }
            }

            JSONArray out = new JSONArray();
            List<JSONObject> list = new ArrayList<>(found.values());
            list.sort((a, b) -> {
                int cmp = a.optString("name", "").compareToIgnoreCase(b.optString("name", ""));
                if (cmp != 0) return cmp;
                return a.optString("url", "").compareTo(b.optString("url", ""));
            });
            for (JSONObject item : list) out.put(item);
            finish("done", out, "");
        } catch (Exception err) {
            Log.w(TAG, "lan scan failed", err);
            finish("error", new JSONArray(), err.getMessage() == null ? "LAN scan failed" : err.getMessage());
        } finally {
            if (socket != null) {
                try {
                    socket.close();
                } catch (Exception ignored) {
                }
            }
            if (multicastLock != null) {
                try {
                    multicastLock.release();
                } catch (Exception ignored) {
                }
            }
        }
    }

    private List<InetAddress> collectTargets() {
        List<InetAddress> targets = new ArrayList<>();
        Map<String, Boolean> seen = new LinkedHashMap<>();
        try {
            addTarget(targets, seen, InetAddress.getByName("255.255.255.255"));
        } catch (Exception err) {
            Log.w(TAG, "cannot resolve broadcast address", err);
        }
        try {
            Enumeration<NetworkInterface> interfaces = NetworkInterface.getNetworkInterfaces();
            while (interfaces != null && interfaces.hasMoreElements()) {
                NetworkInterface ni = interfaces.nextElement();
                if (ni == null || !ni.isUp() || ni.isLoopback()) continue;
                for (InterfaceAddress ia : ni.getInterfaceAddresses()) {
                    if (ia == null) continue;
                    InetAddress address = ia.getAddress();
                    if (!(address instanceof Inet4Address)) continue;
                    InetAddress broadcast = ia.getBroadcast();
                    if (broadcast == null) {
                        broadcast = subnetBroadcast(address, ia.getNetworkPrefixLength());
                    }
                    addTarget(targets, seen, broadcast);
                }
            }
        } catch (Exception err) {
            Log.w(TAG, "cannot enumerate network interfaces", err);
        }
        return targets;
    }

    private static void addTarget(List<InetAddress> targets, Map<String, Boolean> seen, InetAddress address) {
        if (address == null || !(address instanceof Inet4Address)) return;
        String key = address.getHostAddress();
        if (key == null || key.isEmpty() || seen.containsKey(key)) return;
        seen.put(key, Boolean.TRUE);
        targets.add(address);
    }

    private static InetAddress subnetBroadcast(InetAddress address, int prefixLength) {
        try {
            if (prefixLength < 0) return null;
            byte[] ip = address.getAddress();
            if (ip.length != 4) return null;
            int prefix = Math.min(prefixLength, 32);
            int mask = prefix == 0 ? 0 : (int) (0xFFFFFFFFL << (32 - prefix));
            byte[] broadcast = new byte[4];
            for (int i = 0; i < 4; i++) {
                int maskByte = (mask >>> (24 - i * 8)) & 0xFF;
                broadcast[i] = (byte) ((ip[i] & 0xFF) | (~maskByte & 0xFF));
            }
            return InetAddress.getByAddress(broadcast);
        } catch (Exception err) {
            return null;
        }
    }
}
