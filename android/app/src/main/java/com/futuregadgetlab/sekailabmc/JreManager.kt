package com.futuregadgetlab.sekailabmc

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import android.system.Os
import org.apache.commons.compress.archivers.tar.TarArchiveEntry
import org.apache.commons.compress.archivers.tar.TarArchiveInputStream
import org.apache.commons.compress.compressors.gzip.GzipCompressorInputStream
import org.apache.commons.compress.compressors.xz.XZCompressorInputStream
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.ZipInputStream

object JreManager {

    private const val META_FILENAME = ".sekailab-jre-meta.json"
    private const val UPDATE_CHECK_INTERVAL_MS = 24L * 60L * 60L * 1000L
    private val JRE_MAJOR_REGEX = Regex("""(?:jre|jdk)[-_]?(\d+)""")

    private val installing = AtomicBoolean(false)
    @Volatile private var appLanguage: String = if (java.util.Locale.getDefault().language.equals("tr", ignoreCase = true)) "tr" else "en"
    @Volatile private var lastStatusMessage = ""
    @Volatile private var lastPercent = -1
    @Volatile private var lastDone = true
    @Volatile private var lastInstalled = false

    fun setLanguage(lang: String) {
        appLanguage = if (lang.trim().equals("en", ignoreCase = true)) "en" else "tr"
    }

    fun isEnglish(): Boolean = appLanguage == "en"

    private fun msg(tr: String, en: String): String = if (isEnglish()) en else tr

    private data class JreCandidate(
        val assetName: String,
        val downloadUrl: String,
        val majorVersion: Int = 0,
        val tagName: String = "",
        val assetId: Long = 0L,
        val updatedAt: String = "",
        val isExplicitAndroid: Boolean = false
    )

    private data class JreMeta(
        val assetName: String,
        val tagName: String,
        val assetId: Long,
        val updatedAt: String,
        val majorVersion: Int,
        val version: String,
        val checkedAtMs: Long
    )

    private val DIRECT_ANDROID_ARM64_CANDIDATES = listOf(
        JreCandidate(
            assetName = "jre25-android-arm64.tar.xz",
            downloadUrl = "https://github.com/AngelAuraMC/angelauramc-openjdk-build/releases/download/download_jre25/jre25-android-arm64.tar.xz",
            majorVersion = 25,
            tagName = "download_jre25",
            isExplicitAndroid = true
        ),
        JreCandidate(
            assetName = "jre21-android-arm64.tar.xz",
            downloadUrl = "https://github.com/AngelAuraMC/angelauramc-openjdk-build/releases/download/download_jre21/jre21-android-arm64.tar.xz",
            majorVersion = 21,
            tagName = "download_jre21",
            isExplicitAndroid = true
        )
    )

    fun jreDir(context: Context): File = File(context.filesDir, "jre")

    fun javaBin(context: Context): File = File(jreDir(context), "bin/java")

    fun isInstalled(context: Context): Boolean {
        val bin = javaBin(context)
        return bin.exists() && bin.canExecute() && isAndroidArm64Elf(bin)
    }

    fun isInstalling(): Boolean = installing.get()

    fun getStatusJson(context: Context): String {
        val installedNow = isInstalled(context)
        return JSONObject().apply {
            put("installing", installing.get())
            put("done", if (installing.get()) false else lastDone)
            put("installed", installedNow)
            put("message", lastStatusMessage)
            put("percent", if (installedNow && !installing.get() && lastPercent < 0) 100 else lastPercent)
        }.toString()
    }

    private fun recordStatus(msg: String, done: Boolean, installed: Boolean, percent: Int) {
        lastStatusMessage = msg
        lastDone = done
        lastInstalled = installed
        if (percent >= 0) {
            lastPercent = percent
        }
    }

