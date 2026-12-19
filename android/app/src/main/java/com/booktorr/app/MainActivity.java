package com.booktorr.app;

import android.Manifest;
import android.app.Activity;
import android.content.ClipData;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.util.Log;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.HttpAuthHandler;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.ProgressBar;
import android.widget.Toast;

import androidx.core.app.ActivityCompat;
import androidx.core.content.ContextCompat;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.ArrayList;
import java.util.Locale;

public class MainActivity extends Activity {
    private static final String TAG = "BookTorr";
    private static final String SERVER_URL = "http://127.0.0.1:8090";
    private static final int NOTIFICATION_PERMISSION = 41;
    private static final int LEGACY_STORAGE_PERMISSION = 42;
    private static final int FILE_CHOOSER_REQUEST = 51;

    // E-Ink readers need the Web UI to switch to its high-contrast layout, so
    // the brand name is appended to the WebView user agent.
    private static final String[] EINK_BRANDS = {
            "ONYX", "BOOX", "POCKETBOOK", "KOBO", "KINDLE", "BOYUE", "MEEBOOK", "EINK"
    };

    private WebView webView;
    private ProgressBar progress;
    private SharedPreferences prefs;
    private AudioSessionController audioSessionController;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private boolean pageLoaded = false;
    private ValueCallback<Uri[]> filePathCallback;
    private boolean fileChooserActive = false;
    private boolean localServerRequested = false;
    private boolean localServerStoppedInBackground = false;
    private static final long BACKGROUND_STOP_DELAY_MS = 10_000L;
    private final Runnable backgroundStop = new Runnable() {
        @Override
        public void run() {
            if (BookTorrService.isBackgroundServerEnabled(MainActivity.this)) return;
            if (isFinishing() || isDestroyed()) return;
            stopService(new Intent(MainActivity.this, BookTorrService.class));
            localServerRequested = false;
            localServerStoppedInBackground = true;
        }
    };

