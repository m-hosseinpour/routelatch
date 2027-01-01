# معماری و امنیت

طرح ۲۰۲۶-۱۱-۱۷. تصمیم‌های محصول در [نیازمندی‌ها](requirements.md) مرجع‌اند؛
قراردادهای اجرایی، اعداد و ماتریس‌ها در [قراردادها](contracts.md) هستند و این سند
فقط مرز اجزا و «چرا» را نگه می‌دارد. نسخه‌های pin و شاهدهای `T1` در
[تحقیق](research.md) و `spike/*/FINDINGS.md` ثبت شده‌اند.

## ۱. مرز مسئولیت‌ها

```text
CLI / منوی huh / tray control surface / GUI آینده
            │ management Unix socket + JSON (0600، SO_PEERCRED)
            │ (tray فقط برای quit/restart پیام lifecycle به supervisor می‌دهد)
            ▼
سرویس Go ── policy/state ── pool و probe ── پیشنهادها و شواهد
    │            ▲
    │        internal/contract  (تایپ‌ها و اینترفیس‌های مشترک، بدون منطق)
    │
    ├── HTTP/CONNECT با net/http و SOCKS5 با go-socks5
    │       └── registry: مقصد، مسیر، PolicyVersion، cancel/close
    │
    ├── مقصد مستقیم ── dialer مستقیم و DNS سیستم ── شبکه
    └── مقصد pool ── handoff به process جداگانهٔ Xray (D89، §۱۱) ── tag صریح ── خروجی ── مقصد
```

کد اختصاصی ما: سیاست، وضعیت، انتخاب خروجی، ثبت/قطع اتصال، sanitization و CLI.
پارس HTTP/SOCKS، VLESS/Trojan/VMess/Shadowsocks/XHTTP و رمزنگاری از کتابخانه‌های آماده می‌آیند.
یک مالک state وجود دارد؛ CLI وقتی سرویس بالاست فایل را مستقیم نمی‌نویسد.
همان سرویس تنها نویسندهٔ مجموعهٔ per-user محیط پروکسی سیستم هم هست (D49، §۱۰).

## ۲. اتصال کتابخانه‌ای و محدودیت‌های موتور

**کلاس اثبات، نه «Dial موفق».** `core.Dial` در ~۲۳µs با `nil` برمی‌گردد، در حالی که
مقصد ~۵۰۲ms بعد لمس می‌شود؛ با خروجی مرده هم همان `nil` و صفر تماس با مقصد دیده شد.
پس دو کلاس داریم: `ProofConfirmed` (reply خود خروجی SOCKS5/HTTP موفقیت را گزارش
می‌کند؛ assertion خروجی، نه تأیید مستقل) و `ProofAccepted` (VLESS/Trojan/VMess/
Shadowsocks: فقط dispatch پذیرفته شد). `2xx`/`0x00`
برای کلاس دوم هم فرستاده می‌شود، ولی همه‌جا «accepted، مقصد تأیید نشده» نامیده
می‌شود و هرگز «مقصد در دسترس است». نبود خروجی سالم، خطای روشن پیش از reply است و
هیچ fallback مستقیمی وجود ندارد (D11). جزئیات و جدول reply: `contracts.md §۲`.

**انتخاب خروجی در Go است، نه balancer هسته.** در T1 یک balancer خالی/بی‌تطبیق به
default handler رسید و direct شد (۱ تماس با مقصد). هر dial هسته یک tag صریح دارد و tag
غایب/مرده خطای typed می‌دهد؛ exitهای SOCKS5/HTTP را adapter خودمان (برای داشتن
`ProofConfirmed`) dial می‌کند و انتخابشان با exit id صریح است. outbound پیش‌فرض
کانفیگ هرگز direct نیست.

**`PoolDialDeadline` مرز dial نیست، مرز adapter است.** این عدد فقط handshake مسدود
adapter SOCKS5 را واقعاً می‌بندد؛ مسیر core پیش از تماس با خروجی برمی‌گردد، پس فاز dial
قابل مشاهده ندارد و یک session گیرکردهٔ core در مرحلهٔ تونل به `timeout` یا
`destination_unconfirmed` تبدیل می‌شود، نه به یک dial deadline.

**کتابخانه‌ها.** `goproxy v1.9.4` رد شد: پاسخ را بازنویسی می‌کند (reason/header/chunk)،
stream غیر-SSE را بافر می‌کند، بایت‌های pipelined CONNECT را گم می‌کند و یک GET را
روی اتصال reused بازپخش می‌کند. HTTP را با `net/http` خودمان می‌نویسیم: hijack،
dial، سپس `200`، سپس replay بایت‌های buffer. برای CONNECT مسیر pool، `200` از dial
موفق جدا شده و «تعهد» به اولین بایت مقصد بسته است: بایت‌های کلاینت تا سقف محدود
بافر و به exit جاری فرستاده می‌شوند و مرگ پیش از بایت اول با همان بایت‌ها روی exit
دیگری retry می‌شود (بدون ۲۰۰ دوم و بدون fallback مستقیم؛ `contracts.md §۲.۲`). SOCKS5 با
`go-socks5 v0.1.4` فقط با resolver بدون lookup (hostname تا خروجی حفظ می‌شود) و
`WithDialAndRequest`؛ BIND همیشه `0x07` می‌گیرد و UDP ASSOCIATE در
`udp_mode=off` صریحاً `0x07` و بدون سوکت UDP؛ در `on-block`/`on-fallback`
(§contracts ۱۱) همان listener یک relay کنترل‌شده و loopback-only دارد.
پیش‌فرض `on-block` است، نه «UDP کاملاً رد».

**چرخهٔ عمر موتور.** موتور مسیریابی Xray داخل process وجود ندارد (D89). یک process
جداگانهٔ Xray با یک inbound SOCKS احرازشدهٔ loopback به‌ازای هر exit تمام
outboundهای Xray-native را در هر دو مسیر عادی و probe سرو می‌کند؛ SOCKS5 با adapter
خودمان و hysteria2 با sidecar سرو می‌شود. tag هر exit پایدار است (`rl-<recordID>`)
و با تغییر mode/rule عوض نمی‌شود؛ تصمیم مقصد در registry است و `PolicyVersion` فقط
dialهای کهنه/exit حذف‌شده را fence می‌کند. هر Sync/تغییر exit مستلزم بازسازی کامل
config و restart همان process جداست؛ هیچ restart درون‌processی روی هسته‌ای که
بسته شده انجام نمی‌شود و warm transportهای process خارجی هرگز در registry یا
policy حساب نمی‌شوند. انتخاب عادی exit موتور را restart نمی‌کند. حالت «متوقف»
listenerها و process را می‌بندد؛ خروج از آن process جدید می‌خواهد. با `tun on/off`
process خارجی برای اعمال/حذف `sockopt.interface` جایگزین می‌شود، ولی process جدید
پیش از توقف قبلی آماده می‌شود و شکست آن پوشش را fail-closed نگه می‌دارد.

## ۳. سیاست مسیر و DNS

- یک مدل مقصد نوع‌دار و یک فهرست مشترک (D10): دامنهٔ دقیق، زیردامنهٔ انتخابی، IP و
  CIDR؛ بدون wildcard و بدون public suffixهای ICANN؛ پوشش کل namespaceهای
  private PSL فقط با قانون `domain_suffix` صریح (D46). operand پیش‌فرض ساخت
  `domain_suffix` در افزودن، تبدیل و پذیرش پیشنهاد، eTLD+1 بر پایهٔ بخش ICANN است
  و `--narrow`/`narrow_suffix` operand تایپ‌شده را نگه می‌دارد (D88). نرمال‌سازی و
  جدول ورودی‌های مرزی: `contracts.md §۱`.
- اولویت کلاس قبل از قانون: Self → Local → LAN → Bypass → Approved → Other. loopback،
  link-local و LAN همیشه direct هستند (D17) و هیچ قانونی آن‌ها را pool نمی‌کند؛
  Self فقط با پورت‌های listener پیکربندی‌شده (`routing.Config.SelfPorts`) شناخته
  می‌شود و loopback روی پورت دیگر Local است. تصمیم Self `policy_denied` گزارش
  می‌شود تا loop به listener خودمان پنهان نماند.
- فهرست `bypass` یک استثنای صریح کاربر است (D64): operandهای آن با همان
  normalization/اعتبارسنجی rule ذخیره می‌شوند، ولی بر rule تأییدشده اولویت دارند
  و در targeted و all-proxy مقصد را direct می‌کنند. در all-direct همه‌چیز direct
  است و در stopped هیچ مسیری باز نمی‌شود. تغییر bypass یک تغییر policy است:
  `PolicyVersion` بالا می‌رود و D13 اتصال‌های ناسازگار را می‌بندد.
- در targeted فقط تطبیق صریح pool است؛ IP نامشخص خارج از فهرست direct می‌ماند.
  hostname با قانون IP/CIDR مطابقت داده نمی‌شود، چون resolve نمی‌کنیم؛ همین
  محدودیت برای bypass هم برقرار است و یک دامنهٔ bypass فقط با هویت دامنه
  (CONNECT/SOCKS یا sniffing در TUN) مطابقت می‌کند.
- `bypass` هم TCP و هم UDP/QUIC را در بر می‌گیرد. در `on-block` یک مقصد
  bypass مستقیم می‌رود (نه fallback و نه دلیل `policy_fallback`)؛ بقیهٔ مقاصد
  تأییدشده همچنان fail-closed هستند. UDP خام بدون هویت دامنه فقط با entryهای
  IP/CIDR قابل تطبیق است.
- remote hostname تا خروجی حفظ می‌شود (D15)؛ مسیر مستقیم از resolver سیستم استفاده
  می‌کند. اگر مصرف‌کننده خودش hostname را resolve کند، تصمیم روی IP گرفته می‌شود و
  محدودیت در `status`/docs گفته می‌شود. reverse DNS، IP مشترک CDN و sniffing (خصوصاً
  با ECH) اثبات دامنه نیستند.
- IPv4-mapped IPv6، IP literal و پورت‌ها یکسان‌سازی می‌شوند؛ نبود پشتیبانی یک مسیر
  هرگز bypass مستقیم نمی‌سازد.
- در مدل پیش‌فرض DNS سیستم، firewall و TUN تغییر نمی‌کنند. پوشش TUN (D29، §۹)
  opt-in است و DNS سیستم و firewall را تغییر نمی‌دهد؛ فقط routeهای TUN و یک
  سرویس کمکی جدا اضافه می‌شوند. TPROXY/nftables/cgroup مسیر capture محصول نیستند
  (D68)؛ TUN تنها مسیر capture سیستم‌wide است.
- مشاهدهٔ passive پاسخ‌های plain DNS روی مسیر مستقیم TUN فقط نشانهٔ نمایشی
  IP→نام تولید می‌کند (D78، §۱۱)؛ مسیر DNS، resolver، سیاست مقصد و D15/D31
  تغییر نمی‌کنند و hint شاهد تشخیص یا ورودی مسیریابی نیست.
- سوئیچ جدا و opt-in **DNS-through-pool** (D80/R16-I-1) در ۲۰۲۶-۱۲-۱۹ تأیید شد و
  R16-I-1A..F آن در ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱ با fixture محلی پیاده/اثبات شد
  (R16-I-1G نهایی و بازبینی‌شده؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد)؛
  پیش‌فرض همچنان خاموش و DNS مستقیم است. مرز فنی
  آن (relay سرویس TUN و exception DNS-egress متعلق به engine/control) در §۹ آمده
  و قرارداد بدون تغییر در `contracts.md §۱۲` است. D15/D29 برای این milestone
  تغییر نمی‌کنند (بدون integration با systemd-resolved). **به‌روزرسانی D82
  (۲۰۲۶-۱۲-۲۴؛ پیاده/اثبات‌شده در R16-I-3A..D؛ ۲۰۲۶-۱۲-۲۵):** milestone بعد
  `R16-I-3` مرز resolver را با URL hostname (حل فقط در exit به‌عنوان
  `DestDomain` از همان exception DNS-egress، بدون DNS محلی/سیستم)، override
  اختیاری `dns_resolver_server_name` برای URL با IP-literal (SNI/گواهی/Host
  روی name در حالی که dial به IP است) و دنبال‌کردن bounded redirectها (حداکثر
  ۳ redirect، target با همان اعتبارسنجی HTTPS/آدرس و اتصال/TLS تازه در هر hop،
  سقف/shared timeout و fail-closed) گسترش داد؛ طرح در
  `docs/r16-i-3-dns-followup.md` و `contracts.md §۱۲.۹` است و helper/wire/lease
  یا رفتار پیش‌فرض DNS تغییر نکرده است (تأییدشده از diff پس از `v1.29.0`).
- تشخیص خودکار مقصد IP-literal را پیش از صف/پروب با `ip_literal` رد می‌کند
  تا از آدرس مشترک/چرخشی پیشنهاد مبهم ساخته نشود (D79، §۱۱)؛ `diagnose` و
  `proposals recheck` دستی برای IP همچنان کار می‌کنند.
- **ریجکت همیشگی پیشنهاد (D92).** registry پیشنهادها همچنان فقط حافظه‌ای است
  (D21)؛ فهرست صریح `RejectedProposal` (route با ID پایدار مقصد بدون پورت،
  unroute با ID پایدار قانون) تنها دادهٔ ماندگار این خانواده است و از طریق
  `Store.Mutate` در `state.json`/backup ذخیره می‌شود. `Service.NewService` و
  `restore` رکوردها را validate می‌کنند، orphanهای unroute را پس از حذف قانون
  prune می‌کنند و `rejected_proposals` در `policy_version`/مسیریابی دخالت ندارد.
  `diagnostics.Options.IsPermanentlyRejected` از snapshot زنده جلوگیری می‌کند
  (پیش از queue/probe با `permanently_rejected` و در `diagnose` دستی پس از probe
  با همان reason و بدون proposal)، registry با lookup اختیاری از reviving
  `Upsert`/`SuggestUnroute` می‌پرهیزد، و سرویس فهرست جدا
  `rejected_permanently` را با همان redaction نمای pool endpoint برمی‌گرداند.
  `proposals.unreject` فقط رکورد صریح را حذف می‌کند و clearها به آن دست نمی‌زنند.

## ۴. pool و سلامت

منبع → رکورد canonical → وضعیت اعتبار/اعتماد → شواهد سلامت → انتخاب خروجی. هویت از
تنظیمات اتصال می‌آید (hash)، نه عنوان یا منبع؛ یک لینک مشترک در دو اشتراک یک رکورد با
دو منبع است. وضعیت‌ها: invalid/unsupported/unknown/healthy/cooling؛ رکورد
skip-verify با دلیل `insecure_tls_removed` در `unsupported` می‌ماند.

- import فقط allow-list می‌سازد؛ root routing/dns/env/api/inbounds، script، مسیر فایل
  محلی و outbound dependency ناشناس دور ریخته یا رکورد رد می‌شود. XHTTP extra فقط
  به‌عنوان دادهٔ allow-listed می‌ماند. موفقیت config builder شاهد sandbox نیست.
  REALITY (تصمیم ۲۰۲۶-۱۲-۰۲) برای VLESS/Trojan روی `raw`/`gRPC`/`XHTTP` از همین
  allow-list است و فقط `pbk`/`sid`/`spx` و `fp`/`sni` را می‌آورد؛ ECH، mux،
  routing/DNS و تنظیمات سیستم همچنان پذیرفته نمی‌شوند و `allowInsecure`/pin با
  REALITY رد می‌شود. Shadowsocks و VMess (D58، همان تاریخ) هم از همین مسیر
  outbound Xray می‌آیند: SS فقط methodهای AEAD/SS2022 هستهٔ pin‌شده و بدون plugin،
  VMess فقط `alterId = 0` و cipherهای `auto`/`aes-128-gcm`/`chacha20-poly1305`؛
  `none`، method/cipher ناشناخته، plugin و `alterId` غیرصفر با reason مستقل رد
  می‌شوند و هیچ fallback یا تبدیل بی‌صدا وجود ندارد.
- refresh فقط با فرمان صریح؛ fetch محدود (۴MiB، ۳ redirect، ۳۰s) و commit اتمیک.
  خطای refresh/HTML/صفر رکورد، pool سالم قبلی را پاک نمی‌کند.
