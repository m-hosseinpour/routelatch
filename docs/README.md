# مستندات RouteLatch

تاریخ ایجاد: ۲۰۲۶-۱۱-۱۷

این پوشه نتیجهٔ طوفان فکری، بررسی دو پیاده‌سازی قبلی و منابع عمومی است.
**اپ اجرایی و بستهٔ ساخت وجود دارد و با آزمون پذیرش loopback آزموده می‌شود؛ نصب
سرویس `systemd --user`، proxy دسکتاپ KDE و یک نمونهٔ محدود خروجی عمومی در
R1/R2/R4 اثبات شده‌اند. A01 در ۲۰۲۶-۱۱-۲۱ با شهادت کاربر بسته شد؛ اجرای runtime سه معماری دیگر به‌تعویق افتاده (فقط amd64 اجرا شده)؛ بسته‌های `.deb`، اسپک‌های RPM و RPMهای باینری (R12) در ریلیزهای `v0.1.1`، `v0.1.2`، `v0.1.3`، `v1.0.0`، `v1.0.1`، `v1.1.0`، `v1.2.0`، `v1.2.1`، `v1.3.0`، `v1.4.0`، `v1.5.0`، `v1.5.1`، `v1.6.0`، `v1.7.0`، `v1.8.0`، `v1.9.0`، `v1.10.0`، `v1.10.1`، `v1.10.2`، `v1.11.0`، `v1.12.0`، `v1.13.0`، `v1.13.1`، `v1.14.0`، `v1.15.0`، `v1.16.0`، `v1.17.0`، `v1.18.0`، `v1.18.1`، `v1.19.0`، `v1.20.0`، `v1.21.0`، `v1.21.1`، `v1.21.2`، `v1.22.0`، `v1.22.1`، `v1.23.0`، `v1.24.0`، `v1.25.0`، `v1.25.1`، `v1.26.0`، `v1.26.1`، `v1.26.2`، `v1.26.3`، `v1.27.0`، `v1.28.0`، `v1.28.1`، `v1.29.0`، `v1.30.0`، `v1.31.0` و `v2.0.0`، `v2.1.0`، `v2.2.0`، `v2.3.0`، `v2.3.1`، `v2.4.0`، `v3.0.0` و `v3.0.1` منتشر شدند (هر کدام ۱۷ دارایی: چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM باینری و `SHA256SUMS`)؛ `v1.0.1` اولین ریلیز ساخته‌شده در CI است؛ `v1.4.0` (بررسی کامل pool، تأخیر واقعی، قوانین جدیدترین‌اول، Clear همیشه‌موجود و منوی تودرتو)، `v1.5.0` (minor، pilot UDP؛ A18 با محدودیت‌ها پذیرفته شد)، `v1.5.1` (patch)، `v1.6.0` (سطح کنترل UDP)، `v1.7.0` (قانون suffix خصوصی PSL)، `v1.8.0` (نگهبان دسترس‌پذیری pool و هشدارهای ماندگار) و `v1.9.0` (محیط پروکسی، آیکن چندلایه، set-kind، desktop entry و آلیاس‌ها) و `v1.10.0` (آلیاس‌ها و prefix مقدارهای CLI)، `v1.10.1` (بازطراحی آیکن tray)، `v1.10.2` (استفاده از خود آیکن برنامه در tray)، `v1.11.0` (منوی ترمینال گروه‌بندی‌شده با فیلتر تایپی و جدول‌های انسانی)، `v1.12.0` (پاسخ‌گویی منوی tray در طول job)، `v1.13.0` (مدیریت healthy بدون سقف و بازبینی egress)، `v1.13.1` (full-cone مسیر direct UDP برای صدا/ICE زیر TUN)، `v1.14.0` (REALITY برای VLESS/Trojan و Shadowsocks/VMess از هستهٔ pin‌شده)، `v1.15.0` (بازیابی منبع فایل خراب و host بی‌اثر VMess روی raw)، `v1.16.0` (اجرای هم‌زمان jobهای دامنه‌های مستقل در tray)، `v1.17.0` (پیشنهاد برای TLS stall مستقیم)، `v1.18.0` (محیط پروکسی Git/npm/pip و helper پکیج‌منیجرها)، `v1.18.1` (انتخاب exit در طول probe jobها)، `v1.19.0` (آزمون همهٔ exitهای usable با `pool test` و `--limit`) و `v1.20.0` (فهرست مستقیم `bypass`)، `v1.21.0` (دامنهٔ registrable برای پذیرش suffix پیشنهاد)، `v1.21.1` (حذف IPv6 CIDR از `NO_PROXY`)، `v1.21.2` (گارد مقصدهای pool در پیشنهادها) و `v1.22.0` (minor؛ گزینهٔ opt-in `env socks` برای `ALL_PROXY` روی SOCKS5 با remote DNS)، `v1.22.1` (patch؛ سخت‌کردن offline sniff QUIC برای نسخه‌ها، Initialهای coalesced/تقسیم‌شده و ECH قدیمی) و `v1.23.0` (minor؛ UDP شادوساکس/VMess و رفع رگرسیون relay پاسخ UDP در pool) و `v1.24.0` (minor؛ UDP روی XHTTP برای VLESS/Trojan بدون flow روی H2/TLS، REALITY/H2 و H3/QUIC) و `v1.25.0` (minor؛ نمایش passive `udp_capability` برای هر exit و failover opt-in پیش از ارسال فقط روی رد صریح capability)، `v1.25.1` (patch؛ رفع حذف درخواست restart دستی که پس از ready می‌رسید)، `v1.26.0` (minor؛ هشدار/نگهبان healthy==0، تأیید لغوپذیر all-proxy و شمارش جداگانهٔ usable/healthy)، `v1.26.1`–`v1.26.3` (patch؛ رندر آیکن tray در اندازه‌های کوچک/مقیاس‌دار)، `v1.27.0` (minor؛ موتور خارجی Xray، بررسی/نصب موتور، MAC، اثرانگشت TLS و redaction پیشنهادها)، `v1.28.0` (minor؛ نشانه‌های passive DNS برای برچسب پیشنهاد)، `v1.28.1` (patch؛ رد IP-literal در تشخیص خودکار)، `v1.29.0` (minor؛ DNS-through-pool opt-in و تشخیص timeoutهای متناوب مستقیم D81/A26)، `v1.30.0` (minor؛ hostname resolver از طریق exit، `dns_resolver_server_name` اختیاری و bounded redirectهای DoH)، `v1.31.0` (minor؛ ادامهٔ خودکار `pool test` با cursor پایدار و ردیف/فرمان `pool check`) و `v2.0.0` (major؛ نام‌گذاری v2rayN-وار `pool tcping`/`pool real-delay`، حذف فرمان‌ها/aliasهای قدیمی و تست target فقط‌ترمینالی)، `v2.1.0`–`v2.3.1`، `v2.4.0` (minor؛ operand پیش‌فرض eTLD+1 برای قانون/ورودی suffix با مرز ICANN و `--narrow`) و `v3.0.0` (major؛ حذف موتور مسیریابی embedded و اجرای همیشهٔ موتور خارجی Xray برای TCP/UDP/TUN/DNS-through-pool با auto-install/retry کران‌دار، جایگزینی امن TUN، schema 3 و حذف `engine.external`؛ D89) و `v3.0.1` (patch؛ سازگاری settings مسطح با Xray 26.12.22 و حداقل نسخهٔ `26.12.22`؛ D90) و `v3.0.2` (patch؛ اولویت diagnose/recheck دستی بر تشخیص خودکار همان مقصد و رفع `state_locked`؛ بازنگری D81/A26) و `v3.1.0` (minor؛ سطح کامل کنترل tray با dialog بومی، اقدام‌های اصلاحی، حذف ردیف‌های مرده و helperهای pkexec؛ D91) و `v3.2.0` (minor؛ ریجکت همیشگی پیشنهادهای route/unroute با فهرست صریح state/backup، suppression خودکار/دستی، un-reject/list/tray/notification؛ D92) و `v3.3.0` (minor؛ دنبال‌کردن bounded redirect در پراب HTTP تشخیصی D85/D86 برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked با تأیید pool و مقصد اصلی؛ D93/A34) نیز منتشر شدند و `v3.3.0` آخرین ریلیز عمومی است؛ کد در GitHub و forgejo منتشر شد.** شاهدهای
`T1` در `spike/`، قراردادهای ساخت در `contracts.md` و `internal/contract/`، و
آزمون پذیرش در `internal/acceptance/` هستند.