    /**
     * Checks GitHub for the newest Android ARM64 OpenJDK release first (25+ / future releases),
     * falling back to direct candidate URLs if GitHub API is unreachable or rate-limited.
     */
    fun ensureLatestArm64Jre(
        context: Context,
        force: Boolean = false,
        silentIfInstalled: Boolean = false,
        onStatus: (message: String, done: Boolean, installed: Boolean, percent: Int, silent: Boolean) -> Unit
    ) {
        if (!installing.compareAndSet(false, true)) {
            val replayMsg = lastStatusMessage.ifBlank { msg("Android ARM64 Java kurulumu devam ediyor...", "Android ARM64 Java setup is in progress...") }
            onStatus(replayMsg, false, isInstalled(context), lastPercent.coerceAtLeast(10), false)
            return
        }

        Thread {
            val currentlyInstalled = isInstalled(context)
            val silent = silentIfInstalled && currentlyInstalled && !force
            fun emit(msgText: String, done: Boolean, installed: Boolean, pct: Int, isSilent: Boolean = silent) {
                recordStatus(msgText, done, installed, pct)
                onStatus(msgText, done, installed, pct, isSilent)
            }

            try {
                emit(msg("En güncel Android ARM64 Java sürümü denetleniyor...", "Checking latest Android ARM64 Java release..."), false, currentlyInstalled, 5, silent)
                val existingMeta = readJreMeta(context)

                val apiCandidates = resolveAndroidJreCandidates()
                if (currentlyInstalled && !force) {
                    val now = System.currentTimeMillis()
                    if (existingMeta != null && now - existingMeta.checkedAtMs < UPDATE_CHECK_INTERVAL_MS) {
                        val verLabel = existingMeta.version.ifBlank { "Java ${existingMeta.majorVersion}" }
                        emit(msg("Android ARM64 Java güncel ($verLabel)", "Android ARM64 Java is up to date ($verLabel)"), true, true, 100, silent)
                        return@Thread
                    }

                    val top = apiCandidates.firstOrNull()
                    if (top == null) {
                        emit(msg("Android ARM64 Java hazır", "Android ARM64 Java is ready"), true, true, 100, silent)
                        return@Thread
                    }

                    val currentMajor = if (existingMeta != null && existingMeta.majorVersion > 0) {
                        existingMeta.majorVersion
                    } else {
                        parseMajorFromVersion(probeJavaVersion(context).getOrNull().orEmpty())
                    }

                    val upToDate = if (existingMeta != null && existingMeta.assetId > 0L) {
                        top.assetId > 0L && top.assetId == existingMeta.assetId && top.updatedAt == existingMeta.updatedAt
                    } else {
                        top.majorVersion in 1..currentMajor
                    }

                    if (upToDate) {
                        val curVer = existingMeta?.version?.ifBlank { null }
                            ?: probeJavaVersion(context).getOrNull().orEmpty()
                        writeJreMeta(
                            context,
                            JreMeta(
                                assetName = existingMeta?.assetName ?: top.assetName,
                                tagName = existingMeta?.tagName ?: top.tagName,
                                assetId = existingMeta?.assetId ?: top.assetId,
                                updatedAt = existingMeta?.updatedAt ?: top.updatedAt,
                                majorVersion = currentMajor.coerceAtLeast(top.majorVersion),
                                version = curVer,
                                checkedAtMs = now
                            )
                        )
                        emit(msg("Android ARM64 Java güncel ($curVer)", "Android ARM64 Java is up to date ($curVer)"), true, true, 100, silent)
                        return@Thread
                    }
                }

                val candidates = LinkedHashMap<String, JreCandidate>()
                for (c in apiCandidates) {
                    candidates.putIfAbsent(c.downloadUrl, c)
                }
                for (fallback in DIRECT_ANDROID_ARM64_CANDIDATES) {
                    candidates.putIfAbsent(fallback.downloadUrl, fallback)
                }

                var lastErr: Exception? = null
                var succeeded = false
                for ((_, candidate) in candidates) {
                    val tmpFile = File(context.cacheDir, candidate.assetName)
                    try {
                        emit(msg("${candidate.assetName} indiriliyor...", "Downloading ${candidate.assetName}..."), false, currentlyInstalled, 10, silent)
                        downloadFile(candidate.downloadUrl, tmpFile) { dlPct ->
                            val scaled = 10 + ((dlPct * 68) / 100)
                            emit(msg("${candidate.assetName} indiriliyor (%$dlPct)...", "Downloading ${candidate.assetName} ($dlPct%)..."), false, currentlyInstalled, scaled.coerceIn(10, 78), silent)
                        }
                        installFromArchiveFile(context, tmpFile, candidate.assetName, candidate) { m, done, inst, pct ->
                            emit(m, done, inst, pct, silent && !done)
                        }
                        succeeded = true
                        break
                    } catch (e: Exception) {
                        lastErr = e
                    } finally {
                        tmpFile.delete()
                    }
                }

                if (!succeeded) {
                    throw (lastErr ?: IllegalStateException(msg("Android ARM64 OpenJDK paketi indirilemedi", "Failed to download Android ARM64 OpenJDK package")))
                }
            } catch (e: Exception) {
                emit(msg("Java kurulum hatası: ${e.message ?: "Bilinmeyen hata"}", "Java installation error: ${e.message ?: "Unknown error"}"), true, currentlyInstalled, -1, false)
            } finally {
                installing.set(false)
            }
        }.start()
    }