- سلامت: در targeted/all-proxy با target پیکربندی‌شده (پیش‌فرض مستند D41 یا انتخاب
  صریح کاربر) چرخهٔ خودکار egress-only است و healthy را می‌سازد و بازبینی می‌کند؛
  بدون target فقط transport (فقط endpoint خروجی) اجرا می‌شود و Healthy از استفادهٔ
  واقعی می‌آید. شواهد مثبت = بایت برگشتی یا handshake کامل؛ خطای مقصد در VLESS/Trojan
  قابل انتساب نیست و رکورد را cooling نمی‌کند، ولی دو شکست پیاپی بازبینی خودکار
  غیرقابل‌انتساب healthy را به unknown (نه cooling) می‌برد (D57). هیچ سقف healthy
  وجود ندارد؛ هر رکورد probeable غیرhealthy در حد بودجه promote می‌شود. در
  all-direct/stopped هیچ probe خودکار و هیچ مقایسهٔ پنهان مستقیم/پروکسی وجود ندارد
  (D09). تاریخ نمونه‌ها ring حافظه‌ای محدود است و فقط خلاصهٔ `ExitHealth` persist
  می‌شود؛ پس از restart سلامت از probeها دوباره یاد گرفته می‌شود. اعداد
  رتبه/cooldown: `contracts.md §۶`.
- v2rayN فقط به‌صورت فایل export‌شده و read-only؛ `guiNDB.db` در v1 خوانده نمی‌شود.

**مدل تأخیر/Reachable/Healthy (D36).** سه سطح از هم جدا می‌مانند: transport probe فقط
endpoint را لمس می‌کند، پس موفقیت آن `TransportLatencyMS`/`TransportSuccessAt` را
ثبت می‌کند، cooldown را پاک می‌کند و status را `unknown` نگه می‌دارد؛ همین ترکیب
`unknown` + شاهد endpoint در منو «Reachable · tcping checked» است (D84). شکست transport
شواهد endpoint قبلی را پاک می‌کند تا یک موفقیت کهنه exit را reachable نشان ندهد.
`healthy` فقط از egress اثبات‌شده (اولین بایت یا handshake کامل) می‌آید؛ transport
هرگز آن را نمی‌سازد. تأخیر نمایشی (tcping) آخرین RTT موفق endpoint است و برای exit سالمی که
هنوز نمونهٔ endpoint ندارد، EWMA خروجی به‌عنوان fallback خوانده می‌شود. real delay
نتیجهٔ probe egress از طریق exit به targetهای configure است (D84).

**چرخهٔ محدود (D35/D57).** انتخاب چرخه بر «بدون شاهد، سپس قدیمی‌ترین شاهد» استوار
است، نه یک cursor که با تغییر health می‌تواند رکوردی را جا بیندازد. هر چرخه حداکثر
۱۰۰ درخواست می‌سازد، فقط تا ۵ دقیقه شروع probe تازه را ادامه می‌دهد و با استخر کارگر
محدود به همان هم‌زمانی health (۲) اجرا می‌شود؛ آخرین probe در حال اجرا حداکثر یک
`ProbeTimeout` بعد تمام می‌شود، پس چرخه از فاصلهٔ ۱۰ دقیقه جلو نمی‌زند. timeout مؤثر
هر probe به نصف headroom فاصله/بودجه سقف می‌خورد. نتیجه در یک mutation منتشر
می‌شود و درخواست‌های شروع‌نشده دست‌نخورده برای چرخهٔ بعد می‌مانند. با target، صف
egress شامل healthy کهنه (بازبینی ۱۵دقیقه‌ای) و همهٔ رکوردهای غیرhealthy است و
healthy تازه کنار گذاشته می‌شود؛ بدون target، صف transport همان رفتار قبلی را دارد.
مسیر سریع ۳۰ثانیه‌ای وقتی رکورد غیرhealthy وجود دارد حداکثر ۴ egress probe اضافه
می‌کند تا promotion منتظر چرخهٔ ۱۰ دقیقه‌ای نماند؛ cooling دارای cooldown فعال را
به sweep/نگهبان واگذار می‌کند و backoff ۱۵دقیقه‌ای پس از دو شکست را وقتی healthy صفر
است اعمال نمی‌کند. نگهبان recovery از targetهای startup prober استفاده می‌کند تا با
config زندهٔ تغییرکرده probeی خارج از allow-list نسازد.

**هدف اثبات egress (D41).** `host:port` و `tcp://host:port` منتظر اولین بایت
downlink می‌مانند؛ `tls://host:port` یک handshake کامل با SNI=host و rootهای سیستم
انجام می‌دهد و هیچ درخواست یا بدنه‌ای نمی‌فرستد. target پیش از dial اعتبارسنجی
می‌شود (scheme ناشناخته، پورت ۰، شکل بد و IP نامشخص رد می‌شوند) و hostname بدون
resolve محلی به exit داده می‌شود. پیکربندی پیش‌فرض دو target فعال
`tls://cloudflare.com:443` و `tls://www.gstatic.com:443` دارد؛ فهرست صریحاً خالی
خالی می‌ماند و `config set probes.targets ''` پیش‌فرض‌ها را پاک می‌کند. این تغییر
آگاهانه invariant قبلی «اپ هرگز مقصد ثالث اختراع نمی‌کند» را به «مقصد پیش‌فرض
مستند، قابل‌مشاهده و قابل‌حذف، فقط handshake» تبدیل می‌کند؛ پیامد پذیرفته‌شده این
است که هر exit اسکن‌شده با آن دو endpoint تماس می‌گیرد.

## ۵. پیشنهادها و حریم خصوصی

شکست مستقیم واجد شرایط → probe محدود مستقل → پیشنهاد با دلیل و تازگی → تأیید/رد/بررسی
دوباره. درخواست شکست‌خورده بازپخش نمی‌شود و پیشنهاد هرگز خودش قانون نمی‌سازد.

اهلیت از سه شاهد مستقیم transport می‌آید: refused، timeout و DNS failure؛ افزون بر
آن‌ها استثناهای D85 (HTTP مستقیم ۴۰۳/۴۵۱ با تأیید pool) و D86 (شکست transport
در TLS مستقیم پس از TCP موفق، با تأیید pool) شاهدند. سایر HTTP statusها،
CAPTCHA، rate-limit، TLS alert/گواهی/پروتکل/نسخه/record نامعتبر، لغو، تغییر حالت،
EOF عادی (بیرون از handshake TLS) و هر خطای مسیر pool شاهد نیستند. یک `timeout` در handshake TLS پس از TCP موفق هم شاهد `timeout` است، وقتی
probe مستقل همین
سکوت را بازتولید کند؛ trigger آن یک observer بدون deadline روی
تونل direct هاست‌نامهٔ HTTPS است که تا ۱۰ ثانیه بایت مقصد نبیند و تونل را نمی‌بندد
(D61). برای timeoutهای متناوبی که probe مستقل بازتولید نمی‌کند (D81)، job خودکار تا
۳ دور probe مستقل را با فاصلهٔ ۱ ثانیه تکرار می‌کند و در اولین شاهد بازتولیدشده
متوقف می‌شود؛ اگر همهٔ دورها clean بودند، دو مشاهدهٔ `timeout` مجزا (coalescing هر
۵ ثانیه، پنجرهٔ ۱۰ دقیقه) پس از یک probe clean و نبود probe در جریان، evidence با
kind `observed_direct_timeout` می‌سازد که `probe_kind` خالی و `outcome=timeout` دارد
و note آن صریح می‌گوید probe مستقل شکست را بازتولید نکرد. clean یعنی همهٔ probeهای plan
موفق بوده‌اند (`tls_failure` clean نیست) و `diagnose`/`recheck` دستی هم همین حالت را
به‌روز/باطل می‌کند؛ پنجرهٔ ۱۰ دقیقه هنگام ثبت evidence دوباره اعمال می‌شود. probe خودکار
cooldown مقصد را ثبت نمی‌کند و `diagnose`/`recheck` دستی بر job خودکار همان مقصد
اولویت دارد (صف/در حال اجرا لغو و سپس probe دستی اجرا می‌شود)؛ cooldown ۶۰ثانیه‌ای
بین خودِ دستی‌ها حفظ است و تا پایان آن هیچ job خودکارِ همان مقصد اجرا نمی‌شود. ledger مشاهده‌ها فقط در
حافظه است (سقف ۶۴ ورودی، پاک‌شدن با disable/stop/close)، و در all-proxy/all-direct/
stopped، `diagnostics.enabled=false`، `pool_endpoint` و `ip_literal` هیچ مشاهده‌ای
evidence نمی‌شود. این جدول در `contracts.md §۳.۵` است و `ProbeResult.Eligible` تنها دروازهٔ
ساخت پیشنهاد probe-based است؛ پیشنهاد observation-based فقط از مسیر D81 (timeout
تکراری واجد شرایط + probe مستقل clean) می‌آید و `probe_kind` خالی دارد. تشخیص خودکار و دستی فقط در targeted معنا دارد: در all-proxy
مقایسهٔ مستقیم/پروکسی پنهان می‌شد و all-direct صریحاً حالت بدون پیشنهاد است، پس
هر دو از eligibility و `diagnose`/`recheck` با `PolicyDenied` رد می‌شوند و هیچ
پیشنهادی نمی‌سازند (D37). D21 با همین گیت و تست رگرسیون حالت‌های غیر targeted
دست‌نخورده می‌ماند.

**HTTP ۴۰۳/۴۵۱ مستقیم با تأیید pool (D85).** پاسخ HTTP داخل TLS است و بدون MITM
قابل مشاهده نیست؛ پس برای این مورد یک trigger مشاهده‌ای روی تونل direct دامنه:443
(شروع TLS record، مانند D61 ولی فوری) job تشخیصی جداگانه‌ای می‌سازد. این job با
`direct_http` یک TCP/TLS کامل (SNI و verification) به مقصد می‌زند و درخواست حداقلی
`GET /` (و در زنجیرهٔ redirect، مسیر Location) با User-Agent ثابت، `Connection: close`
و بدون cookie/auth/query/body می‌فرستد؛ طبق D93 پاسخ‌های ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ تا سه
hop با TLS تازه و فقط HTTPS:443/دامنهٔ واجد شرایط دنبال می‌شوند و Location نامعتبر/
غیرمجاز/loop/بیش از سقف `unconfirmed` غیرشاهد است. فقط status نهایی خوانده و اتصال
بسته می‌شود. ۴۰۳/۴۵۱ نهایی شاهد `direct_http_forbidden` با `http_status` برای دامنهٔ
اولیه است و همان مشاهدهٔ اول کافی است؛ سپس `pool_http` همان درخواست و همان زنجیرهٔ
redirect را با یک exit انتخاب‌شدهٔ فعلی pool و همان policy/fence و بدون تغییر
selection/health/ranking/cooldown/cooling تکرار می‌کند (از مسیر
فقط‌خواندنی `PreviewPoolDialer`، بدون تغییر `Selector.Current`/`switchedAt`/hook؛
کلید صف/cooldown آن از jobهای failure D61/D81 جداست تا آن مسیرها و ledger
مشاهده‌ها دست‌نخورده بمانند؛ cooldown خودکار HTTP مانع `diagnose`/`recheck` دستی
نیست و درخواست دستی job خودکار همان مقصد را لغو/کنار می‌گذارد؛ تغییر mode/rule/bypass/restore کار در جریان و مراحل
دستی را لغو می‌کند، اتصال preview تا پایان GET در هر I/O به همان PolicyVersion
fence است و bumpهایی که job را cancel نمی‌کنند (pool select/remove source/import
rollback) در I/O بعدی یا بازبینی نهایی/ثبت شاهد stale را رد می‌کنند) و فقط پاسخ HTTP
غیر۴۰۳/۴۵۱ نهایی با TLS کامل «قابل‌دسترس» است (حتی 404؛ redirect غیرقابل‌دنبال‌کردن accessible نیست). اگر pool هم
۴۰۳/۴۵۱ داد یا خطای pool/TLS/timeout/transport خورد، پیشنهادی ساخته نمی‌شود.
IP-literal، pool endpoint، approved/bypass، پورت غیر۴۴۳ و حالت‌های غیر targeted
خارج‌اند؛ `diagnose <host>:443` و `proposals recheck` دستی همین دو گام را اجرا
می‌کنند. Location/URL و hopهای redirect نه در evidence/attempts و نه در
log/state/backup/status ذخیره نمی‌شوند (D21)؛ هر hop حداکثر یک `GET` ثابت است و
مقصد proposal همان دامنهٔ اولیه می‌ماند. این مسیرهای D85/D86 تنها مسیرهای مجاز برای
فرستادن بایت برنامه در probe هستند و هیچ درخواست کاربر یا دادهٔ ورود replay نمی‌شود؛
D21 حفظ می‌شود (فقط حافظه؛ جز فهرست صریح ریجکت همیشگی D92 که از
پیشنهاد ردشده در state/backup ثبت می‌شود) و پذیرش همچنان دستی است.

**شکست transport در TLS مستقیم با تأیید pool (D86).** فیلترینگ شبکه‌ای می‌تواند
پیش از HTTP رخ دهد: TCP به IP/block-page یا مقصد وصل می‌شود ولی TLS handshake با
timeout، EOF، reset یا premature close قطع می‌شود، بدون TLS alert یا خطای
گواهی/پروتکل/نسخه/record (هشدار `close_notify` که Go آن را EOF می‌کند همان premature close است). probe `direct_http` این حالت را `outcome=tls_blocked`
(خام و غیر-Eligible؛ failure متناظر timeout یا tls_failureِ transport) گزارش
می‌کند و فقط اگر probe دوم فقط‌خواندنی `pool_http` از انتخاب فعلی pool با TLS کامل
و status نهایی HTTP غیر۴۰۳/۴۵۱ (حتی 404) در همان زنجیرهٔ redirect مجاز D93
accessible باشد، شاهد `direct_tls_blocked` با
`outcome=tls_blocked` و `probe_kind=direct_http` ساخته می‌شود. همین قرارداد
read-only/fence/PolicyVersion/cooldown جدا از D61/D81 و لغو با mode/rule/bypass/
restore/disable را دارد؛ pool ۴۰۳/۴۵۱ یا هر خطای pool/TLS/timeout/transport هیچ
پیشنهادی نمی‌سازد. `diagnose`/`proposals recheck` دستی برای EOF/reset/premature
close بعد از TCP موفق یک `pool_http` تأییدی اجرا می‌کنند (attempt `direct_tls` با
`outcome=tls_blocked`؛ evidence با `probe_kind=direct_tls`) و در صورت تأییدنشدن pool
`reason=pool_not_accessible` و بدون evidence برمی‌گردانند. مسیر timeout دستی D61
(`direct_timeout`) کامل حفظ می‌شود؛ automatic `direct_http` برای timeout در TLS نیز
شاهد additive pool-confirmed می‌سازد و D61 failure job/ledger مستقل باقی می‌ماند.
IP-literal، pool endpoint، approved/bypass، پورت غیر۴۴۳ و حالت‌های غیر targeted
همچنان خارج‌اند؛ D21 و پذیرش دستی بدون تغییرند.

آدرس `server` هر exit هم مقصد پیشنهاد نیست (D65): تشخیص خودکار روی آن probe
نمی‌کند و `diagnose` دستی فقط `reason=pool_endpoint` و تلاش‌های probe را بدون
`proposal_id` برمی‌گرداند. دلیل، تفکیک زیرساخت pool از مقصد کاربر است؛ rule نمی‌تواند
exit را سالم کند، و فرستادن آدرس exit از pool می‌تواند به خود exit loop بزند یا مسیر
پنل/سابسکریپشن را به همان pool وابسته کند. پذیرش suffixی که operand مشتق‌شده‌اش
(دامنهٔ registrable) یکی از serverهای pool را پوشش می‌دهد هم با `policy_denied` رد
می‌شود، ولی پذیرش exact همان پیشنهاد باز می‌ماند. فقط `server` مقایسه می‌شود؛
`SNI`/`Host` دامنهٔ استتار یا مشترک‌اند و پنهان‌کردن آن‌ها مقصد واقعی را گم می‌کند.
سلامت exit با `pool tcping`/`pool real-delay` (opهای `pool.test`/`pool.scan`) و health/cooldown می‌ماند.

evidence فقط مقصد/پورت/نوع/زمان/نتیجه را نگه می‌دارد، نه URL، query، header، body،
کوکی یا token. retention محدود و پاک‌کردن صریح دارد؛ خاموش‌کردن تشخیص صف را لغو
می‌کند و probe مقصد جدید را متوقف می‌کند، ولی سلامت pool و فرمان دستی مستقل‌اند.
نشانهٔ DNS (D78) که در نمای زندهٔ پیشنهاد IP کنار آدرس نمایش داده می‌شود فقط
یک hint گذرا از سرویس TUN است: شاهد eligibility نیست، در evidence/retention/state
وارد نمی‌شود، پذیرش را عوض نمی‌کند و سابقهٔ مقصد D21 را نمی‌سازد. تشخیص خودکار
برای مقصد IP-literal هیچ پیشنهاد، probe یا صف جدیدی نمی‌سازد و آن را با
`reason=ip_literal` رد می‌کند (D79)؛ این hintها فقط روی پیشنهادهای IP حاصل از
`diagnose`/`recheck` دستی یا پیشنهاد موجود نمایش داده می‌شوند.