**سطح کنترل tray (D28، R15؛ به‌روزرسانی R19؛ بازنگری D91 ۲۰۲۶-۱۲-۲۹):** منوی tray در همین revision یک کلاینت نازک روی
همان management socket است (نه منطق مسیریابی دوم) و status، mode/stop/restart،
proposals، rules، bypass، pool، desktop proxy، diagnostics، backup، autostart،
Terminal menu و Quit را پوشش می‌دهد؛ اجرای تک‌کلیکی (D33)، صفحه‌بندی تودرتوی «Page n/m»،
بررسی کامل pool به‌صورت job، نمایش تأخیر واقعی/گروه Reachable، فهرست rules
جدیدترین‌اول، خالی‌کردن پروکسی دسکتاپ و حالت stopped/unavailable و sanitize در
`contracts.md §۷.۳` قرارداد شده‌اند. از R20 (D45) زیرمنوی «UDP» با خط وضعیت و
سه آیتم رادیویی `on-block`/`on-fallback`/`off` هم در tray و منوی تعاملی هست و
همان مسیر apply فرمان `routelatch udp mode` را صدا می‌زند. **D91 (۲۰۲۶-۱۲-۲۹):** سطح tray با dialog بومی
`kdialog`/`zenity` برای ورودی متن/فایل، dialogهای rule/bypass/pool/diagnose/
restore/DNS/config/target، sourceهای pool، helper TUN/env با `pkexec --disable-internal-agent` و
argv ثابت، checkbox/env socks، هشدار و action اصلاحی MAC و advanced config کامل شد؛
فقط `--headless`/service، مدیریت سرویس، `exec` و desktop-entry در CLI/`Terminal menu` می‌مانند
و `Terminal menu…` fallback است. شاهد
پذیرش نهایی R15-H (GNU/Linux Plasma 6/X11، data-dir ایزوله) در
`spike/tray/evidence/r15h-acceptance-2026-11-26.md` است؛ Wayland/GNOME،
desktop-proxy واقعی و autostart/service واقعی در آن آزمون نشده‌اند؛ GUI/Wayland/GNOME
و پنجرهٔ واقعی pkexec/polkit برای batch D91 هم زنده آزموده نشده‌اند.

