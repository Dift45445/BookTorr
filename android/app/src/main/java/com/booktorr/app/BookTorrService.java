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
    /** Cap upload/seeding bandwidth on Android so seeding never saturates the radio. */
    private static final int UPLOAD_LIMIT_KB = 256;

    public static final String PREFS = "booktorr";
    public static final String KEY_AUTO_START = "auto_start";
    public static final String KEY_WIFI_ONLY = "wifi_only";
    public static final String KEY_STOP_LOCAL = "stop_local_on_remote";
    public static final String KEY_REMOTE_MODE = "remote_mode";
    public static final String KEY_REMOTE_URL = "remote_url";
    /** Keep the embedded server alive when the app is in the background. */
    public static final String KEY_BACKGROUND_SERVER = "background_server";
    /** Expose the embedded server to other devices on the LAN (off by default). */
    public static final String KEY_HOST_MODE = "host_mode";

    private static volatile boolean running = false;

    public static final String ACTION_STOP = "com.booktorr.app.action.STOP";
    public static final String ACTION_START = "com.booktorr.app.action.START";
    public static final String ACTION_REFRESH_NETWORK = "com.booktorr.app.action.REFRESH_NETWORK";

    private Process process;
    private PowerManager.WakeLock wakeLock;
    private WifiManager.WifiLock wifiLock;
    private ConnectivityManager connectivityManager;
    private ConnectivityManager.NetworkCallback networkCallback;
    private volatile HttpURLConnection powerConnection;
    private volatile boolean powerRunning = false;
    private int powerGeneration = 0;
    private Thread powerThread;
    private volatile boolean exportRunning = false;
    private Thread exportThread;

    @Override
    public void onCreate() {
        super.onCreate();
        running = true;
        createNotificationChannel();
        registerNetworkCallback();
        startShelfExportWatcher();
    }

    /** Background local-server mode is opt-in and off by default on Android. */
    public static boolean isBackgroundServerEnabled(Context context) {
        SharedPreferences prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        if (prefs.contains(KEY_BACKGROUND_SERVER)) {
            return prefs.getBoolean(KEY_BACKGROUND_SERVER, false);
        }
        // Existing installs that explicitly enabled boot auto-start keep the
        // old background behaviour after the upgrade; fresh installs stay off.
        return prefs.getBoolean(KEY_AUTO_START, false);
    }

    /**
     * Fresh installs start as LAN hosts so nearby devices discover each other.
     * Existing installs already configured as remote clients stay clients.
     * Connecting to another BookTorr host clears this preference automatically.
     */
    public static boolean isHostModeEnabled(Context context) {
        SharedPreferences prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        if (prefs.contains(KEY_HOST_MODE)) {
            return prefs.getBoolean(KEY_HOST_MODE, false);
        }
        boolean remote = prefs.getBoolean(KEY_REMOTE_MODE, false);
        String remoteUrl = prefs.getString(KEY_REMOTE_URL, "");
        return !(remote && remoteUrl != null && !remoteUrl.isEmpty());
    }

    /** Whether the local server should run at all in the current connection mode. */
    public static boolean shouldUseLocalServer(Context context) {
        SharedPreferences prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        boolean remote = prefs.getBoolean(KEY_REMOTE_MODE, false);
        boolean stopLocal = prefs.getBoolean(KEY_STOP_LOCAL, false);
        String remoteUrl = prefs.getString(KEY_REMOTE_URL, "");
        return !(remote && stopLocal && remoteUrl != null && !remoteUrl.isEmpty());
    }

    public static boolean isRunning() {
        return running;
    }

    /** Mirrors downloaded shelf books to public Downloads/BookTorr so they survive uninstall. */
    private void startShelfExportWatcher() {
        if (exportThread != null && exportThread.isAlive()) return;
        exportRunning = true;
        exportThread = new Thread(() -> {
            while (exportRunning) {
                try {
                    ShelfExporter.sync(getApplicationContext());
                } catch (Exception err) {
                    Log.w(TAG, "shelf export loop", err);
                }
                try {
                    Thread.sleep(2000);
                } catch (InterruptedException err) {
                    return;
                }
            }
        }, "booktorr-export");
        exportThread.setDaemon(true);
        exportThread.start();
    }

    private static void deleteTree(File file) {
        if (file == null || !file.exists()) return;
        if (file.isDirectory()) {
            File[] children = file.listFiles();
            if (children != null) {
                for (File child : children) deleteTree(child);
            }
        }
        if (!file.delete()) Log.w(TAG, "cannot delete " + file.getAbsolutePath());
    }

    private void stopShelfExportWatcher() {
        exportRunning = false;
        Thread thread = exportThread;
        exportThread = null;
        if (thread != null) thread.interrupt();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_STOP.equals(intent.getAction())) {
            stopServer();
            stopSelf();
            return START_NOT_STICKY;
        }
        boolean background = isBackgroundServerEnabled(this);
        startForeground(NOTIFICATION_ID, buildNotification());
        if (process == null || !process.isAlive()) {
            startServer();
        }
        if (background) {
            ensurePowerWatcher();
        } else {
            // Foreground-only mode does not need to keep the CPU/Wi-Fi awake.
            stopPowerWatcher();
        }
        if (intent != null && ACTION_REFRESH_NETWORK.equals(intent.getAction())) {
            applyNetworkPolicy();
        }
        return background ? START_STICKY : START_NOT_STICKY;
    }

    /**
     * Watches the server's loopback activity stream. The stream is silent while
     * idle, so the process can sleep; wake/wifi locks are taken only when the
     * server reports active download, seeding or indexing work.
     */
    private synchronized void ensurePowerWatcher() {
        if (powerThread != null && powerThread.isAlive() && powerRunning) return;
        powerRunning = true;
        final int generation = ++powerGeneration;
        closePowerConnection();
        Thread previous = powerThread;
        if (previous != null) previous.interrupt();
        powerThread = new Thread(() -> {
            while (powerRunning && generation == powerGeneration) {
                HttpURLConnection conn = null;
                try {
                    conn = (HttpURLConnection) new URL(SERVER_URL + "/api/power/watch").openConnection();
                    conn.setConnectTimeout(1500);
                    conn.setReadTimeout(0);
                    conn.setUseCaches(false);
                    conn.setRequestMethod("GET");
                    powerConnection = conn;
                    int code = conn.getResponseCode();
                    if (code != 200) {
                        throw new IllegalStateException("power watch HTTP " + code);
                    }
                    try (BufferedReader input = new BufferedReader(
                            new InputStreamReader(conn.getInputStream(), StandardCharsets.UTF_8))) {
                        String line;
                        while (powerRunning && generation == powerGeneration
                                && (line = input.readLine()) != null) {
                            if ("active".equals(line)) {
                                updatePowerLocks(true);
                            } else if ("idle".equals(line)) {
                                updatePowerLocks(false);
                            }
                        }
                    }
                } catch (Exception err) {
                    if (powerRunning && generation == powerGeneration) {
                        Log.d(TAG, "power watch reconnecting: " + err);
                    }
                } finally {
                    if (powerConnection == conn) powerConnection = null;
                    if (conn != null) {
                        try {
                            conn.disconnect();
                        } catch (Exception ignored) {
                        }
                    }
                }
                if (generation == powerGeneration) {
                    updatePowerLocks(false);
                }
                if (!powerRunning || generation != powerGeneration) break;
                try {
                    Thread.sleep(2000);
                } catch (InterruptedException err) {
                    return;
                }
            }
        }, "booktorr-power");
        powerThread.setDaemon(true);
        powerThread.start();
    }

    private void closePowerConnection() {
        HttpURLConnection conn = powerConnection;
        powerConnection = null;
        if (conn != null) {
            try {
                conn.disconnect();
            } catch (Exception ignored) {
            }
        }
    }

    private synchronized void stopPowerWatcher() {
        powerRunning = false;
        powerGeneration++;
        closePowerConnection();
        Thread thread = powerThread;
        powerThread = null;
        if (thread != null) thread.interrupt();
        releaseLocks();
    }

    private void updatePowerLocks(boolean active) {
        if (active && isBackgroundServerEnabled(this)) {
            acquireLocks();
        } else {
            releaseLocks();
        }
    }

    @Override
    public void onTaskRemoved(Intent rootIntent) {
        if (!isBackgroundServerEnabled(this)) {
            stopServer();
            stopSelf();
        }
        super.onTaskRemoved(rootIntent);
    }

    private synchronized void acquireLocks() {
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

    private synchronized void releaseLocks() {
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
        // Keep the disposable torrent cache in getCacheDir() so Android's
        // system storage screen reports it as Cache and "Clear cache" works.
        // The database and shelf books stay in app-private files/data and are
        // removed on uninstall; downloaded books are also mirrored to public
        // Downloads/BookTorr by ShelfExporter.
        // Drop the legacy torrent cache from files/data so it neither inflates
        // app data nor gets hidden from Android's cache accounting.
        deleteTree(new File(dataDir, "torrent_cache"));
        File cacheDir = new File(getCacheDir(), "torrent_cache");
        if (!cacheDir.exists() && !cacheDir.mkdirs()) {
            Log.w(TAG, "cannot create cache directory");
        }
        File executable = new File(getApplicationInfo().nativeLibraryDir, "libbooktorr.so");
        String listenAddr = isHostModeEnabled(this) ? "0.0.0.0:8090" : "127.0.0.1:8090";
        try {
            ProcessBuilder builder = new ProcessBuilder(
                    executable.getAbsolutePath(),
                    "-addr", listenAddr,
                    "-open-browser=false",
                    "-upload-limit", String.valueOf(UPLOAD_LIMIT_KB),
                    "-dir", dataDir.getAbsolutePath(),
                    "-cache-dir", cacheDir.getAbsolutePath());
            builder.directory(dataDir);
            builder.redirectErrorStream(true);
            // Skip the classic-storage re-exec on Android: the process is
            // already started with the environment the torrent library needs.
            builder.environment().put("TORRENT_STORAGE_DEFAULT_FILE_IO", "classic");
            // Android hostname is usually "localhost"; advertise the device model
            // in LAN discovery instead.
            String deviceName = deviceDisplayName();
            if (!deviceName.isEmpty()) {
                builder.environment().put("BOOKTORR_DEVICE_NAME", deviceName);
            }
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

    private static String deviceDisplayName() {
        String model = Build.MODEL == null ? "" : Build.MODEL.trim();
        String manufacturer = Build.MANUFACTURER == null ? "" : Build.MANUFACTURER.trim();
        if (model.isEmpty()) return manufacturer;
        if (manufacturer.isEmpty() || model.toLowerCase(java.util.Locale.ROOT)
                .startsWith(manufacturer.toLowerCase(java.util.Locale.ROOT))) {
            return model;
        }
        return manufacturer + " " + model;
    }

    private void stopServer() {
        stopPowerWatcher();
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
        running = false;
        stopShelfExportWatcher();
        unregisterNetworkCallback();
        stopServer();
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