## ۶. امنیت محلی و ورودی‌ها

| تهدید | کنترل | محدودیت باقی‌مانده |
| --- | --- | --- |
| استفادهٔ کاربر محلی دیگر از pool | loopback و هشدار حالت بدون رمز | طبق D14 احراز هویت traffic نداریم |
| تغییر mode/rules توسط فرایند دیگر | Unix socket `0600` در پوشهٔ `0700`، `SO_PEERCRED` با uid برابر، بدون HTTP management | هم‌uid و root خارج از مرز |
| API داخلی موتور | API عمومی فعال نمی‌شود؛ اگر لازم شد socket خصوصی | loopback بی‌auth «امن» نیست |
| خروجی عمومی مخرب | بدون MITM، TLS مقصد، برچسب اعتماد و دلیل `unsupported` برای TLS ناامن | exit metadata و HTTP plaintext مقصد را می‌بیند |
| subscription/share link مخرب | allow-list، sanitization، محدودیت اندازه/منبع، پیام redacted | builder سندباکس نیست؛ اجرا نمی‌کنیم، فقط داده می‌سازیم |
| secret روی دیسک/ترمینال | پوشه `0700`، فایل `0600`، atomic write، redaction، حذف control/escape/bidi از هر رشتهٔ پویا | ویندوز ACL جدا می‌خواهد |
| فرایند/فایل نامرتبط | singleton با flock، تصادم پورت خطای روشن، بدون kill/delete گسترده | — |
| loop به listener/مدیریت | ClassSelf، refuse قبل از dial، بدون تنظیم proxy دسکتاپ در خطا | — |

TLS ناامن (D18): Xray `allowInsecure` را حذف کرده و رضایت نمی‌تواند رکورد را
قابل dial کند؛ پس در v1 هیچ واحد/فرمان/فیلد رضایتی وجود ندارد. رکورد skip-verify با
دلیل پایدار `insecure_tls_removed` و hint در `pool list`/`status`/`doctor` دیده
می‌شود و هرگز dial نمی‌شود. `pinnedPeerCertSha256`/`verifyPeerCertByName` با verification
روشن پذیرفته می‌شوند؛ این pin است، نه استثنای ناامن. بازگشت مسیر رضایت فقط با استثنای
محدود، قابل‌مشاهده و قابل‌لغو ممکن است (`contracts.md §۹` R-14). `huh` خودش sanitize
نمی‌کند (اندازه‌گیری شد)، بنابراین همهٔ رشته‌های پویا از یک `SanitizeTerminal` می‌گذرند.

## ۷. سرویس، پلتفرم و استفاده

> **وضعیت:** این بخش مدل اجرای تصمیم‌شده در D26 (۲۰۲۶-۱۱-۲۳) را توصیف می‌کند.
> R13 در درخت کامل شده است (R13-F verdict **Ready**) و `v1.0.0` منتشر شده
> است؛ بسته‌های `v0.1.3` و پیش از آن همان unit و `run` foreground را دارند.
> README/INSTALL/SERVICE در R13-E به‌روز شدند. R15 (D28) در همین بخش طراحی
> شده است؛ R15-A..C (اسپایک منو، controller/model و restart سطح process)،
> اتصال واقعی tray در R15-D2 و دامنه‌های R15-E..G2 (pool، rules/proposals،
> desktop/diagnostics/data/settings و Terminal menu/Quit) پیاده شده‌اند و منوی controller
> جای سه آیتم ثابت را گرفته است. پذیرش R15-H در ۲۰۲۶-۱۱-۲۶ روی data-dir ایزوله
> اجرا و شاهدش در `spike/tray/evidence/r15h-acceptance-2026-11-26.md` ثبت شد؛
> بازبینی مستقل، commit و تصمیم انتشار مراحل جدا هستند.

- Linux `amd64`+`arm64`؛ در مدل پیش‌فرض root/TUN لازم نیست. پوشش TUN اختیاری
  (D29) یک helper ممتاز یک‌باره می‌خواهد، ولی engine همچنان بدون root و با
  همان management/socket model اجرا می‌شود. `routelatch run` پیش‌فرض اپ است: از
  ترمینال detach می‌شود، tray (و بعداً GUI) نشان می‌دهد و engine را به‌عنوان child
  `routelatch run --headless` اجرا و supervise می‌کند. `--headless` تنها حالت
  جایگزین است: engine foreground بدون tray/GUI برای ترمینال، SSH، container، تست و
  systemd. فرمان جدا برای `tray`/`gui` وجود ندارد؛ اگر GUI بعداً اضافه شود، همان
  `run` پیش‌فرض GUI+tray می‌شود و `--headless` دست‌نخورده می‌ماند (D26). حالت
  اپ برای teardown به `pidfd_open` مجاز نیاز دارد (Linux ≥5.3 و مسدودنشده با
  seccomp)؛ در غیر این صورت `unsupported`/`7` با دلیل `pidfd_unavailable` و
  پیشنهاد `--headless`/سرویس.
- launcher با `setsid`/readiness از ترمینال جدا می‌شود و فقط وقتی برمی‌گردد که
  management socket با `status.ready=true` پاسخ دهد و tray ثبت شده باشد؛
  listenerها فقط در mode غیر `stopped` برای readiness لازم‌اند. در timeout،
  launcher با pidfdهای `(pid,starttime)` تأییدشده سیگنال می‌فرستد (تنها استثنا:
  `SIGKILL` به supervisor مستقیم/reap‌نشده اگر pidfd آن باز نشود؛ تا `waitpid`
  PID قابل reuse نیست)، مرگ supervisor را با `waitpid` و مرگ هر فرزند
  گزارش‌شده را با pidfd/`/proc` تا deadline تأیید می‌کند، سپس با pidfd
  supervisor باز گروه قدیمی را اسکن می‌کند؛
  عضو زنده/تأییدنشده یعنی `teardown_incomplete`/exit `1`، نه `8`. exit `8` یعنی
  «همهٔ processهای گزارش‌شده و اعضای تأییدشدهٔ همان invocation دیگر زنده
  نیستند»، نه آزادبودن global lock (یک `run` هم‌زمان می‌تواند پس از آن app جدید
  بسازد). خطای
  startup با exit code به فراخواننده می‌رسد. engine child state lock و management
  socket قبل را دارد؛ invariant دقیق «یک engine در هر data directory» است، نه هر
  کاربر. همهٔ lock/socket/app files از یک `InstanceDir` مشتق از state/data
  directory (`<StateDir>/run` یا `<data-dir>/run`) می‌آیند، نه از
  `XDG_RUNTIME_DIR`؛ بنابراین desktop و SSH با runtime env متفاوت همان lock و
  socket را می‌بینند. در پنجرهٔ migration، engine lockهای legacy **همان data
  directory** را probe/نگه می‌دارد (برای `--data-dir` فقط lock همان ریشه، نه
  runtime سراسری) تا engine قدیمی حتی در mode `stopped` دیده شود و instanceهای
  مستقل قربانی نشوند. app-mode یک `flock` روی `InstanceDir/app.lock` (singleton)
  و یک `flock` دوم روی `InstanceDir/app.owner` (readiness/owner) دارد که
  supervisor در عملیات عادی تا خروج نگه می‌دارد؛ در پنجرهٔ fail-closed،
  `app.owner` اول آزاد می‌شود و `app.lock` تا پایان توقف child/tray می‌ماند.
  گرفتن موفق `app.owner` به‌تنهایی هرگز یعنی supervisorی نیست؛ `app.lock` اول
  بررسی می‌شود. marker (`starting`/`ready`/`stopping`، `generation`، `pid`،
  `data_dir`) دادهٔ `already_running` است و فقط وقتی `ready` معتبر است که flock
  آن در اختیار supervisor زنده باشد؛ liveness را lock تعیین می‌کند، نه PID. readiness
  event-driven است: پیش از restart/Quit/tray-loss، `starting`/`stopping` نوشته
  می‌شود و `ready` فقط پس از `status.ready` کودک جدید و tray؛ `run` جدید علاوه
  بر marker، با یک negative check از socket مطمئن می‌شود `ready` کهنه نیست
  (socket هرگز به‌تنهایی `0` نمی‌سازد). supervisor در عملیات عادی مالک lockها
  است؛ در پنجرهٔ fail-closed `app.owner` اول آزاد می‌شود و `app.lock` تا توقف
  child/tray می‌ماند و پیش از خروج آزاد می‌شود. engine child lockها را با
  `CLOEXEC` به ارث نمی‌برد. Quit یا مرگ supervisor باید child را متوقف/reap کند (parent-death یا
  watchdog) تا listener/management یتیم نماند. restart فقط با جایگزینی process انجام
  می‌شود (tray child، supervisor به‌درخواست tray، یا systemd)؛ restart
  درون‌process ممنوع می‌ماند (R-4). بستن
  ترمینال پس از readiness پروسهٔ detached را متوقف نمی‌کند.
- tray با StatusNotifierItem/D-Bus و کتابخانهٔ pure Go هدف‌گذاری می‌شود تا
  `CGO_ENABLED=0` حفظ شود. GNOME بدون extension و SSH/بدون display tray ندارند؛
  `run` پیش‌فرض در این محیط‌ها با پیام روشن fail می‌شود و `--headless` پیشنهاد
  می‌دهد؛ fallback بی‌صدا وجود ندارد. KDE مسیر آزمون اولیه است؛ سایر DEها تا آزمون
  واقعی ادعا نمی‌شوند.
- **سطح کنترل tray (D28؛ controller/model در R15-B و اتصال واقعی tray در R15-D2 پیاده شدند).** tray child یک کلاینت نازک
  روی همان management socket است، نه یک لایهٔ منطق دوم:
  status/mode/rules/pool/proposals/desktop/udp/env/backup/doctor
  را با همان `control.Request`های موجود می‌خواند و تغییر می‌دهد. **همهٔ وضعیت
  نمایش‌داده‌شده از سرویس مشتق می‌شود، نه در tray محاسبه:** mode، pool، rules،
  TUN، پروکسی دسکتاپ و محیط سیستم از پاسخ همان opها می‌آیند و tray فقط آن‌ها را
  به رنگ بدنه/بج/برچسب تبدیل می‌کند؛ هیچ فایل، تنظیم دسکتاپ یا فایل محیط را
  خودش نمی‌خواند و هیچ قاعدهٔ مسیریابی/اولویت/health را دوباره پیاده نمی‌کند.
  فقط `quit` و `restart-engine` از pipe به supervisor می‌روند، چون lifecycle اپ
  را engine مدیریت نمی‌کند. tray هیچ فایل state را مستقیم نمی‌خواند/نمی‌نویسد،
  listener جدید باز نمی‌کند و سرویس/systemd را مدیریت نمی‌کند. منطق منو در یک
  بستهٔ pure-Go و testable (`internal/trayui`) از binding D-Bus جدا می‌شود؛
  GUI آینده می‌تواند از همان management contract استفاده کند، نه از داخلی‌های tray.
  actionهای طولانی asynchronous‌اند و handler D-Bus را بلوکه نمی‌کنند؛ هر action
  با یک کلیک صریح روی آیتم منو اجرا می‌شود (بدون تأیید دو مرحله‌ای؛ D33؛ تنها
  استثنا D70: تغییر واقعی به `all-proxy` با `healthy == 0` یک Confirm/Cancel
  قابل‌لغو دارد).
  در طول jobها فقط دامنهٔ منبع همان job غیرفعال است (استثنا: انتخاب exit در طول
  probe jobها، چون probe هدف صریح دارد و انتخاب فقط selection/policy را در یک
  commit اتمیک عوض می‌کند) و jobهای دامنه‌های مستقل
  هم‌زمان اجرا می‌شوند؛ mode/rules/UDP/Coverage/Env/Desktop و actionهای کوتاه
  بی‌ارتباط از همان management lock سرویس استفاده می‌کنند، هر دامنه حداکثر یک
  job دارد، probe engine مشترک است، و jobهای انحصاری restart/quit-restore/TUN
  هنگام اجرا همهٔ mutationها را می‌بندند (D56). probe دستی نسخهٔ سیاست را هنگام dial می‌گیرد تا تغییر mode در
  میانهٔ scan بقیهٔ probeهای همان صفحه را canceled نکند (§۶.۱ قراردادها). labelها از همان
  `SanitizeTerminal` می‌گذرند و notificationهای نتیجه/هشدار و log هیچ
  مقصد/URL/credentialی ندارند (D21)؛ جز فهرست صریح ریجکت همیشگی D92 که فقط در
  state/backup ذخیره و در فهرست proposals نمایش داده می‌شود، تنها استثنا متن
  زندهٔ نوتیف دسکتاپ پیشنهاد جدید (D87) است که مقصد را فقط از حافظهٔ tray نمایش می‌دهد، هرگز log یا ذخیره
  نمی‌شود و با `ActionInvoked`/`NotificationClosed` نگاشت دکمه‌هایش آزاد می‌شود. **بازنگری D91 (۲۰۲۶-۱۲-۲۹):** عملیات متن/فایل دیگر در CLI حبس نیستند و tray با مرز `Dialog` (allowlist ثابت `kdialog`/`zenity`، argv صریح بدون shell، `Stdin=nil`، stdout سقف ۶۴ KiB، stderr کران‌دار ۴ KiB فقط برای تشخیص خروج ۱ واقعی از cancel و هرگز نمایش/لاگ نمی‌شود، cancel=no-op بی‌صدا، نبود/شکست ابزار=`ErrDialogUnavailable` بدون fallback ترمینال) ورودی rule/bypass/pool/diagnose/restore/DNS resolver/server-name/config/real-delay-target را می‌گیرد؛ مقدار فقط transient به همان management request می‌رود و هرگز در argv دیالوگ، label، log، notification یا Last action نیست. helperهای ممتاز TUN/env از مرز `Administrator` با `pkexec --disable-internal-agent <exe> <argv ثابت>` و خروجی null اجرا می‌شوند (خروج ۱۲۶ لغو، ۱۲۷/نبود pkexec ناموجود، بقیه ناموفق؛ operand `--socks`/`--proxy` فقط از config در حال اجرا و نصب helper فقط با config معلوم (remove بدون آن)) و setup ممتاز در `internal/tun/setup` و `internal/systemproxy/setup` علاوه بر `SUDO_UID` (اولویت) `PKEXEC_UID` را می‌پذیرد و مقدار نامعتبر/`0` را رد می‌کند. ردیف‌های اطلاعاتی غیرقابل‌کلیک‌اند و ردیف‌های مرده حذف/شرطی شده‌اند؛ برای پیش‌نیاز قابل‌رفع action اصلاحی صریح است. فقط تبدیل نمونهٔ در حال اجرا به سرویس systemd/`--headless`، مدیریت `service install|uninstall|status`، `exec` دلخواه و desktop-entry در CLI/`Terminal menu` می‌مانند و `Terminal menu…` زیر Advanced fallback است. `Dialog` نیازمند `kdialog`/`zenity` و helper setup نیازمند `pkexec`/polkit است؛ GUI/Wayland/GNOME و پنجرهٔ واقعی pkexec در این batch زنده آزموده نشده‌اند. جزئیات درخت منو، آیکن، refresh و حالت‌ها در `contracts.md §۷.۳` است. این تصمیم GUI کامل نیست (D24).
- **اعلان دسکتاپ پیشنهاد جدید (D87).** سرویس شمار pendingهای حافظه را additive در
  `status.diagnostics.pending_proposals` می‌دهد؛ poll دوثانیه‌ای tray با دیدن تغییر
  آن `proposals.list` را جلو از cadence ۱۵ثانیه‌ای تازه می‌کند. `internal/trayui`
  هر pending را یک‌بار با نوتیف معمولی دارای دکمه‌های همان actionهای فعالش
  می‌سازد و `internal/app` آن را با کلیدهای opaque به
  `org.freedesktop.Notifications` می‌فرستد؛ سیگنال‌های `ActionInvoked` و
  `NotificationClosed` فقط نگاشت درون‌حافظهٔ کلید→Action/Target را آزاد می‌کنند و
  کلیک به همان click queue/controller validation می‌رود. متن نوتیف (تنها استثنای
  نمایش مقصد) هرگز در log/state/backup یا بدنهٔ نگه‌داشته‌شدهٔ notifier نوشته
  نمی‌شود؛ نوتیف‌های پیشنهاد جدید (و فقط آن‌ها) هینت `transient=true` را هم می‌فرستند تا