**پوشش TUN (D29، ۲۰۲۶-۱۱-۲۶؛ R16-C–H پیاده/پذیرفته):** TUN یک حالت پنجم
نیست؛ یک لایهٔ پوشش روی همان حالت‌هاست. سرویس جداگانه، اتصال engine، سطح CLI،
tray و setup ممتاز پیاده شده‌اند و v1.2.0 (release `460485888`) آن را opt-in منتشر کرد؛ R16-H در
۲۰۲۶-۱۱-۲۷ A17 را با limits پذیرفت (`v1.1.0` هیچ پشتیبانی TUN نداشت). **`v1.2.1`**
(patch، release id `460876153`) هشدار وضعیت R-28 را برای dial ناموفق
`exit_unreachable` اضافه کرد؛ **`v1.3.0`** (release id `461181047`) actionهای
منوی tray را تک‌کلیکی کرد و رفع raceهای سیگنال زودهنگام/quit تری را آورد؛
**`v1.4.0`** (release id `461570166`) که در ۲۰۲۶-۱۱-۲۸ منتشر شد، بررسی کامل
pool، تأخیر واقعی، قوانین جدیدترین‌اول، Clear همیشه‌موجود و منوی تودرتو را
اضافه کرد؛ `v1.2.0`، `v1.2.1`، `v1.3.0` و `v1.4.0` تاریخی‌اند (در آن
مقطع `v1.8.0` آخرین نسخهٔ عمومی بود).
طراحی در `architecture.md §۹`، قرارداد در
`contracts.md §۱۰` و taskها/دروازه‌ها در `implementation-plan.md` (R16) هستند.
setup از CLI با sudo یا از tray با dialog تأیید سیستم (`pkexec`) و argv ثابت اجرا می‌شود (D91)، unit/helper را در بسته نمی‌گذارد، پس از
boot دایرکتوری `/run` را با tmpfiles بازمی‌سازد و برای socket `0600`/uid مجاز
آمادگی را می‌سنجد. **TUN-active واقعی روی هاست (۲۰۲۶-۱۱-۲۷):** روی یک هاست
Plasma/X11 با نصب/حذف helper و رویدادهای D-Bus منوی tray PASS شد — enable/disable،
آیکن/وضعیت/route فعال، restore و uninstall؛ کلیک فیزیکی pointer/panel، ترافیک
عمومی، Wayland/GNOME، Login/autostart و runtime arm64 آزمون‌نشده‌اند (شاهد:
`spike/tun/H-TRAY-HOST.md`). DNS-through-pool و UDP (D30/R16-I/J): تحقیق هر دو انجام شد و
verdict هر دو `Ready for decision` بود؛ D31 مسیر DNS را «design/contract اول،
بدون کد» تعیین کرد و D80 در ۲۰۲۶-۱۲-۱۹ طرح و هر ۱۶ تصمیم آن را برای پیاده‌سازی
تأیید کرد؛ R16-I-1A..F در ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱ پیاده و با fixture محلی/کانتینر
`--internal` و `resolv.conf` لوپ‌بک اثبات شدند (۳۴۰ PASS/۰ FAIL/۰ BLOCKED؛
`spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`)، G مستندات نهایی و بازبینی مستقل
نهایی `Ready with findings` است (non-blocking minors بسته شد) و
`v1.29.0` در ۲۰۲۶-۱۲-۲۳ (minor؛ همراه D81/A26 ادغام‌شده در `6eaaf5c`) منتشر شد؛
پیش‌فرض DNS همچنان خاموش و مستقیم است. D32 UDP را به «pilot جداگانهٔ opt-in با قرارداد/پذیرش
جدید» برد و D42 در ۲۰۲۶-۱۱-۲۸ دامنهٔ pilot را با پاسخ‌های کاربر ثبت کرد:
`udp_mode` سه‌حالتی با پیش‌فرض `on-block`، هم‌ارزی کامل با ماتریس TCP، پوشش حداکثری transport
(hysteria2/VLESS/XUDP/Vision-udp443/Trojan/SOCKS5)، QUIC sniff در engine با guard ECH،
رفع تأخیر sniff، fail-closed بدون proof مقصد و A18. **R16-J-1** قرارداد/پذیرش
را در `contracts.md §۱۱` نوشت؛ بازبینی مستقل `Ready` شد و کاربر در
۲۰۲۶-۱۱-۲۹ آن را با شرط پوشش حداکثری تأیید کرد (همهٔ پروتکل‌ها/transportهای
پشتیبانی‌شده با capability gap مستند). **R16-J-2 (۲۰۲۶-۱۱-۲۹)** مسیر دادهٔ UDP
را در engine/frontend پیاده کرد: `udp_mode` سه‌حالتی، UDP ASSOCIATE کنترل‌شده
روی listener SOCKS در `on-block`/`on-fallback` (در `off` همان `0x07`)، sniff QUIC
با guard ECH، سقف/صف/D13 و `config set udp_mode` زنده؛ بازبینی مستقل `Ready`
شد. **R16-J-3 (۲۰۲۶-۱۱-۳۰)** مسیر TUN را وصل کرد: `tun.configure` با
`AddRule(shouldAppend=false)`، flush زیر ۵۰۰ms، probe liveness و engine-down
switch، سقف queue/flow/idle سمت TUN، status/lease، و patch overlay هستهٔ
pin‌شده (دلیل: محدودیت Go 1.27 برای overlay زیر `GOMODCACHE`)؛ در کانتینر
ایزوله runtime-verified و بازبینی `Ready with findings` شد. **R16-J-4
(همان تاریخ)** پوشش transport/exit را اضافه کرد: flow `xtls-rprx-vision-udp443`،
مسیر UDP ASSOCIATE خروجی SOCKS5، UDP hysteria2 از `mixed` inbound sidecar، و
matrix runtime VLESS/Trojan روی `raw`/`tls`/`ws`/`grpc` با IPv4/IPv6 و
۱۲۰۰/۱۴۰۰/۱۴۷۲ (v4) و ۱۴۵۲ (v6)؛ ۱۴۷۳ (runtime) و ۱۴۵۳ (source) `blocked_payload`،
oversize در `on-fallback` یک‌بار direct و در `on-block` بدون تلاش drop، و bypass
seam برای سوکت‌های engine. بازبینی پس از رفع‌ها `Ready with findings` شد. پس UDP از TUN در `on-*`
proxied و در `off` direct است (نه بلاک سرتاسری)؛ **XHTTP gap (در R43-3 برای
رکوردهای flow-empty VLESS/Trojan روی loopback بسته شد؛ flow Vision روی XHTTP
gap ماند)، خروجی واقعی عمومی/hysteria2 QUIC/UDP-443
واقعی و ۱۴۵۳/۱۵۰۰ IPv6 در آن زمان آزمون‌نشده بودند** (J-6 بعداً ۱۴۵۳/۱۵۰۰
محلی را پوشش داد). **R16-J-5 (۲۰۲۶-۱۱-۳۰)** نمونهٔ واقعی pool را اجرا کرد: ۱۰ exit و ۳۰ datagram،
**۰ carried** (همه timeout مبهم، بدون شمارنده/`udp_blocked`)، در حالی که کنترل
direct عبور کرد؛ hysteria2/SOCKS5/raw/IPv6/UDP-443 واقعی نمونه نشدند
(`spike/tun/R16-J-5-REAL-POOL.md`). **R16-J-6 (همان تاریخ)** ماتریس
A18/`contracts.md §۱۱.۹` را اجرا کرد: هر ۲۰ ردیف PASS با محدودیت‌های مستند،
شامل all-proxy routing، oversize هر دو family، TUN disable/enable با flow فعال،
D21 canary، سقف association per peer، flood bounded، هدر domain صریح SOCKS،
reason ECH در fallback و drop+count نوشتن direct. **A18 Accepted with limits و
R16-J کامل است**؛ شاهد `spike/tun/R16-J-6-A18-ACCEPTANCE.md` و
`spike/tun/evidence/r16j6-2026-11-30/`. محدودیت‌ها: real-exit (۰/۱۰)،
hysteria2/QUIC واقعی، UDP/443 واقعی، XHTTP واقعی (loopback در R43-3 اثبات شد)، نبود RSS sampler، D21 سطح tray
ساختاری، و per-app/DNS-through-pool/Windows/Android/GUI خارج از دامنه؛ بازبینی
مستقل batch J-6 pending است. **D43/D44 (همان تاریخ):** مدل سه‌حالتی `off` (TUN
همهٔ UDP غیرDNS را مستقیم می‌فرستد، SOCKS `0x07`)، `on-block` (پیش‌فرض؛
محدودیت‌ها block/drop) و `on-fallback` (محدودیت‌ها direct؛ قطع engine هم UDP را
مستقیم می‌برد). TCP همیشه fail-closed؛ DNS/53 و local/LAN مستقیم. رفتار
منتشرشدهٔ `v1.4.0` همان بلاک UDP است؛ `v1.5.0` (minor) و patch `v1.5.1`
همین pilot را منتشر کردند، `v1.6.0` سطح کنترل D45 را افزود، `v1.7.0` قانون
suffix خصوصی PSL را، `v1.8.0` نگهبان دسترس‌پذیری pool و هشدارهای ماندگار را و
`v1.9.0` محیط پروکسی/آیکن چندلایه/desktop entry را، `v1.10.0` آلیاس‌ها و prefix
مقدارهای CLI را، `v1.10.1` بازطراحی آیکن tray را، `v1.10.2` استفاده از خود آیکن
برنامه در tray را، `v1.11.0` منوی ترمینال گروه‌بندی‌شده با فیلتر تایپی و
جدول‌های انسانی را، `v1.12.0` پاسخ‌گویی منوی tray در طول job را، `v1.13.0`
مدیریت healthy بدون سقف و بازبینی egress را، `v1.13.1` full-cone مسیر direct UDP
برای صدا/ICE زیر TUN را، `v1.14.0` پشتیبانی REALITY برای VLESS/Trojan و
Shadowsocks/VMess را، `v1.15.0` بازیابی منبع فایل خراب و host بی‌اثر VMess روی
raw را، `v1.16.0` اجرای هم‌زمان jobهای دامنه‌های مستقل در tray را، `v1.17.0`
پیشنهاد برای TLS stall مستقیم را، `v1.18.0` محیط پروکسی Git/npm/pip و helper
پکیج‌منیجرها را، `v1.18.1` فعال‌ماندن انتخاب exit در طول probe jobها را،
`v1.19.0` آزمون همهٔ exitهای usable با `pool test`/`--limit` را، `v1.20.0`
فهرست مستقیم `bypass` را، `v1.21.0` دامنهٔ registrable را برای پذیرش suffix
پیشنهاد، `v1.21.1` حذف IPv6 CIDR از `NO_PROXY` را، `v1.21.2` گارد مقصدهای pool
در پیشنهادها را و `v1.22.0` گزینهٔ opt-in `env socks` را برای `ALL_PROXY` روی
SOCKS5 با remote DNS، `v1.22.1` سخت‌کردن offline sniff QUIC (نسخه‌محور،
Initialهای coalesced/تقسیم‌شده، ECH قدیمی) و `v1.23.0` (minor؛ UDP شادوساکس/VMess و
رفع رگرسیون relay پاسخ UDP در pool)، `v1.24.0` (minor؛ UDP روی XHTTP برای VLESS/Trojan
بدون flow روی H2/TLS، REALITY/H2 و H3/QUIC)، `v1.25.0` (minor؛ passive
`udp_capability` هر exit و failover opt-in)، `v1.25.1` (patch؛ رفع حذف درخواست
restart دستی مشاهده‌شده پس از ready)، `v1.26.0` (minor؛ هشدار/نگهبان
`healthy==0`، تأیید لغوپذیر all-proxy و شمارش جداگانهٔ usable/healthy)،
`v1.26.1`–`v1.26.3` (patch؛ رندر آیکن tray در اندازه‌های کوچک/مقیاس‌دار)،
`v1.27.0` (minor؛ موتور خارجی Xray، بررسی/نصب موتور، MAC، اثرانگشت TLS و
redaction پیشنهادها)، `v1.28.0` (minor؛ نشانه‌های passive DNS برای برچسب
پیشنهاد)، `v1.28.1` (patch؛ رد IP-literal در تشخیص خودکار)، `v1.29.0`
(minor؛ DNS-through-pool opt-in و تشخیص timeoutهای متناوب مستقیم D81/A26)،
`v1.30.0` (minor؛ hostname resolver از طریق exit، `dns_resolver_server_name`
اختیاری و bounded redirectهای DoH)، `v1.31.0` (minor؛ ادامهٔ خودکار
`pool test` با cursor پایدار و ردیف/فرمان `pool check`) و `v2.0.0` (major؛
نام‌گذاری v2rayN-وار `pool tcping`/`pool real-delay`، حذف فرمان‌ها/aliasهای
قدیمی و تست target فقط‌ترمینالی)
منتشر شدند؛ همچنین `v2.1.0` (minor؛ پیشنهاد HTTP ۴۰۳/۴۵۱ با تأیید pool)، `v2.2.0`
(minor؛ پیشنهاد شکست انتقال TLS با تأیید pool)، `v2.3.0` (minor؛ اعلان دسکتاپ
پیشنهاد جدید با دکمه‌ها و تشخیص سریع)، `v2.3.1` (patch؛ هینت `transient=true`
فقط برای نوتیف پیشنهاد جدید)، `v2.4.0` (minor؛ operand پیش‌فرض eTLD+1 برای
suffix با مرز ICANN و `--narrow`)، `v3.0.0` (major؛ حذف موتور مسیریابی embedded
و اجرای همیشهٔ موتور خارجی Xray؛ D89) و `v3.0.1` (patch؛ سازگاری settings مسطح
Xray 26.12.22 و حداقل نسخهٔ `26.12.22`؛ D90) و `v3.0.2` (patch؛ اولویت diagnose/recheck دستی بر تشخیص خودکار همان مقصد و رفع `state_locked`؛ بازنگری D81/A26) و `v3.1.0` (minor؛ کنترل کامل tray با dialog بومی، اقدام‌های اصلاحی و حذف ردیف‌های مرده؛ D91) و `v3.2.0` (minor؛ ریجکت همیشگی پیشنهادهای route/unroute با فهرست صریح state/backup، suppression خودکار/دستی، un-reject/list/tray/notification؛ D92) و `v3.3.0` (minor؛ دنبال‌کردن bounded redirect در پراب HTTP تشخیصی D85/D86 برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked با تأیید pool و مقصد اصلی؛ D93/A34) نیز منتشر شدند و `v3.3.0` آخرین ریلیز عمومی است. R16-I-1 (DNS) در ۲۰۲۶-۱۲-۰۷
پیشنهاد design/contract گرفت (`r16-i-1-dns-through-pool.md`) و در ۲۰۲۶-۱۲-۱۹
با D80/A25 برای پیاده‌سازی تأیید شد؛ A..F آن در ۲۰۲۶-۱۲-۲۱ پیاده/با fixture محلی
اثبات و Ready شدند و G مستندات نهایی/بازبینی‌شده است (verdict `Ready with findings`؛
non-blocking minors بسته شد)؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ (minor؛ همراه D81/A26 ادغام‌شده در
`6eaaf5c`) منتشر شد؛ پیش‌فرض DNS خاموش و مستقیم می‌ماند.
کاربران TUN موجود پس از ارتقای باینری
باید `sudo routelatch tun setup` را دوباره اجرا کنند (helper root-owned با upgrade
جایگزین نمی‌شود؛ D60).

