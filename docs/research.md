# تحقیق و شواهد

بررسی از ۲۰۲۶-۱۱-۱۶ تا ۲۰۲۶-۱۱-۱۷. این سند **snapshot تحقیق** است، نه گزارش ممیزی
کامل یا نتیجهٔ اجرای RouteLatch. مراجعه به نسخه‌های جدید باید ادعاهای وابسته را باز کند.

## دامنه و روش

دو بررسی مستقلِ فقط‌خواندنی برای کدهای قبلی و یک بررسی و پیگیری برای API/سورس
Xray انجام شد. تصمیم‌های معماری توسط هماهنگ‌کننده با بررسی مستقیم منابع تعیین‌کننده
جمع‌بندی شدند. هیچ اپ، آزمایش proxy، نصب، download binary، تغییر سرویس یا درخواست
با credential انجام نشد. خواندن سرویس فعلی و metadata مجوز فایل‌ها تغییر وضعیت نیست.

جست‌وجو از اتصال موجود websearch انجام شد؛ ابزار مستقل TinyFish و تحقیق پولی استفاده
نشد. جست‌وجوهای هم‌زمان اولیه به محدودیت in-flight رسیدند و نتیجهٔ منفی تلقی نشدند؛
جست‌وجوهای بعدی ترتیبی بودند. صفحه‌های developer.android.com قابل دریافت نبودند
(403 با علت نامشخص)؛ از منبع عمومی AOSP استفاده شد. صفحهٔ pkg.go.dev یک کتابخانه
نیز قابل خواندن نبود؛ منبع عمومی GitHub خوانده شد. امنیت-policy block دور زده نشد.

## پیاده‌سازی‌های قبلی — شواهد داخلی

| مرجع | وضعیت سورس | حوزهٔ خوانده‌شده |
| --- | --- | --- |
| `agent-skills` | HEAD `9081b5a95913580984554beda4e3dd94ffbdd63d`؛ locators مربوط به فایل‌های خوانده‌شدهٔ working copy، نه baseline اجرایی | `skills/targeted-proxy-access/{SKILL.md,references/setup.md,scripts/tunnel.py,scripts/launch.py}` |
| `agent-websearch` | HEAD `efde2e2`؛ بررسی مستقل worktree را clean گزارش کرد | egress router/tunnel، config، CLI، deploy، backends و تست‌های مرتبط |

پروژه‌ها فقط مرجع‌اند. هیچ share link، فایل env/token، محتوا یا مقصد شخصی در این
سند ثبت نشده است. عنوان‌ها و آمار سرویس محلی اثبات دسترسی زنده به اینترنت نیستند.

### قابلیت‌های قابل انتقال

| حوزه | اسکیل | websearch | نتیجه برای RouteLatch |
| --- | --- | --- | --- |
| مسیر | domain exceptions در Xray، direct پیش‌فرض | انتخاب مسیر در fetcher | فهرست مشترک مقصد و حالت صریح |
| pool | seed از v2rayN، last-good، scan، cooldown، rerank گردشی، hysteresis، backup/rollback | شروع lazy، candidate limit و cooldown | حفظ قابلیت‌ها با یک مالک وضعیت و ثبت کیفیت جدا |
| تشخیص | fetch، learn، relearn با مقایسهٔ مستقیم/تونل | direct failure + tunnel success در GET | پیشنهاد تأییدمحور، بدون replay و بدون auto unlearn |
| خطا/بودجه | canary و retryهای محدود | detector پیش از routing، reserve برای tunnel | تفکیک network/origin و محدودکردن بودجهٔ probe |
| عملیات | status/list/domains/doctor/env، up/down/serve، wrapper، pause/resume، نصب/حذف سرویس | setup/status/doctor، CLI و foreground/systemd | CLI و منوی مستقل با تشخیص، چهار حالت و مالکیت روشن |
| توزیع | discovery/download/checksum موتور و چند مسیر پلتفرمی | wheel و ابزار نصب Python، lifecycle تونل POSIX | بستهٔ Go خودکفا، بدون وابستگی به فایل‌های skill |

### محدودیت‌های تعیین‌کننده

- gateway اسکیل: mixed loopback، UDP خاموش، `domainStrategy: AsIs`؛ hostname-only
  است. `tunnel.py:510–523` مستقیم خوانده شد.
- `allow/disallow/learn` تغییر فایل و restart gateway دارند؛ probe سلامت gateway
  می‌تواند از rule list اثر بگیرد. منبع: `tunnel.py:549–565,1336–1364,1499–1605`.
- اسکیل `gateway.json` را بدون private-write می‌نویسد (`702–711`) و `status`
  prefix لینک را چاپ می‌کند (`1253–1258`). روی نصب محلی بررسی metadata، مجوز پوشه
  0775 و pool/gateway 0664 مشاهده شد؛ محتوا ثبت نشد. این مشکل ماشین فعلی است، نه
  حکمی دربارهٔ تمام نصب‌ها. اصلاح آن خارج از این کار بود.
- wrapper فعلی سلامت را با بازبودن پورت می‌سنجد و در نبود gateway مستقیم اجرا می‌کند؛
  این رفتار با D11 ناسازگار است. `launch.py:46–59,76–97`.
- router websearch فقط `.get()` دارد، redirect را در HTTP client دنبال می‌کند و
  hostname اصلی را برای learning نگه می‌دارد. `egress/router.py:125–134,160–245`.
- detector می‌تواند خطای HTTP را terminal کند؛ بدون detector، 403/451 مسیر بعدی را
  امتحان می‌کند. blanket claim «CAPTCHA با tunnel درست می‌شود» یا «هیچ CAPTCHA
  هرگز با خروجی دیگری تغییر نمی‌کند» از این کد اثبات نمی‌شود. `204–240`.
- learned list دائمی، suffix-based و فقط زمان init بار می‌شود؛ خطا در pool دامنهٔ
  آموخته‌شده را خودکار direct نمی‌کند. `router.py:25–98,149–158`.
- فایل‌های credential در websearch private-write بهتری دارند، اما README دربارهٔ
  تمام فایل‌های دستی/قدیمی بیش از کد تضمین می‌دهد؛ `config.py:228–243` و
  `cli.py:111–136` باید هنگام الگوبرداری لحاظ شوند.

این بررسی defect-only جامع نبود. تست‌های پروژه‌ها خوانده شدند، **اجرا نشدند**؛
benchmarks، مشکلات parser واقعی سایت و رفتار Windows/macOS قبلی آزموده نشدند.

## شواهد عمومی تعیین‌کننده