میزبان سازگار آن‌ها را در تاریخچه نگه ندارد؛ نتیجه/خطا و هشدارهای ماندگار بدون این
هینت می‌مانند. سرویس نوتیف میزبان متن را می‌بیند، هینت را ممکن است رعایت نکند و
تاریخچهٔ خودش خارج از کنترل اپ است.
- **ترتیب و صفحه‌بندی (D38/D40).** فهرست rules در state، `rules list` و منو یک
  ترتیب دارد: جدیدترین اول. tray برای نمایش معکوس نمی‌کند و `Match` مستقل از
  ترتیب است؛ مهاجرت schema یک‌باره و با backup انجام می‌شود. صفحه‌بندی state در
  tray ندارد: هر صفحهٔ ۲۰آیتمی در انتهای خود یک زیرمنوی «Page n/m» دارد که صفحهٔ
  بعد داخل آن است. این کار منو را در همان بازشدن نگه می‌دارد، ولی عمق را با طول
  فهرست رشد می‌دهد؛ سقف ساخت درخت ۵۱۲ سطح است و رفتار host واقعی با منوی بسیار
  عمیق (و کلیک‌های لازم برای رسیدن به صفحهٔ آخر) آزمون‌نشده است.
- **restart سطح process.** درخواست `Restart engine` از tray فقط یک پیام
  `restart-engine` به supervisor است. supervisor پیش از توقف child `starting`
  می‌نویسد، engine را با همان مسیر `run --headless` جایگزین می‌کند و `ready` را
  فقط پس از `status.ready` کودک جدید و ثبت tray می‌نویسد؛ شکست مانند مسیرهای
  fail-closed موجود متوقف می‌شود. restart درون‌process و تغییر mode در supervisor
  ممنوع می‌ماند. restart دستی از سقف restart خودکار خرابی مصرف نمی‌کند و tray
  درخواست‌ها را سریال می‌کند. حالت stopped پس از restart در process تازه با
  انتخاب mode قابل ترک است؛ tray این انتقال را صریح نشان می‌دهد و actionهای
  نامعتبر را غیرفعال می‌کند.
- شروع در login با XDG autostart است، نه unit: `routelatch autostart enable` یک فایل
  `$XDG_CONFIG_HOME/autostart/routelatch.desktop` (fallback `~/.config/autostart`)
  با `Exec=<absolute> run` می‌سازد؛ پیش از نوشتن/اعلام idempotent، tray host و
  pidfd مجاز را probe می‌کند و در نبود هرکدام `unsupported`/`7` با دلیل
  `tray_unavailable`/`pidfd_unavailable` می‌دهد. autostart فقط instance پیش‌فرض
  است و هر سه فرمان با `--data-dir` رد می‌شوند؛ برای data-dir سفارشی
  `service install --data-dir` مسیر درست است. نصب بسته autostart نمی‌سازد؛
  linger/start-before-login بخشی از مدل دسکتاپ نیست.
- برای VPS/server یک سرویس opt-in وجود دارد: `routelatch service install` یک systemd
  **user unit** در base config همان user manager (از `systemctl --user
  show-environment`، fallback `~/.config/systemd/user`) با
  `ExecStart=<absolute> [--data-dir <abs>] run --headless` می‌سازد، baseهای
  مطلق config/state را در unit pin می‌کند، enable/start می‌کند و فقط وقتی
  `status.ready` واقعی شد (نه فقط `ActiveState`) موفقیت اعلام می‌کند؛ در شکست
  محتوای unit و enabled/active قبلی را در یک rollback برمی‌گرداند. اگر linger
  خاموش باشد فقط `sudo loginctl enable-linger <user>` را چاپ می‌کند؛ خودش sudo
  نمی‌زند. unit با یک marker مالکیت مشخص می‌شود؛ uninstall اول ownership را
  می‌سنجد و فقط unit مالک را حذف می‌کند. `autostart` و `service` برای یک کاربر
  هم‌زمان فعال نمی‌شوند و install هر کدام دیگری را detect و refuse می‌کند. unit
  نصب‌شده بخشی از بسته نیست؛ بسته‌های منتشرشده تا `v0.1.3` unit قدیمی دارند و
  از R13-E به بعد هیچ unit/autostart/postinst در بسته نیست. جزئیات در
  `docs/contracts.md §۷.۵` است. **استثنای D29/R16:** `tun setup` یک system unit
  جدا برای سرویس کوچک TUN می‌سازد (فقط با `CAP_NET_ADMIN`، بدون traffic listener)؛
  این unit بخشی از بسته نیست و engine/tray را root نمی‌کند.
- آرتیفکتهای `riscv64` و `ppc64le` فقط cross-build و runtime-untestedاند؛ پشتیبانی runtime نسخهٔ v1 همان amd64/arm64 است. بستهٔ `.deb` محلی محتوای tarball را به `/usr` نگاشت میکند (`bin`→`/usr/bin`، `share/doc`→`/usr/share/doc`، `share/routelatch`→`/usr/share/routelatch`، `share/applications` و `share/icons`→`/usr/share/...`)، بسته‌های منتشرشده تا `v0.1.3` unit دارند و از `v1.0.0` طبق D26 هیچ unit/postinst یا فعالسازی سرویسی ندارد؛ sidecar فقط برای amd64/arm64 قرار میگیرد و `.deb` پاورپیسی با نام Debian یعنی `ppc64el` ساخته میشود. اسپک RPM برای هر چهار معماری (`amd64`→`x86_64`، `arm64`→`aarch64`، `riscv64` و `ppc64le` بدون تغییر) از همان BUILD-INFO ساخته و در SHA256SUMS ثبت میشود؛ VERSION آن دقیقاً برابر `.deb` است. LICENSE/NOTICE زیر `/usr/share/licenses/routelatch` و بقیهٔ اسناد زیر `/usr/share/doc/routelatch` نصب میشوند، بدون scriptlet یا فعالسازی سرویس. از D52 (۲۰۲۶-۱۲-۰۱) بسته یک menu entry و آیکن هم دارد (`share/applications/routelatch.desktop` و `share/icons/hicolor/scalable/apps/routelatch.svg`؛ در RPM با `%{_datadir}`) و `scripts/check-package.sh` فقط همان دو مسیر را allow-list می‌کند؛ این launcher است، نه autostart/unit. rpmbuild روی host نصب نیست؛ باینری RPM در container یک‌بارمصرف ساخته، بازرسی و payload آن اجرا شده است، CI نیز باینری‌ها را می‌سازد/بازرسی می‌کند؛ انتشار `v1.0.0` با مجوز کاربر انجام شد. نصب واقعی تحت RPM و اجرای سرویس opt-in روی معماری‌های غیر amd64 هنوز آزمون‌نشده‌اند.
- پروکسی دسکتاپ opt-in است و فقط GNOME (`gsettings`) و KDE (`kwriteconfig`) را
  پشتیبانی می‌کند؛ بقیهٔ محیط‌ها پیام صریح «پشتیبانی نمی‌شود» می‌گیرند، نه ادعای
  «پروکسی کل سیستم». شکست خود ابزار `external_tool_failed` (exit `1`) است و نتیجهٔ
  تنظیم نامعلوم اعلام می‌شود؛ مقدار قبلی حفظ و فقط تنظیمی که خودمان نوشتیم restore
  می‌شود؛ `desktop restore` آفلاین هم کار می‌کند. **Clear (D39)** یک عملیات جدا از
  restore است: بدون marker، همهٔ مقادیر فعلی را به‌عنوان restore point snapshot
  می‌کند و سپس فقط کلید disable را می‌نویسد؛ state به `applied+cleared` می‌رود،
  Restore همان restore point را برمی‌گرداند، Apply بعدی مالکیت را دوباره می‌گیرد
  ولی نقطهٔ اصلی را نگه می‌دارد و شکست نوشتن با بازگرداندن همان کلید rollback
  می‌شود. اگر پروکسی از قبل غیرفعال باشد فقط notice می‌دهد و marker نمی‌سازد؛
  «already-disabled» هرگز به مقدار قبلی ساختگی تبدیل نمی‌شود.
- launcher فقط در فرزند خودش `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY` را
  تنظیم می‌کند؛ `NO_PROXY` ارث‌رسیده قانون تأییدشده را دور نمی‌زند. `NO_PROXY`
  شامل فهرست ثابت local/LAN و فقط entryهای بی‌خطر `bypass` است (suffix/IP/IPv4
  CIDR)؛ domain دقیق در NO_PROXY نوشته نمی‌شود چون کلاینت آن را suffix می‌فهمد و
  IPv6 CIDR هم نوشته نمی‌شود چون httpx 0.27–0.29 هنگام ساخت کلاینت روی آن شکست
  می‌خورد؛ مسیریابی هر دو در router مستقیم می‌ماند (D64). لایهٔ
  مدیریت‌شدهٔ محیط سیستم (D49، §۱۰) از همان builder استفاده می‌کند ولی فقط
  پروسه‌های **جدید** را می‌گیرد. توقف یا خرابی
  listener مجوز اجرای مستقیم نیست. برنامه‌ای که مستقل اجرا شده خارج از کنترل ماست،
  همان‌طور که DNS آن خارج از listener است.
- crash می‌تواند اشارهٔ دسکتاپ به listener مرده بگذارد؛ `doctor` و `desktop restore`
  مسیر بازیابی‌اند و هرگز bypass پنهانی نمی‌سازند.

## ۸. مراحل بعدی

Windows (SCM/service، named pipe/ACL، WFP یا capture معادل)، macOS (launchd/System
Extension یا Network Extension، entitlements/notarization، signing) و Android
(`VpnService` بومی و یک Go runtime در artifact) هر کدام یک milestone جدا با مدل
سرویس/capture، امضا/توزیع، packaging و GUI می‌خواهند؛ D68 (۲۰۲۶-۱۲-۰۷، R43-10)
این‌ها را برای v1 صریحاً تعویق/رد می‌کند و هیچ پشتیبانی جزئی/آزمایشی ادعا نمی‌شود.
GUI بعداً همان `run` پیش‌فرض را به GUI+tray تبدیل می‌کند و
`--headless` دست‌نخورده می‌ماند؛ فرمان `gui` جدا وجود ندارد. انتخاب framework
سرمایه‌گذاری جدید و خارج از v1 است (D24/D26).

TPROXY/nftables/cgroup هم «پوشش بیشتر» نیست؛ یک مکانیزم capture جایگزین با همان
ترافیک است و root/`CAP_NET_ADMIN`، nftables + policy routing/fwmark، fail-closed،
observability و (در cgroup) دامنهٔ per-app/per-UID را از نو می‌سازد. D68 این مسیر را
برای v1 تعویق می‌کند؛ TUN (D29، §۹) تنها مسیر capture سیستم‌wide می‌ماند و تنها
وقتی بازبینی می‌شود که TUN در محیط کاربر ممکن نباشد و نیاز مشخصی وجود داشته باشد.

TUN در D29 (۲۰۲۶-۱۱-۲۶) از «مرحلهٔ بعدی مبهم» به یک milestone پس از v1 (R16) تبدیل
شد و طراحی آن در §۹ آمده است. UDP از pool در D42 (۲۰۲۶-۱۱-۲۸) دامنهٔ pilot
opt-in گرفت و قرارداد/پذیرش آن در `contracts.md §۱۱` نوشته شد؛ D44 سه‌حالت
`udp_mode` را تعریف کرد (`on-block` پیش‌فرض، `on-fallback`، `off`)؛ R16-J-2 در
۲۰۲۶-۱۱-۲۹ مسیر UDP را در engine/frontend، R16-J-3 در ۲۰۲۶-۱۱-۳۰ مسیر TUN،
`tun.configure` و flush، و R16-J-4 transport/exit و ماتریس runtime را پیاده کردند
(شاهد J-3 در `spike/tun/R16-J-3-UDP-TUN.md`). R16-J-5 نمونهٔ واقعی pool را اجرا
کرد (۰/۱۰) و R16-J-6 ماتریس A18 را ۲۰/۲۰ PASS با محدودیت‌های مستند پذیرفت
(`spike/tun/R16-J-6-A18-ACCEPTANCE.md`)؛ **A18 Accepted with limits و R16-J
کامل است**، ولی بازبینی مستقل batch J-6 pending است. رفتار **منتشرشدهٔ
v1.4.0** همچنان UDP غیرDNS را بلاک می‌کند؛ در source، UDP روی listener SOCKS و
مسیر TUN برای VLESS (plain/XUDP و Vision `-udp443`)، Trojan، Shadowsocks
(AEAD/SS2022) و VMess، SOCKS5 و hysteria2 سرو می‌شود،
`raw`/`tls`/`ws`/`grpc` و از R43-3 (۲۰۲۶-۱۲-۰۷) `xhttp` روی H2/TLS، REALITY/H2
و H3/QUIC با IPv4/IPv6 در runtime اثبات شده‌اند (flow-empty؛ real-exit XHTTP unproven است)
و در `off` مسیر مستقیم است؛ **D58 در ۲۰۲۶-۱۲-۰۶ به‌صورت محدود
اصلاح شد و R43-2 UDP Shadowsocks (سوکت UDP جداگانه) و VMess (فرمان UDP روی
stream؛ XUDP برای غیر53/443) را روی loopback IPv4/IPv6 برای مقصد غیر53/443
اثبات کرد؛ محدودیت‌های
TCP import عیناً برقرارند و هیچ سلول real-exit در R43-2 ارتقا نیافت**؛ `v1.5.0` (minor) و patch
`v1.5.1` منتشر شدند. **یادداشت
وضعیت ۲۰۲۶-۱۲-۰۶:** R43-1b روی **مسیر SOCKS5 UDP ASSOCIATE** فقط یک SS AEAD
(`raw`/`aes-256-gcm`: STUN/NTP/QUIC) و NTP یک VMess (`raw+tls`) را carried کرد؛
**مسیر TUN تا exit واقعی** و بقیهٔ پروتکل‌ها/transportها، IPv6، SS2022،
hysteria2 و SOCKS5-exit همچنان unproven‌اند. **D45 (۲۰۲۶-۱۱-۳۰):** سطح کنترل کامل UDP هم
اضافه شد (`routelatch udp status`، `routelatch udp mode <m>`، زیرمنوی `UDP` در
tray و دو ورودی منوی تعاملی). این سه سطح محدود به همان opهای `udp.status` /
`udp.mode` هستند و `udp mode` همان `applyUDPModeSetting` را صدا می‌زند که
`config set udp_mode` استفاده می‌کند؛ پس ترتیب TUN `tun.configure` → relay →
close report → persist/rollback یک مسیر واحد دارد و tray/CLI سیاست یا route دوم
نمی‌سازند؛ `v1.6.0` (minor) پس از گیت‌های CI/آرتیفکت/notices می‌آید. در R16-C سرویس جداگانهٔ TUN
(`internal/tun` و `__tun-service`) با lifecycle، lease، control socket و seam
interface فیزیکی، در R16-D اتصال engine/bypass، در R16-E سطح CLI
(`tun status|on|off` و `tun setup|uninstall`)، در R16-F زیرمنوی Coverage و
آیکن TUN و در R16-G setup ممتاز/readiness/rollback/uninstall و بسته‌بندی/
مستندات پیاده شده‌اند. G با نصب واقعی در یک کانتینر privileged/systemd
دورانداختنی (setup، boot/restart از tmpfiles، `tun on/off`، توقف مستقل و
uninstall) آزموده شد، نه روی هاست؛ R16-H در ۲۰۲۶-۱۱-۲۷ A17 را با limits پذیرفت
(شاهد در `spike/tun/H-ACCEPTANCE.md` و `H-TRAY.md`). TUN در v1.2.0 (release
`460485888`) به‌صورت opt-in منتشر شد؛ بستهٔ منتشرشده همچنان هیچ
unit/tmpfiles/helper ندارد و TUN-active واقعی روی یک هاست Plasma/X11 با نصب/حذف
helper و رویدادهای D-Bus منوی tray تأیید شد (کلیک فیزیکی pointer/panel و
Wayland/GNOME آزمون‌نشده‌اند؛ `spike/tun/H-TRAY-HOST.md`).

## ۹. پوشش TUN (D29؛ تعریف ۲۰۲۶-۱۱-۲۶؛ R16-C: سرویس و lifecycle، R16-D: اتصال engine و bypass، R16-E: CLI، R16-F: tray، R16-G: setup/packaging/docs و R16-H: پذیرش؛ A17 = Accepted with limits؛ R16-J: A18 = Accepted with limits، R16-J کامل؛ R16-I-1 DNS-through-pool: D80/A25 تأییدشده ۲۰۲۶-۱۲-۱۹؛ R16-I-1A..F پیاده/اثبات‌شده با fixture محلی، R16-I-1G نهایی/بازبینی‌شده با verdict `Ready with findings` (minors بسته شد)، `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد)

**مرز.** TUN یک **حالت پنجم نیست**؛ یک لایهٔ پوشش روی `targeted`/`all-proxy`/
`all-direct` است. جدول تصمیم §۳، فهرست تأییدشده، انتخاب exit، registry، D11 و
D13 تغییر نمی‌کنند. TUN فقط ترافیک برنامه‌هایی را به همان listenerهای محلی
می‌رساند که پروکسی سیستم را نادیده می‌گیرند. `stopped` همچنان «بدون listener» است
و TUN در آن فعال نمی‌شود.

