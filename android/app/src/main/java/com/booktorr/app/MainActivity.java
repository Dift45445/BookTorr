package com.booktorr.app;

import android.Manifest;
import android.app.Activity;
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
import java.util.Locale;

public class MainActivity extends Activity {
    private static final String TAG = "BookTorr";
    private static final String SERVER_URL = "http://127.0.0.1:8090";
    private static final int NOTIFICATION_PERMISSION = 41;
    private static final int FILE_CHOOSER_REQUEST = 51;

    // E-Ink readers need the Web UI to switch to its high-contrast layout, so
    // the brand name is appended to the WebView user agent.
    private static final String[] EINK_BRANDS = {
            "ONYX", "BOOX", "POCKETBOOK", "KOBO", "KINDLE", "BOYUE", "MEEBOOK", "EINK"
    };

    private WebView webView;
    private ProgressBar progress;
    private SharedPreferences prefs;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private boolean pageLoaded = false;
    private ValueCallback<Uri[]> filePathCallback;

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
        webView.clearCache(true);
        settings.setUserAgentString(userAgentWithEInk(settings.getUserAgentString()));

        webView.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView view, String url) {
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
            public boolean onShowFileChooser(WebView webView, ValueCallback<Uri[]> filePathCallback,
                                             FileChooserParams fileChooserParams) {
                if (filePathCallback != null) {
                    filePathCallback.onReceiveValue(null);
                }
                Intent intent = new Intent(Intent.ACTION_GET_CONTENT);
                intent.setType("*/*");
                intent.addCategory(Intent.CATEGORY_OPENABLE);
                intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
                try {
                    MainActivity.this.filePathCallback = filePathCallback;
                    startActivityForResult(intent, FILE_CHOOSER_REQUEST);
                } catch (Exception err) {
                    Log.w(TAG, "cannot open file chooser", err);
                    filePathCallback.onReceiveValue(null);
                    return false;
                }
                return true;
            }
        });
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

        boolean remote = prefs.getBoolean(BookTorrService.KEY_REMOTE_MODE, false);
        boolean stopLocal = prefs.getBoolean(BookTorrService.KEY_STOP_LOCAL, false);
        String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
        if (!remote || !stopLocal) {
            ContextCompat.startForegroundService(this, new Intent(this, BookTorrService.class));
        } else {
            Intent stop = new Intent(this, BookTorrService.class);
            stop.setAction(BookTorrService.ACTION_STOP);
            startService(stop);
        }
        if (remote && stopLocal && remoteUrl != null && !remoteUrl.isEmpty()) {
            pageLoaded = true;
            webView.loadUrl(remoteUrl);
        } else {
            waitForServer();
        }

        handleTorrentIntent(getIntent());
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
            if (filePathCallback != null) {
                Uri[] result = null;
                if (resultCode == RESULT_OK && data != null) {
                    Uri uri = data.getData();
                    if (uri != null) result = new Uri[]{uri};
                }
                filePathCallback.onReceiveValue(result);
                filePathCallback = null;
            }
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
                if (webView != null) webView.reload();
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

    private void waitForServer() {
        new Thread(() -> {
            for (int i = 0; i < 120; i++) {
                if (isServerReady()) {
                    handler.post(() -> {
                        if (!pageLoaded) webView.loadUrl(SERVER_URL + "/");
                    });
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
            boolean remote = prefs.getBoolean(BookTorrService.KEY_REMOTE_MODE, false);
            boolean stopLocal = prefs.getBoolean(BookTorrService.KEY_STOP_LOCAL, false);
            String remoteUrl = prefs.getString(BookTorrService.KEY_REMOTE_URL, "");
            if (remote && stopLocal && remoteUrl != null && !remoteUrl.isEmpty()) {
                pageLoaded = true;
                webView.loadUrl(remoteUrl);
                return;
            }
            pageLoaded = false;
            progress.setVisibility(View.VISIBLE);
            waitForServer();
        });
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
        if (webView != null) {
            webView.removeJavascriptInterface("BookTorr");
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }
}