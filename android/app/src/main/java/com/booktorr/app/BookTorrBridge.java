package com.booktorr.app;

import android.app.Activity;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.Build;
import android.provider.Settings;
import android.util.Log;
import android.webkit.JavascriptInterface;
import android.widget.Toast;

import androidx.core.content.ContextCompat;
import androidx.core.content.FileProvider;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Locale;

/** JavaScript bridge exposed to the BookTorr Web UI inside the Android WebView. */
public class BookTorrBridge {
    private static final String TAG = "BookTorr";
    private final Activity activity;
    private final String serverUrl;

    public BookTorrBridge(Activity activity, String serverUrl) {
        this.activity = activity;
        this.serverUrl = serverUrl;
    }

    private SharedPreferences prefs() {
        return activity.getSharedPreferences(BookTorrService.PREFS, Context.MODE_PRIVATE);
    }

    @JavascriptInterface
    public String getServerUrl() {
        return serverUrl;
    }

    @JavascriptInterface
    public String getPlatform() {
        return "android";
    }

    @JavascriptInterface
    public String getNativePrefs() {
        JSONObject out = new JSONObject();
        try {
            SharedPreferences p = prefs();
            out.put("auto_start", p.getBoolean(BookTorrService.KEY_AUTO_START, false));
            out.put("wifi_only", p.getBoolean(BookTorrService.KEY_WIFI_ONLY, false));
            out.put("stop_local_on_remote", p.getBoolean(BookTorrService.KEY_STOP_LOCAL, false));
            out.put("remote_mode", p.getBoolean(BookTorrService.KEY_REMOTE_MODE, false));
            out.put("remote_url", p.getString(BookTorrService.KEY_REMOTE_URL, ""));
        } catch (Exception err) {
            // Return an empty object; the Web UI falls back to its defaults.
        }
        return out.toString();
    }

    /** Credentials used by XHR requests when the WebView has no Basic cache. */
    @JavascriptInterface
    public String getStoredAuth() {
        JSONObject out = new JSONObject();
        try {
            SharedPreferences p = prefs();
            out.put("local_user", p.getString("local_auth_user", ""));
            out.put("local_pass", p.getString("local_auth_pass", ""));
            out.put("local_enabled", p.getBoolean("local_auth_enabled", false));
            out.put("remote_user", p.getString("remote_user", ""));
            out.put("remote_pass", p.getString("remote_pass", ""));
        } catch (Exception err) {
            // Empty object on failure.
        }
        return out.toString();
    }

    @JavascriptInterface
    public void setAutoStart(boolean enabled) {
        prefs().edit().putBoolean(BookTorrService.KEY_AUTO_START, enabled).apply();
    }

    @JavascriptInterface
    public void setWifiOnly(boolean enabled) {
        prefs().edit().putBoolean(BookTorrService.KEY_WIFI_ONLY, enabled).apply();
        Intent intent = new Intent(activity, BookTorrService.class);
        intent.setAction(BookTorrService.ACTION_REFRESH_NETWORK);
        ContextCompat.startForegroundService(activity, intent);
    }

    @JavascriptInterface
    public void setStopLocalOnRemote(boolean enabled) {
        prefs().edit().putBoolean(BookTorrService.KEY_STOP_LOCAL, enabled).apply();
    }

    @JavascriptInterface
    public void setLocalAuth(String user, String pass, boolean enabled) {
        prefs().edit()
                .putString("local_auth_user", user == null ? "" : user)
                .putString("local_auth_pass", pass == null ? "" : pass)
                .putBoolean("local_auth_enabled", enabled)
                .apply();
    }

    /** Called when the UI switches between the local and a remote server. */
    @JavascriptInterface
    public void setRemoteMode(boolean remote, String url, String user, String pass, String token) {
        prefs().edit()
                .putBoolean(BookTorrService.KEY_REMOTE_MODE, remote)
                .putString(BookTorrService.KEY_REMOTE_URL, url == null ? "" : url)
                .putString("remote_user", user == null ? "" : user)
                .putString("remote_pass", pass == null ? "" : pass)
                .putString("remote_token", token == null ? "" : token)
                .apply();
        boolean stopLocal = prefs().getBoolean(BookTorrService.KEY_STOP_LOCAL, false);
        if (remote && stopLocal) stopLocalServer();
        else startLocalServer();
    }

    @JavascriptInterface
    public void stopLocalServer() {
        Intent intent = new Intent(activity, BookTorrService.class);
        intent.setAction(BookTorrService.ACTION_STOP);
        activity.startService(intent);
    }

    @JavascriptInterface
    public void startLocalServer() {
        ContextCompat.startForegroundService(
                activity, new Intent(activity, BookTorrService.class));
    }