```text
برنامهٔ بدون پروکسی
        │ packet (IPv4/IPv6)
        ▼
   TUN (rl-tun0) ── Xray TUN inbound + sniffing ──┐
        │  TCP (domain اگر TLS/HTTP قابل sniff باشد)│
        │  UDP غیر53 در on-* (IP به engine؛ QUIC sniff در engine)
        └──────────────► SOCKS5 loopback ──► router/registry ──► direct | pool
                              │
        DNS/53 با سوئیچ dns خاموش (پیش‌فرض) ──► freedom (bind به interface فیزیکی) ──► resolver مستقیم
        UDP غیر53 در off ──► freedom (bind به interface فیزیکی) ──► direct
        UDP غیر53 در on-block با engine مرده ──► rl-block
        UDP غیر53 در on-fallback با engine مرده ──► freedom (direct)
```

**سرویس جدا، نه TUN در engine.** TUN در یک process جدا (`routelatch
__tun-service`) و با همان هستهٔ pin‌شده اجرا می‌شود. این جداسازی عمدی است:

- `core.Instance` بعد از `Stop` وضعیت process-global دارد و restart درون‌process
  ممنوع است (R-4). TUN enabled/disabled باید بدون restart engine کار کند؛ سرویس
  جدا یک core تازه در هر enable می‌سازد و با disable خارج می‌شود.
- TUN به `CAP_NET_ADMIN` نیاز دارد. این capability فقط به سرویس کوچک TUN داده
  می‌شود؛ engine، tray و management با root اجرا نمی‌شوند.
- TUN می‌تواند مستقل از engine زنده بماند تا در قطع engine اتصال‌های **TCP**
  fail-closed بمانند؛ UDP در `on-block` هم drop و فقط در `on-fallback` (پس از
  liveness) مستقیم می‌شود.

**نصب یک‌باره.** `sudo routelatch tun setup` یک systemd **system** unit/socket
می‌سازد (نه در بسته؛ D26 برای بسته دست‌نخورده می‌ماند). unit با
`CapabilityBoundingSet=CAP_NET_ADMIN` و `AmbientCapabilities=CAP_NET_ADMIN`،
`NoNewPrivileges=yes`، `ProtectSystem=strict`، device policy بسته با allow
صریح `/dev/net/tun` و hardening اجرا می‌شود؛ کنترل socket فقط برای همان uid
(peer credential) است و ورودی‌اش فقط listener لوپ‌بک و دستورهای ثابت است. هیچ
route/interface/آدرس دلخواهی از کاربر پذیرفته نمی‌شود. setup نسخهٔ root-owned
باینری را از `/proc/self/exe` در `/usr/libexec/routelatch/` می‌گذارد و هرگز
باینری قابل‌نوشتن کاربر را با `CAP_NET_ADMIN` اجرا نمی‌کند؛ unit/config دلخواه
را بدون `--force` جایگزین نمی‌کند. tmpfiles.d ریشه‌دار دایرکتوری
`/run/routelatch-tun` را پس از boot با مالکیت uid مجاز بازمی‌سازد تا socket
`0600` قبل از اولین اجرا قابل‌دسترسی باشد. setup تا وقتی socket واقعاً با mode
و مالک درست منتشر نشود موفق گزارش نمی‌شود و در شکست، فایل‌های قبلی را برمی‌گرداند.
`tun uninstall` اول socket/service را متوقف و غیرفعال می‌کند و سپس فقط
unit/config/tmpfiles/helper و lease/socket مالک را پاک می‌کند. جزئیات قراردادی در
`contracts.md §۱۰`. `targetUID` در setup علاوه بر `SUDO_UID` مقدار `PKEXEC_UID`
را هم می‌پذیرد (اول `SUDO_UID`؛ invalid/`0` رد می‌شود) تا نصب از tray با
`pkexec` و argv ثابت ممکن باشد (D91).

**حلقه و ترافیک خود RouteLatch.** TUN همهٔ ترافیک سیستم را می‌گیرد، پس dialهای
خود engine (pool، direct، probe، refresh) و sidecar نیز باید از TUN بیرون بمانند:

- engine همهٔ dialهای غیرلوپ‌بک را در حالت TUN به interface فیزیکی پیش‌فرض bind
  می‌کند (`SO_BINDTODEVICE`؛ از Linux 5.7 برای کاربر غیرroot مجاز است). این شامل
  مسیر direct، probe، fetch اشتراک و resolver سفارشی است.
- dialهای pool از داخل core با یک controller ثبت‌شده در start (که فقط وقتی TUN
  active است bind می‌کند) یا معادل منظم آن bypass می‌شوند؛ controller یک‌بار در
  هر process ثبت می‌شود و هیچ state سراسری را دوباره‌نویسی نمی‌کند. R16-D این
  controller مشترک را پیاده کرده و interface فیزیکی را از default route
  (به‌جز `rl-tun0`/loopback) کشف می‌کند؛ نبود kernel ≥ 5.7 یا bind شکست‌خورده
  `unsupported`/خطاست، نه dial بدون bind.
- sidecar sing-box با `route.default_interface`/`auto_detect_interface` به همان
  interface bind می‌شود؛ این فیلد از کانفیگ تولیدی ما می‌آید، نه از لینک import.
- خود سرویس TUN فقط به loopback SOCKS و برای DNS به interface فیزیکی dial
  می‌کند؛ بنابراین مسیرش وارد TUN نمی‌شود. در D80/R16-I-1 سرویس TUN برای
  DNS-through-pool یک relay کوچک loopback خام (بدون دانش resolver/policy) هم دارد
  و dial به resolver با exception صریح DNS-egress از سمت engine/control انجام
  می‌شود (پایین، «مرز DNS-through-pool»)؛ وقتی سوئیچ خاموش است مسیر همان فاز اول
  است.

**DNS و UDP.** DNS سیستم تغییر نمی‌کند (D15). وقتی TUN فعال است، کوئری plain DNS
(TCP/UDP پورت 53) توسط Xray TUN دریافت می‌شود؛ با سوئیچ D80 خاموش (پیش‌فرض) از
طریق `freedom` bind‌شده به interface فیزیکی مستقیم فرستاده می‌شود و نام‌ها در
شبکهٔ محلی/resolver دیده می‌شوند و «proxied» نیستند. با TUN off/stopped هیچ
بسته‌ای وارد Xray TUN نمی‌شود و listener/forwarder DNS فعال نیست؛ DNS سیستم
همان رفتار خود را دارد. با `dns on` و TUN فعال، همین کوئری‌ها به‌جای مسیر مستقیم
از relay لوپ‌بک سرویس TUN می‌گذرند و resolver DoH پیکربندی‌شده روی pool حل
می‌کند (پایین، «مرز DNS-through-pool»). پوشش این قابلیت فقط بسته‌های واردشده به
TUN است: systemd-resolved per-link، resolver روی LAN و DoH/DoT برنامه/مرورگر
پوشش داده نمی‌شوند؛ رفتار systemd-resolved/LAN فقط با شبیه‌سازی source-faithful
بررسی شده است (روش شاهد، نه ادعای پوشش). پاسخ‌های
مسیر مستقیم به‌صورت passive روی writer لینک مشاهده می‌شوند تا یک نقشهٔ کوتاه‌عمر
IP→نام در حافظهٔ سرویس TUN فقط برای برچسب نمایشی پیشنهاد IP بسازند (D78، §۱۱)؛
پیشنهاد خودکار IP-literal ساخته نمی‌شود و این برچسب برای پیشنهاد IP حاصل از
`diagnose`/`recheck` دستی یا پیشنهاد موجود است (D79). مشاهدهٔ passive هیچ
کوئری/پاسخ اضافه، مسیر DNS تازه یا فیلد عمومی status نمی‌سازد و با disable/stop
پاک می‌شود. DoH/DoT روی TCP مسیر عادی SOCKS/pool را طی می‌کنند.

**مرز DNS-through-pool (D80/R16-I-1؛ تأییدشده ۲۰۲۶-۱۲-۱۹؛ R16-I-1A..F
پیاده/اثبات‌شده با fixture محلی، R16-I-1G نهایی/بازبینی‌شده با verdict `Ready with
findings` (minors بسته شد)؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد).**
این یک سوئیچ opt-in و مستقل از mode/`udp_mode` است و DNS
سیستم را تغییر نمی‌دهد؛ پیش‌فرض خاموش و رفتار off/TUN-off/stopped همان فاز اول
است. مالکیت بین دو جزء تقسیم می‌شود: **سرویس TUN** مالک capture، route و یک
relay کوچک loopback برای DNS خام است، چون `redirect` outbound در سند ثابت core
فقط برای عمر core ثابت است؛ سرویس TUN از engine فقط target معتبر loopback و
`dns_mode=direct|pool` می‌گیرد، هرگز resolver URL/pool/exit/سیاست مقصدی
نمی‌گیرد، و DNS mode/target را در lease نگه می‌دارد تا restart/adopt
fail-closed باشد. **engine/control** مالک اعتبارسنجی resolver، forwarder
loopback، exchange DoH و fail-closed است؛ dial resolver یک **exception صریح
DNS-egress** است که فقط از فیلتر approved-destination عبور می‌کند ولی همان
pool selector فعلی را به کار می‌برد، health/انتخاب را تغییر نمی‌دهد و query را
روی exit/resolver دیگر replay نمی‌کند (برای truthful بودن `targeted` و
`all-direct` واجب است). resolver URL فقط تنظیم صریح کاربر در config است (نه
import)، در State/backup نیست و در status/tray/log/lease ظاهر نمی‌شود.
پوشش فقط بسته‌های واردشده به TUN است؛ D15/D29 برای این milestone بدون تغییرند
و محدودیت systemd-resolved per-link صادقانه مستند می‌شود (بدون integration).
موتور همیشه‌خارجی Xray با TUN و DNS-through-pool سازگار است (D89؛ exclusion قدیمی
D73 حذف شد)؛ relay سرویس TUN، swap زندهٔ `tun.configure`، lease-adopt و سیاست
fail-closed با helper قدیمی پیاده شده‌اند و R16-I-1F آن‌ها را فقط با fixture
محلی/کانتینر `--internal` و `resolv.conf` لوپ‌بک runtime-اثبات کرد (۳۴۰ PASS/۰
FAIL/۰ BLOCKED، `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`)؛ systemd-resolved،
شبکهٔ LAN و app-DoH فقط شبیه‌سازی source-faithfulاند، پنجرهٔ ~۱٫۲s سرویس‌پایین
محدودیت مستند D29/R-25 است (نه fail-closed)، و tray فقط offline-unit آزموده شد.
قرارداد نرمال در `contracts.md §۱۲` و پذیرش A25 (A-DNS) است؛ انتشار minor پس از
بازبینی/تست مستقل و گیت‌های انتشار انجام می‌شود و یادداشت آن طبق D60 بخش
`## Post-install / migration commands` را برای `sudo routelatch tun setup` دارد.

