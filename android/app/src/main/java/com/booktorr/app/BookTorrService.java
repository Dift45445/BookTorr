package com.booktorr.app;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.IBinder;
import android.os.PowerManager;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

public class BookTorrService extends Service {
    private static final String TAG = "BookTorr";
    private static final String CHANNEL_ID = "booktorr";
    private static final int NOTIFICATION_ID = 1;
    private static final String SERVER_URL = "http://127.0.0.1:8090";

    public static final String PREFS = "booktorr";
    public static final String KEY_AUTO_START = "auto_start";
    public static final String KEY_WIFI_ONLY = "wifi_only";
    public static final String KEY_STOP_LOCAL = "stop_local_on_remote";
    public static final String KEY_REMOTE_MODE = "remote_mode";
    public static final String KEY_REMOTE_URL = "remote_url";

    public static final String ACTION_STOP = "com.booktorr.app.action.STOP";
    public static final String ACTION_START = "com.booktorr.app.action.START";
    public static final String ACTION_REFRESH_NETWORK = "com.booktorr.app.action.REFRESH_NETWORK";

    private Process process;
    private PowerManager.WakeLock wakeLock;
    private WifiManager.WifiLock wifiLock;
    private ConnectivityManager connectivityManager;
    private ConnectivityManager.NetworkCallback networkCallback;