    fun installArm64Jre(context: Context, onStatus: (message: String, done: Boolean, installed: Boolean) -> Unit) {
        ensureLatestArm64Jre(context, force = true, silentIfInstalled = false) { msg, done, installed, _, _ ->
            onStatus(msg, done, installed)
        }
    }

    /**
     * Installs an ARM64 OpenJDK runtime from a user-selected .tar.xz, .tar.gz, or .zip document URI.
     */
    fun importJreFromUri(context: Context, uri: Uri, onStatus: (message: String, done: Boolean, installed: Boolean, percent: Int) -> Unit) {
        if (!installing.compareAndSet(false, true)) {
            onStatus(msg("Başka bir Java kurulumu zaten sürüyor...", "Another Java installation is already running..."), false, isInstalled(context), lastPercent.coerceAtLeast(10))
            return
        }
        Thread {
            var tmpFile: File? = null
            val installedBefore = isInstalled(context)
            try {
                val displayName = resolveDisplayName(context, uri) ?: "custom-jre.tar.xz"
                val copyMsg = msg("$displayName kopyalanıyor...", "Copying $displayName...")
                recordStatus(copyMsg, false, installedBefore, 20)
                onStatus(copyMsg, false, installedBefore, 20)
                tmpFile = File(context.cacheDir, "import_${System.currentTimeMillis()}_$displayName")
                context.contentResolver.openInputStream(uri)?.use { input ->
                    FileOutputStream(tmpFile).use { output ->
                        input.copyTo(output)
                    }
                } ?: throw IllegalStateException(msg("Seçilen dosya okunamadı", "Could not read selected file"))

                installFromArchiveFile(context, tmpFile, displayName, null) { msgText, done, inst, pct ->
                    recordStatus(msgText, done, inst, pct)
                    onStatus(msgText, done, inst, pct)
                }
            } catch (e: Exception) {
                val errMsg = msg("JRE içe aktarma hatası: ${e.message ?: "Bilinmeyen hata"}", "JRE import error: ${e.message ?: "Unknown error"}")
                recordStatus(errMsg, true, isInstalled(context), -1)
                onStatus(errMsg, true, isInstalled(context), -1)
            } finally {
                tmpFile?.delete()
                installing.set(false)
            }
        }.start()
    }