**به‌روزرسانی follow-up (D82/A27؛ ۲۰۲۶-۱۲-۲۴؛ پیاده/اثبات‌شده در A..D؛ ۲۰۲۶-۱۲-۲۵).** برای milestone
`R16-I-3`، همین مرز به سه شکل گسترش یافت و §۹ زیربنای آن را حفظ می‌کند:
resolver URL می‌تواند hostname ASCII معتبر داشته باشد؛ در این حالت destination
یک `DestDomain` است که خود exit آن را حل می‌کند (نه engine، نه resolver محلی/
سیستم) و SNI/certificate verification/HTTP authority از همان hostname می‌آید؛
`dns.resolver_server_name` اختیاری فقط برای URL IP-literal هویت TLS/HTTP را از
یک hostname می‌گیرد در حالی که dial همچنان به همان IP از pool است؛ و forwarder
redirectهای ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ را حداکثر سه hop با همان قواعد اعتبارسنجی،
بازسازی body/POST، حل نسبی Location طبق RFC 3986 §5.2، قاعدهٔ واحد canonical path §۲.۱ برای request target و visited key در URL اولیه و redirectها، loop detection، اتصال و TLS تازه و
timeout مشترک دنبال می‌کند. هر target/redirect از همان exception DNS-egress و
same selector/fence بدون direct fallback می‌گذرد؛ resolver می‌تواند query را
به target مجاز هدایت کند و این مرز trust صریح مستند است. D21 برای URL/hostname/
server name/query/redirect target و response metadata برقرار است؛ config schema
روی ۲، backup فقط State و relay/TUN/lease/wire بدون تغییر ماندند. مرجع کامل
`docs/r16-i-3-dns-followup.md` و `contracts.md §۱۲.۹` است؛ شاهد ثبت‌شده/نهایی
A..D با fixture محلی/loopback و کانتینرهای گیت‌شدهٔ ایزوله runtime-اثبات شد (۸۱۲
PASS/۰ FAIL/۰ BLOCKED؛ `spike/tun/evidence/r16i3-2026-12-25/`)؛ یک اجرای اولیهٔ
گیت‌شدهٔ host پیش از اعمال گارد lease زندهٔ helper را موقتاً on-pool کرد و
بلافاصله با `dns off` به direct/on برگشت (بدون تغییر host config/network/
`/etc/resolv.conf`؛ `RESULTS.md`)؛ بازبینی مستقل `Ready` و تست مستقل PASS
شدند؛ E مستندات نهایی/آمادگی انتشار است و `v1.30.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد
(commit `ae0aadc`، annotated tag `42bc9ba9…`، ۱۷ دارایی)؛ آخرین انتشار عمومی
`v1.30.0` است.

**سه‌حالت UDP
(D44/`contracts.md §۱۱`):** `on-block` پیش‌فرض است؛ UDP غیرDNS همان ماتریس
mode/rule TCP را دنبال می‌کند و هر محدودیت pool/exit/pin/payload را block/drop
می‌کند. `on-fallback` همان ماتریس را دنبال می‌کند و محدودیت‌ها را مستقیم
می‌فرستد؛ اگر engine کاملاً قطع شود، TUN مسیر direct را می‌گیرد. `off` UDP
proxy را خاموش می‌کند و TUN همهٔ UDP غیرDNS را مستقیم می‌فرستد (SOCKS صریح
`0x07`). دامنهٔ تأییدشده (IP/CIDR یا QUIC sniff در engine؛ v1/v2/draft29) در
`on-*` از pool و مقصد غیرتأییدشده در targeted مستقیم می‌رود (all-proxy همه از
pool، all-direct همه مستقیم). **مسیر direct از ۲۰۲۶-۱۲-۰۲ endpoint-independent
است:** هر association حداکثر یک سوکت unconnected برای هر family دارد و همهٔ
flowهای IP غیرloopback همان association از آن می‌فرستند/می‌خوانند؛ پاسخ از هر
source (peer-reflexive) به client برمی‌گردد. این برای STUN/ICE (WebRTC/Jitsi)
لازم است: با سوکت connected per-destination، mapping هر destination جدا می‌شد و
پاسخ peer به پورت STUN دور ریخته می‌شد. مسیر pool همچنان per-destination است و
full-cone سمت exit را تضمین نمی‌کند. از R16-J-3 سرویس TUN UDP را sniff نمی‌کند: patch
dispatcher مسیر UDP را از sniff کنار می‌گذارد (TCP `http,tls` بدون تغییر) و
انتظار ~۲۰۰ms حذف شده است؛ دامنه از payload در engine استخراج می‌شود. دامنه فقط
هویت سیاست است و dial target همان IP datagram می‌ماند. فهرست `bypass` (D64) در
همان router اعمال می‌شود: TCP و UDP با هویت دامنه از entry دامنه/سuffix و UDP
بدون هویت فقط از entry IP/CIDR؛ مقصد bypass در `on-block` مستقیم می‌رود و بقیهٔ
مقاصد تأییدشده همچنان fail-closed می‌مانند. TUN قاعدهٔ جدیدی برای bypass ندارد.
ECH/نسخهٔ ناشناس/Initial ناقص فقط IP/CIDR دارد و
outer SNI هویت مقصد نیست؛ این همان محدودیت TCP/ECH است و ادعای حفاظت ECH
نیست. UDP اثبات مقصد ندارد؛ در `on-block` اگر pool/exit/pin/payload نتواند
flow را حمل کند block/drop می‌شود؛ در `on-fallback` همان flow **مستقیم** می‌رود
(`udp_direct_fallback`، نه بلاک) و در `off` از ابتدا direct است. TCP همیشه
fail-closed می‌ماند؛ در `on-block` قطع کامل engine برای UDP هم fail-closed است
و در `on-fallback` TUN مسیر direct را می‌گیرد.
**D69 (۲۰۲۶-۱۲-۰۷):** capability هر exit فقط passive نمایش داده می‌شود
(`pool list.udp_capability`: `capable|incapable|unknown`). پاسخ datagram شاهد
مثبت است، رد صریح/گپ ثابت غیرشرطی شاهد منفی، و شاهد مختلط/منقضی/غایب یا نبود
engine → `unknown`؛ هیچ probe فعالی اجرا نمی‌شود. کش همان حافظهٔ bounded
(TTL ۳۰m، ۲۵۶ entry) است، port/مقصد را بیرون نمی‌دهد و به health/ranking/
cooldown/selection TCP وصل نمی‌شود. `udp_failover` (پیش‌فرض off) پیش از ارسال
اولین datagram و فقط برای رد صریح capability حداکثر یک exit دیگر را با همان
PolicyVersion امتحان می‌کند؛ انتخاب دوم read-only است و `Selector.Current`، pin،
health و ranking را عوض نمی‌کند. timeout/ambiguous/payload/sidecar، بعد از هر
Send و `migrateDirect` retry نمی‌سازند؛ bytes replay نمی‌شوند و اگر retry هم
ناتوان بود همان block/direct موجود اعمال می‌شود. «ترجیح اولیهٔ exit آگاه از UDP»
و probe فعال در این batch تعویق شده‌اند (D69).
health/ranking/cooldown TCP تغییر نمی‌کند و جدول flow/capability فقط در حافظه و
کران‌دار است. R16-J-2 مسیر SOCKS/engine، R16-J-3 مسیر TUN و R16-J-4
transport/exit را پیاده کردند؛ patch dispatcher تأخیر sniff UDP را حذف کرد و
patch استک سقف flow/queue/idle و flush را اعمال می‌کند. A17 برای ترافیک غیرUDP
دست‌نخورده است؛ **A18 در R16-J-6 (۲۰۲۶-۱۱-۳۰) با ماتریس ۲۰/۲۰ PASS و
محدودیت‌های مستند Accepted with limits شد و R16-J کامل است**؛ نمونهٔ real-exit
منفی ماند (۰/۱۰) و بازبینی مستقل batch J-6 pending است.

**UDP transport/exit (R16-J-4، به‌روزشده R43-2).** importer و engine برای VLESS فقط سه flow
خالی، `xtls-rprx-vision` و `xtls-rprx-vision-udp443` را می‌پذیرند؛ هر flow دیگر
و هر flow روی Trojan/SOCKS5/hysteria2 رد می‌شود. VLESS (plain/XUDP) و Trojan
datagram را روی stream transportهای `raw`/`tls`/`ws`/`grpc` حمل می‌کنند و
matrix runtime با IPv4/IPv6 و ۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲B عبور کرده است. Shadowsocks
سوکت UDP جداگانه با AEAD هر بسته دارد و VMess فرمان UDP را روی stream می‌فرستد
(غیر53/443 با mux.cool/XUDP، 53/443 ساده)؛ R43-2 مسیر غیر53/443 را روی loopback
IPv4/IPv6 با همان payloadها و drop over-cap اثبات کرد، ولی فرمان سادهٔ 53/443
source-inferred است (مقصد ممتاز bind نشد). در frontend، هر flow
pool یک reader مستقل دارد که پاسخ engine را به کلاینت SOCKS برمی‌گرداند؛
نبودن این reader یک رگرسیون از `6c03aad` (v1.13.1) بود و تا v1.21.2 وجود داشت که در
R43-2 با تست pool-reply و acceptance SS/VMess بسته شد. Vision
`-udp443` روی TLS عبور کرده و R43-5 (۲۰۲۶-۱۲-۰۷) در محیط ایزولهٔ `unshare -rn`
(uid 0، `CAP_NET_BIND_SERVICE`) سرور Vision را روی TCP/443 و echo مقصد را روی
UDP/443 با bind ممتاز اجرا کرد و datagram ۱۴۵۲ عبور کرد؛ این شاهد ایزوله/loopback
است و UDP/443 روی exit/provider واقعی همچنان unproven است. XHTTP در R43-3 (۲۰۲۶-۱۲-۰۷)
برای رکوردهای flow-empty VLESS/Trojan روی H2/TLS، REALITY/H2 و H3/QUIC در همان
pilot باز و روی loopback اثبات شد؛ flow Vision روی XHTTP برای UDP gap ثابت
می‌ماند (هیچ سلولی اجرا نشد)، VMess XHTTP، mux عمومی و h3 عمومی بیرون‌اند و
XHTTP real-exit unproven است (Vision ساده/443 جدا gap می‌ماند). ALPN دقیق
`["h3"]` را هسته/config اعمال می‌کند نه validation محصول؛ ALPN چندعضوی H2
می‌شود و H3-proven نیست. خروجی SOCKS5 با adapter خودمان یک UDP ASSOCIATE واقعی باز
می‌کند: کانال کنترل تا پایان flow می‌ماند، BND wildcard با آدرس سرور جایگزین
می‌شود و RSV/FRAG/ATYP خودمان framing می‌شود. hysteria2 همان کلاینت را روی
`mixed` inbound لوپ‌بک sidecar استفاده می‌کند؛ نبود runtime یا refusal/timeout
sidecar به `blocked_capability` بدون entry کش map می‌شود. فقط refusal صریح
SOCKS5 (`0x02` ruleset denial، `0x07` unsupported، `0x08` ATYP unsupported) کش
incapability می‌سازد؛ کدهای گذرا `exit_unreachable` می‌مانند.

**payload/MTU policy (R16-J-4).** سقف pool همان ۱۴۷۲ IPv4/۱۴۵۲ IPv6 است و
engine بزرگ‌تر از آن را با `blocked_payload` رد می‌کند (۱۴۷۳/۱۵۰۰ IPv4 و
۱۴۵۳/۱۵۰۰ IPv6 در J-6 runtime؛ در J-4 فقط ۱۴۷۳ runtime و ۱۴۵۳ source بود). در `on-fallback` یک تلاش direct با
`policy_fallbacks` و `udp_direct_fallback` انجام می‌شود و اگر direct هم رد کند
دقیقاً یک‌بار drop و شمارش می‌شود؛ `on-block` هیچ تلاشی نمی‌کند. مسیر direct
عادی (LAN و DNS/EDNS0) سقف ۱۴۷۲/۱۴۵۲ ندارد تا datagram بزرگ LAN/DNS قابل‌تحویل
بماند؛ فقط flowی که قبلاً fallback شده سخت‌بند همان سقف است. cancellation
(سوییچ mode/sweep/Stop) هیچ شمارنده یا هشداری نمی‌سازد، حتی برای flow در حال
اجرا و مسیر sidecar.

**bypass socketهای engine (R16-J-4).** engine یک egress controller مشترک
می‌گیرد و علاوه بر dialهای core، dial کنترل SOCKS5 UDP، سوکت relay غیرلوپ‌بک و
dial موجود SOCKS5 CONNECT را زیر TUN به interface فیزیکی bind می‌کند؛ ترافیک
لوپ‌بک sidecar (hysteria2) مستثناست تا به inbound محلی برسد و مسیر QUIC خود
sidecar همچنان از `default_interface` سطح route بیرون TUN می‌ماند. این bind از طریق
همان seam و با `SO_BINDTODEVICE` بررسی شده است، نه در یک اجرای TUN واقعی؛ این
محدودیت در checkهای J-4 ثبت است.

**UDP route/configure/flush (R16-J-3).** document ثابت TUN یک outbound
`rl-tun-udp-direct` (freedom روی interface فیزیکی) را از شروع core دارد، بنابراین
سوییچ mode هیچ restart درون‌process یا core دوم لازم ندارد. `tun.configure` با
enum معتبر `udp_mode` مجموعهٔ rule ثابت UDP را بازتولید می‌کند و با
`AddRule(shouldAppend=false)` هستهٔ pin‌شده جایگزین می‌کند؛ سپس flowهای
source-keyed را زیر سقف ۵۰۰ms flush می‌کند و `flushed_flows` را برمی‌گرداند.
flush شکست‌خورده یا خارج از بودجه، route را rollback و `udp_state=mismatch`
می‌گذارد، نه applied. liveness با TCP connect به SOCKS لوپ‌بک و handshake
SOCKS5 UDP ASSOCIATE (بدون datagram) سنجیده می‌شود (دو شکست/بازیابی، ~۵۰۰ms،
timeout ۴۰۰ms)؛ در `on-fallback` مسیر به direct و در `on-block` به blackhole
(`rl-block`، drop + `blocked_engine_down`) می‌رود. `udp_last` و ring کران‌دار
`engine_down` (۶۴ entry؛ prune قدیمی‌تر از ۲۴h با نگه‌داشتن جدیدترین) در lease
می‌مانند تا status پس از restart engine/سرویس صادق بماند. سقف سمت TUN: ۱۰۲۴ flow،
queue ۶۴، idle ۱۲۰s با reaper؛ dropهای cap در `dropped_caps` شمرده می‌شوند.

**پچ overlay هستهٔ pin‌شده.** RouteLatch هسته را از module cache فقط‌خواندنی
می‌خواند و فایل‌های تغییرکردهٔ Xray را زیر `patches/xray-core/<version>/` نگه
می‌دارد. Go 1.27 جایگزینی overlay برای فایلی زیر `GOMODCACHE` را رد می‌کند
(«Files beneath GOMODCACHE must not be replaced»)، پس `scripts/xray-overlay.sh`
ماژول pin‌شده را یک‌بار در `.build/xray-core/<version>/` (git-ignored) کپی
می‌کند و `overlay.mod`/`overlay.sum`/`overlay.json` گذرا می‌سازد؛ `replace`
فقط در همین modfile تولیدشده است و `go.mod`/`go.sum` مخزن تغییر نمی‌کنند.
`scripts/build.sh`، CI، build محصول در acceptance و PR template از overlay
استفاده می‌کنند. compile guard در `internal/tun/patch_guard.go` به marker پکیج
patch‌شده ارجاع می‌دهد، پس `go build` بدون overlay عمداً شکست می‌خورد.
hunkها (فایل‌های MPL-2.0، بدون تغییر مجوز RouteLatch):

| فایل | تغییر |
| --- | --- |
| `proxy/tun/udp_fullcone.go` | flush کران‌دار map منبع‌محور با generation counter، آزادکردن bufferهای صف، سقف queue ۶۴ و flow ۱۰۲۴، idle ۱۲۰s و reaper، `dropped` |
| `proxy/tun/stack.go` | `FlushUDPFlows`/`UDPMetrics`، flush/reaper هنگام Close، خواندن `IdleTimeout` |
| `proxy/tun/handler.go` | marker کامپایل، delegate کردن flush/metrics، idle ۱۲۰s، بستن device TUN پیش از stack |
| `app/dispatcher/default.go` | رد sniff UDP، بدون تغییر مسیر TCP `http,tls` |
| `proxy/blackhole/blackhole.go` | شمارندهٔ process-global drop UDP برای `rl-block` |

شمارندهٔ blackhole یک total process-global است و فقط تحت فرض یک core/یک document
TUN در هر process معتبر است (AGENTS.md)؛ با core دوم به اشتراک می‌رفت. جزئیات و
توجیه هر hunk در `patches/xray-core/README.md` و تعهد مجوز در
`docs/licensing.md`/`THIRD-PARTY-NOTICES.md` است.

**مسیر DNS/UDP (D30/D31/D32/D42/D80).** DNS-through-pool و پوشش UDP در فاز اول
نبودند و هر کدام یک task جدا گرفتند. طرح DNS-through-pool در ۲۰۲۶-۱۲-۱۹ با
D80/A25 تأیید و در R16-I-1A..F پیاده شد؛ relay/live configure/lease-adopt با
fixture محلی/کانتینر `--internal` اثبات شدند (بدون resolver عمومی/real-exit)؛
R16-I-1G نهایی/بازبینی‌شده است و `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد؛
پیش‌فرض خاموش و DNS مستقیم می‌ماند. **D82/A27 (۲۰۲۶-۱۲-۲۴؛ پیاده/اثبات‌شده در
A..D؛ ۲۰۲۶-۱۲-۲۵)** follow-up `R16-I-3` را برای hostname resolver از طریق exit،
`dns_resolver_server_name` اختیاری و bounded redirectها پیاده کرد؛ همهٔ شاهد
ثبت‌شده/نهایی A..D با fixture محلی/loopback و کانتینرهای گیت‌شدهٔ ایزوله
runtime-اثبات شد (۸۱۲ PASS/۰ FAIL/۰ BLOCKED)؛ یک اجرای اولیهٔ گیت‌شدهٔ host
پیش از اعمال گارد lease زندهٔ helper را موقتاً on-pool کرد و بلافاصله با `dns
off` به direct/on برگشت (بدون تغییر host config/network/`/etc/resolv.conf`؛
`RESULTS.md`)؛ بازبینی مستقل `Ready` و تست مستقل PASS شدند؛ E مستندات
نهایی/آمادگی انتشار تکمیل شد و `v1.30.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد (commit
`ae0aadc`، annotated tag `42bc9ba9…`)؛ helper/wire/lease بدون تغییر تأیید شد و رفتار پیش‌فرض DNS خاموش/مستقیم
می‌ماند. UDP در R16-J تحقیق شد و D32 آن را به
pilot جداگانهٔ opt-in منتقل کرد؛ D42 دامنه را تعیین کرد و R16-J-1 قرارداد/پذیرش
را نوشت.
R16-J-2 مسیر SOCKS/engine، R16-J-3 مسیر TUN/configure/flush و R16-J-4
transport/exit + ماتریس runtime را پیاده کردند؛ J-5 نمونهٔ واقعی pool را اجرا
کرد ولی شاهد عبور UDP نداد (۰/۱۰) و R16-J-6 ماتریس A18 را ۲۰/۲۰ PASS با
محدودیت‌های مستند پذیرفت؛ **A18 Accepted with limits است و R16-J کامل است** و
ادعای پوشش فقط در همان محدودهٔ اثبات‌شده مجاز است. رفتار **منتشرشده** همان بلاک
فاز اول است و `v1.5.0` (minor) پس از گیت‌های انتشار می‌آید. D44 `on-block` را
پیش‌فرض می‌کند. هیچ‌کدام بدون قرارداد/acceptance جدید پیاده نمی‌شوند و D29 را
برای فاز اول تغییر نمی‌دهند.

**IPv6.** TUN دو-stack است و routeهای `::/1` و `8000::/1` هم به TUN می‌روند تا
نشت IPv6 نباشد. gatewayهای غیرقابل‌مسیریابی (IPv4 benchmarking و ULA) انتخاب
می‌شوند تا با LAN معمول تصادم نکنند. مقصد IPv6-only از همان exit/pool یا direct
پیروی می‌کند؛ اگر exit IPv6 نداشته باشد خطای روشن می‌دهد.

**دامنه و sniffing.** Xray TUN فقط IP می‌بیند. برای TLS (SNI) و HTTP (Host)
sniffing روشن است و دامنهٔ بازیابی‌شده به SOCKS تحویل می‌شود تا قانون
domain/domain_suffix کار کند. **وقتی دامنه بازیابی شود، همان دامنه هویت مقصد
است و قانون IP/CIDR برای آن flow اضافه اعمال نمی‌شود**؛ برای ECH، QUIC یا پروتکل
بدون metadata دامنه در دسترس نیست و فقط قانون IP/CIDR اعمال می‌شود. این
اولویت دامنه باید در status/docs باشد و پنهان نشود. sniffing فقط metadata همان flow را در حافظه می‌خواند و در
log/state نوشته نمی‌شود (D21).

**چرخهٔ عمر و fail-closed.** `tun on` فقط در mode غیر stopped مجاز است. توقف
(`mode stopped`)، Quit و uninstall اول TUN را می‌بندند و بعد listenerها را؛ اگر
بستن TUN شکست بخورد، توقف fail می‌شود تا سیستم در حالت blackhole رها نشود. در
آمادگی startup، پوشش جاماندهٔ نامعلوم یا disableنشده با فعال نگه‌داشتن bypass
engine همراه است و listenerها با warning باز می‌شوند؛ اگر bypass قابل برقراری
نباشد (احتمال loop) یا mode برابر stopped باشد و disable شکست بخورد، آمادگی
قبل از listenerها متوقف می‌شود. نبود helper فقط warning و TUN خاموش است، نه
شکست proxy. بودجهٔ request/shutdown از عملیات ۳۰ثانیه‌ای سرویس و re-sync
جانبی بزرگ‌تر است تا disable موفق به timeout کاذب تبدیل نشود. با
مرگ/ crash خود engine، سرویس TUN و routeها می‌مانند و SOCKS در دسترس نیست، پس
اتصال‌های TCP refuse/blackhole می‌شوند (fail-closed). UDP در `on-block` هم drop
می‌شود و فقط `on-fallback` پس از liveness مستقیم می‌شود؛ `off` از ابتدا direct است.
restart engine همان TUN را دوباره پیدا می‌کند. اگر خود سرویس TUN از کار بیفتد یا restart شود، تا بازسازی TUN یک
پنجرهٔ محدود fail-open وجود دارد؛ status/آیکن باید آن را قرمز/هشدار نشان دهد و
engine باید بازسازی را retry کند. یک kill-switch دائمی (firewall blackhole مستقل)
خارج از فاز اول است و تصمیم جدا می‌خواهد.

**ماندگاری و آمادگی.** انتخاب TUN در config ذخیره می‌شود و پس از restart/login
خودکار فعال می‌شود، اگر helper نصب و مجاز باشد؛ در غیر این صورت TUN خاموش
می‌ماند و status/آیکن warning روشن می‌دهد (بی‌صدا خاموش نمی‌شود). `status.ready`
همچنان آمادگی management/listener را می‌سنجد؛ TUN یک فیلد/زیرحالت جدا دارد و
readiness کل app را به آن گره نمی‌زند، چون نبود helper نباید proxy عادی را از کار
بیندازد.

**tray و CLI.** زیرمنوی Coverage در tray یک toggle «System-wide (TUN)» با وضعیت
on/off/starting/error و دلیل امن دارد؛ بج TUN در پایین-راست برای
active/error/desired-off رنگ/شکل متفاوت دارد. **بازنگری D91 (۲۰۲۶-۱۲-۲۹):**
نصب/حذف helper از tray با دو job `Install/repair TUN helper…`/`Remove TUN
helper…` و مرز `Administrator`/pkexec (`--disable-internal-agent`، argv ثابت
`tun setup [--socks <configured>]`/`tun uninstall`) ممکن است؛ gate آن فقط با
TUN status معلوم در `off`/`error`/`unavailable` (از جمله stopped) باز است و
در on/starting/stopping یا status نامعلوم/engine گذرا با دلیل ثابت disabled
است. `routelatch tun setup|uninstall|status|on|off` همچنان CLI موجود است و
setup/uninstall privileged/بدون management socket‌اند؛ tray دیگر کاربر را به
sudo در ترمینال ارجاع نمی‌دهد و هرگز TUN را بی‌صدا خاموش نمی‌کند. هیچ مقصد،
URL، نام exit یا credentialی در label/notification/log نمی‌رود (D21/D28؛ تنها
استثنای زندهٔ اعلان پیشنهاد جدید طبق D87 هرگز log/ذخیره نمی‌شود؛ فهرست صریح
`rejected_proposals` طبق D92 در state/backup ذخیره و فقط در فهرست proposals
با redaction D65 نمایش داده می‌شود).

**محدودیت سطح ۳.** stack پیش از اثبات اتصال مقصد به TCP پاسخ می‌دهد؛ بنابراین
شکست pool در TUN به‌صورت بستن/reset همان flow دیده می‌شود، نه refuse فوری.
هیچ fallback مستقیمی رخ نمی‌دهد، ولی تجربهٔ خطا با listenerهای HTTP/SOCKS یکی
نیست و باید مستند شود (R-27). ICMP Echo هم محلی پاسخ داده می‌شود و reachability
واقعی را ثابت نمی‌کند.

**تغییر شبکه.** در فاز اول، تغییر interface فیزیکی پیش‌فرض (Wi-Fi↔Ethernet،
VPN، suspend/resume) خودکار به bypass جدید منتقل نمی‌شود؛ ممکن است تا
`tun off/on` خطا یا مسیر کهنه بماند. R16-A رفتار route monitor را می‌سنجد و
در غیر این صورت watch/restart تصمیم بعدی است؛ status باید خطا را نشان دهد
(R-28).

**چرا این طراحی.** TUN در همان process engine یک controller سراسری و lifecycle
route را وارد می‌کند که با ممنوعیت restart درون‌process و مدل process-level
D26 ناسازگار است. جداکردن TUN به یک سرویس کوچک با capability محدود، این
ریسک‌ها را از engine دور می‌کند و اجازه می‌دهد سیاست/registry/D13 در engine
واحد بمانند. گزینه‌های ردشده: TUN داخل engine (state سراسری/restart)، اجرای
engine با root (سطح حمله)، و sing-box به‌عنوان موتور TUN اصلی (وابستگی GPL و
مدل سیاست دوم).

## ۱۰. محیط سیستم، نمایش tray و میانبر دسکتاپ (D49/D50/D52)

**لایهٔ محیط پروکسی سیستم (D49).** این لایه مالکیت **اپلیکیشن** است، نه مالکیت
ارائه‌دهندهٔ اشتراک یا پروکسی: import/subscription فقط رکورد pool می‌سازد و هیچ
مسیری برای نوشتن env، فایل shell، تنظیم دسکتاپ یا systemd ندارد. مقادیر از همان
`BuildProxyEnvironment` می‌آیند که `routelatch env`/`exec` برای فرزند می‌سازند
(listenerهای loopback و `NO_PROXY` شامل local/LAN IPv4 و `::1` به‌همراه entryهای
بی‌خطر `bypass`: suffix/IP/IPv4 CIDR؛ IPv6 prefix فقط در router)،
پس دو سطح نمی‌توانند از هم drift کنند و هیچ secretی در فایل نیست. تغییر `bypass`
فایل‌های env و `noproxy` در npm و setting دسکتاپ را best-effort تازه می‌کند؛ مقدار
`ignore-hosts`/`NoProxyFor` که کاربر دست‌کاری کرده باشد overwrite نمی‌شود.
**D66:** یک ترجیح additive `proxy_env.socks` (پیش‌فرض false) فقط رندر
`ALL_PROXY`/`all_proxy` را عوض می‌کند: با true مقدار `socks5h://<SOCKS5 listener>`
(remote DNS) است و `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` و قواعدشان HTTP می‌مانند.
`env on/off/auto` سه‌حالتی و گیت listener دست‌نخورده‌اند؛ toggle socks وقتی env
applied است همان فایل‌ها و `Applied` map را اتمیک بازنویسی می‌کند و با off فقط
ترجیح ذخیره می‌شود. در tray همین ترجیح با checkbox `SOCKS ALL_PROXY (socks5h)`
و action `env.socks` در دسترس است (D91). کلاینت بدون `socks5h` می‌تواند `socks5://` را دستی بگذارد؛
UDP ASSOCIATE فقط در `udp_mode` `on-block`/`on-fallback` در دسترس است و QUIC
مرورگر همچنان TUN می‌خواهد.