    private boolean remoteOnlyMode() {
        return !BookTorrService.shouldUseLocalServer(this);
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        setContentView(R.layout.activity_main);
        prefs = getSharedPreferences(BookTorrService.PREFS, MODE_PRIVATE);

        webView = findViewById(R.id.webview);
        progress = findViewById(R.id.progress);

        WebSettings settings = webView.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setDatabaseEnabled(true);
        settings.setAllowFileAccess(true);
        settings.setLoadWithOverviewMode(true);
        settings.setUseWideViewPort(true);
        settings.setCacheMode(WebSettings.LOAD_NO_CACHE);
        // The built-in audiobook player starts the next chapter automatically
        // (and resumes after async metadata loading), so WebView must not
        // require a fresh user gesture for each play() call.
        settings.setMediaPlaybackRequiresUserGesture(false);
        webView.clearCache(true);
        settings.setUserAgentString(userAgentWithEInk(settings.getUserAgentString()));

        webView.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView view, String url) {
                // about:blank is the WebView's initial page; treating it as a
                // loaded app page leaves a white screen on cold starts.
                if (url == null || !(url.startsWith("http://") || url.startsWith("https://"))) {
                    return;
                }
                pageLoaded = true;
                progress.setVisibility(View.GONE);
            }

            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                final String url = request == null ? null : request.getUrl().toString();
                if (url != null && openExternalLink(url)) {
                    return true;
                }
                return false;
            }

            @Override
            public void onReceivedHttpAuthRequest(WebView view, HttpAuthHandler handler,
                                                  String host, String realm) {
                if (tryStoredCredentials(handler, host)) return;
                super.onReceivedHttpAuthRequest(view, handler, host, realm);
            }
        });

        webView.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onShowFileChooser(WebView webView, ValueCallback<Uri[]> callback,
                                             FileChooserParams fileChooserParams) {
                if (callback == null) return false;
                // A previous chooser callback must be cancelled, never the new one:
                // WebView expects exactly one onReceiveValue call for each chooser.
                if (MainActivity.this.filePathCallback != null) {
                    MainActivity.this.filePathCallback.onReceiveValue(null);
                    MainActivity.this.filePathCallback = null;
                }
                Intent intent = new Intent(Intent.ACTION_GET_CONTENT);
                intent.setType("*/*");
                intent.addCategory(Intent.CATEGORY_OPENABLE);
                boolean multiple = fileChooserParams != null
                        && fileChooserParams.getMode() == FileChooserParams.MODE_OPEN_MULTIPLE;
                intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, multiple);
                try {
                    MainActivity.this.filePathCallback = callback;
                    fileChooserActive = true;
                    startActivityForResult(intent, FILE_CHOOSER_REQUEST);
                } catch (Exception err) {
                    Log.w(TAG, "cannot open file chooser", err);
                    fileChooserActive = false;
                    MainActivity.this.filePathCallback = null;
                    callback.onReceiveValue(null);
                    return false;
                }
                return true;
            }
        });
        audioSessionController = new AudioSessionController(this, this::dispatchAudioCommand);
        webView.addJavascriptInterface(new BookTorrBridge(this, SERVER_URL), "BookTorr");

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            webView.setOnApplyWindowInsetsListener((v, insets) -> {
                v.setPadding(0, insets.getInsets(WindowInsets.Type.statusBars()).top, 0, 0);
                return insets;
            });
        } else {
            webView.setFitsSystemWindows(true);
        }

        requestNotificationPermission();
        requestLegacyStoragePermission();

        if (!remoteOnlyMode()) {
            localServerRequested = true;
            ContextCompat.startForegroundService(this, new Intent(this, BookTorrService.class));
        } else {
            stopService(new Intent(this, BookTorrService.class));
        }
        if (remoteOnlyMode()) {
            String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
            pageLoaded = false;
            progress.setVisibility(View.VISIBLE);
            webView.loadUrl(remoteUrl);
        } else {
            waitForServer();
        }

        handleTorrentIntent(getIntent());
    }

    @Override
    protected void onStart() {
        super.onStart();
        handler.removeCallbacks(backgroundStop);
        if (webView != null) {
            webView.onResume();
            webView.resumeTimers();
        }
        if (localServerStoppedInBackground) {
            localServerStoppedInBackground = false;
            if (!remoteOnlyMode()) {
                localServerRequested = true;
                ContextCompat.startForegroundService(this, new Intent(this, BookTorrService.class));
                waitForServer();
            }
        }
    }

    /** Called by BookTorrBridge.updateAudioSession from the web player. */
    public void updateAudioSession(String title, String artist, String chapter,
                                   boolean playing, boolean active, long positionMs,
                                   long durationMs, float speed, boolean hasPrevious,
                                   boolean hasNext) {
        if (audioSessionController != null) {
            audioSessionController.update(title, artist, chapter, playing, active,
                    positionMs, durationMs, speed, hasPrevious, hasNext);
        }
    }

    private void dispatchAudioCommand(String command) {
        runOnUiThread(() -> {
            if (webView == null) return;
            try {
                String quoted = org.json.JSONObject.quote(command == null ? "" : command);
                webView.evaluateJavascript(
                        "window.__btAudioCommand && window.__btAudioCommand(" + quoted + ")", null);
            } catch (Exception err) {
                Log.w(TAG, "cannot dispatch audio command", err);
            }
        });
    }

    @Override
    protected void onStop() {
        super.onStop();
        if (audioSessionController != null && audioSessionController.isActive()) {
            // Built-in audiobook player is active: keep the WebView timers and
            // local server alive so playback continues in the background.
            return;
        }
        if (webView != null) {
            webView.onPause();
            webView.pauseTimers();
        }
        if (isChangingConfigurations()) return;
        if (BookTorrService.isBackgroundServerEnabled(this)) return;
        if (remoteOnlyMode()) return;
        if (fileChooserActive) return;
        if (!localServerRequested) return;
        handler.removeCallbacks(backgroundStop);
        // Give short trips to the file picker/reader time to return before
        // shutting the local engine down and releasing its wake locks.
        handler.postDelayed(backgroundStop, BACKGROUND_STOP_DELAY_MS);
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        handleTorrentIntent(intent);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        if (requestCode == FILE_CHOOSER_REQUEST) {
            fileChooserActive = false;
            ValueCallback<Uri[]> callback = filePathCallback;
            filePathCallback = null;
            if (callback == null) return;
            Uri[] result = null;
            if (resultCode == RESULT_OK && data != null) {
                ClipData clip = data.getClipData();
                if (clip != null && clip.getItemCount() > 0) {
                    ArrayList<Uri> uris = new ArrayList<>();
                    for (int i = 0; i < clip.getItemCount(); i++) {
                        Uri uri = clip.getItemAt(i).getUri();
                        if (uri != null) uris.add(uri);
                    }
                    if (!uris.isEmpty()) result = uris.toArray(new Uri[0]);
                } else if (data.getData() != null) {
                    result = new Uri[]{data.getData()};
                }
            }
            callback.onReceiveValue(result);
            return;
        }
        super.onActivityResult(requestCode, resultCode, data);
    }

    /** Opens http(s) links to GitHub/Telegram in the system browser instead of the WebView. */
    private boolean openExternalLink(String url) {
        if (url == null) return false;
        String lower = url.toLowerCase(Locale.ROOT);
        if (!lower.startsWith("http://") && !lower.startsWith("https://")) return false;
        try {
            String host = new URL(url).getHost();
            if (host == null) return false;
            String hostLower = host.toLowerCase(Locale.ROOT);
            if (!(hostLower.endsWith("github.com") || hostLower.endsWith("t.me")
                    || hostLower.equals("telegram.org") || hostLower.endsWith("telegram.org"))) {
                return false;
            }
        } catch (Exception err) {
            return false;
        }
        try {
            Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(url));
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            startActivity(intent);
        } catch (Exception err) {
            Log.w(TAG, "cannot open external link: " + url, err);
            return false;
        }
        return true;
    }

    /** Handles a shared/opened .torrent file: read it and POST it to the local server. */
    private void handleTorrentIntent(Intent intent) {
        if (intent == null) return;
        final Uri[] uriHolder = {intent.getData()};
        String action = intent.getAction();
        if (uriHolder[0] == null && Intent.ACTION_SEND.equals(action)) {
            uriHolder[0] = intent.getParcelableExtra(Intent.EXTRA_STREAM);
        }
        if (uriHolder[0] == null) return;

        final String[] nameHolder = {"torrent.torrent"};
        try (Cursor cursor = getContentResolver().query(uriHolder[0],
                new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (cursor != null && cursor.moveToFirst()) {
                String name = cursor.getString(cursor.getColumnIndexOrThrow(OpenableColumns.DISPLAY_NAME));
                if (name != null && !name.isEmpty()) nameHolder[0] = name;
            }
        } catch (Exception ignored) {
        }

        new Thread(() -> {
            for (int i = 0; i < 120; i++) {
                if (isServerReady()) break;
                try {
                    Thread.sleep(500);
                } catch (InterruptedException ignored) {
                    return;
                }
            }
            if (!isServerReady()) {
                handler.post(() ->
                        Toast.makeText(MainActivity.this, R.string.server_failed, Toast.LENGTH_LONG).show());
                return;
            }
            try {
                byte[] data = readStreamBytes(getContentResolver().openInputStream(uriHolder[0]));
                if (data == null || data.length == 0) {
                    handler.post(() ->
                            Toast.makeText(MainActivity.this, "Не удалось прочитать .torrent файл", Toast.LENGTH_SHORT).show());
                    return;
                }
                postTorrentBytes(nameHolder[0], data);
            } catch (Exception err) {
                Log.w(TAG, "cannot read torrent file", err);
                handler.post(() ->
                        Toast.makeText(MainActivity.this, "Не удалось прочитать .torrent файл", Toast.LENGTH_SHORT).show());
            }
        }, "booktorr-torrent").start();
    }

    private byte[] readStreamBytes(InputStream stream) {
        if (stream == null) return null;
        try (ByteArrayOutputStream out = new ByteArrayOutputStream()) {
            byte[] buffer = new byte[64 * 1024];
            int read;
            while ((read = stream.read(buffer)) != -1) {
                out.write(buffer, 0, read);
            }
            return out.toByteArray();
        } catch (Exception err) {
            Log.w(TAG, "cannot read stream", err);
            return null;
        }
    }

    private void postTorrentBytes(String fileName, byte[] data) {
        HttpURLConnection connection = null;
        try {
            String boundary = "----BookTorrBoundary" + System.currentTimeMillis();
            URL url = new URL(SERVER_URL + "/api/torrents");
            connection = (HttpURLConnection) url.openConnection();
            connection.setConnectTimeout(15000);
            connection.setReadTimeout(30000);
            connection.setRequestMethod("POST");
            connection.setDoOutput(true);
            connection.setRequestProperty("Content-Type", "multipart/form-data; boundary=" + boundary);

            OutputStream out = connection.getOutputStream();
            out.write(("--" + boundary + "\r\n").getBytes("UTF-8"));
            out.write(("Content-Disposition: form-data; name=\"file\"; filename=\"" + fileName + "\"\r\n").getBytes("UTF-8"));
            out.write("Content-Type: application/x-bittorrent\r\n\r\n".getBytes("UTF-8"));
            out.write(data);
            out.write("\r\n".getBytes("UTF-8"));
            out.write(("--" + boundary + "--\r\n").getBytes("UTF-8"));
            out.flush();
            out.close();

            int code = connection.getResponseCode();
            final boolean ok = code >= 200 && code < 300;
            final String toastMessage = ok
                    ? "Торрент добавлен: " + fileName
                    : "Не удалось добавить торрент";
            handler.post(() -> {
                showMainPage(true);
                Toast.makeText(MainActivity.this, toastMessage, Toast.LENGTH_SHORT).show();
            });
        } catch (Exception err) {
            Log.w(TAG, "cannot post torrent", err);
            handler.post(() ->
                    Toast.makeText(MainActivity.this, "Не удалось добавить торрент", Toast.LENGTH_SHORT).show());
        } finally {
            if (connection != null) connection.disconnect();
        }
    }

    /** Supplies Basic credentials that the Web UI stored through the bridge. */
    private boolean tryStoredCredentials(HttpAuthHandler handler, String host) {
        String user = prefs.getString("local_auth_user", "");
        String pass = prefs.getString("local_auth_pass", "");
        boolean enabled = prefs.getBoolean("local_auth_enabled", false);
        if (enabled && !user.isEmpty() && isLoopbackHost(host)) {
            handler.proceed(user, pass);
            return true;
        }
        String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
        if (!remoteUrl.isEmpty()) {
            try {
                String remoteHost = new URL(remoteUrl).getHost();
                String remoteUser = prefs.getString("remote_user", "");
                String remotePass = prefs.getString("remote_pass", "");
                if (remoteHost != null && remoteHost.equalsIgnoreCase(host) && !remoteUser.isEmpty()) {
                    handler.proceed(remoteUser, remotePass);
                    return true;
                }
            } catch (Exception err) {
                Log.w(TAG, "cannot parse remote url", err);
            }
        }
        return false;
    }

    private boolean isLoopbackHost(String host) {
        if (host == null) return false;
        String value = host.toLowerCase(Locale.ROOT);
        return value.equals("127.0.0.1") || value.equals("localhost") || value.equals("::1");
    }

    private String userAgentWithEInk(String base) {
        String ua = base == null ? "" : base;
        String lower = ua.toLowerCase(Locale.ROOT);
        for (String brand : EINK_BRANDS) {
            if (lower.contains(brand.toLowerCase(Locale.ROOT))) {
                return ua;
            }
        }
        String model = (Build.MANUFACTURER + " " + Build.MODEL).toLowerCase(Locale.ROOT);
        for (String brand : EINK_BRANDS) {
            if (model.contains(brand.toLowerCase(Locale.ROOT))) {
                return ua + " " + brand;
            }
        }
        return ua;
    }

    private void requestNotificationPermission() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS)
                        != PackageManager.PERMISSION_GRANTED) {
            ActivityCompat.requestPermissions(this,
                    new String[]{Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATION_PERMISSION);
        }
    }

    /** API 24-28 needs legacy storage permission to mirror books into Downloads/BookTorr. */
    private void requestLegacyStoragePermission() {
        if (Build.VERSION.SDK_INT <= Build.VERSION_CODES.P &&
                ContextCompat.checkSelfPermission(this, Manifest.permission.WRITE_EXTERNAL_STORAGE)
                        != PackageManager.PERMISSION_GRANTED) {
            ActivityCompat.requestPermissions(this,
                    new String[]{Manifest.permission.WRITE_EXTERNAL_STORAGE},
                    LEGACY_STORAGE_PERMISSION);
        }
    }

    private void waitForServer() {
        new Thread(() -> {
            for (int i = 0; i < 120; i++) {
                if (isServerReady()) {
                    handler.post(() -> showMainPage(false));
                    return;
                }
                try {
                    Thread.sleep(500);
                } catch (InterruptedException ignored) {
                    return;
                }
            }
            handler.post(() -> {
                progress.setVisibility(View.GONE);
                Toast.makeText(this, R.string.server_failed, Toast.LENGTH_LONG).show();
            });
        }, "booktorr-wait").start();
    }

    private boolean isServerReady() {
        HttpURLConnection connection = null;
        try {
            connection = (HttpURLConnection) new URL(SERVER_URL + "/api/health").openConnection();
            connection.setConnectTimeout(1500);
            connection.setReadTimeout(1500);
            connection.setRequestMethod("GET");
            int code = connection.getResponseCode();
            return code >= 200 && code < 500;
        } catch (Exception err) {
            return false;
        } finally {
            if (connection != null) connection.disconnect();
        }
    }

    /** Reloads the current mode; used by the settings reconnect button. */
    public void reloadWebView() {
        runOnUiThread(() -> {
            if (webView == null) return;
            String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
            if (remoteOnlyMode()) {
                pageLoaded = false;
                progress.setVisibility(View.VISIBLE);
                webView.loadUrl(remoteUrl);
                return;
            }
            pageLoaded = false;
            progress.setVisibility(View.VISIBLE);
            waitForServer();
        });
    }

    /** Returns the URL of the main Web UI for the current local/remote mode. */
    private String homeUrl() {
        String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
        if (remoteOnlyMode()) {
            return remoteUrl;
        }
        return SERVER_URL + "/";
    }

    /**
     * Shows the main UI without relying on reload(): on a cold start opened from
     * a file manager the WebView is still at about:blank, and reload() would
     * keep it blank (white screen).
     */
    private void showMainPage(boolean reloadIfLoaded) {
        if (webView == null) return;
        String target = homeUrl();
        String current = webView.getUrl();
        boolean onTarget = current != null && !current.equals("about:blank")
                && current.startsWith(target);
        if (onTarget) {
            if (pageLoaded && reloadIfLoaded) webView.reload();
            return;
        }
        pageLoaded = false;
        progress.setVisibility(View.VISIBLE);
        webView.loadUrl(target);
    }

    @Override
    public void onBackPressed() {
        if (webView != null && webView.canGoBack()) {
            webView.goBack();
            return;
        }
        super.onBackPressed();
    }

    @Override
    protected void onDestroy() {
        handler.removeCallbacks(backgroundStop);
        if (!isChangingConfigurations()
                && !BookTorrService.isBackgroundServerEnabled(this)
                && localServerRequested) {
            stopService(new Intent(this, BookTorrService.class));
            localServerRequested = false;
        }
        if (filePathCallback != null) {
            filePathCallback.onReceiveValue(null);
            filePathCallback = null;
        }
        if (audioSessionController != null) {
            audioSessionController.release();
            audioSessionController = null;
        }
        if (webView != null) {
            webView.removeJavascriptInterface("BookTorr");
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }
}