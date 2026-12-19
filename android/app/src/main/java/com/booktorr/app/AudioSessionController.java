package com.booktorr.app;

import android.Manifest;
import android.app.Activity;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.PackageManager;
import android.graphics.drawable.Icon;
import android.media.MediaMetadata;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.os.Build;

import androidx.core.content.ContextCompat;

/**
 * Lightweight native MediaSession + notification bridge for the built-in web
 * audio player. Decoding stays in the WebView HTMLAudioElement; this class only
 * exposes metadata/controls to Android (lock screen, headset, notification)
 * and tells MainActivity to keep the WebView/server alive while the player is
 * active. No external media library is required.
 */
public class AudioSessionController {
    public interface CommandSink {
        void onAudioCommand(String command);
    }

    private static final String ACTION_AUDIO_COMMAND = "com.booktorr.app.AUDIO_COMMAND";
    private static final String EXTRA_COMMAND = "command";
    private static final String CHANNEL_ID = "booktorr_audio";
    private static final int NOTIFICATION_ID = 42070;

    private final Activity activity;
    private final CommandSink sink;
    private MediaSession mediaSession;
    private BroadcastReceiver receiver;
    private boolean receiverRegistered = false;
    private boolean active = false;
    private boolean playing = false;
    private boolean hasPrevious = false;
    private boolean hasNext = false;
    private long positionMs = 0;
    private long durationMs = 0;
    private float speed = 1f;
    private String title = "";
    private String artist = "";
    private String chapter = "";
    private String notificationKey = "";

    public AudioSessionController(Activity activity, CommandSink sink) {
        this.activity = activity;
        this.sink = sink;
        registerReceiver();
    }