R16-I-3 (DNS-through-pool follow-up؛ D82/A27؛ ۲۰۲۶-۱۲-۲۴ تا ۲۰۲۶-۱۲-۲۵) پیاده شد و
شاهد ثبت‌شده/نهایی آن با fixture محلی/loopback و کانتینرهای گیت‌شدهٔ ایزوله
runtime-اثبات شد (`spike/tun/evidence/r16i3-2026-12-25/`؛ ۸۱۲ PASS/۰ FAIL/۰
BLOCKED؛ full suite overlay ۳۴ پکیج ok با ۵ no-test؛ race/vet/gofmt/bash -n
تمیز)؛ یک اجرای اولیهٔ گیت‌شدهٔ host پیش از اعمال گارد، lease زندهٔ helper را
موقتاً on-pool کرد و بلافاصله با `dns off` به direct/on برگشت (بدون تغییر host
config/network/`/etc/resolv.conf`؛ `RESULTS.md` «Host incident disclosure and
guard»)؛ بازبینی مستقل A..D `Ready` و تست مستقل PASS شدند. hostname resolver فقط در exit به‌عنوان
`DestDomain` حل می‌شود، `dns.resolver_server_name` اختیاری است و redirectهای
301/302/303/307/308 حداکثر سه hop (چهار درخواست) دنبال می‌شوند؛ پیش‌فرض DNS
خاموش/مستقیم، DoH-only، بدون cache و بدون تغییر system DNS/helper/wire/lease
می‌ماند. E مستندات نهایی/آمادگی انتشار و انتشار minor `v1.30.0` در ۲۰۲۶-۱۲-۲۶
(commit `ae0aadc`، annotated tag `42bc9ba9…`) انجام شد (در آن زمان آخرین انتشار
عمومی `v1.30.0` شد). طبق D60 هیچ تغییر helper/wire/lease از `v1.29.0` رخ نداده و یادداشت
انتشار بخش `Post-install / migration commands` ندارد؛ `sudo routelatch tun setup`
از batch `v1.29.0` به این batch تعمیم داده نمی‌شود.

