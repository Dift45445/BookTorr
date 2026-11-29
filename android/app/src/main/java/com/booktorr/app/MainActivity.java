package com.booktorr.app;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.HttpAuthHandler;
import android.webkit.WebChromeClient;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.ProgressBar;
import android.widget.Toast;

import androidx.core.app.ActivityCompat;
import androidx.core.content.ContextCompat;

import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Locale;

public class MainActivity extends Activity {
    private static final String TAG = "BookTorr";
    private static final String SERVER_URL = "http://127.0.0.1:8090";
    private static final int NOTIFICATION_PERMISSION = 41;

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
        settings.setUserAgentString(userAgentWithEInk(settings.getUserAgentString()));

        webView.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView view, String url) {
                pageLoaded = true;
                progress.setVisibility(View.GONE);
            }

            @Override
            public void onReceivedHttpAuthRequest(WebView view, HttpAuthHandler handler,
                                                  String host, String realm) {
                if (tryStoredCredentials(handler, host)) return;
                super.onReceivedHttpAuthRequest(view, handler, host, realm);
            }
        });
        webView.setWebChromeClient(new WebChromeClient());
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