    private void registerReceiver() {
        if (receiverRegistered) return;
        receiver = new BroadcastReceiver() {
            @Override
            public void onReceive(Context context, Intent intent) {
                if (intent == null) return;
                String command = intent.getStringExtra(EXTRA_COMMAND);
                if (command != null && !command.isEmpty()) emit(command);
            }
        };
        IntentFilter filter = new IntentFilter(ACTION_AUDIO_COMMAND);
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                activity.registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED);
            } else {
                activity.registerReceiver(receiver, filter);
            }
            receiverRegistered = true;
        } catch (Exception err) {
            receiverRegistered = false;
        }
    }

    public boolean isActive() {
        return active;
    }

    private void ensureSession() {
        if (mediaSession != null) return;
        mediaSession = new MediaSession(activity, "BookTorrAudio");
        mediaSession.setFlags(MediaSession.FLAG_HANDLES_MEDIA_BUTTONS | MediaSession.FLAG_HANDLES_TRANSPORT_CONTROLS);
        mediaSession.setCallback(new MediaSession.Callback() {
            @Override
            public void onPlay() {
                emit("play");
            }

            @Override
            public void onPause() {
                emit("pause");
            }

            @Override
            public void onSkipToNext() {
                emit("next");
            }

            @Override
            public void onSkipToPrevious() {
                emit("prev");
            }

            @Override
            public void onSeekTo(long pos) {
                emit("seek:" + Math.max(0, pos));
            }

            @Override
            public void onStop() {
                emit("stop");
            }
        });
    }

    private void emit(String command) {
        try {
            sink.onAudioCommand(command);
        } catch (Exception ignored) {
        }
    }

    private void ensureChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return;
        NotificationManager nm = activity.getSystemService(NotificationManager.class);
        if (nm == null) return;
        NotificationChannel existing = nm.getNotificationChannel(CHANNEL_ID);
        if (existing != null) return;
        NotificationChannel channel = new NotificationChannel(
                CHANNEL_ID, "BookTorr — аудиоплеер", NotificationManager.IMPORTANCE_LOW);
        channel.setDescription("Управление встроенным плеером аудиокниг");
        channel.setShowBadge(false);
        try {
            nm.createNotificationChannel(channel);
        } catch (Exception ignored) {
        }
    }

    /**
     * Called from JS via BookTorrBridge.updateAudioSession. All parameters are
     * primitives/strings because Android WebView JavaScriptInterface calls are
     * marshalled on a binder thread; we repost to the UI thread.
     */
    public void update(final String title, final String artist, final String chapter,
                       final boolean playing, final boolean active,
                       final long positionMs, final long durationMs, final float speed,
                       final boolean hasPrevious, final boolean hasNext) {
        activity.runOnUiThread(() -> applyUpdate(
                safe(title), safe(artist), safe(chapter), playing, active,
                positionMs, durationMs, speed, hasPrevious, hasNext));
    }

    private static String safe(String value) {
        return value == null ? "" : value;
    }

    private void applyUpdate(String nextTitle, String nextArtist, String nextChapter,
                             boolean nextPlaying, boolean nextActive,
                             long nextPositionMs, long nextDurationMs, float nextSpeed,
                             boolean nextHasPrevious, boolean nextHasNext) {
        if (!nextActive) {
            deactivate();
            return;
        }
        ensureSession();
        ensureChannel();
        if (!active) {
            active = true;
            mediaSession.setActive(true);
        }
        this.title = nextTitle;
        this.artist = nextArtist;
        this.chapter = nextChapter;
        this.playing = nextPlaying;
        this.hasPrevious = nextHasPrevious;
        this.hasNext = nextHasNext;
        this.durationMs = Math.max(0, nextDurationMs);
        this.positionMs = Math.max(0, nextDurationMs > 0
                ? Math.min(nextPositionMs, nextDurationMs)
                : nextPositionMs);
        this.speed = nextSpeed > 0f ? nextSpeed : 1f;

        updateSessionState();
        String key = title + "\u0000" + artist + "\u0000" + chapter + "\u0000"
                + playing + "\u0000" + hasPrevious + "\u0000" + hasNext;
        if (!key.equals(notificationKey)) {
            notificationKey = key;
            updateNotification();
        }
    }

    private void updateSessionState() {
        if (mediaSession == null) return;
        try {
            MediaMetadata.Builder metadata = new MediaMetadata.Builder()
                    .putString(MediaMetadata.METADATA_KEY_TITLE, title)
                    .putString(MediaMetadata.METADATA_KEY_ARTIST, artist)
                    .putString(MediaMetadata.METADATA_KEY_ALBUM, title)
                    .putString(MediaMetadata.METADATA_KEY_DISPLAY_TITLE, title)
                    .putString(MediaMetadata.METADATA_KEY_DISPLAY_SUBTITLE, chapter);
            if (durationMs > 0) {
                metadata.putLong(MediaMetadata.METADATA_KEY_DURATION, durationMs);
            }
            mediaSession.setMetadata(metadata.build());

            long actions = PlaybackState.ACTION_PLAY
                    | PlaybackState.ACTION_PAUSE
                    | PlaybackState.ACTION_PLAY_PAUSE
                    | PlaybackState.ACTION_SEEK_TO
                    | PlaybackState.ACTION_STOP;
            if (hasPrevious) actions |= PlaybackState.ACTION_SKIP_TO_PREVIOUS;
            if (hasNext) actions |= PlaybackState.ACTION_SKIP_TO_NEXT;
            PlaybackState.Builder state = new PlaybackState.Builder()
                    .setActions(actions)
                    .setState(playing ? PlaybackState.STATE_PLAYING : PlaybackState.STATE_PAUSED,
                            positionMs, speed);
            if (durationMs > 0) {
                state.setBufferedPosition(durationMs);
            }
            mediaSession.setPlaybackState(state.build());
        } catch (Exception ignored) {
        }
    }

    private PendingIntent commandIntent(String command, int requestCode) {
        Intent intent = new Intent(ACTION_AUDIO_COMMAND);
        intent.setPackage(activity.getPackageName());
        intent.putExtra(EXTRA_COMMAND, command);
        int flags = PendingIntent.FLAG_UPDATE_CURRENT;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            flags |= PendingIntent.FLAG_IMMUTABLE;
        }
        return PendingIntent.getBroadcast(activity, requestCode, intent, flags);
    }

    private Notification.Action action(int iconRes, String label, String command, int requestCode) {
        PendingIntent pending = commandIntent(command, requestCode);
        Icon icon = Icon.createWithResource(activity, iconRes);
        return new Notification.Action.Builder(icon, label, pending).build();
    }

    private void updateNotification() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (ContextCompat.checkSelfPermission(activity, Manifest.permission.POST_NOTIFICATIONS)
                    != PackageManager.PERMISSION_GRANTED) {
                return;
            }
        }
        NotificationManager nm = (NotificationManager) activity.getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm == null) return;
        try {
            Intent open = new Intent(activity, MainActivity.class);
            open.setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP);
            int piFlags = PendingIntent.FLAG_UPDATE_CURRENT;
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                piFlags |= PendingIntent.FLAG_IMMUTABLE;
            }
            PendingIntent contentIntent = PendingIntent.getActivity(activity, 10, open, piFlags);

            Notification.Builder builder;
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                builder = new Notification.Builder(activity, CHANNEL_ID);
            } else {
                builder = new Notification.Builder(activity);
            }
            String text = artist;
            if (!chapter.isEmpty()) {
                text = text.isEmpty() ? chapter : text + " · " + chapter;
            }
            builder.setSmallIcon(R.drawable.ic_booktorr)
                    .setContentTitle(title.isEmpty() ? "BookTorr" : title)
                    .setContentText(text)
                    .setContentIntent(contentIntent)
                    .setOnlyAlertOnce(true)
                    .setShowWhen(false)
                    .setOngoing(playing)
                    .setVisibility(Notification.VISIBILITY_PUBLIC);

            java.util.ArrayList<Notification.Action> actions = new java.util.ArrayList<>();
            java.util.ArrayList<Integer> compact = new java.util.ArrayList<>();
            if (hasPrevious) {
                actions.add(action(android.R.drawable.ic_media_previous, "Предыдущая глава", "prev", 11));
                compact.add(actions.size() - 1);
            }
            actions.add(action(
                    playing ? android.R.drawable.ic_media_pause : android.R.drawable.ic_media_play,
                    playing ? "Пауза" : "Играть",
                    "toggle", 12));
            compact.add(actions.size() - 1);
            if (hasNext) {
                actions.add(action(android.R.drawable.ic_media_next, "Следующая глава", "next", 13));
                compact.add(actions.size() - 1);
            }
            for (Notification.Action item : actions) {
                builder.addAction(item);
            }
            if (mediaSession != null) {
                Notification.MediaStyle style = new Notification.MediaStyle();
                style.setMediaSession(mediaSession.getSessionToken());
                if (!compact.isEmpty()) {
                    int[] indices = new int[compact.size()];
                    for (int i = 0; i < compact.size(); i++) indices[i] = compact.get(i);
                    style.setShowActionsInCompactView(indices);
                }
                builder.setStyle(style);
            }
            nm.notify(NOTIFICATION_ID, builder.build());
        } catch (Exception ignored) {
        }
    }

    public void deactivate() {
        if (!active && mediaSession == null) return;
        active = false;
        playing = false;
        notificationKey = "";
        try {
            NotificationManager nm = (NotificationManager) activity.getSystemService(Context.NOTIFICATION_SERVICE);
            if (nm != null) nm.cancel(NOTIFICATION_ID);
        } catch (Exception ignored) {
        }
        if (mediaSession != null) {
            try {
                mediaSession.setPlaybackState(new PlaybackState.Builder()
                        .setState(PlaybackState.STATE_NONE, 0, 1f)
                        .build());
                mediaSession.setActive(false);
            } catch (Exception ignored) {
            }
        }
    }

    public void release() {
        deactivate();
        if (receiverRegistered && receiver != null) {
            try {
                activity.unregisterReceiver(receiver);
            } catch (Exception ignored) {
            }
            receiverRegistered = false;
        }
        if (mediaSession != null) {
            try {
                mediaSession.release();
            } catch (Exception ignored) {
            }
            mediaSession = null;
        }
    }
}