| ID | ادعا و پشتیبانی خوانده‌شده | وضعیت و اثر |
| --- | --- | --- |
| E01 | [Xray API docs](https://xtls.github.io/en/config/api.html): HandlerService افزودن/حذف outbound؛ RoutingService افزودن/جایگزینی قوانین | مستندات زنده؛ به معنی session-close یا success event نیست |
| E02 | [balancing.go](https://raw.githubusercontent.com/XTLS/Xray-core/main/app/router/balancing.go) و [dispatcher](https://raw.githubusercontent.com/XTLS/Xray-core/main/app/dispatcher/default.go): بالانسر خالی بدون fallback خطا می‌دهد و dispatcher می‌تواند default handler را بگیرد | سورس moving main خوانده شد؛ reject fallback/تست عدم direct ضروری است |
| E03 | [core/functions.go در v26.11.9](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/core/functions.go): `core.Dial` پس از `Dispatch` یک connection مبتنی بر link برمی‌گرداند | سورس نسخهٔ مشخص؛ برگشت Dial اثبات اتصال مقصد نیست |
| E04 | [context.go:117–129](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/common/session/context.go) و [handler.go:208–260](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/app/proxyman/outbound/handler.go): feedback خطای outbound در context، فیلتر EOF/لغو و interrupt link | مسیر source-inferred برای adapter؛ TLS/reset/teardown/mux واقعی آزموده نشده |
| E05 | [Dispatcher interface](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/features/routing/dispatcher.go) stable annotation؛ [Routing RPC](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/app/router/command/command.proto) و [Handler RPC](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/app/proxyman/command/command.proto) session-close ندارند | stock subprocess به‌تنهایی شرط قطع انتخابی را ثابت نمی‌کند؛ frontend خودمان لازم است |
| E06 | [API docs](https://xtls.github.io/en/config/api.html) برای `sib` disconnect می‌گوید، ولی [source_ip_block.go](https://raw.githubusercontent.com/XTLS/Xray-core/main/main/commands/all/api/source_ip_block.go) فقط rule اضافه می‌کند؛ [RemoveHandler](https://raw.githubusercontent.com/XTLS/Xray-core/main/app/proxyman/outbound/outbound.go) handler را نمی‌بندد | اختلاف doc/source؛ از sib برای قطع زنده استفاده نشود |
| E07 | [commander.go](https://raw.githubusercontent.com/XTLS/Xray-core/main/app/commander/commander.go): Unix socket پشتیبانی و `grpc.NewServer()` بدون auth interceptor؛ [infra/conf/api.go](https://raw.githubusercontent.com/XTLS/Xray-core/main/infra/conf/api.go) ObservatoryService را ثبت می‌کند | سورس main؛ مدیریت خصوصی ممکن است، ولی API loopback بی‌auth مرز امن نیست |
| E08 | [curl proxy types](https://curl.se/libcurl/c/CURLOPT_PROXYTYPE.html): SOCKS5_HOSTNAME حل نام توسط proxy؛ [go-socks5 handle.go:55–64](https://raw.githubusercontent.com/things-go/go-socks5/master/handle.go) پیش از custom dial resolve می‌کند | انتخاب کتابخانه باید remote hostname را حفظ کند، نه فقط WithDial داشته باشد |
| E09 | [libXray README](https://github.com/XTLS/libxray): API stability تضمین نمی‌شود؛ parse/projection و حفظ opaque XHTTP extra؛ validation sandbox نیست؛ چند core/probe با وضعیت process-global تداخل دارند | نامزد reuse با نسخهٔ pinned؛ نه adapter انتخاب‌شده و نه مجوز اجرای config اشتراک |
| E10 | [Xray TUN docs](https://xtls.github.io/en/config/inbounds/tun.html) و [Android source در v26.11.9](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/proxy/tun/tun_android.go): TUN و FD خارجی برای Android | اصل زیرساخت در نسخهٔ مشخص گزارش/بررسی سورس دارد؛ گزینه‌های جدید صفحه لزوماً متعلق به همان نسخه نیستند |
| E11 | [RFC 9110، §9.2.2 و §9.3.6](https://rfc-editor.org/rfc/rfc9110.html): عدم retry خودکار non-idempotent توسط proxy و blind forwarding بعد از CONNECT | حفظ قرارداد HTTP و no replay/no MITM |
| E12 | [RFC 9849، §1/§3](https://rfc-editor.org/rfc/rfc9849.html)، منتشرشده مارس ۲۰۲۶: ECH از SNI و سایر fields حفاظت می‌کند | sniffing نمی‌تواند همیشه دامنهٔ اصلی را اثبات کند |
| E13 | [AOSP VpnService.java](https://android.googlesource.com/platform/frameworks/base/+/b6f2f924db65f74da85f0beb909bb26584af2768/core/java/android/net/VpnService.java): یک VPN فعال، foreground requirement، protect socket و per-app allow/disallow | snapshot سورس؛ Android پوستهٔ بومی و محدودیت VPN دارد |
| E14 | [Mozilla MPL FAQ، Q8/Q11/Q13](https://mozilla.org/MPL/2.0/FAQ): larger work/static linking ممکن است با مجوز دیگر باشد، covered source همچنان تعهد دارد | مجوز محصول باز؛ وابستگی‌های build واقعی پیش از انتشار audit شوند |
| E15 | TUN در Xray pin‌شدهٔ همین repo: `proxy/tun/*` (config، Linux route/DNS، fd خارجی، stack سبک، `autoOutboundsInterface`) و `infra/conf/tun.go`/`xray.go` در commit `676eaf66f8f0` (pseudo-version `v1.260327.1-0.20261109052709-676eaf66f8f0`) خوانده شد | زیرساخت TUN در نسخهٔ pin‌شده وجود دارد؛ runtime آن توسط ما آزموده نشده و R16-A باید آن را ثابت کند |

Xray `v26.11.9` در [release metadata](https://api.github.com/repos/XTLS/Xray-core/releases/tags/v26.11.9)
با تاریخ انتشار ۲۰۲۶-۱۱-۰۹ مشاهده شد. [go.mod آن](https://raw.githubusercontent.com/XTLS/Xray-core/v26.11.9/go.mod)
`go 1.27` و مجموعهٔ وابستگی‌ها را نشان می‌دهد؛ ساخت واقعی انجام نشده است. این نسخه
مرجع تحقیق است، نه نسخهٔ الزام‌آور release RouteLatch. انتخاب نسخه و toolchain در T1.

## شواهد TUN و پیش‌نیازهای آن (۲۰۲۶-۱۱-۲۶، R16)

این بخش snapshot بررسی طراحی D29 است؛ هیچ کد، سرویس، TUN یا route واقعی در این
جلسه تغییر نکرد. مرجع اصلی، سورس **نسخهٔ pin‌شدهٔ همین repo** است، نه صفحهٔ زندهٔ
docs: pseudo-version `v1.260327.1-0.20261109052709-676eaf66f8f0` (commit
`676eaf66f8f0`) در module cache، مسیرهای `proxy/tun/`, `infra/conf/tun.go` و
`infra/conf/xray.go`.

**قابلیت‌های خوانده‌شده در سورس pin‌شده:**

- `protocol: "tun"` inbound بدون port/listen پذیرفته می‌شود؛ فیلدهای settings
  شامل `name`، `mtu`، `gateway` (multi-prefix IPv4/IPv6)، `dns`، `userLevel`،
  `autoSystemRoutingTable`، `autoOutboundsInterface`، `desc`،
  `autoSystemDnsToGateway` و `autoSystemWfpBlockLeak` است.
- Linux مسیر عادی: ساخت TUN، assign آدرس‌های `gateway`، routeهای
  `autoSystemRoutingTable` با priority 1، و `autoOutboundsInterface` که dialهای
  خود core را با `SO_BINDTODEVICE` به interface فیزیکی bind می‌کند (loopback
  مستثنا). با `xray.tun.fd`/`XRAY_TUN_FD` یک fd خارجی (IFF_TUN|IFF_NO_PI،
  اختیاری vnet hdr) پذیرفته می‌شود و در آن حالت route/DNS setup انجام نمی‌شود.
- `autoSystemDnsToGateway` روی Linux از `resolvectl` و systemd-resolved استفاده
  می‌کند، به `gateway` نیاز دارد، پیش از تغییر DNS یک preflight مسیر DNS انجام
  می‌دهد، در نبود پیش‌نیازها **شروع نمی‌کند** و در `SIGKILL` مقدار DNS را برنمی‌گرداند.
  بنابراین D29 این گزینه را خاموش نگه می‌دارد.
- TUN handler هر flow را با `session.Content{SniffingRequest}` به dispatcher
  می‌دهد؛ `sniffing` استاندارد inbound روی TUN هم اعمال می‌شود و dispatcher
  می‌تواند مقصد را به دامنهٔ sniff‌شده override کند تا outbound SOCKS دامنه را
  ببیند. این مسیر source-inferred است و باید با ترافیک واقعی آزموده شود.
- `internet.RegisterDialerController` یک controller را به slice سراسری process
  اضافه می‌کند و API حذف ندارد؛ پس افزودن/حذف TUN در همان process engine
  effect دائمی می‌گذارد. این دلیل اصلی جداکردن TUN به process سرویس است.
- TUN handler در سطح info مقصد/مبدأ را log می‌کند؛ برای D21 باید error/access
  sink خاموش و سطح log محدود بماند و تست منفی log وجود داشته باشد.
- README خود TUN هشدار می‌دهد که این قابلیت برای مدیر شبکه است، بدون route
  درست می‌تواند loop/router lock-up بسازد، TCP را پیش از اتصال مقصد SYN-ACK
  می‌کند (پس خطای pool به‌صورت close دیده می‌شود، نه refuse)، ICMP فقط Echo را
  محلی پاسخ می‌دهد، و DNS همیشه جدا از لایهٔ ۳ است.

**پیش‌نیاز capability (بررسی محلی، نه تعمیم):** روی این host (kernel
`7.0.0-44-generic`، uid 1000، `CapEff=0`) یک تست C کوچک نشان داد
`setsockopt(SO_BINDTODEVICE, "lo")` موفق و `SO_MARK` با `EPERM` رد می‌شود.
منبع عمومی (kernel commit `c427bfec18f2`، از Linux 5.7) همین را تأیید می‌کند:
bind به interface دیگر برای کاربر غیرroot مجاز است، در حالی که ساخت TUN و تغییر
route همچنان `CAP_NET_ADMIN` می‌خواهد. نتیجهٔ طراحی: engine غیرroot با
`SO_BINDTODEVICE` از TUN خارج می‌شود و فقط سرویس TUN کوچک capability می‌گیرد.
این مشاهده فقط یک host است؛ R16-A باید kernel/distro matrix را محدود و مستند کند.

**sidecar:** docs فعلی sing-box `route.default_interface` (و
`auto_detect_interface`) را برای جلوگیری از loop زیر TUN معرفی می‌کند؛ پشتیبانی
دقیق نسخهٔ pin‌شدهٔ `v1.14.4` و شکل فیلد باید در R16-A از سورس/باینری همان نسخه
تأیید شود. این یک شکاف باز است، نه فرض قطعی.

**محدودیت‌ها:** هیچ TUN واقعی ساخته/آزموده نشد؛ sniffing، dual-stack، DNS
مستقیم، UDP block، sidecar bypass و fail-closed فقط از سورس استنباط شده‌اند.
صفحه‌های زندهٔ docs ممکن است به نسخهٔ دیگری تعلق داشته باشند. R16-A دروازهٔ
اجرای کنترل‌شده است و تا آن زمان D29 یک طراحی است، نه قابلیت اثبات‌شده.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-I/J):** گزارش‌های
`spike/tun/R16-I-DNS-RESEARCH.md` (DNS-through-pool با DoH از مسیر exit) و
`spike/tun/R16-J-UDP-RESEARCH.md` (UDP/QUIC، session/NAT و هزینهٔ sniff) هر دو
verdict `Ready for decision` دارند؛ مسیر بعدی در D31/D32 ثبت شد و این snapshot
را جایگزین نمی‌کنند.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۸ (R16-J-1 / D42):** این snapshot تحقیق دست‌نخورده
می‌ماند؛ D42 دامنهٔ pilot opt-in UDP را بر اساس پاسخ‌های کاربر ثبت کرد و
`docs/contracts.md §۱۱` قرارداد/پذیرش پیشنهادی را نوشت (بدون کد). هیچ اجرای
جدید، نمونهٔ واقعی pool، تست محصول یا تغییر رفتار در این تاریخ انجام نشد؛
یافته‌های ۲۰۲۶-۱۱-۲۷ (transport matrix، نبود proof مقصد، تأخیر ۲۰۰ms sniff،
ECH/QUIC، fail-closed) همچنان شاهد معتبرند و real-pool failure rate همچنان
`Not verified` است تا R16-J-5. **استثنا:** نتیجهٔ ۲۰۲۶-۱۱-۲۷ دربارهٔ رسیدن
دامنهٔ QUIC از TUN به SOCKS relay با `destOverride` (و بازنویسی flow
destination) با §۱۱.۴/§۱۱.۶ جایگزین شد: TUN فقط IP را می‌فرستد و sniff در
engine از payload است؛ بقیهٔ یافته‌ها معتبر می‌مانند. تصمیم‌های طراحی داخلی
(پوشش XUDP/udp443، QUIC sniff، سقف‌ها) در قرارداد §۱۱ آمده‌اند، نه در این
snapshot.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۹ (D43/D44):** کاربر fallback مستقیم UDP و سپس
مدل سه‌حالتی `udp_mode` (`off`/`on-block`/`on-fallback`, پیش‌فرض `on-block`) را
تأیید کرد. هیچ اجرای جدید، تست محصول یا نمونهٔ pool انجام نشد؛ یافته‌های
۲۷-۱۱ و محدودیت‌های R-32/R-33/R-35/R-39 همچنان مرجع‌اند.

## مقایسهٔ گزینه‌های عمومی

| گزینه | شاهد خوانده‌شده | جمع‌بندی محدود |
| --- | --- | --- |
| Xray | E01–E10 و [XHTTP reference](https://github.com/XTLS/Xray-core/discussions/4113) | سازگاری transport و مسیر Go مناسب‌تر برای نیاز فعلی؛ نیازمند frontend/adapter و آزمون |
| sing-box | [transportها](https://sing-box.sagernet.org/configuration/shared/v2ray-transport/)، [URLTest](https://sing-box.sagernet.org/configuration/outbound/urltest/)، [mixed](https://sing-box.sagernet.org/configuration/inbound/mixed/)، [API](https://sing-box.sagernet.org/configuration/service/api) | TUN/DNS/انتخاب آماده؛ فهرست رسمی transportها هم‌ارزی کامل XHTTP را اثبات نمی‌کند؛ API مستند mutation معادل Xray در بررسی یافت نشد، نه اثبات نبود همهٔ مسیرهای داخلی |
| mihomo | [fallback](https://wiki.metacubex.one/en/config/proxy-groups/fallback)، [URL-test](https://wiki.metacubex.one/en/config/proxy-groups/url-test)، [COMPATIBLE](https://wiki.metacubex.one/en/config/proxies/built-in/) و [group config](https://wiki.metacubex.one/en/config/proxy-groups) | الگوی سلامت/انتخاب؛ COMPATIBLE معادل DIRECT است و empty-group policy باید کنترل شود |
| GOST | [Bypass](https://gost.run/en/concepts/bypass) و [Load balancing](https://gost.run/en/concepts/load-balancing) | الگوی جداسازی سیاست، انتخاب و hot reload؛ هم‌ارزی transport pool اثبات نشده |
| COW | [README](https://github.com/cyfdecyf/cow/blob/master/README-en.md) | مستقیم اول، retry، سابقه، استثنا و PAC؛ ایدهٔ مشابه، نه موتور انتخاب‌شده یا پروژهٔ امنیت‌سنجی‌شده |
| OpenTUI | [README](https://github.com/anomalyco/opentui): Zig و TypeScript/React/Solid | برای TUI جدی نامزد است؛ با تصمیم منوی سبک نیازی به runtime جدا نداریم |
| huh | [README](https://github.com/charmbracelet/huh): forms/prompts، standalone و accessible mode | نامزد منوی سبک Go؛ هنوز انتخاب/آزمون نشده — **[به‌روزرسانی ۲۰۲۶-۱۱-۱۷]** `huh v1.0.0` انتخاب و pin شد؛ sanitizer خودمان نشت control sequence را می‌پوشاند |
| goproxy | [README](https://github.com/elazarl/goproxy)، [proxy.go](https://raw.githubusercontent.com/elazarl/goproxy/master/proxy.go)، [https.go](https://raw.githubusercontent.com/elazarl/goproxy/master/https.go): CONNECT، custom transport/dial، hijack | نامزد frontend؛ MITM اختیاری باید خاموش باشد؛ fit و retry/stream semantics آزمون می‌خواهد |

## سیستم‌عامل و service manager

[sing-box client guide](https://sing-box.sagernet.org/manual/proxy/client) فرق system
proxy، firewall redirect و virtual interface را توضیح می‌دهد. پروکسی دسکتاپ همهٔ TCP
یا UDP را اجباراً capture نمی‌کند.

[Windows SCM](https://learn.microsoft.com/en-us/windows/win32/services/service-control-manager)
مدیریت service بومی را تعریف می‌کند و [WinHTTP/WinINet](https://learn.microsoft.com/en-us/windows/win32/winhttp/setting-wininet-proxy-configurations-in-winhttp)
تفاوت استفادهٔ برنامه‌ها از تنظیمات proxy را نشان می‌دهد. طرح: core قابل حمل، lifecycle
بومی. هیچ Windows runtime check، Android build یا آزمایش systemd hardening انجام نشد.

## نامزدهای tray/StatusNotifierItem (بررسی ۲۰۲۶-۱۱-۲۳)

هدف این بررسی، امکان‌سنجی یک tray بدون شکستن باینری static (`CGO_ENABLED=0`) بود.
هیچ کتابخانه‌ای در این تاریخ انتخاب، pin یا روی میزبان اجرا نشد؛ R13-A باید prototype
و آزمون واقعی KDE را انجام دهد.
**[به‌روزرسانی ۲۰۲۶-۱۱-۲۳]** این پاراگراف snapshot پیش از R13-A است. در R13-A هر دو
نامزد روی KDE اجرا شدند و `deedles.dev/tray v0.2.0` pin شد؛ بخش «نتیجهٔ spike tray»
پایین‌تر.

| نامزد | شاهد/نسخه | نتیجه | محدودیت |
| --- | --- | --- | --- |
| `gogpu/systray` | [README](https://github.com/gogpu/systray)، releases تا `v0.3.0` (2026-08-30) | MIT، pure Go/zero CGO، پیاده‌سازی Linux با StatusNotifierItem/D-Bus، منو، آیکن PNG و نوتیفیکیشن | پروژهٔ جوان است (اولین انتشار 2026-04)؛ API/پایداری و رفتار DEها باید با prototype سنجیده شود |
| `deedles.dev/tray` | [pkg.go.dev](https://pkg.go.dev/deedles.dev/tray)، [GitHub](https://github.com/DeedleFake/tray)، آخرین tag بررسی‌شده `v0.2.0` (2026-10-28؛ tag در GitHub API تأیید شد) | MIT، pure Go، پیاده‌سازی مینیمال StatusNotifierItem | سطح API کوچک‌تر؛ نوتیفیکیشن/منوی پیشرفته و maturity باید بررسی شود؛ نسخهٔ نهایی باید در R13-A pin شود |
| `fyne-io/systray` | [README](https://github.com/fyne-io/systray) | fork از getlantern با پشتیبانی Linux از طریق D-Bus/SNI | README صریحاً cgo لازم دارد؛ با build فعلی `CGO_ENABLED=0` سازگار نیست |
| `getlantern/systray` | [README](https://github.com/getlantern/systray) | tray cross-platform شناخته‌شده | cgo/GTK روی Linux؛ گزینهٔ static نیست |

نکات محیطی: KDE Plasma مسیر آزمون اولیه است. GNOME به‌طور پیش‌فرض
StatusNotifierItem را نشان نمی‌دهد و به extension (مثل AppIndicator) نیاز دارد؛
SSH/بدون display هم tray ندارد. XEmbed قدیمی انتخاب نمی‌شود. `--headless` تنها
fallback صریح است و fallback بی‌صدا مجاز نیست (D26/R-16). قبل از انتخاب نهایی باید
license/deps، cross-build چهار معماری، ثبت SNI، منو و رفتار parent-death بررسی و
نسخه pin شود.

## نتیجهٔ spike tray pure-Go (۲۰۲۶-۱۱-۲۳، R13-A)

این بخش snapshot شواهد اجرایی R13-A است و ادعاهای امکان‌سنجی جدول بالا را به نتیجه
می‌رساند؛ لاگ‌های خام و دستورها در `spike/tray/FINDINGS.md` و `spike/tray/evidence/`
هستند. هیچ سرویس/autostart/تنظیم دسکتاپ تغییر نکرد و هیچ آیتم tray موجودی دست نخورد.

| نامزد | نسخه و commit | build static چهار معماری | KDE واقعی (پلاسما ۶.۶.۷) | watcher/host غایب | license/deps |
| --- | --- | --- | --- | --- | --- |
| `deedles.dev/tray` | `v0.2.0` = `acf85aba49de` | هر چهار معماری، بدون cgo؛ `file` برای هر ۲۰ آرتیفکت و `ldd`/`go version -m` برای باینری‌های amd64 | ثبت SNI، آیکن ۲۲×۲۲، منوی dbusmenu (مسیر `/StatusNotifierMenu`)، کلیک منو، نوتیفیکیشن با godbus، حذف هنگام خروج؛ plasmashell خودش `GetAll` و `GetLayout` را صدا زد | `New()` برای نبود watcher خطا می‌دهد؛ نبود host با probe برنامه exit ۵ | MIT؛ فقط godbus (BSD-2) و x/sys (BSD-3) لینک می‌شوند |
| `gogpu/systray` | `v0.3.0` = `a71468fe` | همان | همان رفتار SNI/منو/آیکن؛ `Id` را نادیده می‌گیرد (نام bus)؛ نوتیفیکیشن داخلی اما خطای آن مشاهده‌ناپذیر | `New/Create` نبود watcher را فقط warn می‌کند و خطا نمی‌دهد؛ probe برنامه لازم است | MIT؛ همان دو وابستگی؛ goffi فقط در module graph (داروین) |

**تصمیم:** `deedles.dev/tray v0.2.0` برای R13-B pin شد. دلیل: خطاهای صریح در ساخت و
عملیات (به‌جای موفقیت بی‌صدا) و حفظ `Id` درخواستی؛ هر دو نامزد دقیقاً godbus و x/sys
را لینک می‌کنند، پس حجم وابستگی معیار تفکیک نیست. هزینه‌ها: نوتیفیکیشن ندارد (یک
فراخوانی godbus)، پس از restart شدن watcher خودش دوباره ثبت نمی‌شود (supervisor باید
tray child را جایگزین کند؛ مطابق D26)، پروژه کوچک است، و در خطای `New()` اتصال bus را
نمی‌بندد؛ بنابراین retry باید با جایگزینی process باشد نه حلقهٔ `New()`.
`gogpu/systray v0.3.0` گزینهٔ جایگزین مستند است اگر re-registration خودکار مهم‌تر
باشد؛ در آن صورت probe بیرونی و `Remove()` idempotent (باگ panic مشاهده‌شده) لازم است.

**اندازه‌گیری‌های lifecycle:** supervisor یک pidfd روی خودش را پیش از fork به child
می‌دهد؛ child ۱۴–۱۹ میلی‌ثانیه پس از `SIGKILL` شدن supervisor خارج شد (هم در محیط بدون
D-Bus و هم با tray واقعی) و آیتم از watcher حذف شد. حتی وقتی supervisor ۵۰ میلی‌ثانیه
پس از spawn مرد و child با ۵۰۰ میلی‌ثانیه تأخیر arm شد، pidfd ارث‌رسیده مرگ را نشان داد
و child ۴۵۳ میلی‌ثانیه بعد (در لحظهٔ arm) خارج شد، نه روی parent جدید. خروج خودکار
child در ۲.۰ ثانیه توسط supervisor با `waitpid` تشخیص داده شد. مسیر pidfd ناموجود
(`ENOSYS`/`EPERM`) پیاده اما اجرا نشده است.

**آزمون‌نشده:** تأیید بصری آیکن/منو/نوتیفیکیشن توسط کاربر؛ GNOME بدون extension یا
SSH واقعی (فقط bus ایزوله با fake watcher)؛ DEهای دیگر؛ اجرای runtime روی
`riscv64`/`ppc64le`؛ زنده‌ماندن پس از restart واقعی `kded`/plasmashell؛ و ادغام در
بسته/`run` که کار R13-B است.

## فرض‌های اصلاح‌شده و پوشش باقی‌مانده

- فرض «Xray برای TUN موتور دیگری لازم دارد» با شواهد جدید اصلاح شد؛ Android همچنان
  اپ بومی می‌خواهد و رفتار session registry آن باز است. **[به‌روزرسانی ۲۰۲۶-۱۱-۲۶]**
  TUN در D29/R16 به‌عنوان لایهٔ پوشش (نه mode پنجم) تعریف شد و مسیر پیشنهادی،
  TUN inbound همان هستهٔ pin‌شده در یک سرویس جدا است؛ runtime آن همچنان آزموده
  نشده و R16-A دروازه است.
- فرض «subprocess + API همهٔ مدیریت اتصال را حل می‌کند» اصلاح شد؛ E03–E06 مسیر
  استفادهٔ کتابخانه‌ای/frontend را ضروری یا نیازمندی ساده‌تر را محتاج تأیید می‌کند.
- گزینهٔ موقت «همهٔ IPهای نامشخص pool» با تصمیم D10 جایگزین شد.
- منابع زندهٔ main به‌عنوان سند release قطعی تلقی نشوند؛ در T1 نسخه pin و شواهد بسته شود.
- آزمون‌های throughput/پایداری، handshake و error classification واقعی، license audit
  وابستگی‌ها، امنیت frontend و تازه‌بودن قالب دیتابیس v2rayN هنوز انجام نشده‌اند.
  **[به‌روزرسانی ۲۰۲۶-۱۱-۱۷]** دروازهٔ handshake و طبقه‌بندی خطا در `T1` اجرا و
  تصمیمش در [قراردادها](contracts.md) ثبت شد؛ شاهد در `spike/xray/FINDINGS.md`.
  license audit (A14) و throughput همچنان انجام نشده‌اند. متن بالا snapshot همان
  تاریخ است و بازنویسی نشده.
  **[به‌روزرسانی ۲۰۲۶-۱۱-۱۸]** ممیزی مجوز/وابستگی `A14` در `R3` انجام شد: مجوز
  Apache-2.0 و فهرست ۶۸ ماژول لینک‌شده در [مجوز و ممیزی](licensing.md) ثبت است.
  throughput، آزمون امنیت frontend و تازگی قالب v2rayN همچنان انجام نشده‌اند؛ متن
  بالا snapshot تاریخ خودش است.
- بررسی نام `RouteLatch` فقط یک جست‌وجوی اولیه بود؛ برخورد واضح پروژهٔ proxy در
  نتایج مشاهده نشد. تضمین یکتایی، availability رجیستری یا علامت تجاری نیست.

## بررسی نام کوتاه `rlch` (۲۰۲۶-۱۱-۲۲)

این بررسی فقط برای انتخاب نام نصب‌شدهٔ کوتاه بود و ادعای یکتایی جهانی یا علامت
تجاری نمی‌کند. هر دو نام `rlch` و `rtlch` جست‌وجو شدند؛ `rlch` انتخاب شد چون
پیشوند `rtl` با ابزارهای `rtl-sdr` و معنای right-to-left شلوغ است.

| منبع | روش/URL | نتیجه برای نام دقیق |
| --- | --- | --- |
| Debian stable و sid | `https://deb.debian.org/debian/dists/{stable,sid}/main/Contents-amd64.gz`، سپس `zgrep` برای مسیرهای دقیق `/rlch` و `/rtlch` | هیچ باینری هم‌نام |
| Ubuntu noble | `https://archive.ubuntu.com/ubuntu/dists/noble/Contents-amd64.gz`، سپس `zgrep` | هیچ باینری هم‌نام |
| Arch رسمی | `https://archlinux.org/packages/search/json/?q=rlch` (و `rtlch`) | ۰ بسته |
| AUR | `https://aur.archlinux.org/rpc/v5/search/rlch` (و `rtlch`) | نام دقیق پیدا نشد؛ جست‌وجوی fuzzy فقط `r-urlchecker` را دید |
| Fedora/EPEL | `https://packages.fedoraproject.org/search?query=rlch` برای Fedora 43/44/45، Rawhide و EPEL 8/9/10 | ۰ بسته |
| npm | `https://registry.npmjs.org/rlch` (و `rtlch`) | 404 |
| PyPI | `https://pypi.org/pypi/rlch/json` (و `rtlch`) | 404 |
| crates.io | `https://crates.io/api/v1/crates/rlch` (و `rtlch`) | 404 |

محدودیت‌ها: `Contents-all` دبیان به‌دلیل timeout و `Contents-all` اوبونتو با 404
بررسی نشد؛ فقط لیست‌های `Contents-amd64` دبیان/اوبونتو و نام بسته‌های Arch/Fedora
دیده شدند. این بررسی مخازن شخصی، PPA، COPR، Homebrew و همهٔ توزیع‌ها را پوشش نمی‌دهد.
`rlch` در GitHub یک نام کاربری است، نه یک دستور نصب‌شده.

## نتیجهٔ spike منوی tray (۲۰۲۶-۱۱-۲۵، R15-A)

این snapshot شاهد R15-A است و وضعیت نسخه‌های پیشین یا R13-A را بازنویسی نمی‌کند.
محدوده: `deedles.dev/tray v0.2.0` در محیط واقعی **KDE Plasma 6.6.7 / kwin_x11 6.6.4 /
X11**، session bus `unix:path=/run/user/1000/bus`، Go 1.27.4 با `CGO_ENABLED=0`.
پروتوتایپ `spike/tray/cmd/menu-spike` و اسکریپت‌های `menu-offline.sh` و
`kde-menu-evidence.sh` فقط شاهد هستند؛ هیچ کد محصول، سرویس، autostart یا تنظیم
دسکتاپ تغییر نکرد. جزئیات و locatorهای خام در
[`spike/tray/MENU-FINDINGS.md`](../spike/tray/MENU-FINDINGS.md) و فایل‌های
`spike/tray/evidence/menu-*-2026-11-25.*` ثبت شده‌اند.

**نتیجه‌ها (با شاهد D-Bus؛ تصویرهای menu برای تغییرهای زنده):**

- زیرمنوی تودرتو (root → Pool → Healthy (120) → ۲۰ ردیف) و separatorها: کار می‌کند.
  layout عمق ۳ و `GetLayout(45/50,1)` توسط خود plasmashell ثبت شد؛ زیرمنوی Pool در
  اسکرین‌شات دیده می‌شود.
- radio/checkmark و تغییر برنامه‌ای: radio در submenu رندر می‌شود و تغییر state در
  منوی باز با `ItemsPropertiesUpdated` اعمال شد؛ checkmark در layout و host تأیید شد
  ولی اسکرین‌شات آن گرفته نشد.
- visible/enabled: `SetProps` با `ItemsPropertiesUpdated` به host می‌رسد و layout
  مقادیر `visible=false`/`enabled=false` را نشان می‌دهد؛ رندر پنهان/خاکستری به‌صورت
  تصویری جدا ثبت نشد.
- add/remove/relabel در زمان اجرا: **در منوی باز** اعمال می‌شوند. اسکرین‌شات‌ها
  `Live relabel #1` و ردیف `Job: pool refresh running` را در همان منوی باز نشان
  می‌دهند؛ برای add، host حدود ۱۳٫۳ms بعد از درخواست apply (و ≈۰٫۳ms بعد از
  `LayoutUpdated`؛ timestamps خام در `menu-kde-2026-11-25.txt`) یک `GetLayout(0,1)`
  می‌فرستد و منو بسته نمی‌شود. بنابراین R15-D1 به fallback «فقط روی بازشدن بعدی» نیاز ندارد.
- صفحهٔ ۲۰آیتمی از fixture ۱۷۶ (۱۲۰/۲۴/۱۲/۲۰)، صفحه ۲/۶ و clamp ۹۹→۶: کار می‌کند.
  label بلند ۱۳۱ rune با فارسی/یونانی/لاتین و label چندزبانهٔ بدون ESC در D-Bus
  دست‌نخورده می‌مانند. هر `LayoutUpdated` یک `GetLayout` جدا از host می‌گیرد: یک
  صفحه‌گردانی ۲۰ردیفی ۵۱ فراخوانی (≈۶ms) ساخت؛ D1 باید rebuild را دسته‌بندی کند یا
  این هزینهٔ محلی را بپذیرد.
- eventها: `AboutToShow(0)` سپس `Event(0,"opened")` و `GetLayout(0,1)` در باز شدن؛
  برای زیرمنو `AboutToShow(id)`/`Event(id,"opened")`/`GetLayout(id,1)` (idهای ۴۵ و
  ۵۰ دیده شد)؛ `Event(id,"closed")` در بستن. host در این اجراها `Event clicked` نساخت چون هیچ
  action منو کلیک نشد؛ مسیر clicked به‌صورت مصنوعی آزموده شد و handler آن ۸۵µs بود
  (اثر `SetProps` همان `ItemsPropertiesUpdated` است). rate limit برای dbusmenu دیده نشد (محدودیت notification در R13-A همچنان مربوط است).
- واقعیت کتابخانه: `MenuItem` شناسهٔ عمومی ندارد؛ radio group خودکار نیست؛ حذف آخرین
  فرزند `children-display: ''` باقی می‌گذارد. D1 باید key پایدار خودش را نگه دارد،
  state همهٔ radioها را خودش set کند و برای submenu خالی placeholder بگذارد.

**محدودیت‌ها/آزمون‌نشده:** تأیید بصری انسانی و اسکرین‌شات checkmark و صفحهٔ سطح سوم
گرفته نشد (host زیرمنو را پیش از capture بست، هرچند `GetLayout` آن ثبت شد)؛ یک اجرای
بعدی هنگام fullscreen بودن Jitsi پنل در اسکرین‌شات دیده نشد و آیکن پیدا نشد؛ آن اجرا
برای هیچ verdict استفاده نشد؛ Wayland/GNOME و سایر DEها آزمون نشدند؛ `riscv64`/`ppc64le` فقط
cross-build هستند؛ رندر label بلند و truncation بصری اندازه‌گیری نشد؛ actionهای
واقعی/restart/notification در دامنهٔ R15-B..G هستند. verdict R15-A برای شروع
R15-B **Ready** است، با همین شکاف‌های ثبت‌شده.

## شواهد Shadowsocks/VMess در هستهٔ pin‌شده (۲۰۲۶-۱۲-۰۲، R32)

این snapshot فقط **source-inspected** است و اجرای واقعی را اثبات نمی‌کند؛ revision
همان pin پروژه است: `v1.260327.1-0.20261109052709-676eaf66f8f0`.

- **ثبت outboundها:** `infra/conf/xray.go` این revision هر دو `shadowsocks` و
  `vmess` را در جدول builderهای outbound ثبت می‌کند.
- **Shadowsocks client:** `infra/conf/shadowsocks.go` یک `servers` با دقیقاً یک
  عضو را می‌پذیرد (`Build`)، method را با `cipherFromString` یا
  `shadowsocks_2022.GetCipherMethod` می‌سنجد و method ناشناخته را با
  «unknown cipher method» رد می‌کند. مجموعهٔ پذیرفته‌شده: `aes-128-gcm`،
  `aes-256-gcm`، `chacha20-poly1305` (و `chacha20-ietf-poly1305`)،
  `xchacha20-poly1305` (و `xchacha20-ietf-poly1305`) و aliasهای underscore
  `aead_*`؛ SS2022: `2022-blake3-aes-128-gcm`، `2022-blake3-aes-256-gcm`،
  `2022-blake3-chacha20-poly1305` (`proxy/shadowsocks_2022/cipher.go`). password
  خالی رد می‌شود. هیچ plugin در builder نیست.
- **VMess client:** `infra/conf/vmess.go` یک `vnext` با یک receiver و یک user
  می‌پذیرد؛ `VMessAccount` فقط `id`، `security` و `experiments` دارد و **فیلد
  `alterId` ندارد** (نه در struct و نه در `Build`). `security` فقط
  `aes-128-gcm`، `chacha20-poly1305` و `auto` را می‌شناسد و هر مقدار دیگر را
  بی‌صدا به `AUTO` نگاشت می‌کند؛ به همین دلیل import باید `none`/ناشناخته را
  خودش رد کند. `uuid.ParseString` برای `id` اعمال می‌شود.
- **پیامد تصمیم:** `alterId != 0` قابل honor نیست و باید رد شود؛ cipher `none`
  هم اگر به builder برسد به AUTO تبدیل می‌شود، پس هر دو در import با reason
  مستقل رد می‌شوند.
- **کلید SS2022:** `proxy/shadowsocks_2022/kdf.go` (`ParseKey`/`ParsePSKList`)
  و `NewClient` هر بخش `:`-جدا‌شده را با `base64.StdEncoding` یا raw و طول دقیق
  ۱۶/۳۲ بایت می‌سنجند و chacha را فقط تک‌key می‌پذیرند؛ این بررسی در ساخت
  handler است، نه در `LoadJSONConfig`. به همین دلیل import و engine همین قاعده
  را mirror می‌کنند؛ مقایسهٔ ۲۲ حالت با `core.New` واقعی در بازبینی R32 انجام شد.
- **وضعیت اجرا (۲۰۲۶-۱۲-۰۲):** cell پذیرش loopback `TestShadowsocksVMessPeers`
  برای SS (AEAD) و VMess یک CONNECT واقعی تا مقصد loopback و ۱ درخواست مقصد را
  PASS کرد؛ SS2022 فقط تا config load/`core.New`/Start اثبات شده و handshake
  واقعی آن آزمون نشده است. خروجی عمومی/provider واقعی آزموده نشد.

## شواهد UDP Shadowsocks/VMess (۲۰۲۶-۱۲-۰۶، R43-2)

- **Shadowsocks:** در `proxy/shadowsocks/client.go` (`Process`) وقتی
  `destination.Network == UDP` است، `dest.Network = UDP` می‌شود و کلاینت
  `dialer.Dial` را روی همان network انجام می‌دهد؛ سپس `UDPWriter`/`UDPReader`
  هر بسته را جداگانه با AEAD می‌فرستند/می‌خوانند. `streamSettings` و TLS در این
  مسیر دخالت ندارند و سرور باید UDP را روی همان پورت bind کند
  (`proxy/shadowsocks/server.go` فقط وقتی `Network_UDP` در `Network()` باشد
  `handleUDPPayload` را اجرا می‌کند). پس موفقیت TCP شاهد UDP نیست و نبود UDP
  سمت سرور به timeout/ICMP مبهم می‌رسد، نه refusal قابل‌کش.
- **VMess:** در `proxy/vmess/outbound/outbound.go` فرمان از `target.Network`
  انتخاب می‌شود؛ برای UDP، `RequestCommandUDP` است و اگر `cone` (پیش‌فرض روشن)
  و پورت ۵۳/۴۴۳ نباشد به `RequestCommandMux` + `v1.mux.cool:666` و
  `xudp.NewPacketWriter/Reader` تبدیل می‌شود. برای ۵۳/۴۴۳ فرمان UDP ساده
  می‌ماند. `h.cone` از `ctx.Value("cone")` می‌آید (`core/xray.go`) و به
  `mux` عمومی یا `xudpConcurrency` وابسته نیست؛ config فعلی محصول هیچ‌کدام را
  نمی‌فرستد و نیازی به تغییر `config.go` نبود.
- **وضعیت اجرا (۲۰۲۶-۱۲-۰۶):** `TestUDPShadowsocksVMessMatrix` با هستهٔ pin‌شده
  روی loopback IPv4/IPv6 و payloadهای ۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6) برای SS
  `aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/`xchacha20-poly1305` و VMess
  `auto`/`aes-128-gcm`/`chacha20-poly1305` (مقصد غیر53/443) datagram
  برگشتی گرفت؛ over-cap ۱۴۷۳/۱۴۵۳ با `blocked_payload` drop شد. فرمان UDP سادهٔ
  VMess برای 53/443 فقط source-inferred است (مقصد ممتاز bind نشد). SS2022 در این
  اجرا نبود و source-inferred می‌ماند. `TestSSVMessUDPThroughPinnedCore` هم
  مسیر محصول (SOCKS/engine) را با SS/VMess، health/ranking/rerank بدون تغییر و
  canary D21 PASS کرد. هیچ exit عمومی در این task استفاده نشد. **یادداشت وضعیت
  ۲۰۲۶-۱۲-۰۶:** R43-1b با `v1.23.0` روی **مسیر SOCKS5 UDP ASSOCIATE** فقط یک
  exit SS AEAD (`raw`/`aes-256-gcm`: STUN/NTP/QUIC) و NTP یک exit VMess
  (`raw+tls`) را carried کرد؛ **مسیر TUN تا exit واقعی** و بقیهٔ پروتکل‌ها/
  transportها، IPv6، SS2022، hysteria2 و SOCKS5-exit همچنان unproven‌اند (J-5
  ۰/۱۰ معتبر و پیش از `6c03aad`؛ نمونهٔ R43-1 به‌دلیل drop پاسخ‌های pool باطل
  شد).

## شواهد XHTTP/XUDP/H3 برای UDP (۲۰۲۶-۱۲-۰۷، R43-3)

این snapshot ترکیبی از **سورس‌خوانی هستهٔ pin‌شده** و **اجرای loopback** است؛
هیچ exit عمومی، TUN، سرویس نصب‌شده/کاربر یا تغییر env استفاده نشد. سلول
محصول یک نمونهٔ ایزولهٔ `routelatch run --headless` با HOME/data-dir موقت بود،
نه سرویس سیستم. revision هستهٔ pin‌شده
`v1.260327.1-0.20261109052709-676eaf66f8f0` است.

- **VLESS:** در `proxy/vless/outbound/outbound.go` فرمان UDP برای غیر53/443 (با
  `cone`) به `RequestCommandMux` روی `v1.mux.cool:666` تبدیل و با
  `xudp.NewPacketWriter/Reader` روی stream بسته‌بندی می‌شود؛ 53/443 فرمان UDP
  ساده می‌ماند. این مسیر به `mux` عمومی یا `xudpConcurrency` وابسته نیست و
  config محصول هیچ‌کدام را نمی‌سازد.
- **Trojan:** در `proxy/trojan/client.go` هر datagram با `PacketWriter` روی همان
  تونل TLS/stream فرستاده می‌شود؛ XHTTP فقط stream را تأمین می‌کند و packetization
  تغییر نمی‌کند.
- **XHTTP mode:** در `transport/internet/splithttp/dialer.go` مقدار خالی/`auto`
  برای H1/H2/H3 TLS به `packet-up` و برای REALITY به `stream-one` (یا
  `stream-up` با `downloadSettings`) تبدیل می‌شود؛ `packet-up`/`stream-up`/
  `stream-one` صریح هم پذیرفته می‌شوند. `downloadSettings` در allow-list محصول
  نیست و config تولیدی آن را ندارد.
- **H3:** `decideHTTPVersion` فقط وقتی `"3"` می‌دهد که ALPN دقیقاً یک عضو `h3`
  باشد؛ سرور `ListenXH` هم فقط با `len(NextProtos)==1 && NextProtos[0]=="h3"`
  مسیر QUIC را باز می‌کند. مسیر H3 از `gotls.Config` استفاده می‌کند، پس
  `fp`/uTLS روی آن اعمال نمی‌شود؛ pin گواهی و نام معتبر همچنان اعمال می‌شوند.
- **اجرای engine (loopback):** `TestUDPXHTTPTransportMatrix` در
  `internal/engine/udp_xhttp_test.go` با هستهٔ pin‌شده و UDP echo، VLESS/Trojan،
  H2/TLS (هر سه mode)، REALITY/H2 (stream-one/stream-up) و H3/QUIC با ALPN
  `["h3"]` (هر سه mode)، IPv4/IPv6 و payloadهای ۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6)
  datagram برگشتی گرفت؛ over-cap ۱۴۷۳/۱۴۵۳ با `blocked_payload` drop شد.
- **اجرای محصول (loopback):** `TestXHTTPUDPThroughPinnedCore` در
  `internal/acceptance/r43_3_udp_test.go` با باینری واقعی مسیر XHTTP را برای
  VLESS/Trojan و H2/H3/REALITY روی IPv4 با payload ۱۴۰۰ و مقصد domain با echo،
  TCP health/EWMA/selection و `pool rerank` بدون تغییر و canary D21 در
  status/log/state PASS کرد؛ IPv6 و بقیهٔ payload capها فقط در ماتریس engine
  اجرا شدند.
- **config:** `TestXHTTPOutboundHasNoMuxOrXUDP` پین می‌کند که document تولیدی
  `mux`، `xudpConcurrency`، `xudpProxyUDP443` و `downloadSettings` ندارد و ALPN
  H3 دقیقاً `["h3"]` است؛ REALITY هیچ `tlsSettings`/ALPN ندارد.
- **محدودیت:** این شاهدها فقط loopback/local هستند. provider/exit واقعی،
  رفتار سرور XHTTP/H3، NAT/filter و IPv6 از exit واقعی با این snapshot اثبات
  نمی‌شوند. VMess XHTTP همچنان در import/engine رد می‌شود و mux عمومی باز نشده
  است. `fp`/uTLS برای H3 ادعا نمی‌شود (Go TLS). XHTTP بدون TLS (H1) اجرا
  نشد. ترکیب flow Vision با XHTTP هم اجرا/ادعا نشد و به‌صورت gap ثابت UDP
  (`blocked_capability`) نگه داشته می‌شود، هرچند import/config آن را برای TCP
  می‌پذیرد. ALPN دقیق `["h3"]` قاعدهٔ هسته/config است، نه validation محصول؛
  رکورد XHTTP با ALPN چندعضوی H2 را انتخاب می‌کند و H3-proven نیست. رفتار
  HOL/MTU/latency روی H3 اندازه‌گیری نشد. انتخاب H3 برای TCP از قبل با ALPN
  رکورد فعال بود و این snapshot آن را تغییر نداد؛ TCP-over-H3 فقط در سلول
  acceptance محصول (loopback) عبور کرد، نه روی exit واقعی.

## شواهد پوشش UDP/QUIC در مرورگر و transportها (۲۰۲۶-۱۲-۰۴، R43)

این snapshot فقط **مستند/سورس‌خوانی** است؛ هیچ مرورگر، exit عمومی یا سرور واقعی
اجرا نشد. revision محصول `v1.21.0` و revision هستهٔ pin‌شده
`v1.260327.1-0.20261109052709-676eaf66f8f0` است.

- **Chromium:** مستند رسمی proxy در شاخهٔ `main` (بازیابی ۲۰۲۶-۱۲-۰۴) می‌گوید
  «In Chrome SOCKSv5 is only used to proxy TCP-based URL requests. It cannot be
  used to relay UDP traffic.» و فهرست schemeهای پشتیبانی‌شده همان
  `DIRECT`/`HTTP`/`HTTPS`/`SOCKSv4`/`SOCKSv5` است؛ QUIC proxy در این سند نیست
  (در tag قدیمی `127.0.6515.1` یک بخش آزمایشی داشت که ارسال
  `https://`/`wss://` از آن به‌طور پیش‌فرض disabled بود). منبع:
  `https://chromium.googlesource.com/chromium/src/+/main/net/docs/proxy.md`
  (بخش SOCKSv5 proxy scheme). رفتار باید برای نسخهٔ Chromium هدف دوباره
  سنجیده شود.
- **Firefox:** مستند Necko می‌گوید CONNECT-UDP فقط روی HTTP/3 پیاده شده و
  «Support over HTTP/2 or HTTP/1.1 is not implemented.»؛ در fallback به
  H2/H1 تونل UDP غیرفعال می‌شود. منبع:
  `https://firefox-source-docs.mozilla.org/networking/http/connect_udp.html`
  (بخش Connection Establishment و Fallback). این یک مسیر **ممکن** برای QUIC
  مرورگر است، اما فقط در Firefox و با یک proxy از نوع HTTPS/H3؛ با تنظیمات
  HTTP/SOCKS دسکتاپ فعلی معنا ندارد. اینکه Firefox ترافیک QUIC عمومی را
  واقعاً از این مسیر عبور می‌دهد باید در R43-9 با اجرای واقعی تأیید شود، نه از
  این سند.
- **Xray transport:** مستند transport می‌گوید SOCKS و Shadowsocks outbound
  UDP را به‌صورت packet جداگانه می‌فرستند و streamSettings روی آن اثر ندارد؛
  در حالی که VLESS/VMess از multiplex/XUDP پشتیبانی می‌کنند. منبع:
  `https://xtls.github.io/en/config/transport.html` (جدول
  Inbound/Outbound Protocols and Transport Methods، footnote 1). نوشتهٔ
  XHTTP نیز تصریح می‌کند با XHTTP نباید mux.cool فعال شود و سرورهای جدید فقط
  pure XUDP را می‌پذیرند:
  `https://github.com/XTLS/Xray-core/discussions/4113` (بخش XMUX).
- **سورس هستهٔ pin‌شده:** مسیر UDP در Shadowsocks در
  `proxy/shadowsocks/client.go` (خطوط ~۱۵۶–۱۸۱) با `UDPWriter`/`UDPReader`
  مستقل از stream است؛ VMess و VLESS در
  `proxy/vmess/outbound/outbound.go` و `proxy/vless/outbound/outbound.go` از
  `common/xudp` استفاده می‌کنند؛ `infra/conf/xray.go` فیلدهای
  `xudpConcurrency`/`xudpProxyUDP443` را در `MuxConfig` می‌پذیرد. این‌ها
  source-inferred هستند و قابلیت واقعی سرور/provider را اثبات نمی‌کنند.
- **RFC 9298:** CONNECT-UDP استاندارد پروکسی UDP در HTTP است
  (`https://www.rfc-editor.org/info/rfc9298/`)؛ پشتیبانی کلاینت‌ها نامتوازن
  است و به همین دلیل R43-9 فقط یک امکان‌سنجی محدود است.

**محدودیت‌ها:** مستندات Xray ممکن است جلوتر از هستهٔ pin‌شده باشند؛ فقط
revision pin‌شده برای تصمیم معتبر است. رفتار providerهای واقعی (فیلتر UDP،
NAT و full-cone) با این شواهد قابل‌اثبات نیست و به یک نمونهٔ تازه/R43-5 نیاز
دارد. نتیجهٔ
`0/10` در R16-J-5 با این snapshot بازتفسیر نمی‌شود.

## شواهد ناسازگاری NO_PROXY با httpx (۲۰۲۶-۱۲-۰۴، پیگیری D64)

این snapshot یک **اجرای کنترل‌شدهٔ محلی** است: سه venv تازه روی همین workstation
(Python 3.14) با `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` روی یک listener لوپ‌بک و
`NO_PROXY` شامل entryهای زیر. هیچ سرویس، مقصد عمومی یا env واقعی سیستم تغییر نکرد.

- **شکست:** httpx 0.27.2، 0.28.1 و 0.29.0 (آخرین نسخه در ۲۰۲۶-۱۱-۲۶) هنگام
  ساخت `httpx.Client()` برای هر IPv6 CIDR، از جمله `fe80::/10`، `fc00::/7`،
  `2001:db8::/32` و `::1/128`، `httpx.InvalidURL: Invalid port: ':'` می‌دهند
  (متن پورت برای prefixهای دیگر فرق می‌کند). مسیر: `get_environment_proxies`
  entry را به `all://[...]` تبدیل می‌کند، `/` بخش authority را می‌شکند و `[`
  بی‌جفت منجر به port نامعتبر می‌شود. upstream: `encode/httpx#3221` (open) و
  `encode/httpx#3741` (PR، باز).
- **سالم:** `::1` (بدون `/`)، IPv6 تکی مثل `2001:db8::1`، IPv4 CIDR
  (`127.0.0.0/8`، `198.51.100.0/24`)، hostname/`.localhost` و کل فهرست ثابت
  جدید RouteLatch؛ `httpx.Client()` در هر سه نسخه ساخته شد.
- **کلاینت‌های دیگر:** `requests` 2.34.2 بدون خطا (و IPv6 CIDR را bypass نمی‌کند)؛
  curl 8.18.0 هم بدون خطا فهرست را می‌پذیرد. ادعای «همهٔ کلاینت‌ها» اثبات نشد و
  در متن‌ها فقط httpx نام برده می‌شود.
- **محدودیت:** فقط Python 3.14 و این سه نسخهٔ httpx آزموده شدند؛ patchهای
  0.27.0/0.28.0 و کلاینت‌های دیگر آزمون نشدند. شاهد معتبر همین snapshot است و
  رفتار نسخه‌های آینده باید دوباره سنجیده شود.

## امکان‌سنجی CONNECT-UDP/MASQUE برای QUIC مرورگر (۲۰۲۶-۱۲-۰۶، R43-9)

این snapshot فقط **مستند/سورس‌خوانی** است. هیچ مرورگر، listener، سرور، probe
شبکه، نصب یا تغییر سرویس/TUN/DNS/proxy اجرا نشد. مبنای محصول HEAD `77ebb76`
است و هیچ رفتار یا artifactی تغییر نکرد.

### نسخه‌ها و revisionها

- **Chromium:** شاخهٔ `main` در commit `4bc2d359dd3392bbd01414ed430519154cce89ec`
  (۲۰۲۶-۱۲-۰۶)؛ Stable همان روز `158.0.8127.107` (ChromiumDash). منبع اصلی:
  `https://chromium.googlesource.com/chromium/src/+/main/net/docs/proxy.md`.
- **Firefox:** شاخهٔ `main` در commit `3e9b55ee9bf86e8de3b35bab1770b9474f9cf6dc`
  (۲۰۲۶-۱۲-۰۶)؛ release فعلی `161.0.1` (۲۰۲۶-۱۲-۰۴)، devel `162.0b5`،
  ESR `153.8.0esr` از `https://product-details.mozilla.org/1.0/firefox_versions.json`.
  اسناد Necko: `https://firefox-source-docs.mozilla.org/networking/http/connect_udp.html`.
- **Xray pin‌شده:** `v1.260327.1-0.20261109052709-676eaf66f8f0`
  (commit `676eaf66f8f0`، پس از `v26.11.9`) از `go.mod` همین repo؛ سورس
  `proxy/masque/*`، `transport/internet/masque/*` و `infra/conf/masque.go`.
  مستند inbound: `https://xtls.github.io/en/config/inbounds/masque.html`.
- **sing-box pin‌شده:** `v1.14.4` (commit `c005f353…`، انتشار رسمی
  `2026-10-24T01:04:25Z`)؛ `1.15.0-alpha.7` در `2026-09-22T12:15:00Z`.
  اسناد: `https://sing-box.sagernet.org/changelog/`،
  `https://sing-box.sagernet.org/configuration/inbound/http/`،
  `https://sing-box.sagernet.org/configuration/outbound/http/` و
  `https://sing-box.sagernet.org/configuration/endpoint/masque-client/`.
- **استانداردها:** RFC 9298 (CONNECT-UDP) `https://www.rfc-editor.org/info/rfc9298/`
  و RFC 9484 (CONNECT-IP) `https://www.rfc-editor.org/info/rfc9484/`.
- **پیوندهای مستقیم کلیدی:** [MDN ProxyInfo](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/proxy/ProxyInfo)،
  [nsIProtocolProxyService.idl@3e9b55e](https://github.com/mozilla-firefox/firefox/blob/3e9b55ee9bf86e8de3b35bab1770b9474f9cf6dc/netwerk/base/nsIProtocolProxyService.idl)،
  [Http3Session.cpp@3e9b55e](https://github.com/mozilla-firefox/firefox/blob/3e9b55ee9bf86e8de3b35bab1770b9474f9cf6dc/netwerk/protocol/http/Http3Session.cpp)،
  [StaticPrefList.yaml@3e9b55e](https://github.com/mozilla-firefox/firefox/blob/3e9b55ee9bf86e8de3b35bab1770b9474f9cf6dc/modules/libpref/init/StaticPrefList.yaml)،
  [Xray masque server@676eaf6](https://github.com/XTLS/Xray-core/blob/676eaf66f8f0/proxy/masque/server.go)،
  [Bug 1978893](https://bugzilla.mozilla.org/show_bug.cgi?id=1978893)،
  [Bug 1985341](https://bugzilla.mozilla.org/show_bug.cgi?id=1985341)،
  [Bug 2006660](https://bugzilla.mozilla.org/show_bug.cgi?id=2006660)،
  [Bug 2005211](https://bugzilla.mozilla.org/show_bug.cgi?id=2005211)،
  [Bug 378637](https://bugzilla.mozilla.org/show_bug.cgi?id=378637)،
  [SUMO cert errors](https://support.mozilla.org/en-US/kb/error-codes-secure-websites).

### مرورگرها

- **Chromium/Chrome/Edge:** فهرست رسمی schemeها فقط
  `DIRECT`/`HTTP`/`HTTPS`/`SOCKSv4`/`SOCKSv5` است. سند می‌گوید HTTPS proxy
  «may negotiate HTTP/2 (but not QUIC)» و «In Chrome SOCKSv5 is only used to
  proxy TCP-based URL requests. It cannot be used to relay UDP traffic.» پس
  QUIC/MASQUE proxy قابل‌تنظیم وجود ندارد؛ پیکربندی با flag/PAC/policy/extension
  همان schemeها را می‌دهد. (مستند، نه اجرا.)
- **Firefox:** سند Necko صریح است: «Firefox only supports CONNECT-UDP over
  HTTP/3. Support over HTTP/2 or HTTP/1.1 is not implemented.» در fallback
  بیرونی به H2/H1، H3 برای inner connection خاموش و تونل به HTTP CONNECT
  معمولی (TCP) برمی‌گردد؛ پس UDP تونل نمی‌شود. پیاده‌سازی در Firefox 145
  (۲۰۲۵-۱۱-۱۱) land شد (Bug 1978803/1986006/1835615) و نوع proxy `masque`
  با `masqueTemplate` از Firefox 146 مستند شده است (MDN؛ `nsIProxyInfo.idl`).
  مسیر کاربردیِ مستند، WebExtension `proxy.onRequest`/`ProxyInfo` است
  (`toolkit/components/extensions/ProxyChannelFilter.sys.mjs` فقط از همین
  مسیر `newMASQUEProxyInfo` می‌سازد)؛ `nsIProtocolProxyService.idl` می‌گوید
  «MASQUE support in Firefox is still experimental» (Bug 1978893). در
  سورس بررسی‌شده مسیر Settings/سیستم‌wide/profile-agnostic برای `masque`
  پیدا نشد. `username`/`password` برای `masque` ممنوع است (MDN).
- **سایر:** Edge همان Chromium است. Safari/Apple مسیر MASQUE را در
  Network.framework/WebKit و به‌صورت app/OS-level (MDM یا `NERelayManager`)
  دارد، نه به‌عنوان یک proxy عمومی قابل‌تنظیم کاربر برای این listener
  (Apple WWDC23، `https://developer.apple.com/videos/play/wwdc2023/10002/`).
  سیستم‌اپ‌ها مسیر CONNECT-UDP ندارند.
- **باقی‌ماندهٔ Firefox:** حتی در خود Firefox، MASQUE برای origin HTTP/3
  کامل نیست: Bug 2005211 (باز، ASSIGNED؛ 2001701 duplicate آن) نشان می‌دهد
  Firefox در MASQUE به HTTPS DNS records سیستم/DoH دسترسی ندارد، proxy
  خودش DNS را انجام می‌دهد و origin H3 در تلاش اول ممکن است H2 بماند.

### موتورهای pin‌شده

- **Xray:** `proxy/masque/client.go` و `server.go` و
  `transport/internet/masque/connectip/*` فقط **CONNECT-IP** هستند:
  `requestProtocol = "connect-ip"`، مسیر پیش‌فرض
  `/.well-known/masque/ip/*/*/`، تخصیص آدرس از `address`، و Basic auth
  اجباری (`users` خالی یعنی رد همه). سند inbound هم «A MASQUE CONNECT-IP
  (RFC 9484) server» می‌گوید. در کل سورس pin‌شده رشتهٔ `connect-udp` پیدا
  نشد. این با `masque` Firefox که RFC 9298 `connect-udp` با URI template
  می‌فرستد interoperable نیست؛ auth اجباری Xray هم با مدل D14 نمی‌خواند
  (هرچند Firefox می‌تواند `proxyAuthorizationHeader` بفرستد).
- **sing-box:** `v1.14.4` (pin فعلی sidecar) پیش از MASQUE و HTTP/3 است.
  changelog می‌گوید `1.15.0-alpha.7` «Add MASQUE client and server support»
  و «Add HTTP/2, HTTP/3 and UDP support for HTTP proxy» را آورد؛ اسناد
  masque-client/server و `version` در HTTP inbound/outbound هم «Since
  sing-box 1.15.0» هستند. `1.15.0-alpha.17` آخرین alpha در ۲۰۲۶-۱۲-۰۶ است
  و stable 1.15 وجود ندارد. پس pin فعلی نمی‌تواند endpoint CONNECT-UDP
  بسازد؛ upgrade به alpha یک dependency جدید و خارج از pin است.
- **مجوز/اندازه:** sing-box یک executable جدا و **GPL-3.0** است
  (`packaging/README.md`؛ LICENSE upstream)؛ archive رسمی amd64
  `31,710,753` بایت و arm64 `29,140,599` بایت، و باینری استخراج‌شدهٔ محلی
  amd64/arm64 به‌ترتیب ۷۸/۷۳ MB. Xray در باینری لینک است (**MPL-2.0**،
  به‌همراه `connectip` با MIT) و process جدا اضافه نمی‌کند؛ ولی قابلیت
  CONNECT-UDP را ندارد. هزینهٔ یک listener جدید (QUIC stack، cert، حالت
  connection/stream) اندازه‌گیری نشد.

### اعتماد گواهی loopback

- H3 به TLS نیاز دارد. گواهی self-signed یا CA محلی برای `127.0.0.1` یک
  **root غیر built-in** است. در Firefox، `Http3Session::Authenticated`
  (فایل `netwerk/protocol/http/Http3Session.cpp`، حدود خطوط ۳۰۳۱–۳۰۵۹)
  وقتی `network.http.http3.disable_when_third_party_roots_found` روشن باشد
  و `!mSocketControl->IsBuiltCertChainRootBuiltInRoot()` باشد، H3 را
  غیرفعال و transaction را می‌بندد. این pref پیش‌فرض `true` است
  (`modules/libpref/init/StaticPrefList.yaml`). بررسی روی H3 session مشترک
  است و در revision بررسی‌شده شرط «origin در برابر proxy» ندارد؛ بنابراین
  **source-inferred** اما مستقیم: گواهی محلی همان چیزی است که CONNECT-UDP
  را از کار می‌اندازد.
- Bug 1985341 (Firefox 142) همین را برای origin تأیید می‌کند: با CA سفارشی
  H3 بالا نمی‌آید تا `disable_when_third_party_roots_found=false` شود؛
  Mozilla می‌گوید rootهای user-imported هم third-party حساب می‌شوند و
  `security.enterprise_roots.enabled` پیش‌فرض `true` است. Bug 2006660
  در زمان بررسی می‌گفت enterprise policy برای این pref وجود ندارد
  (open، priority P5).
- راه‌های trust: import CA/root (نقض D18؛ در Firefox هم per-profile و
  قابل‌حذف است ولی یک trust anchor است)؛ یا per-host exception. SUMO
  می‌گوید «Firefox does not allow permanent certificate exceptions for most
  sites» و برای LAN نصب cert معتبر/trusted را پیشنهاد می‌کند؛ برای HTTPS
  proxy، روش تاریخی TOFU این بود که proxy را خاموش کنید، آدرس خود proxy
  (همان host/port) را در نوار آدرس باز کنید و exception ذخیره کنید
  (Bug 378637 comment 65؛ قدیمی و برای H3 آزمون‌نشده). حتی اگر exception
  برای TLS کار کند، بررسی root غیر built-in بالا در H3 باقی می‌ماند.
- Chromium هم برای QUIC گواهی default-CA می‌خواهد و custom CA را با
  `--ignore-certificate-errors-spki-list` (per-SPKI، نه CA) می‌پذیرد؛ ولی
  Chromium اصلاً MASQUE proxy قابل‌تنظیم ندارد. (سند Chromium؛ برای مقایسه.)

### امنیت/عملیات و پوشش

- **مدل D14:** listener لوپ‌بک بدون auth با مدل فعلی HTTP/SOCKS سازگار است،
  ولی UDP/QUIC peer credential ندارد؛ هر process/کاربر محلی می‌تواند از آن
  به‌عنوان open UDP relay استفاده کند. سطح حملهٔ جدید: QUIC handshake،
  HTTP/3 و capsule parser، state/stream/connection، cert/key lifecycle.
  سقف connection/stream/flow و timeout باید کران‌دار باشد.
- **D21:** مسیر CONNECT-UDP شامل target host/port است
  (`/.well-known/masque/udp/{target_host}/{target_port}/`). هر listener
  باید access log را کامل حذف کند و مقصد را در error/state ننویسد. Xray
  MASQUE server در سورس `outbound connection to <destination>` log می‌کند؛
  استفادهٔ مستقیم از آن با D21 سازگار نیست. sing-box runtime فعلی log را
  discard می‌کند، ولی این یک listener جدید است.
- **بدون fallback بی‌صدا:** fallback در Firefox (H3→H2/H1) داخل مرورگر است
  و RouteLatch نمی‌تواند آن را fail-closed کند؛ سند فقط می‌گوید inner
  connection به HTTP CONNECT معمولی می‌رود، نه اینکه UDP مستقیم می‌شود.
  رفتار دقیق UDP پس از fallback مستند/آزمون‌نشده است. اگر listener یا cert
  از کار بیفتد، پوشش QUIC از دید RouteLatch بی‌صدا از دست می‌رود.
- **DNS:** Firefox در MASQUE خودش DNS نمی‌کند و proxy را resolve می‌کند
  (Bug 2001701 comment 3)، ولی HTTPS RR/DoH را از دست می‌دهد. R16-I-1
  (DNS-through-pool) همچنان جدا و شروع‌نشده است؛ این listener هیچ ادعای
  DNS ندارد و سیستم DNS را تغییر نمی‌دهد.
- **هم‌زیستی:** یک پورت UDP جدید روی loopback، بدون تغییر firewall/DNS؛
  با HTTP/SOCKS فعلی تعارضی ندارد اگر پورت جدا باشد. هزینهٔ نگه‌داری
  (engine جدید/alpha، cert، extension Firefox، تست نسخه‌ها، بازبینی امنیتی)
  برای پوشش فقط-Firefox توجیه ندارد.
- **TUN:** TUN موجود (D29) تنها مسیر ضبط سیستم‌wide برای همهٔ برنامه‌ها و
  TCP/UDP است، ولی این پوشش فقط مسیر capture را می‌گوید: حمل UDP تا یک
  خروجی واقعی از مسیر TUN اثبات‌نشده است (J-5: 0/10 معتبر؛ نمونهٔ R43-1 به‌دلیل
  drop پاسخ‌های pool باطل شد؛ R43-1b روی **مسیر SOCKS5** بود، نه TUN؛ شاهد
  مثبت محدود SOCKS5 در بالا). یک listener
  MASQUE فقط Firefox را (آن هم با extension و trust دستی) پوشش می‌دهد و
  معیار D42 «پوشش حداکثری» را برآورده نمی‌کند.

### تفکیک اثبات

- **مستند/سورس‌خوانی‌شده:** فهرست schemeهای Chromium؛ H3-only بودن
  CONNECT-UDP در Firefox و رفتار fallback؛ وجود نوع `masque` و
  `masqueTemplate` در WebExtension API؛ «still experimental» در
  `nsIProtocolProxyService.idl`؛ CONNECT-IP-only بودن Xray pin‌شده؛
  نبود MASQUE/HTTP3 در sing-box 1.14.4 و وجود آن از 1.15.0-alpha.7؛
  مجوز/اندازه؛ pref پیش‌فرض `disable_when_third_party_roots_found` و
  code path غیرفعال‌کردن H3.
- **استنباط سورس:** اعمال همان بررسی root غیر built-in بر outer/proxy H3
  (کد شرط origin/proxy ندارد)؛ اینکه per-host exception هم root غیر
  built-in باقی می‌ماند؛ نبود مسیر Settings برای `masque` در فایل‌های
  بررسی‌شده؛ Safari مسیر عمومی متناظر ندارد.
- **اثبات‌نشده/آزمون‌نشده:** اجرای Firefox 161 با listener محلی؛ مسیر
  دقیق cert exception برای proxy H3؛ اینکه UDP پس از fallback مستقیم
  می‌شود یا TCP؛ performance؛ Windows/macOS؛ interop Xray/sing-box؛
  عبور واقعی QUIC origin از listener؛ و هر ادعای پوشش real-exit.
- **محدودیت:** docs/main ممکن است از release جلوتر باشد؛ فقط Linux/desktop
  بررسی شد؛ هیچ browser/runtime/network probe اجرا نشد؛ Xray docs ممکن
  است از pin جلوتر باشد و فقط revision pin‌شده برای تصمیم معتبر است.
  دسترسی خودکار مجدد به Bugzilla/SUMO/MDN و ویدیوی Apple در ۲۰۲۶-۱۲-۰۶
  برای برخی URLها timeout/403 داد؛ محتوای همان صفحات پیش‌تر در همین تحقیق
  خوانده شد و URLها برای بازبینی انسانی باقی مانده‌اند.

## بررسی release موتورها (۲۰۲۶-۱۲-۱۴)

این snapshot از **metadata عمومی GitHub** خوانده شد؛ هیچ assetی دانلود، اجرا،
امضا یا نصب نشد. منبع: `releases/latest` هر دو repo و فهرست ۵ release اخیر Xray.

| موتور | آخرین stable | انتشار | asset لینوکس | `digest` | امضای مستقل | مجوز |
| --- | --- | --- | --- | --- | --- | --- |
| Xray-core | `v26.11.9` | ۲۰۲۶-۱۱-۰۹ | `Xray-linux-{64,32,arm64-v8a,arm32-v7a,...}.zip` + `.dgst` | sha256 هر asset | PGP/`SHA256SUMS` در فهرست نبود | MPL-2.0 |
| sing-box | `v1.14.9` | ۲۰۲۶-۱۲-۱۱ | `sing-box-1.14.9-linux-{amd64,arm64,armv7,...}{,-glibc,-musl}.tar.gz` + بستهٔ distro | sha256 هر asset | همان | GPL-3.0-or-later |

- **digest و امضا:** API برای هر asset یک `digest` از نوع `sha256:` می‌دهد؛
  `.dgst` ایکس‌ری چند hash است، نه امضا. هیچ `.asc`/`SHA256SUMS`/کلید PGP در
  release دیده نشد؛ اعتماد به HTTPS و digest API محدود است و digest باید pin شود.
- **mutability:** releaseهای GitHub پس از انتشار قابل ویرایش‌اند و asset می‌تواند
  بدون تغییر tag جایگزین شود. tagهای Xray تقویمی‌اند: `v26.11.9`، `v26.10.31`،
  `v26.10.21`، `v26.9.30` (سال.ماه.patch). پس pin بر tag کافی نیست.
- **variantهای سینگ‌باکس:** وجود `-glibc`/`-musl` یعنی انتخاب فایل نباید فقط از
  نام معماری بیاید؛ تفاوت CGO/naive باید از release notes همان tag تأیید شود.
- **نرخ API:** بدون auth سقف ۶۰ درخواست در ساعت دیده شد (header
  `x-ratelimit-limit: 60`). پاسخ `releases/latest` یک object است (سینگ‌باکس
  ۱۶۸ asset) و لیست ۱۰۰ release به‌مراتب بزرگ‌تر؛ ابزار باید فقط tag/asset لازم
  را بخواند و cache کند. اندازهٔ بایتی دقیق اندازه‌گیری نشد.
- **مجوز:** Xray در باینری لینک است (MPL-2.0) و سینگ‌باکس executable جداست
  (GPL-3.0-or-later). process جدا طبق تفسیر رایج GPL را به کد RouteLatch
  سرریز نمی‌کند، اما توزیع باینری تعهد source/notice دارد؛ «runtime download»
  در برابر «bundling» یک انتخاب حقوقی است که audit نهایی تأیید کند.

## امکان‌سنجی موتور Xray خارجی (۲۰۲۶-۱۲-۱۴)

فقط سورس/config خوانده شد؛ هیچ engine، listener، TUN یا exit واقعی اجرا نشد.

- **reuse outbound JSON:** outbound تولیدی اپ برای هر node می‌تواند مستقیم در
  config خارجی بیاید، به شرط حفظ فیلدهای opaque (transport/extra) و اعتبارسنجی
  پیش از ساخت engine؛ builder جای sandbox نیست.
- **یک inbound SOCKS با auth به‌ازای هر exit:** هر exit یک inbound لوپ‌بک با
  پورت و username/password جدا می‌گیرد و اپ با انتخاب پورت، exit را تعیین می‌کند.
  auth مانع processهای محلی دیگر می‌شود، ولی روی loopback مرز امنیتی واقعی نیست.
- **routing و fail-closed:** همهٔ ruleها در config تولیدی اپ می‌آیند و default
  باید block/blackhole باشد؛ هیچ fallback مستقیم بی‌صدا مجاز نیست. اگر rule گم
  شود، ترافیک approved نباید direct شود.
- **TUN/loop:** TUN در همان process، بستهٔ خود engine به exit را هم می‌گیرد و
  loop می‌سازد. bypass با bind به interface فیزیکی ممکن است، ولی controller
  سراسری process است و اثرش دائمی می‌ماند. تصمیم: TUN و UDP در نسخهٔ اول
  **خاموش**؛ TUN فقط پس از اجرای کنترل‌شده.
- **یک process برای همهٔ exitها:** یک core/config به‌جای process به‌ازای exit،
  از تداخل process-global و چند برابر شدن منابع جلوگیری می‌کند؛ ولی بستن یک
  exit بدون frontend/بالانسر ممکن است restart کل را بطلبد (E05).
- **کلاس اثبات:** موفقیت CONNECT به SOCKS لوپ‌بک یا echo محلی فقط hop محلی را
  ثابت می‌کند، نه exit را. تأیید exit باید از مشاهدهٔ آدرس/پاسخ سمت exit بیاید؛
  تا آن زمان «اتصال برقرار شد» اثبات مسیر نیست.

## MAC randomization در NetworkManager (۲۰۲۶-۱۲-۱۴)

- **per-connection:** `cloned-mac-address` روی `802-3-ethernet` و
  `802-11-wireless` است و روی D-Bus `assigned-mac-address`. مقدار می‌تواند MAC
  صریح یا `preserve`/`permanent`/`random`/`stable` باشد؛ `stable-ssid` فقط
  Wi-Fi است (man صفحهٔ nmcli 1.58.1).
- **معنا:** `random` هر اتصال MAC نو؛ `stable` hash از stable-id و کلید ماشین؛
  `stable-ssid` hash از SSID، یعنی یک MAC ثابت برای هر شبکه.
- **راه تنظیم:** `nmcli connection modify <name> wifi.cloned-mac-address stable`
  یا `ethernet.cloned-mac-address`، یا D-Bus `Update2`؛ اعمال در فعال‌سازی
  بعدی/اتصال مجدد، نه زنده.
- **polkit:** تغییر connectionهای system به
  `org.freedesktop.NetworkManager.settings.modify.system` نیاز دارد؛
  connectionهای user-owned ممکن است بدون آن کار کنند و خطا باید قابل‌تشخیص باشد.
- **اثر جانبی:** reconnect، lease جدید DHCP (IP ممکن است عوض شود)، 802.1X/EAP و
  captive portal/NAC مبتنی بر MAC ممکن است دوباره auth یا رد شوند؛
  bond/bridge/AP mode قواعد خودشان را دارند.
- **دامنه:** فقط لایهٔ ۲. IP، DNS، hostname، fingerprint TCP/TLS و محتوای
  ترافیک تغییر نمی‌کند؛ پس MAC randomization ناشناس‌سازی نیست.

## ضد انگشت‌نگاری و نشت (۲۰۲۶-۱۲-۱۴)

- **uTLS در هستهٔ pin‌شده:** `fp` خالی به `utls.HelloChrome_Auto` می‌رود.
  `unsafe` مجاز است ولی مسیر TLS استاندارد Go را انتخاب می‌کند؛ `hellogolang`
  در builderهای TLS/REALITY رد می‌شود. انتخاب باید صریح و pin‌شده باشد.
- **finalmask (TLS-hello fragmentation):** پیاده‌سازی pin‌شده اولین TLS record
  (handshake) را به چند record با طول/تأخیر تصادفی می‌شکند. این فقط مرز record
  را عوض می‌کند: middlebox می‌تواند reassemble کند، latency/MTU هزینه دارد، SNI
  را بدون ECH پنهان نمی‌کند و نتیجه برای هر مسیر/سرور یکسان نیست.
- **mux/TFO:** multiplexing و TFO شکل و timing ترافیک را تغییر می‌دهند و
  معمولاً stealth-negative هستند؛ config فعلی mux نمی‌سازد و باید همین بماند.
- **IPv6:** با TUN روشن، IPv6 هم داخل capture است؛ بدون TUN مسیر جدا و نشت
  بالقوه دارد. ادعای پوشش IPv6 فقط با TUN معنا دارد.
- **DNS:** نشت واقعی باقی‌مانده DNS plain است (D15)؛ TUN بدون سیاست DNS،
  query را از resolver سیستم می‌فرستد و DoH/DoT از pool (R16-I) باز است.
- **MAC در TUN:** TUN لایهٔ ۳ است و header اترنت ندارد؛ پس randomization در سطح
  TUN ممکن نیست و باید در لایهٔ ۲/NetworkManager بماند.

**محدودیت‌های این تحقیق:** همهٔ موارد از **خواندن metadata/source/config**
آمده‌اند: هیچ asset دانلود یا اجرا نشد، هیچ config به engine واقعی داده نشد،
هیچ TUN یا ترافیک واقعی capture نشد، و هیچ تغییر NetworkManager یا تست exit
عمومی انجام نشد. بنابراین «config-level» و «source-inferred» از
«runtime-tested» جدا است؛ ادعاهای اثربخشی ضد انگشت‌نگاری، نشت DNS/MAC و عبور از
exit تا اجرای کنترل‌شده معتبر نیستند. نسخه‌ها لحظهٔ ۲۰۲۶-۱۲-۱۴ هستند و tagهای
تقویمی/`latest` ممکن است جلوتر رفته باشند.

## تحقیق جامع DNS-through-pool (۲۰۲۶-۱۲-۱۸؛ اصلاح‌شده ۲۰۲۶-۱۲-۱۹، R16-I-1)

گزارش `spike/tun/R16-I-2-DNS-RESEARCH.md` و شاهد اجرایی اصلاح‌شده در
`spike/tun/evidence/r16i2-2026-12-19/` نوشته شد و proposal
`docs/r16-i-1-dns-through-pool.md` بر اساس آن به‌روزرسانی شد. این snapshot
جایگزین تحقیق ۲۰۲۶-۱۱-۲۷ نمی‌شود؛ آن را با شواهد تازه تکمیل و چند فرض قبلی را
اصلاح می‌کند. نسخهٔ اولیهٔ ۲۰۲۶-۱۲-۱۸ پس از بازبینی مستقل کنار گذاشته شد: شبکهٔ
Docker آن `--internal` نبود، build پین‌شده از ماژول را اثبات نمی‌کرد و ادعای
single-attempt بودن POST در HTTP/2 نادرست بود. اجرای نهایی روی bridge با
`--internal`، `resolv.conf` فقط loopback و Xray ساخته‌شده از ماژول pin‌شده انجام
شد؛ container/network/workdir پاک شدند. **هیچ کد محصول، تست محصول، DNS سیستم،
سرویس، TUN یا شبکهٔ host تغییر نکرد.** verdict: `Ready for decision`؛ تصمیم‌های
باز و implementation هنوز تأیید نشده‌اند.

- **Data path و relay:** هستهٔ pin‌شده `freedom` `redirect` را روی TCP/UDP اعمال
  می‌کند و dialهای TUN به loopback را bind نمی‌کند؛ پس DNS/53 می‌تواند زنده بین
  direct و یک relay لوپ‌بک عوض شود. `redirect` در helper فعلی در سند core ثابت
  است و routing API آن را عوض نمی‌کند؛ Xray RPCهای Add/RemoveOutbound دارد ولی
  helper فعلی استفاده نمی‌کند و این تحقیق مسیر ساده‌تر relay را انتخاب می‌کند.
  سرویس TUN باید relay کوچک loopback با outbound ثابت داشته باشد و target معتبر
  forwarder را بگیرد؛ mode و target باید در lease ذخیره شوند تا restart/adopt
  سرویس TUN پنجرهٔ DNS مستقیم نسازد. dead-route باید DNS mode را حفظ کند.
- **DoH/اعتماد/پروکسی:** DoH با POST، HTTP/2 روی TLS 1.3، A/AAAA، resolverهای
  IPv4/IPv6 و مقصدهای DNS IPv4/IPv6 از مسیر exit محلی کار کرد؛ exit فقط TLS
  ClientHello دید و direct resolver صفر query داشت. برای URL با IP literal،
  IP SAN بررسی شد، SNI ارسال نشد و wrong SAN با SERVFAIL و صفر HTTP query رد شد.
  transport اختصاصی با `Proxy:nil` باید استفاده شود: در تست env-proxy، transport
  امن با وجود `HTTP_PROXY/HTTPS_PROXY/ALL_PROXY` به decoyها دست نزد، ولی
  `ProxyFromEnvironment` باعث شد forwarder از طریق exit به decoy `CONNECT` بزند.
  redirect، media type اشتباه، HTTP 500 و timeout همگی SERVFAIL شدند.
- **Single-attempt و HTTP/2:** فرض قبلی که `isReplayable` مانع retry POST می‌شود
  فقط برای HTTP/1 است؛ transport داخلی HTTP/2 در Go 1.27 (و x/net/http2) روی
  `GOAWAY`/`REFUSED_STREAM`/conn unusable تا ۷ بار با `GetBody` دوباره تلاش
  می‌کند. prototype اکنون از `http.Transport.NewClientConn` +
  `ClientConn.RoundTrip` روی یک اتصال با body یک‌بارمصرف استفاده می‌کند؛ fixture
  `doh-goaway` نتیجهٔ SERVFAIL، یک connection و صفر direct داد
  (`07b-doh-goaway.txt`). تصمیم ۱۶ این را الزامی می‌کند.
- **Wire semantics و concurrency:** NXDOMAIN/NODATA/TC passthrough؛ پاسخ بزرگ
  UDP با EDNS 4096 به TC تبدیل و با TCP retry کامل (۶۰۸۵ بایت) دریافت شد؛ پاسخ
  ~۱۸۶۵ بایتی بالای MTU 1500 در کانتینر سالم رسید اما سقف محافظه‌کارانهٔ EDNS
  پیشنهاد می‌شود. دو query هم‌زمان با ID یکسان درست demux شدند. wrong ID/wrong
  question و `badonce` درست رفتار کردند. نکتهٔ parser: `AdditionalHeader` در
  `x/net/dns/dnsmessage` بعد از skip بخش‌های answer/authority باید خوانده شود،
  وگرنه OPT/EDNS از دست می‌رود و همه چیز به ۵۱۲ بایت truncate می‌شود. تست
  malformed/short پاسخ را assert نکرد؛ رفتار دقیق FORMERR/drop باید در قرارداد
  pin شود. ECS اضافه نمی‌شود؛ ECS ارسالی client حفظ می‌شود مگر rewrite تست‌شده
  بعداً اضافه شود. توصیهٔ تازه: **بدون cache در اولین release** (ساده‌تر برای
  fail-closed؛ cache بعدی نیازمند تست TTL/Age/RFC 2308/EDNS/cleanup است).
- **Bootstrap و DoT:** با `resolv.conf` فقط loopback، hostname resolver پیش از
  TUN در container resolve نمی‌شد؛ forwarder آن را به‌صورت SOCKS `ATYP=3` فرستاد،
  exit آن را resolve کرد و TLS با SNI/سان‌ها موفق شد (صفر direct). این فقط مسیر
  SOCKS محلی را اثبات می‌کند؛ فعال‌کردن hostname mode نیازمند بازنگری صریح D31
  است. نمونهٔ DoT با TLS-DNS، ALPN `dot`، TLS 1.3، A/AAAA و صفر direct کار کرد؛
  prototype سمت client ALPN را assert نکرد و فقط test CA مورد اعتماد را آزمود.
  DoQ در هستهٔ pin‌شده local-only است و DNS-over-TCP/plain UDP نام query را به
  exit نشان می‌دهد؛ FakeIP هم deferred است.
- **پوشش:** query معمولی به resolver خارج subnet وارد TUN شد و از DoH عبور کرد.
  شبیه‌سازی source-faithful systemd-resolved (نسخهٔ `v261`، commit
  `de9dbc37…`؛ `IP_UNICAST_IF`/`IPV6_UNICAST_IF` + `SO_BINDTOIFINDEX` قبل از
  connect و unbind با `SO_BINDTODEVICE NULL/0` بعد از آن) نشان داد: IPv4 UDP
  مستقیماً از TUN bypass شد؛ IPv6 UDP دوباره توسط TUN/DoH گرفته شد؛ TCP با
  connection reset شکست خورد (دقیقاً daemon واقعی resolved اجرا نشد). resolver
  روی subnet متصل (`172.31.77.20`) هم بدون pin از TUN bypass شد. پس پوشش resolved
  یکدست نیست و ممکن است leak مستقیم یا مسیر شکسته بدهد؛ تصمیم جدا برای D15/D29
  لازم است. `/etc/resolv.conf` (baseline فقط loopback) در همهٔ سناریوها هش یکسان
  داشت و canary scan سطوح محصولی container A صفر match داد؛ logهای fixture B فقط
  نام‌های تست محلی دارند. `autoSystemDnsToGateway` همچنان false است.
- **شکست‌ها:** exit مرده، forwarder مرده، certificate اشتباه و پاسخ‌های نامعتبر
  همه fail-closed با صفر query مستقیم بودند؛ recovery روی همان port loopback کار
  کرد. تفاوت مهم: وقتی forwarder مرده است، UDP timeout/TCP failure رخ می‌دهد نه
  SERVFAIL ساختگی؛ قرارداد باید بگوید این پنجره چه promiseای دارد (timeout + هشدار
  یا SERVFAIL relay). پنجرهٔ مستند R-25 هنگام down بودن سرویس TUN همچنان
  fail-open شناخته‌شده است، ولی restart/adopt نباید پس از آن پنجرهٔ مستقیم دیگری
  بسازد.
- **تصمیم‌های تازه:** علاوه بر بازبینی ۱۲ تصمیم قبلی، چهار موضوع اضافه شد:
  پوشش systemd-resolved (نیازمند بازنگری D15/D29 در صورت انتخاب)، hostname
  resolver/DoT/DoQ (hostname نیازمند D31 revision)، سقف پاسخ UDP + سیاست ECS، و
  transport تک‌تلاش DoH. cache از «توصیهٔ cache محدود» به «بدون cache در اولین
  release» تغییر کرد. D21 برای resolver URL به‌عنوان config صریح کاربر استثنای
  مستند دارد.
- **محدودیت‌ها:** هیچ resolver/exit عمومی، exit واقعی VLESS/Trojan/VMess/SS/
  hysteria2، systemd-resolved daemon واقعی، مسیر relay/sidecar محصول یا cache
  اجرا نشد؛ اینها گپ‌های صریح و گام‌های گیت‌شدهٔ بعدی‌اند. سورس‌های pin‌شده و
  reproduction در گزارش و پوشهٔ شاهد ثبت شده‌اند.