یک مجموعهٔ **per-user** و یک **نویسنده** دارد: drop-in
`environment.d/90-routelatch-proxy.conf`، فایل `routelatch/env.sh` و یک بلوک
marker‌دار در rcهای موجود (`.zshrc`/`.bashrc`/`.bash_profile`/`.profile`؛ اگر
هیچ‌کدام نباشد `.profile` ساخته می‌شود). همهٔ نوشتن‌ها از سرویس single-writer
(`internal/platform.ProxyEnvManager` پشت opهای `env.status`/`env.set`/`env.socks`) می‌گذرند؛
CLI از management socket می‌آید و فایل را مستقیم نمی‌نویسد. فایل کامل با marker
خط اول و بلوک rc با marker شروع/پایان شناخته می‌شود؛ preflight پیش از هر نوشتن
فایل غیرمالک، فایل کامل symlink‌شده یا marker ناقص را رد می‌کند و هیچ فایلی
overwrite نمی‌شود (rc symlink مجاز است چون فقط بلوک ویرایش می‌شود). هر فایل
با temp هم‌دایرکتوری + `rename` + `fsync` جایگزین می‌شود، mode موجود حفظ
می‌شود و فایل تازه `0600` است؛ حذف فقط فایل/بلوک خودمان را برمی‌دارد و بقیهٔ
فایل بایت‌به‌بایت می‌ماند. apply تراکنشی است: خطای هر نوشتن، نوشته‌های قبلی همان
تماس را حذف یا به محتوای قبلی بازمی‌گرداند و `applied_at` تنها پس از موفقیت کامل
ثبت می‌شود.

سه حالت `auto|on|off` است و به mode مسیریابی و `udp_mode` کاری ندارد: `auto`
(پیش‌فرض) از applied‌بودن پروکسی دسکتاپ پیروی می‌کند، `on` مستقل از دسکتاپ
اعمال می‌شود و `off` هرگز اعمال نمی‌شود؛ گذار دسکتاپ فقط در `auto` بازنویسی
می‌کند. **revert روی stopped/shutdown عمدی است:** listener loopback که مرده باشد
پروسه‌های جدید را به پورتی می‌فرستد که کسی سرو نمی‌کند، پس سرویس با
stopped/shutdown فایل‌ها را برمی‌گرداند (در shutdown پیش از بستن listener) و هر
start بعدی که listener باز کند دوباره apply می‌کند. revert ضمنی فقط
وقتی انجام می‌شود که همین state یک apply موفق را ثبت کرده باشد تا سرویسی که در
stopped بالا آمده محیط instance دیگری را پاک نکند؛ `off` صریح همیشه revert است.
**پروسهٔ در حال اجرا env خود را عوض نمی‌کند:** این لایه فقط پروسهٔ جدید را
می‌گیرد و «interception» نیست؛ برنامه‌های باز همچنان کار پروکسی دسکتاپ‌اند و
هیچ ادعای پوشش برای آن‌ها مجاز نیست.

**گسترش D62 — ابزارهای کاربر و پکیج‌منیجرهای سیستمی.** D49 سه لایهٔ per-user دیگر
هم دارد و همه از همان `ProxyEnvValues` می‌آیند: فایل کامل
`$XDG_CONFIG_HOME/routelatch/gitconfig` که یک بلوک marker‌دار `[include]` در
`~/.gitconfig` آن را include می‌کند؛ بلوک marker‌دار در `~/.npmrc`؛ و بلوک
marker‌دار داخل `[global]` در `$XDG_CONFIG_HOME/pip/pip.conf`. pip عمداً بلوک را
داخل section موجود می‌گذارد چون configparser آن section تکراری را رد می‌کند؛ اگر
`[global]` نباشد یک section ساخته می‌شود. این سه فایل در حالت عادی «present without
our block» هستند، پس فقط بلوک خودمان حذف/جایگزین می‌شود و rest فایل بایت‌به‌بایت
می‌ماند؛ `applied` پایه (environment.d + env.sh + rc) به این سه وابسته نمی‌شود تا
نبود یک ابزار، لایهٔ shell/systemd را نیمه‌کاره نشان ندهد.

لایهٔ **پکیج‌منیجر سیستمی** اختیاری و root-owned است و از engine جدا می‌ماند. کاربر
یک‌بار `sudo routelatch env system setup [--proxy URL]` را (از CLI با sudo یا از
tray با `Install/repair package-manager proxy helper…` و مرز `Administrator`/pkexec
با argv ثابت `env system setup --proxy http://<configured HTTP listener>` و فقط
وقتی config معلوم است؛ D91) اجرا می‌کند؛ این فرمان یک
systemd socket-activated service (یک process به‌ازای هر request) زیر
`routelatch-proxy.socket`/`routelatch-proxy@.service`، binary زیر
`/usr/libexec/routelatch/`، config root-owned و یک tmpfiles.d entry نصب می‌کند.
سوکت `0600` به uid کاربر engine تعلق دارد؛ helper با `SO_PEERCRED` همان uid را
بررسی می‌کند و root یا کاربر دیگر را رد می‌کند. URL loopback HTTP در setup در همان
config root-owned تثبیت می‌شود و درخواست listener دیگر رد می‌شود. request فقط
`apply`، `revert` یا `status` است؛ helper هیچ path، متن یا کلید دلخواهی نمی‌گیرد. خروجی فقط دو drop-in ثابت است: APT
(`/etc/apt/apt.conf.d/95-routelatch-proxy.conf`) و DNF5
(`/etc/dnf/libdnf5.conf.d/95-routelatch-proxy.conf`). فایل‌های اصلی
`/etc/apt/apt.conf`، `/etc/dnf/dnf.conf` و configهای pacman/zypper هرگز ویرایش
نمی‌شوند؛ DNF4 و pacman/zypper به همان env یا تنظیم مستند خودشان تکیه می‌کنند.
helper فایل بدون marker را overwrite یا حذف نمی‌کند، با temp هم‌دایرکتوری +
`rename` + `fsync` می‌نویسد و در systemd sandbox با `ProtectSystem=strict` فقط
دو directory مجاز را writable می‌بیند. `env on`/`env auto` پس از فایل‌های کاربر
همان URL را به helper می‌دهند؛ `env off` و stop/shutdown هم لایهٔ کاربر و هم
helper را revert می‌کنند. نبود helper یا خطای آن فقط notice/status است و routing
را unavailable نمی‌کند؛ `env system uninstall` helper و drop-inهایش را پاک می‌کند.
از tray همین نصب/حذف با `Administrator`/pkexec و بدون terminal/shell/خروجی خام
انجام می‌شود؛ پس از موفقیت helper ردیف `System package managers` و
`env.status`/proxy status تازه می‌شوند. setup هر دو helper
(`internal/tun/setup` و `internal/systemproxy/setup`) کاربر فراخوان را ابتدا از
`SUDO_UID` و سپس `PKEXEC_UID` می‌خواند و مقدار نامعتبر/`0` را رد می‌کند (D91).
`env.status`/`env.set` فیلد additive `system {installed,applied,files,notice}` را
برمی‌گردانند و مقدار URL/secret را افشا نمی‌کنند.

لایهٔ `systemctl --user set-environment`/`unset-environment` **best-effort** است:
اگر user bus/systemctl نباشد فقط notice می‌آید و فایل‌ها برای shellهای جدید کار
می‌کنند؛ این خطا هرگز routing یا engine را unavailable نمی‌کند. پیش از اولین set،
`show-environment` خوانده می‌شود و مقادیر قبلی فقط برای کلیدهای موجود در یک
restore point `0600` زیر state dir ذخیره می‌شوند؛ revert همان‌ها را بازمی‌گرداند،
فقط کلیدهای بدون مقدار قبلی را unset می‌کند و بدون restore point هیچ تماسی با
user manager ندارد. روی VPS بدون دسکتاپ، `auto` تا وقتی پروکسی دسکتاپ applied
نشود کاری نمی‌کند ولی `on` مستقل کاربرد دارد. **هشدار چند-instance:** فایل‌ها per-user‌اند و بین data-dirهای
مختلف share می‌شوند؛ هر instanceی که apply کرده باشد با stopped/shutdown/`env off` همان
فایل‌ها را برمی‌گرداند و instance دیگر تا reconcile بعدی (start، `env set`، گذار
دسکتاپ) drift/not-applied می‌بیند. restore point هم زیر state dir همان instance
است، پس instance دوم می‌تواند مقادیر listener instance اول را «قبلی» ثبت کند و
revert آن تا apply/restart بعدی مقدار درست را برنگرداند. این محدودیت همراه R-19
است و ادعای isolation per data-dir برای env وجود ندارد.

**نمایش tray (D50).** آیکن و منو فقط **presentation** هستند و هیچ اختیار مسیریابی
یا state جدیدی نمی‌سازند: mode، TUN، پروکسی دسکتاپ و env از پاسخ‌های همان سرویس
می‌آیند و tray فقط token آن‌ها را به رنگی روی **همان آیکن برنامه** (بدنه و مسیر
`packaging/routelatch.svg`؛ در `ready` رنگ mode، گذراها رنگ چرخهٔ عمر؛
restarting فیروزه‌ای تا با all-proxy اشتباه نشود؛ در ۲۲–۳۳px نسخهٔ optical با
مسیر/بج بولدتر D72 و در ۳۹px+ هندسهٔ دقیق SVG)، بج TUN
(پایین-راست)، بج دسکتاپ (بالا-راست؛ unknown بدون بج) و بج هشدار pool
(بالا-چپ) تبدیل می‌کند. tooltip و زیرمنوها همان وضعیت‌ها را متنی و بدون مقصد
می‌گویند؛ env فقط tooltip/زیرمنو دارد چون سه جای بج ثابت است. وضعیت دسکتاپ و env
با cadence مستقل ۲۰ ثانیه دوباره خوانده می‌شود (status هر ۲s، listها هر ۱۵s) و
خطای خواندن فقط همان لایه را unknown می‌کند، نه engine را. radio/checkbox بودن
هر محور هم بخشی از نمایش است، نه منطق جدید: هر محور انحصاری رادیو (شامل گزینهٔ
unchecked) و هر toggle مستقل checkbox است و کلیک همان action/op موجود را
می‌فرستد (D51، `contracts.md §۷.۳`). **بازنگری D91 (۲۰۲۶-۱۲-۲۹):** عملیات
متن/فایل و helper setup دیگر از این سطح حذف نشده‌اند بلکه از مرزهای محدود
`Dialog` (kdialog/zenity با argv ثابت، بدون shell، سقف ۶۴ KiB، cancel=no-op) و
`Administrator` (pkexec `--disable-internal-agent` با argv ثابت؛ خروجی null)
انجام می‌شوند و مقدار کاربر/URL/credential هرگز وارد label/log/notification/Last
action نمی‌شود. ردیف‌های اطلاعاتی غیرقابل‌کلیک‌اند، ردیف‌های مرده (مثل
`Pinned: none` و `Restore backup… (CLI)`) حذف/شرطی شده‌اند و پیش‌نیاز قابل‌رفع
action اصلاحی صریح دارد. فقط `service`/تبدیل به systemd یا `--headless`،
مدیریت `service install|uninstall|status`، `exec` دلخواه و desktop-entry از tray
نیستند و مسیر CLI/`Terminal menu` می‌مانند (`Terminal menu…` زیر Advanced
fallback است). دیالوگ نیازمند `kdialog`/`zenity` و helper setup نیازمند
`pkexec`/polkit است؛ GUI/Wayland/GNOME و پنجرهٔ واقعی pkexec در این batch زنده
آزموده نشده‌اند.

