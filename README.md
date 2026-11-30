<div align="center">
  <img src="frontend/public/logo.png" alt="SekaiLab MC Logo" width="160" />
  <h1>SekaiLab MC</h1>
  <p><strong>Java + Bedrock Cross-Play • Worldline Line-Graph • Self-Hosted Local Server Hub • Desktop &amp; Android</strong></p>
  <p>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-GNU%20GPLv3-emerald" alt="GNU GPL v3.0" /></a>
    <img src="https://img.shields.io/badge/Maintainer-mkkurisu-cyan" alt="Maintainer mkkurisu" />
    <img src="https://img.shields.io/badge/Minecraft-Java%20%26%20Bedrock-violet" alt="Java &amp; Bedrock" />
    <img src="https://img.shields.io/badge/Platforms-Windows%20%7C%20Linux%20%7C%20Android-blue" alt="Platforms" />
    <img src="https://img.shields.io/badge/Status-Active%20Development-amber" alt="Active Development" />
  </p>
</div>

> **Geliştirme Durumu Uyarısı / Development Notice**
>
> **TR:** SekaiLab MC şu anda **aktif geliştirme aşamasındadır** ve henüz nihai kararlı (v1.0) sürümüne ulaşmamıştır. Yeni özellikler eklendikçe arayüzde değişiklikler, beklenen hatalar veya yapısal güncellemeler yaşanabilir. Mevcut dünyalarınızı test ederken düzenli yedek almanız önerilir.
>
> **EN:** SekaiLab MC is currently **under active development** and has not yet reached its final stable release. Expect ongoing UI refinements, occasional bugs, and breaking changes between builds; please keep backups of important worlds.

---

## Nedir? / Overview

**SekaiLab MC**, harici sunucu kiralamaya veya karmaşık terminal ayarlarına gerek kalmadan kendi **Windows PC**, **Linux / NixOS** veya **Android (ARM64)** cihazınızda Minecraft sunucusu kurmanızı, dallanan zaman çizelgeleri (**Worldline Line-Graph**) ile dünyalarınızı yönetmenizi ve **CGNAT arkasından bile port açmadan** arkadaşlarınızla düşük gecikmeyle oynamanızı sağlayan **GNU GPL v3.0** lisanslı açık kaynak bir sunucu kontrol merkezidir.

> **English Summary:** SekaiLab MC lets you self-host **Java**, **Bedrock**, and **Cross-Play** Minecraft servers on Windows, Linux, or Android ARM64 under the **GNU GPL v3.0** license. It combines an interactive **Worldline Line-Graph** (branching, diffing, live terrain previews, and an animated Divergence Meter), **OP `!` in-game chat controls**, a **multi-store mod/plugin hub**, a **cross-engine `.PNG` Skin Studio & 6-site Skin Gallery**, verified biome seed templates, Eco Sleep / Wake-on-Join mode, and **6 NAT-traversal / tunneling backends** in a single modern UI.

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

### 2. Worldline Line-Graph & Iraksama Sayacı (Dünya Dallanma Sistemi)
Her kritik anın öncesinde (Boss savaşı, TNT deneyi, dev yapı öncesi) dünyanızı kaybetmeden yeni bir zaman çizelgesi dalı açabilir ve istediğiniz zaman geçmiş düğümlere geri dönebilirsiniz:
- **Node-Based İnteraktif Line-Graph:** Düğümleri sürükleyip serbestçe konumlandırın, siyah tuval üzerinde fare imlecine odaklı yakınlaştırma yapın, tek tıkla otomatik ağaç düzeni uygulayın, her çizgiye isim, not ve vurgu rengi atayın.
- **Canlı Iraksama Sayacı (Nixie Divergence Meter):** Dünya çizgisi geçişlerinde sunucu açılış yaşam döngüsüyle (`Done (...)! For help, type "help"`) senkronize çalışan durum makinesi; sağdan sola kademeli kilitlenme ve olası başlangıç hatasında otomatik kırmızı uyarı + geri alma koruması sunar.
- **World Diff (Ata Çizgiye Göre Fark):** Her düğümde ve sağ Inspector panelinde bir önceki düğüme kıyasla oynanma süresi (`+2 sa 15 dk oynandı`) ve dünya boyutu değişimi (`+1.6 MB`) gösterilir.
- **Otomatik Dünya Haritası & Kapak Önizleme:** Sunucu durdurulduğunda veya **"Dünya İkonundan Yakala"** tetiklendiğinde `world_icon` / `server-icon.png` yoksa Java `level.dat` ve Anvil `region/*.mca` verisinden doğrudan saf Go ile arazi/biyom harita önizlemesi üretilir; isterseniz kendi `.png`/`.jpg` görselinizi yükleyebilir veya seçili düğüme doğrudan `Ctrl+V` ile ekran görüntüsü yapıştırabilirsiniz.

