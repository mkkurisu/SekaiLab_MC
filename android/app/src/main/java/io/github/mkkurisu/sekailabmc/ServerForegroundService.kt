package io.github.mkkurisu.sekailabmc

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.BitmapFactory
import android.net.ConnectivityManager
import android.net.wifi.WifiManager
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import android.util.Base64
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.Inet4Address
import java.net.URL
import java.security.KeyStore
import java.security.cert.X509Certificate
import java.util.Locale
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

class ServerForegroundService : Service() {

    companion object {
        const val ACTION_START = "io.github.mkkurisu.sekailabmc.START"
        const val ACTION_STOP = "io.github.mkkurisu.sekailabmc.STOP"
        const val ACTION_LIVE_BACKUP = "io.github.mkkurisu.sekailabmc.LIVE_BACKUP"
        const val ACTION_STOP_MC = "io.github.mkkurisu.sekailabmc.STOP_MC"
        const val ACTION_SET_MONITOR_TARGET = "io.github.mkkurisu.sekailabmc.SET_MONITOR_TARGET"
        const val EXTRA_BASE_URL = "base_url"
        const val EXTRA_TOKEN = "token"
        private const val DEFAULT_BASE_URL = "http://127.0.0.1:25580"
        private const val CHANNEL_ID = "sekailab_core_channel"
        private const val NOTIFICATION_ID = 1001
    }

    private var daemonProcess: Process? = null
    private var wakeLock: PowerManager.WakeLock? = null
    private var wifiLock: WifiManager.WifiLock? = null
    private var multicastLock: WifiManager.MulticastLock? = null