**desktop entry (D52).** entry فقط **launch** است: از منوی برنامه‌ها همان
`routelatch run` را اجرا می‌کند و هیچ سرویس، unit، autostart، تنظیم دسکتاپ یا
تغییر شبکه نمی‌سازد. بسته یک فایل سیستمی در `share/applications` (و آیکن در
`share/icons/hicolor/scalable/apps`) دارد که checker آن را با مسیر دقیق می‌پذیرد
و هر `.desktop`/autostart دیگر را رد می‌کند. نصب کاربری
`routelatch desktop entry install|status|remove` فقط یک فایل در
`$XDG_DATA_HOME/applications` (fallback `~/.local/share/applications`) با marker
`X-RouteLatch-DesktopEntry=true` و `Exec` مطلق باینری فعلی می‌نویسد/می‌خواند/حذف
می‌کند؛ idempotent است، فایل غیرمالک/symlink/مالک دیگر را overwrite یا حذف
نمی‌کند و اپ را start نمی‌کند. **محدودیت GNOME:** entry یک launcher است، نه راه‌حل
نبود tray؛ روی GNOME بدون StatusNotifier host همان `run` با خطای روشن
`tray_unavailable`/`7` و پیشنهاد `--headless` متوقف می‌شود و entry هیچ fallback
بی‌صدایی نمی‌سازد.

## ۱۱. موتور خارجی، به‌روزرسانی، MAC، TLS و حریم پیشنهاد (D73–D79؛ ۲۰۲۶-۱۲-۱۴/۱۵/۱۸)

**مرز process موتور خارجی (D73؛ بازنگری D89).** موتور مسیریابی Xray داخل process
حذف شده است؛ RouteLatch سیاست مسیر، انتخاب exit، probe، listener و registry را
نگه می‌دارد و فقط outboundهای Xray-native را همیشه به **یک** process جداگانهٔ Xray
در هر دو مسیر TCP/UDP و همراه TUN و DNS-through-pool می‌سپارد. برای هر exit یک
inbound SOCKS loopback با username/password تولید می‌شود و یک rule صریح همان
inbound را به tag همان outbound می‌رساند، با outbound مسدودکننده به‌عنوان fallback
نهایی. app هیچ‌وقت مقصد را مستقیم یا از طریق هستهٔ داخلی به‌جای شکست external dial
نمی‌کند. باینری از `ROUTELATCH_XRAY_EXEC` مطلق (اولویت) یا
`<state>/engines/xray/current/xray` (بدون `PATH`) و با کد تقویمی `YY.MM.BUILD`
دست‌کم `26.12.22` خوانده می‌شود (D90؛ outboundها برای VLESS/Trojan/Shadowsocks/VMess
با `settings` مسطح Xray `26.12.22` تولید می‌شوند و `vnext`/`servers` تودرتو حذف شده‌اند).
باینری لازم غایب در شروع/ارتقا با کانال تأییدشدهٔ
GitHub (digest/اندازه/smoke) در یک تلاش ۴۵ثانیه‌ای نصب می‌شود؛ شکست/offline مسیر
Xray-native را fail-closed (exitها unavailable، بدون fallback) نگه می‌دارد و retry
پس‌زمینهٔ bounded (حداکثر پنج شکست شامل شروع، تأخیرهای ۱/۲/۴/۸ دقیقه) را بدون هیچ
restart خودکار engine مسلح می‌کند. proof همان کلاس `accepted` است: پاسخ SOCKS محلی
فقط پذیرش hop app→process را نشان می‌دهد، نه تأیید مقصد یا سالم‌بودن exit. شکست
start/Sync/نبود handoff، exitهای متأثر را با `external_unavailable` کنار می‌گذارد،
آن‌ها را dial نمی‌کند و هیچ fallback به هستهٔ داخلی یا direct ندارد. با `tun on/off`
config با/بدون `streamSettings.sockopt.interface` روی outboundها بازتولید و process
جایگزین می‌شود؛ process جدید پیش از توقف قبلی شروع می‌شود، config جایگزینی را در
فایل staging خصوصی می‌نویسد و فقط پس از آماده‌شدن آن را به `external/xray.json`
promote می‌کند، و پاک‌کردن هر runtime فقط فایلی را حذف می‌کند که هنوز محتوای خودش
را دارد؛ پس شکست bind/restart پوشش را با `external_loop_risk` fail-closed نگه
می‌دارد و runtime/config سالم قبلی را خراب نمی‌کند. خروج غیرمنتظرهٔ process فایل
credential را حذف می‌کند؛ child با parent-death signal لینوکس همراه parent کشته
می‌شود و فایل جامانده از kill ناگهانی در شروع سرویس بعدی پاک می‌شود. `status.engine` همیشه
`mode=external` است و `engine.external` دیگر کلید config نیست؛ config قدیمی schema
2 با `engine_external` boolean در حافظه پذیرفته و در نوشتن بعدی حذف می‌شود و schema به ۳
می‌رسد.

**زنجیرهٔ اعتماد به‌روزرسانی (D74).** بررسی پیش‌فرض روشن و نصب خودکار پیش‌فرض
خاموش است. منبع فقط GitHub `/releases/latest` است؛ asset دقیق engine/پلتفرم از
همان release انتخاب می‌شود و صحت آن با `digest` و اندازهٔ ثبت‌شدهٔ همان asset
سنجیده می‌شود. امضای upstream یا کلید منتشرکنندهٔ موتور وجود ندارد، پس اعتماد
TOFU و شفاف است: کاربر به حساب GitHub و TLS آن تکیه می‌کند، نه به یک کلید
مستقل. نصب فقط در پوشهٔ engines زیر state قابل‌نوشتن کاربر انجام می‌شود؛ هر نسخه
دایرکتوری خودش را دارد و pointer `current`/`previous` با switch اتمیک و rollback
عوض می‌شود، بنابراین شکست هیچ باینری سالمی را خراب نمی‌کند. هستهٔ اصلی Xray دیگر
embedded نیست و باینری خارجی آن مستقل قابل به‌روزرسانی است؛ با این حال auto-install
نسخه‌های جدیدتر برای sing-box فقط در همان minor و برای Xray فقط با تأیید جهش
سال/نسخهٔ اصلی است. نصب خودکار باینری غایب (D89) جدا از سیاست opt-in نسخه‌های
جدیدتر است و در §۲.۸/قراردادها آمده. هیچ restart خودکار engine انجام نمی‌شود: نتیجه به‌صورت notice و action صریح restart اعلام می‌شود. بررسی‌ها
ETag را نگه می‌دارند و به rate-limit (حداکثر روزی یک‌بار) احترام می‌گذارند؛
دانلود از transport مستقیم و سازگار با TUN استفاده می‌کند و هرگز proxy محیطی را
به ارث نمی‌برد. هر خطای شبکه، digest/اندازه، استخراج یا smoke test fail-closed
است و نسخهٔ قبلی سر جایش می‌ماند.

**پوشش MAC با NetworkManager (D75).** این یک wrapper نازک و برگشت‌پذیر روی
`nmcli` است، نه یک قابلیت ناشناس‌سازی. هدف فقط همان پروفایل فعال Wi-Fi/Ethernet
است که default route را حمل می‌کند (با lookup مسیر، بدون ارسال بسته). فقط
`cloned-mac-address` همان پروفایل عوض می‌شود: `stable` روی Wi-Fi `stable-ssid` و
روی Ethernet `stable`، یا `random`. مقدار قبلی دقیق (شامل unset) پیش از هر نوشتن
در journal خصوصی `0700` ثبت می‌شود؛ یک قفل انحصاری عملیات را سریال می‌کند و
preview/status، apply، revert و discard اجباری journal (با تأیید صریح) مسیرهای
بازیابی‌اند. شکست پس از نوشتن مقدار journal را restore و اتصال را reactivate
می‌کند. فعال‌سازی با TUN روشن رد می‌شود و نوشتن به مجوز
`settings.modify=yes` نیاز دارد؛ هیچ prompt یا escalation خودکاری انجام نمی‌شود.
global defaults، scan randomization، IP/DNS/hostname، association و پروفایل‌های
نامرتبط دست‌نخورده می‌مانند؛ فقط آدرس لایهٔ ۲ عوض می‌شود و هیچ ادعای پوشش
بالاتر از آن نیست.

**جایگاه fingerprint و fragment در تولید config (D76).** اعتبارسنجی import از
جدول uTLS همان هستهٔ pin‌شده استفاده می‌کند: مقدار خالی یعنی Chrome default، و
`unsafe`/`hellogolang` برای TLS و REALITY با reason پایدار رد می‌شوند، بدون
fallback به plain Go TLS. fragment کردن ClientHello یک سوئیچ opt-in با پیش‌فرض
خاموش است و در تولید config به‌صورت `streamSettings.finalmask` با split
`tlshello` فقط برای exitهای TCP-carried TLS/REALITY واجد شرایط
(`raw`/`tls`/`ws`/`grpc` و XHTTP غیر-H3) اضافه می‌شود؛ این داده از import نمی‌آید و
فقط app آن را می‌سازد. fragment فقط شکل اولین نوشتن‌های TCP را عوض می‌کند:
SNI را پنهان یا رمز نمی‌کند، padding نمی‌سازد و QUIC/UDP را پوشش نمی‌دهد. mux و
TCP Fast Open عمداً خاموش می‌مانند چون برای stealth اثر منفی دارند. IPv6 از قبل
زیر TUN پوشش دارد؛ DNS معمولی همان leak مستند D15 است و رفع‌شده ادعا نمی‌شود؛
MAC هم در سطح TUN پنهان نمی‌شود. فعال‌سازی `privacy.tls_fragment` در
`config set`/tray هشدار می‌دهد که بعضی TLS endpointها ClientHello fragmentشده را
رد می‌کنند (مثلاً exitهای Cloudflare-fronted) و ممکن است همهٔ اتصال‌های exit
timeout شوند و pool هیچ exit سالمی نشان ندهد تا گزینه خاموش و engine restart شود.

**redaction پیشنهاد در سطح کنترل (D77).** وقتی مقصد یک پیشنهاد stale بعداً با
`server` یکی از رکوردهای pool برابر شود، لایهٔ view مقصد را با برچسب
`pool exit (address hidden)` و kind اصلی جایگزین می‌کند: آدرس، پورت و suffix
مشتق‌شده هرگز در list/recheck/خطاها نمی‌آیند و `destination_redacted` additive
ست می‌شود. Accept و accept-as-suffix پیش از مصرف پیشنهاد با `policy_denied`
بسته‌اند تا قانون روی زیرساخت pool ساخته نشود؛ reject/clear باز می‌مانند و
recheck طبق D65 مجاز است ولی `eligible=false`، `reason=pool_endpoint` و بدون
evidence برمی‌گردد. این محدودیت view است و D21، retention یا eligibility عمومی
را تغییر نمی‌دهد.

**مسیر avoid UDP (D77).** فهرست recent-failure بخشی از `udp_failover` opt-in است
و در engine، در حافظه و به‌ازای exit+port نگه داشته می‌شود (کران ۲۵۶ entry و TTL
کوتاه). فقط شکست قابل‌انتساب به exit **پس از ارسال** ثبت می‌شود: `ExitUnreachable`
مسیر pool بدون capability/counter؛ EOF، timeout، خطای محلی/مالفرم، refusal
capability/payload و کلاس ambiguous هرگز ثبت نمی‌شوند. یک پاسخ مثبت همان
exit+port را پاک می‌کند. flow بعدی opted-in یک hint `Avoid` می‌گیرد و frontend
پیش از ارسال حداکثر یک exit دیگر را مثل D69 امتحان می‌کند؛ هیچ datagramی replay
نمی‌شود، هیچ fallback مستقیمی وجود ندارد و اگر تنها یک کاندید باشد همان exit با
hint خاموش دوباره باز می‌شود. این فهرست capability نمایشی، health/ranking،
`state.SelectedExit` یا pin دستی را تغییر نمی‌دهد و persist نمی‌شود.

**نشانه‌های DNS و برچسب پیشنهاد (D78).** سرویس TUN پاسخ‌های plain DNS را که از
قبل روی مسیر مستقیم پورت ۵۳ به `rl-tun-dns` می‌رفتند، بدون تغییر مسیر یا
سیاست، به‌صورت passive روی `buf.Writer` لینک مشاهده می‌کند؛ wrapping در سطح
writer عمدی است تا packet/buffer metadata، framing و خطاهای نوشتن دست‌نخورده
بمانند. فقط پاسخ معتبر با پرسش اول و پاسخ‌های A/AAAA کلاس INET پس از زنجیرهٔ
CNAME دامنهٔ پرسش اول ثبت می‌شوند؛ TTL هر پاسخ به حداقل TTL زنجیره محدود و سپس
به ۶۰ ثانیه..۱ ساعت clamp می‌شود. نام‌ها lowercase معتبر و بدون `arpa` معکوس
هستند. نقشه در حافظهٔ سرویس TUN و حداکثر ۱۲۸ ورودی است (آخرین نام برنده،
انقضا/eviction کران‌دار) و با disable/stop پاک می‌شود؛ هیچ log/persist/lease یا
فیلد status عمومی ندارد. خواندن آن فقط با فرمان خصوصی و UID-checked `dns_hints`
روی socket سرویس TUN و قرارداد `contract.TunDNSHint{Addr,Name,ExpiresAt}` +
`contract.TunDNSHintSource` ممکن است؛ کلاینت سرویس سقف پاسخ ۱۲۸ KiB دارد.
پیشنهادها در سطح کنترل hintها را با timeout تقریباً ۳۰۰ms از context می‌خوانند
که خطا/نبود قابلیت آن بی‌اثر است؛ فقط پیشنهاد IP-literal غیر-redacted برچسب
`domain (ip:port)` یا `ip:port (IP only)` می‌گیرد و redacted pool exit و
دامنه/CIDR بدون این برچسب می‌مانند. برچسب در جدول CLI،
انتخاب‌گر منو و tray (sanitize‌شده) نمایش داده می‌شود و پیشنهاد IP موجود هم در
زمان نمایش از نقشهٔ فعلی نام می‌گیرد. Accept همچنان فقط قانون IP ذخیره‌شده را
می‌سازد و هیچ دادهٔ hint persist نمی‌شود. محدودیت‌ها: فقط plain DNS عبوری از TUN
(DoH/DoT و کلاینتی که upstream آن TUN را دور می‌زند hint نمی‌سازند)، و خطای
پیش از دیدن DNS/SNI نامی ندارد؛ hintها کوتاه‌عمر و نمایشی‌اند، شاهد نیستند و
سیاست targeted/pool، مسیریابی، eligibility و D21 را تغییر نمی‌دهند.

**رد پیشنهاد خودکار IP-literal (D79).** مسیر خودکار تشخیص هر مقصد `DestIP`
(IPv4 یا IPv6، هر پورت) را پیش از صف/پروب با `reason=ip_literal` رد می‌کند تا از
آدرس مشترک/چرخشی بدون هویت دامنه پیشنهادی ساخته نشود که کاربر نتواند برایش تصمیم
بگیرد؛ گارد `pool_endpoint` (D65) اولویت دارد و پیشنهاد خودکار دامنه‌ها بدون تغییر
است. `diagnose` دستی روی `ip:port` و `proposals recheck` پیشنهاد IP موجود همچنان
از مسیر دستی probe/evidence/proposal استفاده می‌کنند و برچسب‌های D78 فقط برای
همان پیشنهادهای IP دستی/موجود اعمال می‌شوند. این تغییر هیچ probe یا پیشنهاد خودکاری
برای IP نمی‌سازد، routing/پذیرش/retention/D21 و کلید config را عوض نمی‌کند و
پیشنهادهای IP موجود فقط در حافظه‌اند و با restart سرویس از بین می‌روند.