    @JavascriptInterface
    public void reconnect() {
        boolean remote = prefs().getBoolean(BookTorrService.KEY_REMOTE_MODE, false);
        boolean stopLocal = prefs().getBoolean(BookTorrService.KEY_STOP_LOCAL, false);
        if (!remote || !stopLocal) startLocalServer();
        if (activity instanceof MainActivity) {
            ((MainActivity) activity).reloadWebView();
        }
    }

    @JavascriptInterface
    public void openBatterySettings() {
        try {
            Intent intent = new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS);
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            activity.startActivity(intent);
        } catch (Exception err) {
            try {
                Intent fallback = new Intent(Settings.ACTION_SETTINGS);
                fallback.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
                activity.startActivity(fallback);
            } catch (Exception ignored) {
                toast("Не удалось открыть настройки");
            }
        }
    }

    /** Opens an http(s) URL in the external system browser instead of the WebView. */
    @JavascriptInterface
    public void openExternal(String url) {
        if (url == null || url.isEmpty()) return;
        try {
            Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(url));
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            activity.startActivity(intent);
        } catch (Exception err) {
            toast("Не удалось открыть ссылку");
        }
    }

    /** Returns installed audio players as JSON [{packageName, label, recommended}]. VLC first. */
    @JavascriptInterface
    public String getInstalledAudioPlayers() {
        JSONArray result = new JSONArray();
        PackageManager pm = activity.getPackageManager();
        try {
            Intent query = new Intent(Intent.ACTION_VIEW);
            query.setType("audio/*");
            List<ResolveInfo> matches = pm.queryIntentActivities(query, 0);
            List<ResolveInfo> vlc = new ArrayList<>();
            List<ResolveInfo> others = new ArrayList<>();
            for (ResolveInfo info : matches) {
                if (info.activityInfo == null || info.activityInfo.packageName == null) continue;
                if (info.activityInfo.packageName.equals(activity.getPackageName())) continue;
                if ("org.videolan.vlc".equals(info.activityInfo.packageName)) {
                    vlc.add(info);
                } else {
                    others.add(info);
                }
            }
            others.sort(Comparator.comparing(info -> info.loadLabel(pm).toString(), String::compareToIgnoreCase));
            List<String> seen = new ArrayList<>();
            for (ResolveInfo info : vlc) {
                JSONObject entry = playerEntry(pm, info, true);
                if (entry != null && addIfNew(result, entry, seen)) continue;
            }
            for (ResolveInfo info : others) {
                JSONObject entry = playerEntry(pm, info, false);
                if (entry != null && addIfNew(result, entry, seen)) continue;
            }
        } catch (Throwable t) {
            Log.w(TAG, "cannot query audio players", t);
            return "[]";
        }
        return result.toString();
    }

    private JSONObject playerEntry(PackageManager pm, ResolveInfo info, boolean recommended) {
        JSONObject out = new JSONObject();
        try {
            String pkg = info.activityInfo.packageName;
            String label = info.loadLabel(pm).toString();
            if (pkg == null || pkg.isEmpty()) return null;
            out.put("packageName", pkg);
            out.put("label", label == null ? pkg : label);
            out.put("recommended", recommended);
        } catch (Exception ignored) {
            return null;
        }
        return out;
    }

    private boolean addIfNew(JSONArray result, JSONObject entry, List<String> seen) {
        try {
            String pkg = entry.optString("packageName", "");
            if (pkg.isEmpty()) return false;
            if (seen.contains(pkg)) return false;
            seen.add(pkg);
            result.put(entry);
            return true;
        } catch (Exception ignored) {
            return false;
        }
    }

    /** Returns installed book readers as JSON [{packageName, label}]. */
    @JavascriptInterface
    public String getInstalledBookReaders() {
        JSONArray result = new JSONArray();
        PackageManager pm = activity.getPackageManager();
        try {
            List<ResolveInfo> matches = new ArrayList<>();
            addReaderMatches(pm, "application/epub+zip", matches);
            addReaderMatches(pm, "application/x-fictionbook+xml", matches);
            addReaderMatches(pm, "application/fb2+zip", matches);
            addReaderMatches(pm, "application/pdf", matches);
            addReaderMatches(pm, "text/plain", matches);
            List<String> seen = new ArrayList<>();
            for (ResolveInfo info : matches) {
                if (info.activityInfo == null || info.activityInfo.packageName == null) continue;
                if (info.activityInfo.packageName.equals(activity.getPackageName())) continue;
                String pkg = info.activityInfo.packageName;
                if (seen.contains(pkg)) continue;
                seen.add(pkg);
                JSONObject out = new JSONObject();
                String label = info.loadLabel(pm).toString();
                out.put("packageName", pkg);
                out.put("label", label == null ? pkg : label);
                result.put(out);
            }
        } catch (Throwable t) {
            Log.w(TAG, "cannot query book readers", t);
            return "[]";
        }
        return result.toString();
    }

    private void addReaderMatches(PackageManager pm, String mimeType, List<ResolveInfo> out) {
        try {
            Intent query = new Intent(Intent.ACTION_VIEW);
            query.setType(mimeType);
            out.addAll(pm.queryIntentActivities(query, 0));
        } catch (Exception ignored) {
        }
    }

    /** Opens an audiobook stream/file. Uses the chosen player or the system chooser. */
    @JavascriptInterface
    public void openAudio(String url, String packageName) {
        if (url == null || url.isEmpty()) {
            toast("Нет ссылки на аудио");
            return;
        }
        try {
            Uri uri = Uri.parse(url);
            Intent intent = new Intent(Intent.ACTION_VIEW);
            intent.setDataAndType(uri, "audio/*");
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_ACTIVITY_NEW_TASK);
            startTargetActivity(intent, packageName, "Выберите аудиоплеер");
        } catch (Exception err) {
            toast("Не удалось открыть аудиоплеер");
        }
    }

    /** Opens a book in the chosen reader or the system chooser. */
    @JavascriptInterface
    public void openBook(String urlOrPath, String mimeType, String packageName) {
        if (urlOrPath == null || urlOrPath.isEmpty()) {
            toast("Нет файла книги");
            return;
        }
        try {
            Uri uri;
            String resolvedMime = mimeType == null || mimeType.isEmpty() ? mimeFor(urlOrPath) : mimeType;
            if (urlOrPath.startsWith("content://") || urlOrPath.startsWith("file://")
                    || urlOrPath.startsWith("http://") || urlOrPath.startsWith("https://")) {
                uri = Uri.parse(urlOrPath);
            } else {
                File file = new File(urlOrPath);
                if (!file.exists()) {
                    toast("Файл книги не найден");
                    return;
                }
                uri = FileProvider.getUriForFile(activity,
                        activity.getPackageName() + ".files", file);
            }
            Intent intent = new Intent(Intent.ACTION_VIEW);
            intent.setDataAndType(uri, resolvedMime);
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_ACTIVITY_NEW_TASK);
            startTargetActivity(intent, packageName, "Открыть книгу");
        } catch (Exception err) {
            toast("Не удалось открыть книгу в другой программе");
        }
    }

    private void startTargetActivity(Intent intent, String packageName, String chooserTitle) {
        if (packageName != null && !packageName.isEmpty()) {
            intent.setPackage(packageName);
            if (intent.resolveActivity(activity.getPackageManager()) != null) {
                activity.startActivity(intent);
                return;
            }
        }
        activity.startActivity(Intent.createChooser(intent, chooserTitle));
    }

    @JavascriptInterface
    public String saveShelfBackup(String json) {
        try {
            File dir = activity.getExternalFilesDir(null);
            if (dir == null) dir = activity.getFilesDir();
            if (dir == null) return "";
            File file = new File(dir, "booktorr-shelf.json");
            try (FileOutputStream out = new FileOutputStream(file)) {
                out.write((json == null ? "" : json).getBytes(StandardCharsets.UTF_8));
            }
            return file.getAbsolutePath();
        } catch (Exception err) {
            toast("Не удалось сохранить полку");
            return "";
        }
    }

    @JavascriptInterface
    public void toast(String message) {
        activity.runOnUiThread(() ->
                Toast.makeText(activity, message, Toast.LENGTH_SHORT).show());
    }

    private String mimeFor(String name) {
        String lower = name == null ? "" : name.toLowerCase(Locale.ROOT);
        if (lower.endsWith(".fb2")) return "application/fb2+zip";
        if (lower.endsWith(".epub")) return "application/epub+zip";
        if (lower.endsWith(".pdf")) return "application/pdf";
        if (lower.endsWith(".djvu")) return "image/vnd.djvu";
        if (lower.endsWith(".mobi")) return "application/x-mobipocket-ebook";
        if (lower.endsWith(".txt")) return "text/plain";
        if (lower.endsWith(".mp3")) return "audio/mpeg";
        if (lower.endsWith(".m4b") || lower.endsWith(".m4a")) return "audio/mp4";
        if (lower.endsWith(".ogg") || lower.endsWith(".opus")) return "audio/ogg";
        if (lower.endsWith(".flac")) return "audio/flac";
        return "application/octet-stream";
    }
}