R44 (تست کامل `pool test` با cursor پایدار و ردیف `Check all exits` منوی ترمینال؛
D83/A28؛ ۲۰۲۶-۱۲-۲۶) پیاده/تست شد و چهار دور بازبینی مستقل با verdict نهایی
`Ready` و تأیید کوتاه رفع یافته‌های Low گرفت؛ full suite/race/vet/gofmt سبز بود و
`v1.31.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد (commit `fba57c5`، annotated tag `398b4fc0…`،
Release id `498155199`، ۱۷ دارایی).

R45 (نام‌گذاری v2rayN-وار `pool tcping`/`pool real-delay` و تست target فقط‌ترمینالی؛
D84/A29؛ ۲۰۲۶-۱۲-۲۶) پیاده/تست شد و بازبینی مستقل پس از رفع یافته‌ها `Ready` داد؛
full suite/race/vet/gofmt سبز بود و `v2.0.0` (major) در ۲۰۲۶-۱۲-۲۶ منتشر شد
(commit `9ff65d8`، annotated tag `06eafa03…`، Release id `498253055`، ۱۷ دارایی)؛
R46، R47 و R48 (پیشنهادهای D85/D86 و اعلان دسکتاپ پیشنهاد D87) نیز پس از
بازبینی مستقل و تست‌های سبز به‌ترتیب `v2.1.0`، `v2.2.0` و `v2.3.0` منتشر شدند؛
R49 (هینت `transient=true` فقط برای نوتیف پیشنهاد جدید) نیز پس از بازبینی
مستقل و تست‌های سبز به‌صورت patch `v2.3.1` منتشر شد. R50 (operand پیش‌فرض
eTLD+1 برای suffix در `rules add`/`bypass add`/`rules set-kind` و پذیرش پیشنهاد،
با مرز ICANN و گزینهٔ `--narrow`/`narrow_suffix`) پس از تست مستقل و بازبینی
مستقل به‌صورت minor `v2.4.0` در ۲۰۲۶-۱۲-۲۷ منتشر شد. D89 (حذف موتور مسیریابی
embedded و اجرای همیشهٔ موتور خارجی Xray برای Xray-native exits با TCP/UDP/TUN/
DNS-through-pool، نصب خودکار/retry کران‌دار، جایگزینی staging TUN، schema 3 و
حذف `engine.external`) پس از چند دور بازبینی/تست مستقل به‌صورت major `v3.0.0`
در ۲۰۲۶-۱۲-۲۸ منتشر شد. D90 (سازگاری flat schema با Xray 26.12.22 و حداقل
نسخهٔ `26.12.22`) پس از بازبینی و تست مستقل به‌صورت patch `v3.0.1` در
۲۰۲۶-۱۲-۲۸ منتشر شد. بازنگری D81/A26 (اولویت diagnose/recheck دستی بر
تشخیص خودکار همان مقصد) پس از بازبینی/تست مستقل به‌صورت patch `v3.0.2` در
۲۰۲۶-۱۲-۲۸ منتشر شد. D91 (سطح کامل کنترل tray با dialog بومی، اقدام‌های
اصلاحی و حذف ردیف‌های مرده) پس از بازبینی/تست مستقل به‌صورت minor `v3.1.0` در
۲۰۲۶-۱۲-۲۹ منتشر شد. D92 (ریجکت همیشگی پیشنهادهای route/unroute و فهرست صریح
ذخیره‌شده/un-reject در CLI/tray/notification) پس از بازبینی/تست مستقل به‌صورت
minor `v3.2.0` در ۲۰۲۶-۱۲-۲۹ منتشر شد. D93/A34 (دنبال‌کردن bounded redirect در
پراب HTTP تشخیصی D85/D86 برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked با تأیید pool و مقصد
اصلی) پس از بازبینی/تست مستقل به‌صورت minor `v3.3.0` در ۲۰۲۶-۱۲-۳۱ منتشر شد و
در حال حاضر `v3.3.0` آخرین انتشار عمومی است.

**مدل اجرا (D26، ۲۰۲۶-۱۱-۲۳):** `routelatch run` پیش‌فرض app/tray و
`run --headless` engine foreground است؛ بسته هیچ unit/autostart/postinst ندارد و
`autostart`/`service install` opt-in هستند (R13-B/C/D پیاده و R13-E
بسته‌بندی/مستندات/migration را به همین مدل آورد؛ R13-F با verdict **Ready**
بسته شد). ریلیز `v1.0.0` همین مدل را منتشر کرد، `v1.0.1` (اولین ریلیز CI) آن را
بدون تغییر رفتار حفظ کرد، `v1.1.0` سطح کنترل tray را روی همان مدل افزود و
`v1.2.0` پوشش TUN opt-in را؛ `v0.1.3` و پیش از آن رفتار
foreground/unit قدیمی دارند. حالت اپ به `pidfd_open` مجاز نیاز دارد
(Linux ≥5.3 و مسدودنشده با seccomp)؛ در غیر این صورت `run` با `unsupported`/`7`
و دلیل `pidfd_unavailable` متوقف می‌شود و `--headless`/سرویس opt-in جایگزین است.

**محیط پروکسی، آیکن چندلایه و سطح‌های تازهٔ R25 (D49–D53، ۲۰۲۶-۱۲-۰۱؛ منتشرشده با
`v1.9.0`):** `routelatch env status|on|off|auto`
یک محیط پروکسی سه‌حالتی برای **پروسه‌های جدید** می‌نویسد
(`~/.config/environment.d/90-routelatch-proxy.conf`، `~/.config/routelatch/env.sh`،
بلوک marker‌دار در rcهای موجود و `systemctl --user set-environment`؛ فقط envهای
استاندارد با همان مقدار `routelatch env`، بدون secret) و با `stopped`/shutdown
برمی‌گردد؛ `auto` دنباله‌روی پروکسی دسکتاپ است. آیکن tray چهار سیگنال دارد: رنگ
بدنه روی همان آیکن برنامه (مربع گردگوشه با مسیر S)، بج بالا-چپ هشدار pool، بالا-راست پروکسی دسکتاپ و پایین-راست TUN، با
tooltip متنی و بازخوانی پروکسی دسکتاپ هر ۲۰ ثانیه؛ همهٔ محورهای انحصاری radio و toggleهای
مستقل checkbox شده‌اند (D50/D51). هر rule نوع `domain`/`domain_suffix` با
`rules set-kind <id> <exact|suffix>` یا آیتم Convert در جای خود تبدیل می‌شود
(ID/Note/Origin/AddedAt حفظ، duplicate رد)؛ `ls`/`rm` آلیاس ورودی `list`/`remove`
هستند و نام canonical در help/JSON می‌ماند (D53). بسته‌ها و tarball یک menu entry
(نه autostart) در `share/applications` با آیکن نصب می‌کنند و
`desktop entry install|status|remove` نسخهٔ کاربری را با مسیر مطلق باینری می‌سازد
(D52). apply تراکنشی/rollback، رد symlink فایل کامل و restore point `0600` مقادیر
قبلی user manager هم در همین دور رفع شدند. مستند کاربر در `usage.md` (بخش «Proxy
environment for apps»)، `deploy/README.md` و `packaging/README.md` است؛ جزئیات
واحدها/checkها/limits در R25 پلن و بخش R25 در
`release-readiness.md`. **محدودیت‌های باز:** اعمال env روی login/systemd واقعی و
جفت‌شدن end-to-end پروکسی دسکتاپ→env آزمون نشده، runtime تری با status notifier
زنده اجرا نشده، و فایل‌های env per-user (نه per-data-dir) بین دو instance مشترک‌اند.**

**گسترش D62 (۲۰۲۶-۱۲-۰۳، منتشرشده با `v1.18.0`):** همان `env on/auto/off` علاوه بر لایه‌های
بالا، Git (include مدیریت‌شده)، npm و pip را هم با بلوک/فایل marker‌دار مدیریت
می‌کند. یک helper اختیاری root با `sudo routelatch env system setup` یا tray action `Install/repair package-manager proxy helper…` (با `pkexec` و argv ثابت، D91) نصب می‌شود و
فقط drop-inهای ثابت APT و DNF5 را می‌نویسد/حذف می‌کند؛ DNF4/pacman/zypper فایل
اصلی‌شان ویرایش نمی‌شود. جزئیات در D62، `architecture.md §۱۰`، `contracts.md §۴.۹`،
`README.md` و R38 پلن است. نصب واقعی helper root/systemd در این جلسه انجام نشد و
در محدودیت‌های R38 ثبت شده است.

**بازنگری D56 (۲۰۲۶-۱۲-۰۳، منتشرشده با `v1.18.1`؛ برچسب‌های D84 در ۲۰۲۶-۱۲-۲۶):** در طول jobهای probe
(`Test tcping selected exit`، `Test tcping` و `Test real delay`) آیتم‌های
`Auto select`/`Pin`/`Select exit` فعال می‌مانند، چون probe هدف صریح exit را
می‌سنجد و انتخاب فقط selection/policy را در یک commit اتمیک عوض می‌کند.
jobهای refresh و remove همچنان مالک record set‌اند و انتخاب را می‌بندند؛
TUN/restart/quit+restore هم همهٔ mutationها را می‌بندند. جزئیات در R39 پلن،
`contracts.md §۷.۳` و بخش R39 در `release-readiness.md`.

**آزمون همهٔ exitها (D63، ۲۰۲۶-۱۲-۰۳، منتشرشده با `v1.19.0`)، تکمیل cursorای (D83، ۲۰۲۶-۱۲-۲۶) و نام‌گذاری v2rayN-وار (D84، ۲۰۲۶-۱۲-۲۶):** `pool tcping` به‌طور پیش‌فرض همهٔ exitهای
usable را می‌سنجد و `--limit N` یک batch از N مورد اول را می‌گیرد؛ منوی تعاملی
ردیف‌های `Test tcping`، `Test real delay` و ردیف فقط‌ترمینالی `Test real delay with a target…` را دارد،
tray گزینه‌های `Test real delay` و `Test tcping` (و در صورت انتخاب، `Test tcping selected exit`) دارد و
گزینهٔ ۲۰تایی از منوها حذف شده است. `pool real-delay` بدون `--target` همان پیمایش کامل `pool.scan` با targetهای configure و cursor پایدار را دارد و با `--target HOST:PORT` (فقط ترمینال/CLI) یک target دلخواه را از طریق exitها می‌سنجد.
برش‌های `pool.tcping`/`pool real-delay --target` (`pool.test`) و `pool real-delay` (`pool.scan`)
با `next_cursor` پایدار ادامه می‌یابند و CLI/منو/tray آن‌ها را تا پایان کامل می‌پیمایند؛ بودجهٔ probe
داخلی ۸ دقیقه‌ای هر برش دیگر pool بزرگ را با `truncated=true` رها نمی‌کند، probe
قطع‌شده بدون ردیف نتیجه/شاهد و cursor پیش از همان exit است.
جزئیات در D63/D83/D84، `contracts.md §۴.۶/§۷.۳` و R40/R45 پلن است.

| سند | مرجع اصلی برای |
| --- | --- |
| [راهنمای استفاده](usage.md) | نصب و ارتقا، مدل اجرا، سطح tray و منوی ترمینال، TUN، UDP، محیط پروکسی و گردش‌کار pool/import |
| [امنیت و حریم خصوصی](security.md) | مدل اعتماد، رفتار fail-closed، پوشش‌نشده‌ها و خلاصهٔ وضعیت تأییدشده |
| [نیازمندی‌ها](requirements.md) | تصمیم‌های کاربر، رفتار محصول و معیارهای پذیرش |
| [معماری](architecture.md) | مرز اجزا، امنیت و «چرا»ی تصمیم‌ها |
| [قراردادها](contracts.md) | مدل مقصد، ماتریس مسیر، تاکسونومی خطا، state، pool/import، probe، CLI و `internal/contract` |
| [پیشنهاد DNS-through-pool](r16-i-1-dns-through-pool.md) | طرح/قرارداد R16-I-1؛ در ۲۰۲۶-۱۲-۱۹ با D80/A25 تأییدشده؛ A..F پیاده/با fixture محلی اثبات‌شده و G مستندات نهایی/بازبینی‌شده (`Ready with findings`؛ minors بسته شد)؛ منتشرشده با `v1.29.0` (۲۰۲۶-۱۲-۲۳؛ همراه D81/A26)؛ پیش‌فرض DNS خاموش/مستقیم |
| [طرح follow-up DNS-through-pool](r16-i-3-dns-followup.md) | طرح/قرارداد R16-I-3 (D82/A27؛ ۲۰۲۶-۱۲-۲۴؛ پیاده‌شده در A..D و runtime-اثبات‌شده با fixture محلی/loopback در ۲۰۲۶-۱۲-۲۵؛ ۸۱۲ PASS/۰ FAIL/۰ BLOCKED؛ بازبینی مستقل `Ready` و تست مستقل PASS): hostname resolver از طریق exit، `dns_resolver_server_name` اختیاری و bounded redirect؛ `contracts.md §۱۲.۹`؛ E مستندات نهایی و انتشار minor `v1.30.0` در ۲۰۲۶-۱۲-۲۶ (commit `ae0aadc`، annotated tag `42bc9ba9…`، ۱۷ دارایی)؛ در آن زمان آخرین انتشار عمومی `v1.30.0` شد و اکنون `v3.3.0` آخرین انتشار عمومی است |
| [شواهد](research.md) | قابلیت‌های بررسی‌شده، منابع، نسخه‌ها و محدودیت تحقیق |
| [مجوز و ممیزی](licensing.md) | تصمیم Apache-2.0، روش ممیزی باینری، تعهد MPL/LGPL و مجوزهای ثالث |
| [آمادگی انتشار](release-readiness.md) | اسکن تاریخچه، بستهٔ release و checksum، بررسی نام، و تصمیم‌های باز پیش از انتشار |
| [پلن](implementation-plan.md) | ترتیب کار، وابستگی‌ها، دروازه‌های پذیرش و وضعیت کار |

برای ادامهٔ کار در جلسهٔ دیگر، [قواعد مخزن](../AGENTS.md) و سپس
[کارهای باز و وضعیت ادامه](implementation-plan.md#open-work) را بخوانید.
فهرست تسک‌ها و وضعیت در `AGENTS.md` تکرار نمی‌شوند.

تصمیم‌های محصول فقط در `requirements.md` مرجع‌اند؛ سند معماری و پلن به شناسهٔ
آن‌ها ارجاع می‌دهند. وضعیت ادامهٔ کار فقط در پلن نگهداری می‌شود.

## شیوهٔ خواندن

- **تصمیم کاربر:** در گفت‌وگو انتخاب شده؛ تغییر آن نیاز به تصمیم جدید دارد.
- **مستند/بررسی‌شده از سورس:** متن منبع یا کد خوانده شده؛ اجرای واقعی را اثبات نمی‌کند.
- **قرارداد:** رفتار یا عددی که پیاده‌سازی و بازبینی به آن وابسته‌اند؛ تغییرش تصمیم
  جدید و به‌روزرسانی `contracts.md` می‌خواهد.
- **دروازهٔ فنی:** موضوعی که قبل از اجرای بخش وابسته باید با آزمون بسته شود.

ابتدا نیازمندی‌ها، سپس معماری و قراردادها را بخوانید. شاهدهای `T1` در `spike/` و
محدودیت‌های ادعا در پایان `contracts.md` هستند. پیاده‌سازی اصلی نباید بر مبنای تصور
«Xray Dial موفق شد، پس مقصد واقعاً وصل شده» شروع شود؛ کلاس اثبات در `contracts.md §۲`
این مرز را نگه می‌دارد.

## استقلال و اطلاعات خصوصی

دو پروژهٔ قبلی فقط مرجع تحقیق‌اند، نه وابستگی محصول. واردکردن دادهٔ آن‌ها اختیاری
و صریح است و فایل‌های اصلی را تغییر نمی‌دهد. این مستندات شامل share link واقعی،
توکن، کوکی، فهرست مقصدهای شخصی یا اطلاعات ورود نیستند.

برای شواهد داخلی از نام پروژه، مسیر نسبی و revision استفاده شده؛ مسیرهای شخصی
ماشین و جزئیات حساب‌ها وارد مستندات عمومی نشده‌اند.
