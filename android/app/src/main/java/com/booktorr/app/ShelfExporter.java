package com.booktorr.app;

import android.Manifest;
import android.annotation.TargetApi;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.util.Log;

import androidx.core.content.ContextCompat;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Locale;

/**
 * Copies downloaded shelf books from the app-private data directory to the
 * public Downloads/BookTorr folder.
 *
 * The database, cache, torrent cache and preferences stay in app-private
 * storage (getFilesDir()/data) and are removed by Android when the app is
 * uninstalled. The exported books in Downloads/BookTorr remain available to
 * the user after uninstall. Temporary extraction/cache files (source_*) are
 * deliberately not exported.
 */
final class ShelfExporter {
    private static final String TAG = "BookTorr";
    static final String EXPORT_PREFS = "booktorr_exports";
    static final String EXPORT_SUBDIR = "BookTorr";
    private static final long SETTLE_MS = 1000L;

    private ShelfExporter() {
    }

    static void sync(Context context) {
        sync(context, false);
    }

    /**
     * Mirrors shelf files to Downloads/BookTorr. When force is true the settle
     * delay is skipped, which is used when the user explicitly asks to open the
     * folder right after downloading a book.
     */
    static synchronized void sync(Context context, boolean force) {
        try {
            File booksDir = new File(new File(context.getFilesDir(), "data"), "my_books");
            if (!booksDir.isDirectory()) return;
            SharedPreferences prefs = context.getSharedPreferences(EXPORT_PREFS, Context.MODE_PRIVATE);
            long now = System.currentTimeMillis();
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q
                    && ContextCompat.checkSelfPermission(context, Manifest.permission.WRITE_EXTERNAL_STORAGE)
                    != PackageManager.PERMISSION_GRANTED) {
                return;
            }
            syncDirectory(context, prefs, booksDir, "", now, force, 0);
        } catch (Exception err) {
            Log.w(TAG, "shelf export failed", err);
        }
    }

    private static void syncDirectory(Context context, SharedPreferences prefs, File dir,
                                      String relativeDir, long now, boolean force, int depth) {
        if (depth > 2) return;
        File[] children = dir.listFiles();
        if (children == null) return;
        for (File child : children) {
            if (child == null) continue;
            String name = child.getName();
            if (name.startsWith(".")) continue;
            if (child.isDirectory()) {
                // audio_<id>.tmp is an in-progress download; the finished folder
                // audio_<id> contains the downloaded audio tracks.
                if (name.endsWith(".tmp")) continue;
                if (!name.startsWith("audio_")) continue;
                syncDirectory(context, prefs, child, relativeDir + name + "/", now, force, depth + 1);
                continue;
            }
            if (!child.isFile()) continue;
            if (name.startsWith("source_")) continue;
            if (name.endsWith(".part") || name.endsWith(".tmp")) continue;
            long size = child.length();
            if (size <= 0) continue;
            long modified = child.lastModified();
            if (!force && now - modified < SETTLE_MS) continue;
            String relativePath = relativeDir + name;
            String stamp = size + ":" + modified;
            if (stamp.equals(prefs.getString(relativePath, ""))) continue;
            boolean copied;
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                copied = copyToDownloads(context, child, relativeDir, name);
            } else {
                copied = copyLegacy(child, relativeDir, name);
            }
            if (copied) {
                prefs.edit().putString(relativePath, stamp).apply();
            }
        }
    }

    @TargetApi(Build.VERSION_CODES.Q)
    private static boolean copyToDownloads(Context context, File source, String relativeDir, String name) {
        Uri uri = null;
        try {
            ContentResolver resolver = context.getContentResolver();
            ContentValues values = new ContentValues();
            values.put(MediaStore.MediaColumns.DISPLAY_NAME, name);
            values.put(MediaStore.MediaColumns.MIME_TYPE, mimeFor(name));
            values.put(MediaStore.MediaColumns.RELATIVE_PATH,
                    Environment.DIRECTORY_DOWNLOADS + "/" + EXPORT_SUBDIR + "/" + relativeDir);
            values.put(MediaStore.MediaColumns.IS_PENDING, 1);
            uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
            if (uri == null) return false;
            try (InputStream in = new FileInputStream(source);
                 OutputStream out = resolver.openOutputStream(uri)) {
                if (out == null) throw new IllegalStateException("downloads stream unavailable");
                byte[] buffer = new byte[64 * 1024];
                int read;
                while ((read = in.read(buffer)) != -1) {
                    out.write(buffer, 0, read);
                }
                out.flush();
            }
            values.clear();
            values.put(MediaStore.MediaColumns.IS_PENDING, 0);
            resolver.update(uri, values, null, null);
            return true;
        } catch (Exception err) {
            Log.w(TAG, "cannot export " + name + " to Downloads", err);
            if (uri != null) {
                try {
                    context.getContentResolver().delete(uri, null, null);
                } catch (Exception ignored) {
                }
            }
            return false;
        }
    }

    private static boolean copyLegacy(File source, String relativeDir, String name) {
        File temp = null;
        try {
            File base = new File(Environment.getExternalStoragePublicDirectory(
                    Environment.DIRECTORY_DOWNLOADS), EXPORT_SUBDIR);
            File dir = relativeDir.isEmpty() ? base : new File(base, relativeDir);
            if (!dir.exists() && !dir.mkdirs()) return false;
            File target = new File(dir, name);
            if (target.exists() && target.length() == source.length()) return true;
            temp = new File(dir, name + ".part");
            try (InputStream in = new FileInputStream(source);
                 OutputStream out = new FileOutputStream(temp)) {
                byte[] buffer = new byte[64 * 1024];
                int read;
                while ((read = in.read(buffer)) != -1) {
                    out.write(buffer, 0, read);
                }
                out.flush();
            }
            if (target.exists() && !target.delete()) {
                temp.delete();
                return false;
            }
            if (!temp.renameTo(target)) {
                temp.delete();
                return false;
            }
            return true;
        } catch (Exception err) {
            Log.w(TAG, "cannot export " + name + " to Downloads", err);
            if (temp != null && temp.exists()) temp.delete();
            return false;
        }
    }

    private static String mimeFor(String name) {
        String lower = name == null ? "" : name.toLowerCase(Locale.ROOT);
        if (lower.endsWith(".fb2")) return "application/fb2+zip";
        if (lower.endsWith(".epub")) return "application/epub+zip";
        if (lower.endsWith(".pdf")) return "application/pdf";
        if (lower.endsWith(".djvu")) return "image/vnd.djvu";
        if (lower.endsWith(".azw3")) return "application/vnd.amazon.ebook";
        if (lower.endsWith(".mobi")) return "application/x-mobipocket-ebook";
        if (lower.endsWith(".txt")) return "text/plain";
        if (lower.endsWith(".mp3")) return "audio/mpeg";
        if (lower.endsWith(".m4b") || lower.endsWith(".m4a")) return "audio/mp4";
        if (lower.endsWith(".ogg") || lower.endsWith(".opus")) return "audio/ogg";
        if (lower.endsWith(".flac")) return "audio/flac";
        return "application/octet-stream";
    }
}