### 3. Oyun İçi `!` Sohbet Komutları & `!reskin`
Sunucu yetkilileri oyun içinden çıkmadan sunucuyu yönetebilir; ayrıca **`!reskin` tüm oyunculara açık (yalnızca kendi skini için)** çalışır:
- **Herkese Açık Komut:** `!reskin` — Oyuncuya atanmış özel bir skin varsa sunucu tarafından yalnızca o oyuncuya tekrar uygulanır (özellikle mobil/Cross-Play'de oyunu alta atmadan anlık skin yenileme için).
- **OP / Yetkili Komutları:** `!` / `!sekai` (interaktif yardım menüsü), `!durum`, `!yedek`, `!zaman <dal adı>`, `!saat <gün/gece/sayı>`, `!hava <acik/yagmur/firtina>`, `!kaydet`.
- **Akıllı Tamamlama & Menü:** Paper/Purpur sunucularda gömülü `SekaiLabChatHints` eklentisi tüm oyunculara `!reskin` ve OP oyunculara `!sekai` sohbet tamamlaması sağlar; tüm motorlarda tek `!` yazıldığında sürüme uyumlu `/tellraw` menüsü açılır. Web konsolunda da `!` için tamamlama listesi yer alır.

### 4. Çoklu Mod / Eklenti Mağazası & Çok Siteli Skin Stüdyosu
- **Mağaza Kaynakları:** Modrinth (otomatik bağımlılık çözümüyle), Hangar (PaperMC), SpigotMC (Spiget), CurseForge *(opsiyonel API anahtarı ile)*, GitHub Releases / Direkt URL ve yerel dosya yükleme.
- **Skin Galerisi (6 Site + Mojang IGN):** Arama, kategori filtreleme ve saf Go tabanlı ön izleme render motoru ile temiz 2D skin kartları.
- **`.PNG` Skin Stüdyosu:**
  - **Java / Modlu / Cross-Play:** Tek tıkla SkinsRestorer kurulumu/yapılandırması ve `.png` yüklemelerini MineSkin v2 ile kalıcı olarak uygulama.
  - **Bedrock (BDS / PowerNukkitX):** `64x64`, `64x32`, `128x128` ve `256x256` HD `.png` skinleri Bedrock Soyunma Odası uyumlu `.mcpack` paketine dönüştürme.

> **Önemli Bedrock İstemci Notu:** Bedrock / Mobil / Konsol oyuncularının birbirlerinin özel (`.mcpack` veya galeri) skinlerini görebilmesi için Minecraft oyun içi **Ayarlar → Profil / Genel → "Yalnızca Güvenilir Dış Görünümlere İzin Ver" (Only Allow Trusted Skins)** seçeneğini **KAPALI (OFF)** tutması gerekir.

### 5. Watchdog, Eco / Wake-on-Join & Davet Kartı
- **Watchdog & Otomatik Yedekleme:** Çökme sonrası otomatik yeniden başlatma ve zamanlanmış dünya yedekleri.
- **Eco / Wake-on-Join Uyku Modu:** Oyuncu yokken düşük tick tüketimiyle bekleme veya sunucuyu tamamen uyutup ilk bağlantı isteğinde (`Ping` / giriş) otomatik uyandırma.
- **1-Tıkla Davet Kartı:** Aktif dünya çizgisi önizlemesi, bağlantı adresleri / P2P oda kodu ve slogan içeren paylaşılabilir PNG davet kartı + Discord metni üretimi.
- **Doğrulanmış Biyom & Tohum (Seed) Şablonları:** Tek tıkla Kiraz Çiçeği Korusu, Soluk Bahçe, Bambu Ormanı, Deep Dark, Sahil Koyu ve daha fazla doğrulanmış seed ile tam konum sabitleme.

### 6. Ağ, CGNAT & Uzaktan Erişim
- **Direkt P2P + Otomatik TURN Relay (STUN/UDP Hole Punching + RFC 5766 TURN):** Aracı sunucu olmadan düşük gecikmeli QUIC bağlantısı (Java TCP + Bedrock UDP); çift simetrik CGNAT ağlarında otomatik TURN Relay yedeği (Cloudflare Calls, özel coturn veya ücretsiz OpenRelay).
- **Iroh (`dumbpipe`) & BYO VPS:** CGNAT aşımı için yönetilen `n0-computer/dumbpipe` relay tüneli veya `sekailab-daemon --relay` ile kendi Linux VPS IP'niz üzerinden şifreli QUIC ters tüneli.
- **e4mc (QUIC)**, **pinggy.io**, **playit.gg** (Java TCP + Bedrock UDP), **PortWarp** ve **bore.pub** tünelleri.
- Otomatik CGNAT/IPv6 tanılama, tek tıkla UPnP / NAT-PMP / PCP port açma ve Android **Companion (Uzak Kontrol)** QR eşleştirme.

### 7. Taşınabilir Paketler (`.slsf` / `.slwp` / `.sltp`), OS Arşivi & Sistem Dili
- **Taşınabilir Konteynerler:** Akışlı sıkıştırma ve canlı ilerleme çubuğu ile tam sunucu (`.slsf` — gizli anahtar ve `playit.toml` hariç, dünya/worldline Line-Graph/mod/skin dahil), **Worldline Line-Graph dünya paketi (`.slwp`)** ve mod/eklenti/skin şablonu (`.sltp`) dışa/içe aktarımı. Windows/Linux'tan Android'e alınan BDS `.slsf` paketleri otomatik olarak PowerNukkitX'e uyarlanır.
  - **`.slwp` Aternos & Line-Graph Uyumlu Yapı:** Her Worldline dalı kök dizinde kendi okunabilir klasörü (`Alpha-Prime/`, `Ejderha-Oncesi/` vb., içinde `DIM-1/` & `DIM1/` boyutlarıyla) olarak paketlenir; SekaiLab MC içine aktarıldığında tüm dallar, konumlar ve kapak görselleriyle **Line-Graph'a otomatik yüklenir**, paketi dışarıda açanlar ise istediği dal klasörünü doğrudan Aternos, Vanilla/Fabric veya Bedrock sunucusuna yükleyebilir.
- **İşletim Sistemi Arşiv Klasörü:** Windows'ta `Belgeler/SekaiLab_MC`, Linux'ta `~/SekaiLab_MC`, Android'de `Android/obb/.../SekaiLab MC` altında kalıcı klasörler.
- **Sabit Sistem Dili:** İlk açılışta işletim sistemi dili otomatik algılanır; uygulama içi arayüz dili değişse bile arşiv klasör ve paket dosya isimlendirmeleri işletim sisteminin sabit dilini korur.

---

## Kaynaktan Derleme / Building from Source

### Gereksinimler
- **Go** `1.25+` (Android & Desktop buildleri dahil önerilen `1.27+`)
- **Node.js** `20+` & `npm`
- **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`)
- **Android APK için (opsiyonel):** JDK 17, Android SDK (`compileSdk 34`), `gradle` `8.10+`

### Frontend & Masaüstü / Headless Daemon (Windows & Linux)
```bash
# 1. Frontend üretimi (web/dist)
cd frontend
npm install
npm run build
cd ..

# 2. Wails Desktop + Headless Daemon
wails build -s -skipbindings -o SekaiLab-MC.exe
go build -ldflags="-s -w" -o build/bin/sekailab-daemon.exe ./cmd/sekailab-daemon
```
*(Linux masaüstü derlemesi için `wails build -s -skipbindings -tags webkit2_41 -o SekaiLab-MC` komutunu ve sisteminizde `libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config` paketlerini kullanın.)*

### Nix / NixOS (Flakes)
Nix Flakes etkin bir sistemde doğrudan çalıştırabilir, `overlays.default` ile sisteminize entegre edebilirsiniz:

```bash
# Masaüstü uygulamasını doğrudan çalıştır
nix run github:mkkurisu/SekaiLab_MC

# Headless daemon'u doğrudan çalıştır
nix run github:mkkurisu/SekaiLab_MC#sekailab-daemon

# Geliştirme ortamına gir (Go, Node.js, Wails, GTK3, WebKitGTK 4.1)
nix develop
```

NixOS veya Home Manager yapılandırmanıza kalıcı olarak eklemek için:
```nix
# flake.nix inputs içine:
sekailab-mc.url = "github:mkkurisu/SekaiLab_MC";

# environment.systemPackages / home.packages (veya overlays.default üzerinden):
inputs.sekailab-mc.packages.${pkgs.stdenv.hostPlatform.system}.default
```

> **NixOS Çalışma Zamanı Notu:** Paket varsayılan olarak `jdk25_headless` içerdiği için Java sunucuları ek ayar olmadan çalışır. Çalışma zamanında dinamik Linux ikilisi olarak indirilen **Bedrock (BDS)**, **playit.gg** veya **PortWarp** bileşenleri için NixOS yapılandırmanızda `programs.nix-ld.enable = true;` etkinleştirmeniz önerilir.

### Android ARM64 Core + APK Derleme
```bash
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" \
  -o android/app/src/main/jniLibs/arm64-v8a/libsekailab_core.so ./cmd/sekailab-daemon

cd android
gradle :app:assembleRelease --no-daemon
```
*(Android 10+ W^X SELinux politikası altında gömülü Java ikilisini çalıştırabilmek için `android/app/build.gradle.kts` içinde `targetSdk = 28` bilinçli olarak korunmaktadır.)*

---

## Windows SmartScreen ve Google Play Protect Hakkında Şeffaf Not

Açık kaynak yazılımlar ücretli kurumsal kod imzalama sertifikası veya Google Play Store dağıtımı olmadan yayınlandığında işletim sistemleri ("Bilinmeyen yayıncı" / SmartScreen veya Play Protect uyarısı) gösterebilir. SekaiLab MC bu konuda tamamen şeffaftır:

1. **Uygulama Kimliği & Metadata:** `SekaiLab-MC.exe` içinde geliştirici **`mkkurisu`**, ürün bilgisi ve `asInvoker` (yönetici yetkisi istemeyen) manifest gömülüdür.
2. **Android Sürüm Kimliği:** CI/CD hattı imzalı **`assembleRelease`** APK (`applicationId: io.github.mkkurisu.sekailabmc`) üretir.
3. **Resmi Doğrulama (`SHA256SUMS.txt` & Özel İmza):**
   - Her Release yayınında tüm ikili dosyalar için **`SHA256SUMS.txt`** sağlanır.
   - Kendi imzalama anahtarlarınızla derlemek isterseniz GitHub Repository Secrets altına şunları ekleyebilirsiniz:
     - **Windows Authenticode:** `WINDOWS_CERT_PFX_BASE64`, `WINDOWS_CERT_PASSWORD`
     - **Android Release Keystore:** `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`
4. İstediğiniz her zaman **`SHA256SUMS.txt`** ile dosya bütünlüğünü doğrulayabilir veya tüm ikilileri doğrudan açık kaynak koddan kendiniz derleyebilirsiniz.

---

## Lisans, Telif & Katkıda Bulunanlar / License & Credits

- **Proje:** SekaiLab MC
- **Geliştirici / Maintainer:** [`mkkurisu`](https://github.com/mkkurisu/SekaiLab_MC)
- **Katkıda Bulunanlar:** Nix / NixOS Flake desteği için [`tempestian`](https://github.com/tempestian)'a teşekkürler.
- **Lisans:** **[GNU General Public License v3.0 (GPL-3.0)](LICENSE)**
  - Bu proje ve içerdiği Worldline Line-Graph dahil tüm özgün modüller **GNU GPL v3.0** altında lisanslanmıştır. Kaynak kodları kullanan, değiştiren veya dağıtan tüm türev çalışmalar aynı GPL-3.0 lisansı altında açık kaynak olarak sunulmak zorundadır; kapalı kaynak/özel mülk ticari paketlemeye izin verilmez.
- **Bağımsız Proje Bildirimi:** SekaiLab MC resmi bir Minecraft ürünü değildir; Mojang AB veya Microsoft Corporation ile bağlantılı değildir ve bu kuruluşlar tarafından onaylanmamıştır. *"Minecraft"*, Mojang AB'nin tescilli ticari markasıdır.
