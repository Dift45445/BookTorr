# BookTorr does not use reflection-heavy libraries.

# Keep the Android WebView JS bridge intact if R8 ever runs on release builds.
-keepclassmembers class com.booktorr.app.BookTorrBridge {
    @android.webkit.JavascriptInterface <methods>;
}
-keep class com.booktorr.app.BookTorrBridge { *; }