    private fun installFromArchiveFile(
        context: Context,
        archiveFile: File,
        nameHint: String,
        candidate: JreCandidate?,
        onStatus: (message: String, done: Boolean, installed: Boolean, percent: Int) -> Unit
    ) {
        onStatus(msg("Java çalışma ortamı çıkartılıyor...", "Extracting Java runtime..."), false, isInstalled(context), 82)
        val staging = File(context.filesDir, "jre_staging")
        staging.deleteRecursively()
        staging.mkdirs()

        try {
            extractArchiveSafe(archiveFile, nameHint, staging)

            // Normalize nested top-level folder if archive extracted into a single subdirectory
            if (!File(staging, "bin/java").exists()) {
                val sub = staging.listFiles()?.firstOrNull { it.isDirectory && File(it, "bin/java").exists() }
                if (sub != null) {
                    sub.listFiles()?.forEach { child ->
                        child.renameTo(File(staging, child.name))
                    }
                    sub.deleteRecursively()
                }
            }

            val stagingBin = File(staging, "bin/java")
            if (!stagingBin.exists()) {
                throw IllegalStateException(msg("Arşiv çıkartıldı ancak bin/java bulunamadı.", "Archive extracted but bin/java was not found."))
            }

            markExecutablesRecursive(File(staging, "bin"))
            markSharedLibsRecursive(File(staging, "lib"))
            val jspawnHelper = File(staging, "lib/jspawnhelper")
            if (jspawnHelper.exists()) {
                makeFileExecutable(jspawnHelper)
            }

            if (!isAndroidArm64Elf(stagingBin)) {
                throw IllegalStateException(msg("Seçilen arşiv Android ARM64 ELF Java dosyası içermiyor (iOS/x86 uyumsuz arşiv).", "Selected archive does not contain an Android ARM64 ELF Java binary."))
            }

            onStatus(msg("Java çalışma testi yapılıyor...", "Testing Java runtime..."), false, isInstalled(context), 92)
            val probe = probeJavaVersionInDir(staging)
            val version = probe.getOrElse { err ->
                throw IllegalStateException(msg("Java çalıştırma testi başarısız: ${err.message}", "Java runtime test failed: ${err.message}"))
            }

            val dest = jreDir(context)
            val backup = File(context.filesDir, "jre_old")
            backup.deleteRecursively()
            val hadOld = dest.exists()
            if (hadOld && !dest.renameTo(backup)) {
                dest.deleteRecursively()
            }
            if (!staging.renameTo(dest)) {
                if (hadOld && backup.exists()) {
                    backup.renameTo(dest)
                }
                throw IllegalStateException(msg("Java çalışma ortamı dizini taşınamadı.", "Failed to move Java runtime directory."))
            }
            backup.deleteRecursively()

            val major = candidate?.majorVersion?.takeIf { it > 0 } ?: parseMajorFromVersion(version)
            writeJreMeta(
                context,
                JreMeta(
                    assetName = candidate?.assetName ?: nameHint,
                    tagName = candidate?.tagName.orEmpty(),
                    assetId = candidate?.assetId ?: 0L,
                    updatedAt = candidate?.updatedAt.orEmpty(),
                    majorVersion = major,
                    version = version,
                    checkedAtMs = System.currentTimeMillis()
                )
            )
            onStatus(msg("Android ARM64 Java hazır! ($version)", "Android ARM64 Java ready! ($version)"), true, true, 100)
        } finally {
            staging.deleteRecursively()
        }
    }

    private fun isAndroidArm64Elf(bin: File): Boolean {
        if (!bin.exists() || bin.length() < 20) return false
        return try {
            val header = ByteArray(20)
            bin.inputStream().use { input ->
                val read = input.read(header)
                if (read < 20) return false
            }
            // ELF magic: 0x7F 'E' 'L' 'F', EI_CLASS = 2 (ELF64), e_machine = 0x00B7 (EM_AARCH64 LE)
            header[0] == 0x7F.toByte() &&
                header[1] == 'E'.code.toByte() &&
                header[2] == 'L'.code.toByte() &&
                header[3] == 'F'.code.toByte() &&
                header[4] == 2.toByte() &&
                header[18] == 0xB7.toByte() &&
                header[19] == 0x00.toByte()
        } catch (_: Exception) {
            false
        }
    }

    private fun probeJavaVersion(context: Context): Result<String> {
        return probeJavaVersionInDir(jreDir(context))
    }