    @Volatile private var monitorBaseUrl: String = DEFAULT_BASE_URL
    @Volatile private var monitorToken: String = ""
    @Volatile private var activeServerId: String = ""
    @Volatile private var activeServerOnline: Boolean = false
    @Volatile private var liveTitle: String = ""
    @Volatile private var liveSummary: String = ""
    private val pollerRunning = AtomicBoolean(false)
    private val shuttingDown = AtomicBoolean(false)
    private var pollerThread: Thread? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            if (shuttingDown.compareAndSet(false, true)) {
                stopLiveMonitor()
                Thread({
                    stopLocalServersGracefully()
                    stopDaemon(waitForExit = true)
                    releaseWakeLock()
                    stopForeground(STOP_FOREGROUND_REMOVE)
                    stopSelf()
                }, "SekaiServiceShutdown").start()
            }
            return START_NOT_STICKY
        }
        shuttingDown.set(false)

        ServiceCompat.startForeground(
            this,
            NOTIFICATION_ID,
            buildNotification(),
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC else 0
        )
        acquireWakeLock()
        startDaemonIfNeeded()
        startLiveMonitor()

        when (intent?.action) {
            ACTION_SET_MONITOR_TARGET -> {
                val rawUrl = intent.getStringExtra(EXTRA_BASE_URL)?.trim()?.trimEnd('/') ?: ""
                monitorBaseUrl = if (rawUrl.isNotEmpty()) rawUrl else DEFAULT_BASE_URL
                monitorToken = intent.getStringExtra(EXTRA_TOKEN)?.trim() ?: ""
                Thread { pollOnceAndUpdateNotification() }.start()
            }
            ACTION_LIVE_BACKUP -> {
                Thread {
                    triggerActiveServerAction("backups/live")
                    pollOnceAndUpdateNotification()
                }.start()
            }
            ACTION_STOP_MC -> {
                Thread {
                    triggerActiveServerAction("stop")
                    try {
                        Thread.sleep(500)
                    } catch (_: InterruptedException) {
                    }
                    pollOnceAndUpdateNotification()
                }.start()
            }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        stopLiveMonitor()
        stopDaemon(waitForExit = false)
        releaseWakeLock()
        super.onDestroy()
    }

    private fun startDaemonIfNeeded() {
        if (daemonProcess != null && isAlive(daemonProcess)) {
            return
        }
        val nativeDir = applicationInfo.nativeLibraryDir
        val bin = File(nativeDir, "libsekailab_core.so")
        if (!bin.exists()) {
            return
        }

        val dataDir = File(filesDir, "sekailab").apply { mkdirs() }
        val tmpDir = File(cacheDir, "tmp").apply { mkdirs() }
        val logFile = File(cacheDir, "core.log")
        val jreDir = File(filesDir, "jre")

        val cmd = listOf(
            bin.absolutePath,
            "--port", "25580",
            "--host", "127.0.0.1",
            "--data-dir", dataDir.absolutePath
        )

        val pb = ProcessBuilder(cmd)
        pb.directory(dataDir)
        pb.redirectErrorStream(true)
        pb.redirectOutput(ProcessBuilder.Redirect.to(logFile))
        val env = pb.environment()
        env["SEKAILAB_PLATFORM"] = "android"
        env["SEKAILAB_DATA_DIR"] = dataDir.absolutePath
        env["SEKAILAB_NATIVE_LIB_DIR"] = nativeDir
        env["SEKAILAB_JAVA_HOME"] = jreDir.absolutePath
        env["SEKAILAB_DNS_SERVERS"] = detectDnsServers()
        env["QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING"] = "true"
        env["RUST_BACKTRACE"] = "1"
        env["HOME"] = filesDir.absolutePath
        env["TMPDIR"] = tmpDir.absolutePath
        val archiveRoot = File(obbDir ?: getExternalFilesDir(null) ?: filesDir, "SekaiLab MC").apply { mkdirs() }
        env["SEKAILAB_ARCHIVE_DIR"] = archiveRoot.absolutePath
        env["SEKAILAB_SYSTEM_LANG"] = if (Locale.getDefault().language.lowercase(Locale.ROOT).startsWith("tr")) "tr" else "en"

        val caBundle = exportAndroidCaBundle(File(cacheDir, "cacerts.pem"))
        if (caBundle != null) {
            env["SSL_CERT_FILE"] = caBundle.absolutePath
        }
        val certDirs = detectAndroidCertDirs()
        if (certDirs.isNotEmpty()) {
            env["SSL_CERT_DIR"] = certDirs
        }

        try {
            daemonProcess = pb.start()
        } catch (_: Exception) {
            daemonProcess = null
        }
    }

    private fun stopDaemon(waitForExit: Boolean = false) {
        val p = daemonProcess ?: return
        daemonProcess = null
        try {
            p.destroy()
        } catch (_: Exception) {
        }
        if (waitForExit) {
            try {
                val exited = p.waitFor(10, TimeUnit.SECONDS)
                if (!exited) {
                    p.destroyForcibly()
                }
            } catch (_: Exception) {
                try {
                    p.destroyForcibly()
                } catch (_: Exception) {
                }
            }
        }
    }

    private fun stopLocalServersGracefully() {
        val overviewRaw = httpLocalRequest("GET", "/api/overview/live", readTimeoutMs = 3000) ?: return
        try {
            val servers = JSONObject(overviewRaw).optJSONArray("servers") ?: return
            for (i in 0 until servers.length()) {
                val obj = servers.optJSONObject(i) ?: continue
                val st = obj.optString("status")
                if (st == "online" || st == "starting" || st == "sleeping" || st == "stopping") {
                    val id = obj.optString("id").trim()
                    if (id.isNotEmpty()) {
                        httpLocalRequest("POST", "/api/servers/$id/stop", readTimeoutMs = 22000)
                    }
                }
            }
        } catch (_: Exception) {
        }
    }

    private fun httpLocalRequest(method: String, path: String, readTimeoutMs: Int): String? {
        var conn: HttpURLConnection? = null
        return try {
            conn = (URL("$DEFAULT_BASE_URL$path").openConnection() as HttpURLConnection).apply {
                requestMethod = method
                connectTimeout = 2500
                readTimeout = readTimeoutMs
            }
            if (conn.responseCode in 200..299) {
                conn.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() }
            } else {
                null
            }
        } catch (_: Exception) {
            null
        } finally {
            conn?.disconnect()
        }
    }

    private fun isAlive(p: Process?): Boolean {
        if (p == null) return false
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            p.isAlive
        } else {
            try {
                p.exitValue()
                false
            } catch (_: IllegalThreadStateException) {
                true
            }
        }
    }

    private fun detectDnsServers(): String {
        return try {
            val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
            val network = cm.activeNetwork ?: return "1.1.1.1,8.8.8.8"
            val lp = cm.getLinkProperties(network) ?: return "1.1.1.1,8.8.8.8"
            val ips = lp.dnsServers
                .filterIsInstance<Inet4Address>()
                .mapNotNull { it.hostAddress }
            if (ips.isEmpty()) "1.1.1.1,8.8.8.8" else ips.joinToString(",")
        } catch (_: Exception) {
            "1.1.1.1,8.8.8.8"
        }
    }

    private fun exportAndroidCaBundle(destFile: File): File? {
        return try {
            val certs = linkedSetOf<X509Certificate>()
            val tmf = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply {
                init(null as KeyStore?)
            }
            for (tm in tmf.trustManagers) {
                if (tm is X509TrustManager) {
                    tm.acceptedIssuers?.forEach { certs.add(it) }
                }
            }
            if (certs.isEmpty()) {
                val ks = KeyStore.getInstance("AndroidCAStore").apply { load(null) }
                val aliases = ks.aliases()
                while (aliases.hasMoreElements()) {
                    val cert = ks.getCertificate(aliases.nextElement())
                    if (cert is X509Certificate) {
                        certs.add(cert)
                    }
                }
            }
            if (certs.isEmpty()) {
                return null
            }

            val tmpFile = File(destFile.parentFile, "${destFile.name}.tmp")
            tmpFile.bufferedWriter(Charsets.UTF_8).use { writer ->
                for (cert in certs) {
                    val b64 = Base64.encodeToString(cert.encoded, Base64.DEFAULT).trim()
                    writer.append("-----BEGIN CERTIFICATE-----\n")
                    writer.append(b64)
                    writer.append("\n-----END CERTIFICATE-----\n")
                }
            }
            if (!tmpFile.renameTo(destFile)) {
                tmpFile.copyTo(destFile, overwrite = true)
                tmpFile.delete()
            }
            if (destFile.exists() && destFile.length() > 0L) destFile else null
        } catch (_: Exception) {
            null
        }
    }

    private fun detectAndroidCertDirs(): String {
        val candidates = listOf(
            "/apex/com.android.conscrypt/cacerts",
            "/system/etc/security/cacerts",
            "/data/misc/user/0/cacerts-added",
            "/data/misc/keychain/certs-added"
        )
        return candidates.filter { path ->
            val dir = File(path)
            dir.isDirectory && !dir.list().isNullOrEmpty()
        }.joinToString(":")
    }

    private fun acquireWakeLock() {
        if (wakeLock?.isHeld != true) {
            val pm = getSystemService(Context.POWER_SERVICE) as PowerManager
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "SekaiLabMC::ServerWakeLock").apply {
                acquire()
            }
        }
        if (wifiLock?.isHeld != true) {
            try {
                val wm = applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
                if (wm != null) {
                    val mode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                        WifiManager.WIFI_MODE_FULL_LOW_LATENCY
                    } else {
                        @Suppress("DEPRECATION")
                        WifiManager.WIFI_MODE_FULL_HIGH_PERF
                    }
                    wifiLock = wm.createWifiLock(mode, "SekaiLabMC::ServerWifiLock").apply {
                        setReferenceCounted(false)
                        acquire()
                    }
                    if (multicastLock?.isHeld != true) {
                        multicastLock = wm.createMulticastLock("SekaiLabMC::ServerMulticastLock").apply {
                            setReferenceCounted(false)
                            acquire()
                        }
                    }
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun releaseWakeLock() {
        try {
            if (wakeLock?.isHeld == true) {
                wakeLock?.release()
            }
        } catch (_: Exception) {
        }
        wakeLock = null

        try {
            if (wifiLock?.isHeld == true) {
                wifiLock?.release()
            }
        } catch (_: Exception) {
        }
        wifiLock = null

        try {
            if (multicastLock?.isHeld == true) {
                multicastLock?.release()
            }
        } catch (_: Exception) {
        }
        multicastLock = null
    }

    private fun createNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(NotificationManager::class.java)
            if (nm.getNotificationChannel(CHANNEL_ID) == null) {
                val channel = NotificationChannel(
                    CHANNEL_ID,
                    "SekaiLab MC Sunucu Servisi",
                    NotificationManager.IMPORTANCE_LOW
                )
                nm.createNotificationChannel(channel)
            }
        }
    }

    private fun startLiveMonitor() {
        if (!pollerRunning.compareAndSet(false, true)) {
            return
        }
        val t = Thread {
            while (pollerRunning.get()) {
                try {
                    pollOnceAndUpdateNotification()
                } catch (_: Exception) {
                }
                try {
                    Thread.sleep(5000L)
                } catch (_: InterruptedException) {
                    break
                }
            }
        }.apply {
            isDaemon = true
            name = "SekaiLiveNotifPoller"
        }
        pollerThread = t
        t.start()
    }

    private fun stopLiveMonitor() {
        pollerRunning.set(false)
        pollerThread?.interrupt()
        pollerThread = null
    }

    private fun httpRequest(method: String, path: String, jsonBody: String? = null): String? {
        var conn: HttpURLConnection? = null
        return try {
            val base = monitorBaseUrl.trim().trimEnd('/').ifEmpty { DEFAULT_BASE_URL }
            conn = (URL("$base$path").openConnection() as HttpURLConnection).apply {
                requestMethod = method
                connectTimeout = 2500
                readTimeout = if (method == "POST") 15000 else 3000
                val tok = monitorToken.trim()
                if (tok.isNotEmpty()) {
                    setRequestProperty("X-Sekai-Token", tok)
                }
                if (jsonBody != null) {
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                    outputStream.use { out ->
                        out.write(jsonBody.toByteArray(Charsets.UTF_8))
                    }
                }
            }
            if (conn.responseCode in 200..299) {
                conn.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() }
            } else {
                null
            }
        } catch (_: Exception) {
            null
        } finally {
            conn?.disconnect()
        }
    }

    private fun triggerActiveServerAction(subPath: String) {
        var srvId = activeServerId
        if (srvId.isBlank()) {
            val overviewRaw = httpRequest("GET", "/api/overview/live") ?: return
            try {
                val servers = JSONObject(overviewRaw).optJSONArray("servers") ?: return
                for (i in 0 until servers.length()) {
                    val obj = servers.optJSONObject(i) ?: continue
                    val st = obj.optString("status")
                    if (st == "online" || st == "starting" || st == "sleeping") {
                        srvId = obj.optString("id")
                        break
                    }
                }
            } catch (_: Exception) {
                return
            }
        }
        if (srvId.isNotBlank()) {
            httpRequest("POST", "/api/servers/$srvId/$subPath", if (subPath == "stop") null else "{}")
        }
    }

    private fun pollOnceAndUpdateNotification() {
        val overviewRaw = httpRequest("GET", "/api/overview/live") ?: return
        var nextTitle = ""
        var nextSummary = ""
        var nextSrvId = ""
        var nextOnline = false
        val en = JreManager.isEnglish()

        try {
            val root = JSONObject(overviewRaw)
            val servers = root.optJSONArray("servers")
            if (servers != null && servers.length() > 0) {
                var targetObj: JSONObject? = null
                var fallbackSleeping: JSONObject? = null
                var fallbackStarting: JSONObject? = null
                for (i in 0 until servers.length()) {
                    val obj = servers.optJSONObject(i) ?: continue
                    when (obj.optString("status")) {
                        "online" -> {
                            targetObj = obj
                            break
                        }
                        "starting" -> if (fallbackStarting == null) fallbackStarting = obj
                        "sleeping" -> if (fallbackSleeping == null) fallbackSleeping = obj
                    }
                }
                val chosen = targetObj ?: fallbackStarting ?: fallbackSleeping
                if (chosen != null) {
                    val id = chosen.optString("id")
                    val name = chosen.optString("name", "SekaiLab MC")
                    val st = chosen.optString("status")
                    nextSrvId = id
                    when (st) {
                        "online" -> {
                            nextOnline = true
                            val metricsRaw = httpRequest("GET", "/api/servers/$id/metrics")
                            if (metricsRaw != null) {
                                val m = JSONObject(metricsRaw)
                                val players = m.optInt("playerCount", 0)
                                val maxPlayers = m.optInt("maxPlayers", 20)
                                val tps = m.optDouble("tps", 20.0)
                                val ramUsed = Math.round(m.optDouble("memoryUsedMB", 0.0))
                                val ramMax = m.optInt("memoryMaxMB", chosen.optInt("memoryMB", 2048))
                                val playersText = if (en) "$players/$maxPlayers players" else "$players/$maxPlayers oyuncu"
                                nextTitle = "$name • $playersText"
                                nextSummary = String.format(Locale.US, "TPS %.1f • RAM %d/%d MB", tps, ramUsed, ramMax)
                            } else {
                                nextTitle = name
                                nextSummary = if (en) "Server online" else "Sunucu çevrimiçi"
                            }
                        }
                        "starting" -> {
                            nextTitle = name
                            nextSummary = if (en) "Starting Minecraft server..." else "Minecraft sunucusu başlatılıyor..."
                        }
                        "sleeping" -> {
                            nextTitle = name
                            nextSummary = if (en) "Wake-on-Join Sleep Mode active" else "Wake-on-Join Uyku Modu aktif"
                        }
                    }
                }
            }
        } catch (_: Exception) {
            return
        }

        if (nextTitle == liveTitle && nextSummary == liveSummary && nextSrvId == activeServerId && nextOnline == activeServerOnline) {
            return
        }
        activeServerId = nextSrvId
        activeServerOnline = nextOnline
        liveTitle = nextTitle
        liveSummary = nextSummary

        val nm = getSystemService(NotificationManager::class.java)
        nm?.notify(NOTIFICATION_ID, buildNotification())
    }

    private fun buildNotification(): Notification {
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, ServerForegroundService::class.java).apply { action = ACTION_STOP },
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val largeIcon = try {
            BitmapFactory.decodeResource(resources, R.mipmap.ic_launcher)
        } catch (_: Exception) {
            null
        }

        val title = liveTitle.ifBlank { getString(R.string.service_notification_title) }
        val summary = liveSummary.ifBlank { getString(R.string.service_notification_text) }
        val en = JreManager.isEnglish()

        val builder = NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle(title)
            .setContentText(summary)
            .setSmallIcon(android.R.drawable.ic_media_play)
            .setContentIntent(openIntent)
            .setOnlyAlertOnce(true)
            .setOngoing(true)

        if (activeServerOnline && activeServerId.isNotBlank()) {
            val backupIntent = PendingIntent.getService(
                this,
                2,
                Intent(this, ServerForegroundService::class.java).apply { action = ACTION_LIVE_BACKUP },
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )
            val stopMcIntent = PendingIntent.getService(
                this,
                3,
                Intent(this, ServerForegroundService::class.java).apply { action = ACTION_STOP_MC },
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )
            builder.addAction(
                android.R.drawable.ic_menu_save,
                if (en) "Backup" else getString(R.string.action_backup),
                backupIntent
            )
            builder.addAction(
                android.R.drawable.ic_media_pause,
                if (en) "Stop MC" else getString(R.string.action_stop_mc),
                stopMcIntent
            )
            builder.addAction(
                android.R.drawable.ic_menu_close_clear_cancel,
                if (en) "Stop Service" else getString(R.string.action_stop_service),
                stopIntent
            )
        } else {
            builder.addAction(
                android.R.drawable.ic_menu_close_clear_cancel,
                if (en) "Stop" else getString(R.string.action_stop),
                stopIntent
            )
        }

        if (largeIcon != null) {
            builder.setLargeIcon(largeIcon)
        }
        return builder.build()
    }
}
