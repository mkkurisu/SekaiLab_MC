<div align="center">
  <img src="frontend/public/logo.png" alt="SekaiLab MC Logo" width="140" />
  <h1>SekaiLab MC</h1>
  <p><strong>Java + Bedrock Cross-Play • Self-Hosted Local Server Hub • Android & Desktop Companion</strong></p>
  <p>
    <img src="https://img.shields.io/badge/License-MIT-emerald" alt="MIT License" />
    <img src="https://img.shields.io/badge/Publisher-Kurisu%20(%20FutureGadgetLab%20%2F%20FGL%20Inc.%20)-cyan" alt="Publisher" />
    <img src="https://img.shields.io/badge/Minecraft-Java%20%26%20Bedrock-violet" alt="Java & Bedrock" />
    <img src="https://img.shields.io/badge/Platforms-Windows%20%7C%20Linux%20%7C%20Android-blue" alt="Platforms" />
  </p>
</div>

---

## Nedir? / Overview

**SekaiLab MC** (**Kurisu — FutureGadgetLab / FGL Inc.**), teknik bilgiye ihtiyaç duymadan kendi **Windows PC**, **Linux** veya **Android (ARM64)** cihazınızda Minecraft sunucusu kurmanızı, mod/eklenti/dünya yönetmenizi ve **CGNAT arkasından bile port açmadan** arkadaşlarınızla düşük ping ile oynamanızı sağlayan açık kaynaklı bir sunucu kontrol merkezidir.

> **English Summary:** SekaiLab MC lets you self-host **Java**, **Bedrock**, and **Cross-Play** Minecraft servers on Windows, Linux, or Android ARM64 without third-party hosting subscriptions. It integrates multi-store mod/plugin installation (Modrinth, Hangar, Spiget, CurseForge, GitHub/URL), a full cross-engine **`.PNG` Skin Studio** (Java cracked/premium + Fabric/NeoForge + Cross-Play + Bedrock `.mcpack` builder), verified biome seed templates, visual `server.properties` editing, and 6 tunnel/NAT-traversal options in one modern UI.

---

## Öne Çıkan Özellikler

### 1. Desteklenen Sunucu Motorları & Otomatik Cross-Play
| Motor | Platform | Mod / Eklenti / Paket | Java + Bedrock Cross-Play |
| :--- | :--- | :--- | :--- |
| **Paper / Purpur** | Windows, Linux, Android | Eklenti (`.jar`) + Datapack | **Otomatik GeyserMC + Floodgate + ViaVersion** |
| **Fabric / NeoForge** | Windows, Linux, Android | Mod (`.jar`) + Datapack | Cross-Play modu (isteğe bağlı) |
| **Vanilla** | Windows, Linux, Android | Datapack (`.zip`) | — |
| **Resmi Bedrock (BDS)** | Windows, Linux x64 | `.mcpack` / `.mcaddon` | Doğrudan Bedrock (UDP) |
| **PowerNukkitX** | Windows, Linux, **Android** | PNX `.jar` + `.mcpack` / `.mcaddon` | Doğrudan Bedrock (UDP) |