    @Override
    public void onCreate() {
        super.onCreate();
        createNotificationChannel();
        registerNetworkCallback();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_STOP.equals(intent.getAction())) {
            stopServer();
            stopSelf();
            return START_NOT_STICKY;
        }
        startForeground(NOTIFICATION_ID, buildNotification());
        if (process == null || !process.isAlive()) {
            acquireLocks();
            startServer();
        }
        if (intent != null && ACTION_REFRESH_NETWORK.equals(intent.getAction())) {
            applyNetworkPolicy();
        }
        return START_STICKY;
    }

    private void acquireLocks() {
        try {
            if (wakeLock == null) {
                PowerManager power = (PowerManager) getSystemService(Context.POWER_SERVICE);
                if (power != null) {
                    wakeLock = power.newWakeLock(
                            PowerManager.PARTIAL_WAKE_LOCK, "booktorr:server");
                    wakeLock.setReferenceCounted(false);
                    wakeLock.acquire();
                }
            }
            if (wifiLock == null) {
                WifiManager wifi = (WifiManager) getApplicationContext()
                        .getSystemService(Context.WIFI_SERVICE);
                if (wifi != null) {
                    int mode = Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q
                            ? WifiManager.WIFI_MODE_FULL_HIGH_PERF
                            : WifiManager.WIFI_MODE_FULL;
                    wifiLock = wifi.createWifiLock(mode, "booktorr:wifi");
                    wifiLock.setReferenceCounted(false);
                    wifiLock.acquire();
                }
            }
        } catch (Exception err) {
            Log.w(TAG, "cannot acquire wake locks", err);
        }
    }

    private void releaseLocks() {
        try {
            if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        } catch (Exception ignored) {
        }
        wakeLock = null;
        try {
            if (wifiLock != null && wifiLock.isHeld()) wifiLock.release();
        } catch (Exception ignored) {
        }
        wifiLock = null;
    }

    private void startServer() {
        File dataDir = new File(getFilesDir(), "data");
        if (!dataDir.exists() && !dataDir.mkdirs()) {
            Log.e(TAG, "cannot create data directory");
            return;
        }
        File executable = new File(getApplicationInfo().nativeLibraryDir, "libbooktorr.so");
        try {
            ProcessBuilder builder = new ProcessBuilder(
                    executable.getAbsolutePath(),
                    "-addr", "127.0.0.1:8090",
                    "-open-browser=false",
                    "-dir", dataDir.getAbsolutePath());
            builder.directory(dataDir);
            builder.redirectErrorStream(true);
            // Skip the classic-storage re-exec on Android: the process is
            // already started with the environment the torrent library needs.
            builder.environment().put("TORRENT_STORAGE_DEFAULT_FILE_IO", "classic");
            process = builder.start();
            Thread reader = new Thread(() -> {
                try (BufferedReader input = new BufferedReader(
                        new InputStreamReader(process.getInputStream()))) {
                    String line;
                    while ((line = input.readLine()) != null) {
                        Log.i(TAG, line);
                    }
                } catch (Exception err) {
                    Log.w(TAG, "server output closed", err);
                }
            }, "booktorr-log");
            reader.setDaemon(true);
            reader.start();
            Log.i(TAG, "server started: " + executable);
        } catch (Exception err) {
            Log.e(TAG, "cannot start server", err);
        }
    }

    private void stopServer() {
        if (process != null) {
            process.destroy();
            process = null;
        }
        releaseLocks();
        Log.i(TAG, "server stopped");
    }

    private void registerNetworkCallback() {
        try {
            connectivityManager = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
            if (connectivityManager == null) return;
            NetworkRequest request = new NetworkRequest.Builder()
                    .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    .build();
            networkCallback = new ConnectivityManager.NetworkCallback() {
                @Override
                public void onAvailable(Network network) {
                    applyNetworkPolicy();
                }

                @Override
                public void onLost(Network network) {
                    applyNetworkPolicy();
                }

                @Override
                public void onCapabilitiesChanged(Network network, NetworkCapabilities caps) {
                    applyNetworkPolicy();
                }
            };
            connectivityManager.registerNetworkCallback(request, networkCallback);
        } catch (Exception err) {
            Log.w(TAG, "cannot register network callback", err);
        }
    }

    private void unregisterNetworkCallback() {
        if (connectivityManager != null && networkCallback != null) {
            try {
                connectivityManager.unregisterNetworkCallback(networkCallback);
            } catch (Exception ignored) {
            }
        }
        networkCallback = null;
    }

    private boolean isWifiConnected() {
        try {
            ConnectivityManager cm = (ConnectivityManager) getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return false;
            Network network = cm.getActiveNetwork();
            NetworkCapabilities caps = cm.getNetworkCapabilities(network);
            return caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        } catch (Exception err) {
            return false;
        }
    }

    private void applyNetworkPolicy() {
        SharedPreferences prefs = getSharedPreferences(PREFS, MODE_PRIVATE);
        boolean wifiOnly = prefs.getBoolean(KEY_WIFI_ONLY, false);
        boolean paused = wifiOnly && !isWifiConnected();
        postNetworkPause(paused);
    }

    // The HTTP server keeps serving the UI and cached pieces; only payload
    // transfer is paused. Loopback callers are allowed through auth for this
    // single control endpoint.
    private void postNetworkPause(boolean paused) {
        new Thread(() -> {
            String body = "{\"paused\":" + paused + "}";
            for (int attempt = 0; attempt < 10; attempt++) {
                HttpURLConnection connection = null;
                try {
                    connection = (HttpURLConnection) new URL(
                            SERVER_URL + "/api/torrents/network-pause").openConnection();
                    connection.setConnectTimeout(1200);
                    connection.setReadTimeout(1800);
                    connection.setRequestMethod("POST");
                    connection.setDoOutput(true);
                    connection.setRequestProperty("Content-Type", "application/json");
                    byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
                    connection.setFixedLengthStreamingMode(bytes.length);
                    try (OutputStream output = connection.getOutputStream()) {
                        output.write(bytes);
                    }
                    int code = connection.getResponseCode();
                    if (code >= 200 && code < 300) {
                        Log.i(TAG, "network pause=" + paused);
                        return;
                    }
                } catch (Exception err) {
                    // The embedded server may still be starting; retry shortly.
                } finally {
                    if (connection != null) connection.disconnect();
                }
                try {
                    Thread.sleep(1000);
                } catch (InterruptedException err) {
                    return;
                }
            }
        }, "booktorr-network").start();
    }

    private void createNotificationChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return;
        NotificationChannel channel = new NotificationChannel(
                CHANNEL_ID, getString(R.string.notification_channel),
                NotificationManager.IMPORTANCE_LOW);
        channel.setDescription(getString(R.string.notification_text));
        NotificationManager manager = getSystemService(NotificationManager.class);
        if (manager != null) manager.createNotificationChannel(channel);
    }

    private Notification buildNotification() {
        Intent intent = new Intent(this, MainActivity.class);
        int flags = PendingIntent.FLAG_UPDATE_CURRENT;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) flags |= PendingIntent.FLAG_IMMUTABLE;
        PendingIntent pending = PendingIntent.getActivity(this, 0, intent, flags);

        Intent stopIntent = new Intent(this, BookTorrService.class);
        stopIntent.setAction(ACTION_STOP);
        PendingIntent stopPending = PendingIntent.getService(this, 1, stopIntent, flags);

        Notification.Builder builder;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            builder = new Notification.Builder(this, CHANNEL_ID);
        } else {
            builder = new Notification.Builder(this);
        }
        return builder
                .setContentTitle(getString(R.string.notification_title))
                .setContentText(getString(R.string.notification_text))
                .setSmallIcon(R.drawable.ic_booktorr)
                .setContentIntent(pending)
                .addAction(0, getString(R.string.notification_stop), stopPending)
                .setOngoing(true)
                .build();
    }

    @Override
    public void onDestroy() {
        unregisterNetworkCallback();
        stopServer();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
