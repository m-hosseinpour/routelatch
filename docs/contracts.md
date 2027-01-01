# قراردادهای فنی و امنیتی RouteLatch

سند تصمیم‌های `T2` — ۲۰۲۶-۱۱-۱۷. مرجع پیاده‌سازی `T3`–`T6` و بازبینی آن‌ها.

این سند **قرارداد** است، نه گزارش اجرا: هر عدد یا رفتار «اندازه‌گیری‌شده» به شاهد `T1`
در `spike/*/FINDINGS.md` ارجاع دارد؛ هر چیز دیگر تصمیم مهندسی است که با شواهد جدید
بازبینی می‌شود، نه با حدس. تصمیم‌های محصول در [نیازمندی‌ها](requirements.md) مرجع‌اند و
این سند هیچ `D`-item را ضعیف نمی‌کند؛ جایی که تضمین از آنِ ما نیست، صریح نام‌گذاری شده
است. `internal/contract` نسخهٔ Go همین سند است: نام تایپ‌ها، فیلدها، kindهای خطا و
اینترفیس‌ها باید با بخش‌های این سند یکی بمانند.

## ۰. دامنه، مرز و نسخه‌ها

| مورد | تصمیم |
| --- | --- |
| پلتفرم v1 | Linux `amd64` و `arm64`؛ Go `1.27.4` با `GOTOOLCHAIN=local` |
| هستهٔ موتور | هستهٔ pin‌شده/پچ‌شدهٔ TUN helper و اعتبارسنجی config: `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0` (کامیت tag `v26.11.9`)؛ موتور مسیریابی خارجی حداقل `26.12.22` (D90) |
| SOCKS5 | `github.com/things-go/go-socks5 v0.1.4` با resolver بدون lookup و `WithDialAndRequest` |
| HTTP | `net/http` استاندارد؛ `goproxy v1.9.4` رد شده و در محصول نیست |
| منو | `github.com/charmbracelet/huh v1.0.0` |
| `golang.org/x/net` | `v0.62.0` به‌صورت direct (برای `publicsuffix`؛ `idna` و `proxy` هم از همین ماژول) |
| وابستگی جدید | ممنوع بدون تغییر قرارداد |

**مرز بسته‌بندی R12:** آرتیفکت‌های `riscv64` و `ppc64le` فقط cross-build و runtime-untestedاند و ماتریس پشتیبانی runtime نسخهٔ v1 (`amd64`/`arm64`) را تغییر نمیدهند. بستهٔ `.deb` محلی محتوای همان tarball را زیر `/usr` نصب می‌کند؛ بسته‌های منتشرشده تا `v0.1.3` unit دارند و از `v1.0.0` طبق D26 هیچ user unit/postinst ندارند. سرویس فقط با `routelatch service install` (user unit، D26) به‌صورت opt-in ساخته می‌شود و فعال‌سازی سرویس/تنظیم دسکتاپ در نصب نیست. برای RPM یک اسپک در هر معماری (`x86_64`، `aarch64`، `riscv64`، `ppc64le`) ساخته و در SHA256SUMS ثبت میشود؛ Version آن دقیقاً برابر Version `.deb` است (نرمالسازی واحد: `v0.1.0-r12.1` → `0.1.0.r12.1`). `%files` LICENSE/NOTICE را در `/usr/share/licenses/routelatch` و بقیهٔ اسناد را در `/usr/share/doc/routelatch` قرار میدهد و هیچ scriptlet یا %post ندارد. باینری RPM روی host ساخته نمی‌شود (rpmbuild نصب نیست)؛ ساخت/بازرسی محلی فقط در container یک‌بارمصرف انجام شده است و CI نیز آن را با rpmbuild می‌سازد و با rpm بازرسی می‌کند.

**menu entry و آیکن بسته (D52؛ ۲۰۲۶-۱۲-۰۱).** هر tarball دو فایل ثابت
`share/applications/routelatch.desktop` و
`share/icons/hicolor/scalable/apps/routelatch.svg` را دارد؛ `.deb` همان‌ها را زیر
`/usr/share/applications/...` و `/usr/share/icons/hicolor/scalable/apps/...` نصب
می‌کند و RPM با `%{_datadir}/applications/routelatch.desktop` و
`%{_datadir}/icons/hicolor/scalable/apps/routelatch.svg` در `%files` می‌آورد.
این یک **menu entry** است، نه autostart و نه unit: `Type=Application`،
`Exec=/usr/bin/routelatch run`، `Terminal=false`، بدون `NoDisplay` و بدون کلید
autostart. فایل بسته marker مالکیت `X-RouteLatch-DesktopEntry=true` ندارد (فایل
سیستمی است و `desktop entry remove` آن را مدیریت نمی‌کند)؛ نسخهٔ user-level با
همان marker و `Exec` مطلق باینریِ در حال اجرا از `routelatch desktop entry
install` می‌آید (§۷.۱). entry نوشته‌شده در tarball مسیر نصب متعارف `/usr/bin` را
فرض می‌کند؛ نصب دستی در prefix دیگر باید از فرمان user-level استفاده کند.
`scripts/check-package.sh` و CI هر سه قالب را با allow-list **مسیر دقیق** بررسی
می‌کنند: همان دو مسیر مجازند و هر `.desktop` دیگر یا هر مسیر `autostart`/unit
رد می‌شود؛ متن entry (Type/Exec/Terminal/NoDisplay)، وجود آیکنِ نام‌برده و
یکسان‌بودن hash فایل‌های tar/deb هم بررسی می‌شود. نصب هیچ autostart، unit یا
سرویسی نمی‌سازد.

ماژول‌های بالا در `go.mod` پین‌اند؛ `internal/contract/pins.go` با build tag `tools`
فقط برای این وجود دارد که `go mod tidy` قبل از ورود importکننده‌ها آن‌ها را حذف نکند.

**مرز اسناد:** این سند مالک semantics مسیر، خطا، state، pool، probe، CLI و ماتریس
پلتفرم است. `architecture.md` نمای کلی و مرز اجزا را نگه می‌دارد؛ `research.md` snapshot
تحقیق است و به‌روزرسانی نمی‌شود. زمان‌بندی و وضعیت کار فقط در `implementation-plan.md`
است.

**اینترفیس‌های فریزشده** (همه در `internal/contract`؛ هیچ packageی حق ویرایش آن را
ندارد، فقط پیاده‌سازی):

| اینترفیس | پیاده‌ساز | بخش |
| --- | --- | --- |
| `Router` (تصمیم مسیر) | T3 `internal/routing` | §۲.۵ |
| `Dialer` (مسیر مستقیم) | T3 | §۲.۵، §۱.۴ |
| `PoolDialer` (dial با کلاس اثبات) | T4 `internal/pool` | §۲.۱، §۳ |
| `PreviewPoolDialer` (dial فقط‌خواندنی D85) | T4 `internal/pool` | §۲.۱، §۳.۵ |
| `Registry` + `ConnHandle` | T3 `internal/connections` | §۲.۶ |
| `Store` + `State`/`Config`/`Snapshot` | T3/T4 | §۴ |
| `Prober` + `ProbeRequest`/`ProbeResult` | T4 `internal/probes` | §۶ |
| `Fetcher`، `Importer`، `Source`، `Record` | T4 `internal/imports` | §۵ |
| `Failure` + `ErrorKind` + `ExitCodeFor` | مشترک؛ همه | §۳، §۷.۲ |

**قراردادهای باز (عمداً در `internal/contract` نیستند):** API داخلی `internal/engine`
(tagسازی، ساخت کانفیگ، ثبت distro)، پیاده‌سازی `internal/proxy` روی `net/http` و
`go-socks5`، و شکل فریم‌های منوی تعاملی. این‌ها با همین سند سازگارند ولی مالکشان
`T3`/`T5` است.

## ۱. مدل مقصد

### ۱.۱ انواع

```go
type Destination struct {
    Kind   DestKind    // DestDomain | DestIP | DestCIDR
    Host   string      // فقط DestDomain؛ A-label lowercase بدون نقطهٔ انتهایی
    Addr   netip.Addr  // DestIP؛ برای CIDR آدرس شبکه
    Prefix netip.Prefix // فقط DestCIDR
    Port   uint16      // ۰ = ذکر نشده
    TLS    bool        // فقط target probe با scheme صریح tls://؛ مسیر/قانون را تغییر نمی‌دهد
}
```

قانون‌ها (`Rule`) یکی از `RuleDomain`، `RuleDomainSuffix`، `RuleIP`، `RuleCIDR` هستند.
قانون در v1 **هیچ‌گاه پورت ندارد**: یک قانون دامنه همهٔ پورت‌ها را پوشش می‌دهد و
`Rule` هیچ فیلد پورتی ندارد. تفکیک ورودی عمدی است:

- operand مستقیمِ دارای پورت (`example.com:443`، `[2001:db8::1]:443`) رد می‌شود، چون
  کاربر با نوشتن پورت انتظار یک قانون باریک‌تر دارد؛ پذیرش بی‌صدا دامنهٔ قانون را
  گسترده می‌کند.
- ورودی URL یک «مقصد» است، نه یک قانون با دامنهٔ پورت‌دار: پورت آن سرویس مقصد را نام
  می‌برد، پس در یکسان‌سازی قانون **حذف** می‌شود و notice فرمان باید همین را بگوید (§۱.۳).
  برای `import` پورت بخشی از رکورد است.

در هر دو حالت خروجی `Rule` بدون پورت است و تطبیق §۱.۵ هر پورتی را پوشش می‌دهد.

### ۱.۲ خط لولهٔ یکسان‌سازی

تابع واحد: `routing.NormalizeDestination(raw string) (contract.Destination, error)` و
`routing.NormalizeRule(raw string) (contract.Rule, error)`. هیچ مسیر دیگری نباید
hostname را دستکاری کند.

| گام | قاعده |
| --- | --- |
| N1 | `strings.TrimSpace`؛ خالی یا > ۲۰۴۸ بایت → `invalid_destination` |
| N2 | اگر `://` دارد → مسیر URL (§۱.۳) |
| N3 | اگر با `[` شروع شود: `]` را پیدا کن؛ داخل با `normalizeAddr` بررسی می‌شود (باید IPv6 باشد؛ IPv4-mapped پس از unmap به IPv4 نرمال می‌شود)، باقی خالی یا `:port`؛ براکت روی نام → invalid |
| N4 | اگر `/` دارد: `netip.ParsePrefix` موفق → `DestCIDR` (host bits با `.Masked()`؛ IPv4-mapped با unmap و کاهش ۹۶ بیت)؛ ناموفق → invalid |
| N5 | اگر `normalizeAddr` کل ورودی را پذیرفت → `DestIP` |
| N6 | اگر دقیقاً یک `:` دارد: اگر پسوند عددی ۱..۶۵۵۳۵ است، host را جدا کن و پورت را برای نتیجه نگه دار؛ اگر host با `normalizeAddr` معتبر بود → `DestIP` + پورت، وگرنه با همان پورت به N8 برو. اگر پسوند غیرعددی است: اگر بخش قبل از `:` یک برچسب بدون نقطه و با الگوی `^[a-z][a-z0-9+.-]*$` است → `unsupported`، وگرنه invalid (`example.com:https` → invalid). IPv6 بدون براکت در N5 آدرس است، نه host:port |
| N7 | اگر بیش از یک `:` دارد و با براکت نیست: اگر بخش قبل از اولین `:` یک برچسب بدون نقطه و scheme-like است → `unsupported` (مثل `vless:uuid@host:443`)، وگرنه invalid |
| N8 | whitespace/کنترل داخل ورودی → invalid (فقط trim دو سر در N1)؛ `/ @ ? # *` → invalid؛ حداکثر یک نقطهٔ انتهایی حذف؛ `..` یا برچسب خالی → invalid |
| N9 | lowercase؛ `idna.Lookup.ToASCII`؛ خطای IDNA → invalid؛ هر برچسب ۱–۶۳، کل ≤ ۲۵۳ اکتت، فقط `[a-z0-9-]`، بدون `-` در دو سر |
| N10 | `localhost`/`*.localhost` → `ClassLocal` (پیش از PSL)؛ اگر آخرین برچسب تماماً رقم است **و میزبان IP نبود** → invalid (شکل عددی قدیمی) |
| N11 | اگر ≥۲ برچسب دارد و `publicsuffix.PublicSuffix(host)` برابر host است **و `icann=true`** → invalid (public suffix مثل `co.uk`). اگر برابر host است ولی `icann=false` (namespace خصوصی PSL مثل `github.io`، `githubusercontent.com`) → مجاز؛ پوشش زیردامنه‌ها فقط با قانون `domain_suffix` صریح است (D46) |
| N12 | نام تک‌برچسبی: اگر TLD واقعی باشد (`PublicSuffix` با `icann=true` و برابر host، مثل `com`) → invalid؛ وگرنه (`intranet`) → `ClassLAN` |
| N13 | پورت صریح `0` یا خارج از `1..65535` → invalid |

`normalizeAddr(raw)` یک تابع است که N3/N5/N6 همه از آن استفاده می‌کنند: `netip.ParseAddr`،
سپس `.Unmap()`، سپس رد zone و آدرس unspecified (`0.0.0.0`، `::`). هیچ مسیری نباید
`ParseAddr` را جداگانه صدا بزند، وگرنه `0.0.0.0:80` از قاعدهٔ N5 فرار می‌کند.

`NormalizeRule` پس از N6 اگر پورت صریح دید، قانون را رد می‌کند («قانون بدون پورت
است»). همهٔ ارقام IPv4 باید dotted-quad استاندارد باشند: شکل‌های قدیمی (`127.1`،
`2130706433`، `0x7f.1`، `0177.0.0.1`) با قاعدهٔ N10 **invalid** هستند و هرگز به
loopback یا آدرس دیگری تبدیل نمی‌شوند، تا ورودی نتواند از قانون فرار کند. CIDR قبل از
قاعدهٔ کاراکترهای ممنوع بررسی می‌شود، وگرنه `/` آن را رد می‌کرد.

**انتخاب صریح نوع قانون.** `NormalizeRule` فقط استنتاج می‌کند: IP → `RuleIP`، CIDR →
`RuleCIDR`، hostname → `RuleDomain` دقیق؛ هیچ‌گاه suffix استنتاج نمی‌شود. مسیر
پشتیبانی‌شدهٔ ساخت قانون با نوع صریح (از جمله `RuleDomainSuffix`) تابع
`routing.NormalizeRuleAs(kind, raw)` است؛ همان خط لولهٔ یکسان‌سازی را اجرا می‌کند و
ناسازگاری kind با operand یا وجود پورت را رد می‌کند. `*.example.com` همچنان invalid
است و کاربر باید suffix را صریح انتخاب کند. دامنه‌ای که خودش یک entry خصوصی PSL است
(مثل `githubusercontent.com`) operand معتبر قانون exact و suffix است؛ exact فقط همان
میزبان را match می‌کند و فقط `domain_suffix` تمام namespace ارائه‌دهنده را می‌گیرد
(D46).

**operand پیش‌فرض suffix (D88).** افزودن صریح `domain_suffix` در `rules.add`،
`bypass.add` و تبدیل `rules.set-kind` به suffix، operand را پس از normalization از
hostname تایپ‌شده به **دامنهٔ registrable (eTLD+1)** تبدیل می‌کند: مثال‌ها
`developers.googleapis.com` → `googleapis.com`، `api.example.com` → `example.com`،
`a.b.example.co.uk` → `example.co.uk`، `user.github.io` → `github.io` و
`raw.githubusercontent.com` → `githubusercontent.com`؛ استخراج فقط بخش **ICANN**
فهرست Public Suffix را مرز می‌داند و entryهای private را نادیده می‌گیرد. hostی که
خودش ICANN public suffix است یا eTLD+1 ندارد دست‌نخورده می‌ماند/رد می‌شود و hostی که
خودش private PSL entry است و **برابر** ICANN eTLD+1 خود است (مثل
`githubusercontent.com`) همان host می‌ماند؛ entryهای private تودرتو که با ICANN
eTLD+1 خود برابر نیستند (مثل `s3.amazonaws.com` یا `bucket.s3.amazonaws.com`) به
parent ICANN یعنی `amazonaws.com` مشتق می‌شوند مگر `--narrow` بخواهند. operand مشتق‌شده با همان
`NormalizeRuleAs` اعتبارسنجی می‌شود، پاسخ `normalized`/rule همان operand نهایی را
نشان می‌دهد و notice اضافه‌ای ندارد. فیلد additive boolean `narrow_suffix` در
request (CLI `--narrow` روی `rules add`، `bypass add` و `rules set-kind`) این
استخراج را خاموش می‌کند و host تایپ‌شده را نگه می‌دارد؛ منوی ترمینال برای
kind=`domain_suffix` یا تبدیل به suffix همین دو حالت را صریح می‌پرسد (پیش‌فرض
Registrable domain) و action تبدیل tray همان پیش‌فرض eTLD+1 را با
`narrow_suffix` غایب/false می‌فرستد. قانون‌های ذخیره‌شدهٔ قبلی مهاجرت نمی‌شوند و
duplicate check روی operand نهایی است.

**پذیرش پیشنهاد به‌صورت suffix (D34، بازنگری D88).** `proposals.accept` با
`rule_kind=domain_suffix` روی پیشنهاد hostname، operand را از خود hostname به
**دامنهٔ registrable (eTLD+1)** تغییر می‌دهد: `shared.akamai.steamstatic.com` →
`steamstatic.com`، `api.example.com` → `example.com`، `a.b.example.co.uk` →
`example.co.uk`. استخراج با `publicsuffix` و فقط بخش ICANN انجام می‌شود، نه با حذف
شمار ثابتی برچسب؛ entryهای بخش private مرز محسوب نمی‌شوند، پس
`developers.googleapis.com` → `googleapis.com`، `user.github.io` → `github.io` و
`raw.githubusercontent.com` → `githubusercontent.com`. operand مشتق‌شده پیش از مصرف
پیشنهاد با همان `NormalizeRuleAs` بررسی می‌شود و یک درخواست ردشده پیشنهاد را
pending نگه می‌دارد؛ `addRule` پس از آن `ValidateRule`، duplicate check، persist و
sweep معمول را اجرا می‌کند. پاسخ `proposals list` فیلد additive `suffix` را فقط
برای پیشنهاد hostname دارد تا tray operand را در label آیتم نشان دهد؛ این فیلد
مقصد جدیدی به state/log اضافه نمی‌کند (D21).

### ۱.۳ URL → hostname

- فقط `http://` و `https://` (بدون حساسیت به حروف scheme) پذیرفته می‌شوند (`url.Parse` +
  `u.Hostname()`).
- مسیر، query، fragment و userinfo دور ریخته می‌شوند و **ذخیره یا لاگ نمی‌شوند**.
- پورت URL برای قانون **حذف** می‌شود (نه رد)، چون URL یک مقصد است و پورت آن سرویس را
  نام می‌برد، نه دامنهٔ قانون؛ notice فرمان باید این را بگوید. برای `import` پورت بخشی از
  رکورد است. operand مستقیم `host:port` همچنان به‌عنوان قانون رد می‌شود (§۱.۱).
- `vless://`, `vmess://`, `trojan://`, `ss://`, `socks://` در `rules add` →
  `unsupported` با پیام «از import استفاده کن».
- `ftp://`, `file://` و scheme ناشناس → `unsupported` (هیچ fetch یا خواندن فایل).

### ۱.۴ کلاس مقصد و ترتیب اولویت

`ClassSelf > ClassLocal > ClassLAN > ClassBypass > ClassApproved > ClassOther`.
Self/Local/LAN **قبل** از تطبیق قانون محاسبه می‌شوند و هیچ قانون یا bypassی آن‌ها
را بازنویسی نمی‌کند. Bypass پیش از Approved بررسی می‌شود و برنده است، حتی اگر
قانون تأییدشده دقیق‌تر باشد (D64).

| کلاس | تعریف | نتیجه در همهٔ حالت‌های دارای listener |
| --- | --- | --- |
| Self | IP loopback یا نام `.localhost` با پورت یکی از listenerهای خودمان | refuse (`policy_denied`)؛ جلوگیری از loop |
| Local | `127/8`، `::1`، `169.254/16`، `fe80::/10`، multicast، broadcast، `localhost`/`*.localhost` | direct |
| LAN | `10/8`، `172.16/12`، `192.168/16`، `100.64/10`، ULA `fc00::/7`، سایر unicast غیرعمومی، نام تک‌برچسبی | direct |
| Bypass | مقصد عمومی که در فهرست `bypass` match می‌کند | direct (`Reason=bypass_rule`) در targeted و all-proxy؛ در all-direct نیز direct؛ در stopped refuse |
| Approved | مقصد عمومی که قانونی را match می‌کند و bypass نیست | طبق ماتریس §۲.۵ |
| Other | سایر مقصدهای عمومی | طبق ماتریس §۲.۵ |

`0.0.0.0` و `::` به‌عنوان مقصد **invalid** هستند، نه Local: در بسیاری از سیستم‌ها
dial به `0.0.0.0` عملاً loopback است و نباید راه دسترسی به سرویس محلی شود.

**Self پورت listenerهای پیکربندی‌شده را لازم دارد.** router فقط از روی loopback بودن
تصمیم نمی‌گیرد: `routing.Config.SelfPorts` باید پورت‌های listener ترافیک ما (HTTP و
SOCKS) را داشته باشد. loopback روی هر پورت دیگری `ClassLocal` است و مستقیم می‌ماند؛
پس نبودِ یک پورت در این فهرست یعنی «مقصد محلی دیگر»، نه «Self». management در v1 یک
Unix socket است و مقصد TCP نیست؛ اگر در آینده سطحی از management روی TCP بیاید، پورت
آن هم باید در `SelfPorts` باشد. تصمیم Self همیشه `Route=refuse` با
`Reason=self_loop` است و frontend آن را `policy_denied` (HTTP `403` / SOCKS `0x04`)
می‌کند. پیام redacted خطا شامل `self_loop` است و `ConnInfo.Reason` همین را نگه
می‌دارد؛ هر سطحی که جزئیات اتصال یا خطا را نشان می‌دهد (CLI/لاگ/status) باید آن را
حفظ کند. پاسخ روی سیم عمداً فقط `policy_denied` عمومی است و جزئیات مسیر را لو نمی‌دهد.

**حلقه از طریق DNS مستقیم:** مسیر مستقیم hostname را با resolver سیستم حل می‌کند، پس
`NormalizeDestination` به‌تنهایی برای Self کافی نیست. `dialDirect` پس از resolve،
آدرس‌های به‌دست‌آمده را بررسی می‌کند: اگر یکی از آن‌ها loopback باشد و پورت برابر پورت
یکی از listenerهای ما، اتصال با `policy_denied` رد می‌شود (بدون dial). resolve به
loopback/LAN در بقیهٔ موارد مجاز است، چون همان رفتار خود برنامه است؛ اما هرگز نباید
دوباره به listener خودمان برسد. هیچ reverse DNS برای این تصمیم انجام نمی‌شود.

### ۱.۵ تطبیق قانون

- `RuleDomain`: `dst.Host == rule.Host`.
- `RuleDomainSuffix`: `dst.Host == rule.Host` یا `strings.HasSuffix(dst.Host, "."+rule.Host)`؛
  مرز برچسب اجباری است (`badexample.com` با قانون `example.com` match نمی‌شود).
- `RuleIP`: `dst.Kind == DestIP && dst.Addr == rule.Addr` (پس از unmap).
- `RuleCIDR`: `dst.Kind == DestIP && rule.Prefix.Contains(dst.Addr)`.
- hostname هرگز با قانون IP/CIDR مطابقت داده نمی‌شود، چون RouteLatch آن را resolve
  نمی‌کند. reverse DNS و IP مشترک CDN اثبات دامنه نیستند. همین چهار شکل و همین
  تطبیق برای entryهای `bypass` هم استفاده می‌شود.
- اگر هم bypass و هم قانون تأییدشده match کنند، bypass برنده است و `RuleID` در
  Decision خالی می‌ماند؛ `Reason=bypass_rule` و `Class=bypass` گزارش می‌شوند.
  specificity فقط داخل هر فهرست تعیین می‌کند کدام entry گزارش شود.

### ۱.۶ جدول ورودی‌های مرزی

| ورودی | نتیجه | کلاس | قانون پذیرفته؟ |
| --- | --- | --- | --- |
| `API.Example.COM` | `api.example.com` | Other | بله |
| `api.example.com.` | `api.example.com` | Other | بله |
| `api.example.com..` | invalid | — | نه |
| `.example.com` / `api..example.com` | invalid | — | نه |
| `*.example.com` | invalid (suffix صریح انتخاب کن) | — | نه |
| `com` / `co.uk` | invalid (ICANN public suffix) | — | نه |
| `github.io` / `githubusercontent.com` | همان host (namespace خصوصی PSL) | Other | بله؛ exact فقط همان میزبان، suffix صریح همهٔ زیردامنه‌ها (D46) |
| `example` | LAN (نام تک‌برچسبی) | LAN | نه |
| `localhost` / `api.localhost` | Local | Local | نه |
| `[::1]` / `[::1]:443` | `::1` / `::1` با پورت ۴۴۳ | Local | نه |
| `[2001:db8::1]:443` | `2001:db8::1` پورت ۴۴۳ | Other | IP بله |
| `0.0.0.0` / `::` | invalid | — | نه |
| `0.0.0.0:80` / `[::]:80` | invalid (unspecified، حتی با پورت) | — | نه |
| `127.0.0.1` | Local | Local | نه (بی‌اثر و گمراه‌کننده) |
| `127.0.0.1:80` / `192.168.1.10:443` | `DestIP` با پورت | Local / LAN | — |
| `203.0.113.8:443` | `203.0.113.8` با پورت ۴۴۳ | Other | IP بله |
| `127.1`، `2130706433`، `0x7f.1`، `0177.0.0.1` | invalid | — | نه |
| `169.254.1.1` / `fe80::1` | Local (link-local) | Local | نه |
| `fe80::1%eth0` | invalid (zone) | — | نه |
| `fd00::1` / `100.64.0.1` | LAN | LAN | نه |
| `::ffff:192.168.1.1` | `192.168.1.1` | LAN | نه |
| `::ffff:8.8.8.8` | `8.8.8.8` | Other | بله |
| `203.0.113.0/24` | CIDR | — | بله (IP عمومی) |
| `203.0.113.8/33` | invalid | — | نه |
| `2001:db8::/32` | CIDR | — | بله |
| `example.com:443` (به‌عنوان قانون) | قانون رد می‌شود («بدون پورت»)؛ به‌عنوان مقصد معتبر است | — | نه |
| `api.example.com:443` (CONNECT) | `api.example.com` با پورت ۴۴۳ | Other | — |
| `example.com:https` | invalid (پورت غیرعددی) | — | نه |
| `2001:db8::1:443` | IPv6 معتبر `2001:db8::1:443`، بدون پورت؛ برای پورت باید `[...]` بدهید | Other | IP بله |
| `https://user:pass@Example.com:8443/p?q=1#f` | `example.com` (اعتبارنامه دور ریخته) | Other | بله (دامنه) |
| `http://[2001:db8::1]/` | `2001:db8::1` | Other | بله |
| `ftp://example.com` | unsupported | — | نه |
| `vless://uuid@host:443` | unsupported در rules | — | نه |
| `example.com/path` / `example.com?x` | invalid | — | نه |
| فاصله/خالی | invalid | — | نه |
| نام > ۲۵۳ اکتت یا برچسب > ۶۳ | invalid | — | نه |

### ۱.۷ محدودیت «مصرف‌کننده خودش resolve کرد»

اگر کلاینت به‌جای hostname یک IP بفرستد، تصمیم روی همان IP گرفته می‌شود؛ اگر آن IP
در فهرست نباشد، مستقیم می‌رود حتی اگر دامنهٔ اصلی تأییدشده باشد (D10/A02). sniffing
پایهٔ تضمین نیست و با ECH کار نمی‌کند (`E12`). SNI و Host هدر فقط برای عبور به خروجی
حفظ می‌شوند، نه برای مسیر. resolver خروجی و policy آن خارج از کنترل ماست؛ ادعای ما
دربارهٔ «چه hostname‌ای فرستادیم» است، نه «چه IP‌ای در خروجی حل شد».

**استثنای مستند TUN/pilot UDP (D29/D42/§۱۱):** وقتی flow از TUN می‌آید،
TLS/HTTP (TCP) یا QUIC v1/v2/draft29 (UDP، sniff در engine) می‌توانند **هویت
سیاست** را بدهند. در QUIC، دامنهٔ sniff‌شده فقط `PolicyDestination` است و
`DialTarget` همان IP datagram می‌ماند؛ exit دوباره resolve نمی‌کند. این یک
استثنای صریح و محدود به همان flow است، نه تغییر عمومی این بخش: ECH، نسخهٔ
ناشناس و Initial split که تا سقف ۴ datagram/۸KiB/۱۰ms کامل نشود همچنان
IP-only هستند و outer SNI هویت نیست.
برای SOCKS صریح که خودش domain می‌فرستد، `PolicyDestination` و `DialTarget`
هر دو همان domain است و قاعدهٔ قبلی (حفظ hostname تا exit) برقرار می‌ماند.

**DNS سرور خروجی جدا است:** برای بازکردن تونل، hostname خود سرور exit ناچار با resolver
محلی حل می‌شود. این با DNS مقصد پروکسی‌شده یکی نیست؛ ادعای «هیچ DNS محلی» فقط برای
مقصد صادق است و همین محدودیت در A08 گزارش می‌شود.

## ۲. کلاس اثبات handshake و ماتریس مسیر

### ۲.۱ دو کلاس اثبات

| کلاس | معنا | منابع v1 | چه چیزی ثابت می‌شود |
| --- | --- | --- | --- |
| `ProofConfirmed` | reply خود خروجی موفقیت را گزارش کرد (پس از connect، در خروجی سازگار) | SOCKS5/HTTP CONNECT که reply را خودمان parse می‌کنیم (HTTP پس از گیت R-2) | «خروجی موفقیت را گزارش کرد» — assertion خروجی، نه تأیید مستقل |
| `ProofAccepted` | خروجی درخواست را پذیرفت و stream قابل‌استفاده داد؛ پروتکل ack مقصد ندارد | VLESS/Trojan/VMess/Shadowsocks (از جمله REALITY برای VLESS/Trojan) در هستهٔ pin‌شده | فقط «dispatch پذیرفته شد»؛ نه دسترسی مقصد |

**مسیر پیاده‌سازی هر کلاس:** خروجی‌های `socks5`/`http` را adapter کوچک خارج از هسته
dial می‌کند، چون هسته هیچ رویداد مثبتی نمی‌دهد؛ همین adapter کلاس `ProofConfirmed` را
می‌سازد. SOCKS5 با client عمومی موجود (`golang.org/x/net/proxy`، همان ماژول گراف؛
hostname را با ATYP=domain می‌فرستد و فقط بعد از reply موفق برمی‌گردد) و HTTP CONNECT
با handshake کوچک خودمان (کتابخانهٔ آماده‌ای در گراف نیست). VLESS/Trojan/VMess/
Shadowsocks از هستهٔ pin‌شده می‌روند و همیشه `ProofAccepted` می‌گیرند. برای adapter خودمان `Tag` موتور خالی
است و «انتخاب صریح» با `ExitID` بیان می‌شود؛ قاعدهٔ tag صریح و ممنوعیت balancer برای
مسیرهای core-backed است.

شاهد `T1`: `core.Dial` در ۲۲٫۷–۳۳٫۸µs با `err=nil` برمی‌گردد، مقصد ~۵۰۲ms بعد (VLESS)
و ~۱۰۳ms بعد (Trojan) لمس می‌شود؛ با خروجی کاملاً مرده هم `nil` و صفر تماس با مقصد
دیده شد. پس **برگشت Dial هیچ‌گاه `ProofConfirmed` نیست**. برای پروتکل‌های core-backed حتی
«خروجی پذیرفت» قابل مشاهده نیست؛ `ProofAccepted` صادقانه یعنی «هسته درخواست را پذیرفت
و تا این لحظه خطای transport نداده». تصمیم کاربر این کلاس را «خروجی پذیرفت» نامیده
است؛ چون شاهد T1 نشان می‌دهد این پذیرش هم قابل مشاهده نیست، در کد، status و UI فقط
«accepted (unconfirmed)» گفته می‌شود و هرگز به «خروجی وصل شد» یا «مقصد در دسترس است»
بسط داده نمی‌شود.

**هشدار conformance (R-11):** هیچ کلاینتی نمی‌تواند تشخیص دهد سرور SOCKS5/HTTP پیش از
connect reply می‌فرستد یا بعد از آن؛ Xray خودش سرور SOCKS را پیش از dispatch پاسخ
می‌دهد (T1). پس `ProofConfirmed` یعنی «خروجی گفت موفق شد»، نه «ما مستقل تأیید کردیم».
status/log باید همین جمله را بگویند؛ اگر کاربر به خروجی اعتماد ندارد، تنها گزینهٔ امن
حذف رکورد است، نه تغییر برچسب. اگر یک رکورد `socks5` به inbound خود Xray اشاره کند،
adapter همان `0x00` را می‌بیند و `ProofConfirmed` برمی‌گرداند؛ R-11 همین را پوشش
می‌دهد و ادعای «مقصد در دسترس است» ممنوع می‌ماند.

**`PoolDialDeadline` دقیقاً چه چیزی را می‌بندد.** این مقدار bound فراخوانی dial مسدود
است و فقط برای adapter SOCKS5 خودمان یک bound واقعی handshake است: greeting، احراز
هویت و CONNECT باید پیش از برگشت تمام شوند. مسیر core هیچ فاز dial قابل مشاهده‌ای
ندارد؛ `core.Dial` پیش از تماس با خروجی برمی‌گردد، پس این deadline نمی‌تواند یک dial
گیرکردهٔ core را در فاز dial تشخیص دهد. اگر session core بعد از برگشت گیر کند، خطا در
مرحلهٔ تونل به‌صورت `timeout` یا `destination_unconfirmed` دیده می‌شود، نه به‌عنوان
expired dial deadline. `DirectDialDeadline` فقط dial مستقیم را می‌بندد.

### ۲.۲ زمان reply به کلاینت

| وضعیت | HTTP CONNECT | SOCKS5 | توضیح |
| --- | --- | --- | --- |
| `ProofConfirmed` | بعد از reply خروجی `200 Connection established` | بعد از reply خروجی `0x00` | فقط «خروجی موفقیت را گزارش کرد»؛ نه «مقصد در دسترس است» |
| `ProofAccepted` | بعد از برگشت پذیرش dispatch `200` | بعد از پذیرش `0x00` | باید در status/log/diagnostic/docs «accepted، مقصد تأیید نشده» نامیده شود؛ هرگز «مقصد در دسترس است» |
| خطای پیش از reply | `502`/`403`/`504` طبق §۳ | `0x04`/`0x07` طبق §۳ | هیچ `2xx`/`0x00` قبل از خطا نوشته نمی‌شود |
| خطای پس از reply | فقط بستن تونل؛ هیچ متن خطایی داخل تونل | فقط بستن | `T1 C13` |

**CONNECT: تعهد در اولین بایت مقصد است، نه در `200`.** تونل HTTP CONNECT یک پنجرهٔ
بازیابی دارد. `200` پس از dial موفق با proof نوشته می‌شود، چون کلاینت conforming تا دیدن
`2xx` هیچ بایتی نمی‌فرستد (RFC 9110 §9.3.6)؛ منتظرماندن برای بایت مقصد پیش از `200` هر
TLS handshake را deadlock می‌کند و هر اتصال را یک انتظار کامل کند می‌کند. تضمین به جای
زمان `200`، به «تعهد بایت» بسته شده است: تا اولین بایت مقصد، هیچ بایت کلاینت تعهدشده
نیست. frontend بایت‌های کلاینت را تا `ConnectReplayBufferBytes` (۶۴KiB) بافر می‌کند و
هم‌زمان به exit جاری می‌فرستد. اگر آن exit پیش از هر بایت مقصد تونل را ببندد، همان
بایت‌ها به exit دیگری از انتخاب خودکار replay می‌شوند؛ حداکثر `ConnectFailoverExits`
(۳ exit، یعنی ۲ retry) برای هر CONNECT. فقط پاسخ exit موفق به کلاینت می‌رسد، هیچ درخواستی
از دید کلاینت دوبار دیده نمی‌شود، و fallback مستقیم هرگز رخ نمی‌دهد (D11). با رسیدن
اولین بایت مقصد، یا پر شدن buffer (که replay را ناامن می‌کند)، exit جاری commit می‌شود و
teardown معمولی §۳.۳ اعمال می‌شود. این پنجره فقط مسیر pool و فقط HTTP CONNECT است؛
forwarder سادهٔ HTTP هیچ بدنه‌ای replay نمی‌کند و SOCKS5 همچنان یک تلاش دارد. replay
«حداکثر یک‌بار از دید کلاینت» است: exitی که پیش از مرگ بایت‌ها را دریافت کرده ممکن است
آن‌ها را به مقصد رسانده باشد، پس مقصد می‌تواند همان درخواست را دو بار ببیند؛ هیچ پاسخ
exit شکست‌خورده به کلاینت نمی‌رسد.

**pin دستی و failover.** انتخاب دستی (`pool select`) پنجرهٔ failover را خاموش می‌کند: خطای
pin همان‌جا سطحی می‌شود (بستن تونل پس از `200`) و هرگز به exit دیگری منتقل نمی‌شود؛
همان نمونهٔ شکست pre-byte برای همان exit ثبت و cooling می‌شود، ولی انتخاب pin با cooling
عوض نمی‌شود. دلیل محافظه‌کارانه است: pin تصمیم صریح کاربر است و تبدیل بی‌صدای آن به exit
دیگر همان «سوییچ پنهان»ی است که §۲.۵ ممنوع کرده است.

**ثبت exit در registry.** اتصال از لحظهٔ پذیرش با exit جاری (اولین تلاش) در registry
شناخته می‌شود و با هر retry به exit همان تلاش به‌روز می‌شود؛ `SetExit` آخرین مقدار
غیرخالی را نگه می‌دارد. proof فقط در commit (اولین بایت مقصد) ثبت می‌شود. بنابراین
sweep حذف/refresh یک exit می‌تواند تونل زندهٔ همان exit را پیدا و ببندد، حتی پیش از
اولین بایت؛ اگر policy در میانهٔ پنجره عوض شود، dial بعدی با fence قدیمی `canceled`
می‌شود و اتصال بسته می‌شود (§۲.۶).

**این پنجره time-bounded نیست.** هیچ read deadline روی تونل کاربر گذاشته نمی‌شود؛
پنجره با اولین بایت مقصد، پر شدن buffer، پایان بودجهٔ ۳ exit، بستن کلاینت/exit یا
تغییر policy تمام می‌شود. مقصدی که عمداً ساکت می‌ماند، تونل را نامتعهد نگه می‌دارد
(مثل تونل idle) و بایت‌هایی که دقایقی بعد از کلاینت می‌رسند همچنان قابل replay‌اند؛
این محدودیت در R-15 ثبت است. **استثنای D61 هیچ‌کدام از این‌ها را تغییر نمی‌دهد:**
observer پنجره، فقط ۳ بایت اول stream را (که بین چند write تقسیم می‌شود) برای یک
TLS record می‌بیند و اگر مقصد تا `DirectTLSStallWindow` بایتی نفرستد یک candidate
تشخیصی ثبت می‌کند؛ نه deadline می‌گذارد، نه payload کاربر را buffer/replay می‌کند
و نه تونل را می‌بندد.

**چرا «گیت first-byte» قبلی رد شده بود و این یکی نیست.** گیت قبلی منتظر بایت مقصد *پیش از
`200`* می‌ماند و برای کلاینت‌های conforming قابل تحقق نیست؛ این نسخه منتظر همان بایت
*پس از `200`* می‌ماند و در این فاصله بایت‌های کلاینت را بافر/replay می‌کند. هیچ read
deadline روی تونل کاربر گذاشته نمی‌شود؛ انتظار با تعداد exitها بسته می‌شود، نه با یک
تایمر، تا تونل idle (SSH/WebSocket/long-poll) قطع نشود (§۳.۴).

بایت‌های اولیهٔ کلاینت (pipelined CONNECT) در handler خودمان buffer و بعد از reply
replay می‌شوند؛ `goproxy` این بایت‌ها را گم می‌کند و به همین دلیل رد شد.

### ۲.۳ خطاهای مقصد در VLESS/Trojan قابل انتساب نیستند

| علت | Dial | tracked error | مشاهدهٔ caller |
| --- | --- | --- | --- |
| خروجی dead / UUID غلط / tag غایب | nil | هیچ | EOF سریع |
| مقصد refused / NXDOMAIN / FIN / RST | nil | هیچ | EOF (بدون ECONNRESET) |
| خروجی TCP refused | nil | بله، ~۲٫۰s | closed pipe |
| deadline caller | nil | بله | closed pipe |

بنابراین `destination_unconfirmed` یک kind مستقل است و **نباید** به «خروجی خراب» یا «مقصد
refused» تبدیل شود؛ فقط شواهد مثبت (بایت برگشتی) یا خطای transport قابل انتساب است.
تنها استثنای ثبت‌شده نمونهٔ pre-byte یک CONNECT است (§۲.۲): همین kind برای «این exit
تونل را تا بایت اول نگه نداشت» به سلامت همان exit داده می‌شود، بدون هیچ ادعایی دربارهٔ
مقصد یا خرابی دائمی خروجی.

### ۲.۴ وضعیت pool

| وضعیت | تعریف |
| --- | --- |
| `healthy` | حداقل یک رکورد usable با `HealthHealthy` |
| `degraded` | هیچ healthy نیست، ولی حداقل یک رکورد usable با وضعیت `unknown` وجود دارد |
| `empty` | هیچ رکورد usable نیست (همه invalid/unsupported/cooling یا فهرست خالی) |

usable = وضعیت `healthy` یا `unknown` و cooldown منقضی. رکورد cooling تا پایان cooldown
قابل انتخاب نیست، مگر انتخاب دستی صریح. `healthy` ادعای «آخرین شاهد مثبت egress» است:
دو شکست پیاپی بازبینی خودکارِ غیرقابل‌انتساب (TLS/اولین بایت/EOF پیش از بایت) آن را به
`unknown` برمی‌گرداند، نه `cooling`؛ رکورد usable می‌ماند و یک شاهد مثبت بعدی healthy را
برمی‌گرداند (§۵.۳، §۶.۲؛ D57).

**نگهبان دسترس‌پذیری pool (D48؛ گسترش D70).** در `targeted`/`all-proxy` وقتی
usable به صفر می‌رسد **یا healthy صفر می‌ماند**، سرویس یک `since` فقط-حافظه ثبت
می‌کند و کل رکوردهای probeable را با batch cooling-first (شروع چرخشی بین تلاش‌ها)
حداکثر هر ۶۰s probe می‌کند؛ بودجهٔ هر تلاش ۳۰s، timeout هر probe `min(config, 5s)`،
هم‌زمانی از همان healthSem. در مسیر `usable==0` بین chunkها به‌محض usable>0
می‌ایستد (D48 بدون تغییر)؛ در مسیر `healthy==0` تا اولین exit سالم یا پایان بودجه
ادامه می‌دهد. در startup فقط مسیر `usable==0` فوراً تلاش می‌کند؛ مسیر `healthy==0`
هشدار را مسلح و اولین تلاش را حداکثر برای tick بعدی (در cadence ۶۰s) زمان‌بندی
می‌کند تا restart، state سلامت را بی‌دلیل بازنویسی نکند. اگر هیچ target egress
پیکربندی نشده باشد، مسیر `healthy==0` با target ممکن نیست: هشدار با
`retrying=false` و متن «target تنظیم کنید» می‌ماند و rotation عادی ۱۰دقیقه‌ای
به‌جای sweep ۶۰ثانیه‌ای ادامه می‌یابد (بدون probe storm). در `all-direct`/`stopped` هیچ probe، انتخاب یا
هشداری اجرا نمی‌شود.
این حالت mode، قوانین، `PolicyVersion`، listener، engine و اتصال‌های زنده را تغییر
نمی‌دهد. انتخاب خودکار فقط با همان hysteresis و با احترام به پین دستی در سه حالت
تازه می‌شود (`active_exit` پیش از dial بعدی آماده است): گذار recovery از
`usable==0`، خالی‌بودن انتخاب خودکار فعلی (bootstrap)، یا
نامعتبر/غیرقابل‌استفاده‌شدن exit خودکار فعلی؛ گذار `healthy==0` هرگز خودش انتخاب
را عوض نمی‌کند و تیک عادی و پایدار هم انتخاب را تغییر نمی‌دهد. در تمام مدت یک
episode فقط-`healthy` حتی bootstrap/stale هم تا پایان episode به تعویق می‌افتد؛
این عمدی است تا sweep D70 حق انتخاب را نداشته باشد. رکورد sidecar بدون target در sweep
TCP-probe نمی‌شود و اگر هیچ رکوردی probeable نباشد alert بدون retry می‌ماند.
با target، این نگهبان egress-first است و از targetهای startup همان prober استفاده
می‌کند؛ تغییر زندهٔ `probes.targets` تا restart به prober نمی‌رسد و نباید باعث ساخت
probeی شود که engine آن را رد کند (D57).

### ۲.۵ ماتریس تصمیم

ستون «کاربر چه می‌بیند» همان چیزی است که `status`، لاگ و JSON نشان می‌دهند؛ هیچ سلولی
بی‌پاسخ نیست.

| # | حالت | کلاس | pool | مسیر | کاربر چه می‌بیند |
| --- | --- | --- | --- | --- | --- |
| ۱ | هدفمند | Self | هر | refuse | `403` / SOCKS `0x04`، دلیل `self_loop` |
| ۲ | هدفمند | Local | هر | direct | اتصال مستقیم؛ `status` = `local_exception` |
| ۳ | هدفمند | LAN | هر | direct | مستقیم؛ `lan_exception` |
| ۴ | هدفمند | Approved | healthy/degraded | pool | تونل؛ proof class در status/log |
| ۵ | هدفمند | Approved | empty | خطا | `pool_unavailable` قبل از reply؛ هیچ dial مستقیمی رخ نمی‌دهد |
| ۶ | هدفمند | Other | هر | direct | مستقیم؛ `unapproved` |
| ۷ | همه از پروکسی | Self | هر | refuse | `403` / `0x04` |
| ۸ | همه از پروکسی | Local | هر | direct | مستقیم؛ استثنای محلی در `status` و راهنما |
| ۹ | همه از پروکسی | LAN | هر | direct | مستقیم؛ `lan_exception` |
| ۱۰ | همه از پروکسی | Approved/Other | healthy/degraded | pool | تونل؛ اتصال‌های عمومی همیشه از pool |
| ۱۱ | همه از پروکسی | Approved/Other | empty | خطا | `pool_unavailable`؛ مقصد محلی همچنان کار می‌کند |
| ۱۲ | همه مستقیم | Self | هر | refuse | `403` / `0x04` |
| ۱۳ | همه مستقیم | بقیه | هر | direct | مستقیم؛ pool هیچ اثری ندارد و probe خودکار خاموش است |
| ۱۴ | متوقف | — | — | no listener | listener بسته است و engine/workerها متوقف‌اند؛ management socket باقی می‌ماند (`status`/`rules list`/`pool list` پاسخ می‌دهند)، اما `env`/`exec` و `pool tcping` exit `3`؛ اتصال ترافیک در سطح OS رد می‌شود؛ تصمیم مسیری وجود ندارد و خروج از این حالت process جدید می‌خواهد |

> **Bypass (D64):** `ClassBypass` در targeted و all-proxy همیشه `Route=direct` با
> `Reason=bypass_rule` است، حتی اگر یک قانون Approved هم match کند؛ در all-direct
> نیز direct است و در stopped refuse. هیچ dial pool، failover یا fallback مستقیمی
> برای این سلول‌ها انجام نمی‌شود.
>
> **استثنای UDP (D43/D44):** برای UDP غیرDNS، در `udp_mode=on-block` ردیف‌های ۵
> و ۱۱ (pool خالی) و هر شکست pool/exit/pin/payload **block/drop** می‌شوند؛ در
> `on-fallback` همان‌ها به **direct fallback** تبدیل می‌شوند و در `off` UDP از
> ابتدا direct است. TCP همان ردیف‌ها را بدون تغییر نگه می‌دارد. قطع کامل engine
> در `on-block` برای UDP هم fail-closed است؛ در `on-fallback` TUN مسیر direct
> را می‌گیرد. مقصد `bypass` پیش از این محدودیت‌ها direct می‌رود و fallback محسوب
> نمی‌شود؛ UDP خام بدون هویت دامنه فقط با entryهای IP/CIDR مطابقت می‌کند.

قاعدهٔ اضافی: انتخاب دستی خروجی (`pool select`) فقط سلول‌های pool را عوض می‌کند؛ اگر
خروجی انتخاب‌شده خراب باشد خطا می‌دهد و به exit دیگری سوییچ نمی‌کند (بی‌صدا نیست).
این تغییر `PolicyVersion` را بالا می‌برد (برای audit) ولی چون `Route` عوض نمی‌شود هیچ
اتصالی را نمی‌بندد. پین دستی در `status` به شکل `selected_exit` گزارش می‌شود؛ رشتهٔ
خالی یعنی انتخاب خودکار، پس پین دیگر یک حالت پنهان در فایل state نیست. در CONNECT، pin
پنجرهٔ failover پیش از بایت اول را هم خاموش می‌کند (§۲.۲).

`status.pool.active_exit` خروجی‌ای است که مسیر pool همین حالا استفاده می‌کند: پین دستی
اگر `selected_exit` مجموعه باشد، وگرنه انتخاب خودکار فعلی؛ پیش از اولین انتخاب خودکار
خالی است. نگهبان D48 انتخاب خودکار را فقط در گذار recovery، bootstrap (انتخاب خودکار
خالی) یا وقتی exit خودکار فعلی دیگر usable نیست با همان hysteresis تازه می‌کند و پین
دستی را عوض نمی‌کند؛ تیک عادی انتخاب را دست نمی‌زند. هیچ‌کدام از این فیلدها/به‌روزرسانی‌ها به direct fallback یا عبور از
fail-closed اجازه نمی‌دهد؛ ردیف‌های ۵ و ۱۱ جدول بالا در نبود exit قابل استفاده همان
خطای `pool_unavailable` را می‌دهند.

### ۲.۶ تغییر حالت، قانون و bypass: چه چیزی بسته می‌شود

هر تغییر mode/rule/bypass یک `PolicyVersion` جدید می‌سازد و registry باید پیش از
اعلام موفقیت این sweep را کامل کند (D13):

| گذار | بسته می‌شود | نگه داشته می‌شود |
| --- | --- | --- |
| هدفمند → همه از پروکسی | همهٔ اتصال‌های direct به مقصد عمومی (Approved و Other) و همهٔ در حال dial | Local/LAN، Self-refused |
| همه از پروکسی → هدفمند | اتصال‌های pool به مقصد Other؛ اتصال‌های pool به Approved می‌مانند | direct Local/LAN، pool Approved |
| هر حالت → همه مستقیم | همهٔ اتصال‌های pool | اتصال‌های direct |
| همه مستقیم → هدفمند | اتصال‌های direct به مقصد Approved (و dialهای معلق آن‌ها) | Local/LAN و مقصد Other (همچنان direct) |
| همه مستقیم → همه از پروکسی | همهٔ اتصال‌های direct به مقصد عمومی Approved/Other | Local/LAN |
| هر حالت → متوقف | همه، و سرویس خارج می‌شود | — |
| افزودن قانون | اتصال‌های direct همان مقصد | بقیه |
| حذف قانون | اتصال‌های pool همان مقصد | بقیه |
| تبدیل kind قانون (`rules.set-kind`) | اتصال‌هایی که تصمیم مسیرشان با نوع جدید عوض می‌شود (exact→suffix: اتصال‌های direct زیردامنه‌ها؛ suffix→exact: اتصال‌های pool زیردامنه‌ها) | اتصال‌هایی که مسیرشان یکسان می‌ماند (exact→suffix: pool خود میزبان؛ suffix→exact: direct خود میزبان) |
| افزودن entry به bypass | اتصال‌های pool همان مقصد (و dialهای معلق آن‌ها) | Local/LAN، Self-refused و مقصدهای دیگر |
| حذف entry از bypass | اتصال‌های direct همان مقصد | Local/LAN و مقصدهایی که همچنان bypass/Other هستند |
| حذف/unsupported رکورد خروجی | اتصال‌های همان exit | اتصال‌های exitهای دیگر |
| rotate/rerank عادی | هیچ (اتصال زنده drain می‌شود) | همه |

اتصال‌های `unknown`/pending هم بسته می‌شوند: sweep شامل «در حال dial» است، نه فقط
جدول مسیر. warm poolهای HTTP و کانال‌های hijacked CONNECT بخشی از همین registry‌اند؛
تغییر جدول کافی نیست. یک CONNECT در پنجرهٔ pre-byte پس از `SetUpstream` وضعیت
`open` دارد؛ sweep آن را در `Closed` می‌شمارد (نه `PendingCancel`) و تلاش جاری (نه فقط
exit اولیه) را می‌بندد، چون `SetExit` با هر تلاش به‌روز می‌شود.

### ۲.۷ چرخهٔ عمر موتور

- یک `core.Instance` در هر process؛ **restart درون‌process ممنوع** (شاهد: gRPC/XHTTP
  پس از `core.Stop` وضعیت dialer سراسری و ۲→۵ goroutine جا می‌گذارند).
- tag هر exit **پایدار** است (`rl-<recordID>`): یک‌بار با اولین استفاده/افزودن رکورد
  ساخته می‌شود و فقط با تغییر تنظیمات رکورد (DedupeKey جدید) عوض می‌شود. mode/rule
  generation tag تازه نمی‌سازد؛ یک warm transport یک exit سالم می‌تواند برای dial بعدی
  همان exit استفاده شود، چون tag به exit اشاره دارد نه مقصد و frontend ما pool مشترک
  HTTP ندارد (forwarder بایت‌به‌بایت). ساختن tag per version یعنی افزودن/حذف handler
  در هسته به‌ازای هر تغییر، و `RemoveHandler` آن را نمی‌بندد؛ بنابراین T1 (ii) را به
  این شکل ساده‌تر و بدون نشتی پیاده می‌کنیم.
- انتخاب exit در Go است، نه balancer هسته؛ balancer خالی در T1 به default handler (و
  direct) رسید. `PolicyVersion` در هر درخواست dial به‌عنوان fence بررسی می‌شود: نسخهٔ
  قدیمی یا exit حذف/unsupportedشده پیش از هر ارسال رد می‌شود (tag غایب →
  `pool_unavailable`، نسخهٔ کهنه → `canceled`).
- مسیر direct یک dialer مستقل Go از نوع `contract.Dialer` است، نه outbound/tag هسته:
  `net.Dialer` با `DirectDialDeadline` و بررسی loopback/self-port پس از resolve. هیچ dial
  مسیر pool به default handler نمی‌رسد و outbound پیش‌فرض کانفیگ هرگز direct نیست؛
  بنابراین egress مستقیم از سلامت pool و کانفیگ موتور مستقل می‌ماند.
- حالت متوقف engine را می‌بندد و **خروج از حالت متوقف نیازمند process جدید است**؛
  `mode targeted` در حالت متوقف پیام «restart لازم است» می‌دهد. سرویس‌های supervisor
  این را در `T6` مدیریت می‌کنند.
- سوکت‌های warm بازماندهٔ gRPC/XHTTP تا پایان process زنده می‌مانند و در `status` به
  عنوان «transport‌های موتور (خارج از registry)» شمرده می‌شوند. این نقض D13 نیست چون
  هیچ تصمیم مقصدی در آن‌ها نیست (شاهد `spike/xray/FINDINGS.md` §5).
- keep/close در تغییر mode/rule: **keep** = transportهای warm رکوردهای هنوز usable و
  اتصال‌هایی که `Route`شان با نسخهٔ جدید یکی است؛ **close** = هر اتصالی که `Route`ش
  عوض شده، هر dial معلق با نسخهٔ قدیمی (مگر `keep` همان مسیر را تأیید کند)، و همهٔ
  اتصال‌های exit حذف/unsupportedشده.

### ۲.۸ موتور خارجی Xray (D89؛ همیشه خارجی، بدون هستهٔ مسیریابی embedded)

موتور مسیریابی Xray داخل process حذف شده است. RouteLatch سیاست مسیر، انتخاب exit،
probe، listener، registry، proof و fail-closed را نگه می‌دارد و همهٔ
outboundهای Xray-native (VLESS، Trojan، Shadowsocks و VMess) را همیشه به **یک**
process جداگانهٔ `xray` می‌سپارد؛ SOCKS5 همچنان با adapter خود برنامه و hysteria2
با sing-box sidecar سرو می‌شود. برای هر exit یک inbound SOCKS loopback با
username/password تازه و یک rule صریح `inbound→outbound tag` ساخته می‌شود و
خروجی پیش‌فرض/نهایی blackhole است. app هیچ مقصدی را با هستهٔ embedded یا به‌جای
شکست external با direct dial نمی‌کند.

**باینری و نسخه.** مسیر `xray` از `ROUTELATCH_XRAY_EXEC` مطلق (اولویت) یا
`<state>/engines/xray/current/xray` می‌آید؛ هیچ جست‌وجویی در `PATH` نیست و مسیر
نسبی رد می‌شود. باینری باید `YY.MM.BUILD` را گزارش کند و دست‌کم `26.12.22` باشد؛
نسخهٔ semantic یا نامقایسه و نسخهٔ قدیمی‌تر رد می‌شوند. نسخه‌های جدیدتر با همان
سیاست opt-in `updates.auto_install` (D74) نصب می‌شوند. برای هر outbound
VLESS/Trojan/Shadowsocks/VMess، `settings` به‌شکل مسطح Xray `26.12.22` است
(`address`، `port` و در صورت لزوم `id`/`encryption`/`flow`/`password`/`method`/`security`
مستقیم در `settings`)؛ شکل‌های حذف‌شدهٔ تودرتوی `vnext` و `servers` دیگر تولید
نمی‌شوند و پشتیبانی هم‌زمان دو schema وجود ندارد (D90).

**نصب خودکار و retry کران‌دار.** اگر override تنظیم نشده و باینری مدیریت‌شده
غایب باشد، شروع شبکه در mode غیر `stopped` یک تلاش نصب خودکار با همان کانال
تأییدشدهٔ GitHub (`/releases/latest`، asset دقیق platform/engine، digest/اندازه،
استخراج و smoke test) و سقف ۴۵ ثانیه انجام می‌دهد (حتی اگر هنوز رکورد
Xray-native وجود نداشته باشد، چون موتور همیشه خارجی است). فقط وقتی پوشش TUN ممکن
است فعال باشد، پیش از هر دانلود bypass فیزیکی آماده می‌شود؛ اگر این bypass ممکن
نباشد نصب شبکه‌ای انجام نمی‌شود و retry هم مسلح نمی‌شود تا TUN/دسترسی اصلاح و
سرویس restart شود. موفقیت، باینری `current` را برای همین شروع آماده می‌کند. شکست تلاش نصب
(offline/بررسی/دانلود/digest/استخراج/smoke) مسیر Xray-native را در شروع fail-closed
نگه می‌دارد (exitها unavailable/ثبت‌نشده‌اند و `status.engine` علت gate را نشان
می‌دهد) و retry پس‌زمینه را مسلح می‌کند. retry در حافظه و bounded است: حداکثر ۵
شکست شامل تلاش شروع، با تأخیرهای ۱، ۲، ۴ و ۸ دقیقه (پایهٔ ۱ دقیقه، دو برابر تا
سقف ۱۶ دقیقه)؛ پس از پنجمین شکست چیزی زمان‌بندی نمی‌شود. نبودن installer یا ریشهٔ
غیرنوشتنی نیز همان fail-closed را نگه می‌دارد ولی چون خودکار قابل‌رفع نیست چیزی
زمان‌بندی نمی‌کند. خطا در ردیف update action
نمایش داده می‌شود. نصب موفق پس‌زمینه فقط فایل را نصب و نیاز به restart را اعلام
می‌کند؛ هیچ engine خودکار restart نمی‌شود و تا restart همان وضعیت fail-closed
می‌ماند.

**handoff و شکست.** proof dial همان `ProofAccepted` است: موفقیت handoff محلی
app→process فقط پذیرش hop و احراز SOCKS محلی را نشان می‌دهد، نه برقراری مقصد یا
سلامت exit. خطای start/Sync، نبود handoff یا مرگ process، exitهای Xray-native را
با دلیل گذرای `external_unavailable` کنار می‌گذارد؛ همان رکوردها بارگذاری‌شده
می‌مانند، در `pool list`/`status`/`doctor` موقتاً unavailable دیده می‌شوند و پس از
restart بدون import دوباره سرو می‌شوند. این verdict فقط view است و state را
بازنویسی نمی‌کند؛ `pool add/refresh/restore` فقط add/remove همان exitهای متأثر را
رد می‌کند و بقیهٔ تغییر را commit می‌کند. هیچ fallback به هستهٔ داخلی یا direct
وجود ندارد. `status.engine` همیشه `mode=external` است (شکل در §۷.۱) و
available/healthy، نسخه، `failure=gate|runtime` و reason را نشان می‌دهد.

**TCP، UDP، TUN و DNS.** موتور خارجی هر سه مسیر TCP، UDP (همان مدل سه‌حالتی
`udp_mode`) و DNS-through-pool را پشتیبانی می‌کند؛ handlerهای UDP از همان
handoff SOCKS کنترل‌شده استفاده می‌کنند و هیچ مسیر UDP ویژه یا fallback داخلی
وجود ندارد. با پوشش TUN، `tun on` پیش از enable پوشش runtime خارجی را با config
بازتولیدشده و `streamSettings.sockopt.interface` فیزیکی جایگزین می‌کند؛ process
جدید پیش از توقف قبلی start/Sync می‌شود تا شکست bind/restart runtime سالم قبلی را
نزدند و پوشش fail-closed با دلیل `external_loop_risk` بماند. `tun off` پس از
اثبات خاموش‌شدن پوشش، همان bind را حذف و process را دوباره جایگزین می‌کند؛ شکست
پاک‌کردن bind فقط warning است چون پوشش قبلاً خاموش است و bind باقی‌مانده به interface
فیزیکی امن است. در حالت external، `tun.enable` پیش از هر تغییر route/relay با
`external_loop_risk` رد می‌شود اگر runtime نتواند bind فیزیکی را اعمال کند. DNS
مستقل از mode عمل می‌کند و با TUN روشن از pool پشتیبانی می‌شود (§۱۲).

## ۳. تاکسونومی خطا

### ۳.۱ kindها

`contract.ErrorKind` فقط این مجموعه است؛ هر خطا باید یکی را انتخاب کند و `path`
(`direct`/`pool`/`local`) را بگوید.

| kind | path | معنا |
| --- | --- | --- |
| `invalid_destination` | local | نرمال‌سازی/پورت نامعتبر |
| `unsupported` | local | BIND؛ UDP فقط وقتی `udp_mode=off`/مسیر UDP فعال نیست؛ ATYP ناشناس، transport حذف‌شده، عملیات خارج v1 |
| `policy_denied` | local | loop به خودمان، مقصد مدیریت، ممنوعیت محلی |
| `stopped` | local | سرویس listener ندارد |
| `pool_unavailable` | pool | exit سالم/tag پیش از هر ارسال وجود ندارد (D11) |
| `exit_unreachable` | pool | transport خروجی شکست (TCP/TLS/pin/tracked error) |
| `handshake_rejected` | pool | خروجی صریحاً درخواست/اعتبارنامه را رد کرد |
| `destination_refused` | pool | exit با `ProofConfirmed` گفت مقصد refused شد |
| `destination_unconfirmed` | pool | پذیرش شد، سپس EOF/سکوت بدون خطای transport |
| `timeout` | هر دو | deadline تمام شد |
| `canceled` | هر دو | ما لغو کردیم (کلاینت رفت، mode/stop/shutdown) |
| `connect_refused` | direct | مستقیم refused |
| `dns_failure` | direct | resolver محلی شکست خورد |
| `tls_failure` | direct | handshake/verification مستقیم یا probe |
| `source_fetch` | local | fetch/parse منبع شکست؛ pool قبلی حفظ می‌شود |
| `import_invalid` | local | رکورد در validate/sanitize رد شد |
| `state_corrupt` | local | فایل خوانده/مهاجرت نشد؛ fail closed |
| `state_locked` | local | writer دیگر مالک lock است |
| `peer_rejected` | local | SO_PEERCRED پذیرفته نشد |
| `not_found` | local | شیء نام‌برده‌شده (قانون، exit، منبع یا پیشنهاد) وجود ندارد؛ فقط نتیجهٔ فرمان، هرگز نتیجهٔ ترافیک |
| `external_tool_failed` | local | ابزار خارجی دسکتاپ/سرویس (`gsettings`، `kwriteconfig`/`kreadconfig`، `systemctl`) شکست خورد؛ هیچ نتیجه‌ای دربارهٔ اعمال/restore فرض نمی‌شود |
| `internal` | local | نقص نرم‌افزار؛ هرگز مبنای پیشنهاد نیست |

**پس از dial موفق و پیش از اولین بایت پاسخ.** اگر یک pool dial با proof
(`confirmed`/`accepted`) برگردد و سپس پیش از رسیدن اولین بایت پاسخ، **بدون خطای
transport قابل انتساب** شکست بخورد، kind همان `destination_unconfirmed` است؛ kind
جدیدی وجود ندارد. engine این حالت را از EOF/سکوت بدون tracked error می‌سازد و forwarder
HTTP نیز برای خطای stream بدون kind همین fallback را ثبت می‌کند. اگر tracked error،
timeout یا لغو وجود داشته باشد، kind خودش (`exit_unreachable`/`timeout`/`canceled`)
حفظ می‌شود و به unconfirmed تبدیل نمی‌شود. نگاشت §۳.۲ عوض نمی‌شود: تونلی که reply
گرفته است فقط بسته می‌شود؛ forwarder که هنوز پاسخی به کلاینت نداده، status خانوادهٔ
پیش از reply را می‌نویسد (`502`، یا `504` برای timeout).

**پنجرهٔ pre-byte در CONNECT.** در همین حالت، CONNECT یک تفاوت رویدادی دارد: پیش از
اولین بایت مقصد می‌توان همان بایت‌های کلاینت را به exit دیگری replay کرد (§۲.۲). kind
همچنان `destination_unconfirmed` است و هیچ ادعایی دربارهٔ مقصد نمی‌سازد، اما این نمونه
به‌عنوان «این exit تونل را تا بایت اول نگه نداشت» در سلامت همان exit ثبت و cooling
می‌کند؛ استثنای ثبت‌شده در §۶.۲ (مقصدی که خودش پیش از بایت اول می‌بندد) هم همین اثر
را دارد. اگر هر سه تلاش شکست بخورد، پاسخ دوم/صفحهٔ خطا نوشته نمی‌شود؛ فقط تونل بسته
می‌شود و هر تلاش جداگانه ثبت شده است.

### ۳.۲ نگاشت HTTP و SOCKS5

| kind | HTTP پیش از reply | SOCKS5 پیش از reply | پس از reply |
| --- | --- | --- | --- |
| `invalid_destination` | `400` | `0x04` | — |
| `unsupported` | `405`/`501` | `0x07` (BIND؛ UDP فقط off/مسیر غیرفعال) یا `0x08` (ATYP) | — |
| `policy_denied` | `403` | `0x04` | — |
| `stopped` | `503` (best-effort) | — (listener نیست) | بستن |
| `pool_unavailable` | `502` | `0x04` | — |
| `exit_unreachable` | `502` | `0x04` | — |
| `handshake_rejected` | `502` | `0x04` | — |
| `destination_refused` | `502` | `0x04` (کد `0x05` فقط از refused واقعی لایهٔ مستقیم) | — |
| `destination_unconfirmed` | `502` فقط در forwarder پس از dial موفق و پیش از اولین بایت پاسخ؛ در CONNECT پیش از اولین بایت، پس از تلاش‌های bounded فقط بستن (۲۰۰ قبلاً رفته) | — | بستن؛ ثبت kind و cooling برای exit تلاش‌شده |
| `timeout` | `504` | `0x04` | بستن |
| `canceled` | `502` best-effort یا بدون reply | بدون reply | بستن |
| `connect_refused` | `502` | `0x05` | — |
| `dns_failure` | `502` | `0x04` | — |
| `tls_failure` | فقط در probe/فرمان‌ها | — | — |
| `source_fetch`، `import_invalid`، `state_corrupt`، `state_locked`، `peer_rejected`، `internal` | `500` با پیام redacted | `0x04` | — |
| `not_found`، `external_tool_failed` | `500` (فقط fallback؛ این kindها در ترافیک ساخته نمی‌شوند) | `0x04` | — |

**محدودیت ثبت‌شده (R-1):** `go-socks5 v0.1.4` کد reply را با substring از متن خطا
انتخاب می‌کند (`0x03` برای «network is unreachable»، `0x05` برای «refused»، بقیه
`0x04`) و `0x01`/`0x02` تولید نمی‌کند. قرارداد **کد سیم را** ثابت می‌کند: pool خانواده
`0x04`، direct refused `0x05`، BIND (و UDP فقط در حالت off/مسیر غیرفعال) `0x07`، ATYP ناشناس `0x08`. برای رسیدن به
`0x05` متن خطا دستکاری نمی‌شود؛ فقط خطای واقعی refused از خود لایه می‌آید. تست‌های T3
همین کدها را assert می‌کنند، نه معنا را.

### ۳.۳ خط زمانی reply

1. تصمیم گرفته شد؛ اتصال در registry با `PolicyVersion` ثبت شد (اگر version قدیمی
   باشد `canceled`).
2. dial (direct یا pool adapter) با deadline مربوطه؛ مسیر core فاز dial قابل مشاهده ندارد
   و deadline آن در §۲.۱ توضیح داده شده است.
3. پیش از هر بایت reply: خطا → نگاشت جدول §۳.۲، سپس بستن.
4. `ProofConfirmed`/`ProofAccepted` → نوشتن `2xx`/`0x00` → replay بایت‌های buffered →
   copy دوطرفه. در pool CONNECT، بین `200` و اولین بایت مقصد یک پنجرهٔ replay هست:
   بایت‌های کلاینت buffer و به exit جاری فرستاده می‌شوند؛ مرگ pre-byte → تلاش بعدی
   (حداکثر ۳ exit) با همان بایت‌ها؛ اولین بایت مقصد یا پر شدن buffer → commit (ثبت
   exit/proof در registry) و copy عادی؛ پایان بودجه → بستن بدون reply دوم.
5. خطا پس از commit/reply: هیچ reply دوم؛ `Close` روی هر دو سوکت و ثبت kind. کلاینت EOF
   می‌بیند، نه صفحهٔ خطا.

### ۳.۴ اعداد و آستانه‌ها

| مورد | مقدار | مبنا |
| --- | --- | --- |
| `PoolDialDeadline` | ۱۰s | فقط handshake مسدود adapter SOCKS5؛ مسیر core فاز dial قابل مشاهده ندارد (§۲.۱) |
| `ConnectFailoverExits` | ۳ (۲ retry) | سقف تلاش exit در یک CONNECT پیش از اولین بایت مقصد؛ تصمیم مهندسی برای شواهد ۴۰–۵۰٪ خرابی exit |
| `ConnectReplayBufferBytes` | ۶۴KiB | سقف بایت‌های کلاینت برای replay؛ رسیدن به سقف پنجره را می‌بندد و exit جاری را commit می‌کند |
| `DirectDialDeadline` | ۱۰s | dial مستقیم |
| `DirectTLSStallWindow` | ۱۰s | فقط مشاهدهٔ D61 برای تونل direct هاست‌نامهٔ HTTPS؛ بدون read/write deadline، بدون بستن یا buffer کردن تونل |
| `DiagnosticProbeAttempts` / `DiagnosticProbeRetryDelay` | ۳ دور / ۱s | سقف retry خودکار probe مستقل برای job تشخیصی triggerشده (D81) |
| `ObservedFailureCoalesce` / `ObservedFailureWindow` / `ObservedFailureThreshold` | ۵s / ۱۰ دقیقه / ۲ | تبدیل timeoutهای تکراری مشاهده‌شده به evidence `observed_direct_timeout` (D81) |
| `ObservedFailureMaxEntries` | ۶۴ | سقف حافظهٔ ledger مشاهده‌ها (D81؛ D21) |
| `ProbeTimeout` | ۲۰s | dial از exit ≤۱۰s + انتظار اولین بایت ≤۸s |
| `ProbeFirstByte` | ۸s | فقط برای egress probe |
| بستن سمت ما (`LocalCloseDeadline`) | **p99 ≤ ۵۰ms** | اندازه‌گیری ۲٫۴–۳٫۰ms |
| لغو dial معلق | **p99 ≤ ۵۰ms** | ۲٫۳۴–۲٫۸۰ms |
| مشاهدهٔ مقصد از سمت exit، سیاست پیش‌فرض | **≤ ۱٫۵s** (اطلاعاتی) | ۱٫۰۰۱–۱٫۰۰۳s |
| مشاهدهٔ مقصد، سیاست سریع exit | **≤ ۲۰ms** (bound آزمون، اطلاعاتی) | ۲٫۴۶–۳٫۰۷ms |
| نبود اتصال/goroutine باقی‌مانده از مسیر VLESS/RAW | baseline | `spike/xray/FINDINGS.md` §4 |
| نبود درخواست جدید با version قدیمی پس از sweep | صفر | counter در T3 |

دو ردیف «اطلاعاتی» **تضمین ما نیستند**: سیاست ~۱s خروجی عمومی (`uplinkOnly/downlinkOnly`)
خارج از کنترل ماست. تضمین ما بستن فوری سمت خودمان و لغو dial است؛ مشاهدهٔ سمت مقصد به
سیاست exit بستگی دارد و در `status`/docs همین‌طور گفته می‌شود.

**هیچ read deadline روی تونل کاربر گذاشته نمی‌شود.** `ProbeFirstByte` فقط به probe
خروجی تعلق دارد؛ اتصال idle (SSH، WebSocket، long-poll) با ۱۵ یا ۸ ثانیه قطع نمی‌شود.
پنجرهٔ pre-byte CONNECT هم تایمر ندارد: انتظار برای بایت مقصد با تعداد exit (۳) و
سقف buffer بسته می‌شود، نه با یک deadline، چون کلاینتی که هنوز بایتی نفرستاده ممکن
است یک تونل idle باز کرده باشد؛ مقصدی که ساکت می‌ماند نامتعهد می‌ماند تا یکی از
رویدادهای پایان پنجره رخ دهد (§۲.۲، R-15). `~۵۰۲ms/۱۰۳ms` فقط برای انتخاب آستانهٔ
probe استفاده شد.

### ۳.۵ اهلیت پیشنهاد تشخیصی (D09)

| شاهد | مجاز به ساخت پیشنهاد؟ |
| --- | --- |
| `connect_refused` روی direct | بله |
| `timeout` روی direct (dial) | بله |
| `timeout` در handshake TLS روی direct، پس از TCP موفق | بله — وقتی probe مستقل TLS همین سکوت را بازتولید کند (D61) |
| `timeout`های تکراری مشاهده‌شده (dial یا TLS stall) که probe‌های مستقل بازتولید نکردند | بله — evidence با kind `observed_direct_timeout`، `probe_kind` خالی و `outcome=timeout` (D81؛ نه شاهد probe) |
| `dns_failure` روی direct | بله |
| مقصدی که دقیقاً با `server` یکی از رکوردهای pool برابر است | نه — `pool_endpoint` (D65) |
| مقصدی که کاربر پیشنهادش را همیشگی رد کرده (D92) | نه — `permanently_rejected`؛ مسیر خودکار پیش از صف/پروب رد می‌شود و `diagnose` دستی probe را گزارش ولی پیشنهاد نمی‌سازد؛ `unroute` ردشده نیز SuggestUnroute نمی‌شود |
| مقصد IP-literal در مسیر خودکار (IPv4/IPv6، هر پورت) | نه — `ip_literal` (D79)؛ فقط `diagnose`/`recheck` دستی |
| هر خطای pool (همهٔ kindهای pool) | نه |
| `tls_failure` (alert/گواهی/handshake نامعتبر یا ردشده) | نه |
| `tls_blocked` خام (پیش از تأیید pool) یا TLS timeout/EOF/reset بدون تأیید pool-confirmed D86 | نه — D86 فقط پس از تأیید `pool_http` accessible شاهد می‌سازد؛ alert/گواهی/پروتکل/نسخه/record نامعتبر همچنان `tls_failure` و غیرشاهدند |
| HTTP status ۴۰۳/۴۵۱ از probe مستقل HTTP مستقیم (D85؛ فقط دامنه:443، targeted، ClassOther، diagnostics فعال؛ پس از زنجیرهٔ redirect مجاز D93 تا ۳ hop) | بله — فقط وقتی probe مستقل HTTP مستقیم با TLS معتبر status نهایی ۴۰۳/۴۵۱ را ببیند و probe دوم از مسیر pool زنجیرهٔ همان redirect را تا status نهایی HTTP غیر۴۰۳/۴۵۱ دنبال کند؛ evidence `direct_http_forbidden` با `http_status` برای دامنهٔ اولیه |
| وقفهٔ transport در handshake TLS مستقیم پس از TCP موفق — timeout، EOF، reset یا premature close — در probe مستقیم (D86؛ فقط دامنه:443، targeted، ClassOther، diagnostics فعال) | بله — فقط وقتی probe مستقیم `outcome=tls_blocked` بدهد و probe دوم فقط‌خواندنی از pool با TLS کامل و HTTP غیر۴۰۳/۴۵۱ (حتی 404) «قابل‌دسترس» باشد؛ evidence `direct_tls_blocked` با `outcome=tls_blocked` و `probe_kind=direct_http` (خودکار) یا `direct_tls` (دستی)؛ pool ۴۰۳/۴۵۱/خطا شاهد نیست |
| هر HTTP status دیگر (۴۰۱/۴۲۹/۵۰۳…)، CAPTCHA، rate-limit، بدنه، پاسخ pool ۴۰۳/۴۵۱ و خطای pool/TLS/timeout/transport | نه — status غیر۴۰۳/۴۵۱ یا خطا شاهد نیست؛ forwarder برای HTTP ساده هنوز بایت‌به‌بایت عبور می‌دهد و status را شاهد نمی‌کند |
| `canceled`، تغییر mode، `stopped`، EOF عادی | نه |
| `internal`، و هر kind محلی/عملیاتی (`invalid_destination`، `policy_denied`، `source_fetch`، `import_invalid`، `state_*`، `peer_rejected`) | نه |

پیشنهاد probe-based فقط از `ProbeResult.Eligible == true` یا مسیر pool-confirmed
D86 ساخته می‌شود؛ evidence مشاهده‌ای D81 مسیر جداگانه‌ای دارد (timeout تکراری
واجد شرایط + probe مستقل clean) و `probe_kind` خالی می‌گذارد تا خود را probe جا نزند؛
evidence HTTP D85 نیز probe-based است (`probe_kind=direct_http`،
`outcome=forbidden`، `http_status=403|451`) و فقط پس از تأیید جداگانهٔ probe از pool
ثبت می‌شود؛ evidence D86 (`direct_tls_blocked`، `outcome=tls_blocked`،
`probe_kind=direct_http|direct_tls`، `http_status=0`) نیز فقط پس از تأیید pool ثبت
می‌شود و probe خام `tls_blocked` Eligible نیست. همهٔ پیشنهادها فقط در حافظهٔ registry
سرویس زنده می‌مانند؛ پرچم `Eligible` در `prober` از همین جدول محاسبه می‌شود. پذیرش یک پیشنهاد
`route` یک `Rule` با `Origin=user` می‌سازد و پذیرش یک پیشنهاد `unroute` همان قانون
نام‌برده‌شده را پس از تأیید صریح حذف می‌کند؛ هیچ‌کدام بدون تصمیم کاربر رخ نمی‌دهد.
مسیر خودکار همچنین مقصد `DestIP` را پیش از صف/پروب با `reason=ip_literal` رد
می‌کند (D79)؛ `diagnose` دستی روی `ip:port` و `proposals recheck` پیشنهاد IP
موجود همچنان از مسیر دستی probe و evidence می‌سازند.

**رد همیشگی پیشنهاد (D92).** علاوه بر Reject موقتِ حافظه‌ای، کاربر می‌تواند یک
پیشنهاد `route` یا `unroute` را همیشگی رد کند (`proposals reject --permanent`،
`Reject forever` در menu/tray/notification). سرویس پیش از حذف pending یک رکورد
`contract.RejectedProposal{id,kind,rule_id?,destination,rejected_at,note?}` در
فهرست صریح `state.json.rejected_proposals` (و backup) می‌نویسد؛ این تنها استثنای
D21 برای داده‌های پیشنهادی است و schema additive/omitempty می‌ماند. کلید route
همان `StableID(destination)` مستقل از پورت است و کلید unroute
`StableUnrouteID(ruleID)` است؛ rejectionهای unroute وقتی قانونشان دیگر وجود ندارد
خودکار prune می‌شوند (RuleID هرگز reuse نمی‌شود). eligibility خودکار پیش از
هر probe/queue با `reason=permanently_rejected` رد می‌کند و `diagnose` دستی
attempts واقعی را با همان reason، `eligible=false` و بدون `proposal_id`
برمی‌گرداند؛ Registry نیز `Upsert`/`SuggestUnroute` را برای چنین کلیدهایی رد
می‌کند. `proposals list` فهرست `rejected_permanently` را additive و جدا برمی‌گرداند
و نمایش آن redaction مقصد pool endpoint (D65) و hintهای IP (D78) را حفظ می‌کند.
`proposals un-reject <id>` فقط همان رکورد صریح را حذف می‌کند؛ `clear`/`clear_all`
به آن دست نمی‌زنند، و log/status هیچ مقصد یا ID مشتق از مقصد را منتشر نمی‌کنند.

**آدرس exitهای pool پیشنهاد نمی‌شوند (D65/D77).** اگر `Destination` دقیقاً با
`server` یکی از رکوردهای pool برابر باشد — دامنه case-insensitive، IP پس از
unmapping، بدون resolve و مستقل از پورت — eligibility آن را با `pool_endpoint` رد
می‌کند. مسیر خودکار هیچ probe یا کاندیدی نمی‌سازد و `diagnose` دستی نتیجهٔ probe را
برمی‌گرداند ولی `eligible=false`، `reason=pool_endpoint` و بدون `proposal_id`
است. فقط `server` مقایسه می‌شود: `SNI`/`Host`/`VerifyPeerCertByName` ممکن است
دامنهٔ استتار یا مشترک باشند و مقصد واقعی را پنهان نکنند. `proposals.accept` روی
پیشنهادِ stale‌ای که مقصدش بعداً pool endpoint شده با `policy_denied` رد می‌شود.
همین refusal برای پذیرش `domain_suffix` نیز اعمال می‌شود اگر operand مشتق‌شده
(eTLD+1) یکی از `server`های pool را پوشش دهد؛ پذیرش exact همان پیشنهاد باز
می‌ماند.

نمای چنین پیشنهاد stale‌ای redacted است (D77): در `proposals list`/`recheck` و
خطاها، `destination` با همان kind اصلی و برچسب ثابت `pool exit (address hidden)`
جایگزین می‌شود، آدرس/پورت و suffix مشتق‌شده هرگز emit نمی‌شوند و فیلد additive
`destination_redacted=true` ست می‌شود. Accept و accept-as-suffix برای آن بسته‌اند؛
reject/clear باز می‌مانند و `proposals recheck` طبق D65 مجاز است ولی
`eligible=false`، `reason=pool_endpoint` و بدون evidence برمی‌گردد. یک پیشنهاد
`unroute` چون پذیرشش فقط قانون را حذف می‌کند قابل‌پذیرش می‌ماند. خطاهای
usage/وضعیت پیش از این گارد حفظ می‌شوند: فقط پیشنهاد pending مشمول refusal است و
پیشنهاد expired/accepted/rejected همچنان خطای وضعیت خودش را می‌دهد. این محدودیت
view است و routing، health، retention و D21 را تغییر نمی‌دهد.

**برچسب DNS برای پیشنهاد IP (D78).** نمای پیشنهاد IP-literal غیر-redacted فیلدهای
additive `destination_hint` (نام دامنهٔ مشاهده‌شده) و `destination_ip_only`
(هیچ hint زنده‌ای نیست) را می‌گیرد؛ این‌ها فقط display هستند، در eligibility،
evidence، status، state، backup یا retention وارد نمی‌شوند و برای پیشنهاد
redacted pool exit، دامنه یا CIDR ست نمی‌شوند. `proposals list` و پاسخ `recheck`
hintها را از `contract.TunDNSHintSource` (وقتی runtime این قابلیت را داشته باشد)
با timeout تقریباً ۳۰۰ms مشتق از context می‌خوانند؛ خطا/نبود قابلیت/گذشت زمان
 نتیجه را بدون hint و بی‌اثر می‌گذارد. نمایش انسانی در §۷.۳ و §۷.۱ قرارداد
دارد؛ Accept همچنان قانون IP ذخیره‌شده می‌سازد و hint هیچ‌جا persist نمی‌شود.
مشاهدهٔ hint در TUN (§۱۰.۹) passive روی plain DNS موجود است و مسیر DNS، D15/D31،
سیاست targeted/pool و canary سابقهٔ مقصد D21 را تغییر نمی‌دهد.

**رد پیشنهاد خودکار IP-literal (D79).** مسیر خودکار تشخیص (`Evaluate`/`Submit`
و worker) مقصد `DestIP` را — IPv4 یا IPv6، هر پورت — پیش از صف/پروب با
`reason=ip_literal` رد می‌کند تا از آدرس مشترک/چرخشی بدون هویت دامنه پیشنهاد
مبهم ساخته نشود؛ گارد `pool_endpoint` (D65) اولویت دارد و پیشنهاد خودکار
دامنه‌ها بدون تغییر است. `diagnose` دستی روی `ip:port` و `proposals recheck`
پیشنهاد IP موجود همچنان کار می‌کنند و برچسب‌های D78 فقط برای همان پیشنهادهای IP
دستی/موجود در دسترس‌اند. این تغییر پیشنهادهای IP موجود در حافظه را تغییر نمی‌دهد
(با restart سرویس از بین می‌روند)؛ routing، پذیرش، retention، D21 و کلید config
بدون تغییرند.

**پیشنهاد از HTTP ۴۰۳/۴۵۱ مستقیم با تأیید pool (D85).** در `targeted` با
diagnostics فعال، اتصال direct به دامنهٔ ClassOther تأییدنشده روی پورت ۴۴۳ که با
TLS record شروع شود یک trigger مشاهده‌ای است (مانند D61، اما فوری نه با انتظار سکوت).
job خودکار ابتدا `ProbeDirectHTTP` را اجرا می‌کند: TCP سپس TLS با SNI و اعتبارسنجی
کامل، سپس درخواست ثابت و حداقلی `GET /` (یا مسیر Location در hopهای redirect) با
User-Agent ثابت و `Connection: close` بدون cookie/auth/query/body و با دنبال‌کردن
حداکثر سه redirect مجاز طبق D93؛ status خط آخر خوانده و اتصال بسته می‌شود و هیچ بایت
کاربر replay یا ارسال نمی‌شود. `outcome=forbidden` فقط برای status نهایی ۴۰۳/۴۵۱
ممکن است و `Eligible=true` فقط همان است؛ status دیگر، `tls_failure`، timeout/refused/
DNS/canceled/EOF، زنجیرهٔ redirect نامعتبر/غیرمجاز/loop/بیش از سقف (`unconfirmed`) و
هر خطای transport شاهد نیست. همان مشاهدهٔ اول کافی است و job
خودکار retry سه‌دوره‌ای D81 ندارد. سپس فقط در صورت ۴۰۳/۴۵۱ مستقیم،
`ProbePoolHTTP` با همان درخواست از مسیر pool و انتخاب exit فعلی (auto/pinned طبق
همان selector/fence، بدون `Exit` اجباری و بدون تغییر selection/health/ranking/cooldown
یا cooling) اجرا می‌شود. این تأیید از مسیر فقط‌خواندنی `PreviewPoolDialer` است:
`Selector.Current`، `switchedAt`، hook تغییر انتخاب، pin و health/ranking دست‌نخورده
می‌مانند و تغییر `PolicyVersion` در میانهٔ dial اتصال کهنه را می‌بندد؛ اتصال preview پس
از dial نیز در هر read/write همان `PolicyVersion` را fence می‌کند و jobهای
mode/rule/bypass/restore با cancel شدن context اتصال را می‌بندند. دیگر bumpهای
`PolicyVersion` که job را cancel نمی‌کنند (مثل pool select/remove source/import
rollback) فقط در I/O بعدی fence و در بازبینی نهایی/ثبت شاهد discard می‌شوند؛
پس ممکن است خواندن/نوشتن در حال انتظار تا پاسخ یا `ProbeTimeout` تمام شود ولی هیچ
شاهد/پیشنهاد stale ثبت نمی‌شود. dialer بدون این مسیر fail-closed است. خروجی `direct_http` غیر۴۰۳/۴۵۱ `success` و خروجی
`pool_http` با TLS کامل و پاسخ HTTP غیر۴۰۳/۴۵۱ `accessible` است (status در
`http_status`). ۴۰۳/۴۵۱ از pool یا خطای pool/TLS/timeout/transport نتیجه‌ای نمی‌سازد.
`ProbeDirectHTTP`/`ProbePoolHTTP` در صف/هم‌زمانی diagnostic (یک worker) و cooldown
مقصد bounded هستند (ورودی‌های cooldown منقضی prune و سقف ثابت دارند)؛ job و cooldown آن با کلید مجزای HTTP از jobهای failure
D61/D81 جدا است تا trigger فوری TLS مسیر بازتولید `direct_tls` یا ledger
مشاهده‌ها/`cleanAt` را سرکوب نکند و خودش هم در آن ledger نوشته نکند. این cooldown
خودکار مانع `diagnose`/`recheck` دستی نمی‌شود و درخواست دستی job خودکار همان مقصد
را لغو/کنار می‌گذارد. disable کار
خودکار را لغو می‌کند؛ mode-change/stop/close و تغییر rule/bypass/restore همهٔ
کار تشخیصی در جریان (job خودکار و diagnose/recheck دستی) را cancel می‌کند؛
مراحل HTTP دستی پیش از هر probe و ثبت شاهد eligibility و همان `PolicyVersion` شروع
را دوباره بررسی می‌کنند و نسخهٔ fence را به نسخهٔ تازه‌تر refresh نمی‌کنند؛ نتیجهٔ
`canceled` probe دستی (حتی با error صفر) خطای canceled می‌دهد و
`pool_not_accessible` ساخته نمی‌شود. worker خودکار هم نسخهٔ PolicyVersion همان plan
را بلافاصله پیش از ثبت شاهد با نسخهٔ جاری مقایسه می‌کند. هیچ کلید
config جدیدی نیست. IP-literal (D79)،
pool endpoint (D65)، approved/bypass و پورت غیر۴۴۳/دامنهٔ غیر TLS خارج‌اند.
`diagnose <host>:443` و `proposals recheck` دستی همین دو probe را علاوه بر TCP/TLS
موجود اجرا می‌کنند؛ attempts آن‌ها فیلد additive `http_status` و kindهای
`direct_http`/`pool_http` را نشان می‌دهد، و در صورت ۴۰۳/۴۵۱ مستقیم با تأیید ناموفق
pool، `eligible=false`، `reason=pool_not_accessible` و بدون evidence/proposal است
(اگر تغییر policy مرحلهٔ pool را پیش از اجرا متوقف کند، این دلیل ساخته نمی‌شود).
شواهد و attempts قبلی TCP/TLS/timeout/observed بدون تغییر می‌مانند؛ `diagnose`
در حالت‌های غیر targeted همچنان `policy_denied`/`stopped` است. بودجهٔ یک
`diagnose`/`proposals recheck` تا ۹۰s است تا چهار probe واجد شرایط (TCP، TLS،
`direct_http`، `pool_http`) هرکدام `ProbeTimeout` خود را داشته باشند. D21 حفظ
می‌شود: مقصد/status/evidence فقط در حافظه‌اند و هیچ log/state/backup/statusی آن‌ها
را ذخیره نمی‌کند؛ status خطای میانی 1xx پاسخ نامعتبر/بیش‌ازحد را unconfirmed
می‌کند و timeout/cancel واقعی را timeout/canceled نگه می‌دارد.

**redirect bounded در پراب HTTP ثابت (D93؛ بازنگری D85/D86).** `direct_http` و
`pool_http` پاسخ‌های ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ را با `Location` یکتا/غیرخالی/بدون
کنترل/فاصله/backslash/query/fragment تا حداکثر سه redirect (چهار درخواست) دنبال
می‌کنند؛ هر hop اتصال و TLS تازه با SNI/verification کامل، فقط HTTPS روی ۴۴۳ و
دامنهٔ عمومی canonical و واجد شرایط (همان matrix `evaluateHTTPS`: نه IP literal، نه
localhost/single-label، نه pool endpoint/approved/bypass/rejected/class غیر Other و
حالت غیر targeted) دارد؛ relative/scheme-relative طبق RFC 3986 حل می‌شود، فقط
`GET <path>` با UA ثابت/`Accept: */*`/`Connection: close` و بدون query/userinfo/cookie/auth/body
فرستاده می‌شود. loop/self، hop چهارم، Location غایب/چندگانه/نامعتبر یا target
غیرمجاز probe را `unconfirmed`/`destination_unconfirmed` با `http_status=0` و بدون
درخواست بیشتر برمی‌گرداند و شاهد نیست. تأیید pool برای همهٔ hopها همان exit
انتخاب‌شده و همان fence/PolicyVersion را نگه می‌دارد و فقط status نهایی غیر۴۰۳/۴۵۱ با
TLS کامل `accessible` است (redirect غیرقابل‌دنبال‌کردن accessible نیست). ۴۰۳/۴۵۱ یا
`tls_blocked` نهایی شاهد است اما مقصد evidence/proposal دامنهٔ اولیه است؛ URL/Location
و hopها در log/state/backup/status/evidence/attempts ذخیره نمی‌شوند (D21؛ attempts
فقط kindهای موجود و `http_status` نهایی را دارد) و اولین مشاهده کافی است (بدون
retry/تأخیر اضافه). `diagnose`/`recheck` دستی همان زنجیره را اجرا می‌کنند؛ صف/cooldown/
لغو/mode/PolicyVersion fence و no-MITM/no-replay تغییر نمی‌کنند و اثر حریم خصوصی
حداکثر سه درخواست اضافه به hostهای redirectشدهٔ واجد شرایط است.

**شکست transport در TLS مستقیم با تأیید pool (D86).** وقتی TCP مستقیم به
دامنه:443 واجد شرایط وصل می‌شود ولی handshake TLS با timeout، EOF، reset یا premature
close تمام می‌شود و هیچ TLS alert/گواهی/خطای پروتکل/نسخه/record نامعتبری دیده نشده
است، probe مستقیم `direct_http` خروجی `outcome=tls_blocked` می‌دهد (خام Eligible نیست؛
failure متناظر timeout یا tls_failureِ transport است) و job خودکار فقط پس از همان
probe دوم فقط‌خواندنی `pool_http` با `PreviewPoolDialer` و همان fence/PolicyVersion
شاهد `direct_tls_blocked` با `outcome=tls_blocked`، `probe_kind=direct_http` و
`http_status=0` می‌سازد، آن هم فقط اگر pool با TLS کامل و status نهایی HTTP
غیر۴۰۳/۴۵۱ (حتی 404) در همان زنجیرهٔ redirect مجاز D93 accessible باشد. alert/گواهی/پروتکل/نسخه/record نامعتبر و هر خطای HTTP پس
از TLS همچنان `tls_failure`/خطای غیرشاهد است؛ pool ۴۰۳/۴۵۱ یا خطای pool/TLS/timeout/
transport پیشنهاد نمی‌سازد و هیچ selection/health/ranking/cooldown/cooling/DNS/
`PolicyVersion`/attribution تغییر نمی‌کند. صف/cooldown و کلید job HTTP از jobهای
failure D61/D81 جداست و ledger مشاهده‌ها/`cleanAt` دست‌نخورده می‌ماند؛ cooldown
خودکار HTTP مانع `diagnose`/`recheck` دستی نمی‌شود و درخواست دستی job خودکار همان
مقصد را لغو/کنار می‌گذارد؛ لغو/disable/mode/rule/bypass/restore/stop/close و
بازبینی eligibility/PolicyVersion پیش از pool و ثبت شاهد مثل D85 است. `diagnose <host>:443` و `proposals recheck` دستی برای
TLS transport close/reset/premature close بعد از TCP موفق یک `pool_http` فقط‌خواندنی
اجرا می‌کنند، attempt `direct_tls` با `outcome=tls_blocked` دارند و در صورت تأیید
pool شاهد `direct_tls_blocked` با `probe_kind=direct_tls` می‌سازند؛ اگر pool اجرا
شود ولی تأیید نکند `eligible=false`، `reason=pool_not_accessible` و بدون evidence
است. رفتار timeout دستی D61 (`direct_timeout`) کامل حفظ می‌شود؛ automatic
`direct_http` برای timeout در handshake TLS هم شاهد additive pool-confirmed می‌سازد
و D61 failure job مستقل و بدون تأیید pool باقی می‌ماند (مطابق تصمیم حفظ D61).
هیچ کلید config جدیدی نیست؛ اثر حریم خصوصی یک `GET /` حداقلی ثابت (و در صورت
redirect مجاز، حداکثر سه درخواست اضافه طبق D93) از pool پس از شکست transport مستقیم
است و هیچ درخواست کاربر replay نمی‌شود. در Go، هشدار
`close_notify` حین handshake به‌صورت EOF گزارش می‌شود و در D86 «premature close»
محسوب می‌شود؛ fatal alertها، خطای گواهی/پروتکل/نسخه و record نامعتبر همچنان
`tls_failure` غیرشاهدند.

**trigger روشن‌بودن TLS، شاهد نیست (D61).** یک تونل direct برای هاست‌نامهٔ پورت ۴۴۳
که ۳ بایت اول streamش (حتی اگر بین چند write تقسیم شده باشد) یک TLS record باشد و تا
`DirectTLSStallWindow` هیچ بایتی از مقصد نگیرد، فقط یک candidate تشخیصی submit
می‌کند؛ شاهد همان probe مستقل بعدی است (TCP، سپس TLS با SNI و verification کامل) و
اگر probe پاسخ بگیرد، یک observation به‌تنهایی پیشنهادی نمی‌سازد؛ ولی طبق D81
timeoutهای تکراری مشاهده‌شده (از جمله همین TLS stall) پس از ۲ مشاهدهٔ مجزا در ۱۰
دقیقه و با probe مستقلِ clean، evidence `observed_direct_timeout` می‌سازند. job
خودکار failure-triggered تا `DiagnosticProbeAttempts` (۳) دور probe مستقل را با
فاصلهٔ `DiagnosticProbeRetryDelay` (۱s) تکرار می‌کند و در اولین شاهد بازتولیدشده
متوقف می‌شود؛ probeهای مقصد با trigger `failure` (این دورها و مراحل خودکار
D85/D86) از cooldown per-kind مقصد معاف‌اند و آن را ثبت نمی‌کنند؛ probe لغوشده
هم cooldown مقصد per-kind ثبت نمی‌کند. `diagnose`/`recheck` دستی بر job
خودکار همان مقصد اولویت دارد (صف/در حال اجرا لغو و سپس probe دستی اجرا می‌شود) و
cooldown بین خودِ فرمان‌های دستی و بین jobهای خودکار حفظ است؛ تا پایان cooldown
دستی، job خودکار همان مقصد اجرا نمی‌شود. mode/rule change یا disable/cancel دورهای بعدی را متوقف می‌کند.
ledger مشاهده‌ها در حافظه و bounded (۶۴ مقصد) است، با coalescing هر ۵ ثانیه و
پنجرهٔ ۱۰ دقیقه، با disable/stop پاک می‌شود و هیچ‌جا persist/log/status نمی‌شود
(D21)؛ evidence مشاهده‌ای `probe_kind` خالی و `outcome=timeout` دارد و note آن
می‌گوید probe مستقل شکست را بازتولید نکرد. این trigger تونل را نمی‌بندد/عقب
نمی‌اندازد، هیچ payload کاربر را buffer یا replay نمی‌کند و فقط همان ۳ بایت امضای
record را نگه می‌دارد. تشخیص دستی `diagnose` هم با همین قاعده یک timeout در handshake
را eligible می‌بیند؛ IP literal و پورت غیر ۴۴۳ شاهد TLS-stage ندارند و خارج می‌مانند.
`tls_failure`، EOF عادی، لغو و هر پاسخ HTTP غیر از ۴۰۳/۴۵۱ (D85) همچنان شاهد نیستند. مسلح‌شدن observer
وابسته به تصمیم همان dial است (`targeted` + `ClassOther`)؛ اگر mode در طول پنجره
عوض شود، همان تونل که زیر حالت قبلی باز شده candidate نمی‌سازد و اتصال بعدی دوباره
ارزیابی می‌شود.

## ۴. state و config

### ۴.۱ مسیرها و مجوزها

| داده | مسیر پیش‌فرض | مجوز |
| --- | --- | --- |
| config | `$XDG_CONFIG_HOME/routelatch/config.json` (پیش‌فرض `~/.config/...`) | پوشه `0700`، فایل `0600` |
| state | `$XDG_STATE_HOME/routelatch/state.json` (پیش‌فرض `~/.local/state/...`) | `0700`/`0600` |
| نسخهٔ قبلی | `state.json.bak` در همان پوشه | `0600` |
| backupها | `$XDG_STATE_HOME/routelatch/backup/state-<UTC>.json` | `0600` |
| lock | `<InstanceDir>/state.lock`، با `InstanceDir = $XDG_STATE_HOME/routelatch/run` | `0600` |
| management socket | `<InstanceDir>/control.sock` | پوشه `0700`، socket `0600` |
| app lock/owner | `<InstanceDir>/app.lock` و `<InstanceDir>/app.owner` (D26) | `0600` |
| log | `$XDG_STATE_HOME/routelatch/log/routelatch.log` | پوشه `0700`، فایل `0600` (append-only) |
| restore point محیط | `<StateDir>/proxy-env-restore.json` (در اولین apply نوشته می‌شود، حتی بدون مقدار قبلی، چون نشانهٔ «ما تنظیم کردیم» هم هست) | `0600`؛ هرگز در state/log/status بازنشر نمی‌شود |
| موتورهای نصب‌شده و pointerها | `<StateDir>/engines/<xray\|sing-box>/<version>/` با `current`/`previous` (همان ریشه‌ای که موتور خارجی از آن می‌خواند) | فقط زیر state کاربر؛ پوشه `0755`، باینری `0755`، بدون مسیر سیستم |
| journal تصادفی‌سازی MAC | `<StateDir>/mac/macrand/journal.json` | پوشه `0700`، فایل `0600`، مالک همان uid |
| config موتور خارجی Xray | `<StateDir>/external/xray.json` | پوشه `0700`، فایل `0600`؛ هم‌زمان با process خارجی فعال وجود دارد و credentialهای خود nodeها را حمل می‌کند (اجازهٔ مستند D21 برای یک فایل خصوصی لازم برای اجرای موتور؛ در stop/شکست start/Sync/خروج غیرمنتظرهٔ process حذف می‌شود؛ child با سیگنال parent-death لینوکس همراه parent کشته می‌شود و فایل جامانده از kill ناگهانی در شروع سرویس بعدی پاک می‌شود؛ جایگزینی TUN فقط staging خصوصی می‌نویسد و پس از readiness آن را به `xray.json` promote می‌کند؛ هرگز log/status/backup نمی‌شود) |

> **وضعیت:** R12 فعلی بسته به محیط سه چیدمان دارد: با `XDG_RUNTIME_DIR`، lock در
> `$XDG_RUNTIME_DIR/routelatch/state.lock` و socket در همان پوشه؛ بدون آن، lock در
> `<StateDir>/state.lock` و socket در `<StateDir>/run/control.sock`؛ و با
> `--data-dir <abs>`، lock در `<abs>/state.lock` و socket در `<abs>/run/control.sock`.
> D26/R13 همه را به `InstanceDir` مشتق از state/data
> (`<StateDir>/run` یا `<data-dir>/run`) منتقل می‌کند تا desktop و SSH با
> `XDG_RUNTIME_DIR` متفاوت همان lock/socket را ببینند. این migration آگاهانه در
> R13-B انجام می‌شود و در پنجرهٔ گذار، lockهای legacy هم probe/نگه داشته می‌شوند
> (§۷.۵).

**لاگ.** فایل فقط append می‌شود، در پوشهٔ `0700` با فایل `0600` ساخته می‌شود، از
`log_level` پیروی می‌کند و در ۴ MiB می‌چرخد و سه فایل چرخیده (`routelatch.log.1`–`.3`)
را نگه می‌دارد. هیچ URL، credential، بدنهٔ درخواست یا query string در آن نوشته نمی‌شود.
اگر مسیر لاگ قابل نوشتن نباشد، سرویس با یک warning غیرکشنده ادامه می‌دهد و `doctor`
مسیر resolved و وضعیتش را نشان می‌دهد؛ چون یک تسهیلات تشخیصی نباید به denial of service
تبدیل شود.

`--data-dir <abs>` همه را زیر یک ریشه می‌چیند (برای تست‌های ایزوله). مسیر socket اگر از
سقف طول Unix (~۱۰۸ بایت) بگذرد، خطای روشن با پیشنهاد state/data کوتاه‌تر یا
`--data-dir` کوتاه‌تر.

اگر پوشهٔ state مجوز گروه/دیگران داشته باشد یا فایل `0600` نباشد، سرویس **fail closed**
می‌کند (`state_corrupt`/`policy_denied` با راهنمای `chmod`) و `doctor` وضعیت را نشان
می‌دهد؛ نوشتن credential در فایل عمومی مجاز نیست. `doctor` دستور fix پیشنهادی را نشان
می‌دهد، ولی اصلاح مجوز فقط با فرمان صریح کاربر (مثلاً `chmod`) انجام می‌شود.

### ۴.۲ `config.json`

```json
{
  "schema_version": 3,
  "http_listen": "127.0.0.1:8317",
  "socks_listen": "127.0.0.1:8318",
  "log_level": "info",
  "tun_enabled": false,
  "udp_mode": "on-block",
  "udp_failover": false,
  "updates": { "check": true, "auto_install": false },
  "privacy_tls_fragment": false,
  "diagnostics": { "enabled": true, "queue_limit": 32, "max_concurrent": 1, "retention_days": 30 },
  "probes": {
    "targets": ["tls://cloudflare.com:443", "tls://www.gstatic.com:443"],
    "timeout_ms": 20000, "cooldown_base": 60, "cooldown_max": 900
  }
}
```

`tun_enabled` یک فیلد additive با پیش‌فرض `false` است و فقط «خواست کاربر» برای
پوشش TUN را نگه می‌دارد، نه اثبات فعال‌بودن آن؛ جزئیات در §۱۰.۲.

`udp_mode` یک فیلد additive با پیش‌فرض `on-block` است (`off|on-block|on-fallback`)
و مسیر UDP را تعیین می‌کند، نه سیاست مقصد؛ جزئیات در §۱۱.۲.

`engine_external` (D73) حذف شده است (D89): موتور خارجی Xray همیشه برای exitهای
Xray-native استفاده می‌شود و `engine.external` دیگر کلید config یا مقداری برای
`config set` نیست (`unknown config key`/usage). یک config قدیمی schema 2 با کلید
`engine_external` (boolean، و چون کلید ناشناخته decode می‌شود مقدارهای قدیمی
`on`/`off` نیز تحمل می‌شوند؛ CLI قدیمی on/off را به boolean می‌نگاشت) در حافظه
پذیرفته می‌شود، مقدارش نادیده گرفته می‌شود و نوشتن بعدی config بدون آن و با
`schema_version=3` انجام می‌شود؛ فایل فقط با خواندن بازنویسی نمی‌شود. گیت، proof و رفتار fail-closed در §۲.۸ است.

`updates` (D74) یک شیء additive است: `check` یک `*bool` است که `nil`/غایب یعنی
پیش‌فرض **روشن** (حداکثر یک بررسی خودکار در ۲۴ ساعت، با ETag) و `auto_install`
یک bool با پیش‌فرض **خاموش** است. `config set updates.check on|off` و
`config set updates.auto_install on|off` همین دو مقدار را می‌نویسند؛ نصب خودکار
هرگز engine را restart نمی‌کند و فقط با سیاست fail-closed D74 اجرا می‌شود. این
شیء هیچ state یا تاریخچهٔ بررسی را persist نمی‌کند؛ cache فقط در حافظهٔ process
است و restart با «not checked» شروع می‌شود. جزئیات `update status|check|install`
و شکل `status.update` در §۷.۱ است.

`privacy_tls_fragment` (D76) یک فیلد additive با پیش‌فرض `false` و `omitempty`
است. `on` فقط در تولید config بعدی، برای exitهای TCP-carried TLS/REALITY واجد
شرایط، split `tlshello` را اضافه می‌کند (جزئیات در §۵.۴)؛ در start بعدی اثر
می‌کند و flow زنده را تغییر نمی‌دهد.

این کلیدهای additive در زمان افزوده‌شدن `schema_version` را بالا نمی‌بردند؛
`schema_version` فعلی **۳** است و فقط با D89 برای حذف `engine_external` بالا رفت.
config قدیمی بدون کلید به پیش‌فرض‌های بالا decode می‌شود و نوشتن بعدی آن‌ها را ظاهر
می‌کند. `privacy_tls_fragment` فقط با `on|off` و `updates.check`/`updates.auto_install`
هم فقط با `on|off` پذیرفته می‌شوند؛ مقدار دیگر `usage`/`2` است و چیزی را تغییر
نمی‌دهد. `engine.external` دیگر شناخته نمی‌شود (`usage`/`2`، بدون تغییر config).

`schema_version` config همان شمارهٔ schema state است، ولی config مهاجرت ساختاری
جدا ندارد: فایل قدیمی با نسخهٔ `1`/`2` پذیرفته می‌شود و فقط در نخستین نوشتن config
نسخهٔ فعلی (`3`) را می‌گیرد؛ schema جدیدتر (`>3`) مثل state با `state_corrupt` رد
می‌شود. `probes.targets` پیش‌فرض دو target فعال دارد (§۶.۱)؛ کلید
غایب یعنی همان پیش‌فرض‌ها، فهرست صریحاً خالی (`[]`) خالی می‌ماند و
`config set probes.targets ''` آن را پاک می‌کند و همان `[]` (نه `null`) را در config
ذخیره می‌کند. این شماره را با `schema_version`
پروتکل management (§۴.۶) اشتباه نکنید؛ آن جداگانه `1` است.

هر دو آدرس باید loopback باشند (`127.0.0.1` یا `::1`)؛ هر چیز دیگر `unsupported` با
exit `7` است (D14)، نه usage/exit `2` و نه `policy_denied`. تغییر آدرس listener فقط با
restart؛ سرویس درجا rebind نمی‌کند.

listenerهای ترافیک احراز هویت ندارند و هیچ‌گاه نباید «امن» یا «فقط برای من» توصیف
شوند: هر فرایند هم‌کاربر می‌تواند از pool استفاده کند (D14). حفاظت management کاملاً
جدا و در §۴.۶ است.

### ۴.۳ `state.json`

```json
{
  "schema_version": 3,
  "policy_version": 7,
  "mode": "targeted",
  "selected_exit": "",
  "rules": [{ "id": "r-...", "kind": "domain_suffix", "host": "example.com", "origin": "user", "added_at": "..." }],
  "bypass": [{ "id": "b-...", "kind": "domain_suffix", "host": "direct.example.net", "origin": "user", "added_at": "..." }],
  "sources": [{ "id": "s-...", "kind": "subscription", "label": "...", "order": 0, "refreshed_at": "..." }],
  "records": [{ "id": "x-...", "dedupe_key": "sha256:...", "source_ids": ["s-..."], "protocol": "vless", "server": "...", "port": 443, "transport": "xhttp", "security": "tls", "status": "unknown" }],
  "health": [{ "exit": "x-...", "status": "healthy", "ewma_latency_ms": 210, "samples": 4 }],
  "desktop": { "applied": false, "environment": "", "instance_id": "", "keys": [] },
  "proxy_env": { "mode": "auto", "applied_at": "2026-12-01T10:00:00Z" },
  "updated_at": "..."
}
```

`proxy_env` (D49) یک افزودهٔ schema ۲ است و فقط **خواست** و زمان آخرین apply موفق را
نگه می‌دارد: `mode` یکی از `auto|on|off` (پیش‌فرض `auto`؛ مقدار غایب/نامعتبر در
حافظه به `auto` می‌رسد و در نوشتن بعدی persist می‌شود) و `applied_at` (RFC3339 UTC)
زمان آخرین apply موفق است و با revert صفر/حذف می‌شود. مقدار فایل‌ها هرگز persist
نمی‌شود و از listenerهای loopback پیکربندی‌شده بازساخته می‌شود. **اعمال‌شده‌بودن از
فایل‌ها مشتق می‌شود، نه از این بلوک:** حذف/ویرایش دستی فایل‌ها `applied=false` یا
drift نشان می‌دهد ولی `applied_at` را پاک نمی‌کند (تا apply/revert بعدی).
`schema_version` state اکنون ۳ است (D89) و `schema_version` پروتکل management
همچنان `1` می‌ماند؛ فیلد `proxy_env` additive و `omitzero` است تا backup/state
قدیمی بدون کلید همان checksum خود را در payload نسخهٔ قدیمی نگه دارد. برای
سازگاری، فیلدهای additive مثل `bypass`/`proxy_env` همچنان `omitempty`/`omitzero`
نوشته می‌شوند و `policy_version` را بی‌دلیل بالا نمی‌برند.

`rules` جدیدترین‌اول است: قانون تازه‌اضافه‌شده اندیس ۰ می‌گیرد و حذف ترتیب نسبی
بقیه را حفظ می‌کند. این ترتیب بخشی از قرارداد ذخیره است، ولی `Match` مستقل از آن
است (§۱.۵، §۷.۳)؛ CLI و tray همان ترتیب را بدون معکوس‌سازی نمایش می‌دهند.
`rejected_proposals` (D92) یک افزودهٔ سازگار و `omitempty` به state/backup است:
فهرست صریح user از ریجکت‌های همیشگی با `id,kind,rule_id?,destination,rejected_at,note?`؛
`kind=route` با ID پایدار مقصد (بدون پورت) و `kind=unroute` با ID پایدار قانون.
فایل قدیمی بدون کلید به فهرست خالی decode می‌شود و checksum نسخه‌های قبلی حفظ
می‌شود؛ فهرست خالی نوشته نمی‌شود. این فهرست بخشی از policy routing نیست و
`policy_version` را بی‌دلیل بالا نمی‌برد؛ service آن را قبل از استفاده validate
می‌کند (ID پایدار منطبق، مقصد canonical با پورت غیرصفر و بدون TLS/Prefix اضافه،
عدم وجود control char در ID/RuleID/Note) و سرویس‌های restore/NewService رکورد
invalid را `state_corrupt` می‌کنند؛ restore آفلاین CLI هم پیش از جایگزینی state
همین validation را اجرا می‌کند.
`bypass` (D64) یک افزودهٔ سازگار به schema ۲ است: یک فهرست مستقل با همان شکل
`Rule`، همان انواع و همان ترتیب جدیدترین‌اول. فایل قدیمی بدون کلید به فهرست خالی
decode می‌شود و `schema_version` را بالا نمی‌برد. فهرست خالی با `omitempty` نوشته
نمی‌شود (چه `nil` باشد چه نتیجهٔ حذف آخرین entry)؛ بنابراین backup قدیمی بدون
کلید و backup تازه بدون bypass هر دو با build قبلی هم checksum معتبر دارند. اگر entry وجود داشته باشد، کلید نوشته
می‌شود و backup آن با build قدیمی قابل verify نیست (build قدیمی معنی فیلد را
نمی‌داند). هر تغییر این فهرست یک تغییر policy است و باید `policy_version` را
بالا ببرد.

`health` می‌تواند `transport_latency_ms` و `transport_success_at` را نیز داشته باشد
(§۶.۲)؛ این دو فقط شاهد endpoint و مبنای نمایش تأخیر/گروه Reachableاند، نه ادعای
health. دو فیلد additive دیگر (D57) `last_egress_success_at` (زمان آخرین شاهد مثبت
egress؛ مبنای بازبینی ۱۵دقیقه‌ای، مستقل از موفقیت transport) و `egress_check_failures`
(شمارندهٔ شکست‌های پیاپی بازبینی خودکار egress؛ با شاهد مثبت صفر می‌شود) هستند. این دو
فیلد وضعیت schema را بالا نمی‌برند، با state قدیمی بدون کلید سازگارند و فقط در نوشتن
بعدی ظاهر می‌شوند.

فیلدهای secret (UUID/password، URL منبع) در همین فایل `0600` هستند و در هیچ خروجی
CLI/JSON/لاگ بازتولید نمی‌شوند. `status` فهرست همیشه `dedupe_key` را کوتاه (۸ کاراکتر
اول) یا حذف می‌کند.

`state.json` هیچ فیلد `proposals` ندارد: پیشنهادها و شواهدشان فقط در حافظهٔ registry
سرویس زنده‌اند و با restart از بین می‌روند (D21). تنها استثنای صریح D92 فهرست
کاربری `rejected_proposals` است که در state/backup ذخیره می‌شود تا مقصد/قانون
ردشده دوباره پیشنهاد نشود؛ `proposals list` هم نمای زندهٔ حافظه و هم این فهرست
جدا را برمی‌گرداند و TTL ۳۰ روزه فقط یک سقف حافظه است. ledger مشاهده‌های timeout (D81) هم
فقط در حافظهٔ manager تشخیص است: سقف ۶۴ مقصد، coalescing ۵ ثانیه و پنجرهٔ ۱۰ دقیقه،
پاک‌شدن با disable/stop/close، و هیچ فیلد یا خروجی در state/config/backup/log/status
ندارد. نوشتن‌های این build در
state/config/backup/log هیچ مقصد دیده‌شده‌ای را نگه نمی‌دارند، جز فهرست صریح
`rejected_proposals` (D92) که destinationهای آن فقط در همان state/backup و نمای
list/menu صریح دیده می‌شوند و هرگز به log/status نمی‌روند. state قدیمی‌تر که فیلد
`proposals` دارد تا اولین write روی دیسک می‌ماند؛ در decode نادیده گرفته می‌شود، نوشتن
بعدی حذفش می‌کند و `.bak` هنگام کپی از آن پاک می‌شود.

### ۴.۴ نوشتن اتمیک و یک writer

`Store.Mutate` دقیقاً این ترتیب را اجرا می‌کند:

1. `flock(LOCK_EX|LOCK_NB)` روی فایل lock؛ شکست → `state_locked`.
2. خواندن، مهاجرت schema در حافظه، اجرای callback روی کپی.
3. اگر mode/rules/bypass/انتخاب دستی عوض شده و `policy_version` بزرگ نشده → خطا
   (بدون نوشتن). مقایسهٔ rules/bypass شامل ترتیب هم هست: تغییر فقط-ترتیبی هم باید
   `policy_version` را بالا ببرد، هرچند تصمیم مسیریابی به ترتیب وابسته نیست.
4. نوشتن `state.json.tmp-<pid>` با `O_CREATE|O_EXCL`، مجوز `0600`.
5. `f.Sync()`، `f.Close()`.
6. کپی محتوای قبلی به `state.json.bak` (best-effort، فقط اگر نسخهٔ قبلی سالم بود؛
   پیشنهادهای legacy در صورت قابل decode بودن حذف می‌شوند).
7. `os.Rename(tmp, state.json)`، سپس `fsync` روی پوشه.
8. آزادکردن lock؛ بازگشت snapshot جدید.

`Store.MutateConfig` همین الگوریتم را روی `config.json` اجرا می‌کند؛ این دو فایل جدا
هستند و اتمیک‌بودن هم‌زمانشان وعده داده نمی‌شود. تغییر listener فقط پس از restart اثر
می‌کند.

هیچ کامپوننتی جز `Store` فایل را نمی‌نویسد. CLI وقتی سرویس بالاست از management socket
می‌خواهد؛ وقتی سرویس خاموش است خودش lock را می‌گیرد (offline mode). دو writer هم‌زمان
وجود ندارد؛ lock با مرگ process آزاد می‌شود.

### ۴.۵ schema، مهاجرت، backup و restore

- `schema_version` عدد صحیح است؛ نسخهٔ فعلی **۳**.
- نسخهٔ ۲ فقط ترتیب ذخیره‌شدهٔ rules را تغییر می‌دهد (جدیدترین‌اول). نسخه‌های ۱ و ۰
  فهرست را قدیمی‌ترین‌اول ذخیره می‌کردند؛ مهاجرت آن را **یک‌بار** برمی‌گرداند و
  version guard باعث idempotent بودن می‌شود (فایل v2 هرگز دوباره معکوس نمی‌شود).
  `policy_version` عمداً بالا نمی‌رود، چون ترتیب ورودی مسیریابی نیست.
- نسخهٔ ۳ (D89) فقط حذف تنظیم منسوخ `engine_external` از config را علامت می‌زند:
  state فقط version stamp را به ۳ می‌برد (ruleها دست‌نخورده‌اند، `policy_version`
  بالا نمی‌رود) و config قدیمی schema 2/1 در حافظه با stamp 3 و بدون کلید حذف‌شده
  خوانده می‌شود و اولین نوشتن `MutateConfig` فایل را schema 3 می‌نویسد. مهاجرت state
  قبلاً مثل همیشه backup اجباری و نوشتن اتمیک دارد؛ خواندن config فایل را بازنویسی
  نمی‌کند.
- نسخهٔ قدیمی‌تر: پیش از مهاجرت backup اجباری (کپی `state.json`)، مهاجرت‌ها تابع
  خالص و تست‌پذیر، سپس نوشتن اتمیک. مهاجرت نیمه‌کاره هرگز commit نمی‌شود. اگر
  backup ممکن نباشد، مهاجرت انجام نمی‌شود.
- نسخهٔ جدیدتر از build: `state_corrupt` با پیام «با نسخهٔ جدیدتر ساخته شده»؛ **هیچ
  downgrade یا حدس ساختاری**.
- فایل خراب: fail closed؛ سرویس بالا نمی‌آید و فایل را بازنویسی نمی‌کند. `restore` فقط
  با backup معتبر (schema + checksum) و پس از تأیید کاربر.
- `backup` یک envelope می‌نویسد: `{"schema_version","created_at","checksum":"sha256:...","state":{...}}`
  که checksum روی بایت‌های canonical `state` **با همان `schema_version` داخل payload**
  است. بنابراین backup ساخته‌شده با build قدیمی (v1) پس از ارتقا هم معتبر می‌ماند؛
  هنگام restore، checksum با شکل ثبت‌شده در payload بررسی و سپس state با
  `migrateState` به نسخهٔ فعلی مهاجرت می‌شود (از جمله معکوس‌کردن یک‌بارهٔ rules
  برای v1). backup پیش از D64 کلید `bypass` ندارد؛ canonical form آن هم کلید را
  حذف می‌کند تا checksum قبلی معتبر بماند. `restore` schema، checksum و اینکه
  مسیر داخل پوشهٔ backup بماند (بدون `..`) را بررسی می‌کند؛ سپس از فایل فعلی
  backup می‌گیرد و جایگزین می‌کند. backup ناقص یا دستکاری‌شده رد می‌شود.
  restore آنلاین، desktop `ignore-hosts`/`NoProxyFor` و managed env را از
  `bypass` بازیابی‌شده تازه می‌کند و شکست را در `notice` برمی‌گرداند. اگر desktop
  proxy همین حالا applied باشد، refresh با **marker زندهٔ قبل از restore** انجام
  می‌شود و همان marker/restore point در state می‌ماند؛ marker دسکتاپِ داخل backup
  (که ممکن است از ماشین/محیط دیگری باشد) جای مالکیت زنده را نمی‌گیرد. env در
  **هر دو جهت** reconcile می‌شود: اگر state بازیابی‌شده `on`/`auto` فعال بخواهد
  apply می‌شود، و اگر `off`/`auto` بدون desktop بخواهد یا سرویس stopped باشد،
  فایل‌هایی که snapshot قبل از restore اثبات می‌کند applied بوده‌اند revert
  می‌شوند (حتی اگر `applied_at` بکاپ صفر باشد). اثبات مالکیت فقط
  `applied_at` همان instance قبل از restore است؛ وجود فایل‌های managed در
  `Inspect` مشترک مالکیت این data-dir را ثابت نمی‌کند (دو instance با
  HOME مشترک). اگر timestamp از دست رفته باشد، فایل‌ها دست‌نخورده می‌مانند و
  notice داده می‌شود. restore آفلاین refresh انجام نمی‌دهد و notice صریح
  می‌دهد. اگر desktop قبلی applied نبوده باشد، هیچ تنظیم دسکتاپی دست نمی‌خورد.
- backup ساخته‌شده با build قدیمی‌تر ممکن است در payload خود تاریخچهٔ پیشنهاد داشته
  باشد؛ checksum آن با همان شکل قدیمی بررسی می‌شود، اما پیشنهادها و شواهد در restore
  نادیده گرفته می‌شوند و وارد state زنده نمی‌شوند (D21). backupهای جدید هیچ فیلد
  `proposals` ندارند؛ فهرست صریح `rejected_proposals` (D92) در backup/restore
  مانند rules/bypass منتقل می‌شود، پیش از commit اعتبارسنجی می‌شود و orphanهای
  unroute در restore prune می‌شوند. فایل‌های backup قدیمی روی دیسک تا حذف دستی همان تاریخچه را
  نگه می‌دارند؛ RouteLatch آن‌ها را بازنویسی نمی‌کند.

### ۴.۶ management socket

- Unix stream socket، بدون TCP و بدون HTTP management. فریم = یک JSON در هر خط،
  پاسخ = یک `Envelope` در هر خط. سقف درخواست `MaxManagementRequest = 64 KiB` و سقف
  پاسخ `MaxManagementResponse = 4 MiB` (فهرست ۲۰۰۰ رکورد جا می‌شود)؛ `pool list`
  `--limit/--offset` هم دارد.
- هر درخواست `schema_version` دارد و باید `1` باشد؛ ناشناخته → `unsupported`.
  این `1` نسخهٔ **پروتکل management** است و با `schema_version` فایل state/config
  (که اکنون `2` است) یکی نیست.
- پس از `bind`، `chmod 0600` و `stat` تأیید می‌شود (مستقل از umask).
- برای هر اتصال `SO_PEERCRED` خوانده می‌شود؛ `uid` باید برابر `os.Getuid()` باشد،
  وگرنه بستن + `peer_rejected` (فقط uid لاگ می‌شود، نه دادهٔ درخواست). root و
  هم‌uid خارج از مرز امنیتی ما هستند و همین‌طور مستند می‌شود.
- deadline هر درخواست ۵s است و هر فرمان بودجهٔ ثابت خودش را دارد: `pool.test`
  (فرمان‌های `pool tcping` و `pool real-delay --target`) و `pool.scan` (فرمان
  `pool real-delay`) ۱۰ دقیقه (بدون فرمول وابسته به تعداد exit). `pool tcping`
  بدون `--limit` همهٔ exitهای usable قابل‌سنجش با transport را می‌سنجد — بدون
  target، sidecar کنار می‌رود — و `--limit N` فقط N مورد اول را؛ هر دو با cursor
  پایدار روی ترتیب پایدار رکوردهای pool (`Order` سپس `ID`) پیش می‌روند. هر برش
  `pool.test`/`pool.scan`
  بودجهٔ probe داخلی ۸ دقیقه دارد تا پیش از deadline سوکت متوقف شود و نتیجهٔ partial
  را با context معتبر commit کند؛ هر `pool.scan` یک batch حداکثر ۱۰۰ exit هم دارد.
  پاسخ `pool.test` فیلد additive `next_cursor` دارد (نبودنش یعنی پایان برش) و
  request آن فیلد `cursor` را می‌پذیرد؛ `pool.scan` نیز `cursor`/`next_cursor` additive
  دارد و `offset`/`next` قبلی را برای کلاینت‌های موجود حفظ می‌کند. کلاینت‌های جدید
  هنگام صحبت با سرویس قدیمی‌ای که `next_cursor` ندارد و `next>=0` می‌دهد به همان
  `offset`/`next` قدیمی برمی‌گردند؛ نتیجهٔ نهایی `truncated=true` در `pool real-delay`
  موفقیت اعلام نمی‌شود. cursor کلید opaque
  `(Order, ID)` است، نه اندیس آرایه، پس حذف/افزودن رکورد یا تغییر health بین صفحه‌ها
  باعث skip/تکرار نمی‌شود. CLI، منوی ترمینال و tray تا نبودن `next_cursor` (یا رسیدن
  به `--limit` درخواستی) ادامه می‌دهند، پس بودجهٔ داخلی یک برش باعث رهاکردن نتیجهٔ
  نهایی با `truncated=true` نمی‌شود. اگر برش پیش از پایان یک exit را قطع کند، آن
  probe بدون ردیف نتیجه و بدون شاهد سلامت می‌ماند، exit را cooling نمی‌کند و
  `next_cursor` پیش از همان exit می‌ماند. `pool.scan` پیش از شروع هر exit بررسی می‌کند
  که بودجهٔ کافی برای همهٔ probeهای لازم آن (transport در صورت نیاز + همهٔ targetهای
  configure) باشد؛ وگرنه با cursor روی همان exit متوقف می‌شود، و در صورت خطای transport
  همچنان همهٔ targetها را آزمایش می‌کند. `truncated=true` فقط برای قطع واقعی‌ای می‌ماند
  که ادامه ممکن نیست یا پاسخ واقعاً ناقص پایان یابد؛ در نتیجهٔ نهایی CLI/menu/tray فقط
  چنین حالتی «stopped early» است. `pool.scan` با `next_cursor` تا پایان پیمایش
  می‌شود و `skipped` رکورد غیرقابل‌تأیید را جدا می‌شمارد؛ اگر مجموعهٔ probeهای یک
  exit (transport + همهٔ targetها) از سقف یک slice بزرگ‌تر باشد، به‌جای حلقهٔ
  بدون‌پیشرفت خطای configuration روشن می‌دهد که `probes.targets` باید کم شود.
  `diagnose` و `proposals recheck` ۹۰s، `pool refresh` ۹۰s، `import`/`pool add`/`pool repoint`/`pool remove-source` ۶۰s، و
  `desktop set|restore|clear`/`backup`/`restore`/`env set`/`env socks`/`bypass add|remove` ۳۰s. بیشترین بودجه همان ۱۰ دقیقه است و
  deadline سوکت برابر timeout + ۲s؛ در `pool.test`/`pool.scan` اگر برش به بودجه یا
  deadline برسد یا probeی با context برش قطع شود، نتایج partial با `truncated=true`
  برمی‌گردد و شاهد ناقص/cooling ثبت نمی‌شود؛ خطای یک probe که برش را قطع نکند فقط
  ردیف نتیجهٔ همان probe است و بقیهٔ کار ادامه می‌یابد. شاهدهای کامل‌شده هم با
  context معتبر commit می‌شوند. درخواست بدون پاسخ هرگز state را نیمه‌کاره
  رها نمی‌کند (mutation اتمیک است).
- پاسخ هیچ secret، URL منبع یا share link ندارد.

### ۴.۷ singleton و تصادم

- مالکیت = گرفتن `state.lock` + bind موفق socket. نمونهٔ دوم با exit `4` و پیام
  «RouteLatch دیگری مالک این data dir است» خارج می‌شود و هیچ فایلی را دست نمی‌زند.
- socket کهنه فقط وقتی حذف می‌شود که lock را داریم و `connect` با `ECONNREFUSED`
  شکست بخورد.
- اگر پورت listener اشغال باشد: خروجی `6` با نام پورت و پیام «هیچ ترافیکی تغییر مسیر
  نداد»؛ هیچ‌گاه پورت جایگزین بی‌صدا انتخاب نمی‌شود و desktop proxy تنظیم نمی‌شود.
- `desktop` snapshot در state نگه داشته می‌شود تا `restore` آفلاین هم کار کند؛
  `Applied=true` با listener مرده در `doctor` دیده و فرمان restore پیشنهاد می‌شود.

### ۴.۸ ماتریس دسکتاپ (v1)

| محیط | پشتیبانی | ابزار | رفتار |
| --- | --- | --- | --- |
| GNOME | بله | `gsettings` (`org.gnome.system.proxy`، `ignore-hosts`) | set/restore/clear با ownership check |
| KDE | بله | `kwriteconfig6`/`kwriteconfig5` (`kioslaverc`) | set/restore/clear با ownership check |
| سایر | نه | — | exit `7` و پیام صریح «این محیط پشتیبانی نمی‌شود»؛ هرگز ادعای «پروکسی کل سیستم» |

شکست خود ابزار با `external_tool_failed` (exit `1`) گزارش می‌شود، نه با «محیط پشتیبانی
نمی‌شود»: `gsettings`/`kwriteconfig`/`kreadconfig` (و در T6 `systemctl`) اگر خطا بدهند
هیچ نتیجه‌ای دربارهٔ اعمال یا restore فرض نمی‌شود و rollback همان مسیر `Apply` اجرا
می‌شود. نبود ابزار یا محیط پشتیبانی‌نشده `unsupported` (exit `7`)، سرویس ناسالم
`stopped` (exit `3`)، marker ناسازگار/خراب `state_corrupt` (exit `10`)، timeout `8`،
لغو `12` و تعارض/قفل state `6` است.

restore **کلید‌به‌کلید** است: `DesktopProxyState.Keys` برای هر کلید مقدار نوشته‌شده و
مقدار قبلی را نگه می‌دارد و فقط کلیدی برگردانده می‌شود که مقدار فعلی‌اش هنوز همان مقدار
ماست. ویرایش کاربر روی کلیدهای دیگر restore را خراب نمی‌کند. حالت بدون listener هرگز
desktop را مستقیم نمی‌کند؛ `doctor` و `desktop restore` آفلاین در دسترس‌اند.

`set` وقتی marker `applied` و تمام کلیدها هنوز همان مقدار ثبت‌شده را دارند، no-op است
و marker را عوض نمی‌کند. استثنای D64: اگر فقط `ignore-hosts`/`NoProxyFor` با فهرست
بی‌خطر `bypass` فعلی فرق کند (و کاربر آن را دست‌کاری نکرده باشد)، `set` فقط همان
کلید را تازه می‌کند؛ listenerها و `Previous` اصلی دست‌نخورده می‌مانند. اگر کاربر بعد
از apply کلیدی را دستی تغییر داده باشد، اجرای
صریح `desktop proxy set` مجوز بازپس‌گیری مالکیت است: فقط کلیدهایی که کاربر تغییر داده
به‌عنوان `Previous` نقطهٔ restore تازه می‌شوند و بقیهٔ کلیدها `Previous` اصلی خود را حفظ
می‌کنند؛ وگرنه restore هیچ مقداری برای برگرداندن آن کلیدها نداشت. marker جدید قبل از نوشتن
ذخیره و سپس مقادیر هدف دوباره اعمال می‌شوند. بنابراین `restore` بعدی کلید ویرایش‌شده را به
آخرین مقدار دستی کاربر و بقیهٔ کلیدها را به مقدار پیش از اولین apply برمی‌گرداند. اگر خواندن،
اعتبارسنجی مقدار فعلی یا ذخیرهٔ marker شکست بخورد، هیچ کلیدی نوشته نمی‌شود. تغییر محیط دسکتاپ
یا مقادیر listenerهای ثبت‌شده همچنان مستلزم `restore` دستی است.

**Clear و restore point (D39).** `desktop.clear` کلید disable را می‌نویسد: GNOME
`org.gnome.system.proxy mode=none` و KDE `kioslaverc:Proxy Settings/ProxyType=0`.
بدون marker قبلی، ابتدا همهٔ مقادیر قابل‌restore فعلی خوانده و snapshot می‌شوند؛
سپس این restore point پیش از هر نوشتن روی دسکتاپ با `applied=true` و `cleared=true`
ذخیره می‌شود و در پایان فقط همان کلید disable نوشته می‌شود. marker هیچ مقدار
Previous ساختگی ندارد: برای کلیدهای KDE که وجود ندارند
مقدار خالی یعنی «در restore حذف کن»، و مقدار GNOME خالی خطا است.
با marker موجود، Clear فقط وقتی می‌نویسد که کلید disable هنوز همان مقدار
RouteLatch را داشته باشد؛ marker به‌روزشده هم پیش از نوشتن ذخیره می‌شود، ویرایش
کاربر دست‌نخورده می‌ماند و فقط گزارش می‌شود.
اگر مقدار از قبل `none`/`0` باشد، هیچ نوشتنی روی تنظیم دسکتاپ انجام نمی‌شود
و فقط notice «already disabled» برمی‌گردد (بدون ساخت marker در حالت بدون marker). پس از
Clear، `restore` همان restore point اولیه را برمی‌گرداند؛ `desktop proxy set`
بعدی مالکیت را دوباره می‌گیرد، کلیدهای ویرایش‌نشده را به Previous اصلی نگه
می‌دارد و فقط کلیدهای دست‌کاری‌شده را نقطهٔ restore تازه می‌کند. شکست نوشتن یا
تأیید مقدار، هم marker را به وضعیت پیش از Clear و هم کلید disable را به مقدار پیش از
Clear برمی‌گرداند (KDE absent دوباره حذف می‌شود) و در صورت شکست rollback پیام
صریح restore می‌دهد. این op به listener
زنده و health سرویس نیاز ندارد و در حالت stopped هم کار می‌کند. Clear فقط وقتی در
tray غیرفعال است که پلتفرم پشتیبانی نشود (با دلیل) یا status نامعلوم/ناخوانا باشد.

کلیدهای مدیریت‌شدهٔ KDE همان شش کلید `ReversedException`، `httpProxy`، `httpsProxy`،
`socksProxy`، `NoProxyFor` و `ProxyType` هستند؛ `ftpProxy` و `Authmode` دست‌نخورده
می‌مانند. در GNOME فقط `http`/`https`/`socks` (`host` و `port`)، `ignore-hosts` و
`mode` نوشته می‌شوند؛ `ftp`، `use-same-proxy`، `autoconfig-url` و کلیدهای
authentication دست‌نخورده‌اند.

`desktop proxy status` در حالت `applied` همان کلیدهای ثبت‌شده را دوباره از OS می‌خواند
و کلیدهایی را که کاربر بعد از apply عوض کرده در `conflict` (نام کلیدها) و `notice`
گزارش می‌کند؛ بنابراین marker کهنه به‌عنوان مالکیت بی‌قید نمایش داده نمی‌شود. اگر خواندن
ممکن نباشد، `notice` می‌گوید مالکیت قابل تأیید نیست و هیچ نتیجهٔ تازه‌ای فرض نمی‌شود.
تشخیص محیط فقط از متغیرهای نشست است (`XDG_CURRENT_DESKTOP`، `DESKTOP_SESSION`،
`KDE_FULL_SESSION`، `GNOME_DESKTOP_SESSION_ID`) و هیچ‌وقت حدس نمی‌زند: سرویس
`systemd --user` این متغیرها را از نشست گرافیکی دارد، ولی اجرای دستی
`desktop proxy set` از پوسته‌ای که هیچ‌کدام را ندارد `unsupported` (exit `7`) می‌دهد؛
`desktop proxy status` در همان محیط با `supported:false` و exit `0` برمی‌گردد و
هیچ تنظیمی را تغییر نمی‌دهد.

### ۴.۹ سطح مدیریت محیط پروکسی سیستم و `rules.set-kind` (D49/D51/D66)

**`env.status` و `env.set` (D49).** این دو op سطح management همان feature
«محیط پروکسی سیستم» هستند و با op قدیمی `env` (نمای launcher برای یک child)
اشتباه نشوند. هر دو در پاسخ موفق همان شکل داده را برمی‌گردانند تا tray یک payload را
برای خواندن و تغییر رندر کند:

```json
{
  "mode": "auto",
  "follow_desktop": true,
  "socks": false,
  "applied": true,
  "applied_at": "2026-12-01T10:00:00Z",
  "desktop_applied": true,
  "files": [
    { "path": "/home/u/.config/environment.d/90-routelatch-proxy.conf", "scope": "environment.d", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.config/routelatch/env.sh", "scope": "shell-env", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.zshrc", "scope": "shell-rc", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.config/routelatch/gitconfig", "scope": "git-config", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.gitconfig", "scope": "git-include", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.npmrc", "scope": "npm", "present": true, "managed": true, "drifted": false },
    { "path": "/home/u/.config/pip/pip.conf", "scope": "pip", "present": true, "managed": true, "drifted": false }
  ],
  "system": {
    "installed": true,
    "applied": true,
    "files": [
      { "path": "/etc/apt/apt.conf.d/95-routelatch-proxy.conf", "scope": "system-apt", "present": true, "managed": true, "drifted": false }
    ],
    "notice": ""
  },
  "keys": ["HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"],
  "notice": ""
}
```

- `mode` همیشه `auto|on|off` است (مقدار ذخیره‌شدهٔ غایب/نامعتبر به `auto` می‌رسد) و
  `follow_desktop` فقط برای `auto` مقدار true دارد. `on`/`off` صریح با گذار پروکسی
  دسکتاپ بازنویسی نمی‌شود.
- `socks` ترجیح مستقل D66 است (پیش‌فرض `false`). وقتی true است
  `ALL_PROXY`/`all_proxy` به‌صورت `socks5h://<SOCKS5 listener>` (پیش‌فرض
  `socks5h://127.0.0.1:8318`، remote DNS) نوشته می‌شود و
  `HTTP_PROXY`/`HTTPS_PROXY`/`http_proxy`/`https_proxy` همچنان HTTP می‌مانند؛
  `NO_PROXY`/`no_proxy` و قواعدش بدون تغییرند. مقدار در `proxy_env.socks`
  (additive، `omitempty`، schema state ۲ بدون تغییر) ذخیره می‌شود و `env.socks` با `socks=on|off`
  آن را عوض می‌کند؛ مقدار غایب/ناشناخته `usage`/exit `2` است. وقتی `false` است
  همهٔ مقادیر دقیقاً مثل قبل‌اند.
- `applied` مشتق از فایل‌های پایه است، نه از `mode` و نه از ابزارهای D62: فقط وقتی
  true است که هر دو فایل کامل (`environment.d` و `shell-env`) marker مالکانه داشته
  باشند و حداقل یک فایل `shell-rc` بلوک مالکانه داشته باشد. Git/npm/pip هر کدام
  وضعیت خودشان را در `files` دارند و `system` جدا گزارش می‌شود. `applied_at` زمان
  آخرین apply موفق پایه است و مستقل از inspection؛ حذف دستی فایل‌ها آن را پاک
  نمی‌کند.
- `NO_PROXY` یک مقدار ثابت نیست (D64): entryهای local/LAN همیشه می‌مانند و
  `domain_suffix`/IP/IPv4 CIDRهای bypass به آن اضافه می‌شوند. یک domain دقیق عمداً
  اضافه نمی‌شود چون NO_PROXY مفهوم exact-host ندارد و کلاینت‌ها آن را suffix
  می‌فهمند. یک IPv6 CIDR هم اضافه نمی‌شود چون httpx 0.27–0.29 هنگام ساخت کلاینت
  روی چنین entry‌ای با `InvalidURL` شکست می‌خورد؛ هر دو فقط در router اعمال
  می‌شوند. فهرست ثابت هم IPv6 prefix ندارد و فقط `::1` از IPv6 می‌ماند.
  `NO_PROXY` ارث‌رسیده همچنان دور
  ریخته می‌شود. تغییر bypass، اگر env mode واقعاً فعال باشد، همان reconcile را
  اجرا می‌کند؛ npm `noproxy` و desktop `ignore-hosts`/`NoProxyFor` هم به‌صورت
  best-effort تازه می‌شوند و مقدار دست‌کاری‌شدهٔ کاربر overwrite نمی‌شود؛ در این
  حالت پاسخ bypass یک `notice` می‌دهد که آن setting دست‌نخورده مانده و مسیر
  router همچنان bypass را اعمال می‌کند. Git/pip
  از همان env و APT/DNF5 از helper/محیط استفاده می‌کنند؛ helper ممتاز شکل درخواست
  جدیدی نمی‌گیرد.
- `desktop_applied` همان `desktop.applied && !desktop.cleared` سرویس است؛ `auto`
  از همین مقدار پیروی می‌کند.
- `files` همیشه دو فایل کامل، چهار نامزد rc و چهار ورودی ابزار کاربر را (حتی وقتی
  وجود ندارند) با `scope=environment.d|shell-env|shell-rc|git-config|git-include|npm|pip`
  فهرست می‌کند (نمونهٔ بالا کوتاه شده و همهٔ rcها را نشان نمی‌دهد). `present` وجود
  مسیر، `managed` وجود marker دقیق و `drifted` تفاوت بایت/بلوک با مقدار فعلی است.
  مسیرها فقط مسیر محلی‌اند و هیچ محتوا/مقدار/secret در payload نیست.
- `system` لایهٔ اختیاری root-helper است (D62): `installed` یعنی سوکت helper موجود و
  قابل‌خواندن است، `applied` از drop-inهای helper مشتق می‌شود، `files` فقط
  `system-apt|system-dnf5` را فهرست می‌کند و `notice` متن ثابت بدون URL است. `applied`
  بالای payload همچنان فقط لایهٔ per-user را نشان می‌دهد؛ helper جدا گزارش می‌شود.
- `env system setup|uninstall` (privileged؛ setup فلگ اختیاری `--proxy URL` دارد؛ از CLI با sudo یا از tray با `Administrator`/pkexec و argv ثابت، نه از management socket)
  در envelope خود `unit/socket_unit/config/binary/tmpfiles/allowed_uid/proxy?/changed/managed` و در uninstall
  `removed` و در صورت وجود `notice` را برمی‌گرداند. `proxy?` همان listener لوپ‌بک
  ثابت‌شده است و secret نیست؛ هیچ credential/query در آن وجود ندارد.
- `keys` همان هشت نام ثابت (چهار بزرگ و چهار کوچک) به همان ترتیبی است که در
  فایل‌ها و `systemctl --user set-environment` نوشته می‌شوند.
- `notice` متن ثابت و بدون مقدار است: فایل غیرمالک، drift، listener بسته،
  applied نبودن در `on`/`auto`، یا وجود فایل در `off`. اگر restore point user
  manager موجود باشد، notice فقط **نام** کلیدهای ذخیره‌شده را می‌گوید و هرگز مقدار
  (که می‌تواند URL پروکسی با credential باشد) را لو نمی‌دهد. در فرآیندی که manager
  محیط در آن نصب نشده فقط notice می‌دهد و هیچ خطایی نمی‌سازد.

`env.set` فیلد `mode` را **پیش از هر نوشتن** با همان سه مقدار اعتبارسنجی می‌کند؛
مقدار غایب/ناشناخته `usage` (`invalid_destination`/exit `2`) است و هیچ تغییری
نمی‌دهد. مقدار معتبر ابتدا در state persist می‌شود (`proxy_env.mode`) و سپس فایل‌ها
با wish جدید reconcile می‌شوند. `auto` از `desktop_applied`، `on` از true و
`off` از false پیروی می‌کند. هیچ applyی تا وقتی listener باز نیست
نوشته نمی‌شود؛ در `on`/`auto` بدون listener فقط preference ذخیره می‌شود (یک apply
ثبت‌شده ممکن است revert شود) و apply در start بعدی
انجام می‌شود؛ revert (به‌ویژه `off` صریح) به listener وابسته نیست.
اگر persist موفق و reconcile ناموفق باشد، mode ذخیره‌شده می‌ماند و
پاسخ `internal`/exit `1` با پیام «mode saved but files could not be updated» است؛
هیچ فایلی نیمه‌کاره نمی‌ماند (هر فایل جدا اتمیک است).

`env.socks` (D66) مستقل از `env.set` است و همان race/atomicیت را دارد: مقدار
`on|off` پیش از هر نوشتن اعتبارسنجی می‌شود، `proxy_env.socks` persist می‌شود و
سپس همان reconcile معمول اجرا می‌شود. اگر env واقعاً applied باشد،
`ALL_PROXY`/`all_proxy` در فایل‌های managed و `set-environment` و `Applied` map
restore point به‌صورت اتمیک با مقدار تازه بازنویسی می‌شوند (هیچ مقدار SOCKS
کهنه باقی نمی‌ماند)؛ اگر env خاموش باشد فقط ترجیح ذخیره می‌شود و روی stop/shutdown
مقدار SOCKS هم مثل بقیه revert می‌شود. `env socks` هیچ listener یا فایل دیگری را
لمس نمی‌کند و `NO_PROXY` را عوض نمی‌کند.

apply تراکنشی است: اگر یکی از نوشتن‌ها شکست بخورد، فایل‌های تازه‌ساخته‌شدهٔ همان
تماس حذف و فایل‌های قبلی به محتوای قبلی بازگردانده می‌شوند و `applied_at` ثبت
نمی‌شود؛ بنابراین stop هرگز یک apply نیمه‌کاره را «موفق» فرض نمی‌کند.

چرخهٔ عمر: start برای mode جاری reconcile می‌کند (apply، یا در stopped فقط
revertِ ثبت‌شده)؛
`mode=stopped`، shutdown و Quit فایل‌ها را برمی‌گردانند (shutdown این کار را پیش
از بستن listener انجام می‌دهد) تا پروسهٔ جدید به پورت مرده اشاره نکند؛ restart/start
بعدی که listener باز کند دوباره apply می‌کند. revert
ضمنی فقط فایل‌هایی را برمی‌گرداند که همین state یک apply موفق را ثبت کرده باشد
(`applied_at`)، پس سرویسی که در stopped بالا آمده محیط instance دیگری را پاک
نمی‌کند؛ `off` صریح همیشه revert می‌کند. تغییر `http_listen`/`socks_listen` هم
reconcile می‌کند، ولی چون listener هنوز bind نشده مقدار جدید تا restart اثر
ندارد. فایل غیرمالک یا فایل کامل symlink‌شده preflight را abort می‌کند
(`conflict` با پیام روشن، بدون نوشتن)؛ rc symlink مجاز است چون فقط بلوک خودمان
ویرایش می‌شود. `systemctl --user` فقط best-effort است: نبود systemctl/user bus
پیام notice می‌دهد و فایل‌ها برای shellهای جدید کار می‌کنند.

**restore point محیط user manager.** پیش از اولین `set-environment`،
`systemctl --user show-environment` خوانده می‌شود و فایل `proxy-env-restore.json`
با mode `0600` زیر state dir ساخته می‌شود (نه در `state.json`، لاگ یا status).
این فایل دو نقش دارد و در هر apply **همیشه** وجود دارد: نقش marker «ما این env را
نوشتیم» و نقش snapshot. snapshot دو بخش دارد: `previous` فقط مقادیر قبلی هشت کلید
مدیریت‌شده‌ای که از قبل وجود داشتند (اگر هیچ‌کدام نبودند، map خالی است) و `applied`
دقیقاً مقادیری که این instance نوشته است. apply بعدی مقدارهای `previous` را حفظ
می‌کند و فقط `applied` را تازه می‌کند؛ فایل با temp+rename و `O_EXCL` نوشته می‌شود
و فایل JSON خراب/ناقص «غایب» شمرده و بازنویسی می‌شود، نه دلیلی برای قفل‌شدن.
revert فقط وقتی user manager را لمس می‌کند که این restore point وجود داشته باشد:
`show-environment` فعلی با `applied` مقایسه می‌شود، کلیدهایی که مقدارشان با مقدارِ
ما برابر است به `previous` برمی‌گردند یا (اگر قبلاً نبودند) `unset` می‌شوند، و
کلیدهایی که بیرون از RouteLatch دستکاری شده‌اند دست‌نخورده می‌مانند و فقط با **نام**
در notice گزارش می‌شوند؛ سپس فایل حذف می‌شود. revert بدون restore point هیچ
`unset-environment` صادر نمی‌کند؛ اگر user bus نباشد فایل‌ها برمی‌گردند و restore
point برای تلاش بعدی می‌ماند.

**`rules.set-kind` (D51).** یک rule را در جای خود بین `domain` و `domain_suffix`
عوض می‌کند. request همان `id` و `rule_kind` است؛ مقدارهای پذیرفته‌شده
`exact|domain` و `suffix|domain_suffix` هستند. `ip`/`cidr` هدف تبدیل نیستند
(`invalid_destination`/`2`). response:

```json
{ "rule": { "id": "r-...", "kind": "domain_suffix", "host": "example.com", "origin": "user", "added_at": "..." },
  "normalized": "example.com", "closed": 2 }
```

- ID، Note، Origin و AddedAt حفظ می‌شوند و فقط kind و operand عوض می‌شود.
  normalization/validation همان `NormalizeRuleAs`/`ValidateRule` است
  (`rules.add`)، پس قاعدهٔ public suffix/IDNA/دسترس‌پذیری یکسان است. طبق D88
  تبدیل به `suffix` به‌طور پیش‌فرض operand را به eTLD+1 (با مرز ICANN) تبدیل می‌کند
  و فیلد additive `narrow_suffix=true` (CLI `--narrow`) operand تایپ‌شده را نگه
  می‌دارد.
- یک mutation اتمیک با یک `policy_version` bump، persist و سپس همان sweep
  تغییر rule (D13)؛ `closed` تعداد اتصال‌های بسته‌شده است و اتصال‌های سازگار
  می‌مانند.
- اگر kind درخواستی همان kind فعلی باشد، no-op است: `closed:0`، بدون policy
  bump و بدون sweep.
- تبدیل به قانونی که همان kind/operand را از قبل دارد با `usage`/`2` رد می‌شود
  (بدون تغییر). id ناشناخته `not_found`/exit `5` است. قفل state `state_locked`/`6`
  و خطای داخلی `internal`/`1`.

هر دو op مستقل از `schema_version` پروتکل management هستند که همچنان `1` است.

## ۵. pool، import و sanitization

### ۵.۱ هویت رکورد

`DedupeKey = "sha256:" + hex(sha256(canonical))` با canonical شامل این فیلدها و **بدون**
نام نمایشی، منبع، ترتیب یا مقدارهایی که default شده‌اند:

`protocol`, `lower(server)`, `port`, `transport`, `security`, `sni`, `alpn` (مرتب)،
`fingerprint`, `flow`, `path`, `host`, `grpc service`, `pinnedPeerCertSha256`,
`verifyPeerCertByName`، canonical `xhttp extra` (کلیدها
مرتب، مقدار خالی حذف)، و `auth = sha256(credential bytes)`. برای `shadowsocks`،
`shadowsocks_method` (canonical) و برای `vmess`، `vmess_security` (canonical) هم
ورود می‌کنند؛ این دو فقط برای همان پروتکل hash می‌شوند، پس کلید رکوردهای موجود
تغییر نمی‌کند. فقط برای
`security = reality`، `public_key`، `short_id` (lowercase) و `spider_x` هم
هستند؛ `spider_x` خالی با پیش‌فرض core یعنی `/` یکسان هش می‌شود و برای
رکوردهای غیر-REALITY این سه فیلد وارد key نمی‌شوند تا کلیدهای موجود تغییر نکنند.
فیلدهای خالی/default قبل از
hash حذف می‌شوند تا دو لینک معادل یک key بدهند. `server` در import به `Destination`
نرمال می‌شود؛ نامعتبر → رکورد `invalid`.

`SourceID = "s-" + ۱۲ کاراکتر اول sha256(kind + "\x00" + canonical origin)` است؛
هیچ‌گاه URL خام یا label نیست، چون ID در status/warning/لاگ دیده می‌شود و ممکن است
token داشته باشد. این فرمول برای import اولیه است: منبع repoint‌شده (D59) ID خود
را نگه می‌دارد؛ اگر بعداً همان origin قدیمی دوباره import شود، ID مشتق‌شده‌اش
اشغال است و import یک ID جایگزین deterministic می‌گیرد تا منبع repoint‌شده
بازنویسی نشود. import دوبارهٔ origin فعلی همان ID موجود را استفاده می‌کند.

پیامد: دو لینک با نام متفاوت ولی تنظیم یکسان یکی می‌شوند؛ دو لینک با UUID متفاوت دو
exit جدا هستند. `RecordID` از `DedupeKey` مشتق می‌شود و با تغییر تنظیمات عوض می‌شود.
هویت (`DedupeKey`/`RecordID`)، مالکیت منبع (`SourceIDs`) و سلامت (`ExitHealth`) سه
دادهٔ جدا هستند و هیچ‌کدام از دیگری مشتق نمی‌شود.

### ۵.۲ منبع، مالکیت و refresh

- هر رکورد فهرست `SourceIDs` دارد. یک لینک مشترک در دو اشتراک یک رکورد با دو منبع است؛
  refresh یکی، دیگری را حذف نمی‌کند.
- **رفتار لایهٔ state در حذف منبع، فقط پس از عبور از گارد D59 (پایین):** حذف منبع
  ارجاع‌هایش را برمی‌دارد؛ رکورد بی‌ارجاع حذف و اتصال‌های زندهٔ همان exit با
  `CloseExitGone` بسته می‌شوند. این حذف خودکار پیش‌فرضِ فرمان نیست؛ `pool remove-source`
  وقتی چنین رکوردی می‌سازد تا `--purge-records` صریح رد می‌شود.
- **بازیابی منبع فایل (D59):** `pool repoint` فقط برای منبع `file`/`v2rayn` است و
  `origin`/`label` را عوض می‌کند ولی `SourceID`، ترتیب، زمان افزودن، رکوردها،
  `SourceIDs` و `ExitHealth` را تغییر نمی‌دهد. مسیر پس از `filepath.Abs` ذخیره
  می‌شود تا refresh بعدی از cwd دیگری همان فایل را بخواند. فایل جدید پیش از commit
  با همان `ReadFileSource`/`ImportWithAudit`/`BuildCheck` یک refresh اعتبارسنجی
  می‌شود (فایل غایب یا غیر-regular همیشه رد می‌شود؛ فایل خالی یا بدون رکورد
  معتبر هم رد می‌شود، مگر فیلد ذخیره‌شدهٔ `allow_empty` منبع از قبل true باشد. امروز
  هیچ مسیر CLI/management این فیلد را برای منبع جدید set نمی‌کند:
  `pool refresh --allow-empty` فقط همان refresh را مجاز می‌کند و flag را ذخیره
  نمی‌کند، پس این استثنا در عمل فقط از state دست‌ویرایش‌شده قابل‌دسترسی است)؛ اگر منبع
  دیگری از همان kind همین مسیر را داشته باشد، repoint با `state_locked`/exit `6`
  رد می‌شود تا دو منبع هم‌origin و نمایش مبهم ساخته نشود. `LastError` پس از موفقیت
  پاک می‌شود. repoint خودش import نمی‌کند؛ `pool refresh --source` بعدی داده‌ها را
  می‌آورد. چون ID دستگیرهٔ پایدار است، استثنای عمدی نسبت به فرمول مشتق‌شدهٔ §۵.۱
  است: ID پس از repoint با origin جدید بازمحاسبه نمی‌شود.
- **refresh هم‌زمان با repoint:** `Refresher.Refresh` داده را قبل از mutation
  می‌خواند. اگر در این فاصله repoint منبع را جابه‌جا کند، mutation بر اساس
  `Origin`/`Kind` فعلی بررسی می‌کند و نتیجهٔ کهنه را دور می‌ریزد؛ آن منبع در خروجی
  `ok=false` با پیام «source changed during refresh; its result was discarded»
  گزارش می‌شود و رکورد/خطای مسیر قدیمی روی منبع repoint‌شده نوشته نمی‌شود. اگر همهٔ
  منابع انتخاب‌شده skip/شکست بخورند، همان خطای کلی `every selected source failed;
  the previous pool was kept` برمی‌گردد و envelope خطا ردیف‌ها را حمل نمی‌کند.
- **حذف منبع:** `pool remove-source` بدون `--purge-records` فقط وقتی موفق است که
  هیچ رکوردی با حذف منبع بی‌منبع نشود (همهٔ رکوردها با منبع دیگری share شده باشند)؛
  در غیر این صورت با `state_locked`/exit `6` و تعداد رکوردهای orphan رد می‌شود و
  `--purge-records` را می‌خواهد. با فلگ، `RemoveSource` منبع و رکوردهای بی‌ارجاع را
  حذف، health را هرس و در صورت تغییر مجموعهٔ dialable، `PolicyVersion` را بالا
  می‌برد؛ سپس exitهای حذف‌شده از engine برداشته و اتصال‌هایشان با
  `CloseExitGone` بسته می‌شوند. هیچ رکورد orphanی بی‌صدا باقی نمی‌ماند. commit state
  پیش از برداشتن exitها از engine انجام می‌شود و بودجهٔ درخواست این op ۶۰s است
  (کلاینت ۶۵s)، چون هر `RemoveExit` روی یک exit هیتستریا۲ می‌تواند تا
  `sidecarSyncTimeout` یعنی ۱۵s طول بکشد. اگر چند exit sidecar با هم purge شوند یا
  sweep اتصال‌ها از بودجهٔ باقی‌مانده بگذرد، فرمان می‌تواند exit `8` بدهد در حالی که
  purge از قبل commit شده است؛ اجرای دوباره لازم نیست (`removed` دیگر پیدا نمی‌شود و
  exit `5` می‌دهد)، `pool sources` منبع را غایب و `pool list` رکوردها را حذف‌شده نشان
  می‌دهد، و sweep بعدی اتصال‌های باقی‌مانده را می‌بندد.
- **فهرست منابع:** `pool sources` فقط state ذخیره‌شده را می‌خواند و برای هر منبع
  `id, kind, label, ok, records, refreshed_at, error, last_error_at` می‌دهد؛ `ok`
  یعنی `LastError` خالی است و `error` همان خطای redacted آخرین refresh است.
  `origin` هرگز در این نما نیست. `label` و `error` پیش از نمایش sanitize می‌شوند.
- ترتیب ورودی کاربر حفظ می‌شود؛ refresh ترتیب را عوض نمی‌کند.
- **هیچ fetch خودکار شبکه‌ای وجود ندارد**: startup از pool ذخیره‌شده استفاده می‌کند و
  فقط `pool refresh` صریح (یا `import` جدید) شبکه را لمس می‌کند. وقتی pool خالی/خراب
  است، `status` فرمان دقیق refresh را نشان می‌دهد.

### ۵.۳ وضعیت‌ها و گذارها

| از | به | علت |
| --- | --- | --- |
| جدید | `unknown` | معتبر، بدون سنجش |
| جدید | `unsupported` | دادهٔ ناقص/ممنوع، پروتکل/transport خارج v1، `security` پشتیبانی‌نشده، یا `insecure_tls_removed` |
| هر (به‌جز `invalid`) | `unsupported` | engine نتوانست رکورد را به exit بسازد؛ `StatusReason = engine_record_rejected` |
| جدید | `invalid` | دادهٔ اتصال قابل نرمال‌سازی/اعتبارسنجی نیست |
| `unknown` | `healthy` | شاهد مثبت egress: بایت برگشتی در استفادهٔ واقعی یا probe هدف‌دار |
| `healthy` | `unknown` | دو شکست پیاپی بازبینی خودکار egress بدون شاهد مثبت و غیرقابل‌انتساب (TLS/اولین بایت/EOF)؛ usable می‌ماند و cooldown ندارد (D57) |
| `unknown` | `unknown` | promotion ناموفق `egress_check_failures` را بالا می‌برد؛ با شاهد مثبت بعدی صفر و به `healthy` می‌رود |
| `unknown`/`healthy` | `cooling` | خطای transport قابل انتساب؛ `cooldown_until` تنظیم می‌شود |
| `cooling` | `unknown` | probe transport موفق؛ cooldown برداشته می‌شود ولی healthy ادعا نمی‌شود |
| `cooling` | `healthy` | شاهد مثبت egress؛ شمارندهٔ شکست صفر |
| `cooling` | `cooling` | شکست مجدد؛ cooldown نمایی تا سقف |
| هر | `invalid` | بازاعتبارسنجی دادهٔ اتصال را شکست داد |
| رکورد حذف/غیرفعال | حذف | اتصال‌های همان exit بسته می‌شوند |

`Reachable` یک status ذخیره‌شده نیست: نمای نمایشی `unknown` است که شاهد موفق
endpoint (`TransportSuccessAt`) دارد. جدول بالا و انتخاب/رتبه‌بندی فقط با status
کار می‌کنند؛ Reachable نه گیت انتخاب است و نه Healthy (§۶.۲).

`invalid`/`unsupported` برای همان نسخهٔ رکورد نهایی‌اند؛ refresh با دادهٔ درست یک
`DedupeKey` جدید می‌سازد. `destination_unconfirmed` در probe یا stream معمولی هیچ‌گاه
رکورد را cooling نمی‌کند؛ تنها استثنا **مرگ pre-byte یک CONNECT پس از proof** است که
یک نمونهٔ شکست برای همان exit ثبت می‌کند (§۶.۲) و همچنان ادعای مقصد نمی‌سازد.

**رکوردی که engine نمی‌تواند بسازد startup را متوقف نمی‌کند.** اگر یک رکورد از
validate/config engine رد شود، از فهرست dial خارج می‌شود، حذف نمی‌شود و (اگر از قبل
`invalid` نباشد) در state به `unsupported` با `StatusReason = engine_record_rejected`
تغییر می‌کند؛ فقط خطای سراسری config/هسته startup را متوقف می‌کند. `pool list` (JSON)
این رکورد را با `status` و `status_reason` نشان می‌دهد و `status` آن را در شمار
unsupported/quarantined هشدار می‌دهد. حذف آن فقط با فرمان معمول `pool remove <id>` از
طریق management socket است؛ v1 هیچ فرمان حذف آفلاین ندارد، چون startup دیگر به یک
رکورد خراب وابسته نیست.

**وضعیت مشتق‌شده برای رکورد قدیمی یا دست‌ویرایش‌شده.** state قدیمی یا ویرایش دستی
می‌تواند برای رکوردی که v1 نمی‌تواند dial کند هر statusی داشته باشد. نمای pool
هنگام خواندن و گزارش، وضعیت را مشتق می‌کند: `http` → `unsupported` با
`StatusReason = http_exit_not_verified`، هر پروتکل غیرخالی خارج از
`{vless, trojan, vmess, shadowsocks, socks5, hysteria2, http}` → `unsupported` با
`StatusReason = protocol_unsupported`، و یک رکورد ذخیره‌شدهٔ `hysteria2` با
`obfs = gecko` و رمز obfs خالی (که پیش از دروازهٔ import وارد شده) →
`unsupported` با `StatusReason = missing_obfs_password`. این حکم مشتق‌شده بر **هر**
status ذخیره‌شده
اولویت دارد — از جمله `unknown`/فیلد خالی، `cooling` (با cooldown منقضی یا فعال)،
`healthy`، و `unsupported` با دلیل کهنه مثل `engine_record_rejected` یا
`sidecar_unavailable` — و تنها استثنا
`invalid` است که وضعیت ایمنی سخت‌گیرانه‌تری است و همان `invalid` می‌ماند. برای
پروتکل‌های پشتیبانی‌شده (`vless`/`trojan`/`vmess`/`shadowsocks`/`socks5`/`hysteria2`) با تنظیمات قابل dial
هیچ‌چیز تغییر نمی‌کند و statusهای
ذخیره‌شده همان معنای قبلی را دارند. رکورد قدیمی `vmess`/`shadowsocks` که با
دلیل کهنهٔ `protocol_unsupported` ذخیره شده، چون status ذخیره‌شده‌اش `unsupported`
است تا refresh بعدی همان وضعیت را نگه می‌دارد؛ محدودیت‌های تازهٔ `alterId`/cipher/
method در import اعمال می‌شوند و رکوردی که از آن‌ها عبور نکند به engine نمی‌رسد.
این کار **فقط در view** انجام می‌شود و state را
بازنویسی نمی‌کند: `pool list`، شمارندهٔ هشدار `status` و `doctor` همگی همین وضعیت را
می‌شمارند، رکورد از شمار `unknown`/`healthy`/`cooling` خارج و در شمار `unsupported` می‌آید، و
رکورد هرگز dial یا probe نمی‌شود. رکورد با پروتکل خالی رفتار فعلی خود را نگه می‌دارد.

**VLESS/Trojan بدون TLS به exit عمومی.** `validateRecord` هستهٔ pin‌شده این حالت را رد
می‌کند: اگر protocol غیر از SOCKS5 باشد، `security` برابر `tls` نباشد و `publicServer`
سرور را عمومی بداند (IP غیر `private`/`loopback`/`link-local`، یا دامنه‌ای که در
private-domain list هسته نیست)، رکورد ساخته نمی‌شود. این قاعدهٔ خود هستهٔ pin‌شده است، نه
سیاست مسیریابی RouteLatch؛ SOCKS5 معاف است چون adapter خودمان آن را dial می‌کند و
loopback/private/غیرعمومی مجاز می‌مانند. نتیجه در state `unsupported` با
`StatusReason = engine_record_rejected` است: `pool list` (JSON) دلیل را در
`status_reason` نشان می‌دهد و `doctor` رکورد را در شمار unsupported/quarantined هشدار
می‌دهد و به `pool list` ارجاع می‌دهد.

### ۵.۴ sanitization ورودی

رکورد فقط از allow-list ساخته می‌شود؛ کانفیگ خام هرگز اجرا نمی‌شود.

**پذیرفته:** پروتکل `vless`/`trojan`/`vmess`/`shadowsocks`/`socks5`؛ transport
`raw`/`tls`/`ws`/`grpc`/`xhttp` (با محدودیت هر پروتکل در بخش‌های بعدی)؛
security `none`/`tls`/`reality`؛ آدرس، پورت، UUID/password، `sni`, `alpn`,
`fingerprint`, `flow`، مسیر/Host برای ws/xhttp، `serviceName` برای gRPC،
`pinnedPeerCertSha256`، `verifyPeerCertByName`، و `extra` XHTTP با allow-list زیر.
`http` شناخته می‌شود ولی به‌صورت `unsupported` وارد می‌شود (نه حذف بی‌صدا).
هر `http://`/`https://` با دلیل
`StatusReason = http_exit_not_verified` و هر scheme ناشناس با
`StatusReason = protocol_unsupported` ذخیره می‌شود؛ import هرگز رکورد `unknown` برای
این پروتکل‌ها نمی‌سازد. هر رکورد قدیمی/دست‌ویرایش‌شده‌ای با این پروتکل‌ها، مستقل از
status ذخیره‌شده (به‌جز `invalid`)، در view مشتق می‌شود (§۵.۳) و state آن بازنویسی
نمی‌شود.

**REALITY (تصمیم ۲۰۲۶-۱۲-۰۲):** برای outboundهای core-backed `vless`/`trojan` روی
transportهای `raw` (tcp)، `gRPC` و `XHTTP` پذیرفته می‌شود — همان سه‌تایی که هستهٔ
pin‌شده در `security: "reality"` می‌پذیرد. `pbk`/`publicKey` باید base64url بدون
padding و دقیقاً ۳۲ بایت باشد (`invalid_reality_public_key`)؛ `sid`/`shortId` باید
حداکثر ۱۶ کاراکتر hex و می‌تواند خالی باشد (`invalid_reality_short_id`)؛ `spx` اگر
بیاید باید با `/` شروع شود و پیش‌فرض مؤثر هسته `/` است؛ `fp`/`fingerprint` باید از
جدول uTLS همان هسته باشد: مقدار خالی یعنی Chrome default، `unsafe`/`hellogolang`
با `unsupported_fingerprint` و نام ناشناخته با `invalid_fingerprint` رد می‌شوند.
همین قاعده برای security `tls` هم اعمال می‌شود و هیچ fallback به plain Go TLS
وجود ندارد. ترکیب REALITY با transport `ws` یا alias `tls`، pin/name،
ALPN صریح و `allowInsecure` پذیرفته نمی‌شود (`transport_unsupported`/`invalid_pin`/
`reality_alpn_unsupported`/`insecure_tls_removed`). engine فقط
`streamSettings.realitySettings` را از فیلدهای typed می‌سازد و هیچ fallback به
plaintext یا `tlsSettings` ندارد؛ مسیر build/dial در `internal/engine/config.go`
است. رکوردی که با verdict کهنهٔ `unsupported`/`reality_not_verified` در state
ذخیره شده تا refresh بعدی همان status را نگه می‌دارد (state بازنویسی نمی‌شود)؛
refresh دوباره آن را با قواعد بالا اعتبارسنجی می‌کند. REALITY روی `gRPC`/`XHTTP`
فقط در سطح بارگذاری config هستهٔ pin‌شده تأیید شده است؛ سلول runtime موجود فقط
`raw` را پوشش می‌دهد.

**fingerprint و fragment (D76).** اعتبارسنجی import و dial از همان جدول uTLS هستهٔ
pin‌شده استفاده می‌کند؛ نام پیش از emit به lowercase/trim نرمال می‌شود و REALITY هم
همان قاعده را دارد. `unsafe`/`hellogolang` «unsupported» هستند، نه یک fallback به
plain Go TLS. `privacy_tls_fragment=on` (پیش‌فرض off) فقط در تولید config به
`streamSettings.finalmask` با split `tlshello` تبدیل می‌شود و فقط exitهای
TCP-carried TLS/REALITY واجد شرایط را می‌گیرد: `raw`/`tls`، `ws`، `grpc`، و XHTTP
مگر ALPN دقیقاً `["h3"]` باشد (فهرست چندعضوی مثل `["h3","h2"]` روی TCP/H2 است و
واجد شرایط می‌ماند). این گزینه فقط شکل اولین نوشتن‌های TCP را عوض می‌کند؛ SNI را
پنهان/رمز نمی‌کند، padding نمی‌سازد، QUIC/UDP را پوشش نمی‌دهد و mux یا TCP Fast
Open را روشن نمی‌کند. DNS معمولی همان leak مستند D15 است و IPv6 از قبل زیر TUN
پوشش دارد؛ MAC هم در سطح TUN پنهان نمی‌شود. فعال‌سازی `privacy.tls_fragment` در
`config set`/tray هشدار می‌دهد که بعضی TLS endpointها ClientHello fragmentشده را
رد می‌کنند (مثلاً exitهای Cloudflare-fronted) و ممکن است همهٔ اتصال‌های exit
timeout شوند و pool هیچ exit سالمی نشان ندهد؛ بازگشت با خاموش‌کردن گزینه و restart
engine است.

**Shadowsocks (تصمیم ۲۰۲۶-۱۲-۰۲، D58):** شکل‌های `ss://` SIP002 با userinfo
base64 (standard/URL-safe، با/بدون padding)، SS2022 با userinfo سادهٔ
`method:password` و legacy کاملاً base64 پذیرفته می‌شوند. `method` فقط از
allow-list خود هستهٔ pin‌شده است: `aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/
`xchacha20-poly1305` (و aliasهای `chacha20-ietf-poly1305`/`xchacha20-ietf-poly1305`
و underscoreهای `aead_*`) و SS2022 `2022-blake3-aes-128-gcm`/
`2022-blake3-aes-256-gcm`/`2022-blake3-chacha20-poly1305`. method ناشناخته با
`unsupported`/`shadowsocks_method_unsupported` رد می‌شود و هیچ cipher حدسی
انتخاب نمی‌شود. password اجباری و غیرکنترلی است
(`missing_credential`/`missing_or_invalid_credential`). برای SS2022، هر بخش
`:`-جدا‌شدهٔ password باید base64 استاندارد یا raw bytes با طول دقیق کلید همان
method باشد (۱۶ برای `2022-blake3-aes-128-gcm`، ۳۲ برای `aes-256`/`chacha`)،
و `2022-blake3-chacha20-poly1305` فقط یک key می‌پذیرد؛ نقض این شکل با
`invalid`/`shadowsocks_key_invalid` رد می‌شود. این بررسی همان `ParseKey`/
`ParsePSKList` هستهٔ pin‌شده را mirror می‌کند و لازم است، چون هسته آن را در
ساخت handler (نه در بارگذاری config) اعمال می‌کند و یک رکورد بد می‌تواند
`Start` را بشکند. transport فقط `raw` و security فقط `none` است (رمزنگاری در خود
SS است)؛ `sni`/`alpn`/`fp`/`flow`/`path`/`host`/`grpc`/`pin`/`verify` روی
رکورد SS رد می‌شوند، نه نادیده گرفته شوند (`unsupported`/
`shadowsocks_setting_unsupported`). هر
plugin از جمله `obfs-local`، `v2ray-plugin` و `shadow-tls` با
`unsupported`/`shadowsocks_plugin_unsupported` رد می‌شود؛ runtime plugin وجود
ندارد و نودی که dial نمی‌شود import نمی‌شود. هر پارامتر query غیر از `plugin` هم
با `unsupported`/`shadowsocks_setting_unsupported` رد می‌شود، نه حذف بی‌صدا.
base64 خراب و فیلد اجباری غایب به
ترتیب `invalid_json` و reason موجود سرور/پورت/credential می‌گیرند. outbound
تولیدی `protocol: "shadowsocks"` با `settings.method`/`password`/`address`/`port`
مسطح است و هیچ `streamSettings` غیرلازم یا fallback ندارد.

**VMess (تصمیم ۲۰۲۶-۱۲-۰۲، D58):** `vmess://` به‌صورت base64 JSON سبک v2rayN و
profile/outbound v2rayN نوع `1` پذیرفته می‌شود. `add`/`address`، `port`، `id`
(UUID) اجباری‌اند. **`alterId` فقط صفر است:** مقدار غیرصفر یا نامعتبر با
`unsupported`/`vmess_alter_id_unsupported` رد می‌شود؛ هستهٔ pin‌شده فیلد
`alterId` ندارد و نادیده‌گرفتن آن یعنی تغییر authentication، پس import نمی‌شود.
cipher (`scy`/`security` در JSON و `security` در profile) فقط `auto`،
`aes-128-gcm` و `chacha20-poly1305` است؛ `none`/`zero`/ناشناخته با
`unsupported`/`vmess_security_unsupported` رد می‌شوند و به AUTO تبدیل نمی‌شوند.
transport `raw`/`ws`/`gRPC` با security `none` یا `tls` مجاز است؛ `reality`،
`xhttp`، flow و header obfuscation غیر-`none` رد می‌شوند
(`security_unsupported`/`transport_unsupported`/`invalid_flow`/
`vmess_header_unsupported`). `ws` از `path`/`host`، `gRPC` از serviceName (در
JSON سبک v2rayN همان `path`) و TLS از `sni`/`alpn`/`fp` و همچنین
`pinSHA256`/`pinnedPeerCertSha256`/`verifyPeerCertByName` استفاده می‌کند؛ فیلد
نامرتبط با transport رد می‌شود، نه حذف. **استثنای باریک (اصلاحیهٔ ۲۰۲۶-۱۲-۰۲):** فقط
برای VMess روی transport `raw` با header type `none`، `host` غیرخالی نادیده گرفته
می‌شود و در رکورد ذخیره نمی‌شود؛ هستهٔ pin‌شده در این ترکیب هیچ stream setting برای
host نمی‌سازد (`infra/conf/vmess.go`، `infra/conf/transport_method.go`) و host فقط با
header `http` معنا دارد که از قبل رد می‌شود. `path` روی `raw`، `host` روی `gRPC` و هر
header غیر-`none` (`vmess_header_unsupported`، شامل
`streamSettings.tcpSettings.header.type`) همچنان رد می‌شوند؛ کلاس تازه‌پذیرفته‌شده فقط
host معتبر و بی‌اثر روی `raw` است. `host` روی `raw` فقط برای VMess این استثنا را دارد:
VLESS/Trojan روی `raw` از قبل `host` را می‌پذیرند و در `DedupeKey` نگه می‌دارند (رفتار
قبلی، خارج از این استثنا)، و Shadowsocks/SOCKS5/hysteria2 همچنان `host` را رد می‌کنند
(در import یا engine). برای رکوردی که
هنوز رد می‌شود، دلیل ممکن است اولین بررسی بعدی باشد که شکست می‌خورد (مثلاً host بدشکل
با `invalid_host_header` به‌جای `transport_unsupported`)؛ این استثنا سیاست «رد، نه
حذف» را برای فیلد مؤثر ضعیف نمی‌کند. `allowInsecure` بدون pin/name همان
قرنطینهٔ `insecure_tls_removed` را دارد، ولی با pin/name، verification روشن
می‌ماند و downgrade نادیده گرفته می‌شود (D18)، همان رفتار VLESS/Trojan. base64
خراب `invalid_json` و فیلد غایب reasonهای موجود را می‌گیرد. outbound
تولیدی `protocol: "vmess"` با `settings.{id,security,address,port}` مسطح و **بدون**
`alterId` است.

**حذف‌شده و شمارش‌شده (بدون اجرا):** کلیدهای ریشه‌ای `routing`, `dns`, `api`, `env`,
`inbounds`, `observatory`, `policy`, `stats`, `reverse`, `fakedns`, `log`؛ `mux` (v1
بدون mux؛ حذف با پیام)؛ هر `*File`/مسیر فایل محلی؛ هر `*_script`/`*Script`؛
`headers` تکراری/بزرگ؛ کلیدهای ناشناخته.

**رد رکورد (نه فقط حذف):** `proxySettings` یا `sockopt.dialerProxy` (وابستگی به outbound
دیگر)، `balancerTag`، `tlsSettings.certificates[].certificateFile` یا هر مسیر فایل، عمق JSON
> ۸، کلید > ۱۲۸، مقدار رشته‌ای > ۸ KiB، کل کانفیگ > ۲۵۶ KiB. ورودی
`allowInsecure`/`insecure` رکورد را `unsupported` با
`StatusReason = "insecure_tls_removed"` می‌کند؛ هیچ مسیر پذیرش/رضایتی وجود ندارد و
رکورد هرگز dial نمی‌شود (D18، R-12). اگر همان لینک `pinnedPeerCertSha256` هم دارد،
pin اعمال می‌شود، verification روشن می‌ماند و رکورد پذیرفته می‌شود؛ نادیده‌گرفتن
`allowInsecure` در import notice گزارش می‌شود.
در عوض `pinnedPeerCertSha256` و `verifyPeerCertByName` در allow-list هستند: **pin/name
constraint با verification روشن**، نه استثنای ناامن.

**allow-list `extra` XHTTP** (نام فیلدها از هستهٔ pin‌شده): `host`, `path`, `mode`,
`headers` (≤۱۶ جفت، نام token معتبر، بدون CR/LF)، `xPaddingBytes`, `noGRPCHeader`,
`noSSEHeader`, `scMaxEachPostBytes`, `scMinPostsIntervalMs`, `scMaxBufferedPosts`,
`scStreamUpServerSecs`, `xmux` (فقط `maxConcurrency`, `maxConnections`, `cMaxReuseTimes`,
`hMaxRequestTimes`, `hMaxReusableSecs`, `hKeepAlivePeriod`). `downloadSettings` و
`h2Params` و هر کلید ناشناس رد می‌شوند: `downloadSettings` یک StreamConfig کامل با
security/sockopt خودش است. موفقیت config builder شاهد sandbox نیست.

**obfs هیستریا۲:** `obfs` اختیاری است و نبودنش رکورد را تغییر نمی‌دهد. از دو نوع
پذیرفته‌شده، `salamander` و `gecko`، هر دو به `obfs-password` غیرخالی نیاز دارند؛
`gecko` بدون رمز یا با رمز خالی همان‌جا در import با `invalid` و
`StatusReason = missing_obfs_password` رد می‌شود، چون sing-box v1.14.4 کانفیگ
hysteria2 را با رمز خالی obfs با خطای «missing obfs password» رد می‌کند و چنین
رکوردی نباید به engine برسد. `salamander` بدون رمز رفتار پیشین خود را نگه می‌دارد
(`invalid` با `invalid_obfs`) و نوع obfs ناشناخته هم همان `invalid_obfs` است. همین
دروازه برای outbound JSON هیستریا۲ (بخش ۵.۸) هم اعمال می‌شود. اگر رکورد gecko بدون
رمز پیش از این دروازه در state ذخیره شده باشد، نمای pool آن را
`unsupported`/`missing_obfs_password` مشتق می‌کند (بخش ۵.۳)، probe و dial نمی‌شود،
از کانفیگ sidecar کنار گذاشته می‌شود و exitهای سالم hysteria2 کار خود را ادامه
می‌دهند؛ state بازنویسی نمی‌شود. hysteria2 از طریق sidecar روی QUIC/UDP dial می‌شود
و پورت TCP آن endpoint انتقال نیست؛ پس transport probe مبتنی بر TCP برای این
پروتکل شاهد معتبر نیست و اجرا نمی‌شود (نه در rotation/measureTransport و نه در
`pool.scan`). شاهد صادق آن فقط egress از pool با target است؛ بدون target رکورد
sidecar «unverified» می‌ماند و هرگز به‌عنوان checked یا cooling شمرده نمی‌شود (§۶.۱،
§۶.۴).

### ۵.۵ TLS ناامن (D18) و pin

هیچ واحد/فرمان/فیلد رضایتی در v1 وجود ندارد. دلیل: هستهٔ pin‌شده `allowInsecure` را
حذف کرده و هیچ راهی برای خاموش‌کردن verification در outbound VLESS/Trojan نیست؛
پذیرش کاربر نمی‌تواند رکورد را قابل dial کند، پس prompt و state مرده است.

- رکورد skip-verify در همان import `unsupported` می‌شود؛ برچسب قرنطینه به‌صورت پرچم
  `insecure_tls` و دلیل پایدار `insecure_tls_removed` باقی می‌ماند، با hint: «لینک را با
  گواهی معتبر یا `pinnedPeerCertSha256` جایگزین کن». دلیل و پرچم در `pool list`،
  `status` و `doctor` دیده می‌شود؛ اتصالی ساخته نمی‌شود و هیچ تنظیم امنیتی تغییر نمی‌کند.
- `pinnedPeerCertSha256` و `verifyPeerCertByName` (هر دو در هستهٔ pin‌شده پشتیبانی
  می‌شوند) پذیرفته می‌شوند، فرمتشان validate می‌شود و verification روشن می‌ماند. این **pin است، نه استثنای ناامن**: فقط همان
  گواهی/نام پذیرفته می‌شود و هیچ رکورد دیگری را تحت تأثیر قرار نمی‌دهد.
- بازگرداندن مسیر رضایت فقط زمانی مجاز است که یک استثنای محدود، قابل‌مشاهده و
  قابل‌لغو واقعاً قابل پیاده‌سازی باشد؛ آن زمان نیازمند قرارداد جدید است (R-14).
- REALITY گواهی مقصد را pin نمی‌کند و مسیر آن `allowInsecure` نیست؛ ترکیب REALITY
  با `pinnedPeerCertSha256`/`verifyPeerCertByName` یا `allowInsecure` رد می‌شود و
  هیچ fallback به TLS یا plaintext ندارد. قواعد D18 برای بقیهٔ امنیت‌ها بدون تغییر
  است.

### ۵.۶ محدودیت fetch اشتراک

| محدودیت | مقدار |
| --- | --- |
| اندازهٔ بدنه | ۴ MiB |
| اتصال / کل | ۱۰s / ۳۰s |
| redirect | حداکثر ۳، فقط http/https؛ تغییر host → حذف Authorization/Cookie |
| پروکسی محیط | هرگز (`Proxy: nil`)؛ TLS verification روشن |
| رکورد در هر منبع | ۲۰۰۰ |
| non-2xx | `source_fetch`؛ pool قبلی دست‌نخورده |

پارس: بدنهٔ base64 (standard/URL-safe، با/بدون padding) یا فهرست لینک خط‌به‌خط؛ اگر
اولین بایت غیرفاصله `<` باشد (HTML) → خطا، نه «منبع خالی». هیچ محتوایی اجرا یا fetch
نمی‌شود؛ فقط رشته‌ها parse می‌شوند. تعداد خطای هر رکورد در خروجی گزارش می‌شود.

### ۵.۷ refresh اتمیک و آخرین دادهٔ سالم

یک `Store.Mutate` برای کل refresh: ساخت مجموعهٔ جدید از منبع(ها) → validate/sanitize →
merge بر اساس `DedupeKey` → commit. اگر یک منبع شکست بخورد، snapshot قبلی همان منبع
دست‌نخورده می‌ماند و خروجی `ok=false` با دلیل می‌دهد. صفر رکورد معتبر بدون
`--allow-empty` خطاست، نه پاک‌کردن pool. pool سالم قبلی هرگز به‌خاطر HTML/خطای شبکه
از دست نمی‌رود. اگر `Origin`/`Kind` یک منبع بین خواندن و mutation عوض شود (repoint
هم‌زمان)، نتیجهٔ آن منبع دور ریخته می‌شود و رکورد/خطای مسیر قدیمی commit نمی‌شود.

### ۵.۸ v2rayN

- **مرجع schema:** `2dust/v2rayN` tag `7.9.3` (commit `064a04f`)،
  `v2rayN/ServiceLib/Models/ProfileItem.cs` و `Enums/EConfigType.cs`
  (`VMess=1, Custom=2, Shadowsocks=3, SOCKS=4, VLESS=5, Trojan=6, Hysteria2=7,
  TUIC=8, WireGuard=9, HTTP=10`). پروفایل‌ها در `guiNDB.db` (SQLite) و تنظیمات اپ در
  `guiNConfig.json` هستند.
- **v1 می‌پذیرد:** فایل متنی لینک‌های share (یک در هر خط، یا blob base64) و خروجی
  export خود v2rayN. VLESS/Trojan/SOCKS5 نگاشت می‌شوند؛ REALITY برای
  VLESS/Trojan با فیلدهای `pbk`/`sid`/`spx` و `security=reality` نگاشت می‌شود
  (تصمیم ۲۰۲۶-۱۲-۰۲). **VMess (نوع `1`) و Shadowsocks (نوع `3`) هم نگاشت
  می‌شوند (D58):** برای VMess، `id` به UUID، `alterId` فقط صفر، `security` به
  cipher مجاز (`auto`/`aes-128-gcm`/`chacha20-poly1305`) و `streamSecurity` به
  security انتقال نگاشت می‌شود؛ برای Shadowsocks، `id`/`password` به password و
  `security`/`method` به method مجاز نگاشت می‌شود. `network`/`headerType`/`path`/
  `requestHost`/`sni`/`alpn`/`fingerprint` مثل profileهای دیگر اعتبارسنجی
  می‌شوند؛ `alterId` غیرصفر، cipher `none`، method ناشناخته، plugin و فیلدهای
  ناسازگار با transport با reason مستقل رد می‌شوند (نه حذف بی‌صدا). برای VMess با
  `network=tcp` و `headerType=none`، `requestHost` مطابق استثنای §۵.۴ نادیده گرفته
  می‌شود (دلیل رد نمی‌دهد)؛ `headerType` غیر-`none` و همچنین
  `streamSettings.tcpSettings.header.type` غیر-`none` در شکل nested همچنان
  `vmess_header_unsupported` است. outbound
  objectهای `protocol: "vmess"` و `protocol: "shadowsocks"` هم از همان allow-list
  خوانده می‌شوند. HTTP و بقیهٔ انواع `unsupported` می‌شوند.
- **v1 نمی‌پذیرد:** `guiNDB.db` (نیازمند driver جدید) و `guiNConfig.json` (تنظیمات اپ:
  inbound/routing/TUN و ...). پیام: «لینک‌ها را export کن»؛ exit `7`. هیچ driver یا
  خواندن SQLite اضافه نمی‌شود.
- **فقط‌خواندنی:** importer هرگز فایل v2rayN را نمی‌نویسد، قفل نمی‌کند و پوشهٔ آن را
  تغییر نمی‌دهد؛ فقط مسیری که کاربر می‌دهد خوانده می‌شود.

### ۵.۹ export و backup

`pool export` به‌طور پیش‌فرض رکوردهای **redacted** (بدون credential و بدون URL منبع)
می‌دهد. بازسازی share link فقط با `--with-secrets --out <file>` صریح، فایل `0600`،
هشدار روی stderr و بدون چاپ در stdout انجام می‌شود.

## ۶. probe و سلامت

### ۶.۱ نوع‌ها و triggerها

| نوع | چه می‌سنجد | triggerهای مجاز |
| --- | --- | --- |
| `transport` | فقط endpoint خروجی: TCP و در صورت نیاز TLS/pin؛ برای REALITY فقط TCP endpoint (بدون ادعای handshake یا هویت REALITY)؛ برای پروتکل sidecar (hysteria2) اجرا نمی‌شود چون endpoint آن QUIC/UDP است | startup، rotation، rerank، manual، after-failure |
| `egress` | dial از exit به هدف پیکربندی‌شده + اولین بایت (یا برای `tls://` یک handshake کامل)؛ شاهد صادق sidecar | manual (scan هم user-initiated است و از همین trigger استفاده می‌کند)، rerank، rotation (اگر هدف تعریف شده) |
| `direct_tcp` | اتصال مستقیم به مقصد، بدون بایت برنامه | failure (تشخیص)، manual |
| `direct_tls` | TLS مستقیم با SNI و verification کامل | failure (تشخیص)، manual |
| `direct_http` | TCP + TLS با SNI/verification کامل + `GET /` حداقلی ثابت (بدون cookie/auth/query/body) و دنبال‌کردن تا ۳ redirect مجاز D93 (۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸؛ هر hop TLS تازه، فقط HTTPS:443 و دامنهٔ واجد شرایط، Location یکتا، بدون query/fragment/userinfo؛ زنجیرهٔ نامعتبر/غیرمجاز/loop/سقف `unconfirmed` غیرشاهد)؛ status نهایی برای دامنه:443؛ ۴۰۳/۴۵۱ outcome `forbidden` و `eligible=true`، شکست transport در TLS پس از TCP موفق (`timeout`/EOF/reset/premature close) outcome `tls_blocked` و غیر-Eligible (کاندید D86)؛ alert/گواهی/پروتکل/نسخه/record نامعتبر و HTTP غیر۴۰۳/۴۵۱/خطای HTTP پس از TLS غیرشاهد (D85/D86/D93) | failure (trigger مشاهدهٔ TLS مستقیم / تشخیص)، manual |
| `pool_http` | همان `GET /` و زنجیرهٔ redirect مجاز D93 از مسیر pool با یک exit انتخاب‌شده و fence/PolicyVersion جدا از health؛ `accessible` فقط با TLS کامل و status نهایی HTTP غیر۴۰۳/۴۵۱؛ `forbidden` با ۴۰۳/۴۵۱؛ redirect غیرقابل‌دنبال‌کردن `unconfirmed`؛ هیچ cooling/health attribution ندارد (D85/D86/D93) | failure (فقط تأیید پس از `direct_http` forbidden/tls_blocked یا `direct_tls` tls_blocked در diagnose/recheck)، manual |

نوع probe به نوع مقصد وابسته است: hostname → `direct_tcp` و در صورت شکست TLS یا پورت
۴۴۳ → `direct_tls` با SNI همان نام و verification کامل؛ برای دامنهٔ ۴۴۳ تأییدنشده
در `targeted`، `direct_http`/`pool_http` طبق D85/D86 (فقط با trigger مجاز) همین TLS را
با یک `GET /` حداقلی و زنجیرهٔ redirect مجاز D93 (تا سه hop، هر hop TLS تازه، فقط
HTTPS:443/دامنهٔ واجد شرایط و بدون query/fragment/userinfo/cookie/auth/body) دنبال
می‌کنند و هیچ بایت کاربر یا درخواست اصلی کاربر را replay نمی‌کنند؛
IP بدون نام → فقط `direct_tcp` و نتیجه با برچسب «فقط همان مرحله» ثبت می‌شود (هیچ
verification خاموش نمی‌شود). `pool_http` انتخاب/health/ranking/cooldown pool را
تغییر نمی‌دهد و exit را cooling نمی‌کند؛ `Attribution` آن همیشه none است. exit
خروجی همیشه با `transport` و در صورت لزوم pin بررسی می‌شود.
probe از همان `core.Instance` فعال با tag صریح استفاده می‌کند؛ ساختن core دوم در همان
process به‌خاطر وضعیت سراسری مجاز نیست.

**retry محدود probe خودکار (D81).** job تشخیصی خودکارِ triggerشده تا
`DiagnosticProbeAttempts` (۳) دور plan مستقل (TCP، سپس TLS در پورت ۴۴۳) را با فاصلهٔ
`DiagnosticProbeRetryDelay` (۱s) تکرار می‌کند و در اولین شاهد بازتولیدشده متوقف
می‌شود. mode/rule change پیش/در/پس از wait و disable، close یا cancel دورهای بعدی را
متوقف می‌کند و ثبت evidence/مشاهده پس از probe هم eligibility جاری را دوباره
می‌سنجد. فقط probe مقصد با `Trigger=TriggerFailure` (مراحل خودکار D61/D81 و D85/D86) از cooldown مقصد per-kind معاف
است و آن cooldown را ثبت نمی‌کند؛ probe لغوشده هم cooldown مقصد per-kind ثبت نمی‌کند و پنجره از زمان شروع probe حساب می‌شود؛ `diagnose`/`recheck` دستی cooldown خود را نگه
می‌دارد و cooldown بین jobهای خودکار هم برقرار است. درخواست دستی برای یک مقصد بر
job خودکار همان مقصد اولویت دارد: candidateهای صف حذف و probe خودکار در جریان
cancel می‌شود، تا آزادشدن gate مشترک صبر می‌شود و سپس probe دستی بدون محدودیت از
cooldown خودکار اجرا می‌شود؛ تا پایان cooldown ۶۰ثانیه‌ای آن probe دستی هیچ job
خودکار برای همان مقصد پذیرفته یا اجرا نمی‌شود و cooldown دستی از زمان شروع probe
دستی حساب می‌شود. plan فقط وقتی clean است که همهٔ probeهای
آن `OutcomeSuccess` باشند و evidence نسازند؛ `tls_failure` و هر نتیجهٔ غیرموفق clean
نیست و clean قبلی را باطل می‌کند. `diagnose`/`recheck` دستی هم `cleanAt` همان مقصد
را به‌روز/باطل می‌کند و evidence بازتولیدشده ledger مشاهده را پاک می‌کند؛ پنجرهٔ
`ObservedFailureWindow` هنگام ثبت evidence دوباره روی stampها اعمال می‌شود.

**هدف‌های egress (D41).** سه شکل پذیرفته می‌شود: `host:port` و `tcp://host:port`
منتظر اولین بایت downlink می‌مانند (رفتار قبلی)، و `tls://host:port` یک handshake
کامل TLS با SNI=host و rootهای سیستم انجام می‌دهد؛ در این حالت هیچ درخواست HTTP،
بدنه یا دادهٔ برنامه فرستاده نمی‌شود. scheme ناشناخته، پورت ۰، target بدشکل و IP
نامشخص رد می‌شوند. hostname بدون resolve محلی به exit داده می‌شود؛ RouteLatch فقط
نام سرور exit را برای dial خودش resolve می‌کند. بدون target، scan/rotation فقط
شاهد transport و گروه Reachable می‌سازد و Healthy از شواهد استفادهٔ واقعی می‌آید؛
پس بدون target هیچ promotion خودکار healthy وجود ندارد و تعداد healthy قابل‌ساخت
خودکار نیست. با target، sweep خودکار egress-only است (پایین، D57).

پیکربندی پیش‌فرض دو target فعال دارد: `tls://cloudflare.com:443` و
`tls://www.gstatic.com:443`. این‌ها مقصد ثالث پیش‌فرض، اما مستند و قابل‌حذف‌اند؛
فهرست صریحاً خالی (`"targets": []`) خالی می‌ماند و `config set probes.targets ''`
پیش‌فرض‌ها را پاک می‌کند. پیامد حریم خصوصی صریح است: هر exit که در scan/rotation
بررسی می‌شود با این دو endpoint تماس می‌گیرد و آن‌ها آدرس IP خروجی را می‌بینند؛
هیچ مقصد کاربر یا دادهٔ درخواست فرستاده نمی‌شود. این تصمیم invariant قبلی «اپ
هرگز مقصد ثالث اختراع نمی‌کند» را آگاهانه به «مقصد پیش‌فرض مستند، قابل‌مشاهده،
فقط handshake و قابل‌حذف» تغییر می‌دهد.

**مدیریت healthy بدون سقف (D57).** هیچ سقف/رزرو عددی برای healthy وجود ندارد: هر exit
با شاهد مثبت egress در healthy می‌ماند و sweep خودکار همهٔ رکوردهای probeable غیرhealthy
را (در حد بودجهٔ هر چرخه) promote می‌کند. در هر تیک ۳۰ثانیه‌ای، اگر رکورد غیرhealthy
وجود داشته باشد، مسیر سریع حداکثر ۴ egress probe با بودجهٔ ۲۰s و timeout
`min(config, 5s)` اجرا می‌کند؛ یک exit حداکثر هر ۶۰s در این مسیر تلاش می‌شود و پس از
دو شکست بازبینی، حداکثر هر ۱۵ دقیقه. این backoff فقط وقتی healthy>0 است؛ با
healthy=0 تلاش ۶۰s ادامه دارد تا recovery به تعویق نیفتد. رکورد coolingِ دارای
cooldown فعال در مسیر سریع کنار گذاشته می‌شود و به sweep/نگهبان می‌ماند. این مسیر فقط با target و در targeted/all-proxy
اجرا می‌شود و هیچ mode/rule/`PolicyVersion`/listener/engine/اتصال زنده‌ای را تغییر
نمی‌دهد. تعریف `healthy`/`degraded`/`empty` و اولویت healthy در انتخاب خودکار
دست‌نخورده است.

**بازبینی و تنزل (D57).** تازگی با `LastEgressSuccessAt` سنجیده می‌شود، نه با موفقیت
transport. healthyی که شاهد مثبت آن از ۱۵ دقیقه قدیمی‌تر است دوباره egress-probe می‌شود
(در حد batch؛ pool بزرگ‌تر از batch قدیمی‌ترین‌ها را دور می‌زند و تازگی best-effort است).
شکست خودکار egress با `tls_failure`، timeout اولین بایت یا `destination_unconfirmed`
(EOF پیش از بایت) **قابل‌انتساب به exit نیست** و cooling نمی‌سازد؛ اما چون شاهد مثبت
egress تولید نکرده، `egress_check_failures` را بالا می‌برد و پس از ۲ شکست پیاپی
`healthy` را به `unknown` می‌برد. رکورد usable می‌ماند، cooldown ندارد و با یک شاهد
مثبت بعدی healthy می‌شود. شکست قابل‌انتساب (exit_unreachable/handshake_rejected/timeout
فاز dial) همچنان cooling می‌سازد. probe دستی/rerank با شکست غیرقابل‌انتساب تنزل
نمی‌دهد؛ فقط مسیر خودکار rotation.

**نسخهٔ سیاست probe دستی (D56).** probe دستی (`pool.test`/`pool.scan` با trigger manual) exit را
صریح pin می‌کند و نسخهٔ سیاست را هنگام dial از سیاست جاری می‌گیرد، نه از snapshot ابتدای صفحه؛
بنابراین تغییر mode در میانهٔ یک scan بقیهٔ probeهای همان صفحه را stale/canceled نمی‌کند. fence
همچنان برقرار است: exit حذف یا unusableشده (invalidated با نوشتن سیاست، نه cooling سلامت)
رد می‌شود و dialی که از یک commit مسیرعوض‌کننده عبور کند revalidate می‌شود؛ commit
سازگار/audit-only (مثل `pool select`) می‌تواند dial را نگه دارد. نتیجهٔ ردشده
canceled/بدون‌شاهد می‌ماند. rotation و مسیرهای خودکار نسخهٔ batch خود را نگه می‌دارند.

**ترتیب پوشش sweep (۲۰۲۶-۱۱-۳۰؛ ترکیب egress در ۲۰۲۶-۱۲-۰۱).** با target، صف
egress شامل healthyهای کهنه و همهٔ رکوردهای non-healthy است؛ healthy تازه کنار
گذاشته می‌شود. ترتیب «بدون شاهد، سپس قدیمی‌ترین شاهد egress، سپس آخرین تلاش واقعی»
است و هر request یک target چرخشی می‌گیرد، بنابراین promotion و بازبینی سهم یکسانی
دارند و یک target خاص کل صف را نمی‌گیرد. بدون target، صف transport همان ترتیب قبلی
(بدون شاهد، سپس قدیمی‌ترین شاهد/تلاش) را دارد و رکورد `RequiresSidecar`
(hysteria2) کنار گذاشته می‌شود چون endpoint TCP صادقانه ندارد. زمان آخرین تلاش
فقط در حافظه نگه داشته می‌شود و با رکوردهای حذف‌شده هرس می‌شود. یک probe که شروع شده
ولی نتیجهٔ آن canceled است هیچ healthی نمی‌نویسد ولی همچنان رکورد را از سر batch عقب
می‌برد؛ نتیجهٔ غیرقابل‌انتساب در حالت خودکار egress همان `egress_check_failures` را
بالا می‌برد (بالا). این ترتیب یک property زمان‌بندی است، نه شاهد سلامت یا مجوز cooling.

### ۶.۲ انتساب شواهد

- **مثبت:** بایت برگشتی از تونل (downlink > 0) یعنی مسیر کار کرد → نمونهٔ موفق و EWMA.
- **شاهد endpoint:** موفقیت transport فقط endpoint را ثابت می‌کند؛
  `TransportLatencyMS` و `TransportSuccessAt` ثبت می‌شوند، cooldown پاک می‌شود و
  status `unknown` می‌ماند. همین ترکیب در منو «Reachable · tcping checked» است و
  تأخیر واقعی exit از همین RTT می‌آید. شکست انتسابی transport شواهد endpoint قبلی
  را پاک می‌کند؛ موفقیت transport هرگز Healthy نمی‌سازد. برای egress، handshake
  کامل TLS معادل بایت برگشتی است؛ handshake دریافت‌شده اما ناموفق
  (`tls_failure`) و timeout قابل انتساب به exit نیستند و cooling نمی‌سازند.
- **منفی قابل انتساب:** `exit_unreachable`، `handshake_rejected` و `timeout` فاز dial.
  این‌ها cooling می‌سازند.
- **بازبینی خودکار egress (D57):** `tls_failure`، timeout اولین بایت و
  `destination_unconfirmed` (EOF پیش از بایت) در trigger خودکار rotation شاهد مثبت
  تولید نمی‌کنند؛ `egress_check_failures` را بالا می‌برند و پس از ۲ شکست پیاپی
  `healthy` را به `unknown` می‌برند، بدون cooldown و بدون خارج‌کردن از usable. شکست
  قابل‌انتساب همان قاعدهٔ cooling را دارد. probe دستی/rerank و canceled/local_outage/
  refused/DNS/internal این شمارنده را تغییر نمی‌دهند.
- **نمونهٔ pre-byte یک CONNECT:** اگر exit پس از proof و پیش از اولین بایت مقصد تونل را
  ببندد، یک نمونهٔ شکست برای همان exit ثبت می‌شود (kind `destination_unconfirmed`) و
  cooling می‌سازد. این «exit نتوانست تونل را تا بایت اول نگه دارد» است، نه «مقصد
  refused/در دسترس است»؛ محدودیت ثبت‌شده: مقصدی که خودش پیش از بایت اول می‌بندد هم
  همین اثر را دارد و می‌تواند exitهای تلاش‌شده را cooling کند.
- `destination_unconfirmed` در probe/stream معمولی (بدون پنجرهٔ CONNECT) نه cooling
  می‌سازد و نه موفقیت؛ در آمار «بدون شاهد» ثبت می‌شود (T1: علت مقصد در VLESS/Trojan
  قابل تفکیک نیست). پیامد صریح: UUID/password غلط یا خروجی کاملاً مرده هم در همین دسته
  می‌ماند و ممکن است تا اولین شاهد مثبت «healthy» نشود ولی cooling هم نشود؛
  `pool real-delay --target` ابزار کاربر برای جداکردن این حالت است.
- انتساب در `ProbeResult.Attribution` حمل می‌شود: فقط `exit` اجازهٔ cooling می‌دهد،
  `local_outage` هرگز exit را مقصر نمی‌کند و `none` یعنی هیچ شاهد سطح exit وجود ندارد
  (probe مستقیم مقصد، stream تأییدنشده، توقف پس از dial). این فیلد جای پارامتر خارج از
  قرارداد را گرفته و تنها دروازهٔ انتساب است؛ تصمیم سلامت همچنان outcome و failure kind
  را هم می‌بیند.
- probe مستقیم فقط برای تشخیص است و هرگز مبنای انتخاب exit نیست.

### ۶.۳ رفتار در حالت‌ها

| حالت | probe خودکار | دستی |
| --- | --- | --- |
| هدفمند | با target: sweep egress خودکار (۱۰ دقیقه، حداکثر ۱۰۰، بازبینی ۱۵دقیقه‌ای، promotion بدون سقف) + مسیر سریع حداکثر ۴تایی در هر ۳۰s؛ بدون target: transport (startup + چرخهٔ ۱۰ دقیقه‌ای + after-failure). در usable=0 نگهبان D48 فوراً و سپس هر ۶۰s (با target egress-first) و تا recovery sweep عادی skip می‌شود؛ از D70 همین نگهبان در healthy=0 (با usable>0) هم در tick عادی هر ۶۰s اجرا می‌شود و تا اولین exit سالم ادامه می‌دهد. egress/rerank دستی همچنان مجاز | `diagnose`/`recheck`، `pool tcping` و `pool real-delay` مجاز؛ `pool.scan` با trigger manual اجرا می‌شود و رکورد sidecar بدون target را `skipped` می‌شمارد |
| همه از پروکسی | همان مسیر خودکار targeted (با target egress-first، بدون target transport، مسیر سریع و نگهبان D48) | `pool tcping` و `pool real-delay` (manual) مجاز؛ `diagnose`/`recheck` با `policy_denied` رد می‌شوند و پیشنهادی ساخته نمی‌شود |
| همه مستقیم | هیچ probe خودکار (نه pool، نه تشخیص، نه نگهبان D48)؛ health با تاریخ کهنه نمایش داده می‌شود | `pool tcping` و `pool real-delay` با trigger دستی در همین حالت هم اجرا می‌شوند و هیچ سطح هشدار قابل‌نمایشی برای «ترافیک از pool می‌رود» وجود ندارد؛ تشخیص دستی و پیشنهاد ممنوع (`policy_denied`) |
| متوقف | probe و worker و نگهبان وجود ندارد؛ listenerها بسته‌اند | management socket پاسخ می‌دهد: `status`/`rules list`/`pool list` exit `0` با `mode=stopped`؛ `env`/`exec` و `pool tcping`/`pool real-delay` → exit `3`؛ خروج از stopped فقط با process جدید |

گیت تشخیص برای مسیر خودکار هم همین است: `evaluate` و `evaluateHTTPS` (D85/D86) در all-proxy و all-direct و
stopped پیش از هر probe رد می‌کنند، پس هیچ پیشنهاد یا مقایسهٔ پنهان مستقیم/پروکسی
ساخته نمی‌شود (D37). TUN گیت نیست؛ targeted با یا بدون TUN مجاز است. D21 در همهٔ
این حالت‌ها برقرار است و با تست رگرسیون بررسی می‌شود. در targeted، trigger مشاهدهٔ
TLS مستقیم دامنه:443 طبق D85/D86 علاوه بر مسیرهای timeout/D61 یک job `direct_http`
(و در صورت ۴۰۳/۴۵۱ یا `outcome=tls_blocked` یک `pool_http` تأییدی؛ `tls_blocked` خام
غیر-Eligible است و فقط پس از تأیید pool شاهد می‌سازد) در همان diagnostic worker
اضافه می‌کند؛ صف/هم‌زمانی همان سقف‌ها را دارد و state/health/selection را تغییر
نمی‌دهد.

**مرز `pool.scan` و چرخهٔ health:** این workerها فقط شاهد سلامت و خلاصهٔ cacheشده را
(در یک mutation) می‌نویسند و mode، انتخاب خودکار/`selected_exit`، `PolicyVersion`،
listenerها و چرخهٔ عمر engine را تغییر نمی‌دهند. پس scan نمی‌تواند مسیر هیچ درخواستی را
عوض کند: در targeted مقصد بدون قانون در تمام مدت scan و در نبود exit قابل‌استفاده از
direct می‌ماند، all-direct هیچ اثری از pool نمی‌گیرد، و مقصد تأییدشدهٔ TCP همچنان
`pool_unavailable` و fail-closed است. یک اتصال direct زندهٔ موجود هم در scan بسته
نمی‌شود.

**ردیف‌های `skipped` در scan.** `pool.scan` هر exit دیده‌شده را یا probe می‌کند یا —
اگر probe صادقانه ممکن نباشد (رکورد sidecar بدون target، یا رکوردی که دیگر در pool
نیست) — در `skipped` می‌شمارد، بدون نوشتن health و بدون cooling. `tested` فقط exitهای
واقعاً probe‌شده را می‌شمارد و cursor با هر دو جلو می‌رود، پس scan در batch بعد گیر
نمی‌کند. `skipped` یک فیلد additive است و وقتی صفر است از payload حذف می‌شود
(`omitempty`)؛ نبودنش یعنی صفر، نه «نامعلوم». job «Test real delay» این دو را تفکیک می‌کند: نتیجه `Real delay finished (T of N
exits; K unverified: no egress target)` است و اگر pool غیرخالی باشد و `T=0` باشد job
شکست می‌گوید، نه «Real delay finished»؛ pool خالی `Real delay finished (0 exits)` است. `pool tcping` بدون target هم رکوردهای sidecar را رد می‌کند و برای
`--exit` صریحِ sidecar بدون target یک خطای usage روشن می‌دهد که
`pool real-delay --exit <id> --target <host:port>` را می‌خواهد. اگر تنها exitهای usable از نوع
hysteria2 باشند و targetی داده نشده باشد، پیام صریح می‌گوید pool قابل استفاده است ولی
endpoint TCP ندارد و باید با egress target تست شود (`pool real-delay --target <host:port>`)؛ پیام
«no usable exit» فقط وقتی می‌آید که مجموعهٔ usable واقعاً خالی باشد.

خاموش‌کردن `diagnostics.enabled` صف را لغو می‌کند (`CancelQueued`)، ledger مشاهده‌های timeout
(D81) را پاک می‌کند، پیشنهاد جدید نمی‌سازد،
probe مقصد جدید را متوقف می‌کند؛ health pool و فرمان دستی مستقل می‌مانند (D09).

### ۶.۴ اعداد انتخاب

| پارامتر | مقدار | منطق |
| --- | --- | --- |
| cooldown پایه | ۶۰s | اولین شکست transport |
| رشد | ×۲ تا سقف ۱۵ دقیقه | پس از ۴ شکست متوالی به سقف |
| بازنشانی | موفقیت | شمارنده صفر |
| EWMA latency | α = ۰٫۳ | نمونهٔ جدید وزن بیشتر |
| شاهد استفادهٔ واقعی | حداکثر ۱ نمونه در ثانیه برای هر exit | اولین بایت برگشتی از تونل واقعی؛ coalescing تا هر اتصال یک fsync نسازد |
| حد سوییچ | بهبود ≥ ۲۰٪ و ≥ ۲ نمونهٔ موفق | D16: ضد flapping |
| حد اقامت | ۵ دقیقه | بین دو سوییچ |
| deadline probe | ۲۰s کل، ۸s انتظار اولین بایت/handshake | dial ≤۱۰s + first byte ≤۸s |
| batch `pool.test` (`pool tcping`/`pool real-delay --target`) | همهٔ exitهای usable که transport probe می‌تواند بسنجد (بدون target، sidecar کنار می‌رود)؛ `--limit N` فقط N مورد اول؛ هر برش با `cursor`/`next_cursor` پایدار ادامه‌دار است و caller تا پایان می‌پیماید | بودجهٔ probe ۸ دقیقه و deadline سوکت ۱۰ دقیقه در هر برش؛ `next_cursor` کلید `(Order, ID)` یا نبودن=پایان؛ برش قطع‌شده cursor را پیش از exit قطع‌شده نگه می‌دارد و شاهد ناقص/cooling نمی‌نویسد؛ `truncated` فقط قطع واقعیِ نهایی |
| batch چرخهٔ خودکار | ۱۰۰ exit | با target egress-only و healthy تازه skip؛ بدون target transport؛ unseen/قدیمی‌ترین شاهد سپس آخرین تلاش |
| بودجهٔ چرخهٔ خودکار | ۵ دقیقه | فقط شروع probe تازه را می‌بندد؛ باقی‌مانده دست‌نخورده برای چرخهٔ بعد |
| هم‌زمانی چرخه | ۲ (همان healthSem) | استخر کارگر محدود؛ چرخه بعدی روی قبلی سوار نمی‌شود |
| بازبینی healthy | شاهد مثبت egress قدیمی‌تر از ۱۵ دقیقه | تازگی از `LastEgressSuccessAt`؛ در حد batch، قدیمی‌ترها اول (best-effort برای pool بزرگ) |
| تنزل بازبینی | ۲ شکست پیاپی غیرقابل‌انتساب | `healthy` → `unknown` (نه cooling)؛ usable می‌ماند؛ شاهد مثبت بعدی healthy |
| مسیر سریع replenish | هر ۳۰s، حداکثر ۴ egress، بودجهٔ ۲۰s | بدون سقف healthy؛ فقط با target و targeted/all-proxy؛ cooling با cooldown فعال skip؛ هر exit حداکثر هر ۶۰s و پس از ۲ شکست حداکثر هر ۱۵ دقیقه (مگر healthy=0) |
| timeout مسیر سریع | min(config, ۵s) | پاسخ سریع؛ همان healthSem |
| نگهبان دسترس‌پذیری (D48/D70) | usable=0: فوری سپس حداکثر هر ۶۰s؛ healthy=0 با usable>0: از tick عادی، حداکثر هر ۶۰s و فقط با target egress | فقط targeted/all-proxy؛ با target egress-first؛ مسیر usable=0 بین chunk دوتایی به‌محض usable>0 می‌ایستد و مسیر healthy=0 تا اولین exit سالم ادامه می‌دهد؛ بدون target مسیر healthy=0 با `retrying=false` می‌ماند و rotation عادی ادامه دارد؛ تا recovery rotation عادی فقط وقتی تلاش زمان‌بندی‌شده/usable=0 است skip می‌شود؛ انتخاب خودکار فقط روی recovery از usable=0/bootstrap/exit فعلیِ نامعتبر تازه می‌شود، نه هر تیک و نه روی گذار healthy |
| بودجهٔ تلاش نگهبان | ۳۰s | sweep کامل probeable، cooling-first با شروع چرخشی؛ باقی‌مانده در تلاش بعد |
| timeout probe نگهبان | min(config, ۵s) | پاسخ سریع برای recovery؛ همان healthSem |
| `pool.scan` | batch ۱۰۰ exit، بودجهٔ ۸ دقیقه در هر فراخوانی | cursor پایدار `(Order, ID)` با `cursor`/`next_cursor` (و `offset`/`next` legacy)؛ پیش‌چک بودجه برای همهٔ probeهای هر exit (transport + همهٔ targetها)؛ deadline مدیریتی ۱۰ دقیقه؛ `skipped` برای رکورد غیرقابل‌تأیید |
| فاصلهٔ sweep خودکار | ۱۰ دقیقه | فقط targeted/all-proxy؛ با target egress-only، بدون target transport |
| هم‌زمانی probe | health ۲، diagnostic ۱، صف ۳۲ | سقف منابع |
| نمونه/نگهداری | ۲۰۰ نمونه، ۷ روز (ring حافظه‌ای) | — |
| پیشنهاد | ۳۰ روز (TTL حافظه؛ persist نمی‌شود؛ جز فهرست صریح ریجکت همیشگی D92 در state/backup) | — |
| retry خودکار probe تشخیصی (D81) | تا ۳ دور، فاصلهٔ ۱s | فقط trigger=`failure`؛ اولین شاهد متوقف می‌کند؛ cooldown بین خودِ دستی‌ها و بین jobهای خودکار حفظ می‌شود؛ دستی بر job خودکار همان مقصد اولویت دارد و از cooldown خودکار عبور می‌کند |
| مشاهدهٔ timeout برای evidence مشاهده‌ای (D81) | ۲ مشاهده در ۱۰m؛ coalescing ۵s؛ سقف ۶۴ مقصد | فقط timeout واجد شرایط پس از probe clean؛ ledger فقط حافظه (D21) |

**نگهداری نمونه.** تاریخ نمونه‌ها (۲۰۰ نمونه و ۷ روز برای هر exit) یک ring حافظه‌ای
محدود در prober است و هرگز در `state.json` نوشته نمی‌شود. آنچه persist می‌شود خلاصهٔ
`ExitHealth` است (وضعیت، EWMA، شمارنده‌ها، cooldown و آخرین kind)؛ پس از restart همان
خلاصه بارگذاری می‌شود و نمونه‌های خام از دست می‌روند. سلامت پس از restart از sweep
egress (با target) یا transport (بدون target) و شواهد واقعی دوباره یاد گرفته می‌شود و
هیچ healthyای از ring قدیمی ادعا نمی‌شود. `last_egress_success_at` و
`egress_check_failures` هم بخشی از همین خلاصهٔ persistشده‌اند. `HealthSamplesPerExit` و `HealthRetention` همین ring را می‌بندند، نه فایل
state. پیشنهادها و شواهدشان هم فقط در حافظه‌اند: TTL ۳۰ روزه یک سقف حافظه برای سرویس
زنده است و restart هیچ پیشنهاد یا شاهدی را بازنمی‌گرداند (D21)؛ تنها استثنای صریح
D92 فهرست کاربری `rejected_proposals` است که در state/backup ذخیره می‌شود و با
`proposals un-reject` یا حذف قانون unroute پاک می‌شود.

رتبه: `healthy` پیش از `unknown`؛ درون هر bucket، EWMA صعودی، سپس ترتیب کاربر. انتخاب
دستی تا `pool select auto` پین می‌ماند و با شکست به exit دیگری سوییچ نمی‌کند.

منشأ اعداد: deadlineهای dial/probe و آستانه‌های teardown از اندازه‌گیری T1
می‌آیند. آستانه‌های رتبه‌بندی/cooldown تصمیم اولیهٔ مهندسی‌اند (T1 توزیع latency چند
خروجی را نسنجید)؛ T4 باید آن‌ها را با دادهٔ مجاز کالیبره کند و تغییرشان قرارداد جدید
است، نه تنظیم پنهان.

## ۷. سطح CLI و منو

### ۷.۱ فرمان‌ها، JSON و exit

همهٔ فرمان‌ها `--json` دارند و `Envelope` (`internal/contract/cli.go`) را با
`schema_version: 1` چاپ می‌کنند. خروجی انسانی هم به stdout می‌رود؛ هشدارها به stderr.
`run` پیش‌فرض اپ است: از ترمینال detach می‌شود، tray/GUI (طبق D26) را بالا می‌آورد و
فقط بعد از readiness برمی‌گردد. `run --headless` همان engine foreground است و تا
SIGINT/SIGTERM بلاک می‌ماند؛ همان چیزی است که unit opt-in و تست‌ها اجرا می‌کنند.
هیچ‌کدام listener جایگزین یا proxy دسکتاپ خودکار نمی‌سازند. **وضعیت:** D26 در R13
پیاده‌سازی می‌شود؛ تا آن زمان `run` فعلی foreground است و unit موجود رفتار قبلی را دارد.

`rlch` یک نام کوتاه نصب‌شده است (symlink به `routelatch`)، نه فرمان تازه؛
`argv[0]` نام فراخوانی‌شده را نشان می‌دهد، ولی گزینه‌ها/آرگومان‌ها، stdout/stderr،
JSON، exit code و معنای همهٔ فرمان‌های جدول یکی است. `routelatch` نام قراردادی و
مسیر `ExecStart` unit opt-in (`run --headless`) می‌ماند؛ اسکریپت‌ها و سرویس‌ها از
نام اصلی استفاده می‌کنند.

```json
{ "schema_version": 1, "ok": true, "command": "status", "data": { "...": "..." } }
{ "schema_version": 1, "ok": false, "command": "pool refresh",
  "error": { "kind": "source_fetch", "path": "local", "message": "subscription returned HTTP 503", "detail": { "source_id": "s-..." } } }
```

`data` دقیقاً همان کلیدهای ستون دوم است؛ دو نمونهٔ کامل:

```json
{ "mode": "targeted", "ready": true, "listeners_open": true,
  "resume_requires_restart": false, "policy_version": 7, "selected_exit": "",
  "listeners": { "http": "127.0.0.1:8317", "socks": "127.0.0.1:8318" },
  "pool": { "total": 12, "usable": 9, "healthy": 6, "usable_count": 9,
            "healthy_count": 6, "cooling": 2, "active_exit": "x-3f9a",
            "alert": { "active": false, "retrying": false } },
  "connections": { "open": 3, "dialing": 1, "proofs": { "confirmed": 0, "accepted": 2 } },
  "diagnostics": { "enabled": true, "queued": 0, "pending_proposals": 0 },
  "udp_mode": "on-block",
  "engine": { "mode": "external", "available": true, "healthy": true, "version": "26.12.22" },
  "update": { "enabled": true, "auto_install": false, "checking": false, "checked_at": "",
              "engines": [{ "engine": "xray", "current": "26.12.22", "latest": "",
                            "update_available": false, "kind": "none", "installed": false,
                            "path": "", "error": "", "confirmation_required": false,
                            "reason": "not checked yet" }] },
  "tun": { "desired": false, "state": "off", "interface": "", "dns": "direct",
           "udp": "blocked", "ipv6": false, "helper": "missing" },
  "warnings": ["1 record is unsupported: insecure_tls_removed (replace the link or use pinnedPeerCertSha256)"] }

{ "mode": "all-proxy", "policy_version": 8,
  "closed": { "count": 4, "pending": 1 }, "kept": 2, "duration_ms": 12 }
```

> فرمان‌های `tun status|on|off|setup|uninstall` در R16-E اضافه شدند؛ معنای opها،
> خطاها و exitها در §۱۰.۳ و قرارداد helper/unit در §۱۰.۴ است. `setup|uninstall`
> privileged هستند و از management socket عبور نمی‌کنند؛ از CLI با sudo یا از
> tray با `Administrator`/pkexec و argv ثابت/`--socks <configured>` اجرا می‌شوند
> (D91).
>
> شیء `tun` در `data` یک افزودهٔ schema 1 است: payload قدیمی آن را ندارد و
> مصرف‌کننده آن را nil/unknown می‌بیند. `since`/`last_error`/`detail` وقتی مقدار
> ندارند حذف می‌شوند؛ شکل کامل و معنای `helper=missing` در §۱۰.۲ است.
>
> در `tun setup|uninstall` کلید `tmpfiles` همیشه می‌آید و `allowed_uid` فقط
> وقتی می‌آید که یک uid مجازِ مالک قابل‌اثبات باقی مانده باشد (در uninstall
> idempotent بدون unit، کلید حذف می‌شود و هرگز `0` گزارش نمی‌شود).

> `status.diagnostics.pending_proposals` (D87) یک شمارندهٔ additive از پیشنهادهای
> pending در حافظهٔ سرویس است. سرویس جاری همیشه آن را به‌صورت عدد می‌فرستد؛ payload
> قدیمی‌تر کلید را ندارد و مصرف‌کننده آن را «نامعلوم» می‌بیند (نه صفر واقعی). تغییر
> این شمارنده به tray اجازه می‌دهد فهرست پیشنهادها را در همان poll دوثانیه‌ای status
> تازه کند؛ نبود یا ثابت‌بودن آن cadence معمول ۱۵ثانیه‌ای list را تغییر نمی‌دهد.

| فرمان | `data` (خلاصه) | exitهای ممکن | معادل منو |
| --- | --- | --- | --- |
| `run [--headless]` | پیش‌فرض: `pid, listeners, log, already_running?` یا `state/reason`؛ `--headless`: `listeners` در shutdown | 0، 1، 2، 4، 6، 7، 8، 9، 10، 12 | «Start app with tray (desktop)» / «Start headless (blocks this menu; Ctrl-C stops)» |
| `autostart enable\|disable\|status` | `path, enabled, managed, tray_available, pidfd_available, conflict?` | 0، 1، 2، 6، 7 | — |
| `service install\|uninstall\|status` | `unit, enabled, active, linger, managed, conflict?` | 0، 1، 2، 6، 7، 8، 9، 10، 12 | «سرویس (وضعیت/نصب/حذف)» |
| `version` (`-v`/`--version`) | `version, commit, build_date` | 0 | — |
| `help [command [subcommand]]` | — (صفحهٔ help روی stderr؛ `--json` آن را عوض نمی‌کند) | 0، 2 (هدف ناشناخته) | — |
| `status` (آلیاس `st`) | `mode, ready, listeners_open, resume_requires_restart (R15), policy_version, selected_exit, udp_mode, engine{mode,available,healthy,version?,failure?,reason?}, update{enabled,auto_install,checking,checked_at,engines[{engine,current,latest,update_available,kind,installed,path,installed_version,installed_path,error,confirmation_required,reason}]}, udp_counters{blocked_pool,blocked_capability,blocked_payload,blocked_direct_rejected,blocked_frag,policy_fallbacks,blocked_engine_down,flushed_flows}, listeners, pool{total,usable,healthy,usable_count,healthy_count,cooling,active_exit,alert{active,reason?,since?,retrying,next_retry_at?}}, connections{open,dialing,proofs{confirmed,accepted}}, diagnostics{enabled,queued,pending_proposals?}, tun{desired,state,interface,since?,dns,udp,udp_desired,udp_state,udp_applied_route,udp_last{route,since,switches},engine_down{since,until?,route,count},ipv6,helper,last_error?,detail?,warnings}, warnings` | 0، 3، 10 | «وضعیت» |
| `mode <mode>` (prefix یکتا مجاز) | `mode, policy_version, closed{count,pending}, kept` | 0، 2، 3، 6، 7 | «تغییر حالت» |
| `tun status` | `{tun{desired,state,interface,since?,dns,udp,udp_desired,udp_state,udp_applied_route,udp_last{route,since,switches},engine_down{since,until?,route,count},ipv6,helper,last_error?,detail?,warnings}, warnings, udp_counters}`؛ counters بیرون از `tun` | 0، 1، 3 | «TUN coverage» |
| `tun on` | همان `tun` | 0، 1، 3، 6، 7 | «TUN coverage» |
| `tun off` | همان `tun` | 0، 1، 3، 6 | «TUN coverage» |
| `tun setup\|uninstall` (privileged command؛ از CLI با sudo یا از tray با pkexec و argv ثابت) | `unit, socket_unit, config, binary, tmpfiles, changed, managed, removed?, allowed_uid?` | 0، 1، 2، 6، 7، 9 | «TUN» (job `Administrator`) |
| `udp status` | `udp_mode, tun_state, udp_desired, udp_state, udp_applied_route, udp_last{route,since,switches}, engine_down{since,until?,route,count}, udp_counters{...}, warnings`؛ پنج فیلد route-view فقط وقتی `tun_state=on` می‌آیند | 0، 2، 3 | «UDP status» |
| `udp mode <on-block\|on-fallback\|off>` (prefix یکتا مجاز) | `udp_mode, closed{count,pending}, notice` | 0، 1، 2، 3، 6، 7، 8 | «UDP mode» |
| `update status` | `enabled, auto_install, checking, checked_at, engines[{engine,current,latest,update_available,kind,installed,path,installed_version,installed_path,error,confirmation_required,reason}]`؛ بدون شبکه، فقط cache حافظه | 0، 3 | «Updates» |
| `update check` | همان شیء `update.status` پس از یک بررسی صریح دو موتور؛ single-flight | 0، 1، 3، 6، 7، 8 | «Updates» |
| `update install <xray\|sing-box>` | `engine, current?, version?, path?, previous_version?, installed, notice?`؛ نصب تأییدشده و بدون restart خودکار؛ برای engine نصب‌نشده هم انجام می‌شود (برای xray نسخهٔ کمتر از 26.12.22 رد می‌شود) | 0، 1، 2، 3، 6، 7، 8، 9 | «Updates» |
| `mac status` | `target{uuid,name,type,device,kind}, profile_cloned_mac, profile_randomizes, system_randomizes, live_mac, permanent_mac, modify_permission, own_modify_permission, can_modify`؛ فقط‌خواندنی | 0، 3، 7 | — |
| `mac apply <stable\|random> [--yes]` | `status?, changed, already_applied?, rolled_back?, recovered?, live_verified?`؛ روی ترمینال تعاملی تأیید می‌خواهد و در غیرتعاملی `--yes` لازم است | 0، 1، 2، 3، 7، 8، 10 | — |
| `mac revert [--yes]` | همان شکل `mac apply` | 0، 1، 2، 3، 7، 8، 10 | — |
| `mac reset --force [--yes]` | `present, unsafe?, unsafe_reason?, uuid?, name?, phase?, previous_value?, applied_value?`؛ فقط journal را دور می‌ریزد | 0، 1، 2، 3، 7، 10 | — |
| `rules list` | `rules[{id,kind,host,addr,prefix,note,origin,added_at}]` | 0، 3 | «فهرست مقصدها» |
| `rules add [--kind KIND] [--note NOTE] [--narrow] <input>` | `rule{...}, normalized, notice?`؛ برای `domain_suffix` operand پیش‌فرض eTLD+1 (مرز ICANN) و `--narrow`/`narrow_suffix` host تایپ‌شده را نگه می‌دارد (D88) | 0، 2، 3، 6، 7 | «افزودن مقصد» |
| `rules set-kind [--narrow] <id> <exact\|suffix>` | `rule{...}, normalized, closed`؛ تبدیل به suffix پیش‌فرض eTLD+1 و `--narrow` operand دقیق را نگه می‌دارد (D88) | 0، 2، 3، 5، 6 | «Convert to domain suffix/exact domain» |
| `rules remove <id>` | `removed, closed` | 0، 3، 5، 6 | «حذف مقصد» |
| `bypass list` | `bypass[{id,kind,host,addr,prefix,note,origin,added_at}]` | 0، 3 | «فهرست bypass» |
| `bypass add [--kind KIND] [--note NOTE] [--narrow] <input>` | `bypass{...}, normalized, notice?`؛ برای `domain_suffix` operand پیش‌فرض eTLD+1 و `--narrow`/`narrow_suffix` host تایپ‌شده را نگه می‌دارد (D88) | 0، 2، 3، 6، 7، 8 | «افزودن bypass» |
| `bypass remove <id>` | `removed, closed, notice?` | 0، 3، 5، 6، 8 | «حذف bypass» |
| `pool list [--limit] [--offset]` | `records[{id,status,status_reason,protocol,server,port,transport,security,sources,health{exit,status,last_success_at,last_egress_success_at,last_failure_at,consecutive_failures,ewma_latency_ms,samples,egress_check_failures,transport_latency_ms,transport_success_at,cooldown_until,last_failure_kind}}], counts, truncated` | 0، 3 | «pool» |
| `pool add <link\|file>` | `source_id, records{valid,invalid,unsupported}` | 0، 2، 6 | «افزودن خروجی» |
| `pool sources` | `sources[{id,kind,label,ok,records,refreshed_at,error,last_error_at}]`؛ بدون `origin` | 0، 3 | — |
| `pool repoint <source-id> <path>` | `source_id, kind, records` (تعداد رکوردهای حفظ‌شده) | 0، 1، 2، 3، 5، 6 | — |
| `pool remove-source <source-id> [--purge-records]` | `removed, records_removed, closed` | 0، 1، 2، 3، 5، 6، 8 | — |
| `pool remove <id>` | `removed, closed` | 0، 3، 5، 6 | «حذف خروجی» |
| `pool refresh [--source\|--all] [--allow-empty]` | `sources[{id,ok,records,error}], kept_last_good` | 0، 3، 5، 6، 8 | «به‌روزرسانی pool» |
| `pool tcping [--exit\|--limit]` | `results[{exit,kind,outcome,duration_ms,bytes_down}], truncated?` از `pool.test` (kind=transport)؛ CLI برش‌های management (`cursor`/`next_cursor`) را تا پایان (یا N درخواستی با `--limit`) خودکار ادامه می‌دهد و خروجی نهایی `truncated` فقط برای قطع واقعی دارد؛ پیش‌فرض همهٔ exitهای usable، `--limit N` (N مثبت) فقط N مورد اول و بدون `--exit`؛ رکورد sidecar کنار گذاشته می‌شود و `--exit` صریح sidecar بدون target `usage`/`2` است؛ positional target پذیرفته نمی‌شود | 0، 2، 3، 8، 11 | «آزمون tcping» |
| `pool real-delay [--target HOST:PORT] [--exit ID] [--limit N]` | بدون `--target`: `tested, skipped, total, next=-1, results[{exit,kind,outcome,duration_ms,bytes_down}], truncated?` از پیمایش کامل صفحه‌های `pool.scan` با `cursor`/`next_cursor` و targetهای configure تا پایان؛ sidecar بدون target در `skipped` می‌آید؛ در pool غیرخالی همه‌canceled/بدون‌تأیید شکست است (canceled → exit 12) و pool خالی موفق است؛ با `--target` (فرم CLI/ترمینال؛ tray همان input را با dialog بومی به `pool.test` می‌فرستد): `results[...]` از `pool.test` (kind=egress) روی exitهای usable یا `--exit`/`--limit`؛ `--exit`/`--limit` بدون `--target` `usage`/`2` است | 0، 2، 3، 8، 11، 12 | «آزمون real delay» |
| `pool select <id\|auto>` | `selected, policy_version` | 0، 3، 5، 6 | «انتخاب خروجی» |
| `pool rerank` | `selected_before, selected_after, skipped[{exit,reason: pinned\|cooling\|unsupported\|invalid\|unknown\|dwell\|samples\|improvement\|no_target}], policy_version` | 0، 3، 11 | «رتبه‌بندی دوباره» |
| `import link\|file\|subscription\|v2rayn` | `source_id, records{valid,invalid,unsupported}` | 0، 2، 6، 7، 8 | «واردکردن» |
| `diagnose <host:port> [--direct\|--pool]` (آلیاس `diag`) | `destination, kind, attempts[{kind,outcome,failure?,http_status?,duration_ms}], eligible, reason?, proposal_id?`؛ برای دامنه:443 در targeted علاوه بر TCP/TLS یک `direct_http` با دنبال‌کردن تا ۳ redirect مجاز (D93) و در صورت ۴۰۳/۴۵۱ نهایی یک `pool_http` با همان زنجیره اجرا می‌شود (D85)؛ برای TLS transport close/reset/premature close بعد از TCP موفق attempt `direct_tls` با `outcome=tls_blocked` و یک `pool_http` تأییدی اجرا می‌شود (D86)؛ `reason=pool_endpoint` وقتی مقصد دقیقاً server یکی از exitهای pool است (D65)، `reason=permanently_rejected` وقتی مقصد در فهرست ریجکت همیشگی است (D92؛ بدون proposal) و `reason=pool_not_accessible` وقتی مستقیم ۴۰۳/۴۵۱ یا `tls_blocked` بود ولی pool تأیید نکرد؛ در هر دو بدون proposal؛ در non-targeted/stopped همان گیت §۶.۳ | 0، 2، 3، 8، 11 | «تشخیص» |
| `proposals list\|accept\|reject [--permanent]\|un-reject\|recheck\|clear [--all]` | `proposals[{id,kind,rule_id,destination,status,expires_at,suffix?,destination_redacted?,destination_hint?,destination_ip_only?}], rejected_permanently[{id,kind,rule_id?,destination,rejected_at,note?,destination_redacted?,destination_hint?,destination_ip_only?}]` / `rule_id` / `status` / `cleared`؛ `suffix` فقط برای پیشنهاد hostname و hint دامنهٔ registrable است؛ `destination_hint`/`destination_ip_only` (D78) فقط برای پیشنهاد/rejection IP-literal غیر-redacted نمایشی‌اند و برچسب‌های انسانی طبق §۷.۳ ساخته می‌شوند؛ `--all` همهٔ رکوردهای حافظه از جمله pending را بدون retention حذف می‌کند ولی به فهرست دائمی `rejected_permanently` دست نمی‌زند؛ `reject --permanent` (D92) رکوردی در state/backup می‌سازد، pending را حذف می‌کند و `status=rejected_permanently` برمی‌گرداند؛ `un-reject <id>` همان رکورد را حذف و `status=unrejected` می‌دهد (نبود id → 5)؛ `accept` روی پیشنهادِ pending با مقصد pool یا suffixی که serverهای pool را می‌پوشاند با `policy_denied` رد می‌شود (D65)؛ `recheck` برای دامنهٔ:443 در targeted علاوه بر TCP/TLS همان مراحل D85/D86/D93 را با زنجیرهٔ redirect مجاز تا ۳ hop اجرا می‌کند (برای `tls_blocked` یک `pool_http` تأییدی با همان زنجیره و attempts با `outcome=tls_blocked`) و `attempts[{kind,outcome,failure?,http_status?,duration_ms}]` با `reason=pool_not_accessible` (بدون evidence جدید) برمی‌گرداند | 0، 2، 3، 5، 6 | «پیشنهادها» |
| `config get\|set\|path` | `path, values` | 0، 1، 2، 3، 6، 7، 8 | «تنظیمات» |
| `doctor` | `checks[{name,status,detail,fix}]` | 0، 3، 10 | «بررسی سلامت» |
| `env` | `HTTP_PROXY,HTTPS_PROXY,ALL_PROXY,NO_PROXY,socks`؛ `NO_PROXY` شامل local/LAN (IPv4 و `::1`) و entryهای بی‌خطر bypass (suffix/IP/IPv4 CIDR) است؛ `ALL_PROXY` با D66 ممکن است `socks5h://<SOCKS5 listener>` باشد و `socks` وضعیت additive آن است | 0، 3، 7 | «اجرای برنامه» |
| `env status\|on\|off\|auto` | `mode, follow_desktop, socks, applied, applied_at, desktop_applied, files[{path,scope,present,managed,drifted}], system{installed,applied,files[],notice}, keys[], notice` (همان شکل برای هر دو op؛ §۴.۹) | 0، 1، 2، 3، 6 | «Env proxy» |
| `env socks <on\|off>` (prefix یکتا) | همان شکل `env status\|on\|off\|auto` با `socks` به‌روزشده؛ مقدار canonical `on`/`off` | 0، 1، 2، 3، 6 | «Env proxy» |
| `env system setup\|uninstall` (privileged؛ از CLI با sudo یا از tray با pkexec و argv ثابت؛ `--proxy URL`) | `unit, socket_unit, config, binary, tmpfiles, allowed_uid, proxy?, changed, managed, removed?, notice?` | 0، 1، 2، 6، 7، 9 | «Env proxy» (job `Administrator`) |
| `exec -- <cmd>` | child exit code | 0، 3، 7 + کد فرزند | «اجرای برنامه» |
| `desktop proxy status\|set\|restore` | `environment, supported, applied, cleared, previous_set, conflict` | 0، 1، 3، 6، 7، 8، 10، 12 | «پروکسی دسکتاپ» |
| `desktop entry install\|status\|remove` | `path, present, managed, exec` | 0، 1، 2، 6 | — |
| `backup` / `restore <ref>` | `ref{path,schema_version,created_at}` / `mode,policy_version,closed,notice?`؛ restore آنلاین NO_PROXY/desktop را از state بازیابی‌شده تازه می‌کند و restore آفلاین notice می‌دهد | 0، 3، 6، 8، 10 | «پشتیبان» |
| `menu` | — | 0، 2، 3 | خودش |

**`status.engine` و `status.update` (D73/D74/D89؛ additive).** `status.engine` همیشه
یک شیء است و mode **واقعی همین process** را می‌گوید: `mode=external` (همیشه؛
حالت `embedded` حذف شده)، `available`، `healthy`، و در صورت وجود `version`،
`failure=gate|runtime` و `reason`. available فقط وقتی است که runtime خارجی ساخته
شده و gate رد نشده؛ healthy علاوه بر آن، اگر exit Xray-native لازم باشد healthy
بودن runtime را هم می‌خواهد. reason هرگز مقصد/آدرس credential ندارد. اگر باینری
غایب/قدیمی باشد یا نصب خودکار شکست بخورد، `failure=gate`؛ اگر runtime بعد از gate
شکست بخورد یا بمیرد، `failure=runtime` است. `status.update` هیچ I/O شبکه
انجام نمی‌دهد و فقط نسخه‌های محلی و آخرین بررسی حافظه را می‌دهد: `enabled`
(همان `updates.check`)، `auto_install`، `checking`، `checked_at` (RFC3339 یا
خالی) و `engines[]` با `current`، `latest`، `update_available`،
`kind=none|patch|minor|major`، `installed`، `path`، `installed_version`،
`installed_path`، `error`، `confirmation_required` و `reason`.
`installed_version`/`installed_path` نصب مدیریت‌شده زیر `<state>/engines` را جدا
از `current`/`path` گزارش می‌کنند. `current`/`path` همان باینری‌ای است که engine
واقعاً اجرا می‌کند؛ وقتی `ROUTELATCH_XRAY_EXEC` یا env معادل sidecar فعال است،
override برنده می‌ماند و `installed_*` نصب مدیریت‌شده‌ای را نشان می‌دهد که ممکن
است تا حذف override یا restart سرویس استفاده نشود. نسخهٔ فعلی از همان مسیری می‌آید که engine
اجرا می‌کند: Xray همیشه از `ROUTELATCH_XRAY_EXEC` مطلق یا
`<state>/engines/xray/current/xray`، و sing-box از باینری sidecar؛ هیچ جست‌وجوی
`PATH` وجود ندارد. باینری Xray برای هر exit Xray-native لازم است؛ نبودش gate
failure و `error` است (و نصب خودکار/`update install xray` را پیشنهاد می‌دهد).
sing-box فقط وقتی لازم است که رکورد hysteria2 وجود داشته باشد؛ در غیر این صورت
`reason=optional engine not installed` است. پس از یک نصب تأییدشده، `installed_version`/`installed_path` نصب
مدیریت‌شده را نشان می‌دهند و `reason` می‌گوید restart لازم است؛ engine خودکار
restart نمی‌شود و تا restart (یا حذف override) باینری در حال اجرا عوض نمی‌شود.

**`update status|check|install` (D74؛ D89 خودکار برای باینری غایب).** `update status` فقط cache حافظه را
می‌خواند و هیچ درخواستی نمی‌فرستد. `update check` یک بررسی صریح برای هر دو
engine است، با single-flight (بررسی هم‌زمان `state_locked`/`6`) و همان ETag؛
بررسی خودکار حداکثر یک‌بار در ۲۴ ساعت شروع می‌شود، ولی بررسی صریح این فاصله را
تحمیل نمی‌کند. منبع `latest` فقط GitHub `/releases/latest` برای
`XTLS/Xray-core` و `SagerNet/sing-box` است؛ asset دقیق platform/engine انتخاب
می‌شود و `digest` و اندازهٔ ثبت‌شدهٔ همان asset مبنا هستند. بودجهٔ سمت سرور
۹۰s برای check و ۱۵m برای install است؛ کلاینت به‌ترتیب ۹۵s و ۱۵m+۳۰s صبر
می‌کند تا یک commit موفق به timeout کاذب تبدیل نشود. `update install
<xray|sing-box>` سرویس زنده، ریشهٔ نصب نوشتنی و check موفق می‌خواهد. نصب وقتی
باینری بیرونی هنوز نصب نشده هم کار می‌کند: برای xray مبنا حداقل پشتیبانی‌شدهٔ
`26.12.22` است و آخرین stable باید دست‌کم آن باشد (نسخهٔ قدیمی‌تر با
`policy_denied` رد می‌شود؛ D90)؛ برای sing-box مبنا نسخهٔ فعلی/`0.0.0` است. سپس
archive را زیر `<state>/engines/<engine>/<version>/` باز می‌کند، member
موردانتظار و smoke `version` را تطبیق می‌دهد و با pointerهای `current`/`previous`
به‌صورت اتمیک commit می‌کند. هر خطای شبکه/digest/اندازه/استخراج/smoke
fail-closed است و باینری قبلی دست‌نخورده می‌ماند. پاسخ `installed=true` با
`notice` صریح restart می‌دهد و هیچ auto-restartی رخ نمی‌دهد. نصب خودکار نسخه‌های
جدیدتر فقط با `updates.auto_install=on`، ریشهٔ نوشتنی و سیاست D74 (sing-box فقط
patch همان minor؛ Xray با پرش سال/major نیازمند تأیید) اجرا می‌شود. جدا از آن،
نبود باینری لازم Xray در شروع طبق §۲.۸ با یک تلاش ۴۵ثانیه‌ای و retry پس‌زمینهٔ
bounded نصب می‌شود؛ خطای آن در `update.engines[].error` و `status.engine.reason`
می‌آید و پس از نصب پس‌زمینه تا restart engine همچنان gate/restart-needed است.
سیاست `updates.auto_install` پس‌زمینه و تصمیم status (`confirmation_required`/
`reason`) برای Xray هر انتشار پایین‌تر از `26.12.22` را با کف `MinimumVersion`
رد می‌کنند و هرگز آن را نصب نمی‌کنند، حتی اگر از نسخهٔ در حال اجرا جدیدتر باشد
(D90).

**`mac status|apply|revert|reset` (D75).** این سطح فقط پروفایل فعال Wi-Fi/Ethernet
که default route را حمل می‌کند هدف می‌گیرد و فقط `cloned-mac-address` همان
پروفایل را عوض می‌کند: `stable` روی Wi-Fi `stable-ssid` و روی Ethernet `stable`،
یا `random`. `mac status` فقط‌خواندنی است و حتی وقتی TUN روشن است کار می‌کند.
`mac apply|revert` با TUN در `on`/`starting`/`stopping` با
`unsupported`/`7` و دلیل `mac_requires_tun_off` رد می‌شوند، چون reactivate شدن
link پوشش TUN را می‌شکند؛ `mac reset --force` عمداً از این گارد مستثنی است چون
NetworkManager را صدا نمی‌زند و فقط journal را دور می‌ریزد. هر عمل تغییردهنده
روی ترمینال تعاملی تأیید می‌خواهد و در غیرتعاملی بدون `--yes` `usage`/`2` است.
مقدار قبلی دقیق (شامل unset) پیش از نوشتن در journal خصوصی
`<state>/mac/macrand/journal.json` ثبت می‌شود، یک قفل انحصاری عملیات را سریال
می‌کند و شکست پس از نوشتن با restore همان مقدار و reactivate جبران می‌شود؛
`live_verified` فقط وقتی true است که آدرس زنده واقعاً دیده شده باشد. نوشتن به
`settings.modify=yes` نیاز دارد و هیچ prompt یا escalation خودکاری انجام نمی‌شود.
دامنه فقط لایهٔ ۲ است: IP، DNS، hostname، association/احراز هویت شبکه،
global defaults، scan randomization و پروفایل‌های نامرتبط دست‌نخورده می‌مانند و
هیچ ادعای ناشناس‌بودن نیست. نبود seam در این process `unsupported`/`7` با
دلیل `mac_unavailable` است؛ journal خراب/ناامن `state_corrupt`/`10` و
timeout `8` است. هیچ‌کدام مقصد/credential چاپ نمی‌کنند.

**تأیید تغییر به all-proxy با healthy صفر (D70).** وقتی mode واقعاً به
`all-proxy` عوض می‌شود و `status.pool.healthy == 0` است، CLI و tray یک notice ثابت
و بدون مقصد نشان می‌دهند. CLI فقط روی stdin تعاملی و بدون `--json` یک پرسش yes/no
می‌پرسد؛ `No` هیچ requestی نمی‌فرستد و exit `0` با پیام cancel برمی‌گرداند، در
غیرتعاملی/JSON فقط warning روی stderr و سپس همان `mode` معمول اجرا می‌شود. tray با
کلیک اول `OpMode` نمی‌فرستد و فقط ردیف‌های `Confirm All proxy anyway`/`Cancel
switch` را در زیرمنوی Mode نشان می‌دهد؛ Confirm همان request موجود را می‌فرستد و
Cancel یا هر action دیگر state را پاک می‌کند. این تأیید هیچ mode، rule، انتخاب،
`PolicyVersion` یا fallback مستقیمی نمی‌سازد و بلاک دائمی نیست. هشدار CLI و
ردیف/هدر tray شمارش usable/healthy دارند؛ متن confirmation فقط دلیل ثابت را
می‌گوید. هیچ‌کدام مقصد/دامنه/URL/credentialی ندارند (D21).

`config path` علاوه بر `config`، `state` و `socket`، کلید افزودهٔ `log` را هم
برمی‌گرداند: مسیر `log/routelatch.log` زیر state/data همان instance. این یک
افزودهٔ سازگار در schema 1 است و برای دیدن رخدادها روی VPS همان فایل دنبال
می‌شود؛ هیچ محتوای لاگ از این op عبور نمی‌کند.

`pool remove <id>` تنها مسیر حذف رکورد است (از جمله رکورد `unsupported` با دلیل
`engine_record_rejected`)؛ v1 هیچ فرمان حذف آفلاین ندارد. حذف خود منبع (نه فقط
رکورد) از D59 با `pool remove-source` است؛ بدون `--purge-records` این فرمان فقط
منبعی را حذف می‌کند که رکوردهایش دست‌کم یک منبع دیگر دارند.

`bypass` همان شکل `Rule` و همان normalization را دارد، ولی فهرست مستقل است:
`bypass add` entry تازه را prepend می‌کند، `bypass remove` ترتیب بقیه را حفظ می‌کند و
هیچ‌کدام proposal نمی‌سازند. طبق D88 برای `bypass add --kind domain_suffix` operand
پیش‌فرض eTLD+1 (مرز ICANN) است و فیلد additive request `narrow_suffix=true` /
CLI `--narrow` host تایپ‌شده را نگه می‌دارد. یک domain دقیق در NO_PROXY نوشته نمی‌شود (کلاینت آن را
suffix می‌فهمد) و یک IPv6 CIDR هم نوشته نمی‌شود (httpx 0.27–0.29 روی آن شکست
می‌خورد)؛ suffix/IP/IPv4 CIDR نوشته می‌شوند و فایل‌های env/desktop/npm به‌صورت
best-effort تازه می‌شوند. در پاسخ `bypass add`/`remove`، فیلد `notice` این محدودیت‌ها و
هر شکست refresh را صادقانه گزارش می‌کند.

`rules list` همان ترتیب ذخیره‌شدهٔ جدیدترین‌اول را برمی‌گرداند؛ `rules add` قانون
تازه را prepend می‌کند و `rules remove` ترتیب نسبی بقیه را حفظ می‌کند (D38).
`rules set-kind` نوع یک rule دامنه را در جای خود عوض می‌کند و op/خطاهای آن در §۴.۹
است؛ مقدار `exact` معادل `domain` و `suffix` معادل `domain_suffix` است.
`desktop.clear` در این جدول نیست چون فرمان CLI ندارد؛ `pool.scan` نام CLI جداگانه
ندارد و فرمان `pool real-delay` آن را با cursor پایدار تا پایان مصرف می‌کند. opهای
management برای tray هستند (§۴.۶، §۷.۳).

**`env` و محیط مدیریت‌شده (D49).** `env` بدون زیرفرمان همان فرمان قدیمی است:
`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY` یک child را چاپ می‌کند، به
service وابسته است (exit `3` وقتی سرویس نیست) و از فایل‌های مدیریت‌شده مستقل
است. `env status|on|off|auto` زیرفرمان‌های تازه‌اند: `status` فقط می‌خواند و
`on|off|auto` همان `env.set` را با mode صریح صدا می‌زند؛ شکل داده و semantics در
§۴.۹ است. `env socks on|off` (D66) یک ترجیح مستقل است، `env.socks` را صدا می‌زند و
خروجی را مثل `env status` نشان می‌دهد؛ `on`/`of` prefix یکتاست و کلاینت بدون
`socks5h` می‌تواند دستی `socks5://127.0.0.1:8318` بگذارد. رادیوهای زیرمنوی
`Env proxy` در tray دقیقاً همان `env.set` را با
`Target.ProxyEnvMode` می‌فرستند و Refresh فقط `env.status` است؛ checkbox
`SOCKS ALL_PROXY (socks5h)` همان `env.socks` را با on/off می‌فرستد. `env system
setup|uninstall` (D62) برخلاف بقیهٔ زیرفرمان‌ها root و privileged است، قبل از
ResolvePaths اجرا می‌شود، از management socket استفاده نمی‌کند و فقط helper ثابت
root را نصب/حذف می‌کند (از tray با `Administrator`/pkexec و `--proxy http://<configured
HTTP listener>`، D91)؛ drop-inهای APT/DNF5 پس از نصب از همان `env.set`/stop
مدیریت می‌شوند. `exec -- <cmd>` رفتار قبلی خود را دارد و proxy variables محیط
فرزند را عوض می‌کند، نه فایل‌های مدیریت‌شده.

**`desktop entry install|status|remove` (D52).** فایل user-level در
`$XDG_DATA_HOME/applications/routelatch.desktop` (fallback
`~/.local/share/applications`) با `Exec` مطلق باینریِ در حال اجرا و
`run` نوشته می‌شود؛ marker `X-RouteLatch-DesktopEntry=true` مالکیت را مشخص می‌کند.
`install` idempotent است، فایل غیرمالک را overwrite نمی‌کند و symlink/مالک دیگر/
non-regular را با `state_locked`/exit `6` رد می‌کند (همین قاعده در `status`/`remove`
هم برقرار است)؛ `status` فقط می‌خواند
(`present`/`managed`/`exec`)؛ `remove` فقط فایل مالک را حذف می‌کند و نبودن آن
موفق است. هیچ‌کدام اپ، سرویس یا autostart را start/نصب نمی‌کنند و `--json` همان
envelope را می‌دهد. این فرمان به سرویس و management socket وابسته نیست.

**`help` و کمک هر فرمان (۲۰۲۶-۱۱-۳۰).** `routelatch help` صفحهٔ ریشه و
`routelatch help <command> [<subcommand>]` صفحهٔ همان فرمان را از یک registry واحد
چاپ می‌کند؛ هر فرمان همچنین `--help`/`-h` یا کلمهٔ پایانی `help` را می‌پذیرد
(`exec -- <cmd>` استثناست و `help` بعد از `--` به فرزند می‌رسد). صفحه شامل usage،
آرگومان‌ها/flagها با پیش‌فرض، زیرفرمان‌ها و یادداشت‌های رفتاری است و روی stderr
چاپ می‌شود؛ `--json` شکل آن را عوض نمی‌کند. entrypointهای داخلی supervisor/tray/
TUN-service در registry و usage ریشه ظاهر نمی‌شوند. این خروجی با جدول بالا از یک
منبع ساخته می‌شود تا usage و معنای فرمان از هم جدا نشوند.

**آلیاس‌های کوتاه (D53).** `ls`→`list` و `rm`→`remove` فقط در ورودی dispatch
نرمال می‌شوند: `rules ls|rm`، `pool ls|rm` و `proposals ls`. نام canonical در
`command` envelope، خروجی انسانی، پیام‌ها و help می‌ماند؛ آلیاس صفحهٔ جدا ندارد و
`help rules ls` همان صفحهٔ `rules list` است. صفحهٔ هر فرمان canonical یک خط
`alias: ls` (یا `alias: rm`) نشان می‌دهد. آلیاس فقط برای همین سه noun تعریف شده
است؛ `desktop` (با `entry remove`) و بقیهٔ nounها آلیاس نمی‌گیرند و نام ناشناخته
مانند قبل خطا می‌دهد. `rlch` و exit codeها تغییر نمی‌کنند.

**آلیاس‌های سطح‌بالا و prefix مقدارها (D54؛ ۲۰۲۶-۱۲-۰۱).** `-v` و `--version`
فقط در موقعیت فرمان آلیاس `version` هستند: خروجی انسانی و envelope یکسان با
`command: "version"`، بدون آرگومان اضافه (آرگومان trailing `usage`/`2` است)، پس از
global flagها هم کار می‌کنند و برای هیچ فرمان دیگری flag محسوب نمی‌شوند. `st` →
`status` و `diag` → `diagnose` نیز فقط توکن دقیق در موقعیت فرمان‌اند و پیش از help
resolution نرمال می‌شوند، بنابراین `help st` صفحهٔ `status` را می‌دهد؛ نام canonical
در help، خروجی انسانی و `command` envelope می‌ماند و آلیاس صفحهٔ جدا ندارد. مقدارهای
`mode` و `udp mode` هر prefix یکتای **حساس به بزرگی/کوچکی حروف** را می‌پذیرند:
`mode` = `t`، `all-p`، `all-d`، `s` و `udp mode` = `of`، `on-b`، `on-f`. تطابق کامل
مقدم است، prefix مبهم (مثل `a`، `all-`، `o`، `on-`) با فهرست کاندیدها `usage`/`2`
است، و مقدار ناشناخته مانند قبل به control می‌رود. CLI همیشه مقدار canonical را
به control می‌فرستد، پس envelope، state و رفتار مسیریابی تغییر نمی‌کند.

**فیلدهای additive وضعیت pool (D48/D70).** `pool.active_exit` همیشه حاضر است: پین
دستی اگر `selected_exit` مجموعه باشد، وگرنه انتخاب خودکار فعلی؛ پیش از اولین انتخاب
خودکار رشتهٔ خالی. `pool.alert` همیشه یک شیء است با `active` و `retrying`؛ `reason`
فقط وقتی alert فعال است (`no_usable_exit` یا `no_healthy_exit`)، `since` فقط وقتی
alert فعال است و `next_retry_at` فقط وقتی یک تلاش زمان‌بندی شده باشد می‌آید (pool
بدون رکورد probeable می‌تواند `retrying=false` و بدون retry باشد).
`alert.active` فقط در targeted/all-proxy با `usable==0` یا `healthy==0` مقدار true
دارد و در all-direct/stopped همیشه false است. `usable_count`/`healthy_count`
aliasهای additive و هم‌مقدار `usable`/`healthy` هستند؛ کلیدهای قدیمی حذف نمی‌شوند.
payload قدیمی این کلیدها را ندارد و tray نبود `pool.alert` را «بدون هشدار»
می‌خواند (`active=false`، چون engine قدیمی نگهبان ندارد) و `pool.active_exit` در آن
خالی می‌ماند، نه «نامعلوم». `schema_version` تغییر نمی‌کند.

**`udp status` و `udp mode` (D45).** `udp.status` هیچ فیلد request ندارد و از
همان snapshot/نمای `status` مقدار می‌دهد: `udp_mode` خواست پیکربندی‌شده،
`tun_state`، پنج فیلد route-view (`udp_desired`، `udp_state`،
`udp_applied_route`، `udp_last{route,since,switches}`،
`engine_down{since,until?,route,count}`) و `udp_counters` (همان مجموعهٔ ادغام‌شدهٔ
engine/TUN در `status`؛ owner ناموجود `null` است، نه صفر جعلی) و `warnings`. آن پنج
فیلد فقط وقتی `tun_state=on` است حاضرند (و `engine_down` تنها اگر پنجره‌ای ثبت
شده باشد) و در off/unavailable/error/transitional حذف می‌شوند تا route
اعمال‌نشده گزارش نشود. `udp mode` با `OpUDPMode` و فیلد
`mode` مقدار را **پیش از هر apply/persist** اعتبارسنجی می‌کند: مقدار
غایب/ناشناخته `usage`/`2` است و هیچ تغییری نمی‌دهد. مقدار معتبر به
`applyUDPModeSetting` می‌رود؛ همان مسیری که `config set udp_mode` استفاده می‌کند
(TUN `tun.configure` اول وقتی پوشش فعال است، relay switch، close report، persist
پس از موفقیت با rollback؛ §۱۱.۲). پاسخ `closed{count,pending}` گزارش همان switch
است و `notice` متن ثابت `udp_mode is applied to the running UDP relay and, when
TUN is on, to the TUN UDP route` را دارد. تنظیم mode جاری مجاز و idempotent است:
`closed` صفر می‌ماند و هیچ flowی بسته نمی‌شود. خطاهای apply/persist همان نگاشت
موجود را نگه می‌دارند (`unsupported`/`7`، `internal`/`1`)؛ چون این مسیر با
`config set udp_mode` مشترک است، قفل state هم `state_locked`/`6` و گذشتن از
بودجهٔ عملیات کند (۶۰ثانیهٔ سمت سرور، هم‌تراز `tun on/off/mode`) `timeout`/`8`
می‌دهد. هیچ‌کدام مقصد/دامنه/credential چاپ نمی‌کنند.

**`ready` و `listeners_open`.** management socket پیش از `StartNetwork` هم پاسخ
می‌دهد، بنابراین `status` به‌تنهایی آمادگی نیست. `ready=true` فقط وقتی است که
management در حال سرویس‌دهی و — اگر mode ذخیره‌شده `stopped` نیست — هر دو listener
لازم bind/پذیرش‌شده باشند؛ در `stopped` معتبر، `ready=true` و `listeners_open=false`
است. `listeners_open` فقط بازبودن listenerهای لازم همان mode را نشان می‌دهد.
`ready=false` وضعیت startup/transition است، نه خطا؛ `service install`، supervisor
اپ و بازبینی `already_running` همه باید همین فیلد را (به‌جای `ActiveState` یا
وجود listener address) ملاک بگیرند. این دو فیلد additive هستند و schema_version
را تغییر نمی‌دهند.

**`resume_requires_restart` (R15؛ پیاده‌شده).** این فیلد additive
فقط وقتی `true` است که همین process وارد `stopped` شده باشد؛ در process تازه‌ای
که با state ذخیره‌شدهٔ `stopped` بالا آمده `false` است و تغییر mode مستقیماً
listenerها را باز می‌کند. tray با همین فیلد، actionهای mode را در حالت
stopped-by-process غیرفعال و پس از restart فعال می‌کند؛ این وضعیت با restart
خود tray از بین نمی‌رود. هشدار `status` هم باید همین تفاوت را منعکس کند، نه
پیام ثابت «restart لازم است»: در stopped-by-process می‌گوید ترک این mode
restart لازم دارد و در process تازه می‌گوید با تغییر mode ادامه دهد و restart
لازم نیست. شکل encode صریح است و `status` همیشه این کلید را با `true`/`false`
می‌فرستد (در modeهای غیر stopped مقدار `false` دارد)؛ decode سه‌حالته است و
نبود کلید در payload قدیمی «نامعلوم» می‌ماند (در Go با `*bool` و nil)، نه
`false`. schema_version تغییر نمی‌کند؛ در app mode
engine/tray هم‌باینری‌اند، و اگر tray با سرویس قدیمی‌تری که فیلد را ندارد حرف
بزند آن را «نامعلوم» می‌گیرد و در stopped فقط پس از یک restart موفق mode را
فعال می‌کند.

شمارندهٔ unsupported در هشدارهای `status` و در checkهای `doctor` از همان نمای مشتق‌شدهٔ
`pool list` می‌آید: رکورد قدیمی با پروتکل غیرقابل‌dial در هر status ذخیره‌شده به‌جز
`invalid` در هر سه سطح `unsupported` شمرده می‌شود و در شمار `unknown`/`cooling`
نمی‌ماند (§۵.۳).

`exec` در حالت `--json` دقیقاً یک `Envelope` روی stdout می‌نویسد و stdout و stderr
فرزند را به stderr هدایت می‌کند؛ exit code فرمان همان exit code فرزند است. در حالت
انسانی، جریان‌های فرزند روی descriptorهای اصلی خودشان می‌مانند.

`status` در v1 هیچ شمارندهٔ بایتی برای اتصال‌ها ندارد و `ConnInfo` فیلد byte ندارد؛ برای
اندازه/اثر یک تغییر mode یا rule از `CloseReport` استفاده کن (فیلدهای `Closed`،
`PendingCancel`، `Kept`، `Duration`)، نه از تخمین ترافیک.

### ۷.۲ exit codeها

`0` موفق، `1` خطای عمومی، `2` usage/ورودی نامعتبر، `3` سرویس در دسترس نیست،
`4` نمونهٔ دیگر فعال است، `5` شناسه پیدا نشد، `6` تعارض/تغییر رد شد (lock، version،
restore ناامن)، `7` پلتفرم/ویژگی خارج v1، `8` timeout، `9` peer/مجوز رد شد،
`10` state خراب/نسخهٔ جدیدتر، `11` pool در دسترس نیست، `12` لغو شد. نگاشت kind→exit
دقیقاً `contract.ExitCodeFor` است و تست هر ۲۲ kind و بسته‌بودن مجموعه را پوشش می‌دهد.
`not_found` → `5` (lookup فرمان) و `external_tool_failed` → `1` (شکست
`gsettings`/`kwriteconfig`/`systemctl`/`loginctl`؛ نتیجهٔ تنظیم نامعلوم اعلام
می‌شود). نبود tray با `unsupported`/`7` و دلیل `tray_unavailable` گزارش می‌شود؛
`run` پیش‌فرض وقتی اپ از قبل در حال اجراست exit `0` با `already_running=true` می‌دهد،
ولی engine `--headless` دوم و unit هم‌زمان همچنان exit `4` می‌گیرند. refuse کردن
`service install` برای کاربر دیگر با `policy_denied`/`9` است.

### ۷.۳ منو و tray control surface

منوی huh فقط پوستهٔ همین فرمان‌هاست: هر عمل یک فرمان با همان JSON و همان exit code را
صدا می‌زند. عمل مخرب (حذف قانون/pool، restore، توقف) تأیید صریح می‌خواهد و
پیش‌فرض «نه» است. منو هیچ منطق مسیری جدا ندارد. پس از R13 منو باید دو ورودی
جدا داشته باشد: «Start app with tray (desktop)» → `run` و «Start headless
(blocks this menu; Ctrl-C stops)» → `run --headless`؛ نگاشت قدیمی
«Start the service» → `run` کافی نیست (A10/A15).

**منوی تعاملی ترمینال (۲۰۲۶-۱۲-۰۱، درخواست کاربر برای VPS).** منو دو سطح دارد:
صفحهٔ اصلی `Status`، گروه‌ها و `Quit` را نشان می‌دهد و هر گروه صفحهٔ فرمان‌های
خودش را با یک `← Back` دارد. گروه‌ها `Mode & runtime`، `Pool`، `Approved rules`،
`Direct bypass`، `Proposals`، `Diagnostics`، `Data & config` و (فقط با display)
`Desktop` هستند.
گروه‌بندی فقط نمایشی است و هر ردیف همان `menuCommand` ثابت را صدا می‌زند.
صفحهٔ اصلی یک خط وضعیت read-only از `status` دارد
(`RouteLatch · targeted · ready · pool 2/5 usable · 3 conns · TUN on`)؛ اگر
سرویس در دسترس نباشد `not running — start the service or run --headless` و در
غیر این صورت `status unavailable` نمایش داده می‌شود؛ این خواندن منو را fail
نمی‌کند و سقف انتظار کوتاه دارد.

فیلتر از همان اولین کلید فعال است و نیازی به `/` ندارد: تایپ فهرست را محدود
می‌کند، `↑/↓` حرکت می‌کند، `Enter` انتخاب می‌کند و `Ctrl-C` منو را می‌بندد.
چون huh ورودی فیلتر را جای عنوان می‌کشد، عنوان/action در خط description و
کنار راهنمای کلیدها می‌ماند و راهنمای `/ filter` عمداً پنهان است. هر جا شناسه
لازم است (حذف/تبدیل rule، حذف/انتخاب exit، accept/reject/recheck proposal) منو
یک فهرست زنده از `rules.list`/`bypass.list`/`pool.list`/`proposals.list` با همان
idها و همان برچسب‌های tray می‌سازد و گزینهٔ «Type an id manually…» را هم نگه می‌دارد؛ اگر
سرویس در دسترس نباشد به ورودی متنی قبلی برمی‌گردد و accept/reject/reject_permanent/recheck
فقط pendingها را نشان می‌دهند و un-reject فهرست `rejected_permanently` را با
گزینهٔ «Type an id manually…» فهرست می‌کند. accept/reject/reject_permanent/un-reject/recheck و `pool.select` پیش از اجرا
تأیید صریح می‌گیرند؛ متن تأیید accept برای `route` و `unroute` متفاوت است
(unroute یک قاعدهٔ تأییدشده را حذف می‌کند) و recheck فقط route را فهرست
می‌کند چون unroute شاهد probe ندارد. ردیف pin فعلی و گزینهٔ auto در فهرست
انتخاب علامت می‌خورند.
در محیط بدون display
(`DISPLAY` و `WAYLAND_DISPLAY` خالی؛ SSH/VPS) آیتم `run` (tray) و گروه
`Desktop` پنهان می‌شوند و `service status|install|uninstall` در
`Mode & runtime` می‌مانند؛ `run --headless` با برچسب هشدار «blocks this menu»
ارائه می‌شود. همهٔ برچسب‌های پویا از `SanitizeTerminal` عبور می‌کنند؛ مقدار id
خام می‌ماند چون فقط به argv می‌رود و رندر نمی‌شود.

**سطح کنترل tray (D28، ۲۰۲۶-۱۱-۲۵؛ controller/model در R15-B و اتصال واقعی deedles در R15-D2 پیاده شدند).** tray child یک
کلاینت نازک روی همان management socket است و هیچ منطق مسیریابی، pool، rule،
policy یا state ندارد:

- socket از `TrayOptions.Socket` و data-dir از `TrayOptions.DataDir` می‌آید که
  `cmd/routelatch` آن‌ها را از `store.Paths` پر می‌کند؛ اتصال همان peer check
  same-uid و محدودیت ۶۰ KiB/۴ MiB را دارد. tray هیچ فایل state/config را
  مستقیم نمی‌خواند یا نمی‌نویسد و listener جدید باز نمی‌کند.
- `quit`، `restart-engine`، `lost` و `error <reason>` تنها پیام‌های
  tray→supervisor هستند؛ عملیات مدیریتی از socket می‌روند. supervisor فقط
  رویدادهای lifecycle (`restarting`، `ready`) را برمی‌گرداند (§۷.۵). هیچ op
  جدیدی برای stop/restart supervisor اضافه نمی‌شود.
- handler هر آیتم D-Bus فقط action را ثبت می‌کند و برمی‌گردد؛ opهای طولانی
  asynchronous اجرا می‌شوند (بند jobها). handler هرگز منتظر dial/probe/refresh
  نمی‌ماند. ثبت tray و پیام `ready` به supervisor به load دادهٔ منو گره
  نمی‌خورد؛ تا snapshot اول یک منوی حداقلی «Loading…» با actionهای غیرفعال
  نمایش داده می‌شود و app-readiness همچنان فقط به `status.ready` engine و
  ثبت tray وابسته است.
- زبان UI در این milestone **English** است (D28)؛ i18n و ترجمه خارج از دامنه‌اند.
- GUI کامل خارج از دامنه است؛ یک GUI آینده باید از همان management contract
  استفاده کند، نه از `internal/trayui`.

**بازنگری D91 (۲۰۲۶-۱۲-۲۹؛ سطح کامل tray، دیالوگ بومی، helper ممتاز).** سطح
tray دوباره باز شد تا همهٔ کارهای runtime/داده/config از خود منو در دسترس باشند:
افزودن rule/bypass با نوع/coverage، افزودن/import pool و مدیریت sourceها،
Test real delay با target، Diagnose، Backup/Restore با انتخاب فایل، DNS
resolver/server-name، Env SOCKS و helper پکیج‌منیجر، همهٔ کلیدهای غیرحساس
config و نصب/به‌روزرسانی هر دو engine، و نصب/حذف TUN helper. فقط تبدیل نمونهٔ در
حال اجرا به سرویس systemd/`--headless`، مدیریت سرویس
(`service install|uninstall|status`)، `exec` دلخواه و desktop-entry در
CLI/`Terminal menu` می‌مانند؛ `Terminal menu…` زیر Advanced به‌عنوان fallback
باقی می‌ماند. tray همچنان کلاینت نازک روی همان management socket است و هیچ
state/config/listener جدیدی نمی‌سازد؛ D21، no-direct-fallback و «هیچ منطق
مسیریابی دوم» بدون تغییرند. ردیف‌های اطلاعاتی (status، warning، details، خلاصهٔ
engine/config/path و Last action) label غیرقابل‌کلیک‌اند نه گزینه؛ ردیف‌های مرده
حذف/شرطی شده‌اند و برای گزینه‌های مسدود با پیش‌نیاز قابل‌رفع یک اقدام اصلاحی صریح
است (بی‌تغییر ماندن تنظیم حساس بی‌صدا مجاز نیست). موارد واقعاً ناممکن/موقت با
دلیل ثابت disabled می‌مانند.

**مرز دیالوگ بومی.** `Dialog` فقط دو درخواست ثابت `InputRequest` و
`FileRequest` دارد؛ title/prompt/labelهای آن از ثابت‌های همین بسته‌اند و هیچ
دادهٔ کاربر/URL/credential در argv دیالوگ نمی‌رود. آداپتور production فقط
allowlist ثابت `kdialog`/`zenity` (به همین ترتیب) را با argv صریح و بدون shell
اجرا می‌کند؛ `Stdin=nil`، stdout تا سقف ۶۴ KiB و stderr تا سقف ۴ KiB محدود
است. stderr هرگز نمایش/لاگ نمی‌شود و فقط برای تشخیص شکست واقعی شروع از cancel
بررسی می‌شود: خروج ۱ با stderr غیرخالی `ErrDialogUnavailable` می‌دهد، خروج ۱
بدون آن یک no-op بی‌صدا است که هیچ request، job، notification یا تغییر Last
action نمی‌سازد. نبود یا شکست ابزار `ErrDialogUnavailable` می‌دهد و fallback
ترمینالی/پرش به ابزار بعدی پس از یافتن باینری ناموفق وجود ندارد. خروجی بیش از
سقف یا خطای اجرای دیالوگ کران‌دار و پاک‌سازی‌شده است. `File` برای restore
StartDir مشتق از دایرکتوری backup کنار مسیر دقیق/canonical state path (با رد
NUL و مسیر غیرمطلق؛ این مسیر خام هرگز نمایش/لاگ نمی‌شود و نمایش مسیرها همچنان
sanitize است) و فیلتر `state-*.json` را می‌فرستد. پاسخ دیالوگ (متن یا مسیر فایل) فقط transient روی `Target.Input`/`Value`
قرار می‌گیرد و مستقیماً به همان management request اعتبارسنجی‌شده در سرویس
می‌رود؛ هرگز در label، log، notification، Last action یا snapshot ذخیره نمی‌شود.
ورودی خالی برای server-name و `probes.targets` مجاز است (clear) و برای بقیه
`ErrInvalidInput` است.

**مرز_helper ممتاز و هویت فراخوان.** نصب/حذف TUN helper و helper پکیج‌منیجرها از
tray از `Administrator` می‌گذرد: `pkexec --disable-internal-agent <absolute current
executable> tun setup [--socks <configured>]`، `tun uninstall`،
`env system setup [--proxy http://<configured HTTP listener>]` و `env system uninstall`.
مقدار `--socks`/`--proxy` فقط از config در حال اجرا می‌آید و در سرویس دوباره
اعتبارسنجی می‌شود؛ نصب helper (نه remove) تا وقتی config معلوم نباشد disabled
است تا listener پیش‌فرض بی‌صدا تثبیت نشود؛ هیچ ورودی کاربر، shell، terminal یا خروجی کمکی به tray
نمی‌رسد (`Stdin`/stdout/stderr به null). نبود `pkexec`/executable مطلق
`ErrAdminUnavailable` است؛ خروج ۱۲۶ (لغو پنجرهٔ مجوز) `ErrAdminCanceled`، ۱۲۷
`ErrAdminUnavailable` و سایر خروج‌های غیرصفر `ErrAdminFailed` است. این اقدام‌ها
job هستند و label/result/log هیچ operand یا URLی ندارند. در هر دو مدیر setup
ممتاز (`internal/tun/setup` و `internal/systemproxy/setup`) هویت کاربر
فراخوان ابتدا از `SUDO_UID` و سپس `PKEXEC_UID` خوانده می‌شود؛ مقدار نامعتبر یا
`0` رد می‌شود و اجرای مستقیم با uid `0` هنوز مجاز نیست. تأیید نصب با پنجرهٔ
سیستمی polkit/pkexec انجام می‌شود، نه با پیام «sudo در ترمینال اجرا کن».

**درخت منو (قرارداد).** ترتیب آیتم‌های اصلی در هر حالت ثابت است؛ آیتم‌های
وابسته به state (mode/stopped، desktop، Quit) با `enabled=false` یا
`visible=false` کنترل می‌شوند و حذف بی‌صدا نمی‌شوند. متن داخل `<>` پویا و
sanitize شده است. اگر host رادیو/checkmark را رندر نکند (نتیجهٔ R15-A)، وضعیت
انتخاب با `✓` یا `(current)` در label نشان داده می‌شود؛ action و داده یکی
می‌مانند. ردیف‌های اطلاعاتی عمداً disabled/غیرقابل‌کلیک‌اند و گزینه حساب
نمی‌شوند؛ ردیف‌های مرده مثل `Pinned: none` یا `Restart engine to apply` بی‌شرط
وجود ندارند.

```text
RouteLatch
  <status line>                                  disabled (info row)
  No usable exit — checking the pool every 60s    disabled (D48 reason, retrying)
  No usable exit — add or import an exit, or configure a probe target  disabled (D48 retrying=false)
  No healthy exit — checking the pool every 60s   disabled (D70 reason, retrying)
  No healthy exit — add or import an exit, or configure a probe target  disabled (D70 retrying=false)
  Update available · <engine,…>                  disabled (after a completed check)
  Job: <name> running|interrupted                disabled (one row per running job)
  Mode ▸
    Targeted | All proxy | All direct            radio (D51)
    Stop listening                               radio, checked when stopped
    No exit has proven connectivity...           disabled (D70 confirmation, only after first All proxy click)
    Confirm All proxy anyway                     action (same OpMode request; D70)
    Cancel switch                                action (clears the confirmation; D70)
    Desktop proxy warning: <reason>              disabled (applied, not cleared, or unknown)
  TUN ▸
    TUN: <state> · desired <on|off>              disabled (info row)
    Interface: <local interface>                 disabled (info row)
    Helper: <installed|missing|incompatible>     disabled (info row)
    Error: <stable reason>                       disabled (info row)
    Warnings (N) ▸
      <dns/udp/conflict/all-direct/desktop overlap>  disabled (info row)
    TUN mode (system-wide)                       checkbox (D51)
    Install/repair TUN helper…                   job via system authorization (`Administrator`/pkexec)
    Remove TUN helper…                           job via system authorization (`Administrator`/pkexec)
    Unavailable: <fixed reason>                  disabled (key `coverage.helper.reason`; only when helper action blocked)
  UDP ▸
    UDP: <mode>[ · route <direct|proxied|blocked>]  disabled; route word only while TUN is confirmed on
    Off — no UDP proxy                             radio
    On — block pool limits (on-block)              radio
    On — direct fallback (on-fallback)             radio
    Unavailable: <fixed reason>                    disabled (only when blocked)
  DNS ▸                                            submenu (key `dns`, D80/R16-I-1E)
    DNS: Direct | DNS: Pool (DoH) | DNS: Pool unavailable  disabled (key `dns.status`)
    Set DNS resolver…                             dialog → `config.set dns.resolver` job (key `dns.resolver.set`)
    Set resolver server name…                    dialog → `config.set dns.resolver_server_name` job; empty clears (key `dns.resolver.server_name`)
    DNS through the pool (DoH)                     checkbox (key `dns.toggle`; D51/D33)
    Unavailable: <fixed reason>                    disabled (key `dns.reason`; only when blocked; missing/invalid resolver points at Set DNS resolver)
  Proposals (N) ▸
    <pending proposal> ▸
      Accept | Accept as domain suffix (<derived eTLD+1>) | Reject | Reject forever | Recheck
    Show decided (N) ▸
    Rejected forever (N) ▸
      <rejection> ▸
        Allow again                                `proposals.unreject`
    Clear decided/expired
    Clear all proposals (including pending)
  Approved rules (N) ▸
    <rule> ▸                                     (newest first)
      Remove
      Convert to domain suffix | Convert to domain suffix (narrow) | Convert to exact domain  (no convert row for ip/cidr)
      Details ▸                                   submenu (id, kind, operand, note, added) — info rows non-clickable
    Page 2/m ▸ …                                 (nested; page 3 inside page 2, …)
    Add rule ▸
      Exact hostname…                            dialog → `rules.add` kind=domain
      Host and subdomains…                       dialog → `rules.add` kind=domain_suffix (default eTLD+1)
      Narrow suffix (typed host and subdomains)…            dialog → `rules.add` kind=domain_suffix narrow_suffix=true
      IP address…                                dialog → `rules.add` kind=ip
      CIDR range…                                dialog → `rules.add` kind=cidr
  Direct bypass (N) ▸
    <entry> ▸                                    (newest first)
      Remove from bypass
      Details ▸                                  submenu (id, kind, operand, NO_PROXY, note, added) — info rows non-clickable
    Page 2/m ▸ …                                 (nested; page 3 inside page 2, …)
    Add bypass ▸
      Exact hostname…                            dialog → `bypass.add` kind=domain
      Host and subdomains…                       dialog → `bypass.add` kind=domain_suffix (default eTLD+1)
      Narrow suffix (typed host and subdomains)…            dialog → `bypass.add` kind=domain_suffix narrow_suffix=true
      IP address…                                dialog → `bypass.add` kind=ip
      CIDR range…                                dialog → `bypass.add` kind=cidr
  Pool ▸
    <summary>                                    disabled (info row)
    Auto select                                  radio
    Pinned: <short id>                           radio (only when an exit is actually pinned; no Pinned: none row)
    Healthy (N) ▸                                pages, best delay first
    Reachable · tcping checked (N) ▸            pages, best delay first
    Untested (N) ▸                               pages
    Cooling (N) ▸                                pages
    Unsupported/Invalid (N) ▸                    pages
    Test real delay                              job
    Test real delay with a target…               dialog → `pool.test` egress input job loop
    Sources (N) ▸                                pages; snapshot from `pool.sources` (key `pool.sources`)
      <source> ▸                                 id · kind · N records · ok|error: <redacted reason> (no origin/path/URL)
        Refresh this source                      job `pool.refresh` with source id
        Repoint to file…                         only file/v2rayn sources; dialog file picker → `pool.repoint`
        Remove source (keep shared exits)        job `pool.remove-source`
        Remove source and delete its exits…      job `pool.remove-source` with purge-records
    Add exit ▸
      From share link…                           dialog → `pool.add` kind=link job
      From file…                                 file picker → `pool.add` kind=file job
    Import source ▸
      Share link…                                dialog → `import` kind=link job
      Local file…                                file picker → `import` kind=file job
      Subscription URL…                          dialog → `import` kind=subscription job
      v2rayN export…                             file picker → `import` kind=v2rayn job
    Refresh all sources                          job
    Re-rank now
    Test tcping selected exit | Test tcping      job (a sidecar exit needs a target)
  Desktop proxy ▸
    Desktop proxy: <state>                       disabled (info row)
    Desktop proxy (system settings)              checkbox (unchecked→set، checked→restore)
    Refresh status
    Restore previous settings…
    Clear without restoring…
  Env proxy ▸
    Env proxy: <mode> · <applied|not applied>    disabled (info row)
    System package managers: <state>             disabled (info row)
    Install/repair package-manager proxy helper… job via system authorization (`Administrator`/pkexec)
    Remove package-manager proxy helper…         job via system authorization (`Administrator`/pkexec)
    Unavailable: <fixed reason>                  disabled (only when helper action blocked)
    Follow desktop proxy | Always on | Off       radios
    SOCKS ALL_PROXY (socks5h)                    checkbox (`env.socks` on/off)
    Refresh status
    Files (N) ▸                                  per file: managed|drift|missing|unmanaged · scope · path (info rows)
    Unavailable: <fixed reason>                  disabled (only when blocked)
  Diagnostics ▸
    Run doctor                                   job
    Diagnose destination…                        dialog → `diagnose` input job (generic result, no destination)
    Doctor results ▸                             info rows
    Warnings (N) ▸                               info rows
    Show log path
    Environment ▸                                info rows
  Data ▸
    Back up state now                            job
    Restore backup…                              file picker job (`restore`; StartDir backup derived from state path, filter `state-*.json`)
  Updates ▸
    <engine> · <status>                          disabled (info row), one row per engine
    Check for updates now                        job
    Install <engine> update                      action (offered only with a completed check's update; D33)
    Install/update xray                          action (fixed update-any; key `updates.install-fixed.xray`)
    Install/update sing-box                      action (fixed update-any; key `updates.install-fixed.sing-box`)
    Restart engine to apply                      action (only while a restart is pending)
  Privacy ▸
    Show MAC status                              action
    Randomize MAC (stable per network)           action (disabled while TUN is on/transitional)
    Randomize MAC (random each connect)          action (same TUN gate)
    Restore previous MAC                         action (same TUN gate)
    Forget MAC change record                     action (not TUN-gated)
    MAC: <profile> · <device> · <live>           disabled (preview info row, when known)
    MAC change unavailable: <reason>             disabled (only when gated)
    Turn off TUN to change MAC                   corrective action (only when TUN on blocks MAC apply/revert)
  Settings ▸
    Start at login: On/Off                       checkbox
    Check for updates                            checkbox
    Install updates automatically                checkbox
    TLS fragmentation (stealth)                  checkbox
    UDP failover                                 checkbox
    Advanced configuration ▸
      HTTP listener (applies at next engine start)…   dialog → `config set http_listen`
      SOCKS listener (applies at next engine start)…  dialog → `config set socks_listen`
      Log level ▸                                Debug | Info | Warning | Error | None radios
      Diagnostics ▸
        <state summary>                          disabled (info row, when config known)
        Diagnostics enabled                      checkbox
        Queue limit… | Max concurrent… | Retention days…  dialogs → `config set`
      Probes ▸
        <state summary>                          disabled (info row, when config known)
        Probe targets…                           dialog → `config set probes.targets` (empty clears)
        Probe timeout (ms)… | Cooldown base (s)… | Cooldown max (s)…  dialogs → `config set`
    Engine: <mode> · <availability> · <version>  disabled (info row)
    Engine reason: <safe reason>                 disabled (info row)
    Settings unavailable: configuration was not read  disabled (only when config unknown)
    Applies at the next engine start             disabled (only while a restart is pending)
    Restart engine to apply                      action (only while a restart is pending)
    <config summary>                             disabled (info row)
    <data paths>                                 disabled (info row)
  Advanced ▸
    Restart engine
    Terminal menu…                               fallback/CLI for excluded operations
    Restart warning: <reason>                    disabled (applied, not cleared, or unknown)
  Last action: <short result>                    disabled (info row)
  Quit ▸
    Quit RouteLatch
    Restore desktop proxy and quit
    Quit and keep desktop proxy
```

**سطح‌های D91 در عمل.** جزئیات هر بخش:

- **Rules/Bypass:** زیرمنوی مشترک پنج‌نوعی `Add rule`/`Add bypass` operand را از
  dialog می‌گیرد و action را به job `rule add`/`bypass add` با همان
  `Input`/`RuleKind`/`NarrowSuffix` می‌فرستد. نتیجه فقط شمارش/اضافه‌شدن عمومی است
  و operand یا دامنه را echo نمی‌کند (`Approved rule added`، `Bypass entry added`،
  `already` بدون مقصد). برای `domain_suffix` گزینهٔ پیش‌فرض eTLD+1 و گزینهٔ
  narrow (`narrow_suffix=true`) جداست. تبدیل rule دامنه شامل «Convert to domain
  suffix» (پیش‌فرض eTLD+1) و «Convert to domain suffix (narrow)» است و
  `domain_suffix` به exact تبدیل می‌شود؛ IP/CIDR دیگر ردیف disabled ندارد و فقط
  Details نوع را نشان می‌دهد. گیت دامنهٔ job (`domainRules`) و stopped/transition
  طبق §۷.۳ است؛ dialog هرگز داخل lock کنترلر اجرا نمی‌شود و cancel no-op است.
- **Pool و sourceها:** `Test real delay with a target…` از dialog یک target
  می‌گیرد و `pool.test` (kind=egress) را با cursor/next_cursor تا پایان با
  نام job `pool real delay target` تکرار می‌کند؛ نتیجه عمومی است و target در
  label/notification/Last action نمی‌آید. `Add exit` دو شکل link/file و
  `Import source` چهار شکل link/file/subscription/v2rayn دارند؛ هر دو job با
  نتیجهٔ عمومی «Added/Imported N valid, N invalid, N unsupported» هستند. فهرست
  `Sources (N)` از snapshot `pool.sources` می‌آید و هر source با ID کوتاه، kind،
  شمار رکورد و ok/error نمایش داده می‌شود؛ origin/مسیر/URL هرگز در label یا
  snapshot نیست و خطای source با redaction (`[link]`/`[host]`/`[path]`) و سقف
  label می‌آید. `Repoint to file…` فقط برای sourceهای file/v2rayN است؛ حذف
  پیش‌فرض «keep shared exits» است و `Remove source and delete its exits…` با
  `purge_records` صریح جدا شده است. `Pinned: none` و ردیف‌های مرده حذف شده‌اند؛
  ردیف Pinned فقط با پین واقعی دیده می‌شود. هیچ ردیف «Add/import… (Terminal menu)»
  یا `Add/import` غیرفعال وجود ندارد.
- **Diagnostics/Data:** `Diagnose destination…` یک destination از dialog می‌گیرد
  و job `diagnose` را با نتیجهٔ عمومی (`Diagnose finished: N attempts · eligible/
  not eligible`) اجرا می‌کند؛ destination در نتیجه/label/log نیست. Diagnose فقط
  در mode `targeted` و با engine آماده/status معلوم فعال است؛ در modeهای دیگر
  یا transition/stopped غیرفعال با ردیف ثابت `Diagnose unavailable: ...` است و
  کلیک مستقیم `ErrBlocked` می‌دهد (مستقل از checkbox خودکار
  `diagnostics.enabled`). `Restore backup…` واقعی است: file picker با StartDir
  دایرکتوری `backup` کنار canonical state path (اگر معلوم باشد؛ مسیر خام فقط
  داخلی و بدون نمایش/لاگ) و فیلتر `state-*.json` باز می‌شود؛ آدرس
  فایل فقط `Ref` همان `restore` است و نتیجهٔ موفق `Backup restored` عمومی است.
  restore job انحصاری/process-exclusive است (در کنار هیچ job دیگری شروع نمی‌شود
  و همهٔ mutationها را می‌بندد) و پس از موفقیت `RefreshAll` همهٔ لایه‌ها را تازه
  می‌کند، چون restore می‌تواند routing/pool/desktop/env را عوض کند.
  `Back up state now` مثل قبل است.
- **DNS:** `Set DNS resolver…` و `Set resolver server name…` از dialog مقدار
  می‌گیرند و به jobهای `config.set` با کلید `dns.resolver`/
  `dns.resolver_server_name` می‌روند (server-name خالی = clear). URL/سرور-نام
  هیچ‌جا در label، نتیجه، notification، Last action یا log نمی‌آید و در
  ConfigView/منوی tray ذخیره/نمایش نمی‌شود؛ `config get` در CLI تنها جای نمایش
  این مقادیر است و tray هرگز مقدار را تکرار نمی‌کند.
  دلیل غایب/نامعتبر بودن resolver و غایب/ناسازگار بودن helper به اقدام tray
  اشاره می‌کند (`use Set DNS resolver in the DNS menu`، `install/reinstall ... from
  the TUN menu`). checkbox `DNS through the pool (DoH)` همان `dns.on`/`dns.off`
  است و گیت‌های resolver/helper/unsupported/state/job خود را دارد.
- **TUN:** زیرمنوی TUN دو action جدید `Install/repair TUN helper…` و
  `Remove TUN helper…` دارد که هر دو job از مسیر `Administrator`/pkexec هستند
  (بدون terminal/shell/خروجی خام) و gate آن‌ها با TUN status معلوم در
  `off`/`error`/`unavailable` (از جمله engine `stopped` اگر status معلوم
  باشد) باز است؛ نصب helper به‌علاوه config معلوم می‌خواهد و با نبود آن دلیل
  ثابت `configuration is unavailable` می‌گیرد (remove config نمی‌خواهد)؛ در TUN `on`/`starting`/`stopping`، status نامعلوم یا engine
  گذرا/غیرقابل‌دسترس با دلیل ثابت disabled می‌مانند. labelها/دلیل‌ها دیگر
  کاربر را به اجرای sudo در ترمینال راهنمایی نمی‌کنند و helper operations
  مقصد/URL/credential ندارند. toggle و disable در stopped همچنان طبق قواعد
  قبل‌اند؛ خاموش‌کردن TUN هیچ‌گاه بی‌صدا انجام نمی‌شود.
- **Privacy/MAC:** MAC apply/revert هنگام TUN `on`/`starting`/`stopping` یا
  engine گذرا disabled و دلیل ثابت `MAC change unavailable: TUN must be off`
  نمایش داده می‌شود؛ اگر علت `TUN must be off` باشد یک action اصلاحی صریح
  `Turn off TUN to change MAC` (`tun.disable`) اضافه می‌شود. این action خود
  تحت gate/job معمول TUN است و هرگز به‌طور خودکار TUN را خاموش نمی‌کند.
  `Forget MAC change record` همچنان گیت TUN ندارد؛ preview و اطلاعات MAC
  ردیف غیرقابل‌کلیک‌اند.
- **Env proxy:** `SOCKS ALL_PROXY (socks5h)` یک checkbox با action `env.socks`
  و مقدار `on`/`off` است. Install/repair و Remove package-manager helper دو job
  از `Administrator`/pkexec با `--proxy http://<configured HTTP listener>` هستند؛
  نصب helper تا وقتی config معلوم نباشد disabled است (`configuration is
  unavailable`) و remove config نمی‌خواهد؛
  پس از موفقیتشان هم core و هم `env.status`/`proxy status` تازه می‌شوند تا
  `System package managers` و دلایل دوباره خوانده شوند. رادیوهای mode و
  `Refresh status` مثل قبل‌اند؛ Files/notice بدون مقدار یا secret است.
- **Settings/Updates:** `Advanced configuration` فقط کلیدهای غیرحساس config را
  نشان می‌دهد: listenerهای HTTP/SOCKS با dialog، رادیوهای Log level
  (`debug`/`info`/`warning`/`error`/`none`)، `Diagnostics` (enabled checkbox،
  queue limit، max concurrent، retention days) و `Probes` (targets با
  ورودی comma-separated و خالی=clear، timeout ms، cooldown base/max). مقادیر
  از `config get` می‌آیند؛ `dns.resolver` و `dns.resolver_server_name` عمداً
  در ConfigView/این زیرمنو ذخیره یا نمایش داده نمی‌شوند. checkbox/radioها و
  مقادیر ثابت با `ActionConfigSet` و مقادیر dialog با `ActionConfigSetValue`
  هر دو `config.set` را با کلید/مقدار دقیق می‌فرستند و job نیستند ولی دامنهٔ
  `domainSettings` و گیت config/engine را دارند. کلیدهای
  `privacy.tls_fragment`، `http_listen`، `socks_listen`، `log_level` و
  `probes.targets`/`probes.timeout_ms`/`probes.cooldown_base`/
  `probes.cooldown_max` اثرشان start بعدی engine است و `restartPending` را
  روشن می‌کنند؛ نصب engine که restart لازم دارد هم همین flag را روشن می‌کند.
  ردیف‌های `Applies at the next engine start` و `Restart engine to apply` در
  Settings و `Restart engine to apply` در Updates فقط تا وقتی `restartPending`
  است دیده می‌شوند و با ready event پاک می‌شوند. Updates علاوه بر ردیف‌های
  پیشنهادی پس از check کامل‌شده، دو action ثابت `Install/update xray` و
  `Install/update sing-box` با `update-any` دارد که نصب engine غایب/به‌روزرسانی
  صریح را بدون نیاز به check کامل ممکن می‌کند؛ ردیف `Install <engine> update`
  همچنان فقط برای update پیشنهادی `Error==""` و `Checking=false` است.
  هیچ نصبی خودکار restart نمی‌کند.
- **ردیف‌های غیرقابل‌کلیک و disabled:** status/warning/doctor/environment/
  summary/path/preview/Last action همیشه label غیرقابل‌کلیک‌اند نه گزینه.
  disabledهای واقعی با دلیل ثابت باقی می‌مانند: job هم‌زمان/هم‌دامنه یا
  process-exclusive، engine loading/starting/restarting/unavailable، stopped
  برای mutationهای غیرمجاز، desktop پشتیبانی‌نشده، autostart با data-dir
  سفارشی یا conflict سرویس، Accept پیشنهاد route با `destination_redacted`،
  Recheck پیشنهاد `unroute`، statusهای ناشناخته/helper ناشناخته، و نبود
  config/resolver/helper. ردیف‌های مرده (از جمله IP/CIDR convert،
  `Pinned: none`، `Restore backup… (CLI)`، `Add/import… (Terminal menu)` و
  `Restart engine to apply` بی‌شرط) حذف/شرطی شده‌اند.

**ردیف‌های Updates/Privacy/Settings (D73–D79/D91؛ پیاده‌شده).** درخت بالا همان
ردیف‌های واقعی tray است. Settings چهار checkbox مستقل دارد — `Check for updates`،
`Install updates automatically`، `TLS fragmentation (stealth)` و
`UDP failover` — که هر کدام با یک کلیک `config set <key> on|off` را با جفت
کلید/مقدار دقیق (نه پارس label) می‌فرستند؛ `External Xray engine` با D89 حذف
شده و دیگر ردیفی ندارد. `TLS fragmentation` فقط در start بعدی اثر می‌کند و
`restartPending` را روشن می‌کند؛ advanced configuration کلیدهای غیرحساس
listener/log/diagnostics/probes را با dialog/radio/checkbox و همان `config set`
پوشش می‌دهد. `UDP failover` فقط همین یک ردیف Settings است و در زیرمنوی `UDP` ردیف تکراری
ندارد (بازنگری D69 در همین batch)؛ toggle زنده است و هیچ flowای را نمی‌بندد.
ردیف‌های `Applies at the next engine start` و `Restart engine to apply` در
Settings (و `Restart engine to apply` در Updates) فقط تا وقتی `restartPending`
باشد دیده می‌شوند؛ نصب موفق engine که restart لازم دارد نیز همین flag را روشن
می‌کند.

زیرمنوی `Updates` هر engine را با یک ردیف وضعیت نشان می‌دهد (`xray · 26.3.27 →
26.3.28`، `sing-box · up to date`، `sing-box · optional, not installed`،
`checking…` یا `error: <redacted>`). ردیف ریشهٔ `Update available · <engines>`
فقط پس از یک بررسی کامل‌شده و فقط برای updateهای پیشنهادی ظاهر می‌شود؛ بررسی
در جریان یا خطا هرگز ادعای update نمی‌کند. `Check for updates now` یک job است.
برای هر engine که بررسی کامل‌شده update پیشنهاد داده باشد، یک ردیف تک‌کلیکی
`Install <engine> update` هست (بدون Confirm/Cancel، D33)؛ نصب برای engine
نصب‌نشده هم کار می‌کند. علاوه بر آن دو ردیف ثابت `Install/update xray` و
`Install/update sing-box` (`Target.UpdateAny=true`) همیشه هستند تا نصب/به‌روزرسانی
صریح یک engine غایب یا قدیمی بدون نیاز به check کامل‌شده از tray ممکن باشد؛
منوی ترمینال هم همان ردیف‌های ثابت نصب هر دو engine را دارد. `Restart engine to
apply` فقط restart صریح است و تنها وقتی `restartPending` است نمایش داده می‌شود؛
هیچ نصبی خودکار restart نمی‌کند. MAC زیر `Privacy` مستقیم است: `Show MAC status`، دو ردیف
`Randomize MAC (stable per network)` / `(random each connect)`،
`Restore previous MAC` و `Forget MAC change record`، به‌همراه ردیف preview و
reason. `apply`/`revert` هنگام TUN `on`/`starting`/`stopping` یا engine
گذرا disabled می‌شوند؛ اگر TUN on باعث بستن آن‌ها باشد، action اصلاحی صریح
`Turn off TUN to change MAC` (`tun.disable`) اضافه می‌شود و هرگز TUN بی‌صدا
خاموش نمی‌شود. `reset` گیت نمی‌شود چون NetworkManager را صدا نمی‌زند.
همهٔ این ردیف‌ها مثل بقیهٔ tray تک‌کلیکی‌اند (D33)؛ تنها Confirm/Cancel موجود،
جفت مستند D70 برای تغییر واقعی به all-proxy با `healthy == 0` است.

**آیکن tray (D50).** آیکن با اندازهٔ منطقی ۲۲px از سه لایهٔ مستقل ساخته می‌شود و
همان هنر در رزولوشن‌های ۲۲/۲۸/۳۳/۳۹/۴۴/۵۵/۶۶/۸۸ به StatusNotifierItem داده
می‌شود تا پنل HiDPI/بزرگ‌شدهٔ host به‌جای بزرگ‌کردن بیت‌مپ ۲۲px، رندر بومی و
دقیقاً هم‌اندازهٔ دستگاه را ۱:۱ انتخاب کند (۲۸px برای ۱٫۲۵x، ۳۳px برای ۱٫۵x،
…؛ تصمیم کاربر ۲۰۲۶-۱۲-۰۸)؛ ۲۲px اول فهرست می‌ماند تا host تک‌pixmap همان
اندازهٔ منطقی قبلی را بگیرد. در ۲۲/۲۸/۳۳px نسخهٔ **optical** D72 با مسیر
`15/128`، گره‌های `12.5/128` و حلقه/میلهٔ بج ضخیم‌تر رندر می‌شود تا در پنل
۱x–۱٫۵x هستهٔ سفید مسیر از بین نرود؛ ۳۹px و بالاتر دقیقاً هندسهٔ
`packaging/routelatch.svg` را نگه می‌دارند و آن فایل/آیکن بسته تغییری نمی‌کند.
هر رندر با alpha **premultiplied** ذخیره می‌شود؛ نوشتن رنگ غیر-premultiplied
در `image.RGBA` باعث می‌شد host یک‌بار دیگر تقسیم بر alpha کند و دور بدنهٔ
گردگوشه هالهٔ صورتی/سبز بیفتد (رفع ۲۰۲۶-۱۲-۱۳). هر لایه از یک
token سرویس می‌آید، نه از محاسبهٔ محلی: بدنه و مسیر **همان آیکن برنامه**
(`packaging/routelatch.svg`) هستند — مربع گردگوشهٔ full-bleed با مسیر S و دو
گره — و حالت فقط از رنگ بدنه می‌آید، نه از یک علامت داخلی؛ بنابراین بج
بالا-راست پروکسی دسکتاپ می‌تواند گرهٔ بالای مسیر را بپوشاند (تصمیم کاربر
۲۰۲۶-۱۲-۰۱؛ طرح برای بج‌ها جابه‌جا یا کوچک نمی‌شود). بدنه در `ready` رنگ mode است
(targeted `#2f81f7`، all-proxy `#a371f7`، all-direct `#6e7681`؛ mode ناشناخته/خالی
رنگ targeted را نگه می‌دارد) و در حالت‌های غیر ready رنگ چرخهٔ عمر
(starting/loading `#8b949e`، stopped `#d29922`، restarting `#39c5cf`،
unavailable `#f85149`)، پس restarting فیروزه‌ای با all-proxy بنفش اشتباه نمی‌شود.
بج پایین-راست همان TUN است (on سبز `#2ea043`، error نارنجی `#db6d28` با `!`،
pending آبی `#58a6ff`، off حلقهٔ توخالی؛ token غایب اثری ندارد). بج بالا-راست
پروکسی دسکتاپ است (on توپر `#f0f6fc`، off حلقهٔ `#8b949e`، conflict/read-error
نارنجی `#db6d28` با `!`، unknown بدون بج) و بج بالا-چپ هشدار pool (`#c88a04`،
D48) جای خود را حفظ می‌کند. tooltip بعد از هدر status بخش‌های ثابت
`· TUN <on|off|error|pending>` (فقط وقتی سرویس TUN را گزارش کرده)،
`· desktop <on|off|conflict|unknown>` و — فقط
وقتی env معلوم است — `· env <on|off>` را دارد؛ env بج گرافیکی ندارد چون سه جای
بج ثابت‌اند. هیچ بخش tooltip مقدار فایل، مقصد یا hostname ندارد (D21) و کل
tooltip با `SanitizeHeader` به ۱۲۰ rune بریده می‌شود.

**TUN (R16-F؛ بازنگری D91 ۲۰۲۶-۱۲-۲۹).** زیرمنوی TUN نمای `status.tun`، دو op
`tun.enable`/`tun.disable` و دو job ممتاز `Install/repair TUN helper…` و
`Remove TUN helper…` دارد؛ هیچ state، route یا helper مستقلی در tray نیست.
state/desired/helper/DNS/UDP/آخرین خطای امن و warningهای TUN نمایش داده
می‌شوند. به‌جای دو آیتم جدا، یک checkbox با کلید `coverage.toggle` و متن
`TUN mode (system-wide)` وجود دارد (D51): unchecked کلیکش `tun.enable` و
checked کلیکش `tun.disable` را می‌فرستد؛ هر دو با همان کلیک صریح اجرا می‌شوند
(enable تغییر پوشش کل host و disable کاهش پوشش است؛ D33). کلیدهای قبلی
`coverage.enable`/`coverage.disable` حذف شده‌اند و دیگر بخشی از قرارداد نیستند.
Enable فقط با engine Ready، mode غیر stopped، helper `installed` و وقتی TUN در
on/starting/stopping نیست فعال است و برای retry در off/error/unavailable باز
می‌ماند؛ Disable در هر mode از جمله stopped فعال است مگر اینکه TUN قطعاً off
و desired=false باشد. یک job در دامنهٔ دیگر (pool/backup/doctor/…) toggle را
غیرفعال نمی‌کند؛ تنها job انحصاری در حال اجرا (restart/quit+restore/TUN
transition) یا تغییر هم‌زمان TUN آن را می‌بندد (D56). آیتم غیرقابل‌اجرا با ردیف
`coverage.reason` و دلیل کوتاه disabled می‌شود، نه حذف یا checkbox جعلی.
`Install/repair TUN helper…` و `Remove TUN helper…` jobهای `Administrator`/pkexec
هستند و فقط وقتی TUN status معلوم در `off`/`error`/`unavailable` باشد (از جمله
engine `stopped` با status معلوم) فعال‌اند؛ در TUN `on`/`starting`/`stopping`،
status نامعلوم یا engine گذرا/غیرقابل‌دسترس با ردیف `coverage.helper.reason` و
دلیل ثابت disabled می‌مانند. labelها/دلیل‌ها دیگر به اجرای sudo در ترمینال
اشاره نمی‌کنند و `--socks` فقط از listener SOCKS در حال اجرا به fixed argv
pkexec می‌رود. `routelatch tun setup|uninstall` همچنان فرمان privileged CLI با
sudo است (از management socket عبور نمی‌کند) و برای TUN gate/toggle از tray
کافی است helper نصب باشد. labelها
هیچ مقصد/URL/credential ندارند و interface فقط با شکل نام مجاز نمایش داده
می‌شود. آیکن، TUN active/error/desired-off را به‌صورت بج پایین-راست جدا از
حالت‌های engine نشان می‌دهد (§۱۰.۲، D29، D50).

**UDP (D45).** زیرمنوی ریشهٔ `UDP` (کلید گره `udp`) سطح کنترل مستقل pilot است و
فقط نمای `status` و op `udp.mode` را مصرف می‌کند؛ هیچ سیاست، route، شمارنده یا
state مستقلی در tray نیست. خط وضعیت (کلید `udp.status`) متن
`UDP: <mode>[ · route <direct|proxied|blocked>]` است: `<mode>` همان
`status.udp_mode` است (`off|on-block|on-fallback`، و `unknown` اگر payload مقدار
معتبر نداشته باشد) و واژهٔ route فقط وقتی `status.tun` معلوم و `state=on` است از
`tun.udp` می‌آید؛ در off/unavailable/transitional حذف می‌شود تا مسیر اعمال‌نشده
ادعا نشود. سه رادیوی تک‌کلیکی با کلیدهای `udp.mode.off`، `udp.mode.on-block` و
`udp.mode.on-fallback` و متن‌های `Off — no UDP proxy`،
`On — block pool limits (on-block)` و `On — direct fallback (on-fallback)` هر
کدام `ActionUDPMode` را با `Target.UDPMode` (enum، نه پارس label) به op
`udp.mode` می‌فرستند؛ رادیو روی `status.udp_mode` فعلی است. در طول jobهای بی‌ارتباط (pool/backup/doctor/desktop/env) آیتم‌ها فعال می‌مانند و فقط تا پایان jobهای
انحصاری (restart، quit+restore و TUN) و در حالت‌های loading/starting/unavailable/restarting
آیتم‌ها disabled‌اند. در `stopped` تغییر preference مجاز است، چون برای start بعدی
persist می‌شود. اگر `status.tun` در payload نباشد یا `udp_mode` ناشناخته باشد،
آیتم‌ها disabled و یک ردیف `udp.mode.reason` با متن ثابت
`Unavailable: UDP status is unavailable from this engine` یا
`Unavailable: the configured UDP mode is unknown` نمایش داده می‌شود. وقتی گیت
بالا فعال نیست، mode جاری هم enable می‌ماند و کلیک آن یک فراخوانی idempotent است
(بدون close). نتیجه در
«Last action» و notification به شکل `UDP mode: <mode>` است و فقط اگر شمارنده
غیرصفر باشد ` · 1 flow closed` / ` · N flows closed` (برای N>1) و/یا
` · N pending closed` اضافه می‌شود؛ هیچ
مقصد/دامنه/credentialی در label، نتیجه یا log نمی‌رود (D21).
**D69 (بازنگری ۲۰۲۶-۱۲-۱۴):** `udp failover on|off` همان toggle زنده است و در
tray دقیقاً یک ردیف checkbox با label `UDP failover` در زیرمنوی `Settings` دارد؛
زیرمنوی `UDP` ردیف failover جدا یا تکراری ندارد و کلیک همان `config set
udp_failover` را می‌فرستد (D33). `udp status` فیلد additive `udp_failover` و شمارنده‌های `failover_attempts`/
`failover_success`/`failover_refused` را بدون مقصد نشان می‌دهد؛ `pool list` هم
فیلد `udp_capability` سه‌حالتی را اضافه می‌کند. هیچ‌کدام destination/port/domain
یا credential ندارند و toggle زنده هیچ flow‌ای را نمی‌بندد.

**DNS (D80/R16-I-1؛ بازنگری D91 ۲۰۲۶-۱۲-۲۹).** زیرمنوی ریشهٔ `DNS` (کلید گره
`dns`) نمای `status.dns` authoritative (با mirror کردن `status.tun.dns` وقتی
payload قدیمی `status.dns` ندارد) را مصرف می‌کند، دو dialog-action
`Set DNS resolver…` (`config.set dns.resolver`) و `Set resolver server name…`
(`config.set dns.resolver_server_name`؛ ورودی خالی = clear) را به jobهای دامنهٔ
DNS می‌فرستد و checkbox را به opهای `dns.on`/`dns.off`
(اکشن‌های `ActionDNSEnable`/`ActionDNSDisable` با نام پایدار `dns.enable`/
`dns.disable`) نگاشت می‌کند؛ resolver URL، server-name، query، دامنه، مقصد یا
exit هرگز در خط وضعیت، checkbox، label، دلیل، نتیجه یا log نمایش داده نمی‌شود
(D21) و در ConfigView/تنظیمات advanced ذخیره/نمایش داده نمی‌شود. پاسخ dialog
فقط `Value` همان `config.set` است. خط وضعیت (کلید `dns.status`) یکی از سه متن
ثابت `DNS: Direct`، `DNS: Pool (DoH)` یا `DNS: Pool unavailable` است و مقدار
ناشناخته/غایب هرگز `Direct` نمایش داده نمی‌شود. یک checkbox تک‌کلیکی با کلید
`dns.toggle` و متن `DNS through the pool (DoH)` روی `desired=pool` علامت می‌خورد.
**به‌روزرسانی D82/A27 و D91:** در follow-up D82، `Terminal menu` پرامپت resolver و
پرامپت set/clear برای `dns.resolver_server_name` داشت (ورودی خالی = clear)؛ D91
همان دو ورودی را با dialog بومی به tray هم آورد و مقدارها همچنان هرگز در
label/result/notification نمی‌آیند. جزئیات و قواعد اعتبارسنجی/apply در §۱۲.۹ است.
Enabling تنها وقتی فعال است که resolver `configured` باشد، helper `installed` باشد
و engine در حالت‌های starting/unavailable/restarting نباشد؛ برای Enabling،
نبود/نامعلوم‌بودن `status.dns` یا `status.tun`، `dns_pool_unsupported` در
`status.warnings`، resolver غایب/نامعتبر/نامعلوم یا helper
غایب/ناسازگار/نامعلوم با ردیف `dns.reason` (`Unavailable: <fixed reason>`)
disabled می‌شود؛ دلیل resolver غایب/نامعتبر به `Set DNS resolver in the DNS
menu` و دلیل helper به `install/reinstall ... from the TUN menu` اشاره می‌کند.
موتور همیشه خارجی Xray مانع DNS نیست (D89). در TUN خاموش یا mode `stopped` enabling مسدود نمی‌شود؛ wish ذخیره و
`dns_pool_requires_tun` گزارش می‌شود. Disable پس از معلوم‌بودن status از شرط‌های
resolver/helper/unsupported آزاد است چون `dns off` همیشه موفق است، ولی
engine در starting/unavailable/restarting و job انحصاری (restart، quit+restore،
TUN/coverage transition، MAC؛ D56) آن را هم blocked می‌کنند. در طول jobهای بی‌ارتباط
فعال می‌ماند و در loading زیرمنو ساخته نمی‌شود. نتیجه در
«Last action»/notification متن ثابت بدون URL/query است و هرگز direct/off را وقتی
تأیید نشده ادعا نمی‌کند.

**Env proxy (D49؛ بازنگری D91 ۲۰۲۶-۱۲-۲۹).** زیرمنوی ریشهٔ `Env proxy` (کلید
گره `envproxy`) بین `Desktop proxy` و `Diagnostics` قرار می‌گیرد و نمای
`env.status`، op `env.set`، checkbox `env.socks` (`SOCKS ALL_PROXY (socks5h)`)
و دو job ممتاز helper پکیج‌منیجر (`Install/repair package-manager proxy
helper…` / `Remove package-manager proxy helper…`) را مصرف می‌کند؛ هیچ حالت،
مقدار یا فایل مستقلی در tray نیست. خط وضعیت
(کلید `envproxy.status`) متن `Env proxy: <mode> · <applied|not applied>` است
(`<mode>` همان `mode` payload و یکی از سه حالت است؛ خواندن ناموفق متن جدا دارد)؛
خطای خواندن
`Env proxy: status read failed` و حالت اول `Env proxy: loading…` است. سه رادیوی
انحصاری با کلیدهای `envproxy.mode.auto`، `envproxy.mode.on` و
`envproxy.mode.off` و متن‌های `Follow desktop proxy`، `Always on` و `Off` هر کدام
`ActionEnvSet` را با `Target.ProxyEnvMode` (enum، نه پارس label) به `env.set`
می‌فرستند و روی mode فعلی check می‌شوند (D51). `envproxy.refresh` فقط
`env.status` را می‌خواند و نتیجه در Last action به شکل
`Env proxy: <mode> · applied|not applied` (یا `· drift` وقتی فایلی drift دارد)
گزارش می‌شود. زیرمنوی `envproxy.files` با عنوان `Files (N)` هر فایل را
`managed|drift|missing|unmanaged · <scope> · <path>` نشان می‌دهد و notice سرویس
یک ردیف `envproxy.notice` است؛ هیچ محتوا/مقدار/secretی نمایش داده نمی‌شود و
مسیرها sanitize می‌شوند. checkbox سوکس با action `env.socks` مقدار on/off را به
همان op می‌فرستد؛ helperهای سیستمی از `Administrator`/pkexec با
`--proxy http://<configured HTTP listener>` اجرا می‌شوند، هیچ terminal/shell/خروجی
خامی ندارند و نتیجه/دلیل هیچ URL یا credentialی نشان نمی‌دهد. پس از موفقیت
نصب/حذف helper، هم core و هم `env.status`/`proxy status` تازه می‌شوند تا ردیف
`System package managers` و دلایل به‌روز باشند. چون `env.set` خودش job است، رادیوها در طول یک `env.set`
دیگر (و در حالت‌های loading/starting/unavailable/restarting) disabled و یک ردیف
`envproxy.mode.reason` با `Unavailable: <fixed reason>` نمایش داده می‌شود؛ در
`stopped` تغییر preference مجاز است و برای start بعدی persist می‌شود (چون listener
باز نیست، apply همان لحظه انجام نمی‌شود و فقط فایل‌های همین state که قبلاً apply
شده‌اند revert می‌شوند). jobهای دامنه‌های مستقل هم‌زمان اجرا می‌شوند، پس `env.set`
در طول یک pool/backup/doctor job قابل شروع است؛ فقط یک job هم‌دامنه و jobهای
انحصاری در حال اجرا آن را می‌بندند (D56). این زیرمنو هیچ ادعای
پوشش برای پروسهٔ در حال اجرا نمی‌کند (§۴.۹).

هدر وضعیت کوتاه است: `Targeted · 156 usable · 4 healthy · 3 open` (همیشه هر دو
شمارش)، `Targeted · no usable exit · retrying` (یا `All proxy · …` در D48؛ وقتی
`retrying=false` است `… · no usable exit · nothing to check`)، و در D70
`Targeted · no healthy exit · 156 usable · retrying` (یا `… · nothing to check`)،
`All direct · 3 open`، `Stopped · listeners closed` یا
`Engine unavailable; retrying…`. در all-direct شمار pool در هدر نمایش داده
نمی‌شود چون انتخاب خروجی موضوعیت ندارد؛ در stopped/unavailable actionهای
نامعتبر غیرفعال می‌شوند. `Restart engine` در حالت stopped به‌صورت یک آیتم اضافی در ریشه با
متن «Restart engine to resume» هم دیده می‌شود؛ action یکی است. هر صفحهٔ pool، rules
و proposals دقیقاً ۲۰ آیتم دارد (`PageSize`). صفحه‌بندی Previous/Next ندارد: انتهای
هر صفحه یک زیرمنوی `Page n/m` است که صفحهٔ بعد داخل آن قرار دارد و همین‌طور تا آخر.
این صفحه‌بندی منو را در همان بازشدن نگه می‌دارد، ولی عمق را یک سطح به‌ازای هر صفحه
بالا می‌برد؛ سقف ساخت درخت ۵۱۲ سطح است، پس با PageSize=20 حدود ۱۰٬۰۰۰ رکورد در
یک فهرست قابل دسترسی است (۲۰۰۰ رکورد ≈ ۱۰۰ سطح). رفتار host واقعی D-Bus با منوی
بسیار عمیق و هزینهٔ کلیک‌های زنجیره‌ای آزمون‌نشده است (R-31). گروه‌های pool از
`Counts` و `status` همان `pool list` می‌آیند: Healthy، Reachable · tcping checked،
Untested، Cooling و Unsupported/Invalid. Healthy و Reachable با تأخیر صعودی مرتب
می‌شوند و ردیف بدون اندازه‌گیری آخر می‌آید؛ هر exit برچسب `· N ms` یا `· tcping —`
دارد. Reachable یعنی endpoint شاهد دارد ولی egress اثبات نشده و Healthy نیست (D36).
در tray «Test real delay»، «Test real delay with a target…»، «Test tcping» و در صورت انتخاب exit «Test tcping selected exit» وجود دارد و در
ردیف هر exit «Test tcping this exit»؛ آیتم 20تایی همچنان وجود ندارد (D84/D91).
«Test real delay» یک job است و تا پایان آن actionهای دامنهٔ pool (به‌جز انتخاب خروجی
`pool select`/`auto`) و probe مشترک غیرفعال می‌مانند؛ انتخاب فقط selection/policy
را در یک commit اتمیک عوض می‌کند و نه رکورد، health یا هدف probe را، پس با probe
job تعارض ندارد؛ actionهای بی‌ارتباط مثل mode، rules، TUN، Env/Desktop و backup
فعال‌اند (D56)؛ «Test tcping selected exit»/«Test tcping» هم job هستند.
«Test tcping» و «Test tcping selected exit» از `pool.test` (kind=transport) و
`NextCursor` پایدار تا پایان (یا `--limit` صریح CLI) استفاده می‌کنند، پس رسیدن به
بودجهٔ probe داخلی یک برش باعث «stopped early» ساختگی نمی‌شود؛ یک job دیگر proposal
recheck هم‌زمان با آن اجرا نمی‌شود چون probe engine مشترک است؛ اگر نتیجهٔ نهایی
واقعاً ناقص (`truncated`) بماند یا مسیر دیگری برای ادامه نباشد، نتیجه «stopped
early» است و موفقیت اعلام نمی‌شود، و Stop listening هر job وابسته به probe engine
را interrupted می‌کند و نتیجه را کامل اعلام نمی‌کند.

برخلاف tcping که endpoint را می‌سنجد، «Test real delay» کل pool قابل‌dial را با
cursor و targetهای پیکربندی‌شده با egress probe به ترتیب پایدار pool (همان order
کاربر از `pool.Build`، نه بهترین‌تأخیر) پوشش می‌دهد و از `pool.scan` استفاده می‌کند.
مرتب‌سازی best-first فقط در گروه‌های نمایشی Healthy/Reachable است. بررسی کامل،
اتصال‌های کاربر را قطع نمی‌کند و mode/selected exit را تغییر نمی‌دهد. رکورد sidecar
بدون target قابل تأیید نیست؛ scan آن را `skipped` می‌شمارد، health نمی‌نویسد و job
نتیجه را `Real delay finished (T of N exits; K unverified: no egress target)`
می‌گوید. اگر برای pool غیرخالی هیچ exitی تأیید نشود (همه skipped یا همه canceled)
job موفقیت اعلام نمی‌کند و «Real delay finished» نمی‌گوید؛ pool خالی
`Real delay finished (0 exits)` است. منوی ترمینال سه ردیف جدا دارد: «Test tcping»
(`pool tcping`)، «Test real delay» (`pool real-delay`) و «Test real
delay with a target…» که یک target می‌پرسد و به `pool real-delay --target` نگاشت
می‌شود؛ D91 همین ورودی target را در tray با dialog بومی «Test real delay with a
target…» به job `pool.test` (kind=egress) با ورودی و loop مستقل `pool real delay
target` اضافه کرد (ورودی هرگز در label/result/log نیست). آن
فرمان با `pool.test` (kind=egress) و `results`/`truncated` همان cursor پایدار را روی
exitهای usable (یا `--exit`/`--limit`) تا پایان می‌پیماید و فقط همان یک target را
آزمایش می‌کند؛ این فرم `pool.scan` یا فهرست configure را اجرا نمی‌کند. فرم بدون
`--target` (`pool real-delay`) است که پیمایش کامل `pool.scan` با targetهای configure،
`skipped` و قواعد صادقانهٔ canceled را دارد (D83/D84).

**هشدار ماندگار دسترس‌پذیری pool (D48/D70).** فقط با engine آماده (Ready) و mode
targeted/all-proxy که `status.pool.alert.active=true` باشد، یک ردیف disabled در ریشه
(`No usable exit — checking the pool every 60s` وقتی reason=`no_usable_exit` و
`retrying=true`، وگرنه `No usable exit — add or import an exit, or configure a probe
target`؛ در D70 با reason=`no_healthy_exit` به‌جای آن `No healthy exit — checking the
pool every 60s` یا `No healthy exit — add or import an exit, or configure a probe
target`)، متن هدر (`… · no usable exit · retrying`/`… · nothing to check` یا
`… · no healthy exit · N usable · retrying`/`… · nothing to check`) و badge کهربایی
پایدار روی آیکن نمایش داده می‌شود.
badge artwork موتور را جایگزین نمی‌کند (موتور ممکن است سالم باشد) و جای TUN badge
را نمی‌گیرد. روی گذار به این حالت یک notification ماندگار با متن ثابت
`No usable exit: retrying every 60s.` (یا بدون retry:
`No usable exit: add or import an exit, or configure a probe target.`) و در D70
`No healthy exit: checking the pool every 60s.`/`No healthy exit: add or import an
exit, or configure a probe target.` و hintهای `urgency=2` و `expire_timeout=0` (تا
dismiss کاربر بماند) فرستاده می‌شود؛ گذار reason در همان episode notification تازه
نمی‌سازد. روی recovery (اولین exit سالم) یک notification عادی
`Pool recovered: an exit is available again` و پاک‌شدن badge/ردیف.
notification ماندگار و نتیجهٔ jobها دو slot کران‌دار جدا دارند تا نتیجهٔ job هشدار را
جایگزین نکند؛ متن‌ها ثابت و بدون مقصدند (D21). loading/starting/restarting/unavailable
و all-direct/stopped هرگز هشدار نمی‌دهند و یک status ناموفق گذار جعلی نمی‌سازد.
`since`/`next_retry_at` فقط در status دیده می‌شوند و در منو نمایش داده نمی‌شوند.

**حذف همهٔ پیشنهادها (D47).** «Clear decided/expired» همان `proposals.clear` است و
فقط decided/expired پس از retention را پاک می‌کند. «Clear all proposals (including
pending)» جداگانه، تک‌کلیکی و مستقل است و `proposals.clear_all` را صدا می‌زند: همهٔ
رکوردهای پیشنهاد از جمله pending حذف می‌شوند، retention دور زده می‌شود و قوانین
تأییدشده/مسیریابی دست‌نخورده می‌مانند. نتیجه در Last action/notification به شکل
`Cleared N proposals` گزارش می‌شود و در jobهای proposal (recheck)، jobهای انحصاری و حالت loading/unavailable/stopped غیرفعال است (D56).
`N` در «Proposals (N)» تعداد pending است؛ decided/expired زیر
«Show decided» و در صورت زیادبودن با همان صفحه‌بندی ۲۰آیتمی تودرتو می‌آیند.
فهرست صریح `rejected_permanently` (D92) جدا زیر «Rejected forever (N)» با همان
صفحه‌بندی می‌آید و هر رکورد زیرمنوی «Allow again» را به `proposals.unreject`
می‌فرستد؛ destination آن از نمای صریح list می‌آید و redaction pool endpoint
حفظ می‌شود. اگر `status.diagnostics.enabled=false` باشد، Accept/Reject/Reject forever/Recheck غیرفعال‌اند
(engine پیشنهاد جدیدی نمی‌سازد و این opها به diag نیاز دارند)؛ نمایش، Clear
decided/expired و Allow again باز می‌مانند. `Reject forever` و Allow again در
حالت stopped/loading/unavailable/job هم‌دامنه مثل بقیهٔ mutationهای proposal
غیرفعال‌اند؛ clear و clear --all هرگز رکوردهای دائمی را حذف نمی‌کنند. **Accept as domain suffix (D34).** برای
پیشنهاد `route` با مقصد hostname، آیتم `<proposal>.accept-suffix` با متن
`Accept as domain suffix (<derived eTLD+1>)` نمایش داده می‌شود؛ مقدار داخل
پرانتز همان `suffix` پاسخ `proposals.list` است و اگر سرویس آن را نداد متن ثابت
`Accept as domain suffix` می‌ماند. کلیک آن `proposals.accept` با
`rule_kind=domain_suffix` را می‌فرستد و سرویس قانون را روی دامنهٔ registrable
می‌سازد، نه روی hostname پیشنهاد (مثلاً `shared.akamai.steamstatic.com` →
`steamstatic.com`). برای پیشنهاد IP/CIDR و `unroute` این آیتم وجود ندارد و
notification نتیجه همچنان بدون مقصد است (D21). **اعلان دسکتاپ پیشنهاد جدید (D87).** tray هر پیشنهاد pending را یک‌بار در هر
فرایند tray (و همچنین pendingهای موجود در اولین بارگذاری) با یک نوتیف معمولی
غیرماندگار اعلان می‌کند؛ متن `New route proposal: <destination>` یا
`New unroute proposal: <destination>` است و برای مقصد redacted همان برچسب
`pool exit (address hidden)` می‌آید. دکمه‌های نوتیف دقیقاً همان actionهای فعال
همان پیشنهاد در منو هستند: `Accept`، `Reject`، `Reject forever` (D92) و `Recheck` (برای route) و در
صورت hostname بودن route مجاز `Accept as domain suffix (<eTLD+1>)`؛ redacted
route دکمهٔ Accept/suffix ندارد، redacted unroute همچنان Accept دارد و unroute
دکمهٔ Recheck ندارد. کلیک هر دکمه همان Action/Target بستهٔ منو را از مسیر
`Runner.ClickAction` وارد click queue می‌کند و کنترلر guardهای pending،
diagnostics و دسترس‌پذیری را دوباره اعمال می‌کند؛ کلیک کهنه/تکراری/نامعتبر
هیچ rule یا proposal نمی‌سازد و نوتیف نتیجه نمی‌دهد. متن این نوتیف تنها
استثنای نمایش مقصد در notification است (D87/D21): از نمای زندهٔ حافظه می‌آید،
هرگز log/state/backup/launch log نمی‌شود؛ notifier بدنهٔ actionable را برای
dedupe نگه نمی‌دارد، نگاشت دکمه‌ها تا زمان نمایش فقط Action/Target و
labelهای sanitize‌شده را در حافظه دارد و با `ActionInvoked` یا
`NotificationClosed` آزاد و با `Close` پاک می‌شود. نوتیف‌های actionable صف FIFO جدا از slot نتیجه/هشدار دارند، بر اساس بدنه dedupe نمی‌شوند و در سقف ثابت حذف نمی‌شوند (به مجموعهٔ pendingهای یکتا محدودند)؛ `Close` صف را بدون ارسال پاک می‌کند. سیگنال‌های `ActionInvoked`/`NotificationClosed` فقط از sender نام `org.freedesktop.Notifications` شنیده می‌شوند. نوتیف‌های پیشنهاد جدید (و فقط آن‌ها) در کنار `desktop-entry` هینت `transient=true` را هم
می‌فرستند تا میزبان سازگار آن‌ها را به‌جای نگه‌داشتن در تاریخچه دور بریزد؛ نوتیف‌های
نتیجه/خطا و هشدارهای ماندگار (`urgency=2`/`expire_timeout=0`) این هینت را ندارند و
رفتارشان تغییر نمی‌کند. سرویس نوتیف میزبان متن را می‌بیند، هینت را ممکن است رعایت
نکند و تاریخچه/لاگ مستقل خودش خارج از کنترل برنامه است.
**برچسب مقصد پیشنهاد IP (D78).**
ردیف‌های پیشنهاد در جدول CLI، انتخاب‌گر منوی ترمینال و tray از یک ترکیب نمایشی
استفاده می‌کنند: اگر پیشنهاد redacted باشد متن ثابت `pool exit (address hidden)`
است و هیچ hint نمی‌گیرد؛ وگرنه برای پیشنهاد IP-literal با `destination_hint` متن
`domain (ip:port)` و با `destination_ip_only` متن `ip:port (IP only)` نمایش داده
می‌شود؛ دامنه/CIDR و `unroute` بدون این برچسب‌ها می‌مانند. برچسب‌های CLI از
`menuLabel` و برچسب tray از `SanitizeHeader` عبور می‌کنند و طول/کنترل
کاراکترها کران‌دار است. hint فقط نمایشی است؛ Accept همچنان قانون IP را می‌سازد،
هیچ hintی persist یا بخشی از evidence/policy نمی‌شود و پیشنهاد IP موجود هم اگر
همان IP بعداً در نقشهٔ زندهٔ DNS دیده شود در زمان نمایش نام می‌گیرد (D21).
**Details** یک rule شامل ID کوتاه، kind، operand، note
sanitize‌شده و added_at است. برای ruleهای دامنه، بین Remove و Details آیتم‌های
تبدیل هستند (D51/D91): `domain` → «Convert to domain suffix» (کلید
`<rule>.convert-suffix`، پیش‌فرض eTLD+1) و «Convert to domain suffix (narrow)»
(کلید `<rule>.convert-suffix-narrow`، `narrow_suffix=true`) و `domain_suffix` →
«Convert to exact domain» (کلید `<rule>.convert-exact`) که `ActionRuleSetKind` و
`rules.set-kind` را با `Target.RuleKind` و در صورت لزوم `NarrowSuffix` صدا
می‌زند؛ برای `ip`/`cidr` هیچ ردیف تبدیل یا disabled مرده‌ای وجود ندارد (فقط
Details نوع را نشان می‌دهد). نتیجه در
Last action/notification به شکل `Rule converted to a domain suffix` یا
`Rule converted to an exact domain` و در صورت نیاز ` · N flows closed` است و
operand/مقصد در آن نیست (D21). زیرمنوهای خالی یک آیتم disabled با متن
`No …` دارند، نه یک منوی خالی؛ ردیف‌های اطلاعاتی (doctor/environment/config
summary/paths/preview/warnings) label غیرقابل‌کلیک‌اند. `Doctor results` هر check را به‌صورت `[ok|warn|error] name: detail` کوتاه
نشان می‌دهد؛ `Warnings` از `status` می‌آید؛ `Environment` چهار مقدار
`OpEnv` (`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY`) را نمایش می‌دهد؛
`config summary` از `config get` فقط `http_listen`/`socks_listen`/`log_level`
را می‌آورد و `data paths` از `config path` می‌آید. `Show log path` فقط مسیر
sanitize‌شده را notification می‌کند. `Start at login` با data-dir سفارشی یا
`conflict=service` غیرفعال و با دلیل نمایش داده می‌شود؛ تغییر آن فقط از طریق
همان `autostart.Manager` و با اقدام صریح کاربر است. `Desktop proxy` یک checkbox
با کلید `desktop.toggle` و متن `Desktop proxy (system settings)` است (D51):
unchecked (applied/cleared نیست) کلیکش `desktop.set` و checked کلیکش
`desktop.restore` را می‌فرستد. کلید قبلی `desktop.set` به‌عنوان **کلید منو** حذف
شده است؛ op `desktop.set` همچنان برای action (set) استفاده می‌شود. این toggle فقط
وقتی `supported=true` و engine Ready با listener باز است (set) یا status معلوم
است (restore) فعال می‌شود؛ در stopped سمت set غیرفعال است ولی Restore/Clear باز
می‌مانند. در محیط پشتیبانی‌نشده یا status نامعلوم فقط status و دلیل نمایش داده
می‌شود. `Restore previous settings…` و `Clear without restoring…` همان دو
action صریح قبلی‌اند. «Clear without restoring…» در هر
حالت پشتیبانی‌شده با status معلوم فعال است: بدون marker قبلی، با سرویس stopped و
حتی وقتی پروکسی از قبل clear/disabled است؛ فقط پلتفرم پشتیبانی‌نشده یا status
نامعلوم/ناخوانا آن را با دلیل غیرفعال می‌کند. متن حالت status پس از clear
«Desktop proxy: cleared (disabled)» است.

**نگاشت actionها.**

| آیتم | request/مسیر | job |
| --- | --- | --- |
| Mode: targeted/all-proxy/all-direct | `mode` با همان مقدار | نه |
| Stop listening | `mode=stopped` | نه |
| UDP mode: off/on-block/on-fallback | `udp.mode` با همان mode | نه |
| DNS toggle (unchecked→checked) | `dns.on` (`ActionDNSEnable`) | نه (job نیست) |
| DNS toggle (checked→unchecked) | `dns.off` (`ActionDNSDisable`) | نه (job نیست) |
| DNS Set resolver / Set resolver server name | dialog → `config.set dns.resolver` / `dns.resolver_server_name` (خالی=clear) | بله (دامنهٔ DNS) |
| TUN toggle (unchecked→checked) | `tun.enable` | بله |
| TUN toggle (checked→unchecked) | `tun.disable` | بله |
| TUN Install/repair helper / Remove helper | pkexec fixed argv → `tun setup --socks <configured>` / `tun uninstall` | بله (`Administrator`، دامنهٔ coverage) |
| Restart engine | pipe `restart-engine` به supervisor | بله (انتظار readiness) |
| Proposal Accept (route) | `proposals.accept` | نه |
| Proposal Accept as domain suffix (hostname route) | `proposals.accept` با `rule_kind=domain_suffix` روی دامنهٔ registrable (eTLD+1) | نه |
| Proposal Accept (unroute) | `proposals.accept` (حذف rule) | نه |
| Proposal Reject | `proposals.reject` (بدون `permanent`) | نه |
| Proposal Reject forever | `proposals.reject` با `permanent=true` (D92؛ رکورد در state) | نه |
| Rejection Allow again | `proposals.unreject` | نه |
| Proposal Recheck | `proposals.recheck` | بله |
| Clear decided/expired | `proposals.clear` (فهرست دائمی را پاک نمی‌کند) | نه |
| Clear all proposals (including pending) | `proposals.clear_all` (فهرست دائمی را پاک نمی‌کند) | نه |
| Rule Remove | `rules.remove` | نه |
| Rule Add (five submenu kinds) | dialog → `rules.add` با Input/RuleKind/NarrowSuffix | بله (دامنهٔ rules) |
| Rule Convert to domain suffix (default/narrow) / exact domain | `rules.set-kind` با `rule_kind=domain_suffix|domain` و `narrow_suffix?` | نه |
| Bypass Remove | `bypass.remove` | نه |
| Bypass Add (five submenu kinds) | dialog → `bypass.add` با Input/RuleKind/NarrowSuffix | بله (دامنهٔ rules) |
| Pool Auto/Pin | `pool.select` با `auto` یا id | نه |
| Pool Remove | `pool.remove` | نه |
| Pool Refresh all / source | `pool.refresh` با `all=true` یا `source_id` | بله |
| Pool Repoint source | file picker → `pool.repoint` با `source_id`/Input | بله |
| Pool Remove source | `pool.remove-source` با `source_id` و `purge_records?` | بله |
| Pool Add exit (link/file) | dialog/file → `pool.add` با Input/Kind | بله |
| Pool Import source (link/file/subscription/v2rayn) | dialog/file → `import` با Input/Kind | بله |
| Pool Sources list | `pool.sources` (snapshot خواندنی؛ بدون origin/path/URL) | نه |
| Pool Test tcping selected / all | `pool.test` با id یا بدون id (فرم target دلخواه حالا در tray dialog هم هست) | بله |
| Pool Test real delay | `pool.scan` با `cursor`/`next_cursor` پایدار تا پایان (targetهای configure) | بله |
| Pool Test real delay with target | dialog → `pool.test` (kind=egress) با Input و cursor loop | بله |
| Pool Re-rank | `pool.rerank` | نه |
| Desktop Refresh status | `desktop.status` | نه |
| Desktop checkbox (unchecked→checked) | `desktop.set` | بله |
| Desktop checkbox (checked→unchecked) | `desktop.restore` | بله |
| Desktop Restore previous settings | `desktop.restore` | بله |
| Desktop Clear without restoring | `desktop.clear` | بله |
| Env mode: auto/on/off | `env.set` با همان mode | بله |
| Env SOCKS ALL_PROXY checkbox | `env.socks` with `on|off` | بله |
| Env system helper install/remove | pkexec fixed argv → `env system setup --proxy http://<configured>` / `uninstall` | بله (`Administrator`، دامنهٔ env) |
| Env Refresh status | `env.status` | نه |
| Update check | `control.OpUpdateCheck` | بله |
| Update install xray/sing-box | `control.OpUpdateInstall` با engine | بله |
| Update fixed install/update xray/sing-box | `control.OpUpdateInstall` با engine و `UpdateAny=true` | بله |
| MAC status | `mac.status` | نه |
| MAC apply stable/random | `mac.apply` با mode | بله (process-exclusive) |
| MAC revert | `mac.revert` | بله (process-exclusive) |
| MAC reset | `mac.reset --force` | بله (انحصاری) |
| Back up now | `backup` | بله |
| Restore backup | file picker → `restore` با Ref | بله (process-exclusive) |
| Diagnose destination | dialog → `diagnose` با Input؛ فقط targeted با engine آماده و status معلوم | بله (دامنهٔ diagnostics) |
| Config set (checkbox/radio/log level) | `config.set` با ConfigKey/ConfigValue دقیق | نه |
| Config set value (advanced dialog) | dialog → `config.set` با ConfigKey/دریافت‌شده Value | نه |
| Run doctor | `doctor` | بله |
| Start at login | `autostart.Manager.Status/Enable/Disable` محلی | بله (محلی) |
| Terminal menu | اجرای همان باینری با `menu` | نه |
| Quit RouteLatch | pipe `quit` | نه |
| Restore desktop proxy and quit | `desktop.restore` سپس pipe `quit` | بله |
| Quit and keep desktop proxy | pipe `quit` | نه |

jobهای این جدول در دامنهٔ منبع خودشان اجرا می‌شوند: در هر دامنه حداکثر یک job و
jobهای دامنه‌های مستقل هم‌زمان؛ probe مشترک یک job در هر زمان؛ restart/quit+restore
و MAC apply/revert (process-exclusive) با job list خالی و TUN در کنار jobهای
غیرانحصاری اما با بستن mutationهای جدید (D56، بخش «jobها و refresh»).
MAC apply/revert با هیچ job دیگری — از جمله pool tcping/pool real delay، proposal recheck،
update install، TUN transition، restart و quit+restore — هم‌زمان شروع نمی‌شوند و
تا پایانشان همهٔ mutationهای جدید بسته‌اند؛ `MAC reset` در دامنهٔ MAC انحصاری است
ولی process-exclusive نیست چون process را جابه‌جا نمی‌کند.

add/import pool، افزودن rule/bypass، diagnose، restore بکاپ با انتخاب فایل، DNS
resolver/server-name، MAC، helper TUN/Env و config set اکنون همه از tray با
dialog بومی یا action مستقیم انجام می‌شوند؛ ورودی متن/فایل فقط به management
request می‌رود و هرگز در label/log/notification/Last action ذخیره نمی‌شود.
`exec`، تبدیل نمونهٔ در حال اجرا به سرویس systemd/`--headless`، مدیریت
`service install/uninstall/status` و desktop-entry همچنان فقط CLI/`Terminal
menu` هستند؛ `service` اقدامی نصب/میزبان است و با app/tray هم‌زمان تعارض دارد.
`Terminal menu…` زیر Advanced همچنان fallback کامل CLI است. برای
kind=`domain_suffix` منوی ترمینال طبق D88 انتخاب صریح «Registrable domain»
(پیش‌فرض، بدون `--narrow`) یا «Narrow» (`--narrow`) می‌پرسد؛ در tray هر دو
گزینهٔ default و narrow در Add rule/Add bypass و تبدیل rule جداگانه هستند. حذف یک
bypass از tray یک کلیک صریح است (D33). restore بکاپ یک job انحصاری
(process-exclusive) است و با هر job دیگری شروع نمی‌شود؛ پس از موفقیت تمام
لایه‌ها (`RefreshAll`) تازه می‌شوند. برای unroute proposal، `Recheck` غیرفعال است
چون شواهد probe ندارد؛ Accept آن چون rule را حذف می‌کند یک کلیک صریح روی همان
پیشنهاد است و مرحلهٔ دوم ندارد (D33). `config set`ها (checkbox/radio/dialog)
job نیستند ولی actionهای هم‌دامنه/engine gate دارند؛ کلیدهایی که اثرشان start
بعدی است `restartPending` را روشن می‌کنند و ردیف‌های restart در Settings/Updates
فقط تا پاک‌شدن آن flag دیده می‌شوند.

**اجرای تک‌کلیکی (D33، ۲۰۲۶-۱۱-۲۸؛ استثنای D70).** هر action tray با همان کلیک روی آیتم منو
اجرا می‌شود و به‌جز استثنای D70 هیچ pending/Confirm/Cancel جداگانه‌ای وجود ندارد؛ label هرگز برای
استخراج id/action پارس نمی‌شود. host منو را با کلیک می‌بندد، پس تأیید دو مرحله‌ای
عملاً بازکردن دوبارهٔ منو و ناوبری تا آیتم Confirm را لازم می‌کرد؛ D33 آن را حذف
کرد و کلیک صریح روی label را همان تصمیم کاربر دانست. استثنای D70 فقط تغییر واقعی
mode به `all-proxy` با `healthy == 0` است: کلیک اول `OpMode` نمی‌فرستد و یک ردیف
`Confirm All proxy anyway`/`Cancel switch` قابل‌لغو در زیرمنوی Mode مسلح می‌کند؛
Confirm همان request موجود را می‌فرستد و Cancel یا هر action دیگر آن را پاک می‌کند.
هیچ action دیگری مرحلهٔ دوم ندارد. خروجی هر action/job با
notification و «Last action» گزارش می‌شود. guardهای واقعی حفظ می‌شوند: Quit ساده
وقتی desktop proxy applied (و cleared نیست) یا unknown است پیشنهاد نمی‌شود و به
restore/keep صریح تبدیل می‌شود؛ هر job فقط دامنهٔ منبع خودش را غیرفعال می‌کند و jobهای دامنه‌های مستقل هم‌زمان اجرا می‌شوند (D56)؛ و هیچ
actionی بدون کلیک یا از روی label اجرا نمی‌شود. حذف rule/exit، clear proposals،
restore، stop/restart و TUN هم تک‌کلیکی‌اند. منوی huh در CLI قاعدهٔ مستقل خود را
دارد و پیش‌فرض «نه» آن دست‌نخورده است.

**jobها و refresh.** jobها بر اساس دامنهٔ منبع گروه‌بندی می‌شوند: در هر دامنه حداکثر یک job
هم‌زمان اجرا می‌شود و jobهای دامنه‌های مستقل هم‌زمان ادامه می‌یابند؛ ریشه برای هر job یک آیتم
«Job: … running» (کلید `job` برای اولی و `job.<action>` برای بقیه) نشان می‌دهد. یک job فقط
actionهای هم‌دامنهٔ خودش را غیرفعال می‌کند؛ استثنا: `pool select`/`auto` در طول probe jobها
(pool tcping/pool real delay یا proposal recheck) فعال می‌ماند، چون probe هدف صریح دارد و انتخاب رکورد،
health یا probe target را تغییر نمی‌دهد. probe engine یک منبع مشترک است، پس probe jobهای
pool و proposal هم‌زمان اجرا نمی‌شوند. jobهای انحصاری restart و quit+restore فقط با job list
خالی شروع می‌شوند و هنگام اجرا همهٔ mutationها را می‌بندند؛ TUN enable/disable نیز هنگام
اجرا همهٔ mutationهای جدید را می‌بندند اما می‌توانند در کنار jobهای غیرانحصاری شروع شوند.
mode، rules، UDP، تصمیم‌های proposal، TUN، Env/Desktop، backup، doctor و autostart در
طول jobهای بی‌ارتباط فعال می‌مانند (D56). probe دستی نسخهٔ سیاست را هنگام dial از سیاست
جاری می‌گیرد.
jobهای تعریف‌شده: pool refresh/tcping/real delay/real delay target/add/import/
repoint/remove-source، rule add، bypass add، proposal recheck، desktop
set/restore/clear، env set/socks/system-setup/system-uninstall، backup، restore
(process-exclusive)، doctor، diagnose، restart، tun enable/disable/setup/uninstall،
config set DNS resolver/server name، update check/install، autostart toggle،
MAC apply/revert/reset و quit+restore. job «Test real delay» نام خود را با
پیشرفت («pool real delay x/y») به‌روز می‌کند و فقط وقتی `next_cursor` تمام شد یا batch پیشرفت
نکرد تمام می‌شود؛ توقف بدون هیچ probe یا صفحهٔ تماماً canceled موفقیت گزارش
نمی‌شود. job `Test real delay with a target` نام خود را با «pool real delay target»
نگه می‌دارد و همان loop پایدار `pool.test` را اجرا می‌کند؛ rule/bypass/pool
add/import/diagnose نیز jobهای دامنهٔ خودشان‌اند. پس از موفقیت job، refresh
پیش‌فرض core است؛ restore کل snapshot را با `RefreshAll` تازه می‌کند و
نصب/حذف helper پکیج‌منیجر هم core و هم proxy/env status را تازه می‌کند.
`config set`ها و helper jobها دامنهٔ settings/coverage/env/dns دارند و
سیاست «هر دامنه یک job» را رعایت می‌کنند. status هر ۲ ثانیه و لیست‌ها هر ۱۵
ثانیه (و بلافاصله پس از action) refresh می‌شوند؛ تغییر `status.diagnostics.pending_proposals`
بلافاصله `proposals.list` را هم تازه می‌کند (D87)؛ فراخوانی status/list یک
deadline کوتاه (۱–۲ ثانیه) دارد، در goroutine جدا اجرا می‌شود و tick بعدی را
بلوکه نمی‌کند؛ تغییرها با fingerprint مقایسه می‌شوند تا rebuild بی‌مورد رخ
ندهد. وضعیت پروکسی دسکتاپ و محیط سیستم با یک cadence مستقل هر ۲۰ ثانیه
(`RunnerOptions.ProxyInterval`) دوباره خوانده می‌شوند تا تغییر دستی/برنامهٔ دیگر
دیده شود؛ خطای این خواندن فقط همان لایه را unknown می‌کند و engine را unavailable
نمی‌سازد. autostart به‌صورت دوره‌ای گران است و فقط در شروع، پس از action و
هنگام Quit تازه می‌شود. handler هرگز
منتظر این فراخوانی‌ها نمی‌ماند. اگر socket در دسترس نباشد یا status/list با
deadline پاسخ ندهد، منو «Engine unavailable; retrying…» نشان می‌دهد،
لیست‌های پویا را پاک می‌کند و actionهای مدیریتی را غیرفعال نگه می‌دارد تا
بازیابی؛ دادهٔ کهنه به‌عنوان وضعیت جاری نمایش داده نمی‌شود. در restart، آیتم
«Restarting engine…» و poll سریع‌تر (۵۰۰ms) تا بازگشت readiness استفاده می‌شود.
اگر job به‌خاطر از دست رفتن engine قطع شود، پیام روشن «interrupted» نمایش داده
می‌شود؛ tray ادعا نمی‌کند عملیات در سمت سرویس متوقف شده است. notification فقط
برای نتیجهٔ action/job (نه polling) و با coalescing محدود ارسال می‌شود تا
rate limit مشاهده‌شده در Plasma تکرار نشود. هشدار ماندگار D48 یک کلاس جدا با
slot مستقل و coalescing مستقل است تا نتیجهٔ job یا rate limit آن را حذف/جایگزین
نکند؛ هر کلاس فقط آخرین notification در انتظار خود را نگه می‌دارد (بدون صف نامحدود).

**حالت stopped.** `status` در stopped معتبر است (`ready=true`،
`listeners_open=false`). tray هدر «Stopped · listeners closed» نشان می‌دهد و
actionهای pool/probe/rules mutation و proposalها را غیرفعال می‌کند (diagnostics
و probe در stopped اجرا نمی‌شوند)؛ read-onlyها مثل status/rules list باز می‌مانند.
D91 در stopped به‌جز mutationهای مسدود، config set/advanced، DNS resolver/
server-name، restore backup، helper نصب/حذف TUN و پکیج‌منیجر، `env.socks`،
update check/install و MAC را مجاز می‌داند (طبق gateهای دامنه/job/helper)؛
`Set/Re-apply desktop proxy` — سمت set همان checkbox دسکتاپ — در stopped
غیرفعال است (listenerی نیست که آدرسش اعمال شود)؛ `Restore` و `Clear` مجاز و
برای پاک‌کردن/غیرفعال‌کردن یک setting قدیمی مفیدند. اگر
`resume_requires_restart=true` باشد، mode تغییر تا **Restart engine** غیرفعال
است و پس از restart و readiness، tray دوباره mode را فعال می‌کند و
«Stopped · choose a mode to resume» نشان می‌دهد. اگر `false` باشد (process تازه
با state ذخیره‌شدهٔ stopped)، mode مستقیماً فعال است. این flag از `status`
می‌آید و با restart خود tray از بین نمی‌رود؛ نبود فیلد در سرویس قدیمی
«نامعلوم» است و محافظه‌کارانه restart پیشنهاد می‌شود. restart دستی از budget
restart خودکار supervisor مصرف نمی‌کند. پیش از Quit، وضعیت desktop با یک
`desktop.status` تازه و deadline کوتاه خوانده می‌شود تا یک Quit ساده با proxy
applied از snapshot کهنه اجرا نشود؛ اگر خواندن وضعیت ناموفق بود، Quit ساده blocked
می‌شود و گزینه‌های restore/keep نمایش داده می‌شوند. Stop و Restart به وضعیت
desktop وابسته نیستند و با یک کلیک اجرا می‌شوند (D33)؛ اگر desktop proxy
applied یا نامعلوم باشد، زیر Mode و زیر Advanced → Restart engine (و در ریشه
کنار Restart engine to resume) یک ردیف disabled هشدار می‌دهد که stop/restart
آن را تا بازگشت listening قطع می‌کند (همان هشدارِ حذف‌شده از confirmation label).
این هشدار از snapshot desktop می‌آید و تا refresh بعدی می‌تواند کهنه باشد؛ فقط
Quit ساده همیشه پیش از اجرا یک `desktop.status` تازه می‌خواند.

**Quit و پروکسی دسکتاپ.** پیش از Quit، tray یک `desktop.status` تازه با
deadline کوتاه می‌گیرد. اگر `applied=true` و `cleared=false` باشد، Quit به دو گزینه تبدیل می‌شود:
«Restore desktop proxy and quit» (اول `desktop.restore`؛ اگر شکست خورد Quit
انجام نمی‌شود و خطا نمایش داده می‌شود) و «Quit and keep desktop proxy» (با
هشدار که اینترنت ممکن است تا restore قطع بماند). اگر proxy با `clear` غیرفعال
شده باشد (`cleared=true`)، اینترنت به آن وابسته نیست و همان Quit ساده کافی است.
اگر وضعیت نامعلوم باشد، همان
هشدار با گزینهٔ صریح نمایش داده می‌شود. Quit هرگز به‌طور خودکار تنظیمات دسکتاپ
را restore نمی‌کند. اگر job در حال اجرا باشد، Quit یک job غیر-restart را
interrupted می‌کند و سپس خارج می‌شود؛ jobهای restart همان مسیر restart را دارند
و Quit آن‌ها را به‌عنوان interrupted علامت نمی‌زند. مرحلهٔ تأیید اضافی وجود
ندارد (D33).
ثابت `desktopProxyRestoreHint` قبلی در R15-D2 حذف شد و جای آن همین رفتار
واقعی است؛ شکست `desktop.restore` فقط پیام خطای sanitize‌شدهٔ action را نشان
می‌دهد و هیچ متن راهنمای جداگانه‌ای باقی نمی‌ماند.

**Terminal menu.** آیتم «Terminal menu…» همان executable جاری را با
`[--data-dir <abs>] menu` در یک ترمینال باز می‌کند. فقط یک allowlist ثابت از
ترمینال‌ها با argv صریح پشتیبانی می‌شود: `konsole -e <exe> … menu`،
`gnome-terminal -- <exe> … menu` و `xterm -e <exe> … menu`. هیچ shell،
`$TERMINAL` تعبیرشده یا ورودی کاربر در argv قرار نمی‌گیرد. فرآیند ترمینال با
`Setsid` detached و مستقل از tray است. اگر ترمینالی پیدا نشد، notification
دستور دقیق برای اجرای دستی می‌دهد؛ اگر notification با این دستور از سقف ۱۲۰
rune بیشتر شود، میان آن با `…` کوتاه می‌شود تا executable و پسوند اجرایی `menu`
حفظ شوند. این مسیر دیگر مسیر اصلی عملیات متنی/restore نیست (این‌ها با dialog
بومی در tray انجام می‌شوند)؛ `Terminal menu…` همچنان fallback کامل CLI برای
SSH/بدون-dialog و برای `exec`، تبدیل به سرویس/`--headless`، مدیریت `service` و
desktop-entry است. هیچ secret/URLی به tray داده نمی‌شود و argv ترمینال فقط
ثابت/executable/menu است.

**امنیت خروجی و D21.** هر label پویا (نام node، rule note، نام source، دلیل
خطا و…) پیش از نمایش از `SanitizeTerminal` و یک truncation ثابت عبور می‌کند؛
سقف label آیتم **۸۰ rune** و سقف هدر/notification **۱۲۰ rune** است و متن
بریده‌شده با `…` مشخص می‌شود. CR/LF/TAB، ESC/C0/C1 و کنترل‌های bidi حذف
می‌شوند. actionها یک enum بسته‌اند و
label هرگز منبع id فرمان نیست. notificationهای نتیجه/هشدار فقط شمارنده، mode، id کوتاه،
مسیر log یا پیام خطای sanitize‌شده دارند و هیچ مقصد، host مقصد/exit، share URL
یا credentialی در آن‌ها نیست؛ تنها استثنا متن زندهٔ نوتیف پیشنهاد جدید D87 است که
مقصد را فقط در همان نمایش حافظه‌ای نشان می‌دهد و نه log می‌شود و نه persist؛
پس از بسته‌شدن نوتیف نگاشت دکمه‌ها هم چیزی نگه نمی‌دارد. label دکمه‌های این نوتیف هم از همان sanitize/سقف
label آیتم عبور می‌کند و کلید D-Bus آن‌ها شماره‌ای opaque است، نه label یا id. logهای tray فقط نام action و outcome را دارند، نه
label/input. ورودی دیالوگ (متن یا مسیر فایل) و operandهای `--socks`/`--proxy`
نیز هرگز در label، log، notification، argv دیالوگ یا Last action نیستند؛ فقط به
management request یا argv ثابت pkexec می‌روند و خطاهای dialog کران‌دار/پاک‌سازی
شده‌اند. منوی proposals مقصدهای pending/decided را به‌عنوان نمای زندهٔ حافظهٔ
سرویس نشان می‌دهد (D21) و آن‌ها را persist نمی‌کند؛ rules/bypass و فهرست صریح
`rejected_proposals` (D92) دادهٔ ذخیره‌شده در state/backup هستند و در منو/CLI
نمایش داده می‌شوند (فهرست ریجکت با همان redaction pool endpoint D65). backup/state/launch log مسیر متفاوتی
دارند. منو روی session bus قابل خواندن برای همان کاربر است و مرز ذخیره‌سازی
نیست؛ رویدادهای dbusmenu هم از هر فرآیند همان کاربر روی همان bus قابل ارسال‌اند،
پس این سطح فراتر از trust مرز same-uid موجود نیست و ادعای احراز هویت اضافه
نمی‌کند؛ هیچ secret جدیدی فراتر از داده‌ای که state/CLI همان کاربر نشان می‌دهد
از این مسیر افشا نمی‌شود.

**خارج از دامنه (بازنگری D91).** GUI کامل، i18n، تبدیل نمونهٔ در حال اجرا به
سرویس systemd/`--headless`، مدیریت `service install|uninstall|status`، `exec`
دلخواه و مدیریت desktop-entry همچنان در CLI/`Terminal menu` می‌مانند. GNOME
بدون extension/SSH همچنان tray ندارد و رفتار D26 تغییر نمی‌کند. دیالوگ بومی
نیازمند نصب `kdialog` یا `zenity` است؛ نبودشان خطای روشن `ErrDialogUnavailable`
بدون fallback ترمینال می‌دهد. راه‌اندازی helper از tray نیازمند `pkexec`/polkit
است؛ در نبود آن `ErrAdminUnavailable` برمی‌گردد. تأیید زندهٔ GUI/Wayland/GNOME و
پنجرهٔ واقعی pkexec/polkit در این batch انجام نشده و ادعای آزمون زنده نداریم.

### ۷.۴ امنیت خروجی

- هیچ فرمانی credential، share link، URL منبع با query/token، بدنهٔ درخواست، هدر یا
  کوکی چاپ نمی‌کند. `doctor` مسیر/نام فایل و وضعیت مجوز را نشان می‌دهد (برای لاگ، مسیر
  resolved) و محتوای فایل را نمی‌خواند.
- هر رشتهٔ پویا (نام node، label منبع، note قانون، متن خطای engine/exit) پیش از نمایش
  از `text.SanitizeTerminal` می‌گذرد: حذف C0/C1 control، ESC sequence، CR/LF/TAB
  (تبدیل به فاصله)، کاراکترهای جهت‌دهی یونیکد (`U+202A–202E`, `U+2066–2069`)،
  بریدن به `MaxNodeNameRunes = 120`.
- **شاهد:** `huh v1.0.0` رشته را دست‌نخورده رندر می‌کند؛ اندازه‌گیری: عنوان حاوی
  `ESC[2J ESC[H` در خروجی `lipgloss`/huh دیده شد و `field_select.go` عنوان را از
  `styles.Title.Render(wrap(...))` می‌فرستد. پس کتابخانه محافظ نیست و sanitizer مرز ما
  است؛ `T5` باید با نام node حاوی ESC/CR ثابت کند فریم و انتخاب تغییر نمی‌کند.
- `env`/`exec`: `HTTP_PROXY`/`HTTPS_PROXY` به listener loopback و
  `ALL_PROXY` به‌طور پیش‌فرض به همان listener HTTP و با D66 اختیاری به listener
  SOCKS5 (`socks5h`) و `NO_PROXY` محدود و قابل توضیح تزریق می‌شوند؛ `NO_PROXY` ارث‌رسیده نمی‌تواند قانون
  تأییدشده را دور بزند. توقف/خرابی listener مجوز اجرای مستقیم نیست.

### ۷.۵ مدل اجرا، tray، autostart و service (D26)

این بخش قرارداد مدل اجرای تصمیم‌شده در D26 است. R13 در درخت کامل شده است
(R13-F verdict **Ready**) و `v1.0.0` همین مدل را منتشر کرده است؛ بسته‌های
`v0.1.3` و پیش از آن همان `run` foreground و unit قدیمی را دارند. **R15 (D28)**
افزونهٔ کنترل tray و restart سطح process است؛ R15-A..C (اسپایک منو،
controller/model و restart در supervisor)، اتصال واقعی tray در R15-D2 و
دامنه‌های R15-E..G2 (pool، rules/proposals، desktop/diagnostics/data/settings و Terminal
menu/Quit) پیاده شده‌اند و منوی controller جای سه آیتم ثابت را گرفته است.
پذیرش R15-H در ۲۰۲۶-۱۱-۲۶ روی data-dir ایزوله اجرا شد و شاهد آن در
`spike/tray/evidence/r15h-acceptance-2026-11-26.md` است؛ بازبینی مستقل، commit
و تصمیم انتشار مراحل جدا هستند.

**مسیرهای canonical instance.** همهٔ فایل‌های هماهنگی instance — `state.lock`،
`app.lock`، `app.owner` و management socket — فقط از دایرکتوری state/data مشتق
می‌شوند: `InstanceDir = <StateDir>/run` (و با `--data-dir`: `<data-dir>/run`)،
مستقل از `XDG_RUNTIME_DIR`. دایرکتوری `0700` و socket `0600` است. این کار desktop
و SSH/headless را با `XDG_RUNTIME_DIR` متفاوت به همان lock/socket canonical
می‌رساند؛ service unit و readiness check هم همان socket را می‌بینند.

**پنجرهٔ migration lock.** برای یک نسخه (R13)، engine پس از گرفتن
`InstanceDir/state.lock` و پیش از هر کار دیگری، lockهای legacy همان instance را
probe/نگه می‌دارد. این مجموعه به data directory انتخابی وابسته است، نه به کاربر:

- با `--data-dir <abs>`: فقط `<abs>/state.lock` و socket متناظر
  `<abs>/run/control.sock`؛ هیچ lock سراسری زیر `/run/user/<uid>` یا
  `$XDG_RUNTIME_DIR` گرفته نمی‌شود تا instanceهای data-dir دیگر و instance
  پیش‌فرض مستقل بمانند (R-19).
- بدون `--data-dir`: `<StateDir>/state.lock` (چیدمان بدون runtime) به‌علاوهٔ
  runtimeهای شناخته‌شدهٔ همان کاربر که R12 برای default استفاده می‌کرد:
  `$XDG_RUNTIME_DIR/routelatch/state.lock` اگر set باشد و
  `/run/user/<uid>/routelatch/state.lock` اگر متفاوت/قابل دسترسی است.

مسیرها ابتدا absolute/Clean می‌شوند (بدون `EvalSymlinks`) و هر مسیر با `lstat`
بررسی می‌شود؛ symlink/non-regular/مالک دیگر بدون follow رد می‌شود. سپس هر مسیر
با `O_CREAT|O_NOFOLLOW` و `0600` باز و با `fstat` همان fd بر اساس `(dev,ino)`
dedupe می‌شود؛ هیچ `stat`/`EvalSymlinks` پیرو برای dedupe استفاده نمی‌شود. اگر
یکی در اختیار
دیگری باشد — حتی engine قدیمی در mode `stopped` — همه آزاد و exit `4` با پیام
«نمونهٔ قدیمی RouteLatch را stop/upgrade کنید» داده می‌شود. اگر مسیر legacy وجود
دارد ولی بازکردنش (مثلاً به‌خاطر مجوز) ممکن نیست، socket متناظر با deadline
کوتاه dial می‌شود و پاسخ‌گویی آن هم exit `4` است؛ اگر نه lock و نه socket قابل
بررسی نباشد، startup برای تضعیف‌نشدن بی‌صدای invariant با خطای روشن و exit `6`
refuse می‌شود. نگه‌داشتن این lockها مانع شروع engine قدیمی (unit فراموش‌شده) هم
می‌شود. **محدودیت:** engine قدیمی default با `XDG_RUNTIME_DIR` سفارشی و
غیرقابل‌حدس دیده نمی‌شود؛ migration همچنان stop صریح unit قدیمی را لازم می‌دارد
(R-20). این سازگاری فقط برای پنجرهٔ migration است و پس از یک نسخه حذف می‌شود.

**`run` پیش‌فرض (حالت اپ).** launcher فقط supervisor را detached می‌کند و از طریق
pipe منتظر readiness می‌ماند؛ **supervisor** (نه launcher و نه engine child) در
عملیات عادی مالک `InstanceDir/app.lock` و یک `flock(LOCK_EX)` دوم روی
`InstanceDir/app.owner` است و در عملیات عادی هر دو را تا خروج نگه می‌دارد؛
استثنای fail-closed در ادامه توضیح داده شده است.
`app.owner` یک regular file پایدار است: اگر وجود ندارد یک‌بار با
`O_CREAT|O_EXCL|O_NOFOLLOW` و `0600` ساخته می‌شود و در اجراهای بعدی همان inode با
`O_NOFOLLOW` باز می‌شود. رکورد آن شامل `state=starting|ready|stopping`، `generation`،
`pid`، `started_at`، `data_dir` مطلق، `listeners` و `log_path` است. هر نوشتن با
`ftruncate(0)`، `pwrite` کل رکورد در offset صفر و `fsync` انجام می‌شود؛ رکورد
دقیقاً یک `\n` پایانی دارد (compact JSON + یک newline). خواننده فقط رکوردی را
می‌پذیرد که JSON کامل و معتبر با همان یک newline پایانی باشد؛ نبود newline،
بایت اضافه یا بریدگی → `starting`/نامعتبر.

ترتیب startup: supervisor `app.lock` را می‌گیرد؛ سپس `app.owner` را
باز/می‌سازد و **پیش از گرفتن flock آن** رکورد `starting` را می‌نویسد تا هیچ
`ready` قبلی معتبر نماند؛ بعد `flock(LOCK_EX)` را با retry کوتاه می‌گیرد و
**در عملیات عادی** تا خروج نگه می‌دارد (استثنای fail-closed در ادامه). سپس
engine lock/tray را preflight می‌کند، engine child را با
`CLOEXEC` (بدون ارث‌بردن lockها) اجرا می‌کند، هویت `(pid, starttime)` خودش و
engine و هر sidecar شناخته‌شده را برای teardown نگه می‌دارد و از طریق pipe
readiness گزارش می‌کند (هیچ فرزندی نباید بدون گزارش هویت از process group خارج
شود)، و فقط پس از
اینکه management socket `status.ready=true` داد **و** tray ثبت شد، رکورد را به
`ready` تغییر می‌دهد؛
listenerها فقط اگر mode ذخیره‌شده `stopped` نباشد لازم‌اند. اگر نوشتن یا گرفتن
flock شکست بخورد، startup abort و lockها آزاد می‌شوند.

**transitionهای readiness.** readiness اپ event-driven و با repair loop سریال
است، نه فقط لحظهٔ startup. پیش از هر stop/restart engine child، از دست رفتن
tray، یا شروع Quit/shutdown، supervisor ابتدا `starting` (در حال restart) یا
`stopping` (در حال خروج) را می‌نویسد و سپس child/tray را تغییر می‌دهد؛ `ready`
دوباره فقط پس از `status.ready=true` کودک جدید **و** ثبت tray نوشته می‌شود. اگر
مرگ غیرمنتظرهٔ child دیده شد، handler پیش از restart همان `starting` را
می‌نویسد. اگر نوشتن این transition شکست بخورد، supervisor پیش از هر کار دیگری
fd/flock `app.owner` را می‌بندد (فایل را حذف نمی‌کند) تا هیچ `run` هم‌زمانی با
lock-success به `0` نرسد؛ **`app.lock` را تا پایان توقف child/tray نگه می‌دارد**
و تنها پس از آن آزاد می‌کند و خارج می‌شود. این تنها استثنای «نگه‌داشتن تا خروج»
است: در این پنجره supervisor زنده است ولی `app.owner` را ندارد؛ `app.lock` هنوز
singleton است و `run` جدید ابتدا همان را می‌بیند، پس شروع نمی‌کند و با
`app.owner` آزاد هم فقط `6` می‌گیرد. بنابراین حتی اگر نوشتن `stopping` شکست
بخورد، stale `ready` بدون owner lock باقی می‌ماند و `run` بعدی `6` می‌گیرد.

**restart سطح process از tray (مسیر supervisor در R15-C و اتصال واقعی tray در R15-D2 پیاده شدند).** tray برای
`Restart engine` فقط پیام `restart-engine` را در pipe supervisor می‌نویسد؛ این یک lifecycle request است،
نه management op. supervisor در پردازش آن همان ترتیب transition را نگه می‌دارد:
`starting` نوشته می‌شود، engine child فعلی با bounded teardown متوقف می‌شود،
child تازه با همان مسیر `run --headless` و همان data-dir اجرا می‌شود، سپس
`status.ready` کودک جدید **و** ثبت tray دوباره بررسی و `ready` نوشته می‌شود.
اگر نوشتن/آمادگی شکست بخورد، مسیر fail-closed یا exit مستند موجود اجرا می‌شود؛
حلقهٔ restart پنهانی اضافه نمی‌شود. اگر engine در حال آماده‌شدن یا restart
خودکار باشد، درخواست restart دستی نادیده گرفته می‌شود (tray هم action را در
این حالت غیرفعال می‌کند). restart دستی از سقف restart خودکار خرابی مصرف نمی‌کند
و tray درخواست‌ها را سریال می‌کند. اگر `quit` حین restart برسد،
پس از پایان/شکست restart پردازش می‌شود. restart درون‌process همچنان ممنوع است.
**کانال کنترل دوطرفه.** برای اینکه tray پایان restart را با `ready` کهنهٔ
engine قبلی اشتباه نگیرد، کانال tray/supervisor باید علاوه بر پیام‌های
tray→supervisor رویدادهای supervisor→tray را هم حمل کند (socketpair یا pipe
دوم؛ انتخاب مکانیکی فنی است): `restarting` هنگام شروع و `ready` فقط پس از
`status.ready` کودک جدید و ثبت tray. همین رویدادها برای restart خودکار
(مرگ/خطای engine) هم ارسال می‌شوند تا tray وضعیت را حدس نزند. job restart در
tray فقط پس از دیدن `restarting` و سپس `ready` موفق اعلام می‌شود؛ اگر رویداد
نرسد، timeout و «unconfirmed» گزارش می‌شود، نه موفقیت. polling همان status
فقط fallback تشخیصی است، نه جایگزین event. نوشتن رویدادها bounded/non-blocking
است؛ tray کند یا مرده نباید supervisor را بلوکه کند و در صورت گم‌شدن رویداد،
polling status و timeout همان مسیر تشخیصی‌اند. tray child مسیر socket را از
`TrayOptions.Socket` (مشتق از `store.Paths.Socket`) می‌گیرد و برای عمل‌های
مدیریتی همان `control.Client` را صدا می‌زند؛ هیچ فایل state/config را مستقیم
نمی‌خواند یا نمی‌نویسد.

**liveness و `already_running`.** singleton را `app.lock` تعیین می‌کند و
readiness/owner را `app.owner`؛ هیچ‌کدام به `pid` تکیه نمی‌کنند. گرفتن موفق
flock `app.owner` به‌تنهایی هرگز مجوز شروع یا `0` نیست، چون ممکن است در پنجرهٔ
fail-closed باشد؛ `app.lock` اول بررسی می‌شود. supervisor هر چند ثانیه (پیشنهاد
۱۰s) وجود/اعتبار `app.owner` را با `lstat` و
مقایسهٔ inode با fd خودش بررسی می‌کند:

- اگر فایل همان inode قفل‌شده است، state/listeners رکورد را با فاز فعلی مقایسه
  می‌کند و محتوای ناقص/خراب **یا رکورد معتبری که با فاز نمی‌خواند** (مثلاً
  `ready` در حالی که child/tray آماده نیست یا Quit شروع شده) را با نوشتن کامل
  **state فعلی** بازنویسی می‌کند (fd و flock دست‌نخورده): `starting`/`stopping`
  تا برقراری دوبارهٔ readiness، و فقط پس از آن `ready`.
- اگر مسیر حذف شده است، یک inode تازه با `O_CREAT|O_EXCL|O_NOFOLLOW` می‌سازد،
  **دقیقاً state فعلی** (`starting`، `stopping`، یا `ready` فقط اگر readiness
  همین حالا برقرار است و فاز `stopping` نیست) را می‌نویسد، `flock(LOCK_EX)` را
  با retry کوتاه می‌گیرد، دوباره state فعلی را می‌نویسد و **تنها پس از قفل‌شدن
  inode تازه** fd قدیمی را می‌بندد. در فاز `stopping` حتی اگر engine هنوز
  `status.ready=true` بدهد، هرگز `ready` نوشته نمی‌شود. ترتیب
  create→write→flock→write→close-old باید حفظ شود تا هرگز مسیر بدون flock یا
  `ready` زودهنگام نماند؛ در فاصلهٔ کوتاه بین حذف و قفل تازه، `run` جدید `6`
  می‌گیرد.
- اگر مسیر به symlink/non-regular/مالک دیگر تبدیل شده یا inode آن با fd فرق
  دارد (جایگزینی/بازسازی توسط دیگری)، adopt/overwrite نمی‌کند و fail-closed
  می‌شود.
- اگر نوشتن یا گرفتن flock روی inode تازه سه بار متوالی شکست بخورد، supervisor
  برای اینکه appی بدون marker قفل‌شده نماند fail-closed متوقف می‌شود، child را
  می‌بندد و lockها را آزاد می‌کند (دلیل `app_marker_invalid` یا
  `app_marker_write_failed`).

در طول startup، repair هرگز `ready` نمی‌نویسد؛ اگر marker حذف/خراب شود، `run`
جدید تا برقراری readiness اپ `6` می‌گیرد و پس از transition عادی به `ready` (یا
repair بعدی) `0` می‌شود. پس از یک چرخهٔ repair موفق در حالت ready، `run` بعدی
باید `0` بگیرد (نه `6`).

`run` جدید: اگر `app.lock` آزاد است آن را می‌گیرد و ادامه می‌دهد. اگر در اختیار
دیگری است، `app.owner` را با `O_NOFOLLOW` باز می‌کند (نبودن فایل → exit `6`
«repair pending»؛ مسیر غیرمجاز → exit `6` `app_marker_invalid`) و
`flock(LOCK_EX|LOCK_NB)` را امتحان می‌کند:

- گرفتن موفق یعنی هیچ supervisor زنده‌ای مالک marker نیست و محتوای آن stale
  است؛ فوراً آزاد می‌شود و خروجی **همیشه `6`** است، هرگز `0`.
- شکست یعنی supervisor زنده است. رکورد باید کامل، `state=ready` و `data_dir`
  برابر data-dir فعلی باشد؛ سپس یک **negative readiness check** کوتاه روی
  management socket انجام می‌شود: اگر `status` در دسترس نباشد یا `ready=false`
  باشد، exit `6` است. فقط اگر marker `ready` باشد و socket هم آن را رد نکند،
  `ok=true`/`already_running=true`/exit `0` با `pid`/`listeners`/`log_path`
  همان رکورد برمی‌گردد. `starting`/`stopping`، رکورد ناقص/نامعتبر یا `data_dir`
  متفاوت → exit `6`.

management socket هرگز به‌تنهایی `0` نمی‌سازد (ثبت tray را ثابت نمی‌کند)؛ فقط
می‌تواند یک `ready` ظاهراً معتبر را **veto** کند. ترکیب «flock زنده + marker
ready + socket.ready» پنجرهٔ child مرده/Quit/restart را می‌بندد. حذف مؤقت marker
حداکثر یک چرخهٔ repair (۱۰s) خروجی `6` می‌دهد، نه `0` کاذب؛ marker به‌طور دائمی
غایب نمی‌ماند، چون supervisor آن را repair می‌کند و در شکست پایدار fail-closed
می‌شود.

اگر lock را گرفتیم ولی engine lock در اختیار یک `--headless` است، lockها آزاد و
**صرف‌نظر از marker** exit `4` با پیام «ابتدا نمونهٔ headless را متوقف کنید یا
`--headless` اجرا کنید» داده می‌شود؛ نبود tray/StatusNotifier → lockها آزاد و
`unsupported`/exit `7` با دلیل پایدار `tray_unavailable` و پیشنهاد `--headless`؛
سپس شروع. پس از گرفتن lock، marker کهنه (حتی با `data_dir` متفاوت) با نوشتن
`starting` بازنویسی می‌شود؛ اما symlink/non-regular/مالک دیگر دنبال یا overwrite
نمی‌شود.

**timeout و دو `run` هم‌زمان.** launcher readiness deadline دارد (پیشنهاد ۱۰s).
supervisor فرزند مستقیم launcher است (بدون double-fork) تا `waitpid` معنا داشته
باشد. **پیش از spawn**، launcher با `pidfd_open` روی PID خودش توانایی pidfd را
probe می‌کند؛ `ENOSYS`/`EPERM` یعنی pidfd مجاز نیست و `run` پیش‌فرض با
`unsupported`/exit `7` و دلیل `pidfd_unavailable` refuse می‌کند و هیچ processی
نمی‌سازد (حالت `--headless` وابسته به pidfd نیست). سپس supervisor را spawn
می‌کند و pidfd آن را **بلافاصله** باز می‌کند و تا پایان گروه‌scan نهایی نگه
می‌دارد؛ این pidfd تا بسته‌نشدن، PID/PGID supervisor را از reuse محافظت می‌کند.
اگر بازکردن pidfd supervisor پس از spawn شکست بخورد، چون فرزند مستقیم و
reap‌نشده است PID آن قابل reuse نیست: launcher با SIGKILL روی همان PID فرزند
مستقیم آن را می‌بندد، `waitpid` می‌کند و با exit `1` برمی‌گردد؛ `ESRCH` یعنی
supervisor از قبل مرده و همان failure startup/exit `1` گزارش می‌شود، نه `7`.

supervisor هویت خود و هر فرزند (engine/sidecar) را به‌صورت `(pid, starttime)` در
pipe readiness گزارش می‌کند؛ هیچ فرزندی نباید بدون گزارش از process group خارج
شود. launcher برای هر گزارش، pidfd را **فوراً** باز می‌کند:

- `ESRCH` یعنی فرزند از قبل مرده است؛ ثبت می‌شود و ادامه می‌دهد.
- `ENOSYS`/`EPERM`/خطای دیگر یعنی سیگنال ایمن ممکن نیست؛ به PID/PGID bare سیگنال
  فرستاده نمی‌شود. launcher با pidfd supervisor خودش teardown را آغاز می‌کند
  (SIGTERM/SIGKILL و `waitpid`) و سپس فرزندان/گروه را بررسی می‌کند؛ خروجی
  `teardown_incomplete`/exit `1` است، اما app تا حد امکان باقی نمی‌ماند.
- پس از باز شدن pidfd، starttime همان processِ pin‌شده از `/proc/<pid>/stat`
  خوانده و با مقدار گزارش‌شده مقایسه می‌شود؛ mismatch/خطا یعنی هویت قابل تأیید
  نیست و همان مسیر abort/exit `1` بالا اجرا می‌شود.

همهٔ سیگنال‌ها فقط با `pidfd_send_signal` روی pidfdهای بازشده فرستاده می‌شوند.
**تنها استثنا:** اگر pidfd supervisor پس از spawn باز نشود، `SIGKILL` به همان
PID فرزند مستقیم و reap‌نشدهٔ launcher مجاز است، چون تا `waitpid` تخصیص PID آن
آزاد نمی‌شود و reuse ممکن نیست؛ این مسیر بلافاصله `waitpid` می‌کند. به هیچ
PID/PGID دیگری سیگنال خام فرستاده نمی‌شود. `pidfd_send_signal` با `ESRCH` یعنی process
از قبل مرده و ادامه می‌دهد؛ `EPERM`/خطای دیگر یعنی بدون سیگنال و
`teardown_incomplete`/exit `1`.

در timeout، pipe readiness بسته می‌شود، به supervisor با pidfd خودش `SIGTERM`
فرستاده می‌شود، تا ۵s برای خروج supervisor صبر می‌شود و در صورت نیاز `SIGKILL`
می‌شود. launcher با `waitpid` خروج supervisor را تأیید می‌کند (pidfd supervisor
باز می‌ماند). سپس برای هر فرزند گزارش‌شده: اگر هنوز زنده/غیرzombie است،
SIGTERM با pidfd، انتظار محدود برای exit/zombie، و در صورت نیاز SIGKILL با pidfd؛
تا زمانی که pidfd آن قابل خواندن (exit) نشود یا `/proc` وضعیت `Z`/غیرموجود
نشان ندهد، ادامه می‌دهد. اگر هر فرزند گزارش‌شده پس از deadline هنوز زنده/غیرzombie
باشد، exit `1`/`teardown_incomplete` است و هرگز `8` برنمی‌گردد.

فقط پس از مرگ/zombie شدن همهٔ فرزندان گزارش‌شده، launcher با supervisor pidfd
هنوز‌باز، `/proc` را برای اعضای process group قدیمی اسکن می‌کند و هر عضو
زنده/غیرzombie را با مجموعهٔ `(pid,starttime)` گزارش‌شده مقایسه می‌کند؛ تطابق
یعنی همان فرزند هنوز زنده است و عدم‌تطابق یعنی عضو ناشناخته/reused. در هر دو
حالت زنده‌بودن تخلف است: به آن سیگنال نمی‌فرستد و `teardown_incomplete`/exit `1`
می‌دهد. اگر گروه خالی (فقط zombie) بود، pidfd supervisor بسته و exit `8` داده
می‌شود. processهای zombie با وضعیت `Z` باقی‌مانده حساب نمی‌شوند.

exit `8` فقط یعنی «همهٔ processهای گزارش‌شده و اعضای تأییدشدهٔ process group همین
invocation دیگر زنده نیستند»؛ آزادبودن global `app.lock` شرط نیست، چون یک `run`
هم‌زمان می‌تواند پس از آزادشدن آن app جدید بسازد. دو `run` هم‌زمان: دومی با
`app.lock` سریال می‌شود و طبق بالا exit `6`/`0` می‌گیرد. `--json` در حالت
پیش‌فرض یک envelope زمان startup با `pid`، listenerها، log path و
`already_running?` یا `state/reason` می‌دهد؛ `--headless --json` رفتار
blocking/shutdown فعلی را دارد. log/نوتیفیکیشن tray نباید مقصد، credential یا URL
منبع داشته باشد (D21).

`--headless` هیچ‌گاه tray را باز نمی‌کند و داخل systemd/ترمینال بلاک می‌ماند؛ unitها
باید `--headless` داشته باشند. plain `run` عمداً detach می‌شود و برای unit مناسب
نیست؛ هیچ heuristic مبتنی بر `INVOCATION_ID` برای رد کردن آن لازم نیست (این متغیر
می‌تواند به فرزندان session گرافیکی هم ارث برسد). Quit یا SIGTERM supervisor باید
child را با SIGTERM متوقف کند، تا پایان shutdown صبر و سپس در صورت نیاز kill/reap
کند؛ مرگ غیرمنتظرهٔ supervisor هم باید child را متوقف کند (parent-death/watchdog),
تا listener/management/پروکسی یتیم نماند.

**`autostart enable|disable|status`.** فقط Linux/XDG؛ فایل در
`$XDG_CONFIG_HOME/autostart/routelatch.desktop` (fallback `~/.config/autostart/...`)
با `Type=Application`، `Name=RouteLatch`، `Comment`، `Exec="<absolute>" run` (با
quoting صحیح Desktop Entry برای مسیر دارای فاصله)، `Terminal=false`،
`NoDisplay=true` و marker مالکیت (`X-RouteLatch-Autostart=true`) نوشته می‌شود.
`enable` idempotent است: فایل مالک با محتوای درست را بازنویسی/restart نمی‌کند؛
فایل مالکِ کهنه را با محتوای جدید update می‌کند؛ فایل موجود غیرمالک را overwrite
نمی‌کند و exit `6` می‌دهد. `enable` خود اپ را start نمی‌کند و `disable` اپ در حال
اجرا را stop نمی‌کند؛ فقط entry ورود بعدی را تغییر می‌دهند. `disable` فقط فایل مالک
را حذف می‌کند و برای فایل غیرمالک exit `6` می‌دهد؛ `status` فقط خواندنی است،
`managed` را نشان می‌دهد و اگر managed service هم وجود داشته باشد با
`conflict=service` و exit `0` هشدار می‌دهد (setup commands در این حالت exit `6`).
`status` فیلدهای `tray_available` و `pidfd_available` را هم نشان می‌دهد و `doctor`
همین دو check را دارد. `enable` پیش از نوشتن **یا** اعلام idempotent، هر دو را
probe می‌کند: نبود StatusNotifier host → `unsupported`/exit `7` با دلیل
`tray_unavailable`؛ نبود pidfd مجاز (ENOSYS/EPERM) → `unsupported`/exit `7` با
دلیل `pidfd_unavailable` (R-21). autostart اصلاً حالت headless ندارد و فقط
instance پیش‌فرض را مدیریت می‌کند: هر سه فرمان با `--data-dir` با exit `2` رد
می‌شوند و برای data-dir سفارشی `service install --data-dir` مسیر درست است. اگر managed
service unit وجود داشته باشد، `enable` برای جلوگیری از دو supervisor هم‌زمان
exit `6` می‌دهد. نصب بسته هیچ فایل autostart یا unit نمی‌سازد؛ تنها فایل دسکتاپ
بسته همان menu entry است (D52، §۰).

**`service install|uninstall|status`.** فقط Linux با systemd user manager. `install`
unit را در base config **همان user manager** می‌نویسد:
`<manager-config-base>/systemd/user/routelatch.service`؛ manager base از
`systemctl --user show-environment` (`XDG_CONFIG_HOME` و در نبودش `HOME/.config`)
resolve می‌شود، نه صرفاً از محیط shell. اگر این base قابل تعیین/تأیید نباشد،
`install` پیش از نوشتن با `unsupported`/exit `7` یا `6` refuse می‌کند تا unit در
مسیری که systemd نمی‌بیند نوشته نشود. `uninstall`/`status` هم همان manager base
را resolve می‌کنند، نه صرفاً محیط shell را. فایل یک marker مالکیت دارد
(`# Managed by RouteLatch service install`). محتوای unit:
`Type=simple`، `ExecStart=<absolute> [--data-dir <abs>] run --headless`،
`Restart=on-failure`، `RestartSec=2s`،
`RestartPreventExitStatus=1 4 6 7 9 10`، `KillSignal=SIGTERM`،
`KillMode=mixed`، `TimeoutStopSec=20s`، `WantedBy=default.target`. unit هیچ
`User=`/`Group=` ندارد و root لازم نیست.
`install` baseهای داده را از محیط فراخوان resolve می‌کند: `XDG_CONFIG_HOME`
(پیش‌فرض `~/.config`) و `XDG_STATE_HOME` (پیش‌فرض `~/.local/state`) — خودِ base،
نه `<base>/routelatch` — و وقتی `--data-dir` نیست آن‌ها را به‌صورت absolute با
`Environment="XDG_CONFIG_HOME=<base>" "XDG_STATE_HOME=<base>"` در unit pin
می‌کند (quoting/escape طبق systemd، از جمله `%` → `%%`) تا service و readiness
check مستقل از محیط shell و `XDG_RUNTIME_DIR` همان
`<state-base>/routelatch/run/control.sock` را ببینند. با `--data-dir <abs>`، همان
مسیر مطلق همهٔ ریشه‌ها را تعیین می‌کند و Environment لازم نیست.
`install` idempotent است: اگر unit نیست، اتمیک می‌نویسد،
`systemctl --user daemon-reload` و `enable --now` می‌زند؛ اگر همان unit هست، بدون
بازنویسی/restart فقط enabled/active را همگرا می‌کند؛ اگر محتوا متفاوت است، بدون
`--force` بازنویسی نمی‌کند و exit `6` می‌دهد. `Type=simple` «active» را زودتر از
آمادگی listenerها اعلام می‌کند، پس install فقط به `ActiveState` تکیه نمی‌کند: تا
یک deadline محدود (پیشنهاد ۱۰s) مدیریت همان data-dir را poll می‌کند و فقط
`status.ready=true` (و در mode غیر `stopped`، `listeners_open=true`) را قبول
می‌کند. اگر child با exit مستند `1/4/6/7/9/10` مرد، install همان را منتقل
می‌کند (1→1، 4→6، 6→6، 7→7، 9→9، 10→10) و rollback اجرا می‌شود؛ این exitها
همگی terminalاند و در `RestartPreventExitStatus` قرار دارند، پس نبود race با
restart خودکار systemd. انقضای deadline با child زنده exit `8` است و rollback
می‌شود؛ `stopped` معتبر بدون listener رد نمی‌شود.
`--force` unit را به‌روزرسانی می‌کند، daemon-reload و enable می‌زند و اگر unit از
قبل active بود restart/try-restart می‌کند؛ اگر inactive بود `enable --now` آن را
start می‌کند. `--force` می‌تواند unit قدیمی/بدون marker را در مسیر هدف، فقط اگر
regular file و مالک کاربر باشد و unit قبلی **inactive/stopped** باشد، adopt و با
marker فعلی جایگزین کند؛ enabled یا disabled بودن قبلی مجاز است و install وضعیت
enabled را طبق قرارداد خود همگرا می‌کند. اگر markerless unit هنوز active باشد،
engine آن «headless دیگر» شمرده می‌شود و install exit `6` می‌دهد. symlink یا non-regular
overwrite نمی‌شود و exit `6` می‌دهد.

پیش از preflight، `install` ابتدا target managed unit را مشخص می‌کند: اگر همان unit
managed خودش active است، engine آن **مجاز** است و install/`--force` همان unit را
همگرا/restart می‌کند؛ lockهای canonical و legacy همان data-dir که در اختیار engine
همین unit هستند تعارض شمرده نمی‌شوند و فقط پس از stop/restart طبیعی آزاد/دوباره
گرفته می‌شوند. فقط اگر app یا headless engine دیگری با همان data-dir در حال اجرا
باشد (یعنی engine مالک این unit نیست؛ شامل lockهای legacy پنجرهٔ migration)،
بدون نوشتن/فعال‌سازی unit با exit `6` refuse می‌کند. اگر managed autostart وجود داشته باشد، `install` هم برای جلوگیری از
دو supervisor exit `6` می‌دهد. `ExecStart` و `--data-dir` با quoting/escape صحیح
systemd نوشته می‌شوند (از جمله `%` → `%%` و `$` → `$$`) تا مسیرهای دارای
فاصله/کاراکتر ویژه معتبر بمانند.

قبل از هر نوشتن، `install` snapshot می‌گیرد: وجود unit قبلی، محتوای آن، enabled،
active، `MainPID`/starttime و نه یک stop-flag از پیش. اگر یکی از مراحل اصلی پس
از نوشتن (`daemon-reload`، `enable`، `start`/`restart`، readiness) شکست بخورد،
دقیقاً یک rollback با precedence صریح اجرا می‌شود:

- **unit قبلی وجود ندارد (نصب تازه):** unit جدید stop/disable و حذف می‌شود.
- **unit قبلی وجود دارد، قبل از install فعال بود، و اکنون هم active است با
  `MainPID` غیرصفر و starttime برابر snapshot:** process را stop نمی‌کند و unit
  را حذف نمی‌کند؛ فایل قبلی را byte-for-byte restore، enabled را به snapshot
  برمی‌گرداند (disable فقط وضعیت boot را عوض می‌کند، نه process) و
  `daemon-reload` می‌زند.
- **unit قبلی وجود دارد ولی شرط بالا برقرار نیست** (قبلاً inactive بود، یا
  `MainPID=0`، یا starttime/PID عوض شده، یا در جریان start/restart متوقف/جایگزین
  شد): unit جدید را stop/disable می‌کند، فایل قبلی را restore و enabled قبلی را
  برمی‌گرداند؛ سپس اگر unit قبلی قبل از install فعال بود آن را start می‌کند و
  اگر قبلاً inactive بود start نمی‌کند.
- **adoption markerless:** فایل قبلی backup می‌شود و در شکست byte-for-byte
  restore؛ چون unit قبلی inactive است، صریحاً شاخهٔ «شرط بالا برقرار نیست»
  (بدون start) اعمال می‌شود، حتی اگر `MainPID=0` با snapshot برابر باشد.

rollback یک‌بار اجرا می‌شود؛ شکست خود آن terminal است: هر دو خطا گزارش و unit برای
بررسی دستی باقی می‌ماند (exit `1`). خروجی برای bind/port مستند `6` و برای شکست
ابزار `1` (`external_tool_failed`) است. اگر `Linger=no` باشد،
فقط دستور `sudo loginctl enable-linger <user>` را چاپ می‌کند و خودش sudo اجرا
نمی‌کند. اجرای فرمان با `SUDO_USER`/`PKEXEC_UID` برای کاربر دیگر refuse می‌شود
(exit `9`)؛ فقط کاربر هدف باید آن را اجرا کند. اگر systemd user manager در دسترس
نباشد، `unsupported`/exit `7` است.

`uninstall` **اول** marker/ownership را بررسی می‌کند: unit غیرمالک را نه stop/disable
می‌کند، نه حذف؛ exit `6` و بدون تغییر. فقط unit مالک را stop/disable، حذف و
daemon-reload می‌کند (idempotent) و state/config/linger را حذف نمی‌کند. `status`
فقط خواندنی است، `managed` را نشان می‌دهد و اگر managed autostart هم وجود داشته
باشد با `conflict=autostart` و exit `0` هشدار می‌دهد (setup commands در این حالت
exit `6`). بسته هیچ unit/postinst ندارد (از R13 به بعد) و این فرمان تنها مسیر ساخت
سرویس است.

**مسیرهای managed.** برای `app.lock`، `app.owner`، فایل autostart و unit سرویس یک
قاعدهٔ واحد است: با `Lstat`/`O_NOFOLLOW` بررسی می‌شوند، باید regular file، مالک uid
جاری و داخل دایرکتوری مورد انتظار باشند؛ symlink/non-regular/مالک دیگر بدون
side-effect رد می‌شود (exit `6`؛ برای `app.owner` عدم دنبال‌کردن + abort startup
با دلیل `app_marker_invalid`، نه overwrite). `app.lock` یک‌بار با
`O_CREAT|O_RDWR|O_NOFOLLOW` و `0600` ساخته می‌شود، fd آن در عملیات عادی تا خروج
supervisor نگه داشته می‌شود و در مسیر fail-closed پس از توقف child/tray و پیش از
خروج آزاد می‌شود؛ RouteLatch هرگز آن را unlink/replace نمی‌کند؛ حذف/جایگزینی دستی آن توسط همان uid
خارج از تضمین single-instance است (root/همان uid مرز امنیتی نیست).
`app.owner` هم یک inode پایدار است: یک‌بار ساخته می‌شود، lock آن در عملیات عادی
تا خروج supervisor نگه داشته می‌شود (در مسیر fail-closed پیش از `app.lock` آزاد
می‌شود) و محتوا در همان fd نوشته می‌شود (نه temp+rename) تا lock و
محتوا از هم جدا نشوند؛ بازسازی پس از حذف/خرابی فقط با همان قاعدهٔ no-follow و
بدون overwrite مسیر غیرمجاز است. `service install` بدون `--force` فقط unit regular/مالک را
همان می‌داند؛ `--force` symlink را overwrite نمی‌کند. `disable`/`uninstall` برای
مسیر symlink/non-regular/غیرمالک هیچ stop/disable/حذفی انجام نمی‌دهند و exit `6`
می‌دهند.

**مرزها و migration.** invariant سخت «یک engine در هر data directory» است، نه هر
کاربر؛ app و service به‌صورت پیش‌فرض همان data-dir XDG را دارند. `--data-dir`
سفارشی یک instance جدا می‌سازد و ممکن است با portهای instance دیگر تصادم کند؛
`service install` فقط lock همان data-dir را preflight می‌کند. `autostart` و
`service` برای یک کاربر هم‌زمان فعال نمی‌شوند؛ اگر هر دو به‌صورت دستی وجود داشته
باشند، `status` باید تعارض را گزارش کند و کاربر باید یکی را انتخاب/حذف کند.
restart همیشه در سطح process است (tray child، supervisor به‌درخواست tray، یا
systemd)؛ restart درون‌process ممنوع می‌ماند. tray supervisor خروج غیرمنتظره
child را با backoff و سقف (پیشنهاد: ۵ بار
در ۶۰ ثانیه) restart می‌کند؛ exitهای مستند 1/4/6/7/9/10 بدون restart گزارش
می‌شوند و child متوقف می‌ماند. exit `1` خطای داخلی terminal است (نه retry) تا
rollback نصب و سیاست restart با هم ناسازگار نشوند؛ systemd هم آن را در
`RestartPreventExitStatus` دارد. پروکسی دسکتاپ همچنان opt-in است و توقف/Quit اپ آن
را خودکار restore نمی‌کند؛ tray باید هشدار/پیشنهاد restore بدهد. GUI آینده همان
`run` پیش‌فرض را GUI+tray می‌کند و فرمان `gui` جدا ندارد. **در وضعیت فعلی (تا
R15-H)** ورودی hint منوی tray فقط `routelatch desktop proxy restore` را پیشنهاد
می‌دهد (notification) و هیچ تنظیم دسکتاپ یا state را تغییر نمی‌دهد؛ restore خودکار
یا مخفی وجود ندارد. **R15 (D28؛ controller در R15-B پیاده‌شده، اتصال واقعی tray در R15-D2)** این hint را با
actionهای واقعی `desktop.set`/`desktop.restore` (checkbox دسکتاپ و Restore؛ هر دو
با کلیک صریح؛ D33/D51) و
Quit با گزینه‌های `Restore and quit`/`Keep` جایگزین می‌کند؛ Quit همچنان
خودکار restore نمی‌کند.

**Migration از unit فعلی.** قبل از upgrade، unit قدیمی
`systemctl --user disable --now routelatch.service` می‌شود. برای نصب tarball،
فایل markerless در **manager config base**
(`<manager-config-base>/systemd/user/routelatch.service`) و در صورت تفاوت، همان
مسیر legacy محیط shell (`$XDG_CONFIG_HOME/systemd/user/...` یا
`~/.config/systemd/user/...`) و symlinkهای `default.target.wants` باید بررسی و
حذف شوند؛ برای نصب بسته، unit در `/usr/lib/systemd/user/routelatch.service` با
upgrade حذف می‌شود، ولی باید بررسی و در صورت باقی‌ماندن symlink/user unit پاک
شود. سپس `systemctl --user daemon-reload`، نصب بستهٔ جدید و انتخاب
`autostart enable` یا `service install` انجام می‌شود.

اگر unit قدیمی فراموش شود، رفتار به data directory وابسته است:

- **همان data-dir:** engine قدیمی lock legacy همان instance را نگه می‌دارد؛
  engine جدید همان lock را در پنجرهٔ migration می‌گیرد و نمی‌تواند، پس قبل از هر
  bind با exit `4` رد می‌شود — حتی اگر آن engine در mode `stopped` و بدون
  listener باشد. unit فراموش‌شده‌ای که engine جدید را start می‌کند هم چون
  lockهای legacy در اختیار app جدید هستند نمی‌تواند engine دوم بسازد.
- **data-dir متفاوت** (مثلاً unit/engine قدیمی default و app جدید با
  `--data-dir`): دو instance مستقل‌اند (R-19) و ممکن است بر سر port تصادم کنند؛
  migration باید instance قدیمی را صریحاً stop/disable کند. lockهای جدید عمداً
  سراسری نیستند، پس این coexistence را نمی‌بندند.
- **runtime سفارشی:** اگر engine قدیمی default با `XDG_RUNTIME_DIR` سفارشی و
  غیرقابل‌حدس اجرا شده باشد، دیده نمی‌شود (R-20)؛ stop صریح unit قدیمی همچنان
  لازم است.

`service install --force` می‌تواند unit قدیمی markerless را فقط در صورت regular
file/مالکیت کاربر adopt کند؛ بدون `--force` unit متفاوت exit `6` می‌دهد. اسکریپت‌ها
و تست‌های داخلی که foreground می‌خواهند باید `run --headless` را صدا بزنند.
R13-E باید upgrade با unit کهنه را با نتیجهٔ قابل مشاهده بیازمايد: unit قدیمی
stop/disabled می‌ماند، بستهٔ جدید هیچ unit در `/usr/lib` ندارد، هیچ restart loop،
orphan یا direct fallback رخ نمی‌دهد، و مسیر انتخاب‌شده (`autostart` یا `service`)
سالم بالا می‌آید. این آزمون باید engine قدیمی فعال و `stopped` را، با و بدون
`XDG_RUNTIME_DIR`، برای همان data-dir و همچنین حالت default-old + data-dir-new
پوشش دهد و ثابت کند حالت اول engine دوم نمی‌سازد و حالت دوم صراحتاً stop
می‌شود. `run` بدون `--headless` در unit جدید عمداً پشتیبانی نمی‌شود.
## ۸. پوشش پذیرش

| معیار | task | check |
| --- | --- | --- |
| A01 | T6 | نصب پاک Linux amd64/arm64 از tarball یا `.deb` محلی (و اسپک RPM؛ باینری RPM در CI ساخته میشود)، بدون runtime دستی؛ artifact خودکفا |
| A02 | T3 (+T5 برای ورودی قانون) | جدول §۱.۶ و ماتریس §۲.۵؛ domain/suffix/IP/CIDR و خارج از فهرست |
| A03 | T3 | pool خالی/مرده/tag غایب: `pool_unavailable`، صفر تماس مستقیم با مقصد تأییدشده، مقصد مستقیم سالم |
| A04 | T3 | چهار حالت، استثنای محلی، جدول §۲.۶، sweep با counter و `LocalCloseDeadline` |
| A05 | T5 (+T1 برای feedback) | failure واجد شرایط → probe امن → پیشنهاد؛ هیچ rule بدون تأیید؛ disable صف را لغو می‌کند؛ no replay |
| A06 | T4 | import چهار مسیر، sanitization §۵.۴، رکورد insecure با دلیل `insecure_tls_removed` و hint قابل‌مشاهده `unsupported` است؛ refresh شکست‌خورده pool سالم را حفظ می‌کند |
| A07 | T4 | رتبه/cooldown/آخرین موفق بدون restart؛ staging و rollback؛ fence نسخه و tag پایدار per record |
| A08 | T3 | بدون MITM/DNS سیستمی؛ hostname بدون resolve تا exit (استثنای TUN/QUIC: دامنهٔ sniff‌شده هویت سیاست و IP datagram dial target است؛ §۱۱)؛ محدودیت resolver مصرف‌کننده مستند |
| A09 | T2–T6 | loopback-only، socket `0600` + peer check، فایل `0600`، لاگ/خروجی redacted، sanitizer ترمینال |
| A10 | T5 | جدول §۷.۱ کامل؛ منو معادل؛ JSON و exit codeها تست‌شده |
| A11 | T6 | GNOME/KDE set/restore با ownership؛ unsupported صریح؛ bypass پنهانی نیست؛ restore آفلاین |
| A12 | T3 | status/redirect/body/stream بایت‌به‌بایت؛ HEAD/POST/body؛ UDP در `udp_mode=off` صریحاً `0x07` بدون سوکت UDP؛ در `on-block`/`on-fallback`، §۱۱ حاکم است |
| A13 | R13 | `run --headless` foreground، crash/port collision، config خراب، shutdown تمیز با دادهٔ سالم؛ restart فقط در سطح process |
| A14 | T7 — **D20 بسته شد؛ انتشار باز** | D20 با Apache-2.0 بسته شد و ممیزی واقعی باینری (۶۸ ماژول لینک‌شده + ۶ کامپوننت embedشده، ۰ مجوز ناشناخته) در [`licensing.md`](licensing.md) ثبت است؛ باقی‌مانده: source offer برای MPL، بستهٔ انتشار/سورس، مجوز انتشار و بازبینی ادعای امنیت/نام |
| A15 | R13 | `run` پیش‌فرض detached/tray فقط بعد از readiness واقعی (`status.ready` و listenerهای لازم بر اساس mode) برمی‌گردد؛ `--headless` foreground؛ `autostart`/`service install` idempotent؛ بسته بدون unit/postinst؛ نبود tray/pidfd fail صریح (`7`)؛ teardown فقط با هویت تأییدشده (survivor → `1`، clean → `8`)؛ migration از lock/unit قدیمی engine دوم نمی‌سازد |
| A17 | R16 | پوشش TUN طبق §۱۰: helper یک‌باره/بدون root engine؛ `tun on` فقط non-stopped؛ dual-stack؛ TCP به همان router/pool با sniffing؛ DNS سیستم بدون تغییر و plain DNS مستقیم؛ در حالت پیش‌فرض `on-block` محدودیت‌های UDP بلاک (با D44/§۱۱)؛ fail-closed در قطع engine برای **TCP** و UDP در `on-block` (در `off`/`on-fallback` طبق D44)؛ ترتیب stop/Quit؛ ماندگاری و auto-enable با warning؛ آیکن/منوی tray؛ صفر مقصد در log/state |
| A18 | R16-J | pilot UDP طبق §۱۱/D44: `udp_mode` پیش‌فرض `on-block`؛ `off` همهٔ UDP غیرDNS را در TUN direct و SOCKS را `0x07` می‌کند؛ `on-block` ماتریس TCP و محدودیت‌ها→block/drop؛ `on-fallback` ماتریس TCP و محدودیت‌ها→direct fallback، با engine-down direct در TUN؛ TCP همیشه fail-closed؛ QUIC sniff/ECH؛ transport matrix؛ caps/idle/D13/D21؛ status/CLI بدون مقصد؛ نمونهٔ واقعی pool؛ پذیرش پس از پیاده‌سازی و بازبینی مستقل |
| A20 | R41/D64 | bypass list: add/list/remove اتمیک و persisted؛ domain/suffix/IP/CIDR؛ reject local/LAN/public suffix؛ bypass بر Approved در targeted/all-proxy برنده و در stopped باز نمی‌کند؛ TCP و UDP/QUIC؛ D13 sweep و PolicyVersion؛ NO_PROXY فقط suffix/IP/IPv4 CIDR (exact domain و IPv6 prefix نه)؛ refresh بی‌خطر env/npm/desktop و حفظ مقدار دست‌کاری‌شده؛ TUN از همان router؛ صفر مقصد در log/state خارج از فهرست کاربر |
| A21 | R27/D70 | matrix `healthy==0` با `usable>0` در targeted/all-proxy/all-direct/stopped: هشدار فقط در دو mode pool، یک notification ماندگار در هر episode، بدون تکرار روی reason change، recovery یک‌باره؛ sweep سالم‌محور bounded با cadence ۶۰s، همان semaphore/بودجه، بدون تغییر mode/rules/selection/PolicyVersion یا direct fallback و بدون probe storm؛ C تأیید/لغو در CLI و tray با ارسال صفر request در Cancel؛ status additive `usable_count`/`healthy_count`/`alert.reason` و نمایش هر دو شمار در tray/tooltip؛ D21 canary و رگرسیون D48/D35/D36. **check:** `TestGuardianNoHealthyAlertIsOneStableEpisode`/`TestGuardianNoHealthyTriggersBoundedSweepWithoutSelection`/`TestGuardianNoHealthyWithoutTargetDoesNotPromiseRetry`/`TestGuardianTargetlessRecoveryDoesNotPromiseRetry`/`TestGuardianManualRecoveryBetweenTicksReranksOnce` (control)؛ `TestPoolAlertNoHealthyReasonAndCounts`/`TestPoolAlertNoHealthyNothingProbeable`/`TestPoolAlertAndAllProxyConfirmationD21`/`TestAllProxySwitchConfirmsWhenNoHealthyExit`/`TestAllProxyConfirmationIsCancelledByAnotherAction` (trayui)؛ `TestModeAllProxyConfirmsWithoutHealthyExit` (cmd)؛ `TestA21NoHealthyAlertAndConfirmation` (acceptance) |
| A25/A-DNS | R16-I-1/D80 | قرارداد §۱۲: سوئیچ DNS مستقل با پیش‌فرض خاموش؛ DoH IP-literal روی pool با exception صریح DNS-egress؛ fail-closed بدون direct fallback/cache/replay؛ relay لوپ‌بک TUN + `tun.configure` زنده + lease/adopt؛ EDNS `min(client,1232)`/TC/ECS؛ transport تک‌تلاش؛ status/warnings/CLI/backup/D21؛ پذیرش با fixture محلی/لوپ‌بک و اثبات relay/configure/lease در پیاده‌سازی (§۱۲.۷)؛ سابقهٔ منتشرشدهٔ `v1.29.0` |
| A27/DNS-follow-up | R16-I-3/D82 | قرارداد §۱۲.۹: hostname resolver با resolve فقط در exit و بدون DNS محلی/سیستم؛ `dns_resolver_server_name` اختیاری فقط برای IP-literal با SNI/cert/Host override؛ bounded redirect ۳ hop با validation/Loop/canonical path واحد در request و visited/fresh TLS/timeout مشترک/fail-closed؛ `dns_resolver_redirect_invalid`؛ D21/status/CLI/menu/backup/downgrade و fixture محلی؛ پیاده/runtime-اثبات‌شده در A..D با fixture محلی/loopback (`spike/tun/evidence/r16i3-2026-12-25/`؛ ۸۱۲ PASS/۰ FAIL/۰ BLOCKED)؛ بازبینی مستقل `Ready` و تست مستقل PASS؛ E مستندات نهایی و انتشار `v1.30.0` در ۲۰۲۶-۱۲-۲۶ (commit `ae0aadc`، annotated tag `42bc9ba9…`، ۱۷ دارایی) |

## ۹. محدودیت‌های ثبت‌شده و کار باز

| ID | محدودیت | چه چیزی آن را می‌بندد |
| --- | --- | --- |
| R-1 | کدهای SOCKS5 محدود به `0x03/0x04/0x05/0x07/0x08`؛ `0x01`/`0x02` تولید نمی‌شود | تست T3 روی کد سیم؛ در صورت نیاز، dispatch خودمان در milestone بعد |
| R-2 | HTTP CONNECT exit در T1 اجرا نشد؛ بدون آن `ProofConfirmed` برای HTTP قابل ادعا نیست | T3 با exit محلی کنترل‌شده؛ تا آن زمان پروتکل `http` در import `unsupported` (همان وضعیت در §۵.۴) |
| R-3 | مسیر TLS-pin failure فقط از سورس خوانده شد | تست T3 با pin اشتباه |
| R-4 | سوکت‌های warm gRPC/XHTTP پس از `core.Stop` باقی می‌مانند | فقط restart در سطح process؛ در status شمرده می‌شوند |
| R-5 | teardown سمت مقصد برای exit عمومی ~۱s است | خارج از کنترل؛ فقط سمت خودمان تضمین می‌شود |
| R-6 | DNS و policy سمت exit ناشناخته است؛ ادعا دربارهٔ hostname ارسالی است | مستندسازی؛ sniffing پایهٔ تضمین نیست |
| R-7 | `huh` sanitization ندارد | `text.SanitizeTerminal` + تست منفی T5 |
| R-8 | IPv6 end-to-end و public exit تست نشده‌اند | T3/T7 |
| R-9 | A14 (انتشار) | source offer برای MPL، بستهٔ انتشار/سورس، مجوز انتشار و بازبینی امنیت/نام؛ تصمیم D20 و ممیزی باینری انجام شده‌اند ([`licensing.md`](licensing.md)) |
| R-10 | خرابی auth خروجی VLESS/Trojan از شکست مقصد قابل تفکیک نیست؛ رکورد cooling نمی‌شود | انتخاب دستی/rerank با شاهد بایت؛ در milestone بعد شاید handshake adapter اختصاصی |
| R-11 | `ProofConfirmed` تنها assertion خروجی است؛ سرور early-reply (از جمله SOCKS خود Xray) همان reply را پیش از connect می‌دهد و کلاینت تشخیص نمی‌دهد | برچسب «exit reported success» + حذف رکورد مشکوک؛ تأیید مستقل ممکن نیست |
| R-12 | هستهٔ pin‌شده `allowInsecure` را حذف کرده؛ رکورد skip-verify همیشه `unsupported` با `insecure_tls_removed` است | تنها pin/name معتبر پذیرفته می‌شود؛ بازگشت رضایت نیازمند R-14 |
| R-13 | REALITY از تصمیم ۲۰۲۶-۱۲-۰۲ (R31) برای VLESS/Trojan روی `raw`/`gRPC`/`XHTTP` پشتیبانی می‌شود: import فیلدهای pbk/sid/spx/fp/sni را می‌سازد، engine `streamSettings.realitySettings` را می‌سازد و probe/pool آن را dialable می‌دانند. ECH همچنان خارج از محصول است و مسیر REALITY هیچ fallback به TLS/plaintext یا pin/`allowInsecure` ندارد | R31 و تست‌های `internal/imports`/`internal/engine`؛ cell محلی `TestRealityPeer` در acceptance |
| R-14 | مسیر رضایت/استثنای TLS ناامن در v1 حذف شده است | فقط با استثنای محدود، قابل‌مشاهده و قابل‌لغو که واقعاً بتواند رکورد را قابل dial کند؛ قرارداد جدید لازم است |
| R-15 | failover پیش از بایت اول CONNECT فقط ۳ exit و ۶۴KiB را پوشش می‌دهد و زمان‌دار نیست: مقصدی که عمداً ساکت می‌ماند نامتعهد می‌ماند و بایت‌های دیررس همچنان replay می‌شوند؛ مقصدی که روی همهٔ exitها پیش از بایت اول می‌بندد می‌تواند همه را cooling کند؛ replay از دید کلاینت حداکثر یک‌بار است، نه لزوماً از دید مقصد | سقف‌ها تصمیم مهندسی‌اند و با شواهد جدید بازبینی می‌شوند؛ درمان اصلی خرابی ۴۰–۵۰٪ exit، pool سالم‌تر است، نه retry نامحدود |
| R-16 | tray پیش‌فرض به StatusNotifier host وابسته است؛ GNOME بدون extension و SSH/بدون display آن را ندارند و `run` پیش‌فرض در این محیط‌ها fail می‌شود | `--headless` یا سرویس opt-in؛ fallback بی‌صدا عمداً وجود ندارد (D26) |
| R-17 | بدون سرویس نصب‌شده، crash recovery فقط best-effort و وابسته به زنده‌بودن tray است؛ قبل از login/بعد از logout هم اجرا نمی‌شود | سرویس systemd user opt-in + linger برای VPS؛ مدل دسکتاپ فقط autostart بعد از login |
| R-18 | `service install` فقط systemd user unit می‌سازد؛ system unit برای **engine**، OpenRC و سرویس‌های OSهای دیگر پشتیبانی نمی‌شوند و linger نیاز به اقدام root/polkit دارد. استثنای D29/R16 فقط `routelatch-tun.service` است: سرویس کوچک TUN با `CAP_NET_ADMIN` محدود، بدون traffic listener و فقط با `sudo routelatch tun setup` یا tray action همان setup با `pkexec` (D91) نصب می‌شود | تصمیم/پیاده‌سازی milestone بعد؛ مستند به‌عنوان مرز v1؛ این استثنا engine/tray را root نمی‌کند و بستهٔ منتشرشده همچنان هیچ unit ندارد |
| R-19 | lock فقط per data directory است؛ app/service با `--data-dir` متفاوت می‌توانند هم‌زمان اجرا شوند و بر سر port تصادم کنند. `autostart`/`service` فقط setupهای managed را از هم منع می‌کنند، نه فایل‌های دستی را | app و service پیش‌فرض همان data-dir را دارند؛ data-dir سفارشی یک instance جدا و پیشرفته است؛ تعارض port با exit 6 گزارش می‌شود |
| R-20 | پنجرهٔ migration فقط مسیرهای legacy شناخته‌شدهٔ R12 را probe/نگه می‌دارد؛ engine قدیمی default با `XDG_RUNTIME_DIR` سفارشی/غیرقابل‌حدس ممکن است دیده نشود (instanceهای `--data-dir` فقط lock همان data-dir را می‌بینند) | migration صریحاً old unit را stop/disable می‌کند؛ پس از یک نسخه سازگاری حذف می‌شود؛ `doctor` مسیر lockهای resolve‌شده را نشان می‌دهد |
| R-21 | حالت اپ برای teardown ایمن به `pidfd_open` **مجاز** نیاز دارد (Linux ≥5.3 و مسدودنشده با seccomp/EPERM)؛ در غیر این صورت `run` پیش‌فرض و `autostart enable` با `unsupported`/`7` و دلیل `pidfd_unavailable` refuse می‌کنند | `run --headless` مستقل از pidfd است؛ ارتقای kernel/رفع seccomp یا استفاده از سرویس opt-in |
| R-22 | پوشش TUN به `CAP_NET_ADMIN` (سرویس جدا) و برای bypass غیرroot به `SO_BINDTODEVICE` بدون capability (Linux ≥5.7) و systemd system manager نیاز دارد؛ در محیط‌های بدون این‌ها `tun on` با `unsupported` و دلیل امن refuse می‌شود | helper/systemd به‌عنوان پیش‌نیاز مستند؛ TUN بخشی از v1 نیست و fallback بی‌صدا یا اجرای root engine ندارد |
| R-23 | plain DNS به‌طور پیش‌فرض مستقیم است (سیستم resolver تغییر نمی‌کند؛ سوئیچ opt-in D80/R16-I-1 در §۱۲ آن را با TUN فعال از pool می‌فرستد) و در `udp_mode=on-block` پیش‌فرض، محدودیت‌های UDP/QUIC غیرDNS بلاک می‌شوند؛ با `on-fallback`/`off` طبق §۱۱/D44 مسیر می‌شوند | DNS-through-pool (R16-I-1/D80) در §۱۲ پیاده/مستند است؛ status/README محدودیت پیش‌فرض و دامنهٔ pilot را صریح نشان می‌دهند |
| R-24 | TUN کل ترافیک host را می‌گیرد، از جمله ترافیک کاربران دیگر؛ نصب helper با sudo و هشدار صریح است و یک TUN در هر host بیشتر مجاز نیست | مدل چندکاربره/per-UID خارج از فاز اول؛ helper فقط uid مجاز را می‌پذیرد و conflict را رد می‌کند |
| R-25 | fail-closed فقط تا زمانی معتبر است که سرویس TUN زنده باشد؛ crash/restart خود سرویس یک پنجرهٔ کوتاه fail-open دارد و یک kill-switch دائمی وجود ندارد | lease در `/run` و restart خودکار سرویس پنجره را کم می‌کند (R16-A: ~۱۱۷۰ms؛ ۲۲ms teardown + ۱۱۴۷ms systemd restart)؛ kill-switch تصمیم جدا و نیازمند firewall/privileged watchdog است |
| R-26 | دامنه برای TCP فقط با TLS/HTTP و برای UDP فقط با QUIC Initial v1/v2/draft29 (در engine، opt-in §۱۱) قابل بازیابی است؛ ECH، نسخهٔ ناشناس، Initial ناقص و پروتکل‌های بدون SNI/Host فقط IP/CIDR دارند و outer/cover SNI هرگز هویت مقصد نیست. وقتی دامنه sniff شود اولویت با domain است و IP/CIDR همان flow اعمال نمی‌شود؛ دامنه فقط هویت سیاست است و dial target در QUIC همان IP datagram می‌ماند | محدودیت sniffing در status/docs؛ FakeIP/DNS capture برای حفظ هم‌زمان دامنه و IP تصمیم جدا می‌خواهد (R16-I-1) |
| R-27 | TUN stack پیش از اثبات اتصال مقصد به TCP پاسخ می‌دهد؛ شکست pool در TUN به‌صورت بستن/reset flow دیده می‌شود، نه refuse فوری | محدودیت ذاتی proxy در لایهٔ ۳؛ بدون direct fallback؛ محدودیت در status/docs (R16-A: engine kill → accept-then-EOF ~۱۲۰۵ms با peer echo count بدون تغییر) |
| R-28 | تغییر interface فیزیکی پیش‌فرض (Wi-Fi→Ethernet، VPN، suspend/resume) در فاز اول به‌صورت خودکار به bypass/TUN منتقل نمی‌شود؛ ممکن است تا `tun off/on` خطا یا مسیر کهنه بماند. تا آن زمان فقط شکست dial مسیر تأییدشده با kind `exit_unreachable` — خطای transport خود exit پیش از برقراری اتصال مقصد — به‌صورت in-memory ثبت می‌شود و warning ثابت `recent approved egress dial failed; traffic remains fail-closed with no direct fallback` را تا ۶۰ ثانیه در `status.warnings` نشان می‌دهد؛ اولین dial موفق مسیر تأییدشده (pool) آن را پاک می‌کند. `handshake_rejected` و `timeout` عمداً ثبت نمی‌شوند: در adapter SOCKS5 پاسخ 0x03/0x04 (network/host unreachable) به `handshake_rejected` نگاشت می‌شود و `timeout` می‌تواند از stall سمت مقصد و انقضای deadline دست‌دادن exit بیاید؛ پس شکست مقصد warning نمی‌سازد. timeout واقعی dial به exit هم از stall مقصد قابل تفکیک نیست و ثبت نمی‌شود (محدودیت شناخته‌شده). این سیگنال هیچ مقصد/exit/URL/اعتبارنامه‌ای ندارد، direct fallback یا تغییر routing نمی‌سازد و health/ranking/cooldown را تغییر نمی‌دهد | R16-A رفتار route monitor را می‌سنجد؛ در غیر این صورت watch/restart تصمیم بعدی است و status خطا را نشان می‌دهد |
| R-29 | sidecar hysteria2 برای جلوگیری از loop زیر TUN به `route.default_interface` نسخهٔ pin‌شده وابسته است | R16-A پشتیبانی sing-box 1.14.4 و hysteria2 را runtime تأیید کرد (container، root)؛ unit hardened آزمون‌نشده است. fallback برای نسخهٔ بدون پشتیبانی/خطای runtime همچنان `unsupported`/`sidecar_loop_risk` است، نه loop |
| R-30 | هم‌زمانی TUN با VPN/TUN دیگر یا route/firewall خارجی آزمون‌نشده است و ممکن است تصادم route/blackhole بدهد (R16-A فقط routeهای هاست را read-only و LAN/VPN را شبیه‌سازی کرد؛ VPN کامل هم‌زمان آزمون‌نشده) | `tun setup` وضعیت را بررسی و conflict را روشن گزارش می‌کند؛ coexistence کامل تصمیم/آزمون جدا می‌خواهد |
| R-31 | صفحه‌بندی تودرتوی tray عمق منو را با طول فهرست رشد می‌دهد: سقف ساخت ۵۱۲ سطح است (با PageSize=20 حدود ۱۰٬۰۰۰ رکورد در یک فهرست؛ ۲۰۰۰ رکورد ≈ ۱۰۰ سطح). رفتار host واقعی StatusNotifier/D-Bus با منوی بسیار عمیق، محدودیت‌های خود host و هزینهٔ رسیدن به صفحهٔ آخر با کلیک‌های زنجیره‌ای آزمون‌نشده است | آزمون روی host واقعی با فهرست بزرگ؛ در صورت نیاز صفحه‌بندی تخت/گروهی جایگزین یا سقف کمتر با پیام روشن |
| R-32 | UDP هیچ اثبات مقصد ندارد: موفقیت dial یعنی exit/transport پذیرفت (`ProofAccepted`)، نه اینکه مقصد datagram را دریافت کرده؛ سکوت یک relay مرده از loss عادی قابل تفکیک نیست. پس از اولین datagram هیچ failover خودکار به exit دیگر مجاز نیست (تنها استثنا retry opt-in پیش از ارسال با `udp_failover` است، D69) و UDP هرگز `ProofConfirmed` یا Healthy نمی‌سازد. در `on-block` محدودیت pool/exit/pin/payload drop/counter است؛ در `on-fallback` direct fallback با warning/reason؛ در `off` از ابتدا direct. قطع engine در `on-block` و TCP fail-closed است و در `on-fallback` UDP direct می‌شود | قرارداد §۱۱.۳–۱۱.۴؛ `udp_direct_fallback`/`udp_blocked`؛ کش capability فقط با شاهد قطعی و فقط در حافظه؛ timeout مبهم entry نمی‌سازد؛ شاهد واقعی pool در R16-J-5 |
| R-33 | دامنه برای QUIC فقط با sniff نسخه‌های v1/v2/draft29 در engine (از payload؛ از R16-J-3، TUN UDP را sniff نمی‌کند) قابل بازیابی است؛ Initial split تنها وقتی دامنه می‌دهد که در سقف ۴ datagram/۸KiB/۱۰ms کامل شود، وگرنه همراه ECH و نسخهٔ ناشناس فقط IP/CIDR دارند. در targeted، مقصد تأییدشده‌ای که هویتش قابل بازیابی نیست مانند TCP/ECH «other» شمرده می‌شود و مستقیم می‌رود؛ ادعای حفاظت ECH یا «همهٔ UDP تأییدشده از pool» مجاز نیست | محدودیت در status/docs و قرارداد §۱۱.۳؛ FakeIP/DNS capture تصمیم جدا (R16-I-1) |
| R-34 | در targeted، UDP مقصد غیرتأییدشده عمداً مستقیم است (همان رفتار TCP)؛ بنابراین WebRTC/QUIC به IP یا دامنهٔ بدون قانون مستقیم می‌رود. برای عبور از pool باید قانون IP/CIDR اضافه شود یا mode برابر all-proxy باشد؛ این یک انتخاب صریح D42/D44 است، نه نشت پنهان | warning ثابت `udp_unapproved_direct` در targeted با `on-*`؛ docs |
| R-35 | transportهای UDP هزینه/محدودیت دارند: VLESS/Trojan روی TCP (HOL و setup RTT)، XUDP برای غیر53/443، Vision/UDP-443 فقط با `xtls-rprx-vision-udp443`، hysteria2 با loss burst و وابستگی به sidecar، SOCKS5 با relay وابسته به deployment، Shadowsocks با سوکت UDP جداگانه و AEAD هر بسته (سرور باید UDP همان پورت را bind کند و موفقیت TCP شاهد نیست؛ timeout مبهم است) و VMess با فرمان UDP روی stream (غیر53/443 از mux.cool/XUDP و 53/443 فرمان UDP ساده)؛ datagram بزرگ‌تر از سقف payload (۱۴۷۲ IPv4/۱۴۵۲ IPv6 با MTU 1500) در `on-fallback` direct و در `on-block` drop می‌شود (اگر direct هم نپذیرد drop) و IPv6 UDP از خروجی واقعی هنوز آزمون‌نشده است | R16-J-5 و R43-2 (loopback SS/VMess)؛ اگر طرف مقابل/direct پشتیبانی نکند drop؛ fallback با warning؛ محدودیت در docs |
| R-36 | UDP host-wide است (بدون per-app/per-UID)؛ سقف flow/صف/idle قابل‌تنظیم نیست و یک برنامهٔ محلی می‌تواند منابع را مصرف کند. R16-J-3 سقف TUN-side را اعمال کرد (۱۰۲۴ flow، queue ۶۴، idle ۱۲۰s با reaper و `dropped_caps`)؛ سقف engine جدا می‌ماند. پنجرهٔ fail-open restart سرویس TUN با UDP هم دیده می‌شود و kill-switch دائمی وجود ندارد | R-24/R-25 و §۱۱.۸؛ اعمال caps در J-3 و soak/acceptance در R16-J-6 انجام شد (بدون RSS sampler؛ سقف bounded + بازگشت goroutine) |
| R-37 | استثنای XUDP/mux فقط برای مسیر UDP pilot است؛ mux عمومی، h3 عمومی و ECH همچنان پشتیبانی نمی‌شوند (REALITY از ۲۰۲۶-۱۲-۰۲ جدا و برای TCP پشتیبانی می‌شود). **اصلاحیهٔ R43-3 (۲۰۲۶-۱۲-۰۷):** XHTTP برای VLESS/Trojan در همان مسیر UDP باز شد (H2/TLS، REALITY/H2 و H3/QUIC با ALPN دقیق `["h3"]`؛ VMess XHTTP بیرون است). تأخیر ~۲۰۰ms sniff برای UDP غیرQUIC (و DNS) با patch J-3 رفع شد و اولین datagram در ~۰٫۷ms عبور کرد | تصمیم D42/D44؛ رفع در R16-J-3 انجام و runtime-verified شد؛ sniff TCP/TLS/HTTP بدون رگرسیون آزموده شد |
| R-38 | helper قدیمی‌تر از build فعلی UDP را به engine/مسیر direct نمی‌دهد؛ با `on-block`/`on-fallback`/`off`، status باید `blocked` و `tun_udp_mode_mismatch` بماند و `tun setup` دوباره لازم است. برعکس، helper جدید با engine قدیمی هم باید با capability/version check به blocked برسد، نه routed جعلی. نسخهٔ باینری سرویس از `/proc/self/exe` هنگام setup کپی می‌شود و upgrade خودکار نیست | R16-J-3/§۱۱.۲؛ status صادق و warning ثابت؛ تست version skew هر دو جهت؛ هیچ ادعای UDP بدون مسیر واقعی |
| R-39 | **D43/D44** در `on-fallback` برای UDP غیرDNS، در صورت نبود مسیر pool (pool مرده/exit ناتوان/pin ناتوان/payload بزرگ) direct fallback می‌دهد؛ بنابراین مقصد تأییدشده ممکن است IP واقعی را ببیند. در `on-block` همان موارد drop می‌شوند (fail-closed) و در `off` UDP از ابتدا direct است. این استثنا با `udp_direct_fallback`/`udp_blocked` و reason ثابت دیده می‌شود؛ TCP fail-closed است؛ fallback به exit دیگر یا fallback بی‌صدا مجاز نیست (تنها استثنا retry opt-in پیش از ارسال D69 است) | تصمیم D43/D44 و §۱۱.۳–۱۱.۴؛ acceptance 7/18/20؛ docs/status این پیامد را صریح نشان می‌دهند |
| R-40 | در `on-block`، UDP پس از پذیرش ASSOCIATE هیچ کانال خطای پروتکلی ندارد؛ یک محدودیت فقط timeout در برنامه دیده می‌شود. برای اینکه fail-closed پیش‌فرض «بی‌صدا» نباشد، counters بدون مقصد (`blocked_*`) و warning `udp_blocked` و `tun_udp_blocked` الزام‌اند؛ `0x07` فقط پیش از پذیرش. این با D11 برای TCP (خطای روشن) متفاوت است و مستند می‌شود | §۱۱.۲/§۱۱.۴؛ acceptance 1/7/8؛ docs/status |
| R-41 | DNS-through-pool (D80) فقط کوئری‌هایی را می‌گیرد که وارد TUN شده‌اند؛ systemd-resolved per-link (شبیه‌سازی source-faithful: IPv4 UDP bypass مستقیم، IPv6 UDP recapture، TCP failure)، resolver روی subnet متصل، DoH/DoT برنامه/مرورگر، captive portal و split-horizon بیرون از پوشش‌اند. D15/D29 برای این milestone تغییر نمی‌کنند و integration با systemd-resolved مجاز نیست | §۱۲.۴؛ limitation در docs/status؛ هر integration تصمیم جدا D15/D29 می‌خواهد |
| R-42 | DNS-through-pool (D80) در R16-I-1A..F پیاده شد؛ relay لوپ‌بک سرویس TUN، swap زندهٔ `tun.configure` و lease-adopt در کد محصول هستند و R16-I-1F آن‌ها را فقط با fixture محلی/کانتینر loopback `--internal` و `resolv.conf` لوپ‌بک runtime-اثبات کرد (۳۴۰ PASS/۰ FAIL/۰ BLOCKED؛ `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`)؛ سازگاری lease/helper قدیمی با fixture/seam اثبات شد و helper قدیمی lease pool را adopt نمی‌کند. هیچ resolver عمومی یا real-exit probe اجرا نشد و آن پلهٔ گیت‌شدهٔ جدا با مجوز صریح است؛ محدودیت‌های systemd-resolved/LAN/app-DoH (فقط شبیه‌سازی source-faithful)، پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 (limit نه fail-closed) و tray (فقط offline-unit) مستندند | §۱۲.۳/§۱۲.۷؛ شاهد R16-I-1F؛ پلهٔ real-exit گیت‌شده و جدا |
| R-43 | backup فعلی فقط `State` را می‌گیرد (`internal/store/backup.go`)، نه `Config`؛ پس `dns_via_pool`/`dns_resolver` (و در follow-up D82 `dns_resolver_server_name`) در backup نیستند و restore، config زنده را دست نمی‌زند. هیچ قابلیت config-backup تازه‌ای در این milestone ساخته نمی‌شود | §۱۲.۲/§۱۲.۸/§۱۲.۹؛ مستندسازی limitation؛ حفاظت resolver/switch/server-name با config خود کاربر است |
| R-44 | **رفع‌شده با D89:** در حالت قدیمی `engine.external`، TUN و DNS-through-pool مستثنا بودند؛ حالا موتور خارجی همیشه فعال است و TUN+UDP+DNS-through-pool را پشتیبانی می‌کند. تنها skew helper/engine قدیمی همچنان `dns_pool_unsupported` می‌دهد | §۲.۸، §۱۲.۴–۱۲.۵؛ تست‌های external/TUN/DNS؛ مستندات |

**تصمیم‌های باز برای کاربر:** فقط مجوز انتشار (remote/push/tag/release) و بستن
باقی‌مانده‌های A14؛ `D20` با Apache-2.0 بسته شده و ممیزی باینری انجام شده است
([`licensing.md`](licensing.md)). هیچ تصمیم T2 بازی نمانده است؛ R-12/R-14 محدودیت
ادعا و شرط بازگشت آینده‌اند، نه تصمیم ناتمام.

## ۱۰. پوشش TUN (D29؛ قرارداد R16 — مدل داده/opهای R16-B، سرویس R16-C، engine R16-D، CLI R16-E، tray TUN/آیکن R16-F، setup ممتاز/packaging/docs R16-G پیاده‌شده؛ R16-H انجام شد و A17 در ۲۰۲۶-۱۱-۲۷ با limits پذیرفته شد؛ TUN-active tray روی یک هاست Plasma/X11 تأیید شد؛ Wayland/GNOME و چند limit محیطی باز)

این بخش قرارداد milestone پس از v1 است. R16-B (تایپ‌های `internal/contract/tun.go`،
فیلدهای config/status، opهای management و seam تزریق‌شدنی)، سرویس جداگانهٔ R16-C
(`internal/tun` و `__tun-service`)، اتصال engine در R16-D (`start/stop`، ماندگاری،
adoption و bypass ترافیک خود RouteLatch) و سطح CLI در R16-E (`tun status|on|off`
و `tun setup|uninstall` privileged) پیاده شده‌اند. tray TUN (checkbox
`coverage.toggle`،
`tun.enable`/`tun.disable` با کلیک صریح (D33) و بج پایین-راست
active/error/desired-off (D50))
در R16-F پیاده شده است. R16-G منطق privileged setup/uninstall را تکمیل کرده
است: کپی root-owned باینری از `/proc/self/exe`، tmpfiles.d برای بازسازی
`/run/routelatch-tun` پس از boot، سخت‌گیری mode/owner، readiness واقعی socket
`0600` و rollback؛ بسته همچنان هیچ unit/tmpfiles/helper/postinst ندارد و
`tun setup` تنها سازندهٔ آن‌هاست. R16-H در ۲۰۲۶-۱۱-۲۷ A17 را با limits پذیرفت؛
TUN-active واقعی روی یک هاست Plasma/X11 با نصب/حذف helper و رویدادهای D-Bus منوی
tray تأیید شد (enable/disable، آیکن/وضعیت/route فعال، restore و uninstall)؛ کلیک
فیزیکی pointer/panel و Wayland/GNOME آزمون‌نشده می‌مانند و در آن اجرا هیچ ترافیک
عمومی نبود؛ panel contrast در BreezeDark PASS شد و فقط محدودیت light-theme دارد.
نصب واقعی فقط در محیط authorized/gated انجام می‌شود.
production runtime را از طریق کلاینت `internal/tun` به control وصل می‌کند؛ نبود
socket/helper فقط warning و `off` می‌دهد و listener عادی را از کار نمی‌اندازد.
نام‌ها و شکل‌های زیر برای بخش پیاده‌شده pin شده‌اند و برای R16-D به بعد الزام‌آورند.

### ۱۰.۱ مدل و مرز

- TUN یک لایهٔ پوشش روی modeهای موجود است، نه یک `Mode` تازه. `Mode` همچنان
  `targeted|all-proxy|all-direct|stopped` است و هیچ مقدار TUN به آن اضافه نمی‌شود.
- `tun enable` فقط وقتی مجاز است که mode غیر `stopped` باشد. `tun disable`
  برای پوشش همین engine یا پوشش کهنه‌ای که listener آن دیگر زنده نیست همیشه
  مجاز است؛ اگر target یک listener زندهٔ engine دیگر باشد، `tun disable` با
  `state_locked`/`tun_conflict` رد می‌شود، پوشش و bypass آن engine دست‌نخورده
  می‌ماند، ولی خواست `tun_enabled=false` همین instance همچنان ذخیره می‌شود
  (§۱۰.۴). `mode stopped`، Quit و `tun uninstall` **اول** TUN را می‌بندند و بعد
  listenerها/process را؛ شکست بستن TUN باید توقف را متوقف کند (fail-closed).
- `mode stopped` مقدار `tun_enabled` را پاک نمی‌کند ولی TUN را می‌بندد و تا
  انتخاب یک mode غیر stopped اجازهٔ فعال‌شدن نمی‌دهد؛ Quit هم همین preference
  را نگه می‌دارد. فقط `tun off` (یا uninstall) مقدار را false می‌کند تا
  «خاموش‌کردن صریح پوشش» از «توقف موقت» جدا باشد. اگر process جدید در mode
  `stopped` بالا بیاید و TUN فعالی از crash باقی مانده باشد، قبل از اعلام
  readiness آن را disable می‌کند؛ شکست disable خطای status/doctor است، نه
  بازکردن listener روی mode stopped.
- `tun off` در هر mode (از جمله `stopped`) خواست `tun_enabled=false` را ذخیره
  می‌کند، حتی وقتی helper نصب نیست یا سرویس پاسخ نمی‌دهد. فقط گزارش مثبت
  `off` از status، helper اثباتاً غایب (missing)، یا `Disable` موفق (nil) اجازه
  می‌دهد bypass موتور آزاد شود و پاسخ `off` باشد؛ Disable موفق حتی با probe
  ناشنوا/کهنه معتبر است. اگر helper ناشنوا/refused/hung یا `unavailable`
  باشد و disable هم موفق نشود، op موفق و idempotent است (نه `internal`) ولی
  off اعلام نمی‌شود: bypass فعال می‌ماند، coverage «uncertain» علامت می‌خورد و
  status `unavailable` با `tun_conflict` می‌دهد (§۱۰.۲، §۱۰.۶). شکست disable
  روی پوششی که status آن را `on|starting|stopping|error` گزارش کرده
  `internal` می‌ماند (با حفظ bypass)؛ در آن حالت هم خواست پاک می‌شود تا status
  تعارض «پوشش روشن بدون درخواست» را نشان دهد. شکست ذخیرهٔ config هم طبق
  §۱۰.۳ `internal` است.
- ترافیک TCP پذیرفته‌شده در TUN به SOCKS5 لوپ‌بک همان instance تحویل می‌شود و
  از همان `Router`/registry/`PolicyVersion` عبور می‌کند. سرویس TUN هیچ rule،
  pool، exit selection یا تصمیم مقصدی ندارد.
- دامنه برای TLS/HTTP با sniffing بازیابی می‌شود؛ وقتی دامنه موجود باشد همان
  هویت مقصد است و قانون IP/CIDR برای آن flow اضافه اعمال نمی‌شود. برای
  ECH/QUIC/پروتکل بدون metadata فقط IP/CIDR معنا دارد. sniffing فقط metadata
  flow را در حافظه دارد.

### ۱۰.۲ config، state و status

- `Config` یک فیلد additive و پیش‌فرض `false` به نام `tun_enabled` می‌گیرد؛
  افزودن آن schema version را بالا نبرد (فعلی اکنون ۳ است، D89) چون فایل قدیمی با مقدار صفر معتبر است.
  این فیلد «خواست کاربر» است، نه اثبات فعال‌بودن TUN. در JSON کانفیگ همیشه
  نوشته می‌شود (مثل بقیهٔ فیلدهای scalar، بدون `omitempty`)، و فایل قدیمی بدون
  کلید با `false` decode می‌شود.
- `state.json` هیچ مقصد/نام دامنه/آدرس TUN/تاریخچهٔ flow از TUN نمی‌گیرد (D21)؛
  `tun_enabled` و وضعیت runtime فقط در config و status می‌مانند. تنها دادهٔ مقصد
  ذخیره‌شده کنار rules/bypass، فهرست صریح ریجکت همیشگی پیشنهاد (`rejected_proposals`,
  D92) است که با TUN مرتبط نیست و در log/status نمی‌آید.
- `status` یک شیء additive به نام `tun` می‌دهد:
  `desired` (bool)، `state` (`off|starting|on|stopping|error|unavailable`)،
  `interface` (مثلاً `rl-tun0`)، `since`، `dns` (`direct|pool|unavailable`؛
  مسیر واقعی شناخته‌شدهٔ DNS و mirror مقدار `status.dns.actual` طبق §۱۲.۵)، `udp`
  (`direct|proxied|blocked`؛ مسیر واقعی شناخته‌شده طبق §۱۱.۲)، `udp_desired`،
  `udp_state` (`applied|applying|mismatch`)، `udp_applied_route`
  (`direct|proxied|blocked|unknown`؛ خام سرویس)، `udp_last{route,since,switches}`،
  `engine_down{since,until?,route,count}`، `ipv6` (bool)، `helper`
  (`installed|missing|incompatible`)، `warnings` (زیرمجموعهٔ TUN از
  `status.warnings`)، `last_error` (کد/دلیل امن، بدون متن آزاد حاوی مقصد) و
  `detail` کوتاه. `udp_counters` **بیرون** از `tun` و در سطح بالای `status`
  است؛ `tun status` آن را جدا در `{tun, warnings, udp_counters}` برمی‌گرداند و
  شیء `tun` در هر دو فرمان یک شکل دارد.
  target SOCKSِ سرویس در status عمومی منتشر نمی‌شود؛ R16-D آن را فقط روی socket
  خصوصی سرویس می‌خواند تا target کهنه را تشخیص دهد (بدون مقصد/دامنه).
- `dns`/`udp` مقادیر pin‌شده دارند: `dns` طبق §۱۲.۵ (D80) برابر
  `direct|pool|unavailable` است، مقدار authoritative آن `status.dns.actual` را
  mirror می‌کند، **مسیر واقعی شناخته‌شده** است (نه desired) و هرگز مقدار ناشناخته
  را به `direct` نرمال نمی‌کند؛ `tun_dns_direct` فقط وقتی emit می‌شود که مسیر
  واقعی direct باشد. `udp` فقط
  `direct|proxied|blocked` طبق §۱۱.۲ است و **مسیر واقعی شناخته‌شده** را نشان
  می‌دهد، نه desired. **اولویت TUN خاموش:** TUN off همیشه `blocked` است، حتی با
  `udp_mode=off` (پوششی نیست). وگرنه `direct` برای مسیر اعمال‌شدهٔ direct (شامل
  `off`، engine-down در `on-fallback` و mismatch/`applying` که مسیر شناخته‌شده
  direct است)، `proxied` برای مسیر سالم `on-*`، و `blocked` فقط برای مسیر
  blocked/نامعلوم (helper/سرویس در دسترس نیست). عدم‌قطعیت در `udp_state` است و
  مسیر خام در `udp_applied_route` (§۱۰.۵، D30، D44). هر مقدار دیگر runtime pin
  می‌شود تا نشانی resolver یا متن آزاد از این فیلد بیرون بماند.
- `last_error` فقط از دلیل‌های خطای TUN (`tun_helper_unavailable`،
  `tun_platform_unsupported`، `tun_conflict`، `tun_service_unavailable`،
  `sidecar_loop_risk`، `external_loop_risk`) است؛ `sidecar_loop_risk` وقتی
  گزارش می‌شود که sidecar نتواند interface فیزیکی را bind کند و
  `external_loop_risk` وقتی runtime خارجی Xray نتواند config با
  `sockopt.interface` را start/Sync کند؛ در هر دو پوشش عمداً روشن نمی‌شود.
  شناسه‌های warning واژگان جدا دارند. هر مقدار دیگر runtime حذف می‌شود.
  `last_error`/`detail` وقتی خالی‌اند حذف می‌شوند و `detail` متن ثابت امن است؛
  `interface`/`detail` از control-character پاک می‌شوند.
- `since` زمان شروع runtime است. وقتی runtime زمان شروع را نمی‌داند یا هنوز
  اجرا نشده، کلید حذف می‌شود؛ زمان صفر ساختگی سریالایز نمی‌شود.
- `helper=missing` یعنی «helper نصب‌شده و تأییدشدهٔ قابل استفاده در دسترس نیست»،
  نه اثبات نبودن فایل یا باینری. وقتی `tun.status` از runtime شکست بخورد، همین
  مقدار محافظه‌کارانه با `last_error=tun_service_unavailable` گزارش می‌شود و
  warning `tun_helper_missing` صادر نمی‌شود، چون آن وضعیت با
  `tun_service_unavailable` بیان شده است.
- status فعلی همیشه شیء `tun` را می‌فرستد؛ مصرف‌کنندهٔ payload قدیمی بدون کلید آن
  را nil/unknown می‌بیند، نه `off`. مثال‌های §۴.۲/§۷.۱ همین شکل additive را
  نشان می‌دهند.
- `status.ready` همچنان فقط management/listener را می‌سنجد؛ `tun.desired=true`
  با `tun.state!=on` یک warning و نشانگر tray است، اما proxy عادی را از کار
  نمی‌اندازد. `run`/`service` فقط بعد از listener readiness برمی‌گردند. helper
  غایب/ناشنوا بدون پوشش فعال اثبات‌شده فقط warning و `off`/`unavailable` می‌دهد.
  اگر پوشش جامانده نتواند اثباتاً خاموش شود، egress bypass فعال می‌ماند و
  listenerها با خطای status/doctor باز می‌شوند؛ فقط وقتی bypass قابل برقراری
  نیست (احتمال loop) یا mode برابر stopped است و disable شکست می‌خورد، آمادگی
  قبل از listenerها متوقف می‌شود (§۱۰.۱، §۱۰.۶).
- `warnings` نسخهٔ TUN شامل این شناسه‌های ثابت است: `tun_dns_direct`،
  `tun_udp_blocked`، `tun_helper_missing`، `tun_service_unavailable`،
  `tun_domain_unavailable` (در صورت نیاز)، `tun_desktop_proxy_overlap`،
  `tun_all_direct` و `tun_conflict`، به‌همراه warningهای pilot UDP
  `udp_unapproved_direct` و `udp_ech_ip_only` (فقط در `on-*`؛ §۱۱.۲)،
  `udp_direct`/`udp_direct_fallback`/`udp_direct_engine_down`/`udp_blocked`،
  `tun_udp_mode_mismatch` و `udp_mode_invalid`/`udp_mode_migrated`.
  warningهای DNS-through-pool همچنان فقط از شناسه‌های ثابت §۱۲.۵ در
  `status.warnings` سطح بالا هستند و `status.dns` فیلد `warnings` ندارد.
  هر warning فقط وقتی صادر می‌شود که برای وضعیت گزارش‌شده صادق باشد (مثلاً
  `tun_dns_direct`/`tun_udp_blocked` فقط با `state=on` و در mode متوقف هیچ‌کدام؛
  `tun_dns_direct` فقط وقتی `dns=direct` است).

### ۱۰.۳ opها و فرمان‌ها

| op | ورودی | نتیجه | خطاهای مجاز |
| --- | --- | --- | --- |
| `tun.status` | — | `{tun, warnings (همان زیرمجموعهٔ TUN مثل `tun.warnings`), udp_counters}`؛ `tun` هرگز counters ندارد | `internal` |
| `tun.enable` | اختیاری `dns_mode=direct\|pool` و `dns_target` لوپ‌بک (`ip:port`؛ برای pool لازم) | `tun.state=starting\|on` | `stopped`, `unsupported`, `state_locked`, `internal` |
| `tun.disable` | — | `tun.state=off`؛ یا `unavailable`/`tun_conflict` وقتی helper ناشنوا/`unavailable` است و disable موفق نمی‌شود؛ یا `state=on` با `desired=false` و `tun_conflict` وقتی پوشش زندهٔ engine دیگر است | `internal`, `state_locked` |
| `tun.configure` | `udp_mode` معتبر (`off\|on-block\|on-fallback`) و اختیاری `dns_mode=direct\|pool`/`dns_target` لوپ‌بک | `tun.udp`/`udp_desired`/`udp_state=applied`، `dns` واقعی و `flushed_flows` | `unsupported`, `state_locked`, `internal` |

> **§۱۲ supersedes (R16-I-1D، پیاده‌شده):** ورودی `tun.enable`/`tun.configure` علاوه بر `udp_mode` فیلدهای `dns_mode=direct|pool` و `dns_target` لوپ‌بک معتبر را می‌پذیرد (`DisallowUnknownFields`)؛ کنترل جدید با DNS خاموش این فیلدها را حذف می‌کند تا helper قدیمی فاز اول کار کند و helper قدیمی برای فیلدهای جدید `bad_request` می‌دهد (§۱۲.۳.۹/§۱۲.۸).

- `tun.enable` ورودی دلخواه interface/route/domain ندارد؛ listener هدف و
  `udp_mode` از config همان instance گرفته می‌شوند و سرویس TUN فقط target
  لوپ‌بک (`127.0.0.1:port` یا `[::1]:port`) و enum معتبر UDP/DNS را می‌پذیرد.
  `tun.enable` همچنین DNS مطلوب (`dns_mode`/`dns_target`) را در اولین build و
  lease حمل می‌کند تا `dns on` با TUN خاموش و سپس `tun on` پنجرهٔ direct اولیه
  نداشته باشد؛ relay سرویس پیش از build/bind core روی port موقت UDP+TCP bind
  می‌شود و شکست bind کل enable را fail می‌کند (بدون fallback direct). موتور
  خارجی Xray در mode همیشه‌خارجی با TUN پشتیبانی می‌شود، ولی `tun.enable` پیش از
  هر تغییر route/relay باید bind فیزیکی را روی runtime خارجی اعمال کند؛ اگر
  جایگزینی process با `sockopt.interface` شکست بخورد، `tun.enable` با
  `unsupported`/`7` و `detail.reason=external_loop_risk` رد می‌شود و پوشش/state
  تغییر نمی‌کند (runtime سالم قبلی حفظ می‌شود). تغییر زندهٔ
  `udp_mode` با `tun.configure` انجام می‌شود؛ ضمانت آن همان §۱۱.۲ است: swap
  rule زیر mutex اتمیک است، flush flow table کراندار/بهترین‌تلاش است و در
  بازهٔ آن `udp_state=applying` و `tun.udp` همان مسیر شناخته‌شدهٔ فعلی است (نه
  `blocked` ساختگی). در صورت موفقیت rollback مقدار/route قبلی برمی‌گردد؛ وگرنه
  `mismatch` + `udp_direct_unexpected` (اگر route خام direct است) می‌ماند. `tun off/on` فقط مسیر صریح و کند است، نه جایگزین
  بی‌صدای `configure`. `tun.configure` route/UDP mode و قاعدهٔ پورت 53/DNS
  mode را در همان swap اتمیک (با حفظ dead-route و rollback/flush موجود) عوض
  می‌کند و هیچ سیاست مقصد/interface/دامنه/resolver نمی‌پذیرد؛ `dns off` صریح
  کمک می‌کند قاعده به `rl-tun-dns-direct` برگردد و relay برای عمر core بی‌اثر
  بماند.
- tray (R16-F؛ بازنگری D91 ۲۰۲۶-۱۲-۲۹) opهای `tun.enable`/`tun.disable` را از
  زیرمنوی TUN با کلیک صریح صدا می‌زند (D33) و دو job
  `Install/repair TUN helper…`/`Remove TUN helper…` را از `Administrator`/pkexec
  با argv ثابت `tun setup [--socks <configured>]`/`tun uninstall` اجرا می‌کند؛
  enable با mode stopped/helper ناموجود یا ناسازگار/state فعال یا درحال‌گذار
  disabled است و disable (کاهش پوشش) در هر mode از جمله stopped مجاز می‌ماند.
  helper actions فقط با TUN status معلوم در `off`/`error`/`unavailable` (از جمله
  stopped) فعال‌اند؛ نصب helper به‌علاوه config معلوم می‌خواهد و در `on`/`starting`/
  `stopping`، status نامعلوم یا config نامعلوم با دلیل ثابت disabled می‌شوند؛ tray هیچ route/interface دلخواهی ندارد، هیچ terminal
  fallback یا پیام sudo در ترمینال نمی‌دهد و دلیل خطای نمایش‌داده‌شده فقط از
  واژگان امن §۱۰.۲ است.
- `routelatch tun status|on|off` معادل همین opهاست. `routelatch tun setup` و
  `routelatch tun uninstall` **privileged** هستند، از management socket عبور
  نمی‌کنند و از CLI با sudo یا از tray با `Administrator`/pkexec (argv ثابت و
  بدون terminal/shell/خروجی خام) اجرا می‌شوند؛ `Terminal menu` هم راهنما/دستور
  CLI را نشان می‌دهد (D28؛ بازنگری D91). نبود `pkexec`/لغو پنجرهٔ مجوز به
  ترتیب `ErrAdminUnavailable`/`ErrAdminCanceled` (خروج ۱۲۶) و خطای دیگر
  `ErrAdminFailed` است.
- اگر آدرس SOCKS فعال با config جدید فرق کند (تغییر listener + restart)، engine
  اول TUN را disable می‌کند و سپس enable را با همان کانفیگ سرویس امتحان می‌کند؛
  آدرس هدف فقط در `/etc/routelatch/tun.json` (root-owned) است و R16-D آن را
  بازنویسی نمی‌کند. اگر هدف هنوز کهنه باشد، engine دوباره disable می‌کند و
  `state_locked`/`tun_conflict` برمی‌گرداند تا کاربر `tun setup` (R16-G) را با
  آدرس جدید اجرا کند؛ سرویس target flowهای زنده را بی‌صدا عوض نمی‌کند. بودجهٔ
  درخواست management و shutdown (`run`/supervisor) بزرگ‌تر از عملیات ۳۰ثانیه‌ای
  سرویس به‌علاوهٔ re-sync جانبی است تا disable کند اما موفق به timeout تبدیل نشود.
- `tun setup` با sudo اجرا می‌شود؛ idempotent است. مالکیت نصب با marker روی
  unit/socket/tmpfiles اثبات می‌شود. **قانون unit-as-owner:** وقتی unit/socket
  مالک RouteLatch وجود دارد، config و binary root-owned همان نصب هم بخشی از
  همان install‌اند و در upgrade (تغییر `--socks` یا binary تازه) بدون `--force`
  همگرا/جایگزین می‌شوند؛ یک config یا binary متفاوت بدون unit مالک، فقط با
  `--force` جایگزین می‌شود. `tmpfiles` marker مستقل خود را دارد و بدون force
  بازنویسی نمی‌شود.
  `tun uninstall` اول socket و بعد service را disable/stop می‌کند، سپس فقط
  unit/config/tmpfiles/helper و lease/socket مالک را حذف می‌کند و state/دادهٔ
  کاربر را نه. `tun setup --socks HOST:PORT` فقط listener لوپ‌بک engine را
  می‌پذیرد (پیش‌فرض `127.0.0.1:8318`؛ اگر engine جای دیگری listen می‌کند همان
  را بدهید) و `--force` تنها برای unit/config/tmpfiles غیرمالکِ **غیرفعال** است.
  معنای force صریح است: فایل غیرمالک اگر root-owned و regular و غیرفعال باشد
  جایگزین می‌شود؛ symlink، فایل غیر-root-owned، binary غیرمالک خارج از مسیر
  نصب، و unit فعال غیرمالک هرگز (حتی با `--force`) جایگزین نمی‌شوند. setup
  هرگز binary قابل‌نوشتن کاربر را با `CAP_NET_ADMIN` اجرا نمی‌کند.
- شکست privilege در `tun setup|uninstall` (مثلاً اجرای بدون root) یک خطای
  privileged-command (CLI) با `PolicyDenied`/`9` است و `error.detail.reason`
  ندارد، چون allowlist §۱۰.۲ فقط دلیل‌های runtime/status را نگه می‌دارد؛
  ErrorKind تازه ساخته نمی‌شود.
- codeهای خروج از همان جدول §۷.۲ می‌آیند؛ ErrorKind تازه ساخته نمی‌شود.
  نبود helper/kernel/systemd → `unsupported`/`7` با دلیل پایدار
  `tun_helper_unavailable` یا `tun_platform_unsupported`؛ تعارض instance →
  `state_locked`/`6` با دلیل `tun_conflict`؛ mode stopped → `stopped`/`3`.
- دلیل امن در `error.detail.reason` می‌آید و پیام خطا برای هر دلیل متن ثابت است،
  نه متن آزاد runtime. دلیلی که در allowlist نیست حذف می‌شود و `unsupported`/
  `state_locked` بدون دلیل پایدار به `internal` تبدیل می‌شود. `tun.disable`
  برای پوشش خودی/کهنه مجاز است و خطاهای runtime آن فقط `internal`اند؛ هر خروجی
  دیگری از runtime در disable (از جمله تعارض یا unsupported) به `internal`
  نگاشت می‌شود. استثنای واحد، تعارض پوشش یک engine دیگر است که control خودش
  قبل از هر disable تشخیص می‌دهد و `state_locked`/`6` با دلیل `tun_conflict`
  برمی‌گرداند (§۱۰.۴)، در حالی که خواست `tun_enabled=false` را ذخیره می‌کند و
  پوشش/bypass آن engine را دست نمی‌زند؛ شکست ذخیرهٔ `tun_enabled` (config store)
  هم برای هر دو op `internal`/`1` است، نه kind ذخیره‌سازی.
- `tun.disable` در همهٔ حالت‌ها خواست `tun_enabled=false` را پاک می‌کند، از جمله
  وقتی پوشش زندهٔ engine دیگر باقی می‌ماند و پاسخ `state_locked`/`tun_conflict`
  است. نبود
  helper یا runtime ناشنوا/`unavailable` op را موفق/idempotent می‌کند (نه
  `internal`)، ولی bypass موتور فقط با `state=off` اثبات‌شده یا helper غایب
  آزاد می‌شود؛ در حالت ناشنوا/`unavailable` bypass می‌ماند، coverage
  uncertain علامت می‌خورد و status `unavailable`/`tun_conflict` می‌دهد. شکست
  disable روی پوششی که status آن را فعال/در حال گذار گزارش کرده `internal`
  می‌ماند (با حفظ bypass) و `off` اعلام نمی‌شود. پس از آن، `desired=false` با
  `state=on` در status به‌صورت `tun_conflict` دیده می‌شود (§۱۰.۲). `tun.disable`
  موفق (nil) همیشه `state=off` برمی‌گرداند، حتی اگر probe بعدی ناشنوا یا کهنه
  باشد؛ `unavailable` نتیجهٔ تلاش ناموفق disable است و `tun_conflict` هم نتیجهٔ
  آن یا (بدون disable) گزارش پوشش زندهٔ engine دیگر با `state_locked` است؛ در
  حالت دوم `state=on` با `desired=false` می‌ماند و پوشش/bypass آن engine دست
  نمی‌خورد. شکست
  ذخیرهٔ خواست در همان تلاش ناموفق، `internal` پایداری runtime را حفظ می‌کند و
  snapshot قبلی (desired=true) را برای status نگه می‌دارد.
- در R16-B که runtime واقعی وجود ندارد: `tun.status` مقدار `off` (یا با
  `tun_enabled=true` مقدار `unavailable`) می‌دهد، `tun.enable` با
  `unsupported`/`tun_helper_unavailable` رد می‌شود و خواست کاربر را ذخیره
  می‌کند، و `tun.disable` خواست را پاک می‌کند و `off` برمی‌گرداند.
  `mode stopped` پیش از commit/listener بستن، disable را صدا می‌زند و شکست آن
  توقف را متوقف می‌کند؛ فقط گزارش صریح `off` از status باعث صرف‌نظر از disable
  می‌شود و `unavailable`/خطای status هم disable را می‌طلبند (fail-closed).
  recovery TUN جامانده در startup و Quit بخش R16-D است.
  `restore` بکاپی که mode آن stopped است هنوز مسیر disable را صدا نمی‌زند؛ این
  مورد با lifecycle کامل R16-C/D بسته می‌شود و در R16-B تعمداً تغییر نکرده است.

### ۱۰.۴ قرارداد helper و unit (R16-C/G)

> **§۱۲ supersedes (R16-I-1D، پیاده‌شده):** control socket علاوه بر `udp_mode` فیلدهای `dns_mode`/`dns_target` لوپ‌بک را برای `enable|configure` می‌پذیرد (فیلد ناشناخته همچنان `bad_request` است) و پاسخ خصوصی capability `dns-v1` را برمی‌گرداند؛ lease علاوه بر فیلدهای فعلی DNS mode، target لوپ‌بک relay سرویس، target لوپ‌بک forwarder engine و توکن `desired` خارج از `on|off` (مثل `on-pool`) را با capability/version check fail-closed نگه می‌دارد (§۱۲.۳.۹/§۱۲.۸). کپی root-owned helper با upgrade بسته جایگزین نمی‌شود؛ کاربران TUN موجود پس از ارتقا باید `sudo routelatch tun setup` را دوباره اجرا کنند (D60؛ §۱۲.۸).

- `tun setup` باید uid کاربر فراخوان (`SUDO_UID`، سپس `PKEXEC_UID`، سپس real uid) را ثبت کند، نه uid
  روت؛ مقدار نامعتبر یا `0` برای این متغیرها رد می‌شود و اجرای مستقیم با root بدون کاربر هدف مجاز نیست (D91). این فایل‌های root-owned
  را می‌سازد (و در uninstall پاک می‌کند):
  - `/etc/systemd/system/routelatch-tun.service`
  - `/etc/systemd/system/routelatch-tun.socket`
  - `/etc/routelatch/tun.json` (فقط `allowed_uid` و `socks_address`؛ مسیر
    باینری از unit root-owned می‌آید و نام/mtu/gateway/routeها در کد سرویس
    ثابت‌اند؛ بدون secret و بدون input کاربر)
  - `/etc/tmpfiles.d/routelatch-tun.conf` (خط `d /run/routelatch-tun 0755
    <allowed_uid> - -`؛ root-owned با marker؛ در uninstall حذف می‌شود)
  - `/run/routelatch-tun/` (lease و socket؛ `/run` با boot پاک می‌شود، پس فقط
    tmpfiles.d آن را با مالکیت uid مجاز و mode قابل‌عبور بازمی‌سازد)
- unit با `CapabilityBoundingSet=CAP_NET_ADMIN`, `AmbientCapabilities=CAP_NET_ADMIN`,
  `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=yes`,
  `PrivateTmp=yes` و `Restart=on-failure` اجرا می‌شود. `User` همان uid مجاز است؛
  engine/tray هرگز root نمی‌شوند. سرویس در شروع euid را می‌سنجد: اجرا با root
  یا uid غیر از `allowed_uid` رد می‌شود، حتی اگر socket را systemd با مالک uid
  به آن داده باشد.
- **باینری سرویس must root-owned باشد:** setup نسخهٔ در حال اجرا را از
  `/proc/self/exe` (نه مسیر قابل‌جعل launch) می‌خواند و یک کپی root-owned در
  `/usr/libexec/routelatch/tun-service` (0755) می‌گذارد؛ unit همان را اجرا
  می‌کند و setup هرگز باینری قابل‌نوشتن کاربر (مثل `$HOME/.local/bin`) را با
  `CAP_NET_ADMIN` اجرا نمی‌کند. کپی باید با version/commit همان binary باشد و
  upgrade دوباره `tun setup` می‌خواهد. `RuntimeDirectory=routelatch-tun` برای
  lease/socket با مالکیت uid و mode 0755 ساخته می‌شود و
  `RuntimeDirectoryPreserve=yes` lease را در restart سرویس نگه می‌دارد (در boot
  تازه `/run` پاک است و tmpfiles.d آن را بازمی‌سازد).
- `PrivateDevices=yes` نباید `/dev/net/tun` را پنهان کند؛ unit با
  `PrivateDevices=no` و `DevicePolicy=closed` فقط `/dev/net/tun` و deviceهای
  پایهٔ لازم (`null`، `zero`، `random`، `urandom`) را با `DeviceAllow=` مجاز
  می‌کند. هر variant باید در محیط مجاز اجرا و تأیید شود، نه فقط
  `systemd-analyze verify`.
- setup پس از نوشتن فایل‌ها `systemd-tmpfiles --create <file>` را اجرا می‌کند،
  `systemctl daemon-reload` (فقط با تغییر unit) و `enable --now
  routelatch-tun.socket` را با مسیر resolved از `LookPath` صدا می‌زند و تا
  دیدن socket واقعی با mode `0600` و مالک uid مجاز آمادگی را اعلام نمی‌کند.
  هر شکست بعد از اولین write، فایل‌های قبلی/وجود یا نبود آن‌ها، mode/owner
  دایرکتوری runtime و حالت enable قبلی socket را برمی‌گرداند؛ اگر rollback
  کامل نشود، خطا صریحاً «rollback incomplete» است.
- setup فایل‌های root-owned موجود را به modeهای مستند همگرا می‌کند (unit/config/
  tmpfiles `0644`، binary `0755`، دایرکتوری‌های اختصاصی `/etc/routelatch` و
  `/usr/libexec/routelatch` `0755`) و `mode&022` را برای هر فایل نصب‌شده تضمین
  می‌کند؛ دایرکتوری‌های سیستمی مشترک (`/etc/systemd/system`،
  `/etc/tmpfiles.d`) هرگز widen نمی‌شوند و فقط write bits گروه/دیگر پاک
  می‌شود. symlink یا فایل غیر-root-owned هرگز با chmod «امن» نمی‌شود، بلکه
  conflict است.
- شکل pin‌شدهٔ `/etc/routelatch/tun.json` (R16-C/G) فقط دو فیلد دارد:
  `allowed_uid` (عدد نامنفی؛ uid مجاز engine) و `socks_address` (فقط IP literal
  لوپ‌بک `127.0.0.0/8` یا `::1` با پورت معتبر). نام/MTU/gateway/routeها، مسیر
  socket و lease در سرویس ثابت‌اند (`rl-tun0`، `1500`، `198.18.0.1/15`،
  `fc00::1/64`، `/run/routelatch-tun/{control.sock,lease.json}`)؛ فیلد ناشناخته
  config رد می‌شود و هیچ interface/route/domain/log-level از آن پذیرفته نیست.
- control socket `0600`، peer credential برابر uid مجاز، ورودی فقط listener
  لوپ‌بک، `udp_mode` معتبر (`off|on-block|on-fallback`)، فیلدهای اختیاری
  `dns_mode=direct|pool`/`dns_target` لوپ‌بک برای `enable|configure` (فقط
  enum و target لوپ‌بک معتبر؛ هرگز resolver URL/pool/exit/destination) و
  `enable|disable|status|configure|dns_hints` (بقیهٔ دستورها/فیلدها رد می‌شوند).
  `udp_mode` فقط انتخاب مسیر ثابت UDP است، نه سیاست مقصد؛ پاسخ خصوصی
  capability `dns-v1` را دارد و helper قدیمی آن را حذف/صفر می‌دهد؛ `dns_hints` (D78)
  فقط snapshot در حافظهٔ hintهای DNS را برمی‌گرداند و هیچ ورودی/دامنه/آدرس
  نمی‌پذیرد. پاسخ‌های کلاینت سقف ۱۲۸ KiB دارند و helper قدیمی که `configure` یا
  `dns_hints` را نمی‌شناسد `unsupported` می‌دهد، نه نتیجهٔ خالی موفق. هر
  درخواست/آدرس دیگر رد می‌شود.
  `.socket` unit با `SocketMode=0600`/`SocketUser=<uid>` و
  `DirectoryMode=0755` ساخته می‌شود (tmpfiles.d مسیر `/run/routelatch-tun/` را
  با مالکیت uid می‌سازد؛ `DirectoryMode` فقط fallback قابل‌عبور است)؛ service در
  disable با exit 0 خارج می‌شود و socket برای enable بعدی باقی می‌ماند.
- lease `/run/routelatch-tun/lease.json` فقط برای بازسازی fail-closed پس از
  restart سرویس در همان boot است و `boot_id` دارد؛ mismatch/discard. علاوه بر
  فیلدهای UDP، DNS mode مطلوب/اعمال‌شده، target لوپ‌بک relay سرویس (با هر
  bind تازه) و target لوپ‌بک forwarder engine را با capability `dns-v1` نگه
  می‌دارد؛ lease نیازمند pool توکن `desired=on-pool` (خارج از `on|off`) دارد
  تا helper قدیمی آن را رد کند، و lease فاز اول `desired=on` می‌ماند. آخرین
  `udp_mode` معتبر (enum، بدون مقصد)، `udp_last{route,since,switches}` و
  `engine_down{since,until?,route,count}` (بدون مقصد/datagram) هم در lease نگه داشته
  می‌شوند تا restart سرویس/engine مسیر و پنجرهٔ engine-down را از دست ندهد
  (`on-block` اگر mode موجود نباشد). `engine_down` یک ring حداکثر ۶۴ پنجره یا
  ۲۴ ساعت (هرکدام اول رسید) نگه می‌دارد؛ status آخرین پنجره + `count` کل را
  نشان می‌دهد. مبدأ `switches`/`count` اولین start در همان boot است و فقط با
  تغییر `boot_id`/`tun setup`/`tun uninstall`/حذف lease صفر می‌شود؛ restart
  سرویس صفرش نمی‌کند. فایل lease با `0600` و مالک uid سرویس نوشته می‌شود.
  در boot تازه TUN خودکار ساخته نمی‌شود؛ engine بر اساس `tun_enabled` آن را
  درخواست می‌کند.
- یک TUN در هر host: نام `rl-tun0` و lock سراسری؛ instance دوم/`--data-dir`
  دوم با `state_locked`/`tun_conflict` رد می‌شود. **تشخیص مالکیت (R16-H):**
  هر مسیر خودکار (startup/adopt، `mode stopped`، listener bind failure، Quit) و
  `tun off` پیش از هر disable با یک live-target check تصمیم می‌گیرد: target
  گزارش‌شده باید listener همین engine باشد (listener باز، یا targetی که دیگر
  زنده نیست و پوشش کهنهٔ خودی است)؛ targetی که روی loopback هنوز اتصال می‌پذیرد
  و متعلق به این engine نیست، پوشش زندهٔ engine دیگر است و هرگز disable نمی‌شود.
  در این حالت startup با bypass فعال و `tun_conflict` ادامه می‌دهد (listenerها
  باز می‌مانند تا dialهای خودش loop نشوند)، `tun off` با
  `state_locked`/`6` رد می‌شود ولی خواست `tun_enabled=false` همین instance را
  ذخیره می‌کند (پوشش/bypass engine دیگر دست‌نخورده)، `tun on` با
  `state_locked`/`6` رد می‌شود، `mode stopped` و Quit فقط پوشش خود را می‌بندند،
  و stopped-start پوشش engine دیگر را رها می‌کند. target خالی (helper ناسازگار)
  پوشش کهنه/legacy شمرده می‌شود؛ target غیرقابل‌تجزیه هرگز امن فرض نمی‌شود.
- unit سرویس `BindsTo=routelatch-tun.socket` دارد (و `After=...`) و socket
  همچنان سرویس را فعال می‌کند: `systemctl stop routelatch-tun.socket`
  سرویس فعال‌شده را هم متوقف می‌کند تا shutdown، `rl-tun0`/routeها را پاک
  کند. نبود socket تنها وقتی «helper غایب» شمرده
  می‌شود که `rl-tun0` هم وجود نداشته باشد؛ socket غایب + link موجود
  `unavailable`/`tun_conflict` است و bypass موتور را آزاد نمی‌کند (§۱۰.۲،
  §۱۰.۶). unit نصب‌شده بخشی از بسته نیست (D26).
- unit سرویس یک rate limit کران‌دار دارد: `StartLimitIntervalSec=300`،
  `StartLimitBurst=20` و `StartLimitAction=none` همراه با `Restart=on-failure`
  (حداکثر ۲۰ start در ۵ دقیقه). این بودجه توالی واقعی H (enable اولیه، restart
  دستی، restart پس از SIGKILL، toggle و quit: پنج start در حدود ۳۰ ثانیه) و
  toggleهای سریع عادی را پوشش می‌دهد، ولی crash loop را پس از حداکثر ۲۰ تلاش
  متوقف می‌کند و هیچ reboot/restart خودکار host یا bypass بی‌صدا ندارد. اگر
  limit پر شود، هر دو unit `failed` می‌شوند و `tun on`/auto-enable تا
  پاک‌شدن شمارنده helper را unavailable گزارش می‌کند؛ recovery مستند
  `systemctl reset-failed routelatch-tun.socket routelatch-tun.service` و سپس
  `systemctl start routelatch-tun.socket` است و پوشش در این فاصله fail-closed
  می‌ماند (نه direct).

### ۱۰.۵ کانفیگ سرویس TUN (ثابت، تولیدشده)

- interface `rl-tun0`، MTU 1500، IPv4 gateway غیرقابل‌مسیریابی
  `198.18.0.1/15` و IPv6 ULA `fc00::1/64` (در R16-A تأیید شدند: بدون تصادم با
  routeهای واقعی هاست به‌صورت read-only و LAN/VPN شبیه‌سازی‌شده؛ coexistence
  واقعی VPN کامل همچنان R-30 است. `198.18.0.0/15` محدودهٔ benchmarking است و
  setup باید conflict را روشن گزارش کند).
- routeها: `0.0.0.0/1`، `128.0.0.0/1`، `::/1`، `8000::/1` با metric 1؛
  default route سیستم جایگزین نمی‌شود تا routeهای LAN/DNS محلی حفظ شوند.
- Xray TUN inbound با sniffing `http,tls`، `routeOnly=false`،
  `logLevel: "none"` و `access: "none"` **ثابت**. **از R16-J-3، dispatcher
  patch‌شده UDP را sniff نمی‌کند** (TCP `http,tls` بدون تغییر) و انتظار ~۲۰۰ms
  حذف شده است؛ QUIC SNI از payload در engine استخراج می‌شود (§۱۱.۴/§۱۱.۶).
  هیچ knob یا فایل
  لاگ سطح‌دار وجود ندارد
  (D21؛ stock Xray در info/debug مقصد را در `proxy/tun/handler.go:246` لاگ
  می‌کند؛ هر debug آینده نیازمند patch/redaction و تصمیم جدید است. R16-A این را
  با canary در تنظیمات shipped تأیید کرد). هیچ inbounds دیگر/API/routing کاربری
  در این core نیست.
- routing داخل سرویس TUN:
  1. TCP همه → outbound `rl-tun-socks` به SOCKS لوپ‌بک engine.
  2. UDP/TCP پورت 53 → طبق §۱۲.۳ (R16-I-1/D80) و mirror وضعیت
     `direct|pool|unavailable` در §۱۲.۵: core همیشه هر دو outbound ثابت
     `rl-tun-dns-direct` (`freedom` مستقیم با `autoOutboundsInterface=auto` به
     interface فیزیکی؛ این معادل در R16-A آزموده شد و peer منبع را eth0 دید؛
     bind صریح `sockopt.interface` در سرویس غیرroot timeout داد و استفاده
     نمی‌شود) و `rl-tun-dns-relay` (`freedom` با `redirect` ثابت به relay
     loopback سرویس TUN) را دارد؛ قاعدهٔ پورت 53 در DNS mode خاموش به
     `rl-tun-dns-direct` و در pool به `rl-tun-dns-relay` با swap اتمیک می‌رود.
     سرویس هنگام اجرای core سوکت‌های relay loopback UDP+TCP را روی port موقت
     bind و target را در lease ثبت می‌کند؛ در حالت خاموش relay بی‌اثر است
     (drop/refuse بدون parse/forward/log). جزئیات و رفتار شکست bind در §۱۲.۳
     آمده است.
  3. UDP غیر 53 بر اساس `udp_mode` (بدون سیاست مقصد در سرویس؛ از R16-J-3
     پیاده‌شده و با `tun.configure` زنده عوض می‌شود):
     `off` → `rl-tun-udp-direct` (freedom، interface فیزیکی)؛
     `on-block` → `rl-tun-socks`؛ اگر engine مرده/ناسازگار → `rl-block`؛
     `on-fallback` → `rl-tun-socks`؛ اگر engine مرده/ناسازگار →
     `rl-tun-udp-direct` (پس از liveness، §۱۱.۴).
     در `on-*`، `Router`/registry/سیاست همان engine تصمیم می‌گیرند؛ در `off`
     هیچ UDP به engine نمی‌رود. engine در `off` هر UDP ASSOCIATE را با `0x07`
     و بدون سوکت رد می‌کند. dropهای `rl-block` در `on-block` با شمارندهٔ
     `blocked_engine_down` گزارش می‌شوند (§۱۱.۲).
  4. final → `rl-block`.
- `autoOutboundsInterface=auto` (یا معادل تست‌شده) تا dialهای خود سرویس TUN
  وارد TUN نشوند؛ DNS مستقیم و loopback SOCKS مستثنا هستند. `autoSystemDnsToGateway`
  هرگز روشن نمی‌شود. firewall/NAT/ip_forward/DNS سیستم تغییر نمی‌کند.
- سرویس با `core` تازه در هر enable شروع می‌شود و با disable خارج می‌شود؛
  restart درون‌process ممنوع است (R-4). یک enable شکست‌خورده (core.Start،
  CheckUp یا نوشتن lease) core/link خود را پاک می‌کند و core شمرده نمی‌شود،
  پس retry یک core تازه می‌سازد؛ اگر پاک‌سازی کامل نشود، restart لازم است.
  Stop باید route/address/link را پاک کند و خطای پاک‌سازی را گزارش دهد.

### ۱۰.۶ bypass ترافیک خود RouteLatch

- در حالت TUN، همهٔ dialهای غیرلوپ‌بک engine (direct، probe، fetch اشتراک،
  resolver سفارشی) به interface فیزیکی پیش‌فرض bind می‌شوند؛
  `SO_BINDTODEVICE` از Linux 5.7 برای کاربر غیرroot مجاز است. loopback مستثناست.
- dialهای pool از process جداگانهٔ Xray انجام می‌شوند و با
  `streamSettings.sockopt.interface` روی هر outbound به interface فیزیکی bind
  می‌شوند؛ `tun on` config را بازتولید و process را پیش از توقف قبلی جایگزین
  می‌کند و `tun off` پس از اثبات خاموش‌شدن پوشش bind را برمی‌دارد. شکست
  start/Sync/bind کل enable را با `external_loop_risk` fail-closed می‌کند، نه
  loop یا fallback (D89). interface فیزیکی از default route به‌جز `rl-tun0` و
  loopback کشف می‌شود و kernel < 5.7 پیش از enable `unsupported` می‌دهد.
- sidecar sing-box در حالت TUN `route.default_interface` (یا
  `auto_detect_interface`) به interface فیزیکی می‌گیرد؛ این مقدار از کانفیگ
  تولیدی ما می‌آید و از import پذیرفته نمی‌شود. interface در همان enable
  (حتی وقتی هیچ exit hysteria2 وجود ندارد) در runtime sidecar ذخیره می‌شود و
  هر `Sync` بعدی، از جمله `AddExit` پس از فعال‌شدن TUN، آن را اعمال می‌کند تا
  exit تازه بدون bypass به TUN نرود. اگر نسخهٔ pin‌شده این فیلد را پشتیبانی
  نکند، exitهای hysteria2 در حالت TUN با `unsupported`/دلیل
  `sidecar_loop_risk` کنار گذاشته می‌شوند، نه اینکه loop کنند.
- اگر kernel < 5.7 یا bind شکست بخورد، TUN باید fail کند (`unsupported`)، نه
  اینکه loop/blackhole یا direct نشت کند.

### ۱۰.۷ حریم خصوصی، امنیت و محدودیت‌ها

- D21: هیچ مقصد/دامنه/flow در log، state، backup، notification، label tray یا
  helper log نوشته نمی‌شود؛ دو استثنای صریح عبارت‌اند از فهرست کاربری
  `rejected_proposals` (D92، ذخیره در state/backup و نمایش فقط در فهرست/منوی
  proposals با redaction D65، بدون log/status/result notification) و متن زندهٔ
  نوتیف دسکتاپ پیشنهاد جدید (D87) که هرگز log/ذخیره نمی‌شود. sniffing metadata
  فقط در حافظهٔ همان flow است.
  hintهای DNS (D78) هم فقط در حافظهٔ سرویس TUN و پاسخ خصوصی `dns_hints` هستند،
  با disable/stop پاک می‌شوند و در status عمومی/lease/log/state/backup و سابقهٔ
  مقصد نمی‌آیند؛ فقط برچسب نمایشی زندهٔ پیشنهاد می‌تواند آن‌ها را نشان دهد.
- TUN تمام ترافیک host را می‌گیرد، از جمله کاربران دیگر؛ setup با sudo و هشدار
  صریح است. یک TUN در هر host؛ مدل per-UID/per-app خارج از فاز اول (R-24).
- plain DNS به‌طور پیش‌فرض مستقیم است و «proxied» ادعا نمی‌شود (سوئیچ opt-in
  D80/R16-I-1 در §۱۲ با TUN فعال آن را از pool می‌فرستد)؛ در `udp_mode=on-block` پیش‌فرض
  محدودیت‌های UDP/QUIC غیرDNS بلاک است (R-23)؛ در `on-fallback`/`off` طبق D44
  مسیر می‌شود. دامنه برای
  ECH/غیرTLS و QUIC ناشناس در دسترس نیست؛ QUIC v1/v2/draft29 فقط با sniff
  opt-in در engine و بدون ECH هویت می‌دهد (R-26/R-33).
- fail-closed تا زنده‌بودن سرویس TUN معتبر است؛ crash/restart سرویس یک پنجرهٔ
  fail-open کوتاه دارد و kill-switch دائمی خارج از فاز اول است (R-25). این
  fail-closed برای TCP و UDP در `on-block` است؛ در `off`/`on-fallback` مسیر UDP
  صریحاً direct است (D44/§۱۱).
- TUN stack ممکن است TCP را پیش از اثبات handshake مقصد accept کند؛ در این حالت
  خطای pool به‌صورت بستن/reset همان flow دیده می‌شود، نه refuse فوری، ولی هیچ
  fallback مستقیمی رخ نمی‌دهد. این تفاوت باید در status/docs باشد (R-27).
- TUN می‌تواند با پروکسی دسکتاپ هم‌زمان باشد؛ برنامه‌هایی که از system proxy
  استفاده می‌کنند به listener می‌روند، نه TUN. RouteLatch تنظیم دسکتاپ را خودکار
  عوض نمی‌کند؛ warning `tun_desktop_proxy_overlap`. در `all-direct` هم TUN مجاز
  است ولی سودی برای pool ندارد؛ در `on-block` پیش‌فرض محدودیت‌های UDP غیرDNS
  بلاک‌اند و در `on-fallback`/`off` طبق §۱۱/D44 مستقیم می‌روند. warning
  `tun_all_direct`. هم‌زمانی با VPN/TUN دیگر آزمون‌نشده و ممکن است route conflict
  بدهد (R-30)؛ setup باید آن را روشن گزارش کند، نه بی‌صدا.
- هیچ MITM/root CA/کاهش TLS، هیچ تغییر DNS سیستم، هیچ LAN listener/forwarding،
  و هیچ rule/pool مستقل در سرویس TUN مجاز نیست.
- اگر engine در دسترس نیست و باید TUN فوراً برداشته شود، مسیر recovery
  `sudo routelatch tun uninstall` است؛ معادل دستی مستند
  `systemctl stop routelatch-tun.socket` است (unit سرویس با
  `BindsTo=routelatch-tun.socket` متوقف می‌شود و shutdown، link/routeها را پاک
  می‌کند)؛ `systemctl stop routelatch-tun.service` پس از آن برای unitهای
  قدیمی/بدون BindsTo بی‌خطر است. `tun off` عادی از management socket استفاده
  می‌کند و در نبود engine کافی نیست. این مسیر در README/deploy/doctor آمده است.
  اگر start-limit unit پر شده باشد، پیش از start دوباره
  `systemctl reset-failed routelatch-tun.socket routelatch-tun.service` لازم
  است؛ پوشش تا آن زمان خاموش و fail-closed می‌ماند.

### ۱۰.۸ نگاشت پذیرش

| معیار | check حداقلی |
| --- | --- |
| A17 | helper setup/units/permissions/idempotency/uninstall؛ `tun on/off/status` و JSON/exit؛ dual-stack route/link؛ TCP به SOCKS و domain sniff TLS/HTTP؛ IP/CIDR و targeted/all-proxy/all-direct؛ localhost/LAN direct؛ DNS مستقیم؛ UDP در `on-block` با محدودیت‌ها block/drop و در `off`/`on-fallback` طبق D44؛ stop/Quit ordering؛ TCP fail-closed؛ restart/adopt؛ ماندگاری و helper غایب؛ tray menu/icon/colors؛ صفر مقصد در log/state |
| A02/A03/A04 | همان ماتریس §۲.۵ روی flowهای TUN؛ pool empty/dead برای **TCP** خطا و بدون direct؛ UDP طبق `udp_mode` (on-block drop، on-fallback/off direct)؛ mode/udp_mode switch → registry/TUN flow sweep |
| A08/A09/A12 | DNS سیستم بدون تغییر؛ hostname تا exit؛ loopback-only؛ socket/lease `0600`؛ UDP غیرDNS در `off` `0x07`/بدون سوکت، در `on-block` ناسازگاری/engine-down blackhole، و در `on-fallback` فقط مسیر directِ اعلام‌شده (`udp_direct*`) |
| A15 | `run` readiness و tray؛ stop/restart/Quit با TUN؛ crash/teardown بدون orphan TUN |
| A23 | D78 hintها: مشاهدهٔ passive پاسخ UDP/TCP DNS روی `buf.Writer` با حفظ metadata/framing/error؛ A/AAAA کلاس INET پس از CNAME با TTL حداقل زنجیره و clamp ۶۰s..۱h، نام lowercase معتبر بدون arpa معکوس، آخرین نام برنده، سقف ۱۲۸/expiry/eviction و پاک‌شدن disable/stop؛ frame TCP تا ۶۵۵۳۷ و سقف پاسخ کلاینت ۱۲۸ KiB؛ `dns_hints` خصوصی/UID-checked و `contract.TunDNSHint`/`TunDNSHintSource`؛ عدم حضور hint در status/log/state/backup/lease؛ `ProposalView` additive و برچسب‌های `domain (ip:port)`/`ip:port (IP only)` فقط IP-literal غیر-redacted در CLI/menu/tray با sanitize و timeout بی‌اثر؛ redacted/domain/CIDR بدون hint؛ Accept قانون IP و D21 canary بدون تغییر |
| A24 | D79 رد خودکار IP-literal: `Evaluate`/`Submit` خودکار برای DestIP (IPv4/IPv6، هر پورت) `false` و `reason=ip_literal` و صفر probe/صف/پیشنهاد؛ دامنه خودکار و اولویت `pool_endpoint` حفظ شوند؛ `diagnose` دستی IP و `proposals recheck` IP موجود eligible/evidence/proposal بسازند؛ برچسب‌های D78، Accept، retention و D21 بدون تغییر؛ check: `TestAutomaticIPLiteralIsRefusedButManualStillWorks`، `TestIPEvidenceIsTCPStageOnly`، A05 acceptance flow/wire/D21 |

DNS-through-pool و پوشش UDP در D30/R16-I/J تعریف شده‌اند و **بخشی از این
قرارداد فاز اول نیستند**؛ DNS یک switch مستقل خواهد داشت (جدا از `udp_mode`) و
تا verdict آن، DNS مستقیم می‌ماند. تحقیق R16-I/J (۲۰۲۶-۱۱-۲۷، هر دو
`Ready for decision`) ثبت شده و D31/D32 مسیر را تعیین کرده‌اند: DNS فقط
design/contract اول و UDP/QUIC یک pilot جداگانه با مدل سه‌حالتی. **D42/R16-J-1
(۲۰۲۶-۱۱-۲۸/۲۹):** قرارداد/پذیرش pilot UDP در §۱۱ نوشته و بازبینی شد و کاربر
در ۲۰۲۶-۱۱-۲۹ آن را با شرط پوشش حداکثری تأیید کرد؛ پیاده‌سازی R16-J-2..J-6 انجام
شد و A18 در ۲۰۲۶-۱۱-۳۰ با ماتریس ۲۰/۲۰ و محدودیت‌های مستند پذیرفته شد (§۱۱.۹)،
پس پیش‌فرض `on-block` است (UDP proxy روشن با block روی محدودیت‌ها) و A17/A12
برای همین حالت بازنگری شده‌اند. رفتار منتشرشدهٔ `v1.4.0` همچنان UDP غیرDNS را
بلاک می‌کند و `v1.5.0` (minor) پس از گیت‌های CI/آرتیفکت/notices منتشر می‌شود.
هر تغییر بعدی نیازمند پذیرش/تصمیم در همین سند است، نه تغییر خاموش A17.

**قدم بعد:** R16-B/C/D (مدل داده، سرویس، اتصال engine و bypass)، R16-E (CLI،
layout/معنای setup و uninstall با fake paths/systemctl)، R16-F (tray) و R16-G
(نصب/readiness/rollback، بسته‌بندی و مستندات کاربر) پیاده، تست و commit شده‌اند
(`8a8ec72`، `b0438f2`، `7729205`، `c678f20`، `c575d6d`، `5144cbf`). R16-H در
۲۰۲۶-۱۱-۲۷ روی `7ff128c` A17 را با limits پذیرفت (CI `45974444673` سبز)؛
release طبق گیت‌های `AGENTS.md` است. **R16-I-1 (DNS-through-pool) با D80/A25
(۲۰۲۶-۱۲-۱۹) تأیید و در R16-I-1A..F پیاده/با fixture محلی اثبات شد؛ R16-I-1G
نهایی و بازبینی مستقل نهایی `d9b469b`+`6eaaf5c` با verdict `Ready with findings`
(بدون یافتهٔ blocking؛ minors در commit نهایی مستندات بسته شدند)؛ `v1.29.0`
(minor) در ۲۰۲۶-۱۲-۲۳ (§۱۲).** R16-J-1
(contract/acceptance UDP) در ۲۰۲۶-۱۱-۲۸ نوشته، بازبینی و در ۲۰۲۶-۱۱-۲۹ با شرط
پوشش حداکثری تأیید شد؛ R16-J-2 مسیر UDP را در engine/frontend، R16-J-3
(۲۰۲۶-۱۱-۳۰) مسیر TUN/`tun.configure`/flush و R16-J-4 transport/exit و ماتریس
runtime را پیاده/اثبات کردند (بازبینی `Ready`/`Ready with findings`)؛ J-5 در
همان تاریخ اجرا شد ولی عبور UDP از exitها را نشان نداد (۰/۱۰)؛ **R16-J-6 ماتریس
A18 را ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد و A18 Accepted with limits است؛
R16-J کامل و هیچ کار باز v1 نمانده است.** `v1.5.0` (minor) در انتظار گیت‌های
انتشار است.
در v1.1.0 هیچ TUN وجود نداشت؛
v1.2.0 (release `460485888`) آن را opt-in اضافه کرد.

### ۱۰.۹ DNS hints passive (D78؛ ۲۰۲۶-۱۲-۱۵)

این بخش قرارداد hintهای DNS برای برچسب نمایشی پیشنهاد است و **DNS-through-pool
نیست**: D15/D29/D30/D31 و D80 بدون تغییرند، سیستم DNS عوض نمی‌شود و در مسیر
مستقیم (سوئیچ D80 خاموش یا TUN off) plain DNS (TCP/UDP پورت ۵۳) از `rl-tun-dns`
(freedom bind‌شده به interface فیزیکی) مستقیم می‌رود؛ با `dns on` و TUN فعال،
relay/pool طبق §۱۲ مسیر را می‌گیرد و مشاهدهٔ passive این بخش فقط مسیر مستقیم را
می‌بیند.

- **مشاهده.** پاسخ‌های DNS روی مسیر مستقیم موجود به‌صورت passive روی
  `buf.Writer` لینک TUN مشاهده می‌شوند (نه wrapping `net.Conn`) تا packet/buffer
  metadata، framing و خطاهای نوشتن دست‌نخورده بمانند و مشاهده فقط پس از
  موفقیت نوشتن انجام شود. TCP DNS با framing دو بایتی و حداکثر پیام ۶۵۵۳۵
  بایت (حداکثر frame ۶۵۵۳۷ بایت) و حداکثر ۳۲ جریان ناتمام بافر می‌شود؛ UDP یک
  datagram است. مشاهدات هیچ ترافیکی را replay/تغییر/مسدود نمی‌کنند و خطای
  parse بی‌اثر است.
- **استخراج.** فقط پیام پاسخ با حداقل یک پرسش، دامنهٔ پرسش اول با نام lowercase
  معتبر (حروف کوچک/رقم/`-`/`.`، حداکثر ۲۵۳، بدون `..`/برچسب خالی و بدون
  `in-addr.arpa`/`ip6.arpa`) و پاسخ‌های A/AAAA کلاس INET که با زنجیرهٔ CNAME از
  همان پرسش اول به مالکشان می‌رسند پذیرفته می‌شوند؛ سایر انواع/کلاس‌ها و
  پاسخ‌های بی‌ارتباط با زنجیره نادیده می‌شوند. TTL هر پاسخ به حداقل TTL زنجیره
  محدود و سپس در بازهٔ ۶۰ ثانیه تا ۱ ساعت clamp می‌شود. نام پرسش اول برای هر
  آدرس ثبت می‌شود؛ آخرین نام برنده است.
- **حافظه و پاک‌سازی.** نقشهٔ IP→{name,expires_at} فقط در حافظهٔ سرویس TUN است،
  سقف ۱۲۸ ورودی دارد (ورودی منقضی حذف و در سقف، نزدیک‌ترین انقضا evict
  می‌شود)، `Snapshot` فقط ورودی‌های منقضی‌نشده را مرتب برمی‌گرداند و با
  disable/stop (و reset core) کاملاً پاک می‌شود. این داده در lease، state،
  backup، config، log یا فیلدهای عمومی `status`/`tun status` نوشته نمی‌شود.
- **کنترل خصوصی.** دستور `dns_hints` روی همان socket `0600` و peer-UID check
  سرویس TUN است؛ پاسخ فقط `dns_hints:[{addr,name,expires_at}]`
  (`contract.TunDNSHint`) است و هیچ ورودی نمی‌پذیرد. `contract.TunDNSHintSource`
  متد `DNSHints(context.Context) ([]TunDNSHint, error)` را تعریف می‌کند و
  `Client` آن را پیاده می‌کند. کلاینت در هر تبادل حداکثر ۱۲۸ KiB پاسخ می‌خواند
  و `unknown_command`/`bad_request` برای `dns_hints` به `unsupported` نگاشت
  می‌شود. hintها هرگز در سطح management/JSON عمومی commandها emit نمی‌شوند.
- **نمای پیشنهاد و نمایش.** `control.ProposalView` فیلدهای additive
  `destination_hint string` و `destination_ip_only bool` را دارد
  (`omitempty`). سرویس در `proposals list`/`recheck` hintها را فقط اگر runtime
  `TunDNSHintSource` باشد با context timeout تقریباً ۳۰۰ms می‌خواند؛ خطا، timeout
  یا نبود قابلیت نتیجه را بدون hint می‌گذارد. فقط پیشنهاد IP-literal غیر-redacted
  hint می‌گیرد (آدرس unmapped با کلید `Addr`)؛ پیشنهاد redacted pool exit هرگز
  hint نمی‌گیرد و دامنه/CIDR بدون تغییر است. برای همان پیشنهاد IP غیر-redacted،
  وقتی hint نباشد `destination_ip_only=true` است. برچسب نمایشی در جدول CLI، انتخاب‌گر منوی
  ترمینال و tray به‌ترتیب `domain (ip:port)` یا `ip:port (IP only)` است (تولید
  مشترک CLI و sanitize در tray/CLI؛ redacted همچنان `pool exit (address hidden)`).
  hint فقط نمایشی/گذرا و غیرشاهدی است، پیشنهاد IP موجود در صورت دیده‌شدن همان IP
  بعداً در زمان نمایش نام می‌گیرد و Accept همچنان قانون IP ذخیره‌شده می‌سازد؛
  هیچ hintی persist نمی‌شود.
- **محدودیت‌ها.** فقط plain DNS عبوری از TUN نام تولید می‌کند: DoH/DoT،
  کلاینتی که upstream آن TUN را دور می‌زند و خطاهای پیش از دیدن DNS/SNI hint
  ندارند. hint شاهد تشخیص/سلامت/انتخاب exit نیست، سیاست targeted/pool، مسیریابی،
  eligibility، پذیرش یا canary سابقهٔ مقصد D21 را تغییر نمی‌دهد و با
  disable/stop از بین می‌رود. پیشنهاد خودکار IP-literal ساخته نمی‌شود (D79)؛
  hintها فقط برای پیشنهاد IP حاصل از `diagnose`/`recheck` دستی یا پیشنهاد
  موجود نمایش داده می‌شوند.

## ۱۱. Pilot UDP/QUIC (D32/D42/D43/D44؛ قرارداد R16-J-1 — ۲۰۲۶-۱۱-۲۹)

**وضعیت (به‌روزرسانی ۲۰۲۶-۱۱-۳۰، پس از R16-J-6):** این بخش قرارداد/پذیرش است و
D42/D43 با شرط «پوشش حداکثری» و D44 (سه‌حالت `udp_mode`) در ۲۰۲۶-۱۱-۲۹ تأیید
شدند؛ بازبینی مستقل delta نیز انجام شد (بند ۱۱.۱۰). دامنهٔ حداکثری در بند ۱۱.۵
تعریف شده (همهٔ پروتکل‌ها/transportهای پشتیبانی‌شده با capability gap مستند).
R16-J-2 (commits `c3647d9`، `4fa948a`، `7d0efab`، `b533608`، `7c2c1f5`) مسیر
دادهٔ UDP را **بدون TUN** پیاده کرد: `udp_mode` additive با پیش‌فرض `on-block` و
`schema_version` بدون تغییر؛ UDP ASSOCIATE کنترل‌شده روی listener SOCKS در
`on-block`/`on-fallback` (در `off` همان `0x07` بدون سوکت)؛ flow table/صف/سقف/
idle، flow key بر اساس header، D13، sniff QUIC با guard ECH در engine و
`config set udp_mode` زنده. R16-J-3 (commits `aa5cd5d`، `7973089`، `0a01255`،
`5b40d34`، `4cd5abe`) مسیر TUN را وصل کرد: `tun.configure` rule ثابت را با
`AddRule(shouldAppend=false)` اتمیک عوض می‌کند، flowهای source-keyed را زیر
۵۰۰ms flush می‌کند (`flushed_flows`)، probe liveness (TCP + UDP ASSOCIATE) و
engine-down switch را اجرا می‌کند، و status/lease را به شکل بند ۱۱.۲ می‌آورد.
R16-J-4 (commits `645ed0b`، `d1d4b55`، `7fbdc23`، `ed1d125`، `872bc17`) پوشش
transport/exit را اضافه کرد: پذیرش `xtls-rprx-vision-udp443` در importer/engine،
مسیر UDP ASSOCIATE خودمان برای خروجی SOCKS5، استفاده از همان کلاینت برای
hysteria2 از `mixed` inbound sidecar، و ماتریس runtime برای VLESS/Trojan روی
`raw`/`tls`/`ws`/`grpc` با IPv4/IPv6 و payloadهای ۱۲۰۰/۱۴۰۰/۱۴۷۲ (v4) و ۱۴۵۲
(v6)؛ Vision `-udp443` روی TLS عبور کرد. بازبینی J-4 پس از رفع‌ها
**`Ready with findings`** شد.
**تصحیح ادعای قبلی:** دیگر «UDP از TUN بلاک است» درست نیست؛ وقتی پوشش TUN روشن
است، UDP غیرDNS در `on-block`/`on-fallback` proxied و در `off` direct است (با
محدودیت‌ها/هشدارهای همین بخش). خروجی‌های UDP در source اکنون VLESS (plain/XUDP و
Vision با `xtls-rprx-vision-udp443`)، Trojan، SOCKS5 (UDP ASSOCIATE) و hysteria2
(از `mixed` inbound sidecar) هستند؛ plain Vision/443 و HTTP همچنان gapاند و
XHTTP در اصلاحیهٔ R43-3 (۲۰۲۶-۱۲-۰۷) برای VLESS/Trojan روی H2/TLS، REALITY/H2 و
H3/QUIC در همین مسیر باز شد.
**R16-J-6 (۲۰۲۶-۱۱-۳۰):** ماتریس A18/§۱۱.۹ روی درخت محصول `be630ef` به‌همراه تست‌های همان واحد که بعداً بدون تغییر در `ca4b174` commit شدند
(تست/شاهد، بدون تغییر کد محصول) اجرا شد؛ هر ۲۰ ردیف PASS (با محدودیت‌های مستند)
و هیچ ردیف NOT RUN نبود. شاهد: `spike/tun/R16-J-6-A18-ACCEPTANCE.md` و
`spike/tun/evidence/r16j6-2026-11-30/`. **A18 با محدودیت‌ها پذیرفته شد و R16-J
کامل است.** محدودیت‌های باز: نمونهٔ real-exit (J-5: ۰/۱۰؛ پنجرهٔ مجاز D42 تازه)،
hysteria2/QUIC واقعی، UDP/443 واقعی، XHTTP واقعی (loopback آن در R43-3 اثبات شد)، نبود sampler حافظه (سقف bounded +
بازگشت goroutine)، D21 سطح tray ساختاری/source-inspected، و per-app/per-UID/
DNS-through-pool/Windows/Android/GUI خارج از دامنه. بازبینی مستقل batch J-6
pending است (A18 خود بر شاهد اجراشده استوار است، نه بر PASS بی‌صدا).
رفتار **منتشرشدهٔ v1.4.0** همان بلاک فاز اول است؛ این batch user-facing است و
`v1.5.0` (minor) پس از گیت‌های CI/آرتیفکت/notices تگ می‌شود، ولی هنوز منتشر
نشده است. تصمیم دامنه D42 است؛ این بخش A17 را برای
ترافیک غیرUDP تغییر نمی‌دهد و D24 را فقط در همان حد استثنای XUDP (بند ۱۱.۵)
باز می‌کند.

### ۱۱.۱ مدل و مرز

`udp_mode` یک **ترجیح config مستقل** است، نه mode پنجم، نه زیرحالت TUN و نه
جایگزین DNS. سه مقدار دارد و پیش‌فرض **`on-block`** است:

| mode | پروکسی UDP | مسیر TUN | محدودیت pool/exit/pin/payload | قطع کامل engine |
| --- | --- | --- | --- | --- |
| `off` | خاموش | همهٔ UDP غیرDNS **مستقیم** (freedom فیزیکی) | — | مستقیم |
| `on-block` | روشن | SOCKS لوپ‌بک engine | **block/drop** (fail-closed) | drop (fail-closed) |
| `on-fallback` | روشن | SOCKS لوپ‌بک engine | **direct fallback** با warning/reason | **مستقیم** (TUN service، best-effort) |

- `off` یعنی UDP proxy خاموش است، نه UDP بلاک: TUN همهٔ UDP غیرDNS را مستقیم
  می‌فرستد و listener SOCKS صریحاً `0x07` می‌دهد. این انتخاب صریح، ادعای
  «UDP بلاک» A17 را برای همین حالت کنار می‌گذارد و با `udp_direct` دیده می‌شود.
- `on-block` پیش‌فرض امن است: UDP غیرDNS همان ماتریس mode/rule TCP را دنبال
  می‌کند و هر محدودیت مسیر pool/exit/pin/payload را block/drop می‌کند؛ هیچ
  fallback ناشی از شکست pool در این حالت نیست (direct سیاستیِ مقصد
  غیرتأییدشده در targeted جداست).
- `on-fallback` همان ماتریس را دنبال می‌کند، ولی هر محدودیت مسیر/exit/pin/payload
  را **مستقیم** می‌فرستد و با `udp_direct_fallback`/reason ثابت دیده می‌شود.
  اگر engine کاملاً قطع شود، TUN برای UDP مسیر direct را انتخاب می‌کند؛ TCP
  همچنان fail-closed است. این یک transport fallback در سرویس TUN است، نه
  سیاست مقصد جدید.
- DNS/53 (وقتی سوئیچ `dns` خاموش است؛ پیش‌فرض؛ با `dns on` زیر TUN مسیر مستقل
  §۱۲ اعمال می‌شود)، local/LAN/multicast/broadcast و `*.localhost` در هر سه حالت
  مستقیم‌اند؛ Self refuse. TCP، registry و D13 خارج از این سوئیچ‌اند و رفتارشان
  تغییر نمی‌کند.
- سرویس TUN هیچ سیاست مقصدی ندارد؛ `udp_mode` فقط انتخاب مسیر ثابت UDP است
  (direct/SOCKS) و با enum معتبر از engine می‌آید. مالک سیاست همچنان engine است.
- مدل per-app/per-UID خارج از دامنه است (R-24): انتخاب host-wide است و یک برنامهٔ
  محلی می‌تواند منابع را مصرف کند.
- `stopped` هیچ listener/TUN ندارد؛ توقف/Quit اول TUN را می‌بندد (همان §۱۰.۱).

### ۱۱.۲ config، status، CLI و warningها

- `Config` فیلد additive `udp_mode` (string، `json:"udp_mode"`) می‌گیرد؛ مقدار
  مجاز `off|on-block|on-fallback` و پیش‌فرض `on-block` است. همیشه در JSON نوشته
  می‌شود و `schema_version` تغییر نمی‌کند. هیچ نسخهٔ منتشرشده‌ای `udp_enabled`
  ندارد؛ اگر چنین کلیدی در یک فایل پیش‌از‌انتشار دیده شود، نادیده گرفته می‌شود،
  مقدار `on-block` می‌ماند و warning یک‌بارهٔ `udp_mode_migrated` صادر می‌شود
  (نگاشت خودکار `false`→`on-block` که proxy را روشن کند مجاز نیست). مقدار
  ناشناخته/نامعتبر `on-block` + warning `udp_mode_invalid` می‌شود، نه direct.
- `Config` فیلد additive `udp_failover` (boolean، پیش‌فرض `false`، `omitempty`) می‌گیرد؛
  schema_version تغییر نمی‌کند. این گزینه دو اثر کنترل‌شده دارد: retry **پیش از
  ارسال** برای رد صریح capability (D69) و فهرست avoid کوتاه **پس از ارسال** فقط
  برای شکست قابل‌انتساب به exit (D77، بند ۱۱.۴). هیچ probe فعال، ترجیح اولیهٔ exit
  یا تغییر policy/TUN را مجاز نمی‌کند. toggle زنده است، flow باز را نمی‌بندد و D13
  sweep نمی‌خواهد. مقدار فقط `on|off` است؛ CLI prefix یکتا (`on`/`of`) را می‌پذیرد.
- موتور خارجی Xray همیشه برای exitهای Xray-native استفاده می‌شود و هر سه حالت
  `udp_mode` (`off|on-block|on-fallback`) را پشتیبانی می‌کند؛ handlerهای UDP از
  همان handoff SOCKS احرازشدهٔ loopback می‌گذرند و هیچ مسیر UDP به هستهٔ داخلی یا
  fallback داخلی وجود ندارد (D89). `udp_mode=off` همان typed refuse/direct رفتار
  صریح قبلی را دارد.
- `state.json` هیچ flow، destination، capability یا تاریخچهٔ UDP نمی‌گیرد
  (D21). کش capability فقط در حافظه است (بند ۱۱.۴). شمارنده‌های بدون مقصد در
  status نگه داشته می‌شوند، نه state.
- `status` additive `udp_mode` (خواست config) و `udp_counters` (بدون مقصد) می‌دهد.
  مالکیت شمارنده‌ها split است و در `status.udp_counters` ادغام می‌شود:
  - **engine-owned** (in-memory، monotonic از start پروسس engine):
    `blocked_pool`، `blocked_capability`، `blocked_payload`،
    `blocked_direct_rejected`، `blocked_frag` هر کدام **datagram** می‌شمارند و
    `policy_fallbacks` **flow**؛ سه شمارندهٔ `failover_attempts`،
    `failover_success` و `failover_refused` هم **flow** و فقط با
    `udp_failover=on` حرکت می‌کنند (بند ۱۱.۴).
  - **TUN-service-owned** (in-memory، monotonic از start سرویس):
    `blocked_engine_down` (datagramهای drop‌شده در `on-block` وقتی مسیر UDP
    مرده/`rl-block` است)، `flushed_flows` (flowهای بسته‌شده در switch/configure)
    و `dropped_caps` (datagramهای drop‌شده به‌خاطر سقف queue/flow سمت TUN؛
    تصمیم سیاست نیست، §۱۱.۸).
  هیچ‌کدام persist نمی‌شوند و با restart همان owner صفر می‌شوند؛ وقتی owner
  در دسترس نیست مقدار `null` است، نه صفر جعلی. تعداد switchها شمارندهٔ جدا نیست:
  `udp_last.switches` (کل، persist در lease) و `engine_down.count` (فقط
  engine-down، persist) همان‌ها را می‌دهند. `direct_mode` شمارنده نیست و حذف
  شد (همان `udp_mode`/`tun.udp`).
- `tun.udp` **مسیر واقعیِ شناخته‌شده** است (`direct|proxied|blocked`)، نه ادعای
  خوش‌بینانه: اگر مسیر خام سرویس معلوم باشد همان گزارش می‌شود، حتی وقتی با
  desired فرق دارد. فقط وقتی مسیر خام **معلوم نیست** (TUN off/lease غایب/
  سرویس در دسترس نیست) `blocked` است. عدم‌قطعیت در `udp_state` می‌آید، نه با
  پنهان‌کردن مسیر. مسیر خام در `tun.udp_applied_route`
  (`direct|proxied|blocked|unknown`) است و engine هرگز آن را از config مشتق
  نمی‌کند.
  - `off` + route تأییدشدهٔ `direct` → `direct`؛
  - `on-block`/`on-fallback` + route `proxied` → `proxied`؛
  - route `direct` با mode غیر `off` → `direct` **و** `udp_direct_unexpected`
    (به‌جز پنجرهٔ engine-down در `on-fallback` که `udp_direct_engine_down` است)؛
  - route `blocked` یا `unknown` → `blocked`؛
  - TUN off → `blocked` (پوشش TUN نیست) و `tun.state=off`.
  `tun.udp_desired` مسیر مورد انتظار mode را می‌دهد و `tun.udp_state` یکی از
  `applied|applying|mismatch` است. در `applying` مسیر شناخته‌شدهٔ فعلی گزارش
  می‌شود (و `udp_state=applying`)، نه `blocked` ساختگی. تفاوت مسیر با desired →
  `tun.udp_state=mismatch` + `tun_udp_mode_mismatch`؛ اگر مسیر `direct` است
  warning `udp_direct_unexpected` هم صادر می‌شود.
  `tun.udp_last` (`route: direct|proxied|blocked`، `since` RFC3339، `switches`
  شمارش کل از **اولین start ثبت‌شده در lease**) و `tun.engine_down` (آخرین
  پنجره: `since`/`until?` به RFC3339، `route: direct|blocked` = مسیر UDP در
  آن پنجره، و `count` = تعداد episodeهای engine-down در همهٔ modeها؛ `active`
  وقتی `until` غایب است) در lease/فایل status سرویس ثبت می‌شوند تا
  پنجرهٔ engine-down پس از restart engine گم نشود (بند ۱۱.۴). مبدأ شمارش‌ها
  یکی است: اولین start در همان boot، و reset فقط با تغییر `boot_id`،
  `tun setup`/`uninstall` یا حذف صریح lease؛ restart سرویس مقدار را حفظ می‌کند.
- **Startup/adoption:** engine در start/adopt مقدار معتبر `udp_mode` را با lease
  مقایسه می‌کند؛ اگر فرق کند یا `udp_state` از apply قبلی `mismatch` باشد،
  `tun.configure` را می‌فرستد و تا تأیید، `udp_state=mismatch` (یا `applying`
  در حین configure) و `tun.udp` = مسیر خام شناخته‌شده است؛ اگر آن مسیر
  `direct` باشد `udp_direct_unexpected` هم صادر می‌شود. `blocked` فقط وقتی است
  که مسیر خام معلوم نیست. config هرگز بی‌صدا بر lease مقدم نمی‌شود.
- `off` با helper قدیمی که مسیر direct را نمی‌شناسد (مسیر خام unknown است):
  `tun.udp=blocked`،
  `tun.udp_desired=direct`، `tun_udp_mode_mismatch` و `tun_udp_blocked`؛
  `tun setup` دوباره لازم است (R-38). هرگز `direct` جعلی گزارش نمی‌شود.
- warningهای ثابت (بدون مقصد/دامنه):
  - `udp_direct` وقتی `udp_mode=off` و TUN/coverage فعال است؛
  - `udp_direct_unexpected` وقتی مسیر اعمال‌شده `direct` است ولی mode غیر `off`
    است (lease کهنه، startup/adoption، `applying`، rollback، سرویس ناسازگار)؛
    پنجرهٔ عادی engine-down در `on-fallback` این warning را نمی‌سازد؛
  - `udp_direct_fallback` وقتی در `on-fallback` یک flow به‌خاطر محدودیت مسیر
    pool مستقیم رفته است (۶۰ ثانیهٔ اخیر)؛
  - `udp_direct_engine_down` وقتی در `on-fallback` کل مسیر UDP به‌خاطر قطع
    engine مستقیم شده است (متمایز از fallback per-flow)؛ این warning از
    `engine_down{since,until?,route,count}` در lease بازسازی می‌شود تا **اولین status
    پس از restart engine** هم پنجرهٔ direct را نشان دهد (تا ۶۰s پس از `until`)؛
  - `udp_blocked` وقتی در `on-block` یک flow به‌خاطر pool/exit/pin/payload
    block/drop شده است (۶۰ ثانیهٔ اخیر؛ با counters)؛
  - `tun_udp_blocked` وقتی TUN on است و مسیر UDP blocked/ناسازگار است
    (`on-block` + engine مرده/helper skew، یا TUN off)؛ در قطع engine از
    آخرین `engine_down{route}` و `blocked_engine_down>0` (در همین عمر سرویس)
    بازسازی می‌شود تا پس از restart engine هم دیده شود؛ record در lease است،
    پس restart سرویس پنجرهٔ اخیر را حفظ می‌کند ولی شمارندهٔ in-memory صفر
    می‌شود. **پیامد ثبت‌شده (R16-J-3):** چون TUN off هم این warning را دارد،
    یک نصب پیش‌فرض بدون TUN تا وقتی پوشش خاموش است و engine روشن است
    `tun_udp_blocked` + `tun_udp_mode_mismatch` نشان می‌دهد؛ این صادق است
    (مسیر UDP اعمال نشده) و ادعای applied نیست، ولی در release note/README
    باید صریح باشد؛
  - `tun_udp_mode_mismatch` وقتی مسیر واقعی با desired فرق دارد؛
  - `udp_mode_invalid`/`udp_mode_migrated` برای مقدار نامعتبر/کلید قدیمی؛
  - `udp_unapproved_direct` وقتی `on-block`/`on-fallback`، mode=`targeted` و UDP
    فعال است؛
  - `udp_ech_ip_only` وقتی UDP فعال است (ECH/Initial ناقص فقط IP/CIDR).
  - `udp_failover_used` وقتی `udp_failover=on` یک flow پس از رد صریح capability
    پیش از ارسال روی یک exit دیگر retry شده است (۶۰ ثانیهٔ اخیر؛ ثابت و بدون
    مقصد/دامنه).
  در `stopped` هیچ‌کدام؛ warning پوشش جعلی ساخته نمی‌شود.
- CLI/op: `routelatch config set udp_mode off|on-block|on-fallback` (و
  `config get`) سوئیچ را عوض می‌کند؛ `status` هم `udp_mode` و هم
  `tun.udp`/`tun.udp_desired`/`tun.udp_state` را نشان می‌دهد. از D45
  `routelatch udp status` و `routelatch udp mode <m>` هم وجود دارند
  (§۷.۱/§۷.۳) و همان `applyUDPModeSetting` را صدا می‌زنند؛ هیچ مسیر سیاست دوم
  نیست. `routelatch udp failover on|off` (و `config set udp_failover on|off`)
  همان setting additive را زنده عوض می‌کند و فقط admission flowهای جدید را
  می‌بیند؛ هیچ flow/TUN/PolicyVersion را تغییر نمی‌دهد. `udp status` مقدار
  `udp_failover` و شمارنده‌های failover را بدون مقصد گزارش می‌کند. تغییر زنده است،
  با این ضمانت دقیق **نه «همه‌چیز اتمیک»**:
  1. اگر TUN on است، ابتدا `tun.configure` با enum معتبر به سرویس فرستاده
     می‌شود. سرویس rule ثابت UDP را با **replace-all** (`AddRule(shouldAppend=false)`
     هستهٔ pin‌شده) عوض می‌کند؛ این swap زیر mutex همان router اتمیک است.
  2. سپس سرویس source-keyed flow table UDP خود را flush می‌کند: `udpConns`/صف
     flowهای قدیمی بسته و datagramهای queue‌شده drop و شمرده می‌شوند. تضمین
     دقیق: **پس از swap هیچ datagram جدیدی از rule قبلی استفاده نمی‌کند**؛
     datagramهای queue‌شده drop+counted می‌شوند؛ flowهای source-keyed حداکثر
     تا ۵۰۰ms بسته می‌شوند و اگر در این سقف بسته نشوند switch **شکست** است.
     تا پایان آن `tun.udp_state=applying` است و `tun.udp` مسیر شناخته‌شدهٔ فعلی
     را می‌گوید (نه `blocked` ساختگی).
  3. اگر swap موفق و flush در سقف تمام شود، config اتمیک persist می‌شود. اگر
     persist شکست بخورد، apply به mode قبلی برگردانده می‌شود. اگر flush از سقف
     بگذرد یا خطا بدهد، `tun.configure` خطا برمی‌گرداند و rollback به mode/route
     قبلی انجام می‌شود؛ اگر rollback هم شکست بخورد `udp_state=mismatch` +
     `tun_udp_mode_mismatch` + `udp_direct_unexpected` (اگر route خام direct
     است) می‌ماند و flowهای باقی‌مانده force-close و در `flushed_flows` شمرده
     می‌شوند. هیچ‌گاه config و route بی‌صدا از هم جدا نمی‌مانند.
  4. اگر `tun.configure` شکست بخورد، config تغییر نمی‌کند، op `internal`/
     `unsupported` می‌دهد و مقدار قبلی می‌ماند؛ rollback ناموفق
     `tun.udp_state=mismatch` + warning می‌دهد. در TUN off/helper غایب، config
     برای enable بعدی persist می‌شود و ادعای applied نمی‌شود.
  **پیاده‌سازی J-3 (انجام شد):** استک TUN در core pin‌شده flush نداشت
  (`proxy/tun/stack.go` فقط inbound را expose می‌کرد و `udp_fullcone.go` flow را
  با source key می‌کرد). patch overlay برای بستن/تخلیهٔ source-keyed
  `udpConns` (هم‌ردهٔ patchهای sniff/caps) در `patches/xray-core/<version>/` است و
  overlay (`scripts/xray-overlay.sh`) آن را اعمال می‌کند. اثباتش: flow فعال از
  همان source port در `off→on-block`، در engine-down و در switch-back روی مسیر
  قبلی نماند و `flushed_flows` در status دیده شد
  (`spike/tun/R16-J-3-UDP-TUN.md`).
  اگر `tun.configure` با helper قدیمی ممکن نباشد، `on-fallback`/`off` زنده
  ارائه نمی‌شوند؛ `tun off/on` یک مسیر صریح و کند است، نه جایگزین بی‌صدای
  apply. pilot پیش از D45 در tray toggle مستقل نداشت؛ **D45 (۲۰۲۶-۱۱-۳۰)
  این جمله را بازنگری کرد:** یک زیرمنوی مستقل `UDP` با سه رادیو و
  `routelatch udp status|mode` اضافه شد که همان مسیر apply
  `config set udp_mode` را صدا می‌زند و سیاست دوم نمی‌سازد (§۷.۱/§۷.۳).
- `doctor` می‌تواند یک check بدون مقصد برای mode/مسیر UDP اضافه کند؛ نبودش مجوز
  ادعای پوشش نیست.

### ۱۱.۳ ماتریس سیاست و هویت مقصد

**ماتریس پایه برای `on-block` و `on-fallback`** (همان TCP):

| کلاس مقصد | `targeted` | `all-proxy` | `all-direct` |
| --- | --- | --- | --- |
| Self (listener/management) | refuse | refuse | refuse |
| Local/LAN/multicast/broadcast | direct | direct | direct |
| Approved، دامنهٔ sniff‌شده یا IP/CIDR | **pool** | **pool** | direct |
| Other public (شامل IP-only/ECH) | direct | **pool** | direct |
| DNS/53* | direct | direct | direct |
| `stopped` | بدون listener/TUN | بدون listener/TUN | بدون listener/TUN |

> \* ردیف DNS/53 حالت پیش‌فرض (سوئیچ `dns` خاموش، §۱۲.۱) را نشان می‌دهد؛ با
> `dns on` و TUN فعال مسیر مستقل DNS-through-pool (§۱۲) اعمال می‌شود و DNS/53
> هرگز از UDP pool استفاده نمی‌کند.
>
> در ستون‌های **pool**، `on-block` در هر محدودیت block/drop می‌کند و
> `on-fallback` همان flow را با `udp_direct_fallback` مستقیم می‌فرستد. در
> `off` کل ماتریس برای UDP غیرDNS به **direct** تبدیل می‌شود (Self همچنان
> refuse) و هیچ poolی برای UDP استفاده نمی‌شود.

- **هویت دامنه:** دامنه فقط از QUIC Initial (v1/v2/draft29) یا TLS/HTTP قابل
  بازیابی است؛ Initialهای coalesced/چندبخشی تا سقف بند ۱۱.۶ و ClientHello
  بزرگ/PQ که در همان سقف جا شود پشتیبانی می‌شوند. نوع packet در هدر بلند
  نسخه‌محور است (v2: Initial=1، 0-RTT=2، Handshake=3، Retry=0). وقتی دامنه
  موجود است، قانون domain/domain_suffix مرجع است و IP/CIDR همان flow اضافه
  اعمال نمی‌شود (همان اولویت §۱۰.۱). بدون دامنه فقط IP/CIDR معنا دارد.
- **ECH/ESNI/نسخهٔ ناشناس/Initial ناقص:** فقط IP/CIDR. Outer/cover SNI هرگز
  هویت مقصد نیست؛ QUIC override فقط برای ClientHello بدون ECH (0xfe0d) یا
  ESNI/ECH قدیمی (0xffce) مجاز است (بند ۱۱.۶). اگر هویت قابل اثبات نباشد، flow
  «Other» است؛ در targeted مستقیم می‌رود و reason آن
  `udp_ech_ip_only`/`udp_unapproved_direct` است، نه `udp_direct_fallback`. در
  all-proxy بدون نیاز به هویت از pool می‌رود؛ اگر `on-fallback` باشد و
  pool/exit نتواند، مستقیم می‌رود.
- **D11/A03:** «تأییدشده» یعنی هویتی که سیاست می‌تواند اثبات کند (دامنهٔ
  sniff‌شده یا IP/CIDR). در `on-block`، شکست pool برای flow تأییدشده direct
  نمی‌دهد (fail-closed). در `on-fallback`، D43/D44 یک استثنای صریح و
  **غیربی‌صدا** (warning/reason) برای UDP می‌دهد. در `off`، UDP از ابتدا
  proxied نیست و همهٔ UDP غیرDNS مستقیم است. TCP در هر سه حالت تابع D11 است.
- **پیامد صریح targeted:** UDP مقصد غیرتأییدشده در `on-block`/`on-fallback`
  مستقیم است (R-34)؛ در `off` همهٔ UDP مستقیم است. WebRTC و QUIC به
  IP/دامنهٔ بدون قانون از pool عبور نمی‌کنند؛ برای عبور باید قانون IP/CIDR
  اضافه شود یا mode=`all-proxy` باشد (در `on-*`).
- **pool مرده/خالی یا exit ناتوان:** در `on-block` flow UDP تأییدشده
  block/drop می‌شود؛ در `on-fallback` همان flow با `udp_direct_fallback`
  مستقیم می‌رود. استثنای opt-in `udp_failover` پیش از ارسال و فقط برای رد صریح
  capability، حداکثر یک exit دیگر را امتحان می‌کند (بند ۱۱.۴، D69)؛ اگر آن هم
  ناتوان بود fallback مستقیم بیشتر نیست، بلکه همان block/direct سیاست جاری
  اعمال می‌شود. در `off` از ابتدا direct است.
  TCP همان خانه را در هر حالت fail-closed نگه می‌دارد.
- **all-direct:** UDP مستقیم است؛ `off` همیشه direct است. تفاوت `on-*` و `off`
  در all-direct عملاً صفر است، ولی `off` مسیر engine را هم حذف می‌کند.

### ۱۱.۴ مسیر داده و lifecycle

**TUN → engine، بر اساس `udp_mode`.** کانفیگ ثابت سرویس TUN (پیاده‌شده در
R16-J-3):

1. TCP همه → `rl-tun-socks` (بدون تغییر).
2. TCP/UDP پورت 53 → `rl-tun-dns` (طبق §۱۲؛ با سوئیچ `dns` خاموش — پیش‌فرض — direct و بدون تأثیر `udp_mode`).
3. UDP غیر 53 (Self/listener/relay portها قبل از این rule → `rl-block`):
   - `off` → `rl-tun-udp-direct` (freedom، bind به interface فیزیکی)؛
   - `on-block` → `rl-tun-socks`؛ اگر engine مرده/ناسازگار → `rl-block`؛
   - `on-fallback` → `rl-tun-socks`؛ اگر engine مرده/ناسازگار → `rl-tun-udp-direct`.
4. final → `rl-block`.

سرویس TUN هیچ policy مقصدی ندارد؛ فقط enum معتبر mode را از enable/configure
می‌گیرد و مسیر ثابت UDP را انتخاب می‌کند. در `off` هیچ UDP به engine نمی‌رود.
در `on-*`، datagramها با IP مقصد به SOCKS لوپ‌بک engine می‌روند؛ sniff سرویس
TUN فقط TCP (`http,tls`) است و QUIC SNI در engine از payload استخراج می‌شود
(بند ۱۱.۶). هدر SOCKS UDP همان IP مقصد را دارد؛ دامنه در payload است، نه در
هدر. outbound `rl-tun-udp-direct` از شروع core در document حاضر است تا
`tun.configure`/engine-down فقط جدول routing را عوض کند و هیچ switchی restart
درون‌process نخواهد. `tun.configure` مجموعهٔ rule ثابت را با
`AddRule(shouldAppend=false)` جایگزین می‌کند و سپس flowهای UDP سمت TUN را زیر
۵۰۰ms flush می‌کند؛ شکست/گذشتن از بودجه rollback + `mismatch` است، نه applied
(بند ۱۱.۲).

**engine-down در `on-fallback`:** سرویس TUN زنده‌بودن **مسیر UDP** را می‌سنجد،
نه فقط TCP listener: probe شامل TCP connect به listener هدف و یک handshake
SOCKS5 UDP ASSOCIATE بدون datagram است؛ timeout ۴۰۰ms، فاصلهٔ ~۵۰۰ms و
threshold دو شکست/دو بازیابی متوالی (پیاده‌شده در J-3). probe فقط وقتی پوشش روشن
و mode ≠ `off` است اجرا می‌شود، datagram نمی‌فرستد، از registry/caps/D13
مستثناست و control connection را می‌بندد. در قطع/شکست probe، سرویس با
**Routing API هستهٔ pin‌شده (add/replace rule)** rule ثابت UDP را بین
`rl-tun-socks` و `rl-tun-udp-direct` عوض می‌کند؛ در `on-block` به `rl-block`
می‌برد تا datagramها drop و شمرده شوند. restart درون‌process، core
دوم، relay UDP مستقل یا بازنویسی route دستی مجاز نیست. پنجرهٔ switch باید
اندازه‌گیری شود (هدف ≤۲s؛ مشاهدهٔ J-3: ۶۴۳٫۷ms برای block و ۹۷۶٫۰ms برای
direct) و `tun.udp_last{route,since,switches}` و warning
`udp_direct_engine_down` ثبت شود. این یک transport fallback است، نه سیاست
مقصد؛ TCP همچنان fail-closed می‌ماند. اگر Routing API/liveness با core pin‌شده
ممکن نمی‌شد، `on-fallback` نباید عرضه می‌شد (دروازهٔ J-3، که گذشت)؛ افتادن
بی‌صدا به `on-block` یا direct دائمی مجاز نیست. در `on-block` قطع engine یعنی
`rl-block` (drop + `blocked_engine_down`)؛ در `off` مسیر از ابتدا direct است.
engine زنده ولی relay UDP ناسازگار هم یک limitation است: در `on-fallback` direct،
در `on-block` drop + `udp_blocked`/counter `blocked_capability`.

**Frontend engine.** در `off`، listener SOCKS همان `0x07` و بدون سوکت UDP
می‌دهد (A12). در `on-block`/`on-fallback`، UDP ASSOCIATE را می‌پذیرد:

- association به peer همان اتصال TCP bind می‌شود. اگر درخواست source مشخص
  داده باشد فقط همان IP/port پذیرفته می‌شود؛ اگر `0.0.0.0:0`/`[::]:0` باشد،
  اولین source port مشاهده‌شده pin می‌شود و datagram از source دیگر رد
  می‌شود. D14 همچنان یعنی هر کاربر محلی می‌تواند association خودش را بسازد
  (احراز هویت نیست).
- **reply/relay:** پاسخ UDP ASSOCIATE یک BND.ADDR/BND.PORT مشخص و loopback
  دارد و سوکت relay فقط به `127.0.0.1`/`::1` bind می‌شود؛ `0.0.0.0`/`::`
  هرگز پاسخ یا bind نمی‌شود. پورت listener SOCKS و سوکت relay در مجموعهٔ
  Self/`SelfPorts` قرار می‌گیرند تا loop نسازد.
- هر datagram: RSV/FRAG/ATYP؛ `FRAG != 0` در pilot reassemble نمی‌شود و drop
  می‌شود. مقصد با `routing.NormalizeDestination` یکسان‌سازی می‌شود، سپس
  `Router.Decide` با `PolicyVersion` جاری.
- **هویت QUIC/دامنه:** برای هر flow جدید، engine اولین datagram(ها) را تا
  سقف کوچک (۴ datagram یا ۸KiB یا ۱۰ms) بافر می‌کند تا QUIC Initial کامل شود.
  اگر SNI معتبر و بدون ECH باشد، دامنه `PolicyDestination` است؛ در غیر این
  صورت (غیرQUIC، Initial split که در سقف ۴ datagram/۸KiB/۱۰ms کامل نشود،
  ECH، نسخهٔ ناشناس) IP-only.
  `PolicyDestination` برای `Router.Decide`/registry/D13 است؛ **`DialTarget`
  همان IP datagram می‌ماند** تا edge انتخاب‌شدهٔ کلاینت حفظ شود. اگر هدر SOCKS
  خودش domain داشته باشد (کلاینت SOCKS صریح)، هر دو همان domain است.
- **flow key:** `association + normalized header destination + port`؛ برای TUN
  هدر همان IP است و دامنهٔ sniff داخل key نمی‌رود؛ برای SOCKS صریح، domain
  هدر هم key و هم policy/dial است. هر flow یک `ConnHandle` با
  `ConnKind=socks5_udp` و `Destination` (policy) داخلی registry است؛
  destination در status عمومی/state/log نمی‌رود (D21). چند IP زیر یک domain
  flowهای جدا دارند؛ مسیر pool full-cone را تضمین نمی‌کند، ولی مسیر direct
  mapping مشترک association را دارد (§۱۱.۴).
- **خطا پس از پذیرش:** پاسخ UDP ASSOCIATE یک‌بار داده می‌شود؛ بعد از آن هیچ
  reply/SOCKS code دیگری ممکن نیست. در `on-block` هر محدودیت drop + counter
  `blocked_*` + warning `udp_blocked` می‌شود؛ در `on-fallback` direct fallback
  و اگر direct/FRAG رد کرد drop. `0x07` در این مرحله ممکن نیست، چون ASSOCIATE
  قبلاً پاسخ داده. `0x07`/kind `unsupported` فقط پیش از
  پذیرش و وقتی مسیر کل UDP فعال نیست (mode=`off`، helper/engine skew، stopped)
  ساخته می‌شود.
- **direct:** برای مقصد IP غیرloopback یک سوکت unconnected مشترک per-association
  و per-family نگه داشته می‌شود (حداکثر دو سوکت: IPv4/IPv6). همهٔ flowهای direct
  همان association از همان سوکت با `WriteTo` می‌فرستند تا mapping NAT برای یک
  source socket **endpoint-independent** بماند؛ این همان چیزی است که STUN/ICE
  (WebRTC/Jitsi) لازم دارد. پاسخ از هر source، از جمله peer-reflexive که client
  هرگز به آن نفرستاده، با همان source به client برمی‌گردد؛ ولی فقط تا وقتی این
  association حداقل یک flow زندهٔ `direct` مشترک دارد. برای header دامنه در
  SOCKS صریح و مقصد loopback مسیر connected per-flow قبلی می‌ماند (loopback از
  egress bind مستثناست). resolve محلی مجاز (D15 direct) و در حالت TUN bind به
  interface فیزیکی (§۱۰.۶). مسیر direct در `off` و fallback/engine-down هم همین
  است. مسیر pool همچنان flow مجزا برای هر destination دارد؛ full-cone سمت exit
  تضمین نمی‌شود (به exit وابسته است). سوکت direct مشترکی که پیش از فعال‌شدن
  پوشش TUN ساخته شده دوباره bind نمی‌شود و تا بسته‌شدن همان association استفاده
  می‌شود (همان semantics «already-dialed sockets are unaffected» در §۱۰.۶)؛ این
  یک hop اضافه/تغییر mapping موقت است، نه policy bypass یا loop، و association
  بعدی دوباره bind می‌شود.
- **bypass egress:** همهٔ UDP egress engine — direct، سوکت relay خروجی SOCKS5
  و transportهای UDP — در حالت TUN باید به interface فیزیکی bind شوند؛
  شمارندهٔ loop در acceptance صفر می‌ماند (§۱۰.۶).
- **pool و fallback:** در `on-block`/`on-fallback` packet dial per-flow با
  همان انتخاب pool/manual pin؛ نتیجه حداکثر `ProofAccepted` است، هرگز
  `ProofConfirmed` (R-32). پس از اولین datagram failover خودکار به exit دیگر
  نیست. در `on-fallback`، اگر pool/exit/pin/payload نتواند، همان flow مستقیم
  می‌رود (`Decision.Route=direct`، reason `udp_direct_fallback`، warning)؛ در
  `on-block` drop + counter `blocked_pool`/`blocked_capability`/`blocked_payload`
  + warning `udp_blocked`. افت capability فقط با شاهد قطعی (رد صریح
  protocol/feature) در کش حافظه‌ای bounded (کلید exit+port؛ TTL ۳۰ دقیقه، حداکثر
  ۲۵۶ entry) ثبت می‌شود؛ رد صریح SOCKS5 شامل `0x02` (connection not allowed by
  ruleset — یعنی denial سیاستی هم incapability است)، `0x07` (command not
  supported) و `0x08` (address type not supported) است. کدهای `0x01`/`0x03`/
  `0x04`/`0x05`/`0x06` و timeout/شکست مبهم گذرا هستند: همان تلاش
  `exit_unreachable` می‌شود و entry نمی‌سازد. این کش persist نمی‌شود و
  health/ranking/cooldown/انتخاب **TCP** را تغییر نمی‌دهد.
- **شاهد مثبت passive (D69):** یک datagram پاسخ‌داده‌شده برای همان exit+port
  یک entry مثبت در همان کش حافظه‌ای می‌سازد؛ dial موفق یا Send موفق شاهد نیست.
  entry مثبت هرگز entry منفی زنده را پاک نمی‌کند. نمایش per-exit در `pool list`
  (`udp_capability`) و status فقط از همین شاهد و gap ثابت غیرشرطی ساخته می‌شود:
  `capable` فقط با شاهد مثبت بدون منفی؛ `incapable` فقط با شاهد منفی/گپ
  غیرشرطی؛ شاهد مختلط، منقضی یا غایب → `unknown`. هیچ port/مقصد/دامنه‌ای در
  نمایش نمی‌آید و وقتی engine در دسترس نیست مقدار `unknown` است، نه صفر/حدس.
- **failover opt-in پیش از ارسال (D69):** فقط با `udp_failover=on` و فقط وقتی
  `OpenUDPFlow` یک `*engine.UDPFlowError` با `Capability=true` برگرداند،
  `admit` پیش از هر `Send` حداکثر **یک** exit دیگر را با همان PolicyVersion و
  exclude کردن exit اول امتحان می‌کند. انتخاب exit دوم از مسیر read-only
  (`PreviewUDPExit`) است: `Selector.Current`، `switchedAt`، pin، health و
  ranking تغییر نمی‌کنند. pin دستی exclude را نادیده می‌گیرد و همان exit را
  برمی‌گرداند، پس retry لغو می‌شود. timeout/ambiguous/payload/
  sidecar-unavailable، هر Send (موفق یا ناموفق) و `migrateDirect` هرگز retry
  نمی‌سازند؛ bytes replay نمی‌شوند. exit نهایی registry می‌شود. اگر retry هم
  ناتوان بود، همان block/direct سیاست جاری اعمال می‌شود. شمارنده‌های
  `blocked_*` همان واحد **datagram** را نگه می‌دارند: یک open ردشده به‌تنهایی
  شمرده نمی‌شود و retry موفق هیچ datagram block‌شده اضافه نمی‌کند؛ در all-fail
  فقط datagramهای نهایتاً drop‌شده یک‌بار شمرده می‌شوند. شمارنده‌ها
  `failover_attempts`/`failover_success`/`failover_refused` (flow) و warning
  `udp_failover_used` هستند؛ هیچ‌کدام مقصد ندارند.
- **avoid کوتاه پس از ارسال (D77):** فقط وقتی `udp_failover=on` است، یک شکست
  **قابل‌انتساب به exit** که پس از تلاش ارسال دیده شود در فهرست recent-failure
  حافظه‌ای برای همان exit+port ثبت می‌شود (TTL ۱۵s، سقف ۲۵۶ entry، بدون
  persist). مرز دقیق: فقط `ExitUnreachable` مسیر pool **بدون** capability/counter
  و پس از `Send`؛ EOF، timeout (شامل idle reaper)، خطای local/مالفرم، refusal
  capability/payload و کلاس ambiguous هیچ entryای نمی‌سازند. یک پاسخ مثبت روی
  همان exit+port entry را پاک می‌کند. flow بعدی opted-in یک hint `Avoid` می‌گیرد
  و frontend پیش از ارسال حداکثر یک exit دیگر را مثل D69 امتحان می‌کند؛ هیچ
  datagramی replay نمی‌شود، هیچ fallback مستقیمی وجود ندارد و اگر تنها یک کاندید
  باشد همان exit با hint خاموش دوباره باز می‌شود (soft reopen). این فهرست
  capability نمایشی، health/ranking/cooldown، `state.SelectedExit` و pin دستی را
  تغییر نمی‌دهد و در restart خالی است.
- **DNS/53:** در مسیر TUN قبل از engine و در engine هم (وقتی DNS switch خاموش
  است، پیش‌فرض) مستقیم است؛ با `dns on` زیر TUN مسیر مستقل §۱۲ اعمال می‌شود و
  DNS/53 هرگز از UDP pool استفاده نمی‌کند.
- **IPv6:** dual-stack با همان قاعده؛ اگر exit IPv6 UDP نداشته باشد در
  `on-fallback`/`off` مستقیم و در `on-block` drop می‌شود؛ به IPv4 سوییچ
  نمی‌شود. IPv6 UDP از exit واقعی تا R16-J-5 آزمون‌نشده ماند و در J-5 هم نمونه
  نشد؛ J-6 ماتریس oversize محلی IPv6 (۱۴۵۳/۱۵۰۰) را پوشش داد ولی exit واقعی
  IPv6 همچنان نمونه نشده است (R-35).
- **D13:** تغییر mode/rule/manual pin/`udp_mode`، flowهای ناسازگار UDP را با
  همان sweep می‌بندد؛ `CloseReport` تعداد را می‌شمارد. تغییر `udp_mode` با
  `tun.configure` یا engine-down switch **flow table سمت TUN را هم flush
  می‌کند** (bounded زیر ۵۰۰ms، با patch J-3) و تعداد را در `flushed_flows`
  گزارش می‌دهد؛ flow قدیمی نباید روی مسیر قبلی ادامه یابد. flowهای
  `udp_direct_fallback` تا پایان عمر flow پین‌اند و sweep با reason و
  `PolicyDestination` تطبیق می‌دهد، نه فقط `Route=direct`؛ فقط یک تغییر صریح
  mode/rule/`udp_mode` که class/تصمیم را عوض کند آن‌ها را می‌بندد. بستن
  association همهٔ flowهای آن را می‌بندد؛ stop/shutdown همه را.
- **fail-closed:** در `on-block` قطع engine → UDP drop؛ در TCP همیشه. در
  `on-fallback` قطع engine → UDP direct با warning (TCP fail-closed). در `off`
  UDP از ابتدا direct است. restart سرویس TUN همان پنجرهٔ fail-open R-25 را
  دارد (با UDP دیده‌شدنی‌تر) و status/آیکن باید آن را نشان دهد. kill-switch
  دائمی خارج از دامنه است.
- **state/restart:** هیچ flow یا capability persist نمی‌شود؛ پس از restart
  `udp_mode` از config خوانده و با lease مقایسه می‌شود (بند ۱۱.۲) و flow تازه
  ساخته می‌شود. تنها بازماندهٔ مجاز، `udp_last` و `engine_down` (ring؛ هر entry:
  `since`، `until?`، `route: direct|blocked`، `count`) در lease/فایل status
  سرویس است (بدون مقصد) تا پنجرهٔ direct/blocked پس از restart دیده شود.

### ۱۱.۵ transport و exitها

| exit | UDP؟ | مسیر/قید | شاهد/وضعیت |
| --- | --- | --- | --- |
| hysteria2 (sidecar) | بله، QUIC-native | `mixed` inbound + hysteria2 outbound؛ sidecar باید UDP ASSOCIATE بدهد و در TUN با `default_interface` بیرون بماند. اگر نسخه/قابلیت UDP ندهد، flow برای UDP کنار می‌رود؛ نبود/refusal/timeout محلی sidecar entry کش نمی‌سازد؛ در `on-fallback` flow مستقیم و در `on-block` drop + counter؛ خرابی process sidecar مستقل از این، TCP را هم تحت تأثیر می‌گذارد | runtime: `dist/singbox` 1.14.4 `mixed` inbound + direct لوپ‌بک، ۲۰۲۶-۱۱-۳۰ (J-4)؛ تنها رکورد hysteria2 در snapshot J-5 cooling بود و سرور واقعی/QUIC نمونه نشد؛ R43-5 (۲۰۲۶-۱۲-۰۷) مسیر کامل محصول → sidecar → سرور hysteria2 محلی روی UDP/443 را برای IPv4/IPv6 و payload ۱۴۵۲ با datagram برگشتی در محیط ایزوله اثبات کرد؛ provider/exit واقعی نمونه نشد |
| VLESS (plain/XUDP) | بله | core پیش‌فرض برای غیر53/443 از XUDP استفاده می‌کند؛ Vision با `-udp443` برای همهٔ UDP (از جمله 443) XUDP دارد. این استثنا فقط برای UDP relay است؛ mux عمومی و TCP transport باز نمی‌شود (D24/D42؛ XHTTP از اصلاحیهٔ R43-3 در همین pilot و فقط برای رکورد flow-empty باز است؛ flow Vision روی XHTTP برای UDP gap ثابت می‌ماند) | runtime: `raw`/`tls`/`ws`/`grpc` (J-4) و `xhttp` (flow-empty) روی H2/TLS، REALITY/H2 و H3/QUIC (R43-3)، IPv4/IPv6، ۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲B؛ real-exit unproven |
| VLESS Vision | بله با `xtls-rprx-vision-udp443` | بدون این flow، UDP/443 رد می‌شود؛ importer/engine فقط flowهای خالی، `xtls-rprx-vision` و `xtls-rprx-vision-udp443` را برای VLESS می‌پذیرند و هر flow دیگر (و هر flow روی Trojan/SOCKS5/hysteria2) رد می‌شود. QUIC/443 روی exit قدیمی در `on-fallback` **direct fallback** و در `on-block` drop + counter؛ اگر direct هم نپذیرد drop (کلاینت ممکن است به TCP سقوط کند). همین flow روی XHTTP بدون شاهد برای UDP gap ثابت می‌ماند (هر دو flow Vision) | runtime: TLS + `-udp443` تا payload cap (J-4)؛ R43-5 (۲۰۲۶-۱۲-۰۷) در `unshare -rn` با uid 0 و `CAP_NET_BIND_SERVICE` سرور Vision را روی TCP/443 و echo مقصد را روی UDP/443 bind کرد و datagram ۱۴۵۲ عبور کرد (ایزوله/loopback، نه exit/provider واقعی)؛ رکورد Vision بدون flow اجرا نشد |
| Trojan | بله | per-packet روی تونل TLS؛ محدودیت 443 مثل Vision ندارد؛ XHTTP از اصلاحیهٔ R43-3 در همین pilot باز است | runtime: `raw`/`tls`/`ws`/`grpc` (J-4) و `xhttp` روی H2/TLS، REALITY/H2 و H3/QUIC (R43-3)، IPv4/IPv6؛ real-exit unproven |
| SOCKS5 exit | بله با UDP ASSOCIATE | relay باید address قابل‌دسترس بدهد؛ wildcard `0.0.0.0`/`::` با address سرور جایگزین می‌شود (hack وابسته به deployment)؛ شکست → `on-fallback` direct / `on-block` drop + counter؛ direct رد → drop | runtime: adapter/control/relay لوپ‌بک (J-4)؛ relay واقعی deployment در snapshot J-5 نبود |
| Shadowsocks (AEAD/SS2022) | بله | سوکت UDP جداگانه با AEAD هر بسته؛ streamSettings/TLS روی آن اثر ندارد و سرور باید UDP را روی همان پورت bind کند. مقصد domain هم مثل TCP به سرور می‌رسد. timeout/ICMP مبهم است (نه capability cache)؛ refusal صریح protocol/feature طبق قاعدهٔ tracked error یک entry کش می‌سازد. محدودیت‌های TCP import (AEAD/SS2022، بدون plugin) عیناً برقرارند | runtime (loopback): R43-2 با `aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/`xchacha20-poly1305` و IPv4/IPv6؛ SS2022 فقط source-inferred |
| VMess | بله | فرمان UDP روی stream؛ برای غیر53/443 از mux.cool/XUDP و برای 53/443 فرمان UDP ساده استفاده می‌شود. mux عمومی و `xudpConcurrency` لازم/فعال نمی‌شوند. timeout مبهم است؛ refusal صریح tracked طبق قاعدهٔ cache. محدودیت‌های TCP import (`alterId=0`، cipherهای مجاز، transportهای مجاز) عیناً برقرارند | runtime (loopback): R43-2 با `auto`/`aes-128-gcm`/`chacha20-poly1305` و IPv4/IPv6 برای مقصد غیر53/443؛ فرمان سادهٔ 53/443 فقط source-inferred |
| HTTP CONNECT | نه | HTTP UDP ندارد؛ مسیر TCP/A12 جدا | — |

**نمایش capability (D69، ۲۰۲۶-۱۲-۰۷).** ستون «UDP؟» یک قابلیت **طراحی/مسیر**
است، نه ادعای per-exit. `pool list` فیلد additive `udp_capability` را از شاهد
passive می‌سازد (بند ۱۱.۴): `capable` فقط اگر برای همان exit حداقل یک پاسخ
datagram دیده شده و هیچ شاهد منفی زنده نباشد؛ `incapable` فقط با رد صریح
protocol/feature یا گپ ثابت غیرشرطی؛ شاهد مختلط/منقضی/غایب یا engine غایب →
`unknown`. این مقدار port یا مقصد را افشا نمی‌کند و چون شاهد per exit+port است،
یک exit می‌تواند برای یک port capable و برای port دیگر incapable باشد؛ نمایش
تجمیعی در آن حالت `unknown` است. timeout/شکست مبهم هرگز `capable` نمی‌سازد و
هیچ probe فعالی اجرا نمی‌شود.

**ماتریس پوشش UDP (R43-11؛ ۲۰۲۶-۱۲-۰۵).** سه برچسب، با یک معنا در کل سند:
`runtime-proven` یعنی همین ترکیب با datagram برگشتی در شاهد موجود اجرا شده؛
`source-inferred` یعنی فقط سورس/مستند یا بخشی از مسیر شاهد دارد و خود ترکیب
اجرا نشده؛ `unproven` یعنی هیچ شاهد اجرایی برای آن ترکیب نیست (شامل gapهای
عمدی). ستون «loopback/local» شاهد J-4/J-6 را از «exit واقعی» جدا می‌کند. تا
R43-1b فقط سلول‌های دقیق Shadowsocks AEAD و VMess با شاهد carried ارتقا
یافته‌اند. R43-1 (۲۰۲۶-۱۲-۰۶) با سه نوع probe اجرا شد و هیچ exit واقعی عبور
UDP نداشت، ولی آن نمونه بعداً به‌عنوان شاهد provider-block باطل شد (بیلد
آزمون‌شده پاسخ‌های pool را drop می‌کرد). R43-1b (همان تاریخ، `v1.23.0`) ۱۰ exit
را با همان سه probe آزمود: فقط E08 (SS AEAD `raw`/`aes-256-gcm`) هر سه probe
را carried کرد و E10 (VMess `raw+tls`) NTP را؛ بقیه timeout یا refusal بودند.
R43-5 (۲۰۲۶-۱۲-۰۷) در محیط ایزوله اجرا شد (hysteria2/QUIC روی UDP/443 برای IPv4/IPv6 با payload ۱۴۵۲ و Vision `-udp443` روی TCP/443 با مقصد UDP/443)؛ سلول‌های exit واقعی ارتقا نیافتند و همچنان unproven‌اند.

| protocol | transport | loopback/local | exit واقعی | یادداشت |
| --- | --- | --- | --- | --- |
| VLESS (plain/XUDP) | `raw` | runtime-proven | unproven | J-4: IPv4/IPv6، ۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6)؛ J-5 فقط `ws+tls` را با ۰/۱۰ آزمود؛ R43-1 یک VLESS `raw+tls` (Vision) را با TCP carried ولی STUN/NTP timeout آزمود (این نمونه بعداً باطل شد)؛ R43-1b `raw+tls` Vision را با TCP carried، STUN/NTP timeout و UDP/443 refusal آزمود |
| VLESS | `tls` | runtime-proven | unproven | همان matrix، transport جدا |
| VLESS | `ws` | runtime-proven | unproven | همان matrix، transport جدا |
| VLESS | `grpc` | runtime-proven | unproven | همان matrix، transport جدا |
| VLESS | `ws+tls` / `grpc+tls` | unproven | unproven | ترکیب transport+TLS در J-4 جدا اجرا نشد؛ J-5 با `ws+tls` هیچ datagram برنگرداند (timeout مبهم، نه اثبات موفقیت)؛ نمونهٔ R43-1 بعداً باطل شد؛ R43-1b سه VLESS `ws+tls` را با TCP carried و timeout آزمود |
| VLESS | `xhttp` (H2/TLS، REALITY/H2، H3/QUIC؛ فقط flow-empty) | runtime-proven | unproven | R43-3: packet-up/stream-up/stream-one روی H2 TLS، stream-one/stream-up روی REALITY، و هر سه mode روی H3 با ALPN دقیق `["h3"]`؛ IPv4/IPv6 و ۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲B با datagram برگشتی؛ over-cap drop شمارش شد؛ XHTTP بدون TLS (H1) فقط source-inferred است؛ flow Vision روی XHTTP برای UDP gap ثابت است (هیچ سلولی اجرا نشد) |
| VLESS Vision (بدون flow) | `tls`/443 | unproven | unproven | gap مستند |
| VLESS Vision | `xtls-rprx-vision-udp443` روی `tls` | runtime-proven | unproven | loopback TLS با flow=`udp443` به مقصد غیر۴۴۳ XUDP را با datagram برگشتی اثبات کرد (پذیرش flow/XUDP)؛ R43-5 همین flow را با مقصد و بایند واقعی UDP/443 روی loopback اجرا کرد و payload ۱۴۵۲ برگشت؛ exit واقعی همچنان unproven است |
| VLESS Vision (پورت واقعی UDP/443) | bind ممتاز ۴۴۳ | runtime-proven (ایزوله/loopback) | unproven | R43-5 داخل `unshare -rn` (uid 0، `CAP_NET_BIND_SERVICE`) سرور Vision را روی TCP/443 و echo مقصد را روی UDP/443 bind کرد و datagram ۱۴۵۲ عبور کرد؛ این شاهد ایزوله است، نه exit/provider واقعی |
| Trojan | `raw` | runtime-proven | unproven | J-4: IPv4/IPv6، payload cap؛ J-5 و R43-1 فقط `ws+tls` را نمونه کردند |
| Trojan | `tls` | runtime-proven | unproven | همان matrix، transport جدا |
| Trojan | `ws` | runtime-proven | unproven | همان matrix، transport جدا |
| Trojan | `grpc` | runtime-proven | unproven | همان matrix، transport جدا |
| Trojan | `ws+tls` / `grpc+tls` | unproven | unproven | ترکیب در loopback جدا اجرا نشد؛ J-5 `ws+tls` را روی exit واقعی با ۰ عبور UDP آزمود و TCP carried بود؛ نمونهٔ R43-1 بعداً باطل شد؛ R43-1b سه exit `ws+tls` را با TCP carried و STUN/NTP/QUIC timeout آزمود |
| Trojan | `xhttp` (H2/TLS، REALITY/H2، H3/QUIC) | runtime-proven | unproven | R43-3: همان ماتریس VLESS برای Trojan (packet روی stream)؛ IPv4/IPv6 و payload cap؛ H3 با ALPN دقیق `["h3"]`؛ XHTTP بدون TLS (H1) فقط source-inferred است |
| hysteria2 (sidecar `mixed`→direct) | `mixed` inbound → direct (SOCKS5 UDP) | runtime-proven | unproven | J-6 `TestHysteria2UDPRealSidecarBinary` با باینری pinشدهٔ sing-box 1.14.4 روی loopback؛ عبور از QUIC/hysteria2 server در این آزمون نیست؛ تنها رکورد deployment در J-5، R43-1 و R43-1b cooling بود؛ R43-5 (۲۰۲۶-۱۲-۰۷) مسیر کامل محصول → sidecar → سرور hysteria2 محلی روی UDP/443 را برای IPv4/IPv6 و payload ۱۴۵۲ با datagram برگشتی اثبات کرد؛ عبور از exit/provider واقعی همچنان آزمون‌نشده است |
| hysteria2 (سرور QUIC) | QUIC | runtime-proven | unproven | J-4: server/کلاینت hysteria2 محلی روی loopback datagram برگرداند (`r16j-udp-2026-11-27/results/01-exit-matrix.txt`)؛ تنها رکورد deployment در J-5، R43-1 و R43-1b cooling بود و نمونه نشد؛ R43-5 (۲۰۲۶-۱۲-۰۷) سرور محلی را روی UDP/443 ممتاز bind کرد، IPv4/IPv6 و payload ۱۴۵۲ را با QUIC (Initial/long-header نسخهٔ 1) دید و کنترل server-down بدون fallback مستقیم گرفت؛ provider واقعی نمونه نشد |
| SOCKS5 exit | UDP ASSOCIATE (loopback relay) | runtime-proven | unproven | IPv4/IPv6/domain و payload cap روی loopback؛ relay واقعی deployment در snapshot J-5، R43-1 و R43-1b نبود |
| SOCKS5 exit | UDP ASSOCIATE (deployment واقعی) | unproven | unproven | در J-5، R43-1 و R43-1b هیچ exit نوع SOCKS5 نمونه نشد |
| Shadowsocks (AEAD) | سوکت UDP جداگانه | runtime-proven | runtime-proven روی مسیر SOCKS5 UDP (یک exit، `raw`/none، `aes-256-gcm`: STUN/NTP/QUIC H3؛ `chacha20-poly1305` در exit دیگر carried نشد؛ بقیهٔ متدها نمونه نشدند) | R43-2: `aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/`xchacha20-poly1305` روی IPv4/IPv6 و ۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6) با datagram برگشتی؛ over-cap ۱۴۷۳/۱۴۵۳ در engine drop شد. R43-1b: E08 سه probe را carried کرد؛ E09 (`chacha20-poly1305`) timeout شد |
| Shadowsocks (SS2022) | سوکت UDP جداگانه | source-inferred | unproven | همان مسیر AEAD؛ key/طول در import بررسی می‌شود ولی روش SS2022 در R43-2 runtime آزموده نشد |
| VMess | فرمان UDP با mux.cool/XUDP (مقصد غیر53/443) | runtime-proven | runtime-proven روی مسیر SOCKS5 UDP (یک exit، `raw+tls`، فقط NTP/123؛ STUN/QUIC timeout) | R43-2: `auto`/`aes-128-gcm`/`chacha20-poly1305` روی IPv4/IPv6 و همان payloadها؛ mux عمومی فعال نمی‌شود. R43-1b: E10 فقط NTP را carried کرد |
| VMess | فرمان UDP ساده (مقصد 53/443) | source-inferred | unproven | انتخاب این فرمان در سورس pin‌شده دیده شده، ولی مقصد ممتاز 53/443 در loopback bind نشد؛ 443 روی exit واقعی (E10 QUIC) timeout داد و 53 نمونه نشد |
| HTTP CONNECT | — | — | — | HTTP UDP ندارد؛ مسیر TCP/A12 جداست |

**جای دقیق شاهدها:** سلول‌های loopback برای transportهای VLESS/Trojan و Vision آزمون‌های R16-J-4 در
`internal/engine/udp_core_test.go` (`TestUDPTransportMatrix` و `TestUDPVisionUDP443Fixture`)
هستند که transcript اجرای دوبارهٔ J-6 در
`spike/tun/evidence/r16j6-2026-11-30/03-engine-udp-transport.txt` است؛ hysteria2 از
`mixed` و SOCKS5 نیز در همان transcript (`TestHysteria2UDPRealSidecarBinary` و آزمون‌های
`TestSocks5UDPExit*`) و در `spike/tun/evidence/r16j-udp-2026-11-27/results/01-exit-matrix.txt`
(`hysteria2_udp`، `socks5_exit_udp`) شاهد دارند. **R43-3 (۲۰۲۶-۱۲-۰۷):** سلول‌های
XHTTP در `internal/engine/udp_xhttp_test.go` (`TestUDPXHTTPTransportMatrix`) و
`internal/acceptance/r43_3_udp_test.go` (`TestXHTTPUDPThroughPinnedCore`) اجرا
شدند؛ config بدون mux/XUDP در `internal/engine/config_flow_test.go`
(`TestXHTTPOutboundHasNoMuxOrXUDP`) پین شده است. ALPN دقیق `["h3"]` را
هسته/config اعمال می‌کند، نه validation محصول؛ رکورد واردشدهٔ XHTTP با ALPN
چندعضوی H2 را انتخاب می‌کند و H3-proven نیست. ترکیب flow Vision با XHTTP هم
بدون سلول، برای UDP gap ثابت می‌ماند و در `TestUDPVisionXHTTPIsCapabilityGap`
پین شده است. H3 با Go TLS اجرا می‌شود، پس `fp`/uTLS روی آن اعمال نمی‌شود؛ pin
گواهی/نام معتبر همچنان معتبر است. رفتار HOL/MTU/latency روی H3 اندازه‌گیری نشد
و این سلول‌ها فقط loopback هستند، نه exit واقعی.

**R43-5 (۲۰۲۶-۱۲-۰۷، ایزوله/loopback):** برای hysteria2، محصول با `all-proxy`/`udp_mode=on-block` روی `unshare -rn` اجرا شد؛ دو exit محلی IPv4/IPv6 import و pin شدند و یک datagram ۱۴۵۲ بایتی از SOCKS5 UDP ASSOCIATE تا سرور hysteria2 روی UDP/443 و echo محلی رفت و byte-identical برگشت. AF_PACKET ۱۴ QUIC Initial و ۲۲ long-header نسخهٔ `00000001` را دید. برای Vision، سرور Xray محلی روی TCP/443 و echo مقصد UDP/443 با flow `xtls-rprx-vision-udp443` همان payload را عبور داد؛ رکورد بدون flow اجرا نشد. توقف سرور در هر دو مسیر با timeout و بدون echo جدید کنترل شد. این شاهد ایزوله است و هیچ سلول real-exit، TUN، IPv6 عمومی یا QUIC عمومی را ارتقا نمی‌دهد. شاهد: `spike/tun/R43-5-HYSTERIA2-443.md` و `spike/tun/evidence/r43-5-2026-12-07/`.

- **Shadowsocks و VMess (اصلاحیهٔ ۲۰۲۶-۱۲-۰۶، R43-2):** D58 با مجوز صریح کاربر
  («keep maximum coverage») به‌صورت محدود اصلاح شد و UDP آن‌ها فعال است. SS روی
  سوکت UDP جداگانه با AEAD هر بسته کار می‌کند و VMess فرمان UDP را روی stream
  می‌فرستد (غیر53/443 با mux.cool/XUDP، 53/443 ساده)؛ R43-2 هیچ mux عمومی،
  `xudpConcurrency` یا XHTTP باز نکرد (XHTTP در اصلاحیهٔ جداگانهٔ R43-3 و فقط
  برای VLESS/Trojan باز شد). محدودیت‌های TCP import (AEAD/SS2022،
  بدون plugin، `alterId=0` و cipherهای مجاز) دست‌نخورده‌اند. یک سرور واقعی با
  UDP خاموش معمولاً timeout/ICMP مبهم می‌دهد؛ در `on-block` این حالت
  `blocked_pool`/drop است و entry کش نمی‌سازد و در `on-fallback` direct می‌شود.
  فقط refusal صریح protocol/feature طبق قاعدهٔ tracked error
  `blocked_capability` + cache می‌سازد. موفقیت TCP شاهد UDP نیست. `R43-1b` روی
  **مسیر SOCKS5 UDP ASSOCIATE** فقط
  سلول‌های exact SS AEAD (STUN/NTP/QUIC) و VMess (NTP) را ارتقا داد؛ **مسیر TUN
  تا exit واقعی ارتقا نیافت** و بقیهٔ
  سلول‌های real-exit همچنان unproven‌اند. J-5 (۰/۱۰، پیش از `6c03aad`) تنها
  نمونهٔ منفی معتبر است. نمونهٔ R43-1 شاهد provider-block نیست: بیلد v1.21.2 شامل `6c03aad` بود و
  reader پاسخ pool در frontend شروع نمی‌شد، پس پاسخ‌های pool پیش از رسیدن به
  کلاینت drop می‌شدند؛ این نقص relay در همین batch اصلاح شد.
- **IPv6 در exit واقعی:** فقط loopback IPv6 (J-4) شاهد دارد؛ IPv6 از exit واقعی
  در J-5، R43-1 و R43-1b نمونه نشد (هیچ‌کدام رکورد usable با آدرس IPv6 نداشتند)
  و در ستون exit واقعی unproven می‌ماند.

- **دامنهٔ «حداکثری»:** پروتکل‌های pool که مسیر UDP دارند — VLESS، Trojan،
  SOCKS5، Hysteria2، Shadowsocks (AEAD) و VMess — و stream transportهای
  `raw`/`tls`/`ws`/`grpc` در matrix J-4 **runtime-اثبات** شدند؛ SS/VMess در R43-2
  روی loopback **runtime-اثبات** شدند؛ `xhttp` در R43-3 روی H2/TLS، REALITY/H2 و
  H3/QUIC با IPv4/IPv6 و payload cap **runtime-اثبات** شد (real-exit آن unproven
  است)؛ SS2022 فقط source-inferred است و HTTP خارج از پشتیبانی است. در همین matrix فقط هر transport به‌تنهایی روی loopback
  آزموده شد و ترکیب `ws`/`grpc` با TLS جداگانه اجرا نشد؛ J-5 `ws+tls` را روی
  exitهای واقعی آزمود و هیچ datagram برنگشت، پس real-exit `ws+tls` اثبات‌نشده
  می‌ماند؛ R43-1b سه Trojan و سه VLESS `ws+tls` را با timeout آزمود. تنها
  real-exit carriedهای R43-1b SS AEAD `raw`/`aes-256-gcm` (STUN/NTP/QUIC) و
  VMess `raw+tls` (NTP) هستند و به `ws+tls` یا بقیهٔ پروتکل‌ها تعمیم نمی‌یابند.
  هر ترکیبی که
  server/transport UDP را حمل نکند یک **capability gap مستند** است: در
  `on-fallback` برای flow تأییدشده direct fallback با `udp_direct_fallback` و در
  `on-block` drop + counter `blocked_capability`؛ اگر خود direct/transport هم
  نپذیرد drop + شمارنده؛ هیچ ادعای پوشش pool نمی‌شود. محدودیت‌های اجتناب‌ناپذیر
  (ECH/Initial ناقص، نبود proof مقصد، capability هر exit) در R-32/R-33/R-35
  ثبت‌اند.
- انتخاب exit همان انتخاب pool/manual pin است؛ ranking جداگانهٔ UDP در pilot
  وجود ندارد و hysteria2 اجباری/ترجیحی نیست (فقط برای پوشش اضافه شده است).
  exit ناتوان برای UDP فقط از مسیر UDP کنار گذاشته می‌شود؛ **به‌جز** یک retry
  opt-in پیش از ارسال با `udp_failover` (D69، بند ۱۱.۴) به exit دیگر
  failover نمی‌شود؛ در `on-fallback` همان flow direct و در `on-block` drop
  می‌شود؛ اگر direct رد کند drop.
- XUDP/mux **فقط** در همین مسیر UDP و فقط با `on-block`/`on-fallback` مجاز است؛
  این استثنای محدود D42 است و mux عمومی، h3 خارج از XHTTP و ECH را باز نمی‌کند؛ R43-3
  (اصلاحیهٔ ۲۰۲۶-۱۲-۰۷) فقط gap ثابت UDP روی XHTTP را برای رکوردهای flow-empty
  VLESS/Trojan برداشت (flow Vision روی XHTTP gap می‌ماند؛ R-37؛ REALITY مسیر TCP
  جداست). انتخاب H3 برای TCP از قبل از ALPN رکورد پیروی می‌کرد و فقط ALPN دقیق
  `["h3"]` به H3 می‌رود؛ این قاعدهٔ هسته/config است نه validation محصول، و ALPN
  چندعضوی H2 می‌شود. این batch آن را تغییر نداد، و پذیرش loopback هر دو TCP و UDP
  را روی H3 عبور داد. استثنا در import/engine باید قابل‌مشاهده و مستند باشد، نه بی‌صدا.
- **نمونهٔ واقعی pool (مجاز D42):** حداکثر ۱۰ exit، حداکثر ۳ datagram ساختگی
  (مثلاً STUN binding) به ازای هر exit، timeout ۲ ثانیه، هم‌زمانی ۲، data-dir و
  port اختصاصی، بدون مقصد خصوصی/داخلی و بدون credential/link در evidence.
  نتیجه فقط per-protocol success/failure/latency و ID exit را ثبت می‌کند؛
  server/credential/link ثبت نمی‌شود. این نمونه در R16-J-5 اجرا شد، نه در
  R16-J-1. **نتیجهٔ J-5 (۲۰۲۶-۱۱-۳۰):** ۱۰ exit (۸ Trojan/۲ VLESS، `ws+tls`) و
  ۳۰ datagram STUN در `all-proxy` با pin دستی و `on-block`؛ هیچ datagram برنگشت
  (۳۰/۳۰ timeout مبهم، بدون شمارنده و بدون warning مسیر pool). کنترل direct در
  targeted عبور کرد. snapshot فقط یک source قابل‌استفاده داشت و hysteria2 آن
  cooling بود؛ پس شاهد «عبور واقعی از exit» به‌دست نیامد. R16-J-6 این محدودیت را
  صریح نگه داشت و A18 را با همین limit (نه با ادعای real-exit) پذیرفت؛ برای
  نمونهٔ بیشتر پنجرهٔ مجاز D42 تازه لازم است. جزئیات/محدودیت‌ها:
  `spike/tun/R16-J-5-REAL-POOL.md`.
  **اصلاح محدود D42 و نتیجهٔ R43-1 (۲۰۲۶-۱۲-۰۶):** کاربر همان پنجره را با سه نوع
  probe تأیید کرد: STUN binding، یک QUIC Initial/handshake واقعی به H3 عمومی، و
  یک UDP echo/echo-like غیر53، به‌همراه کنترل same-datagram direct و یک TCP به
  ازای هر exit (≤۱۰ exit، ۲s، هم‌زمانی ≤۲). سقف اصلی همان اصلاح «≤۳ datagram به
  ازای هر exit» بود؛ یک handshake واقعی QUIC چند datagram می‌فرستد، و کاربر
  **۲۰۲۶-۱۲-۰۶ پس از اجرا** این انحراف را پذیرفت: سقف اکنون «≤۳ probe attempt به
  ازای هر exit» است و یک handshake QUIC می‌تواند چند datagram بفرستد (E09: ۸
  datagram؛ تعداد بقیهٔ handshakeها ثبت نشد). قانون نمونهٔ «≤۳ datagram ساختگی»
  در همین بند بدون تغییر می‌ماند؛ این یک استثنای محدود همان نمونه بود. ۱۰ exit
  (۷ Trojan `ws+tls`، ۲ VLESS `ws+tls`، ۱ VLESS `raw+tls` Vision) با pin دستی در
  `all-proxy`: TCP روی هر ۱۰ عبور کرد؛ STUN ۰/۱۰ و NTP ۰/۱۰ عبور کرد (timeout
  مبهم، بدون شمارنده)؛ QUIC ۰/۱۰ عبور کرد (۹ timeout مبهم و ۱ refusal با
  `blocked_capability` که همان gap مستند Vision/443 است). کنترل direct همان
  STUN/NTP را عبور داد؛ QUIC direct به‌دلیل عبورنکردن UDP/443 روی مسیر direct
  مبهم ماند و probe با handshake لوپ‌بک معتبر شد. **اصلاح ۲۰۲۶-۱۲-۰۶ (پس از
  بازبینی):** این نمونه شاهد provider-block یا «نبود عیب مسیر محصول» نیست: بیلد
  آزمون‌شده v1.21.2 (`28f8e94`) شامل `6c03aad` است و آن commit reader پاسخ pool
  در frontend را برای مسیر pool شروع نمی‌کرد؛ پس پاسخ‌های pool پیش از کلاینت
  drop می‌شدند و timeoutها را نمی‌توان به provider/exit نسبت داد. نقص relay در
  R43-2 اصلاح شد. در مقابل، J-5 (۲۰۲۶-۱۱-۳۰، پیش از `6c03aad`) به‌عنوان نمونهٔ
  منفی جدا معتبر می‌ماند. جزئیات: `spike/tun/R43-1-REAL-POOL.md` و
  `spike/tun/evidence/r43-1-2026-12-06/`.
  **R43-1b (۲۰۲۶-۱۲-۰۶، بیلد منتشرشدهٔ `v1.23.0`، commit `47df063`):** با
  همان مجوز/سقف (≤۱۰ exit، ≤۳ probe attempt، ۲s، هم‌زمانی ≤۲، یک TCP و کنترل
  same-datagram direct) روی کپی read-only pool و **مسیر SOCKS5 UDP ASSOCIATE**
  (`tun_enabled=false`) اجرا شد. ۱۰ exit: ۳ Trojan
  `ws+tls`، ۳ VLESS `ws+tls`، ۱ VLESS `raw+tls` Vision، ۲ SS AEAD `raw`
  (`aes-256-gcm`/`chacha20-poly1305`) و ۱ VMess `raw+tls`؛ همه IPv4. TCP control
  ۱۰/۱۰ (فقط SOCKS5 CONNECT reply؛ remote reachability مستقل اثبات نشد). STUN فقط E08 (SS AEAD) carried (۳۰۵ms)؛ NTP در E08 (۲۷۶ms) و E10
  (VMess، ۱۹۵۳ms) carried؛ QUIC فقط E08 carried (۳۳۶ms، ۹ datagram؛ بقیه ۸
  datagram و timeout/refusal). E07 (Vision بدون `-udp443`) فقط UDP/443 را با
  `blocked_capability` (delta ۸) رد کرد؛ بقیه timeout مبهم و بدون شمارندهٔ
  pool/payload/fallback؛ NTP E07 به ۵۰۴۵ms رسید (deadline پیش از resolve نام
  شروع شد و کار پیش از send، بدون زمان‌گیری جدا، آن را مصرف کرد) و خارج از deadline مجاز ثبت شد. کنترل direct همان TCP/STUN/NTP را carried کرد و QUIC
  direct روی این host timeout شد (۸ datagram)، پس carried شدن QUIC از E08 مسیر
  exit را نشان می‌دهد نه direct. هیچ عیب مسیر محصول دیده نشد؛ تفاوت E08/E09
  (SS با متد و سرور متفاوت) با فیلتر سمت exit/provider سازگار است، ولی چون
  متدها هم متفاوت‌اند عامل متد‌محور با این نمونه منتفی نیست. **اثبات‌شده (فقط همین
  محدوده، مسیر SOCKS5 UDP):** عبور UDP از یک exit واقعی SS AEAD (`raw`/`aes-256-gcm`:
  STUN/NTP/QUIC) و NTP از یک exit واقعی VMess (`raw+tls`). **اثبات‌نشده:**
  مسیر TUN تا exit واقعی، Trojan/VLESS، SS2022، hysteria2 (cooling)، SOCKS5، REALITY (cooling)، XHTTP،
  IPv6 (بدون رکورد usable)، VMess STUN/QUIC و فرمان سادهٔ 53/443. جزئیات/ایزوله/
  پاک‌سازی: `spike/tun/R43-1b-REAL-POOL-2026-12-06.md` و
  `spike/tun/evidence/r43-1b-2026-12-06/`.

### ۱۱.۶ sniff، QUIC و تأخیر ۲۰۰ms

- **sniff در engine، نه TUN (پیاده‌شده در R16-J-3).** سرویس TUN فقط TCP را با
  `http,tls` sniff می‌کند و UDP را بدون sniff/انتظار به SOCKS می‌دهد؛ patch
  dispatcher در `patches/xray-core/<version>/` مسیر UDP را از sniff کنار
  می‌گذارد و TCP را دست‌نخورده می‌گذارد. acceptance <۱۰ms است و در اجرای J-3
  میانهٔ اولین datagram غیرQUIC ۰٫۷۲ms و DNS/53 ۰٫۵۶۹ms اندازه‌گیری شد. engine
  روی payload اولین datagram(های) هر flow جدید QUIC Initial (v1/v2/draft29) را
  sniff می‌کند (بند ۱۱.۴) و دامنه را فقط به‌عنوان هویت سیاست در حافظه نگه
  می‌دارد (D21).
  این کار وابستگی به `destOverride: quic` یا بازنویسی per-packet در TUN را
  حذف می‌کند؛ منبع pin‌شده در `proxy/tun/udp_fullcone.go` هر packet را با IP
  نگه می‌دارد، **UDP ASSOCIATE request** در `proxy/socks/client.go` مقدار
  `0.0.0.0:0` دارد و **هر datagram** در هدر SOCKS UDP همان IP را حمل می‌کند
  (`proxy/socks/protocol.go`). هیچ‌کدام دامنهٔ sniff‌شده را حمل نمی‌کنند، پس
  دامنه باید در engine از payload استخراج شود.
- **ECH guard الزامی است:** دامنهٔ QUIC فقط وقتی هویت است که ClientHello کامل،
  بدون ECH (0xfe0d) و بدون ESNI/ECH قدیمی (0xffce) و با SNI معتبر باشد؛ در
  غیر این صورت flow IP-only است. استفاده از outer/cover SNI به‌عنوان هویت
  مقصد ممنوع است (R-33). این guard یک دروازهٔ
  فنی R16-J-2/J-3 بود و در هر دو گذشت؛ اگر با core pin‌شده ممکن نمی‌شد، QUIC
  domain policy محدود/بلاک می‌شد، نه اینکه بی‌صدا outer SNI استفاده شود.
- **Initial ناقص/split:** engine تا ۴ datagram یا ۸KiB یا ۱۰ms صبر می‌کند تا
  Initial کامل شود؛ Initialهای coalesced (Initial+Initial یا Initial+0-RTT)،
  بسته‌های غیرInitial با Length skip می‌شوند و CRYPTOهای تکراری/هم‌پوشان/
  خارج‌از‌ترتیب دوباره‌سازی می‌شوند. نوع packet هدر بلند نسخه‌محور است
  (v1/draft29: Initial=0، 0-RTT=1، Handshake=2، Retry=3؛ v2: Initial=1،
  0-RTT=2، Handshake=3، Retry=0). ClientHello بزرگ/PQ تا همان سقف ۴ datagram
  و ۸KiB (شمارش کل datagram شامل هدر/پدینگ) پشتیبانی می‌شود؛ طول اعلام‌شدهٔ
  بیش از ۸KiB و ورودی خراب/غیرممکن همان لحظه IP-only می‌شود، ولی ClientHello
  که به بیش از ۴ datagram نیاز دارد در سقف datagram چهارم (یا ۸KiB) IP-only
  تصمیم می‌گیرد؛ در هیچ حالت انتظار ۲۰۰ms یا حدس از outer SNI نیست.
  README/limits این رفتار و پیامد آن را برای flow تأییدشدهٔ domain-only مستند
  می‌کند.
- **تأخیر sniff (رفع‌شده در J-3):** مسیر قبلی TUN برای هر UDP غیرQUIC تا deadline
  حافظه (≈۲۰۰ms) منتظر می‌ماند (اندازه‌گیری ۲۰۳–۲۰۵ms در برابر ۱.۵–۳.۱ms بدون
  sniff) و DNS مستقیم را هم تحت تأثیر می‌گذاشت. patch J-3 sniff UDP را در
  dispatcher رد می‌کند، پس اولین datagram غیرQUIC و DNS بدون انتظار عبور
  می‌کند؛ acceptance (<۱۰ms، sniff TCP/TLS/HTTP بدون رگرسیون، و دامنه‌دادن
  engine برای QUIC Initial) در اجرای J-3 گذشت. اگر این رفع ممکن نمی‌شد، pilot
  بلاک یا با تأخیر پذیرفته‌شدهٔ صریح محدود می‌شد؛ پذیرش بی‌صدا ممنوع است
  (R-37). این رفع به R16-I هم سود می‌دهد ولی DNS-through-pool را فعال نمی‌کند.
- sniff فقط metadata flow است؛ هیچ دامنه/مقصدی persist یا در status/tray
  نمایش داده نمی‌شود. TUN هیچ knob یا policy برای UDP sniff ندارد.

### ۱۱.۷ D21، امنیت و سوءاستفادهٔ محلی

- D21 بدون تغییر: هیچ مقصد/دامنه/flow در log، state، backup، notification،
  label tray یا helper log نوشته نمی‌شود. جدول flow و کش capability فقط در
  حافظه، کران‌دار و منقضی‌شونده‌اند؛ در status فقط شمارنده/مسیر کلی می‌آید.
  خطاهای UDP مسیر VLESS/Trojan/SOCKS/sidecar هم مثل TCP باید redact شوند؛
  هیچ متن مقصددار از core/frontend به log/status نرسد (canary منفی).
- handler پیش‌فرض UDP کتابخانهٔ SOCKS استفاده نمی‌شود: سوکت واقعی باز می‌کند و
  خطاهایش مقصد را لاگ می‌کند. relay کنترل‌شده با خطاهای redacted و همان قواعد
  registry/policy پیاده می‌شود.
- listener همچنان فقط loopback و بدون احراز هویت است (D14)؛ association به
  peer TCP و source اعلام‌شده bind می‌شود تا datagram جعلی/relay باز نباشد.
  هر کاربر محلی می‌تواند association خودش را بسازد، مثل TCP؛ این احراز هویت
  نیست و ادعا نمی‌شود.
- هیچ MITM، root CA، کاهش TLS، تغییر DNS سیستم، firewall/NAT، LAN listener،
  engine با root یا rule/pool مستقل در سرویس TUN مجاز نیست. sidecar log
  خاموش و core TUN در `logLevel/access/error=none` می‌ماند.
- پورت 53 هرگز به pool UDP نمی‌رود و سوئیچ `udp_mode` آن را نمی‌گیرد (مسیر
  مستقل DNS-through-pool در §۱۲ جداست)؛ DoH/DoT روی TCP مسیر عادی TCP را دارند.

### ۱۱.۸ منابع، سقف‌ها و عملیات

- سقف‌های pilot (پیش‌فرض، تغییرشان قرارداد/شاهد جدید می‌خواهد): سقف payload
  مسیر pool ۱۴۷۲ بایت IPv4 / ۱۴۵۲ بایت IPv6 (MTU 1500)؛ بزرگ‌تر → در
  `on-fallback` **تلاش direct** با سقف MTU مسیر direct، در `on-block` drop +
  counter `blocked_payload`؛ اگر direct هم رد کند (مثلاً EMSGSIZE) drop +
  شمارنده. صف هر flow ۶۴ datagram، حداکثر ۲۰۴۸ flow global، ۲۵۶ flow
  به ازای هر association، ۵۱۲ association به ازای هر TCP peer (بدون سقف per-IP
  که مسیر TUN را throttle کند)، idle ۱۲۰ ثانیه، کش capability ۲۵۶ entry/۳۰
  دقیقه (کلید exit+port؛ فقط شاهد قطعی capability). overflow با drop و
  شمارندهٔ بدون مقصد مدیریت می‌شود. سوکت direct مشترک (§۱۱.۴) حداکثر دو عدد
  per-association (IPv4/IPv6) است و با بسته‌شدن association بسته می‌شود؛
  تعدادش از سقف associationها و peerها بیشتر نمی‌شود و پاسخ‌های peer-reflexive
  سقف/شمارندهٔ جدا ندارند.
- **سمت TUN کران‌دار شد (R16-J-3):** stack pin‌شده map منبع‌محور بدون سقف global،
  queue ۱۰۲۴/flow و idle ۳۰۰s داشت که `IdleTimeout` آن خوانده نمی‌شد
  (`udp_fullcone.go`، `handler.go`). patch overlay سقف ۱۰۲۴ flow، queue ۶۴ و
  idle ۱۲۰s (با reaper و آزادکردن bufferهای صف) را اعمال می‌کند؛ dropهای
  cap/queue در `dropped_caps` شمرده می‌شوند. flood و many-destination (۲۸۸ مقصد زیر یک
association) در J-6
  آزموده شدند (`TestUDPManySourceFloodIsBoundedAndReleases`: ۲۸۸ مقصد →
  سقف ۲۵۶ flow per association، overflow شمرده و پس از sweep آزاد شد) و درحالیکه
  sampler RSS وجود ندارد، سقف bounded + بازگشت goroutine شاهد leak است.
- سقف‌ها کراندار و قابل‌آزمون‌اند؛ soak (flood، many-source-port (gated J-3) و many-destination (J-6)، حافظه،
  expiry، mode switch، restart سرویس/engine) در A18/R16-J-6 اجرا شد (R-36).
- سوئیچ host-wide است؛ per-app/per-UID خارج از دامنه. یک برنامهٔ محلی می‌تواند
  سهم بقیه را مصرف کند؛ این محدودیت در docs/status مستند است. multicast/broadcast
  نیز طبق ClassLocal مستقیم است، ولی انتخاب interface/join و mDNS در این pilot
  تضمین نمی‌شود (همان محدودیت R-28/R-36).
- status هیچ flow/destination نشان نمی‌دهد؛ `connections` فقط شمارنده است و
  flowهای `socks5_udp` را در `connections.open` می‌شمارد؛ `proofs` فقط TCP
  است. `udp_mode` و `tun.udp` وضعیت کلی‌اند.

### ۱۱.۹ نگاشت پذیرش A18

| # | check حداقلی |
| --- | --- |
| 1 | پیش‌فرض `on-block`: UDP ASSOCIATE پذیرفته می‌شود؛ engine-down هم drop + `blocked_engine_down` + `tun_udp_blocked` می‌دهد؛ targeted تأییدشده→pool و غیرتأییدشده→direct؛ هر محدودیت pool/exit/pin/payload→block/drop + counter `blocked_*` + warning `udp_blocked` (نه timeout بی‌صدا)؛ A12/A17 برای همین حالت بازنگری‌شده |
| 2 | `off`: TUN همهٔ UDP غیرDNS (تأییدشده و غیرتأییدشده) را مستقیم می‌فرستد؛ SOCKS UDP `0x07` بدون سوکت؛ warning `udp_direct`؛ هیچ pool/engine UDP؛ `tun.udp=direct` |
| 3 | `on-block` targeted: دامنهٔ تأییدشده با QUIC sniff → pool و exit همان IP datagram را می‌گیرد (بدون resolve دوباره)؛ IP/CIDR تأییدشده → pool؛ غیرتأییدشده → direct؛ local/LAN → direct؛ Self refuse؛ DNS/53 مستقیم (سوئیچ `dns` خاموش؛ پیش‌فرض) |
| 4 | `on-fallback` targeted: مثل ۳، ولی pool/exit/pin/payload → direct fallback با `udp_direct_fallback`/reason؛ Class Other/ECH reason جدا؛ TCP تأییدشده در همان سناریو fail-closed |
| 5 | ECH/نسخهٔ ناشناس/Initial split که در سقف ۴ datagram/۸KiB/۱۰ms کامل نشود: فقط IP/CIDR (Initial split کامل‌شده در همان سقف دامنه می‌دهد)؛ در targeted بدون قانون IP → direct/`udp_ech_ip_only`؛ outer SNI استفاده نمی‌شود |
| 6 | all-proxy: `on-block` pool و محدودیت→block، `on-fallback` pool و محدودیت→direct، `off` همه direct؛ local/LAN direct؛ all-direct direct؛ stopped بدون پوشش |
| 7 | pool خالی/مرده/pin ناتوان: `on-block` block/drop + `blocked_pool`؛ `on-fallback` direct fallback؛ `off` direct؛ timeout مبهم → بدون entry capability/Healthy؛ TCP تأییدشده همچنان fail-closed |
| 8 | transport matrix: hysteria2، VLESS plain/XUDP، Vision-udp443، Trojan، SOCKS5، Shadowsocks (AEAD/SS2022) و VMess؛ ۱۲۰۰/۱۴۰۰ و ۱۴۷۲/۱۴۵۲B عبور؛ ۱۴۷۳/۱۴۵۳B در `on-fallback` تلاش direct و در `on-block` drop + counter؛ اگر direct رد شد drop (بدون Healthy/Proof)؛ exit ناتوان در `on-block` drop و در `on-fallback` direct؛ `off` هیچ exitی ندارد. **وضعیت J-4 (۲۰۲۶-۱۱-۳۰):** VLESS/Trojan روی `raw`/`tls`/`ws`/`grpc` و IPv4/IPv6 با ۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6) و Vision-udp443 روی TLS runtime-اثبات شدند؛ hysteria2 از `mixed` inbound و SOCKS5 از relay لوپ‌بک runtime-اثبات شدند. **R43-2 (۲۰۲۶-۱۲-۰۶):** SS AEAD (`aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/`xchacha20-poly1305`) و VMess (`auto`/`aes-128-gcm`/`chacha20-poly1305`) روی IPv4/IPv6 برای مقصد غیر53/443 با همان payloadها و over-cap ۱۴۷۳/۱۴۵۳ runtime-اثبات شدند؛ SS2022 فقط source-inferred است و فرمان UDP سادهٔ 53/443 نیز source-inferred می‌ماند (مقصد ممتاز bind نشد). **R43-3 (۲۰۲۶-۱۲-۰۷):** XHTTP برای VLESS/Trojan روی H2/TLS، REALITY/H2 و H3/QUIC (ALPN دقیق `["h3"]`)، IPv4/IPv6 و payloadهای ۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲ با datagram برگشتی runtime-اثبات شد؛ over-cap drop بدون Healthy/Proof ماند و timeout/خطای مبهم هیچ capability entry نساخت. UDP/443 واقعی، hysteria2/QUIC واقعی، SS2022، XHTTP real-exit و ترکیب ws/grpc+TLS همچنان آزمون‌نشده‌اند، ولی J-6 ماتریس oversize ۱۴۵۳/۱۵۰۰ IPv6 را در هر دو mode پوشش داد |
| 9 | TUN: `off`→direct، `on-block`/`on-fallback`→engine با QUIC sniff؛ engine kill: `on-block` UDP drop، `on-fallback` UDP direct (≤۲s) و بازگشت پس از restart، `off` direct؛ TCP در همه حالت‌ها fail-closed؛ **`applying`≤۵۰۰ms و مسیر شناخته‌شده گزارش می‌شود؛ flush خارج از سقف → شکست/rollback، نه ادعای applied**؛ **flow فعال از همان source port در `off→on-block`، engine-down و switch-back نباید روی مسیر قبلی بماند**؛ IPv6؛ `tun off/on`؛ restart سرویس/fail-open window؛ ترتیب stop/Quit |
| 10 | D13: تغییر mode/rule/pin/`udp_mode` flowهای متعارض UDP را می‌بندد؛ fallback flow با reason پین است؛ بستن association؛ `CloseReport`؛ `flushed_flows` در status دیده می‌شود؛ FRAG!=0 drop؛ چند مقصد از یک source → flow جدا |
| 11 | D21: canary مقصد در log/state/backup/tray/helper دیده نمی‌شود؛ جدول flow/capability persist نمی‌شود؛ caps/expiry |
| 12 | abuse محلی: datagram از source دیگر رد می‌شود؛ association به peer bind است؛ سقف association/flow |
| 13 | نمونهٔ واقعی pool: ≤۱۰ exit، ≤۳ datagram ساختگی، بدون مقصد خصوصی/credential/link در evidence؛ نتیجهٔ per-protocol؛ فقط `on-*`. **وضعیت J-5 (۲۰۲۶-۱۱-۳۰):** با ۱۰ exit (۸ Trojan و ۲ VLESS، همه `ws+tls`) و ۳۰ datagram، **۰ carried**؛ همه timeout مبهم بدون شمارنده/`udp_blocked` و بدون entry capability. کنترل direct در targeted عبور کرد (۹۶٫۴ms، `udp_unapproved_direct`). hysteria2 (تنها رکورد cooling)، SOCKS5 (در snapshot نبود)، raw (فقط unsupported/cooling)، xhttp، IPv6 و UDP-443 واقعی نمونه نشدند. شاهد: `spike/tun/R16-J-5-REAL-POOL.md` و `spike/tun/evidence/r16j5-2026-11-30/`. **R43-1 (۲۰۲۶-۱۲-۰۶؛ اصلاح محدود D42):** ۱۰ exit (۷ Trojan `ws+tls`، ۲ VLESS `ws+tls`، ۱ VLESS `raw+tls` Vision)؛ TCP ۱۰/۱۰ carried؛ STUN/NTP ۰/۱۰ (timeout مبهم بدون شمارنده)؛ QUIC ۰/۱۰ (۹ timeout و ۱ refusal با `blocked_capability` برای gap مستند Vision/443)؛ کنترل direct STUN/NTP carried؛ سقف این نمونه پس از اجرا به «۳ probe attempt/exit» اصلاح شد (E09: ۸ datagram در یک handshake؛ بقیه ثبت نشد) و قانون «≤۳ datagram» همین ردیف بدون تغییر ماند؛ hysteria2 غیر-cooling/SOCKS5/IPv6/UDP-443 واقعی نمونه نشدند. **اصلاح ۲۰۲۶-۱۲-۰۶:** این نمونه شاهد provider-block نیست؛ بیلد v1.21.2 شامل `6c03aad` بود و reader پاسخ pool در frontend شروع نمی‌شد، پس پاسخ‌ها پیش از کلاینت drop می‌شدند؛ J-5 (پیش از `6c03aad`) جدا معتبر می‌ماند. **R43-1b (۲۰۲۶-۱۲-۰۶، `v1.23.0`):** ۱۰ exit روی **مسیر SOCKS5 UDP ASSOCIATE** (`tun_enabled=false`)؛ TCP control ۱۰/۱۰ (فقط SOCKS5 CONNECT reply؛ remote reachability مستقل اثبات نشد)؛ STUN/NTP/QUIC فقط روی E08 (SS AEAD `raw`/`aes-256-gcm`) carried و NTP روی E10 (VMess `raw+tls`)؛ E07 Vision/443 با `blocked_capability` رد شد؛ بقیه timeout مبهم. کنترل direct STUN/NTP را carried کرد و QUIC direct timeout شد؛ **مسیر TUN تا exit واقعی** و بقیهٔ پروتکل‌ها/IPv6/hysteria2/SOCKS5/SS2022 همچنان unproven‌اند. **اصلاحیهٔ سقف R43-1b:** سقف این نمونه «۳ probe attempt/exit» بود (نه ۳ datagram در کل)؛ هر QUIC handshake ۸ datagram و E08 ۹ datagram فرستاد (تعدادها ثبت شدند)؛ قانون اصلی «≤۳ datagram» برای نمونه‌های آینده بدون تغییر می‌ماند. **انحراف deadline:** E07 NTP ۵۰۴۵٫۵ms شد، چون deadline ۲s پیش از resolve نام شروع می‌شد و کار پیش از send (resolve، بدون زمان‌گیری جدا) آن را مصرف کرد؛ این نتیجه خارج از deadline مجاز و ambiguous (بدون reply) ثبت شد. شاهد: `spike/tun/R43-1-REAL-POOL.md`، `spike/tun/R43-1b-REAL-POOL-2026-12-06.md` و `spike/tun/evidence/r43-1b-2026-12-06/` |
| 14 | status/CLI: `config set udp_mode off\|on-block\|on-fallback` زنده (rule swap اتمیک، flush bounded)؛ `status`/`tun status` با `udp_mode`/`tun.udp`/`udp_desired`/`udp_state`/`udp_applied_route`/`udp_counters`؛ warningهای `udp_direct`/`udp_direct_fallback`/`udp_direct_engine_down`/`udp_blocked`/`tun_udp_blocked`/`tun_udp_mode_mismatch`/`udp_mode_invalid`/`udp_mode_migrated`/`udp_direct_unexpected`/`udp_unapproved_direct`/`udp_ech_ip_only` با پنجرهٔ ۶۰ثانیه‌ای؛ drop در `on-block` و engine-down/mismatch دیده شوند، نه فقط شمارنده؛ helper/engine version skew → blocked صادق؛ صفر مقصد |
| 15 | soak: flood/many-port/حافظه/idle expiry/`udp_mode` switch/restart؛ TUN یک peer با many-flow تا سقف (۱۰۲۴ flow/queue ۶۴/idle ۱۲۰s و شمارش `dropped_caps`)؛ بدون leak/loop/orphan |
| 16 | docs: ECH، direct غیرتأییدشده، سه mode، سقف ۱۴۷۲/۱۴۵۲B، per-exit، fail-open، host-wide و استثنای XUDP صریح |
| 17 | SOCKS صریح با domain در هدر UDP: flow key/`PolicyDestination`/`DialTarget` همان domain هدر است؛ در تصمیم pool exit و در direct مسیر محلی طبق D15 resolve می‌کند؛ در TUN دامنهٔ sniff فقط policy است و key/IP جدا می‌ماند |
| 18 | `on-fallback` D43: فقط flowهایی که تصمیم pool گرفته‌اند و pool/exit/pin/payload آن را نبرد، `Decision.Route=direct` + `udp_direct_fallback` + warning دارند؛ Class Other/هویت نامعلوم reasonهای `udp_ech_ip_only`/`udp_unapproved_direct` را نگه می‌دارد؛ هیچ fallback بی‌صدایی نیست؛ TCP fail-closed |
| 19 | fallback/engine-down که direct آن را رد کند یا `FRAG != 0` → drop + شمارنده، بدون `ProofConfirmed`/Healthy، بدون تغییر health/ranking/cooldown TCP، بدون entry capability و بدون حلقهٔ retry؛ warning ادعای تحویل نمی‌کند؛ sweep D13 با reason تطبیق می‌دهد |
| 20 | `on-fallback` engine-down: مسیر TUN به direct سوییچ می‌کند، `engine_down{since,until?,route,count}`/`udp_last` و warning `udp_direct_engine_down` **پس از restart** از lease/فایل status خوانده می‌شوند، و پس از بازگشت engine به proxied برمی‌گردد؛ `on-block` در همان قطعی drop می‌ماند (**«بدون switch» یعنی بدون switch به direct**؛ swap به `rl-block` انجام می‌شود و همان است که drop را قابل‌شمارش می‌کند: `engine_down{route=blocked,count≥1}`، `blocked_engine_down` و `tun_udp_blocked` دیده می‌شوند) و `off` همیشه direct است |
| 21 | D69: `pool list` مقدار `udp_capability` سه‌حالتی را از شاهد passive می‌دهد (`capable` فقط با پاسخ datagram بدون شاهد منفی؛ `incapable` فقط با رد صریح/گپ غیرشرطی؛ mixed/expired/absent یا engine غایب → `unknown`) و هیچ port/مقصد/دامنه‌ای افشا نمی‌کند؛ `udp_failover` پیش‌فرض off است و toggle زنده flow را نمی‌بندد/PolicyVersion را عوض نمی‌کند؛ با `on` فقط یک retry پیش از ارسال برای `UDPFlowError.Capability=true` انجام می‌شود، exclude exit اول، همان PolicyVersion، بدون تغییر `Selector.Current`/pin/health/ranking، بدون retry برای timeout/ambiguous/payload/sidecar/بعد از Send/`migrateDirect`، بدون replay bytes، ثبت exit نهایی؛ all-fail → block/direct موجود؛ `failover_attempts`/`failover_success`/`failover_refused` و `udp_failover_used` بدون مقصد؛ D21 canary در pool/status/tray دیده نمی‌شود |

**وضعیت پذیرش (۲۰۲۶-۱۱-۳۰):** R16-J-6 این جدول را روی درخت محصول `be630ef` + تست‌های همان واحد (بعداً `ca4b174`؛ تست/شاهد،
بدون تغییر کد محصول) اجرا کرد؛ هر ۲۰ ردیف PASS (چند ردیف با محدودیت مستند) و
هیچ ردیف NOT RUN نیست، پس **A18 Accepted with limits** است. شاهد:
`spike/tun/R16-J-6-A18-ACCEPTANCE.md` + `spike/tun/evidence/r16j6-2026-11-30/`.
محدودیت‌ها صریح‌اند: ردیف ۱۳ منفی است (J-5: ۰/۱۰) و نمونهٔ بیشتر پنجرهٔ D42
می‌خواهد؛ hysteria2/QUIC واقعی و UDP/443 واقعی نمونه نشده‌اند؛ XHTTP فقط روی loopback (R43-3) اثبات شد و real-exit آن unproven است؛
ردیف ۱۵ شاهد RSS ندارد (سقف bounded + بازگشت goroutine)؛ ردیف ۱۱ سطح tray
ساختاری/source-inspected است؛ per-app/per-UID، DNS-through-pool و
Windows/Android/GUI خارج از دامنه‌اند. بازبینی مستقل batch J-6 pending است.
**ردیف ۲۱ (D69) در R43-4 (۲۰۲۶-۱۲-۰۷) اضافه شد؛** شاهد آن تست‌های واحد/لوپ‌بک
همین batch است (بدون probe فعال/exit واقعی) و یک اجرای کامل تازهٔ J-6 نیست.

### ۱۱.۱۰ خارج از دامنه و دروازه‌ها

- **خارج از دامنه:** DNS-through-pool/FakeIP/DNS capture (R16-I-1)، per-app/per-UID،
  Android/Windows/GUI، هم‌زمانی TUN با VPN دیگر، حفاظت ECH، mux/h3 عمومی و
  XHTTP خارج از مسیر UDP اثباتشده، TCP-over-UDP، تغییر DNS سیستم/firewall و
  kill-switch دائمی.
- **دروازه‌ها:** (۱) D42/D43 بازبینی و تأیید شدند؛ D44 (سه‌حالت `udp_mode`)
  در ۲۰۲۶-۱۱-۲۹ با پیش‌فرض `on-block` و fallback مستقیم engine-down در
  `on-fallback` تأیید شد و بازبینی مستقل delta آن انجام شد؛ (۲) ECH guard و
  engine sniff در R16-J-2 پیاده و بازبینی شد؛ (۳) رفع تأخیر sniff/TUN caps،
  **`tun.configure` + probe liveness/route-switch**، و **patch core برای flush
  کردن source-keyed flow table** در R16-J-3 پیاده، runtime-verified و بازبینی
  شد (`Ready with findings`؛ شاهد `spike/tun/R16-J-3-UDP-TUN.md`)؛
  (۴) پوشش transport/exit و ماتریس payload در R16-J-4 پیاده و runtime-اثبات
  شد (`Ready with findings`)؛ XHTTP در R43-3 (۲۰۲۶-۱۲-۰۷) روی loopback برای
  H2/TLS، REALITY/H2 و H3/QUIC اثبات شد ولی خروجی واقعی آن و hysteria2 QUIC
  همچنان unproven است (J-5 عبور UDP ندید)؛ (۵) نمونهٔ واقعی pool در R16-J-5 اجرا
  شد (نتیجهٔ منفی، ۰/۱۰)؛ (۶) **A18 در R16-J-6 در ۲۰۲۶-۱۱-۳۰ با ۲۰/۲۰ PASS و
  محدودیت‌های مستند پذیرفته شد** و بازبینی مستقل batch J-6 pending است. اگر هر
  دروازه شکست بخورد، pilot محدود/بلاک می‌شود؛ کاهش بی‌صدا، fallback بی‌صدا، حذف
  fail-closed یا ادعای پوشش بدون شاهد مجاز نیست.
- این بخش (D44) تأیید کاربر دارد؛ R16-J-2 بخش SOCKS/engine، R16-J-3 مسیر TUN،
  R16-J-4 transport/exit را پیاده کردند، J-5 نمونهٔ واقعی را اجرا کرد (بدون شاهد
  عبور) و J-6 A18 را با limits پذیرفت؛ ادعای پوشش کامل UDP فقط در همان محدودهٔ
  اثبات‌شده مجاز است. رفتار **منتشرشده** (v1.4.0) همچنان UDP غیرDNS را بلاک
  می‌کند؛ `v1.5.0` (minor) پس از گیت‌های CI/آرتیفکت/notices منتشر می‌شود و تفاوت
  source و release باید در README/یادداشت‌ها صریح بماند.

## ۱۲. DNS-through-pool (D80/R16-I-1؛ قرارداد تأییدشده ۲۰۲۶-۱۲-۱۹؛ پیاده‌سازی و اثبات محلی R16-I-1A..F؛ R16-I-1G نهایی/بازبینی‌شده؛ منتشرشده با `v1.29.0` در ۲۰۲۶-۱۲-۲۳)

**وضعیت:** این بخش قرارداد و پذیرش A25 (نام کاری `A-DNS`) را پس از تأیید کاربر در
۲۰۲۶-۱۲-۱۹ ثبت می‌کند: همهٔ ۱۶ تصمیم
`spike/tun/R16-I-2-DNS-RESEARCH.md §۳` به‌صورت توصیه‌شده با concretizationهای D80
پذیرفته شدند و `docs/r16-i-1-dns-through-pool.md` برای پیاده‌سازی تأیید شد. قرارداد
زیر برای `v1.29.0` بدون تغییر است؛ **به‌روزرسانی تطبیقی بعدی (D82/A27؛ ۲۰۲۶-۱۲-۲۴)
در §۱۲.۹ آمده و برای milestone بعد از `v1.29.0` بر بخش‌های متعارض این بخش
مقدم است.** پیاده‌سازی R16-I-1A..F در ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱ انجام و
بازبینی مستقل آن‌ها `Ready` شد؛ runtime verification فقط با fixture محلی/کانتینر
`--internal` و `resolv.conf` لوپ‌بک انجام شد (۳۴۰ PASS/۰ FAIL/۰ BLOCKED؛
`spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`) و relay لوپ‌بک سرویس TUN، swap
زندهٔ `tun.configure` و lease-adopt اکنون runtime-proven هستند. پیش‌فرض همچنان
خاموش و DNS مستقیم رفتار منتشرشدهٔ فعلی است و D15/D21/D29/D30/D31
و A17 بدون تغییر می‌مانند (این بخش D29 را فقط برای سوئیچ opt-in مشخص می‌کند و
systemd-resolved integration نمی‌افزاید). محدودیت‌های اثبات (systemd-resolved/LAN/
app-DoH فقط شبیه‌سازی source-faithful، پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 به‌عنوان
limit نه fail-closed، tray فقط offline-unit، سازگاری helper قدیمی با fixture/seam)
و مستندات کاربر/انتشار R16-I-1G ثبت شده‌اند؛ بازبینی مستقل نهایی `d9b469b`+`6eaaf5c`
verdict `Ready with findings` داد (non-blocking minors در commit نهایی مستندات بسته
شدند) و تست مستقل در `6eaaf5c` (offline؛ بدون host/network/DNS/live) گذشت؛ انتشار
`v1.29.0` (minor) در ۲۰۲۶-۱۲-۲۳ انجام شد.

### ۱۲.۱ مدل و مرز

- DNS یک **سوئیچ مستقل** است، نه `Mode` و نه زیرحالت/جایگزین `udp_mode`. فقط
  مسیر کوئری‌های plain DNS ضبط‌شده در TUN را عوض می‌کند؛ rules، approved، bypass،
  exit selection، TCP/UDP routing و DNS سیستم تغییر نمی‌کنند. پیش‌فرض خاموش است و
  رفتار off/TUN off/stopped دقیقاً فاز اول است.
- DNS/53 در هر `udp_mode` از UDP proxy مستثنا می‌ماند و مسیر DNS هرگز SOCKS5 UDP
  ASSOCIATE باز نمی‌کند.
- سرویس TUN مالک capture، route و یک **relay کوچک loopback برای DNS خام** است.
  از engine فقط target معتبر loopback و `dns_mode=direct|pool` می‌گیرد؛ هرگز
  resolver URL، pool، exit یا سیاست مقصدی نمی‌گیرد. relay لازم است چون سند ثابت
  core در helper فعلی target `redirect` را برای عمر core ثابت نگه می‌دارد و فقط
  routing rules زنده جایگزین می‌شوند؛ در این طراحی outbound mutation RPCها استفاده
  نمی‌شوند.
- engine/control مالک اعتبارسنجی resolver، exchange DoH، dial از pool، دسته‌بندی
  fail-closed و forwarder است. dial resolver **exception صریح DNS-egress** است: از
  فیلتر approved-destination عبور می‌کند ولی همان pool selector فعلی را به کار
  می‌برد و اگر exit قابل‌استفاده نباشد fail می‌شود؛ health/ranking/selection را
  تغییر نمی‌دهد و query را روی exit/resolver دیگر replay نمی‌کند. این exception
  برای truthful بودن `targeted` و `all-direct` واجب است.
- resolver URL تنظیم صریح کاربر است و هرگز از subscription/import نمی‌آید؛
  sanitizer import همان رد کردن routing/DNS fields را حفظ می‌کند. config
  ریشه‌دار سرویس TUN (`/etc/routelatch/tun.json`) فیلد resolver دلخواه نمی‌گیرد؛
  target جدید فقط loopback و توسط سرویس اعتبارسنجی می‌شود.

### ۱۲.۲ config، state و schema

- فیلدهای additive `contract.Config`: `"dns_via_pool": false` (بدون `omitempty` مثل
  `tun_enabled`) و `"dns_resolver": "https://<ip>[:port]/<path>"` (`omitempty`).
  در زمان افزوده‌شدن این فیلدها `schema_version` روی `2` ماند (D89 اکنون schema
  فعلی را ۳ کرده است)؛ فایل قدیمی صفر/خالی decode می‌کند. build جدید schema 1/2
  را می‌خواند و schema 3 می‌نویسد؛ build قدیمی v2، schema 3 را fail-closed رد
  می‌کند. store همیشه config ذخیره‌شده را
  decode/load می‌کند و به‌خاطر resolver غایب/نامعتبر فایل را رد نمی‌کند؛
  `config set dns.resolver` و `dns on` ورودی نامعتبر را با خطای روشن رد می‌کنند و
  resolver غایب/نامعتبر persistشده با `desired=pool` طبق §۱۲.۶ fail-closed است.
- `dns_resolver` فقط **DoH با IP-literal** است (D80 تصمیم ۲/۱۴): scheme دقیقاً
  `https`؛ host باید IPv4 یا IPv6 bracket‌شده باشد؛ URL با hostname DNS رد می‌شود
  (حالت hostname-via-exit در این milestone باز نیست و D31 revision لازم ندارد).
  port اختیاری ۱–۶۵۵۳۵؛ userinfo/fragment/query ممنوع است (query string حتی خالی
  رد می‌شود)؛ path مجاز و باید با `/` شروع شود؛ path خالی یا `/` برای DoH به
  `/dns-query` defaults می‌شود و هر path دیگر عیناً استفاده می‌شود (§۱۲.۳.۳)؛
  port صفر/نامعتبر و متن آزاد رد می‌شوند. certificate verification همیشه
  با system roots و `ServerName` میزبان است؛ برای IP-literal **IP SAN** بررسی و
  SNI فرستاده نمی‌شود؛ `allowInsecure`، credential، CA/pin خصوصی یا کاهش TLS مجاز
  نیست. IP resolver پیش از اعمال قوانین IPv4 باید با `Unmap`/normalize شود تا
  `::ffff:a.b.c.d` مثل IPv4 خود ارزیابی شود؛ سپس loopback، link-local،
  unspecified (`0.0.0.0/8` و `::`)، multicast، zoned و بازه‌های special-use
  IPv6 (از جمله site-local منسوخ `fec0::/10` و IPv4-compatible `::/96`؛ بازه‌های
  documentation مثل `2001:db8::/32` پذیرفته می‌مانند) رد می‌شوند؛
  target سرویس TUN جداگانه loopback-only است. resolver URL فقط در **config** نگه
  داشته می‌شود (**استثنای config صریح D21** مثل approved/bypass)، در backup
  State نیست (بکاپ فعلی فقط `State` را می‌گیرد و restore، config زنده را دست
  نمی‌زند؛ R-43) و در status/tray/log/state/lease/diagnostics/`diagnose`/
  `doctor`/helper diagnostics output/query metadata هرگز نمی‌آید.
- `state.json` هیچ query، cache، resolver URL، مقصد یا تاریخچهٔ DNS نمی‌گیرد.
  اولین release **بدون cache** است (D80 تصمیم ۱۱): هر query به resolver می‌رود و
  fail-closed فوری است. cache کران‌دار TTL (حافظه‌فقط، bounded، بدون serve-stale،
  با RFC 8484/2308/EDNS/ECS، پاک‌سازی روی switch-off/stopped/TUN-off/resolver/
  selection-change) تصمیم/قرارداد جدا می‌خواهد.
- backup/restore فعلی (`internal/store/backup.go`) فقط `State` را پوشش می‌دهد و
  `Config` را نه؛ پس `dns_via_pool`/`dns_resolver` در backup نیستند و restore،
  config زنده را دست نمی‌زند. query/cache در backup نیست. این یک محدودیت صادقانهٔ
  سازگاری است و قابلیت config-backup تازه ساخته نمی‌شود (R-43). old config بدون
  کلیدها `false`/خالی می‌دهد.

### ۱۲.۳ مسیر داده و lifecycle

1. **خاموش:** سند TUN فاز اول است: قاعدهٔ port 53 به `rl-tun-dns-direct`
   (`freedom` مستقیم با interface فیزیکی) می‌رود؛ هیچ forwarder یا listener
   خدمت‌دهندهٔ DNS وجود ندارد. سند core همیشه دو outbound ثابت `rl-tun-dns-direct`
   و `rl-tun-dns-relay` (`freedom` با `redirect` ثابت به آدرس relay سرویس TUN) را
   دارد تا سوئیچ زنده بدون ویرایش outbound یا restart core ممکن شود. سرویس تا وقتی
   core اجرا می‌شود سوکت‌های relay خام loopback UDP+TCP را روی port موقت bind
   نگه می‌دارد (برای عمر core) و target آن‌ها را در lease ثبت می‌کند؛ در DNS mode
   خاموش relay هیچ parse/forward/log نمی‌کند و فقط drop/refuse می‌کند — پس در حالت
   خاموش «هیچ سرویس forwarder/listening DNS» وجود ندارد، نه ادعای نبودن سوکت.
   اگر bind relay در enable/adopt شکست بخورد، core/TUN شروع نمی‌شود، enable خطا
   می‌دهد و adopt پوشش را بالا نمی‌آورد؛ هیچ fallback به `rl-tun-dns-direct` یا
   DNS مستقیم ساخته نمی‌شود.
2. **روشن و TUN فعال:** سرویس TUN همان relay حلقهٔ loopback UDP+TCP خام روی port
   موقت برای عمر core را دارد. engine یک forwarder loopback UDP+TCP روی port موقت
   بالا می‌آورد و target معتبر loopback و `dns_mode=pool` را از طریق
   `tun.enable`/`tun.configure` می‌فرستد. سرویس TUN جدول routing را اتمیک طوری
   جایگزین می‌کند که port 53 به `rl-tun-dns-relay` برود (با حفظ جدول UDP و
   dead-route موجود در همان swap)؛ در DNS mode خاموش همان swap قاعده را به
   `rl-tun-dns-direct` برمی‌گرداند. هرگاه core/adopt شروع شود سوکت‌های relay تازه
   bind و target آن در lease به‌روزرسانی می‌شود؛ اگر DNS مطلوب pool باشد قاعده
   همان ابتدا به `rl-tun-dns-relay` نصب می‌شود و target engine کهنه/مرده تا
   reconfig فقط timeout/connection failure می‌دهد، هرگز direct. relay فقط پیام DNS
   خام را حمل می‌کند: فقط source loopback، سقف size/concurrency/rate، بدون دانش
   resolver/policy و بدون log/parse دادهٔ query. اگر target غایب/مرده باشد یا
   mode=direct باشد drop/refuse می‌کند و هرگز مستقیم نمی‌فرستد.
3. **forwarder engine → DoH:** تنها DoH (بدون DoT/DoQ/plain DNS/TCP از pool).
   درخواست `POST` به path پیکربندی‌شدهٔ resolver (طبق §۱۲.۲: خالی/`/` یعنی
   `/dns-query`، query string رد)، HTTP/2 (HTTP/1.1 فقط اگر negotiate شود)،
   `Content-Type` و `Accept: application/dns-message`؛ بدون
   cookies/credential/userinfo/query/fragment. `http.Transport` اختصاصی با
   **`Proxy: nil`** (هرگز `ProxyFromEnvironment`/client پیش‌فرض)، `DialContext`
   صریح از exception DNS-egress و timeoutهای صریح؛ اتصال‌ها به resolver/exit
   انتخاب‌شده مقید و با تغییر هر کدام باطل می‌شوند. **transport تک‌تلاش (D80 تصمیم
   ۱۶):** از Go 1.27 `Transport.NewClientConn` + `ClientConn.RoundTrip` با body
   یک‌بارمصرف (`GetBody=nil`) یا مکانیزم verified معادل استفاده می‌شود؛ هرگز stock
   HTTP/2 `Transport.RoundTrip` retry loop یا اتکا به `isReplayable` HTTP/1 به کار
   نمی‌رود. redirect دنبال نمی‌شود؛ فقط HTTP 200 با media type DNS پذیرفته است؛
   بدون `Idempotency-Key`، یک تلاش منطقی برای هر query، بدون retry خودکار HTTP/2،
   بدون retry بین resolver/exit دیگر و بدون serve-stale؛ شکست یک اتصال SERVFAIL
   می‌دهد و query بعدی می‌تواند اتصال تازه بسازد. engine ID را `0` می‌کند، پاسخ
   کامل را اعتبارسنجی می‌کند (ID=0، QR، sectionهای parseable، دقیقاً یک question
   منطبق روی name/type/class)، ID کلاینت را برمی‌گرداند و برای question معتبر
   کلاینت در شکست SERVFAIL می‌سازد؛ پاسخ malformed/mismatched را هرگز
   cache/forward نمی‌کند. timeout کران‌دار ۳–۴ ثانیه؛ تغییر resolver/selection/exit
   queryهای in-flight را cancel و اتصال‌های upstream را می‌بندد.
4. **semantics سیم DNS:** qtype/rcode/authority/additional دلخواه حفظ می‌شوند؛ TCP
   با framing دو‌بایتی، سقف پیام، idle timeout و نوشتن سریال‌شده؛ UDP مقدار EDNS0
   کلاینت را تا **`min(client, 1232)`** رعایت می‌کند و اگر پاسخ upstream از آن
   بزرگ‌تر باشد پاسخ حداقلی با **TC=1** برمی‌گرداند تا کلاینت روی TCP retry کند.
   query wire در غیر این صورت حفظ می‌شود؛ **ECS اضافه نمی‌شود** و forwarding ECS
   تأمین‌شدهٔ کلاینت (تا زمانی که rewrite تست‌شده‌ای آن را حذف کند) مستند می‌شود.
   query malformed/short طبق قاعدهٔ مستند FORMERR/drop با سقف‌ها رفتار می‌کند. cache
   در اولین release وجود ندارد.
5. پاسخ با رکوردهای واقعی A/AAAA برمی‌گردد؛ routing همچنان IP را می‌بیند و sniffing
   TLS/HTTP/QUIC دامنه را مثل قبل بازیابی می‌کند. DNS-through-pool به‌تنهایی دامنه
   را برای ECH/IP-only حفظ نمی‌کند؛ FakeIP طراحی جدا و تعویق‌شده است.
6. **خاموش/توقف:** با `dns off`، forwarder متوقف و قاعده به `rl-tun-dns-direct`
   برمی‌گردد در حالی که سوکت‌های relay برای عمر core باقی و inert (drop/refuse
   بدون parse/forward/log) می‌مانند؛ با TUN off، mode `stopped` یا Quit،
   listenerهای forwarder/relay بسته، قاعده/مسیر حذف، queryهای in-flight cancel،
   اتصال‌های upstream بسته و cache (در صورت وجود آینده) پاک می‌شود. هیچ query روی
   resolver/exit دیگر replay نمی‌شود. اگر disable شدن TUN تأیید نشود، forwarder
   زنده می‌ماند و عدم‌قطعیت گزارش می‌شود، نه شکستن مسیر pool فعال.
7. **تغییر resolver:** قاعدهٔ pool و relay می‌مانند؛ queryهای in-flight cancel،
   upstream قدیمی بسته، cache پاک، `dns.state=applying` و مسیر جدید پیش از
   forwarding queryهای تازه اعمال می‌شود. query در طول swap SERVFAIL می‌گیرد و هرگز
   direct نمی‌رود؛ شکست `error`/`unavailable` روی مسیر pool می‌ماند و پنجرهٔ direct
   باز نمی‌کند. تغییر resolver/exit انتخاب‌شده connection pool upstream را حتی بدون
   bump `PolicyVersion` باطل می‌کند. **الزام پیاده‌سازی:** `config set` عمومی فعلی
   (`internal/control/ops_status.go`) config را بدون مسیر snapshot/policy publish
   می‌نویسد؛ `config set dns.resolver` باید مسیر apply/invalidation صریح برای
   forwarder داشته باشد و هر تغییر selector/exit/policy نیز queryهای upstream DNS
   را باطل کند؛ این رفتار در R16-I-1A..F پیاده و در R16-I-1F با fixture محلی/کانتینر
   لوپ‌بک اثبات شد.
8. **crash engine با TUN روشن:** lease قاعدهٔ pool و target relay را نگه می‌دارد؛
   queryهای ضبط‌شده fail-closed با timeout/connection failure (relay SERVFAIL
   نمی‌سازد؛ D80 تصمیم ۴) و هرگز direct نمی‌شوند. status `dns_pool_unavailable`/
   `actual=unavailable` می‌دهد در حالی که قاعدهٔ TUN fail-closed است. `tun.configure`
   و dead-route builder DNS mode را هنگام به‌روزرسانی UDP dead routes حفظ می‌کنند.
9. **restart/adopt سرویس TUN:** lease DNS mode مطلوب/اعمال‌شده، target loopback
   سرویس relay (با هر bind تازه) و target loopback forwarder engine را ذخیره
   می‌کند؛ با شروع core/adopt سوکت‌های relay تازه bind و target سرویس در lease
   به‌روزرسانی می‌شود تا core جدید با قاعدهٔ pool/relay به جای DNS مستقیم فاز اول
   بالا بیاید و اگر DNS مطلوب pool باشد قاعده همان ابتدا به relay نصب شود. target
   engine اولیه ممکن است کهنه/مرده باشد و تا reconfiguration توسط engine fail-closed
   می‌ماند. `tun enable` در اولین build DNS mode/target مطلوب را حمل می‌کند تا
   `dns on` با TUN خاموش و سپس `tun on` پنجرهٔ direct اولیه نداشته باشد.
   در teardown سرویس طبق D29/R-25، DNS uncaptured می‌تواند در پنجرهٔ مستند ~۱٫۲
   ثانیه‌ای سرویس‌پایین direct برود؛ این limit صریح است، نه fail-closed.
   **الزام سازگاری lease/helper:** `readLease` helper قدیمی
   (`internal/tun/lease.go`) فقط `desired` برابر `on|off` را می‌پذیرد و
   فیلدهای ناشناخته را نادیده می‌گیرد؛ بنابراین lease که DNS pool می‌خواهد باید
   توکن `desired` خارج از `on|off` (مثلاً `on-pool`) بنویسد تا helper قدیمی آن را
   رد/رها کند و هرگز DNS مستقیم فاز اول را adopt نکند؛ lease فاز اول با
   `desired=on` سازگار می‌ماند (§۱۲.۸). این مورد در R16-I-1F با fixture/seam
   helper قدیمی runtime-اثبات شد.
10. **روشن‌کردن با TUN خاموش/stopped:** wish ذخیره می‌شود، `dns.actual=direct` و
    `dns.state=off` با `dns_pool_requires_tun` گزارش می‌شود، listenerی ساخته
    نمی‌شود و DNS سیستم دست نمی‌خورد؛ در اولین `tun enable` موفق اعمال می‌شود. تغییر mode
    (`targeted`/`all-proxy`/`all-direct`) wish را تغییر نمی‌دهد؛ selection در زمان
    query/dial ملاک است و سوئیچ DNS-only `PolicyVersion` را بالا نمی‌برد.

### ۱۲.۴ mode، سیاست و تعامل DNS/IP

- `targeted`: مقصد approved همچنان pool، غیرapproved مستقیم؛ با capture همهٔ queryها
  resolver/exit ممکن است نام مقصد غیرapproved را ببیند، پس warning ثابت
  `dns_pool_unapproved_visible` نمایش می‌شود. resolver/exit ممکن است IP متناسب با
  منطقهٔ خود برگرداند که قاعدهٔ IP/CDN را تغییر دهد؛ هویت دامنه حاصل از sniffing
  وقتی موجود باشد همچنان هویت سیاست است.
- `all-proxy`: DNS و ترافیک هر دو از pool. `all-direct`: DNS با سوئیچ روشن از pool و
  ترافیک مستقیم است و warning `dns_pool_all_direct` دارد؛ exit قابل‌استفاده لازم
  است و در نبود آن DNS fail-closed است. `stopped`: بدون TUN، بدون capture/listener.
- `bypass` (D64) فقط مقصد ترافیک را direct می‌کند؛ dial resolver همیشه از exception
  DNS-egress است و bypass مقصد، DNS را مستثنا نمی‌کند. هر استثنای per-name تصمیم
  جدا می‌خواهد.
- تغییر `dns_via_pool`/`dns_resolver` `PolicyVersion` را بالا نمی‌برد (D80 تصمیم
  ۱۲)؛ اتصال‌های TCP/UDP موجود بسته نمی‌شوند چون تصمیم مسیرشان عوض نشده؛ فقط DNS
  upstream/in-flight query cancel/close و cache آینده پاک می‌شود؛ تغییر selected exit
  هم pool upstream را باطل می‌کند.
- پوشش فقط بسته‌هایی است که وارد TUN می‌شوند. طبق شبیه‌سازی source-faithful
  (systemd-resolved `v261`) per-link pinning باعث می‌شود IPv4 UDP مستقیماً TUN را
  bypass کند، IPv6 UDP دوباره در TUN/DoH گرفته شود و TCP با reset شکست بخورد؛
  resolver روی subnet متصل نیز bypass می‌شود؛ DoH/DoT برنامه/مرورگر، captive portal و
  split-horizon بیرون‌اند. D15/D29 برای این milestone بدون تغییرند و integration با
  systemd-resolved انجام نمی‌شود؛ این محدودیت در status/docs صریح مستند می‌شود
  (R-41).
- هیچ node واردشده نمی‌تواند `dns_via_pool`، `dns_resolver` یا فیلد DNS server
  تنظیم کند؛ sanitizer import همان رد کردن routing/DNS را حفظ می‌کند.
- موتور خارجی Xray با TUN و DNS-through-pool سازگار است (D89): `dns on` با
  موتور همیشه‌خارجی مجاز است و forwarder از همان pool selector/resolver استفاده
  می‌کند؛ پوشش TUN فقط به bind فیزیکی runtime و capability سرویس TUN وابسته است.
  exclusion قدیمی D73 حذف شد؛ skew helper قدیمی همچنان `dns_pool_unsupported`
  می‌دهد و DNS سیستم هرگز تغییر نمی‌کند (R-44).

### ۱۲.۵ CLI، tray، status و warningها

```text
routelatch dns status [--json]
routelatch dns on|off
routelatch config set dns.resolver https://<ip>[:port]/<path>
routelatch config get
```

- `dns on` resolver و capability سرویس TUN را پیش از commit اعتبارسنجی می‌کند؛
  resolver غایب/نامعتبر `invalid`/usage error است، نه نتیجهٔ direct بی‌صدا؛
  ناسازگاری helper/engine `unsupported`/`dns_pool_unsupported` می‌دهد؛ موتور
  همیشه‌خارجی Xray مانع نیست (D89). `dns off` همیشه موفق است و DNS
  مستقیم فاز اول را برمی‌گرداند. `config get` می‌تواند resolver را نشان دهد (config
  صریح کاربر)؛ status/tray هرگز URL یا server-name را نشان نمی‌دهند. tray خط وضعیت
  (`DNS: Direct`، `DNS: Pool (DoH)`، `DNS: Pool unavailable`)، checkbox تک‌کلیکی
  (D33) و دو dialog-action «Set DNS resolver…»/«Set resolver server name…»
  (D91، ورودی خالی server-name = clear) دارد و URL/query/domain/destination/exit
  یا مقدار dialog را در label/result/log نشان نمی‌دهد؛ ویرایش همان دو مقدار
  علاوه بر tray در CLI/`Terminal menu…` هم هست.
- شیء additive `status.dns` (authoritative): `desired` (`direct|pool`)، `actual`
  (`direct|pool|unavailable`)، `state` (`off|applied|applying|mismatch|error`)،
  `resolver` (`configured|missing|invalid`)، `since` و `last_error`. `status.dns`
  فیلد `warnings` ندارد؛ warningهای DNS فقط در `status.warnings` سطح بالا (مرجع
  authoritative) می‌آیند و `dns status` نیز مانند `tun status` آن‌ها را در
  `{dns, warnings}` برمی‌گرداند و doctor همان شرایط را می‌خواند. `resolver` enum
  ثابت است، نه URL؛ `since` زمان شروع runtime است و زمان صفر ساختگی serialize
  نمی‌شود. نگاشت pin‌شدهٔ `state`: `desired=direct` → `actual=direct, state=off`؛
  `desired=pool` با TUN off یا mode `stopped` → `actual=direct, state=off` (warning
  `dns_pool_requires_tun`)؛ `desired=pool` روی TUN فعال: swap → `applying`، مسیر
  سالم pool → `applied`، عدم تطابق → `mismatch`، شکست/مسیر نامعتبر → `error`.
  موتور خارجی Xray مانع نیست (D89)؛ skew helper/engine ممکن است
  `dns_pool_unsupported`/`error` بدهد. resolver غایب/نامعتبر persistشده با
  desired=pool و TUN فعال `actual=unavailable, state=error` است.
- **بازنگری `status.tun.dns` (D80 تصمیم ۱۰):** enum pin‌شدهٔ `direct` در §۱۰.۲ با
  پیاده‌سازی این بخش به `direct|pool|unavailable` گسترش می‌یابد؛
  `normalizeTunStatus` enum ثابت جدید را pin می‌کند (نه `direct`) و `tun_dns_direct`
  فقط وقتی emit می‌شود که مسیر واقعی direct باشد؛ tray و doctor مقدار واقعی را
  mirror می‌کنند. مقدار ناشناخته هرگز به `direct` نرمال نمی‌شود.
- warningهای ثابت (بدون مقصد/URL/query، فقط در `status.warnings` سطح بالا): `dns_pool_requires_tun`،
  `dns_pool_unavailable`، `dns_pool_unsupported`، `dns_resolver_missing`،
  `dns_resolver_invalid`، `dns_resolver_tls_invalid`،
  `dns_pool_unapproved_visible`، `dns_pool_all_direct`، `dns_pool_mode_mismatch`.
  `last_error` فقط از همین دلیل‌های ثابت است؛ متن آزاد resolver، IP، qname و نام
  exit حذف می‌شود.

### ۱۲.۶ ماتریس شکست

| شرط | رفتار | status/warning | نشت direct؟ |
| --- | --- | --- | --- |
| خاموش / TUN off / stopped | DNS مستقیم فاز اول؛ بدون سرویس forwarder/listener DNS (سوکت relay فقط در حالت خاموش/bound برای عمر core بی‌اثر است: drop/refuse بدون parse/forward/log) | `actual=direct`؛ `dns_pool_requires_tun` فقط اگر desired=pool؛ `state=off` | نه (off صریح) |
| resolver غایب/نامعتبر persistشده با desired=pool (ویرایش دستی/config کهنه) | store فایل را رد نمی‌کند؛ `config set dns.resolver`/`dns on` ورودی نامعتبر را با خطای روشن رد می‌کنند؛ TUN قاعدهٔ pool/relay را نصب می‌کند و forwarder برای هر query SERVFAIL می‌دهد | `dns_resolver_missing`/`dns_resolver_invalid`؛ `actual=unavailable`؛ روی TUN فعال `state=error` | نه |
| resolver/exit ناپایدار یا pool خالی/مرده | SERVFAIL پس از timeout کران‌دار؛ بدون resolver جایگزین | `dns_pool_unavailable`؛ `actual=unavailable` | نه |
| NXDOMAIN/NODATA | بدون تغییر pass-through | بدون warning شکست | نه |
| پاسخ malformed / ID یا question mismatch | رد، SERVFAIL، هرگز cache/forward | `dns_pool_unavailable` یا دلیل پروتکل ثابت | نه |
| certificate یا IP SAN نامعتبر | رد پیش از exchange؛ SERVFAIL | `dns_resolver_tls_invalid` | نه |
| IPv6 resolver/AAAA یا exit بدون IPv6 | مسیر IPv6 عبور یا SERVFAIL؛ بدون fallback transporter دیگر | `dns_pool_unavailable` در شکست | نه |
| EDNS > `min(client,1232)` | پاسخ حداقلی TC=1 برای retry روی TCP؛ wire options حفظ؛ ECS اضافه نمی‌شود | بدون warning | نه |
| cache | اولین release هیچ cache ندارد؛ هر query به resolver می‌رود | — | نه |
| تغییر mode | query جدید از exit mode جدید؛ DNS desire/rule بدون تغییر | `dns_pool_all_direct` در all-direct | نه |
| تغییر resolver | rule/relay می‌مانند؛ upstream بسته، in-flight cancel؛ query در swap SERVFAIL | `dns.state=applying` در swap | نه |
| crash engine با TUN روشن | forwarder رفته/بازسازی؛ قاعدهٔ pool می‌ماند؛ query timeout/connection failure (بدون SERVFAIL ساختگی relay) | `dns_pool_unavailable`؛ `actual=unavailable` | نه |
| crash/restart سرویس TUN (D29/R-25) | teardown/بازسازی TUN؛ در پنجرهٔ ~۱٫۲s مستند DNS uncaptured ممکن است از resolver سیستم direct برود؛ پس از restart سوکت‌های relay تازه bind و lease با قاعدهٔ pool/relay بالا می‌آید و تا target engine fail-closed است | `dns_pool_unavailable`/`dns_pool_mode_mismatch` در downtime | پنجرهٔ مستند R-25؛ پس از adopt تا آماده‌شدن engine fail-closed |
| version skew helper/engine | کنترل جدید با DNS خاموش فیلدهای DNS را حذف می‌کند تا helper قدیمی فاز اول کار کند؛ helper قدیمی برای فیلدهای جدید `bad_request` می‌دهد و engine آن را `unsupported`/`dns_pool_unsupported` می‌کند؛ helper جدید فیلدهای حذف‌شده را فقط وقتی فاز اول می‌پذیرد که lease/desire نیاز pool نداشته باشد؛ lease pool با توکن `desired` خارج از `on\|off` نوشته می‌شود تا helper قدیمی آن را adopt نکند (fail-closed؛ §۱۲.۸) | `dns_pool_unsupported` | نه (downgrade نیازمند `dns off` صریح از قبل) |
| `all-direct` + سوئیچ روشن | pool DNS با warning اگر exit قابل‌استفاده باشد؛ در نبود آن fail-closed | `dns_pool_all_direct`؛ `dns_pool_unavailable` در نبود pool | نه |
| systemd-resolved per-link / LAN resolver / app DoH | شبیه‌سازی source-faithful: IPv4 UDP bypass مستقیم، IPv6 UDP recapture، TCP failure؛ LAN bypass؛ app/browser DoH بیرون؛ DNS سیستم تغییر نمی‌کند | warning/مستندات پوشش؛ R-41 | برای IPv4 UDP/LAN بیرون از سوئیچ؛ باید صادقانه مستند شود |

### ۱۲.۷ پذیرش A25 (نام کاری `A-DNS`؛ تأییدشده ۲۰۲۶-۱۲-۱۹)

> **سابقهٔ منتشرشدهٔ `v1.29.0`:** این جدول رفتار همان release را ثبت می‌کند
> (از جمله رد hostname و redirect به‌عنوان شکست). بازنگری بعدی D82/A27 در
> `§۱۲.۹` و A27 `requirements.md` آمده و برای milestone بعد بر بندهای متعارض
> این جدول مقدم است؛ اعداد/محدودیت‌های این بخش حفظ می‌شوند.

| # | check حداقلی |
| --- | --- |
| 1 | پیش‌فرض خاموش: بدون forwarder/listener خدمت‌دهندهٔ DNS (سوکت relay در حالت خاموش فقط inert و drop/refuse بدون parse/forward/log)، بدون تغییر DNS سیستم، TCP/UDP 53 مستقیم مثل فاز اول؛ hash فایل `/etc/resolv.conf` بدون تغییر |
| 2 | روشن + resolver معتبر IP-literal DoH: DNS ضبط‌شدهٔ UDP/TCP، A/AAAA، IPv4/IPv6 از pool حل می‌شود؛ resolver مستقیم صفر query canary می‌بیند؛ exit فقط TLS به resolver می‌بیند نه نام query |
| 3 | pool/exit مرده: SERVFAIL یا خطای fail-closed ثابت، صفر canary مستقیم، بدون fallback بی‌صدا؛ بدون cache هیچ پنجرهٔ پاسخ کهنه/قبلی نیست |
| 4 | NXDOMAIN/NODATA، پاسخ malformed/mismatched، ID/question mismatch، redirect، status/media-type بد، timeout و EDNS/truncation+TCP retry درست دسته‌بندی می‌شوند و state/cache را مسموم نمی‌کنند؛ رفتار query malformed با تست pin می‌شود |
| 5 | certificate/IP SAN نامعتبر fail-closed؛ بدون plaintext DNS/DoT/direct fallback؛ `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` transport اختصاصی DoH را منحرف نمی‌کنند (decoy proxy صفر hit)؛ تزریق GOAWAY/REFUSED_STREAM یک تلاش/اتصال و SERVFAIL نشان می‌دهد بدون replay خودکار HTTP/2 |
| 6 | `targeted`/`all-proxy`/`all-direct`/`stopped`: سوئیچ DNS مستقل از mode؛ stopped/TUN off مسیر را می‌بندند؛ warning `dns_pool_all_direct` دیده می‌شود |
| 7 | TUN off/on، تغییر mode و تغییر resolver مسیر را دوباره اعمال یا fail-closed می‌کنند (SERVFAIL در swap) و query را به resolver/exit دیگر replay نمی‌کنند؛ relay سرویس TUN و redirect outbound ثابت exercise می‌شوند و شکست bind relay (عدم شروع TUN/هیچ fallback direct) fail-closed است؛ `tun enable` و lease adopt با pool DNS مطلوب روی قاعدهٔ pool/fail-closed و بدون پنجرهٔ direct اولیه شروع می‌کنند؛ crash engine با TUN بالا fail-closed است؛ target مردهٔ TUN fail-closed است؛ پنجرهٔ ~۱٫۲s سرویس‌پایین طبق D29/R-25 limit ثبت‌شده است نه PASS fail-closed، و adopt پس از restart نباید پنجرهٔ direct تازه بسازد |
| 8 | D21 canary: هیچ qname/answer/resolver URL/exit در log/state/backup/status/tray/relay/`diagnose`/`doctor`/helper diagnostics output نیست؛ cache persist نمی‌شود (در صورت تصویب آینده فقط حافظه) |
| 9 | D13: تغییر switch/resolver اتصال upstream DNS را می‌بندد و query in-flight را cancel می‌کند؛ بعد از تغییر resolver/exit قدیمی استفاده نمی‌شود؛ اتصال‌های غیرDNS تحت مدل بدون bump `PolicyVersion` دست‌نخورده می‌مانند |
| 10 | listenerهای loopback فقط source loopback را می‌پذیرند؛ سقف size/concurrency/queue/rate اعمال می‌شود؛ recursion غیرloopback نیست؛ relay log دادهٔ query ندارد؛ خطاها مقصد ندارند |
| 11 | CLI/status: config قدیمی `false` decode می‌کند؛ JSON/text status، warningها (فقط در `status.warnings` سطح بالا و نه `status.dns.warnings`)، exit codeها و downgrade مطابق قرارداد؛ backup/restore فقط `State` را پوشش می‌دهد و Config (شامل resolver/switch) را تغییر نمی‌دهد؛ `status.tun.dns` برابر `direct\|pool\|unavailable` است و هرگز state ناشناخته را direct پنهان نمی‌کند |
| 12 | URL با hostname رد می‌شود (حالت hostname در این milestone پذیرفته نشده) و IP-literal تنها شکل پذیرفته است؛ path خالی/`/` = `/dns-query` و query string رد؛ IP پیش از قوانین IPv4 `Unmap`/normalize می‌شود (IPv4-mapped مثل `::ffff:127.0.0.1` رد) و `0.0.0.0/8`/loopback/link-local/multicast/zoned و site-local `fec0::/10`/IPv4-compatible `::/96` رد؛ ECS اضافه نمی‌شود؛ EDNS/ECS کلاینت و سقف پاسخ UDP (`min(client,1232)`/TC) طبق pin رفتار می‌کنند |
| 13 | پوشش صادقانه: شبیه‌سازی source-faithful systemd-resolved per-link (IPv4 UDP bypass مستقیم، IPv6 UDP recapture، TCP failure)، LAN resolver bypass و DoH برنامه/مرورگر بیرون از capture تحت D15/D29 ثبت می‌شود؛ integration با systemd-resolved در این milestone انجام نمی‌شود |
| 14 | verification این milestone فقط با fixture محلی/container loopback است و هیچ resolver عمومی یا real-exit probe ندارد؛ آن نمونه پلهٔ گیت‌شدهٔ جدا با مجوز صریح است. relay سرویس TUN، swap زندهٔ `tun.configure` و lease-adopt در R16-I-1A..F runtime-proven شدند |

### ۱۲.۸ مهاجرت، rollback، سازگاری و downgrade

- **مهاجرت (این batch در زمان D80):** فقط config additive بود و schema روی `2`
  (بدون bump) ماند؛ فایل config قدیمی کلیدهای جدید را نادیده می‌گیرد و
  `false`/خالی decode می‌کند. از D89 schema فعلی ۳ است و `engine_external` حذف
  می‌شود؛ فایل schema 1/2 با stamp 3 در حافظه خوانده و در نوشتن بعدی schema 3
  می‌شود. state migration D89 فقط version stamp است.
  lease سرویس TUN فیلدهای DNS mode معتبر، target loopback سرویس relay، target
  loopback forwarder engine و توکن `desired` سازگار fail-closed را با
  capability/version check می‌گیرد: وقتی DNS pool مطلوب است `desired` خارج از
  `on|off` (مثلاً `on-pool`) نوشته می‌شود تا helper قدیمی که فقط `on|off` را
  می‌پذیرد آن را adopt نکند؛ lease فاز اول `desired=on` می‌ماند. sanitizer import
  بدون تغییر.
- **Rollback:** `routelatch dns off` DNS را به direct برمی‌گرداند، forwarder را
  متوقف می‌کند و سوکت‌های relay را برای عمر core inert نگه می‌دارد (یا با TUN
  off/Quit می‌بندد)، cache آینده را پاک می‌کند و DNS سیستم را دست نمی‌زند؛ حذف
  `dns_resolver` اختیاری است.
- **Backup/restore:** backup فعلی فقط `State` را می‌گیرد، نه `Config`؛ پس
  `dns_via_pool`/`dns_resolver` در backup نیستند و restore، config زنده را دست
  نمی‌زند. هیچ cache/query history در backup نیست. این محدودیت صادقانه مستند
  می‌شود و قابلیت config-backup تازه‌ای اضافه نمی‌شود (R-43).
- **Downgrade/version skew:** build قدیمی v2 (schema 2) schema 3 نوشته‌شده توسط
  D89 را fail-closed رد می‌کند (`§۴.۵`)؛ پس downgrade پس از نوشتن config/state جدید
  بدون بازگرداندن فایل‌های schema 2 ممکن نیست. اگر فایل‌ها هنوز schema 2 باشند،
  build قدیمی کلیدهای DNS جدید را نادیده می‌گیرد و DNS مستقیم اجرا می‌کند، پس
  downgrade با `dns_via_pool=true` **fail-closed نیست**؛ کاربر باید پیش از تعویض
  باینری `dns off` کند یا مطمئن شود wish pool ندارد. build قدیمی‌تر از schema 2
  هم fail-closed است. کنترل جدید برای DNS خاموش فیلدهای DNS را از
  `tun.enable`/`tun.configure` حذف می‌کند تا helper قدیمی (که برای فیلد جدید با
  `DisallowUnknownFields` پاسخ `bad_request` می‌دهد) TUN فاز اول را ادامه دهد؛
  engine پاسخ `bad_request` helper قدیمی به فیلد DNS جدید را
  `unsupported`/`dns_pool_unsupported` می‌کند، نه direct. helper جدید فیلدهای DNS
  حذف‌شده را فقط وقتی legacy/فاز اول تفسیر می‌کند که lease/desire نیاز pool نداشته
  باشد؛ در غیر این صورت fail-closed می‌ماند. helper قدیمی نمی‌تواند lease pool را
  adopt کند چون `readLease` فقط `desired=on|off` را می‌پذیرد و lease pool از توکن
  خارج از این مجموعه (`on-pool`) استفاده می‌کند (§۱۲.۳.۹). engine جدید
  capability helper را پیش از ادعای pool می‌سنجد و version skew را
  `dns_pool_unsupported` می‌دهد.
- **بدون تغییر root/system (به‌جز تازه‌سازی helper):** این قابلیت هیچ
  unit/tmpfiles/firewall/`/etc/resolv.conf`/root-CA جدیدی اضافه نمی‌کند. قرارداد
  helper TUN یک DNS mode/target معتبر loopback (و فیلدهای lease) از طریق
  `tun.enable`/`tun.configure` می‌گیرد؛ relay یک listener loopback غیرprivileged
  متعلق به همان UID سرویس TUN است. چون کپی root-owned helper در
  `/usr/libexec/routelatch/` با upgrade جایگزین نمی‌شود، کاربران TUN موجود باید
  پس از ارتقا `sudo routelatch tun setup` را دوباره اجرا کنند و یادداشت انتشار
  این batch طبق D60 باید بخش `## Post-install / migration commands` را با همین
  دستور برای حالت TUN (یوزر فراخوان/دادهٔ همان نصب) داشته باشد.

### ۱۲.۹ به‌روزرسانی D82/A27: hostname resolver، server-name override و bounded redirectها (۲۰۲۶-۱۲-۲۴؛ پیاده/اثبات‌شده در A..D؛ ۲۰۲۶-۱۲-۲۵)

**وضعیت و رابطه با سابقه:** این بخش قرارداد تطبیقی بعد از `v1.29.0` را ثبت
می‌کند؛ `§۱۲.۱–§۱۲.۸` و A25 سابقهٔ منتشرشدهٔ `v1.29.0` (IP-literal-only و
بدون redirect) هستند و حذف/بازنویسی نمی‌شوند. هرجا این بخش با §۱۲.۱–§۱۲.۸
تعارض دارد، برای milestone بعد از `v1.29.0` این بخش حاکم است. طرح مرجع
`docs/r16-i-3-dns-followup.md`، تصمیم D82 و پذیرش A27 در
`docs/requirements.md` است. **وضعیت پیاده‌سازی:** شاهد ثبت‌شده/نهایی A..D با
fixture محلی/loopback و کانتینرهای گیت‌شدهٔ ایزوله runtime-اثبات شد
(`spike/tun/evidence/r16i3-2026-12-25/`؛ ۸۱۲ PASS/۰ FAIL/۰ BLOCKED؛ full suite
overlay ۳۴ پکیج ok با ۵ no-test)؛ یک اجرای اولیهٔ گیت‌شدهٔ host پیش از اعمال
گارد lease زندهٔ helper را موقتاً on-pool کرد و بلافاصله با `dns off` به
direct/on برگشت (بدون تغییر host config/network/`/etc/resolv.conf`؛
`RESULTS.md` «Host incident disclosure and guard»)؛ بازبینی مستقل A..D `Ready`
و تست مستقل PASS شد؛ E مستندات نهایی/آمادگی انتشار است و `v1.30.0` در
۲۰۲۶-۱۲-۲۶ منتشر شد (commit `ae0aadc`، annotated tag `42bc9ba9…`، ۱۷ دارایی؛
آخرین انتشار عمومی `v1.30.0`). گیت بازبینی مستقل
spec پیش از کد گذشت و نبود تغییر helper/wire/lease از `v1.29.0` تأیید شد.

#### ۱۲.۹.۱ مدل، URL و hostname

- **قواعد مشترک URL:** scheme دقیقاً lowercase `https`؛ فقط HTTPS؛ userinfo/
  credential، query (حتی `?` خالی)، fragment (حتی `#` خالی)، backslash،
  whitespace/control byte و zone رد می‌شوند؛ URL نباید `?`/`#`/`\` در هیچ‌جا
  داشته باشد. port اختیاری decimal در `1..65535`؛ غایب یعنی `443` و port صریح
  در URL canonical حفظ می‌شود. path باید خالی یا با `/` شروع شود و هر `%` باید
  escape معتبر `%XX` باشد؛ **قاعدهٔ واحد و normative canonical path** برای URL
  تنظیم‌شده و هر redirect target، هم برای request target واقعی و هم کلید visited:
  از RFC 3986 escaped path (بدون percent-decoding) شروع کن؛ RFC 3986 §5.2.4
  `remove_dot_segments` را فقط روی segmentهای literal `.`/`..` اجرا کن (dot یا
  slash با percent-encoding مثل `%2e`/`%2f` بایت معمولی segment می‌مانند و هرگز
  dot segment یا جداکننده محسوب نمی‌شوند)؛ hex هر `%XX` را uppercase کن بی‌آنکه
  escapeها decode یا کاراکترها دوباره encode شوند؛ trailing slash را حفظ کن
  (معنادار است و جز خروجی `remove_dot_segments` اضافه/حذف نمی‌شود، مثلاً `/a/.`
  به `/a/` می‌شود)؛ بعد از حذف dot segment، path خالی یا دقیقاً `/` به
  `/dns-query` default می‌شود و در غیر این صورت همان نتیجه استفاده می‌شود.
  forwarder همین path canonical را در request target می‌فرستد و visited key
  دقیقاً همین path را نگه می‌دارد؛ normalization دومی وجود ندارد. IP-literal و
  قوانین آدرس موجود §۱۲.۲ بدون تغییرند: IPv4 dotted-quad
  یا IPv6 bracket‌شده، بعد از Unmap، reject بازه‌های loopback/link-local/
  unspecified/multicast/zone/special-use؛ RFC1918/ULA و documentation مثل قبل
  پذیرفته می‌مانند.
- **grammar دقیق hostname resolver:** فقط ASCII؛ IDNA/Unicode mapping انجام
  نمی‌شود و بایت غیرASCII/percent-encoded/ظاهر Unicode رد می‌شود. labelهای
  جداشده با `.`، بدون dot ابتدا/انتها و بدون label خالی (dot تکراری)، حداقل دو
  label؛ هر label ۱–۶۳ بایت و کل host حداکثر ۲۵۳ بایت؛ هر label فقط
  `A-Z a-z 0-9 -` و نه با `-` شروع/تمام شود. label آخر نباید تماماً رقمی باشد
  (پس shorthand عددی/dotted-quad شبیه hostname رد و IPv4 باید literal باشد)؛
  `localhost` و نام تک‌label رد می‌شوند. A-label مثل `xn--...` فقط به‌عنوان
  label متنی ASCII پذیرفته می‌شود و معنای punycode آن decode/بررسی نمی‌شود.
  حروف بزرگ برای config canonical، SNI، certificate verification، HTTP
  authority و destination ارسالی به pool به lowercase canonical می‌شوند.
  validation هیچ DNS lookup انجام نمی‌دهد. approved-destination/public-suffix
  روی hostname resolver اعمال نمی‌شود (config صریح کاربر است، نه routing rule).
- **حفظ مرز:** default همچنان خاموش، بدون resolver پیش‌فرض، DoH-only (بدون
  DoT/DoQ/plain DNS/TCP از pool)، بدون FakeIP، بدون cache، بدون local/system
  DNS و بدون integration با systemd-resolved. resolver/redirect target فقط از
  exception DNS-egress و selector/fence فعلی pool dial می‌شود و در شکست هرگز
  direct یا resolver/exit دیگر را امتحان نمی‌کند.

#### ۱۲.۹.۲ hostname resolver از طریق pool/exit

- وقتی host یک resolver معتبر hostname است، dial آن به‌عنوان **domain
  destination** (`DestDomain`) انجام می‌شود: `internal/pool` / `DialDNS` و
  مسیر control که destination را می‌سازد باید زیر exception DNS-egress هر دو
  `DestIP` و `DestDomain` معتبر را بپذیرند. Dial همان selector و policy fence
  فعلی را به کار می‌برد، health/ranking/selection را نمی‌خواند یا تغییر
  نمی‌دهد و در شکست direct/exit/resolver جایگزین یا replay ندارد.
- resolution فقط در exit انجام می‌شود؛ engine و هیچ کتابخانه/Go resolver/OS
  resolver محلی نباید hostname را روی host حل کند. تست canary محلی/loopback
  باید نبود lookup محلی را نشان دهد. exit نام resolver (و SNI روی wire) را
  به‌عنوان destination می‌بیند که باید حل کند؛ resolver query و exit را
  می‌بیند. این یک تصمیم صریح trust است و پوشش/حفاظت خارج از این مسیر را
  ادعا نمی‌کند.
- TLS certificate verification و SNI از hostname استفاده می‌کنند و HTTP
  `Host` / `:authority` برابر hostname (با `:port` وقتی port مؤثر ۴۴۳ نیست)
  است؛ path همان مسیر request target می‌ماند. تغییر resolver/selector/exit/
  policy queryهای in-flight را cancel و اتصال‌های upstream را می‌بندد؛ hop
  redirect روی شکست به resolver/exit دیگر retry نمی‌شود.

#### ۱۲.۹.۳ `dns_resolver_server_name` (override اختیاری)

- **شکل config:** فیلد additive `contract.Config` با JSON
  `"dns_resolver_server_name"` (`omitempty`؛ پیش‌فرض خالی/غایب) و کلید CLI
  `dns.resolver_server_name`؛ در زمان افزوده‌شدن `schema_version` روی `2` ماند
  (D89 اکنون schema فعلی را ۳ کرده است). نام فیلد
  داخلی Go اختیار پیاده‌سازی است ولی این دو نام بیرونی normativeاند.
- **اعتبارسنجی:** غیرخالی باید DNS hostname با همان grammar دقیق §۱۲.۹.۱ و
  lowercase canonical و حداکثر ۲۵۳ بایت باشد؛ IP literal (v4 یا v6 با/بدون
  bracket) رد می‌شود. فقط وقتی `dns_resolver` یک URL معتبر IP-literal است معنا
  دارد: مقدار غیرخالی با resolver غایب/نامعتبر یا hostname با usage error
  ثابت بدون echo مقدار رد می‌شود.
- **معنا:** با IP-literal و override معتبر، TCP destination همان IP
  تنظیم‌شده از pool می‌ماند، اما TLS certificate verification و SNI برابر
  server name است و HTTP `Host`/`:authority` همان name (با `:port` غیر443) است؛
  گواهی resolver باید این name را پوشش دهد و شکست همان مسیر
  `dns_resolver_tls_invalid` است. با IP-literal و override غایب، رفتار قبلی
  §۱۲.۲/§۱۲.۳ حفظ می‌شود: بررسی IP SAN، بدون SNI و authority به‌شکل IP. با
  hostname URL هیچ override پذیرفته نیست چون hostname خودش SNI/cert/Host را
  تعیین می‌کند.
- **default، پاک‌کردن و تغییر:** پیش‌فرض غایب/خالی است؛ configهای قدیمی بدون
  فیلد بدون تغییر decode می‌شوند. مقدار نامعتبر persistشده (ویرایش دستی/config
  کهنه) در store رد نمی‌شود اما ترکیب resolver/server-name `invalid` می‌شود و
  DNS fail-closed با `dns_resolver_invalid` و قاعدهٔ pool/relay را نگه می‌دارد؛
  هرگز override را بی‌صدا نادیده نمی‌گیرد یا به IP-SAN/بدون-SNI برنمی‌گردد.
  `config set dns.resolver_server_name ''` (یا clear معادل در منوی ترمینال یا
  dialog «Set resolver server name…» در tray با ورودی خالی، D91) همیشه پذیرفته و idempotent است: با IP-literal به رفتار
  بدون-override برمی‌گردد و با hostname URL از قبل غایب است. تغییر مقدار یا
  پاک‌کردن از مسیر صریح apply/invalidation DNS استفاده می‌کند: اعتبارسنجی کل
  ترکیب، cancel queryهای in-flight، بستن اتصال‌های upstream قدیمی،
  `dns.state=applying` در swap بدون پنجرهٔ direct، سپس پارامترهای اتصال/TLS
  تازه؛ `PolicyVersion` بالا نمی‌رود و اتصال‌های غیرDNS بسته نمی‌شوند.
- **تغییر resolver:** تغییر `dns.resolver` به hostname URL وقتی
  `dns_resolver_server_name` غیرخالی ذخیره است رد می‌شود (usage error، بدون
  تغییر؛ کاربر باید اول override را پاک کند). تغییر URL IP-literal به
  IP-literal دیگر override معتبر را حفظ و روی IP جدید اعمال می‌کند؛ تغییر از
  hostname URL به IP-literal override را غایب نگه می‌دارد. هر تغییر پذیرفته‌شده
  به‌صورت atomic و با اعتبارسنجی کل جفت اعمال می‌شود.
- **D21:** هر دو `dns_resolver` و `dns_resolver_server_name` فقط در Config
  ذخیره و فقط با `config get` صریح نمایش داده می‌شوند؛ `config set` حتی JSON
  هیچ‌کدام را echo نمی‌کند؛ status/dns status/tray/log/state/lease/backup/
  diagnostics/`diagnose`/`doctor`/helper output هرگز مقدار یا hostname/URL/
  query/destination/exit را ندارند. server name به‌عنوان SNI به exit و
  authority به resolver می‌رسد که واقعیت مرز شبکه است، نه استثنای logging.
  تست‌های leak D21 باید هر دو مقدار را پوشش دهند. backup/restore همچنان فقط
  State است و Config را دست نمی‌زند.

#### ۱۲.۹.۴ دنبال‌کردن bounded redirectها

- **روش/سقف:** forwarder خودش hop loop را اجرا می‌کند و نباید سیاست redirect
  خودکار `http.Client` را به کار برد. فقط HTTP `301/302/303/307/308` دنبال
  می‌شود، حداکثر **سه redirect دنبال‌شده برای هر query** (یک درخواست اولیه +
  حداکثر سه hop؛ حداکثر چهار درخواست HTTP)؛ redirect چهارم پاسخ شکست است، نه
  hop قابل‌دنبال‌کردن؛ دیگر 3xxها دنبال نمی‌شوند.
- **متد/بدنه/timeout:** هر hop یک `POST` با همان wire bytes query (همان client
  ID بازنویسی‌شده به `0`)، `Content-Type`/`Accept: application/dns-message` و
  همان content length است؛ متد و body در همهٔ statusها حفظ می‌شود و body برای
  هر hop به‌صورت reader یک‌بارمصرف تازه ساخته می‌شود (`GetBody=nil`، بدون
  reader مشترک مصرف‌شده). body پاسخ redirect parse نمی‌شود، bounded/discard و
  اتصال بسته می‌شود. همهٔ hopها همان یک timeout کران‌دار query (۳–۴ ثانیه) و
  همان یک logical attempt را sharing می‌کنند؛ hop timeout تازه نمی‌گیرد؛
  گذشت deadline قبل/در hop آن query را شکست می‌دهد. retry اضافه، retry خطای
  redirect، resolver/exit جایگزین، cache و serve-stale وجود ندارد.
- **اتصال/TLS تازه:** هر hop اتصال و TLS handshake/certificate verification
  تازه از همان مسیر pool/DNS-egress باز می‌کند؛ اتصال بین hopها reuse نمی‌شود،
  HTTP/2 connection coalescing استفاده نمی‌شود و client TLS session cache
  خالی/nil است تا resumption verification تازه را رد نکند. شکست هر hop
  (pool/exit، TLS، timeout یا HTTP) کل query را SERVFAIL می‌کند و هرگز direct/
  resolver/exit دیگر/hop قبلی را retry نمی‌کند.
- **Location/URL target:** پاسخ redirect باید دقیقاً یک هدر غیرخالی `Location`
  (پس از trim فضای اختیاری HTTP) داشته باشد؛ غایب/خالی/چندگانه، control
  character یا URL نامعتبر fail-closed است. `Location` نسبی طبق RFC 3986 §5.2
  نسبت به URL درخواست canonical فعلی حل می‌شود (شامل absolute-path، network-path
  و حذف dot-segment). URL مطلق حاصل (برای `Location` مطلق هم) باید همان
  اعتبارسنجی §۱۲.۹.۱ را بگذراند: فقط `https`؛ بدون
  userinfo/credentials/query (حتی خالی)/fragment (حتی خالی)/whitespace/control/
  backslash؛ port اختیاری `1..65535` (پیش‌فرض 443)؛ یا IP literal مجاز با همان
  قوانین §۱۲.۲ یا hostname معتبر با grammar §۱۲.۹.۱؛ path باید خالی یا با `/`
  شروع شود و هر `%` escape معتبر باشد. پس از validation همان قاعدهٔ واحد
  canonical path §۱۲.۹.۱ اعمال می‌شود (idempotent پس از حل RFC 3986) و همان path
  هم در request target و هم در visited key استفاده می‌شود. `http`، scheme
  غیرHTTPS، IP در بازهٔ ممنوع، shorthand عددی hostname و hostname نامعتبر پیش از
  هر درخواست رد می‌شوند. query/fragment روی redirect target نیز رد می‌شوند
  (قرارداد resolver query/fragment ندارد و پذیرش URL سمت‌سرور سطح metadata/D21
  مبهم بدون نیاز محصول نمی‌سازد).
- **server-name override روی redirect:** `dns_resolver_server_name` فقط برای
  origin اولیهٔ IP-literal تنظیم‌شده (scheme canonical + IP + effective port)
  است؛ برای redirect relative/same-origin که دقیقاً همان origin را نگه می‌دارد
  الزاماً اعمال می‌شود تا path redirect هویت TLS را از دست ندهد و هرگز به
  host/IP/port متفاوت اعمال نمی‌شود. target hostname از hostname خودش برای SNI/cert/
  authority استفاده می‌کند؛ target IP-literal غیر از همان origin اولیه رفتار
  IP-SAN/no-SNI/بدون-override را دارد. هر target همچنان اتصال و verification
  تازه می‌گیرد.
- **Visited/loop:** مجموعهٔ canonical URLهای بازدیدشده از URL اولیهٔ resolver
  (پس از canonicalization §۱۲.۹.۱) شروع می‌شود. کلید canonical شامل `https`،
  hostname lowercase یا IP canonical، effective port (غایب=443)، همان path
  canonical واحد §۱۲.۹.۱ (dot-segment-normalized escaped path، hex uppercase
  برای percent-encoding، trailing slash معنادار، و نتیجهٔ خالی/`/` با default
  `/dns-query`) و بدون query/fragment است. همان path canonical در request target
  اولیه و هر redirect target فرستاده می‌شود. پیش از درخواست target، اگر کلیدش
  در visited باشد، loop fail-closed است؛ self redirect یا `A → B → A` رد
  می‌شوند و درخواست اضافه‌ای فرستاده نمی‌شود. visited فقط per query و کران‌دار
  با سقف سه hop است.
- **مرز trust:** resolver تنظیم‌شده می‌تواند query را به target مجاز دیگری
  (hostname یا IP) redirect کند و query به آنجا از طریق pool/exit می‌رود. این
  تصمیم resolver مورد اعتماد کاربر است؛ محصول target را با approved-destination
  فیلتر نمی‌کند و مانع disclosure کنترل‌شدهٔ resolver نمی‌شود. exit target
  hostname/IP و SNI hop را می‌بیند و target query را دریافت می‌کند. هیچ URL/
  Location/target در log/state/backup/status/query metadata ذخیره یا نمایش
  نمی‌شود (D21).

#### ۱۲.۹.۵ خطا، status، CLI/menu و warning

- **دلیل ثابت جدید:** `dns_resolver_redirect_invalid` به مجموعهٔ دلیل‌های
  ثابت §۱۲.۵ اضافه می‌شود و فقط برای redirect با `Location` غایب/چندگانه/خالی،
  target نامعتبر/غیرHTTPS/query/fragment/userinfo/بازهٔ ممنوع، سقف hop یا loop
  استفاده می‌شود؛ SERVFAIL و بدون URL/Location/query/target در خروجی. target
  معتبری که dial/timeout آن شکست بخورد همان `dns_pool_unavailable` و شکست
  گواهی/IP-SAN/SNI همان `dns_resolver_tls_invalid` است؛ status/media-type بد،
  پاسخ malformed/mismatched و خطاهای پروتکل upstream نگاشت ثابت قبلی را
  دارند. هیچ شکستی retry/cache/direct نمی‌شود. config persistشدهٔ نامعتبر
  (شامل override نامعتبر یا non-empty override با resolver hostname/غایب/
  نامعتبر) همچنان `dns_resolver_invalid` است، نه خطای redirect.
- **status/resolver:** شکل `status.dns`، `status.tun.dns`، warnings سطح بالا،
  wrapper `{dns, warnings}` در `dns status`، رندر tray و exit codeها مثل
  §۱۲.۵ می‌مانند (فقط `dns_resolver_redirect_invalid` مجاز اضافه می‌شود).
  enum `status.dns.resolver` (`configured|missing|invalid`) از کل جفت مشتق
  می‌شود: `missing` فقط وقتی هر دو خالی‌اند؛ `invalid` وقتی URL نامعتبر است یا
  override نامعتبر است یا override غیرخالی با resolver غایب/نامعتبر/hostname
  جفت شده؛ `configured` برای IP-literal معتبر با override غایب/معتبر یا
  hostname معتبر با override غایب. هیچ فیلد عمومی جدید یا مقدار URL/hostname/
  server-name اضافه نمی‌شود. `dns on` کل جفت را پیش از commit اعتبارسنجی
  می‌کند؛ جفت نامعتبر persistشده با desired=pool و TUN فعال قاعدهٔ pool/relay
  را نگه می‌دارد و `dns_resolver_invalid`/`actual=unavailable`/`state=error`
  می‌دهد.
- **CLI/menu/help:** سطح فرمان فقط `config set dns.resolver <url>` و
  `config set dns.resolver_server_name <hostname|''>` (به‌علاوه `dns on|off|
  status` موجود) است؛ هر دو مسیر apply/invalidation معتبر صریح دارند و از
  قوانین تغییر config عمومی bypass نمی‌کنند. help باید hostname URL، قاعدهٔ
  IP-literal-only override، پاک‌کردن با رشتهٔ خالی، سقف redirect و دلیل ثابت
  جدید را توضیح دهد. Terminal menu پرامپت resolver و پرامپت set/clear معادل
  server-name دارد؛ D91 همین دو ورودی را با dialog بومی به tray هم اضافه کرد
  (ورودی خالی = clear) و tray همچنان این مقادیر را نمایش نمی‌دهد و مقدار dialog
  فقط به management request می‌رود (D21).
- **Persistence/compat:** در زمان افزوده‌شدن این follow-up، config schema روی `2`
  ماند و فیلد جدید additive بود (D89 اکنون schema فعلی را ۳ کرده است).
  backup/restore فقط State است. state/lease/helper/wire contract تغییر نمی‌کند:
  سرویس TUN همان loopback target و `dns_mode=direct|pool` را می‌گیرد، lease
  token (`desired=on`/`on-pool`)، capability helper و فیلدهای `tun.enable`/
  `tun.configure` بدون تغییرند. downgrade به build قبل از D89 پس از فایل schema 3
  fail-closed است؛ روی فایل schema 2، downgrade مثل §۱۲.۵/§۱۲.۸ نیازمند `dns off`
  صریح پیش از تعویض باینری است چون build قدیمی فیلد ناشناخته را نادیده می‌گیرد و
  DNS مستقیم اجرا می‌کند؛ hostname URL/override فقط برای build حاوی این قابلیت
  معنا دارد. برای خود این follow-up هیچ مهاجرت/state schema change لازم نبود.
  **D60 (تصمیم ۲۰۲۶-۱۲-۲۶):** این follow-up هیچ تغییر helper/wire/lease
  ندارد (diff پس از `v1.29.0`/`e2720f5` تأیید کرد) و بنابراین یادداشت انتشار
  `v1.30.0` بخش `Post-install / migration commands` ندارد؛ نبود تغییر پیش از
  تگ در گیت انتشار بررسی شد و منتشرشده در ۲۰۲۶-۱۲-۲۶ فاقد این بخش است. فرض قدیمیِ نیاز به `sudo
  routelatch tun setup` از batch قبلی به این batch تعمیم داده نمی‌شود.

#### ۱۲.۹.۶ ماتریس افزوده و گیت‌های اثبات A27

| شرط | رفتار | status/warning | نشت/direct؟ |
| --- | --- | --- | --- |
| hostname resolver معتبر + exit/selector سالم | resolve فقط در exit به‌عنوان `DestDomain`؛ SNI/cert/Host از hostname | `resolver=configured`؛ status عادی | نه local DNS؛ exit نام/SNI را می‌بیند؛ resolver query را |
| hostname resolver + pool/exit مرده یا dial ناموفق | SERVFAIL بعد از timeout مشترک؛ بدون resolver/exit جایگزین/direct | `dns_pool_unavailable` | نه |
| IP resolver + override معتبر | dial به IP از pool؛ verify/SNI/Host از override | `resolver=configured`؛ مقدار نمایش داده نمی‌شود | exit IP+SNI؛ resolver authority/query |
| IP resolver بدون override | رفتار قبلی IP-SAN/no-SNI | `resolver=configured` | نه |
| override نامعتبر persistشده یا جفت بد | store load می‌کند؛ قاعده pool/relay می‌ماند؛ SERVFAIL؛ هرگز override نادیده یا direct | `dns_resolver_invalid`؛ روی TUN فعال `actual=unavailable`/`state=error` | نه |
| redirect معتبر ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ با `Location` معتبر و ≤۳ hop | POST/body تازه؛ اتصال/TLS تازه هر hop از pool؛ visited/timeout مشترک | نگاشت عادی؛ target در خروجی نیست | resolver می‌تواند query را هدایت کند؛ target query را می‌بیند؛ بدون local DNS/log |
| Location غایب/نامعتبر/غیرHTTPS/query/fragment/userinfo/loop/سقف | fail پیش از درخواست یا در loop/سقف؛ SERVFAIL؛ بدون retry | `dns_resolver_redirect_invalid` | بدون fallback direct |
| dial/TLS target redirect ناموفق | SERVFAIL کل query؛ بدون retry hop/exit دیگر | `dns_pool_unavailable` / `dns_resolver_tls_invalid` | نه |
| تغییر resolver/server-name در query | cancel in-flight، بستن همهٔ اتصال‌های hop upstream، swap اتمیک | `state=applying` در swap | بدون پنجرهٔ direct |
| skew باینری/helper | بدون تغییر helper/wire در این طرح؛ قوانین §۱۲.۸ برقرار | `dns_pool_unsupported` در صورت لزوم | downgrade نیازمند `dns off` |

A27 در `requirements.md` و §8 `docs/r16-i-3-dns-followup.md` همهٔ این رفتارها را
پوشش می‌دهد: unit/integration/race/full-suite، redaction/secret scan و
`git diff --check` برای کد؛ اثبات hostname resolution فقط با fixture
DNS/exit محلی/loopback، redirect/TLS فقط با HTTPS fixture محلی، و بدون resolver
عمومی/real-exit probe مگر با مجوز صریح جدا. شاهد و نتیجهٔ checkها در
`implementation-plan.md` ثبت شد (`spike/tun/evidence/r16i3-2026-12-25/`؛ ۸۱۲
PASS/۰ FAIL/۰ BLOCKED؛ full suite overlay ۳۴ پکیج ok با ۵ no-test؛ race/vet/
gofmt/bash -n تمیز؛ بازبینی مستقل `Ready` و تست مستقل PASS).