### 2. Çoklu Mod & Eklenti Mağazası (Multi-Store)
Modrinth dışında tüm popüler kaynaklardan tek tıkla arama ve kurulum yapılabilir:
- **Modrinth** (Fabric / NeoForge modları, Paper / Purpur eklentileri, Datapack'ler + otomatik bağımlılık çözümü)
- **Hangar (PaperMC)** (Resmi Paper/Purpur eklenti deposu, sürüm filtreli & API anahtarı gerektirmez)
- **SpigotMC (Spiget)** (Popüler Spigot eklentileri + harici GitHub Release indirme çözümü)
- **CurseForge** *(İsteğe bağlı — Ayarlar → Uygulama & Sistem Ayarları altından ücretsiz CurseForge API anahtarı girildiğinde aktif olur)*
- **GitHub Releases & Direkt URL Yükleyici** (`releases/latest` veya direkt `.jar`, `.zip`, `.mcpack`, `.mcaddon` bağlantıları; Paper, Fabric, NeoForge, BDS ve PowerNukkitX dahil)
- **Yerel Dosya Yükleme** (Bilgisayardan veya telefondan `.jar`, `.zip`, `.mcpack`, `.mcaddon`)

### 3. Shader, Paket & Özel `.PNG` Skin Stüdyosu (Java + Modlu + Bedrock + Cross-Play)
Crackli Java sunucularındaki skin sorununu, modlu sunucu uyumsuzluğunu ve Bedrock tarafındaki `.png` skin görünmeme sorununu ortadan kaldırmak için **Shader, Paket & Skin** sekmesinde motor bazlı özel araçlar yer alır:
- **Paper / Purpur / Fabric / NeoForge (Saf Java + Modlu + Cross-Play):**
  - Tek tıkla **SkinsRestorer** kurulumu/güncellemesi (otomatik `enablePaperJoinListener: true`, offline-mode uyarısı ve yenileme sesi susturulmuş).
  - Doğrudan `.png` dosya yükleme (`64x64`, `64x32` ve `128x128` HD otomatik `64x64` uyarlanır) -> **MineSkin v2** ile Mojang imzalı `.customskin` üretimi.
  - Canlı oyunculara anında uygulama ve çevrimdışı/yeni oyuncular için kalıcı atama (`.sekailab-skins.json` + `<uuid>.player`, çık-girde veya sunucu yeniden başlatmada bozulmaz).
- **Resmi Bedrock (BDS) & PowerNukkitX (Saf Bedrock):**
  - `disable-custom-skins=false` / `force-skin-trusted: false` otomatik uygulanır.
  - Dahili **Bedrock `.PNG` Skin Paketi Oluşturucu**: `64x64` ve `128x128` HD `.png` skinleri orijinal çözünürlüğüyle korur ve Bedrock Soyunma Odası'na tek dokunuşla/tıkla aktarılabilen imzasız `.mcpack` skin paketine dönüştürür.

> **Önemli Bedrock İstemci Notu:** Bedrock / Mobil / Konsol üzerinden bağlanan oyuncuların birbirlerinin özel (`.mcpack` veya galeri) skinlerini doğrudan görebilmesi için Minecraft oyun içi **Ayarlar → Profil / Genel → "Yalnızca Güvenilir Dış Görünümlere İzin Ver" (Only Allow Trusted Skins)** ayarını **KAPALI (OFF)** konuma getirmesi gerekir.

### 4. Ağ, CGNAT & 6 Uzaktan Erişim Yöntemi
- **Direkt P2P Oda Sistemi (STUN/UDP Hole Punching):** 8 haneli oda koduyla aracı sunucusuz, en düşük gecikmeli bağlantı (Java TCP + Bedrock UDP).
- **e4mc (QUIC):** Hesapsız, otomatik en yakın bölge seçimi (`*.e4mc.link`, Java TCP).
- **pinggy.io:** Hesapsız hızlı TCP tüneli (`eu`, Java TCP).
- **playit.gg:** Anycast düşük ping + 3. parti setup code / Claim bağlantısı ile sabit Java + Bedrock (UDP) adresi.
- **PortWarp:** Kendi ücretsiz hesabınızla kalıcı Java + Bedrock tünelleri.
- **bore.pub:** Açık kaynaklı hızlı TCP yönlendirme.
- **Ek Ağ Araçları:** Otomatik CGNAT/IPv6 tanılama, tek tıkla UPnP / NAT-PMP / PCP port açma ve Android **Companion (Uzak Kontrol)** QR eşleştirme.

### 5. Canlı Yönetim, Dünya & Performans
- WebSocket tabanlı canlı konsol (komut geçmişi, hızlı GM/dünya çipleri, log filtreleme ve indirme).
- **Doğrulanmış Mojang Biyom & Dünya Tohumu (Seed) Şablonları:** Sunucu kurarken tek tıkla resmi *Kiraz Çiçeği Korusu* (`5890866665536842607`), *Soluk Bahçe* (`-7970416755180496706`), *Sahil Koyu & Köy*, *Bambu Ormanı*, *Yemyeşil Mağaralar*, *Mangrov Bataklığı*, *Mantar Adası*, *Mesa Platosu*, *Deep Dark* veya özel seed seçimi (Java 1.18–26.x + Bedrock arazi uyumlu).
- Tek tıkla **Düşük Lag Optimizasyonu** (`view-distance=8`, `simulation-distance=6`, `sync-chunk-writes=false`).
- Dünya `.zip` / `.mcworld` içe & dışa aktarma (Java, BDS ve PowerNukkitX `worlds/` tam uyumlu) + hızlı yedekleme & geri yükleme.
- Resource Pack / Core Shader `.zip` / `.mcpack` / `.mcaddon` yönetimi, otomatik SHA-1 üretimi ve `.mrpack` dışa aktarımı.
- Otomatik **bağımlılık kurulumu ekranı** (*"Bağımlılıklar Kuruluyor..."*) ile ilk açılışta veya sunucu oluştururken en güncel **Eclipse Temurin Java (Masaüstü)** ve **Android ARM64 OpenJDK** sürümünü denetleyip kurma; **GeyserMC / Floodgate / ViaVersion / SkinsRestorer / Fabric API** paketlerini otomatik en güncel sürüme tutma.
- Çift dil desteği (**Türkçe / English** — masaüstü kenar çubuğundan açılır liste, mobilde ayarlar menüsü) ve çarpı (`X`) ile kapatmada alt süreç/port sızıntısız temiz çıkış.

---

## Kaynaktan Derleme / Building from Source

### Gereksinimler
- **Go** `1.25+`
- **Node.js** `20+` & `npm`
- **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`)
- **Android APK için (opsiyonel):** JDK 17, Android SDK (API 34, NDK opsiyonel), `gradle` 8.10+

### Frontend & Masaüstü Derleme (Windows / Linux)
```bash
# 1. Frontend üretimi (web/dist)
cd frontend
npm install
npm run build
cd ..

# 2. Wails Desktop + Headless Daemon
wails build -clean
go build -ldflags="-s -w" -o build/bin/sekailab-daemon.exe ./cmd/sekailab-daemon
```
*(Linux için `wails build -tags webkit2_41` kullanın; ek paketler: `libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config`.)*

### Nix / NixOS (Flakes)
Nix Flakes etkin bir sistemde doğrudan çalıştırabilir veya sisteminize ekleyebilirsiniz:

```bash
# Masaüstü uygulamasını doğrudan çalıştır
nix run github:mkkurisu/SekaiLab_MC

# Headless daemon'u doğrudan çalıştır
nix run github:mkkurisu/SekaiLab_MC#sekailab-daemon

# Geliştirme ortamına gir (Go, Node.js, Wails, GTK3, WebKitGTK 4.1)
nix develop
```

NixOS veya Home Manager flake yapılandırmanıza kalıcı olarak eklemek için:
```nix
# flake.nix inputs içine:
sekailab-mc.url = "github:mkkurisu/SekaiLab_MC";

# environment.systemPackages veya home.packages içine:
inputs.sekailab-mc.packages.${pkgs.stdenv.hostPlatform.system}.default
```

> **NixOS Çalışma Zamanı Notu:** Paket, varsayılan yedek olarak `jdk25_headless` içerdiği için Java sunucuları ek ayar olmadan çalışır. Çalışma zamanında dinamik Linux ikilisi olarak indirilen **Bedrock (BDS)**, **playit.gg** veya **PortWarp** bileşenlerini kullanacaksanız NixOS yapılandırmanızda `programs.nix-ld.enable = true;` etkinleştirmeniz önerilir.

### Android ARM64 Core + APK Derleme
```bash
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" \
  -o android/app/src/main/jniLibs/arm64-v8a/libsekailab_core.so ./cmd/sekailab-daemon

cd android
gradle :app:assembleRelease --no-daemon
```

---

## Windows SmartScreen ve Google Play Protect Hakkında Şeffaf Not

Açık kaynak yazılımlar ücretli kurumsal kod imzalama sertifikası veya Google Play Store dağıtımı olmadan derlendiğinde Windows ve Android güvenlik ekranları ("Bilinmeyen yayıncı" / SmartScreen veya Play Protect tarama uyarısı) gösterebilir. SekaiLab MC bu konuda tamamen şeffaftır:

1. **Uygulama Kimliği & Metadata:** Windows çalıştırılabilir dosyası `SekaiLab-MC.exe` içinde Yayıncı **Kurisu**, Kurum **FutureGadgetLab (FGL Inc.)**, ürün sürüm bilgileri ve `asInvoker` (yönetici yetkisi istemeyen) manifest gömülüdür.
2. **Android Sürüm Yapısı:** CI/CD hattı artık debug APK yerine imzalı **`assembleRelease`** APK (`applicationId: com.futuregadgetlab.sekailabmc`) üretir.
3. **Resmi Doğrulama (CI Secrets & SHA-256):**
   - Her Release yayınında tüm ikili dosyalarla birlikte **`SHA256SUMS.txt`** yayınlanır.
   - Kendi imzalama sertifikalarınızı eklemek için GitHub Repository Secrets altına şunları tanımlayabilirsiniz:
     - **Windows Authenticode (EV/OV PFX veya Azure Trusted Signing):** `WINDOWS_CERT_PFX_BASE64`, `WINDOWS_CERT_PASSWORD`
     - **Android Kalıcı Release Keystore:** `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`
4. **Sıfır Uyarı Gerçeği:** Windows SmartScreen'i tamamen kaldırmak ticari/güvenilir bir Authenticode sertifikası + zaman damgası veya Microsoft Store reputation gerektirir; Android Play Protect uyarısını tamamen kaldırmak ise uygulamanın sabit release anahtarıyla imzalanıp Google Play / onaylı uygulama incelemesinden geçmesini gerektirir. Kurulum sırasında şüphe duyarsanız `SHA256SUMS.txt` dosyasını kontrol edebilir ve tüm kaynak kodu doğrudan kendiniz derleyebilirsiniz.

---

## Lisans & Künye / License & Credits

- **Proje:** SekaiLab MC
- **Yayıncı (Publisher):** Kurisu
- **Kurum / Şirket (Organization):** FutureGadgetLab (FGL Inc.)
- **Lisans:** [MIT License](LICENSE)
