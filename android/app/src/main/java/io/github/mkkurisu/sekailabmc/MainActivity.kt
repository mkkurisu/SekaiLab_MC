package io.github.mkkurisu.sekailabmc

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.util.Base64
import android.webkit.JavascriptInterface
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.browser.customtabs.CustomTabColorSchemeParams
import androidx.browser.customtabs.CustomTabsIntent
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URL

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private var fileUploadCallback: ValueCallback<Array<Uri>>? = null
    @Volatile private var pendingSaveContent: String? = null
    @Volatile private var pendingSaveImageBytes: ByteArray? = null
    private var clearedInitialHistory = false
    private var exitDialogShowing = false
    private var isShuttingDown = false

    private val createPngLauncher = registerForActivityResult(
        ActivityResultContracts.CreateDocument("image/png")
    ) { uri ->
        val bytes = pendingSaveImageBytes
        pendingSaveImageBytes = null
        if (uri != null && bytes != null) {
            Thread {
                try {
                    contentResolver.openOutputStream(uri)?.use { out ->
                        out.write(bytes)
                    }
                    runOnUiThread {
                        val okMsg = if (JreManager.isEnglish()) "Image saved" else "Görsel kaydedildi"
                        Toast.makeText(this@MainActivity, okMsg, Toast.LENGTH_SHORT).show()
                    }
                } catch (e: Exception) {
                    runOnUiThread {
                        val errMsg = if (JreManager.isEnglish()) "Failed to save image: ${e.message}" else "Görsel kaydedilemedi: ${e.message}"
                        Toast.makeText(this@MainActivity, errMsg, Toast.LENGTH_LONG).show()
                    }
                }
            }.start()
        }
    }

    private val createDocumentLauncher = registerForActivityResult(
        ActivityResultContracts.CreateDocument("text/plain")
    ) { uri ->
        val content = pendingSaveContent
        pendingSaveContent = null
        if (uri != null && content != null) {
            Thread {
                try {
                    contentResolver.openOutputStream(uri)?.use { out ->
                        out.write(content.toByteArray(Charsets.UTF_8))
                    }
                    runOnUiThread {
                        val okMsg = if (JreManager.isEnglish()) "Log file saved" else "Log dosyası kaydedildi"
                        Toast.makeText(this@MainActivity, okMsg, Toast.LENGTH_SHORT).show()
                    }
                } catch (e: Exception) {
                    runOnUiThread {
                        val errMsg = if (JreManager.isEnglish()) "Failed to save file: ${e.message}" else "Dosya kaydedilemedi: ${e.message}"
                        Toast.makeText(this@MainActivity, errMsg, Toast.LENGTH_LONG).show()
                    }
                }
            }.start()
        }
    }

    private val fileChooserLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val data = result.data
        val uris = WebChromeClient.FileChooserParams.parseResult(result.resultCode, data)
        fileUploadCallback?.onReceiveValue(uris)
        fileUploadCallback = null
    }

    private val notifPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { _ -> }

    private val jrePickerLauncher = registerForActivityResult(
        ActivityResultContracts.OpenDocument()
    ) { uri ->
        if (uri != null) {
            JreManager.importJreFromUri(this, uri) { msg, done, installed, pct ->
                notifyJreStatus(msg, done, installed, pct, false)
            }
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        webView = WebView(this).apply {
            setBackgroundColor(0xFF070B14.toInt())
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.databaseEnabled = true
            settings.allowFileAccess = true
            addJavascriptInterface(AndroidJsBridge(), "SekaiAndroid")
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                    val uri = request?.url ?: return false
                    if (uri.host == "127.0.0.1" || uri.host == "localhost") {
                        return false
                    }
                    openInAppBrowser(uri)
                    return true
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (!clearedInitialHistory && url != null && (url.startsWith("http://127.0.0.1:25580") || url.startsWith("http://localhost:25580"))) {
                        clearedInitialHistory = true
                        view?.clearHistory()
                    }
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onShowFileChooser(
                    webView: WebView?,
                    filePathCallback: ValueCallback<Array<Uri>>?,
                    fileChooserParams: FileChooserParams?
                ): Boolean {
                    fileUploadCallback?.onReceiveValue(null)
                    fileUploadCallback = filePathCallback
                    return try {
                        val intent = fileChooserParams?.createIntent() ?: Intent(Intent.ACTION_GET_CONTENT).apply {
                            type = "*/*"
                            addCategory(Intent.CATEGORY_OPENABLE)
                        }
                        fileChooserLauncher.launch(intent)
                        true
                    } catch (_: Exception) {
                        fileUploadCallback = null
                        false
                    }
                }
            }
        }
        setContentView(webView)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                handleBackPress()
            }
        })

        showLoadingSplash()
        webView.post {
            requestNotificationPermissionIfNeeded()
            startLocalCoreService()
        }
        waitForCoreAndLoad()
    }

    private fun handleBackPress() {
        if (isShuttingDown || exitDialogShowing) {
            return
        }
        webView.evaluateJavascript(
            "(function(){ try { return window.__sekaiHandleBack ? window.__sekaiHandleBack() : 'exit_idle'; } catch(e) { return 'exit_idle'; } })()"
        ) { raw ->
            val action = raw?.trim()?.trim('"') ?: "exit_idle"
            runOnUiThread {
                when (action) {
                    "handled" -> Unit
                    "exit_running" -> showRunningServerExitDialog()
                    else -> showIdleExitDialog()
                }
            }
        }
    }

    private fun showIdleExitDialog() {
        if (exitDialogShowing || isShuttingDown || isFinishing || isDestroyed) {
            return
        }
        exitDialogShowing = true
        val en = JreManager.isEnglish()
        AlertDialog.Builder(this)
            .setTitle(if (en) "Exit SekaiLab MC" else "SekaiLab MC'den Çık")
            .setMessage(if (en) "Are you sure you want to exit?" else "Uygulamadan çıkmak istediğinize emin misiniz?")
            .setNegativeButton(if (en) "Cancel" else "İptal", null)
            .setPositiveButton(if (en) "Exit" else "Çık") { _, _ ->
                performExit(stopRunningServers = false)
            }
            .setOnDismissListener { exitDialogShowing = false }
            .show()
    }

    private fun showRunningServerExitDialog() {
        if (exitDialogShowing || isShuttingDown || isFinishing || isDestroyed) {
            return
        }
        exitDialogShowing = true
        val en = JreManager.isEnglish()
        AlertDialog.Builder(this)
            .setTitle(if (en) "Minecraft Server Running" else "Minecraft Sunucusu Çalışıyor")
            .setMessage(
                if (en) {
                    "A local Minecraft server is currently active. Closing the app will also stop the running server and save worlds. What would you like to do?"
                } else {
                    "Yerel bir Minecraft sunucusu şu anda aktif. Uygulamayı tamamen kapatmak çalışan sunucuyu da durduracaktır. Ne yapmak istersiniz?"
                }
            )
            .setNegativeButton(if (en) "Cancel" else "İptal", null)
            .setNeutralButton(if (en) "Keep in Background" else "Arka Plana Al") { _, _ ->
                moveTaskToBack(true)
            }
            .setPositiveButton(if (en) "Stop Server & Exit" else "Sunucuyu Kapat ve Çık") { _, _ ->
                performExit(stopRunningServers = true)
            }
            .setOnDismissListener { exitDialogShowing = false }
            .show()
    }

    private fun performExit(stopRunningServers: Boolean) {
        if (isShuttingDown) {
            return
        }
        isShuttingDown = true

        val stopServiceAndFinish = {
            val stopIntent = Intent(this@MainActivity, ServerForegroundService::class.java).apply {
                action = ServerForegroundService.ACTION_STOP
            }
            try {
                startService(stopIntent)
            } catch (_: Exception) {
            }
            finish()
        }

        if (!stopRunningServers) {
            stopServiceAndFinish()
            return
        }

        val en = JreManager.isEnglish()
        val progressDialog = AlertDialog.Builder(this)
            .setTitle(if (en) "Stopping Server" else "Sunucu Kapatılıyor")
            .setMessage(
                if (en) {
                    "Saving worlds and stopping the Minecraft server cleanly..."
                } else {
                    "Dünyalar kaydediliyor ve Minecraft sunucusu güvenli şekilde kapatılıyor..."
                }
            )
            .setCancelable(false)
            .create()
        progressDialog.show()

        Thread({
            stopAllLocalServersGracefully()
            runOnUiThread {
                try {
                    if (progressDialog.isShowing) {
                        progressDialog.dismiss()
                    }
                } catch (_: Exception) {
                }
                stopServiceAndFinish()
            }
        }, "SekaiGracefulExit").start()
    }

    private fun stopAllLocalServersGracefully() {
        val overviewRaw = localApiRequest("GET", "/api/overview/live", readTimeoutMs = 3000) ?: return
        try {
            val servers = JSONObject(overviewRaw).optJSONArray("servers") ?: return
            for (i in 0 until servers.length()) {
                val obj = servers.optJSONObject(i) ?: continue
                val st = obj.optString("status")
                if (st == "online" || st == "starting" || st == "sleeping" || st == "stopping") {
                    val id = obj.optString("id").trim()
                    if (id.isNotEmpty()) {
                        localApiRequest("POST", "/api/servers/$id/stop", readTimeoutMs = 22000)
                    }
                }
            }
        } catch (_: Exception) {
        }
    }

    private fun localApiRequest(method: String, path: String, readTimeoutMs: Int): String? {
        var conn: HttpURLConnection? = null
        return try {
            conn = (URL("http://127.0.0.1:25580$path").openConnection() as HttpURLConnection).apply {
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

    private fun notifyJreStatus(msg: String, done: Boolean, installed: Boolean, percent: Int = -1, silent: Boolean = false) {
        runOnUiThread {
            if (done && !silent) {
                Toast.makeText(this@MainActivity, msg, Toast.LENGTH_LONG).show()
            }
            val detail = JSONObject().apply {
                put("message", msg)
                put("done", done)
                put("installed", installed)
                put("installing", !done)
                put("percent", percent)
                put("silent", silent)
            }.toString()
            val js = buildString {
                append("window.dispatchEvent(new CustomEvent('sekai-jre-status', { detail: ")
                append(detail)
                append(" }));")
                if (installed) {
                    append("window.dispatchEvent(new CustomEvent('sekai-jre-updated'));")
                }
            }
            webView.evaluateJavascript(js, null)
        }
    }

    private fun requestNotificationPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            applicationInfo.targetSdkVersion >= Build.VERSION_CODES.TIRAMISU
        ) {
            val granted = ContextCompat.checkSelfPermission(
                this,
                Manifest.permission.POST_NOTIFICATIONS
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) {
                val prefs = getSharedPreferences("sekailab_prefs", Context.MODE_PRIVATE)
                if (!prefs.getBoolean("asked_post_notifications", false)) {
                    prefs.edit().putBoolean("asked_post_notifications", true).apply()
                    notifPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
            }
        }
    }

    private fun startLocalCoreService() {
        val intent = Intent(this, ServerForegroundService::class.java).apply {
            action = ServerForegroundService.ACTION_START
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            startForegroundService(intent)
        } else {
            startService(intent)
        }
    }

    private fun showLoadingSplash() {
        val statusText = if (JreManager.isEnglish()) {
            "Starting local server core..."
        } else {
            "Yerel sunucu çekirdeği başlatılıyor..."
        }
        val html = """
            <html>
              <body style="margin:0;background:#070b14;color:#e2e8f0;font-family:sans-serif;display:flex;flex-direction:column;align-items:center;justify-content:center;height:100vh;text-align:center;padding:24px;">
                <h2 style="color:#34d399;margin-bottom:8px;">SekaiLab MC</h2>
                <p style="font-size:14px;color:#94a3b8;">$statusText</p>
              </body>
            </html>
        """.trimIndent()
        webView.loadDataWithBaseURL(null, html, "text/html", "utf-8", null)
    }

    private fun waitForCoreAndLoad() {
        Thread {
            var ready = false
            for (i in 1..50) {
                var conn: HttpURLConnection? = null
                try {
                    conn = (URL("http://127.0.0.1:25580/api/health").openConnection() as HttpURLConnection).apply {
                        connectTimeout = 500
                        readTimeout = 500
                    }
                    if (conn.responseCode == 200) {
                        ready = true
                        break
                    }
                } catch (_: Exception) {
                } finally {
                    try {
                        conn?.disconnect()
                    } catch (_: Exception) {
                    }
                }
                Thread.sleep(250)
            }
            runOnUiThread {
                if (ready) {
                    webView.loadUrl("http://127.0.0.1:25580")
                } else {
                    val en = JreManager.isEnglish()
                    val title = if (en) "Failed to Start Local Core" else "Yerel Çekirdek Başlatılamadı"
                    val desc = if (en) {
                        "libsekailab_core.so was not found or took too long to respond. You can try again."
                    } else {
                        "libsekailab_core.so bulunamadı veya geç yanıt verdi. Tekrar deneyebilirsiniz."
                    }
                    val retryLabel = if (en) "Retry" else "Tekrar Dene"
                    webView.loadDataWithBaseURL(
                        null,
                        """
                        <html><body style="background:#070b14;color:#f8fafc;font-family:sans-serif;padding:24px;text-align:center;">
                          <h2 style="color:#fb7185;">$title</h2>
                          <p style="color:#94a3b8;font-size:14px;">$desc</p>
                          <button onclick="location.href='http://127.0.0.1:25580'" style="margin-top:16px;padding:10px 20px;border:none;border-radius:12px;background:#10b981;color:#020617;font-weight:bold;font-size:14px;">$retryLabel</button>
                        </body></html>
                        """.trimIndent(),
                        "text/html",
                        "utf-8",
                        null
                    )
                }
            }
        }.start()
    }

    inner class AndroidJsBridge {
        @JavascriptInterface
        fun getPlatform(): String = "android"

        @JavascriptInterface
        fun setAppLanguage(lang: String) {
            JreManager.setLanguage(lang)
        }

        @JavascriptInterface
        fun isJreInstalled(): Boolean = JreManager.isInstalled(this@MainActivity)

        @JavascriptInterface
        fun isJreInstalling(): Boolean = JreManager.isInstalling()

        @JavascriptInterface
        fun getJreStatusJson(): String = JreManager.getStatusJson(this@MainActivity)

        @JavascriptInterface
        fun ensureLatestJre(force: Boolean) {
            JreManager.ensureLatestArm64Jre(this@MainActivity, force = force, silentIfInstalled = !force) { msg, done, installed, pct, silent ->
                notifyJreStatus(msg, done, installed, pct, silent)
            }
        }

        @JavascriptInterface
        fun installArm64Jre() {
            ensureLatestJre(true)
        }

        @JavascriptInterface
        fun importArm64JreFile() {
            runOnUiThread {
                jrePickerLauncher.launch(arrayOf("*/*"))
            }
        }

        @JavascriptInterface
        fun copyToClipboard(text: String): Boolean {
            return try {
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                cm.setPrimaryClip(ClipData.newPlainText("SekaiLab MC", text))
                true
            } catch (_: Exception) {
                false
            }
        }

        @JavascriptInterface
        fun readFromClipboard(): String {
            return try {
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                val clip = cm.primaryClip
                if (clip != null && clip.itemCount > 0) {
                    clip.getItemAt(0).coerceToText(this@MainActivity)?.toString() ?: ""
                } else {
                    ""
                }
            } catch (_: Exception) {
                ""
            }
        }

        @JavascriptInterface
        fun stopLocalService() {
            val stopIntent = Intent(this@MainActivity, ServerForegroundService::class.java).apply {
                action = ServerForegroundService.ACTION_STOP
            }
            startService(stopIntent)
        }

        @JavascriptInterface
        fun requestBatteryUnrestricted() {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                    data = Uri.parse("package:$packageName")
                }
                startActivity(intent)
            }
        }

        @JavascriptInterface
        fun openExternalUrl(url: String): Boolean {
            val trimmed = url.trim()
            if (!trimmed.startsWith("https://") && !trimmed.startsWith("http://")) {
                return false
            }
            runOnUiThread {
                openInAppBrowser(Uri.parse(trimmed))
            }
            return true
        }

        @JavascriptInterface
        fun setMonitorTarget(baseUrl: String, token: String) {
            val intent = Intent(this@MainActivity, ServerForegroundService::class.java).apply {
                action = ServerForegroundService.ACTION_SET_MONITOR_TARGET
                putExtra(ServerForegroundService.EXTRA_BASE_URL, baseUrl)
                putExtra(ServerForegroundService.EXTRA_TOKEN, token)
            }
            try {
                startService(intent)
            } catch (_: Exception) {
            }
        }

        @JavascriptInterface
        fun saveTextFile(filename: String, content: String): Boolean {
            val sanitized = filename
                .replace(Regex("""[\\/:*?"<>|\r\n]+"""), "_")
                .trim()
                .ifEmpty { "console.log" }
            pendingSaveContent = content
            runOnUiThread {
                try {
                    createDocumentLauncher.launch(sanitized)
                } catch (_: Exception) {
                    pendingSaveContent = null
                }
            }
            return true
        }

        @JavascriptInterface
        fun saveImageFile(filename: String, base64Data: String): Boolean {
            return try {
                val bytes = decodeBase64Payload(base64Data)
                if (bytes.isEmpty()) return false
                val sanitized = sanitizePngFilename(filename)
                pendingSaveImageBytes = bytes
                runOnUiThread {
                    try {
                        createPngLauncher.launch(sanitized)
                    } catch (_: Exception) {
                        pendingSaveImageBytes = null
                    }
                }
                true
            } catch (_: Exception) {
                pendingSaveImageBytes = null
                false
            }
        }

        @JavascriptInterface
        fun copyImageToClipboard(filename: String, base64Data: String): Boolean {
            return try {
                val bytes = decodeBase64Payload(base64Data)
                if (bytes.isEmpty()) return false
                val uri = writeTempSharedImage(sanitizePngFilename(filename), bytes)
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                val clip = ClipData.newUri(contentResolver, "SekaiLab MC", uri)
                cm.setPrimaryClip(clip)
                true
            } catch (_: Exception) {
                false
            }
        }

        @JavascriptInterface
        fun shareImageFile(filename: String, base64Data: String): Boolean {
            return try {
                val bytes = decodeBase64Payload(base64Data)
                if (bytes.isEmpty()) return false
                val uri = writeTempSharedImage(sanitizePngFilename(filename), bytes)
                val shareIntent = Intent(Intent.ACTION_SEND).apply {
                    type = "image/png"
                    putExtra(Intent.EXTRA_STREAM, uri)
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                val title = if (JreManager.isEnglish()) "Share Image" else "Görseli Paylaş"
                runOnUiThread {
                    try {
                        startActivity(Intent.createChooser(shareIntent, title))
                    } catch (_: Exception) {
                    }
                }
                true
            } catch (_: Exception) {
                false
            }
        }
    }

    private fun sanitizePngFilename(raw: String): String {
        val clean = raw.replace(Regex("""[\\/:*?"<>|\r\n]+"""), "_").trim()
        val base = clean.ifEmpty { "sekailab-image.png" }
        return if (base.endsWith(".png", ignoreCase = true) ||
            base.endsWith(".jpg", ignoreCase = true) ||
            base.endsWith(".jpeg", ignoreCase = true) ||
            base.endsWith(".webp", ignoreCase = true)
        ) {
            base
        } else {
            "$base.png"
        }
    }

    private fun decodeBase64Payload(raw: String): ByteArray {
        val trimmed = raw.trim()
        val commaIdx = trimmed.indexOf(',')
        val payload = if (commaIdx >= 0 && trimmed.substring(0, commaIdx).startsWith("data:", ignoreCase = true)) {
            trimmed.substring(commaIdx + 1)
        } else {
            trimmed
        }
        return Base64.decode(payload, Base64.DEFAULT)
    }

    private fun writeTempSharedImage(filename: String, bytes: ByteArray): Uri {
        val dir = File(cacheDir, "shared_images").apply { mkdirs() }
        // Keep shared image cache tiny by pruning older temporary images
        dir.listFiles()?.forEach { f ->
            if (System.currentTimeMillis() - f.lastModified() > 30 * 60 * 1000L) {
                f.delete()
            }
        }
        val outFile = File(dir, filename)
        outFile.writeBytes(bytes)
        return FileProvider.getUriForFile(this, "$packageName.fileprovider", outFile)
    }

    private fun openInAppBrowser(uri: Uri) {
        try {
            val colors = CustomTabColorSchemeParams.Builder()
                .setToolbarColor(0xFF080D18.toInt())
                .build()
            val customTabs = CustomTabsIntent.Builder()
                .setDefaultColorSchemeParams(colors)
                .setShowTitle(true)
                .setUrlBarHidingEnabled(true)
                .build()
            customTabs.launchUrl(this, uri)
        } catch (_: Exception) {
            try {
                startActivity(Intent(Intent.ACTION_VIEW, uri))
            } catch (_: Exception) {
            }
        }
    }
}