    private fun probeJavaVersionInDir(jre: File): Result<String> {
        val bin = File(jre, "bin/java")
        if (!bin.exists()) {
            return Result.failure(IllegalStateException(msg("bin/java bulunamadı", "bin/java not found")))
        }
        return try {
            val pb = ProcessBuilder(bin.absolutePath, "-version").apply {
                directory(jre)
                redirectErrorStream(true)
            }
            val env = pb.environment()
            val libPaths = listOf(
                File(jre, "lib").absolutePath,
                File(jre, "lib/jli").absolutePath,
                File(jre, "lib/server").absolutePath
            ).joinToString(":")
            val existingLd = env["LD_LIBRARY_PATH"].orEmpty()
            env["JAVA_HOME"] = jre.absolutePath
            env["LD_LIBRARY_PATH"] = if (existingLd.isNotEmpty()) "$libPaths:$existingLd" else libPaths

            val proc = pb.start()
            val output = proc.inputStream.bufferedReader().readText().trim()
            val code = proc.waitFor()
            if (code == 0) {
                val ver = Regex("""version "([^"]+)"""").find(output)?.groupValues?.getOrNull(1)
                    ?: output.lineSequence().firstOrNull()?.trim()
                    ?: "Java"
                Result.success(ver)
            } else {
                val snippet = output.replace("\n", " ").take(180)
                Result.failure(IllegalStateException(msg("çıkış kodu $code ($snippet)", "exit code $code ($snippet)")))
            }
        } catch (e: Exception) {
            Result.failure(e)
        }
    }

    private fun parseMajorFromVersion(version: String): Int {
        val trimmed = version.trim()
        if (trimmed.isEmpty()) return 0
        val head = trimmed.split('.', '-', '_', '+').firstOrNull()?.toIntOrNull() ?: return 0
        if (head == 1) {
            return trimmed.split('.').getOrNull(1)?.toIntOrNull() ?: 8
        }
        return head
    }

    private fun readJreMeta(context: Context): JreMeta? {
        return try {
            val file = File(jreDir(context), META_FILENAME)
            if (!file.exists()) return null
            val obj = JSONObject(file.readText())
            JreMeta(
                assetName = obj.optString("assetName"),
                tagName = obj.optString("tagName"),
                assetId = obj.optLong("assetId", 0L),
                updatedAt = obj.optString("updatedAt"),
                majorVersion = obj.optInt("majorVersion", 0),
                version = obj.optString("version"),
                checkedAtMs = obj.optLong("checkedAtMs", 0L)
            )
        } catch (_: Exception) {
            null
        }
    }

    private fun writeJreMeta(context: Context, meta: JreMeta) {
        try {
            val file = File(jreDir(context), META_FILENAME)
            file.parentFile?.mkdirs()
            val obj = JSONObject().apply {
                put("assetName", meta.assetName)
                put("tagName", meta.tagName)
                put("assetId", meta.assetId)
                put("updatedAt", meta.updatedAt)
                put("majorVersion", meta.majorVersion)
                put("version", meta.version)
                put("checkedAtMs", meta.checkedAtMs)
            }
            file.writeText(obj.toString(2))
        } catch (_: Exception) {
        }
    }

    private fun resolveAndroidJreCandidates(): List<JreCandidate> {
        return try {
            val conn = (URL("https://api.github.com/repos/AngelAuraMC/angelauramc-openjdk-build/releases?per_page=25").openConnection() as HttpURLConnection).apply {
                setRequestProperty("User-Agent", "SekaiLab-MC-Android/0.1.0")
                connectTimeout = 10_000
                readTimeout = 15_000
            }
            if (conn.responseCode != 200) return emptyList()
            val body = conn.inputStream.bufferedReader().readText()
            val releases = JSONArray(body)
            val found = mutableListOf<JreCandidate>()

            for (i in 0 until releases.length()) {
                val rel = releases.getJSONObject(i)
                if (rel.optBoolean("draft", false)) continue
                val tagName = rel.optString("tag_name")
                val relMeta = (rel.optString("name") + " " + tagName).lowercase()
                if (relMeta.contains("ios") || relMeta.contains("macos") || relMeta.contains("darwin") || relMeta.contains("windows")) {
                    continue
                }
                val assets = rel.optJSONArray("assets") ?: continue
                for (j in 0 until assets.length()) {
                    val asset = assets.getJSONObject(j)
                    val rawName = asset.optString("name")
                    val name = rawName.lowercase()
                    val matchesArch = name.contains("arm64") || name.contains("aarch64")
                    val isOtherPlatform = name.contains("ios") ||
                        name.contains("macos") ||
                        name.contains("darwin") ||
                        name.contains("windows") ||
                        name.contains("x86") ||
                        name.contains("x64") ||
                        name.contains("amd64") ||
                        name.contains("arm32") ||
                        name.contains("armeabi") ||
                        (name.contains("-arm.") && !name.contains("arm64"))
                    val matchesExt = name.endsWith(".tar.xz") || name.endsWith(".txz") || name.endsWith(".tar.gz") || name.endsWith(".tgz") || name.endsWith(".zip")
                    if (!matchesArch || isOtherPlatform || !matchesExt) continue

                    val major = JRE_MAJOR_REGEX.find(name)?.groupValues?.getOrNull(1)?.toIntOrNull()
                        ?: JRE_MAJOR_REGEX.find(relMeta)?.groupValues?.getOrNull(1)?.toIntOrNull()
                        ?: 0
                    val dlUrl = asset.optString("browser_download_url")
                    if (dlUrl.isBlank()) continue
                    found.add(
                        JreCandidate(
                            assetName = rawName,
                            downloadUrl = dlUrl,
                            majorVersion = major,
                            tagName = tagName,
                            assetId = asset.optLong("id", 0L),
                            updatedAt = asset.optString("updated_at").ifBlank { rel.optString("published_at") },
                            isExplicitAndroid = name.contains("android")
                        )
                    )
                }
            }

            found.sortedWith(
                compareByDescending<JreCandidate> { it.majorVersion }
                    .thenByDescending { it.isExplicitAndroid }
                    .thenByDescending { it.updatedAt }
            )
        } catch (_: Exception) {
            emptyList()
        }
    }

    private fun extractArchiveSafe(archiveFile: File, nameHint: String, targetDir: File) {
        val lower = nameHint.lowercase()
        when {
            lower.endsWith(".zip") -> unzipSafe(archiveFile, targetDir)
            lower.endsWith(".tar.xz") || lower.endsWith(".txz") -> {
                BufferedInputStream(archiveFile.inputStream()).use { bis ->
                    XZCompressorInputStream(bis).use { xzis ->
                        untarSafe(xzis, targetDir)
                    }
                }
            }
            lower.endsWith(".tar.gz") || lower.endsWith(".tgz") -> {
                BufferedInputStream(archiveFile.inputStream()).use { bis ->
                    GzipCompressorInputStream(bis).use { gzis ->
                        untarSafe(gzis, targetDir)
                    }
                }
            }
            else -> throw IllegalArgumentException(msg("Desteklenmeyen arşiv türü: $nameHint (.tar.xz, .tar.gz veya .zip seçin)", "Unsupported archive format: $nameHint (choose .tar.xz, .tar.gz or .zip)"))
        }
    }

    private fun untarSafe(rawStream: InputStream, targetDir: File) {
        val canonicalTarget = targetDir.canonicalPath + File.separator
        TarArchiveInputStream(rawStream).use { tis ->
            var entry: TarArchiveEntry? = tis.nextEntry
            while (entry != null) {
                val outFile = File(targetDir, entry.name)
                if (!outFile.canonicalPath.startsWith(canonicalTarget) && outFile.canonicalPath != targetDir.canonicalPath) {
                    throw SecurityException("Blocked tar-slip path: ${entry.name}")
                }
                when {
                    entry.isDirectory -> outFile.mkdirs()
                    entry.isSymbolicLink -> {
                        outFile.parentFile?.mkdirs()
                        if (outFile.exists()) outFile.delete()
                        try {
                            Os.symlink(entry.linkName, outFile.absolutePath)
                        } catch (_: Exception) {
                        }
                    }
                    entry.isFile -> {
                        outFile.parentFile?.mkdirs()
                        FileOutputStream(outFile).use { fos ->
                            tis.copyTo(fos)
                        }
                        if ((entry.mode and 0b001_000_000) != 0) {
                            makeFileExecutable(outFile)
                        }
                    }
                }
                entry = tis.nextEntry
            }
        }
    }

    private fun unzipSafe(zipFile: File, targetDir: File) {
        val canonicalTarget = targetDir.canonicalPath + File.separator
        ZipInputStream(BufferedInputStream(zipFile.inputStream())).use { zis ->
            var entry = zis.nextEntry
            while (entry != null) {
                val outFile = File(targetDir, entry.name)
                if (!outFile.canonicalPath.startsWith(canonicalTarget) && outFile.canonicalPath != targetDir.canonicalPath) {
                    throw SecurityException("Blocked zip-slip path: ${entry.name}")
                }
                if (entry.isDirectory) {
                    outFile.mkdirs()
                } else {
                    outFile.parentFile?.mkdirs()
                    FileOutputStream(outFile).use { fos ->
                        zis.copyTo(fos)
                    }
                }
                zis.closeEntry()
                entry = zis.nextEntry
            }
        }
    }

    private fun makeFileExecutable(file: File) {
        try {
            Os.chmod(file.absolutePath, 493) // 0755
        } catch (_: Exception) {
            file.setExecutable(true, false)
        }
    }

    private fun markExecutablesRecursive(dir: File) {
        if (!dir.exists()) return
        dir.listFiles()?.forEach { f ->
            if (f.isDirectory) {
                markExecutablesRecursive(f)
            } else {
                makeFileExecutable(f)
            }
        }
    }

    private fun markSharedLibsRecursive(dir: File) {
        if (!dir.exists()) return
        dir.listFiles()?.forEach { f ->
            if (f.isDirectory) {
                markSharedLibsRecursive(f)
            } else if (f.name.endsWith(".so") || f.name.contains(".so.")) {
                makeFileExecutable(f)
            }
        }
    }

    private fun resolveDisplayName(context: Context, uri: Uri): String? {
        return try {
            context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) cursor.getString(0) else null
            }
        } catch (_: Exception) {
            uri.lastPathSegment
        }
    }

    private fun downloadFile(urlStr: String, dest: File, onProgress: ((Int) -> Unit)? = null) {
        var currentUrl = urlStr
        var redirects = 0
        while (redirects < 6) {
            val conn = (URL(currentUrl).openConnection() as HttpURLConnection).apply {
                setRequestProperty("User-Agent", "SekaiLab-MC-Android/0.1.0")
                instanceFollowRedirects = false
                connectTimeout = 15_000
                readTimeout = 120_000
            }
            val code = conn.responseCode
            if (code in 301..303 || code == 307 || code == 308) {
                val next = conn.getHeaderField("Location")
                conn.disconnect()
                if (next.isNullOrBlank()) {
                    throw IOException(msg("Geçersiz yönlendirme HTTP $code", "Invalid redirect HTTP $code"))
                }
                currentUrl = URL(URL(currentUrl), next).toString()
                redirects++
                continue
            }
            if (code != HttpURLConnection.HTTP_OK) {
                conn.disconnect()
                throw IOException(msg("İndirme hatası HTTP $code", "Download error HTTP $code"))
            }
            val totalBytes = conn.getHeaderField("Content-Length")?.toLongOrNull() ?: conn.contentLengthLong
            conn.inputStream.use { input ->
                FileOutputStream(dest).use { out ->
                    val buf = ByteArray(32 * 1024)
                    var downloaded = 0L
                    var lastPct = -1
                    while (true) {
                        val read = input.read(buf)
                        if (read <= 0) break
                        out.write(buf, 0, read)
                        downloaded += read
                        if (onProgress != null && totalBytes > 0L) {
                            val pct = ((downloaded * 100L) / totalBytes).toInt().coerceIn(0, 100)
                            if (pct >= lastPct + 3 || pct == 100) {
                                lastPct = pct
                                onProgress(pct)
                            }
                        }
                    }
                }
            }
            conn.disconnect()
            return
        }
        throw IOException(msg("Çok fazla HTTP yönlendirmesi", "Too many HTTP redirects"))
    }
}
