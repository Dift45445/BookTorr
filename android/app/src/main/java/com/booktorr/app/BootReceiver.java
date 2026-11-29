package com.booktorr.app;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;

import androidx.core.content.ContextCompat;

/** Starts the embedded server after a reboot when the user enabled it. */
public class BootReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        if (intent == null) return;
        String action = intent.getAction();
        if (!Intent.ACTION_BOOT_COMPLETED.equals(action) &&
                !Intent.ACTION_MY_PACKAGE_REPLACED.equals(action)) {
            return;
        }
        SharedPreferences prefs = context.getSharedPreferences(
                BookTorrService.PREFS, Context.MODE_PRIVATE);
        if (!prefs.getBoolean(BookTorrService.KEY_AUTO_START, false)) return;
        boolean remote = prefs.getBoolean(BookTorrService.KEY_REMOTE_MODE, false);
        boolean stopLocal = prefs.getBoolean(BookTorrService.KEY_STOP_LOCAL, false);
        if (remote && stopLocal) return;
        ContextCompat.startForegroundService(context,
                new Intent(context, BookTorrService.class));
    }
}
