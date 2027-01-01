# پلن پیاده‌سازی RouteLatch

نسخهٔ اولیهٔ پلن — ۲۰۲۶-۱۱-۱۷

**داشتن پلن به‌تنهایی مجوز پیاده‌سازی، نصب سرویس یا انتشار نیست.** محدودهٔ مجاز
هر جلسه از درخواست جاری کاربر و بخش [کارهای باز](#open-work) مشخص می‌شود؛ انتشار
یک batch واجد شرایط طبق سیاست `AGENTS.md` (مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶) مجاز است.

## نتیجه و مرز

نسخهٔ اول مطابق D01–D20 در [نیازمندی‌ها](requirements.md): بستهٔ خودکفای Linux،
Go/Xray، پروکسی TCP هدفمند، مدیریت pool و پیشنهادها، CLI/منوی ساده، استفادهٔ
اختیاری پروکسی دسکتاپ. Windows، Android، UDP و GUI milestones بعدی‌اند. TUN در
D29 (۲۰۲۶-۱۱-۲۶) به‌عنوان **پوشش** پس از v1 تعریف شده و R16 نام گرفته است؛
هیچ بخشی از آن در v1.1.0 وجود ندارد و بدون مجوز R16-A شروع نمی‌شود.

نقطهٔ شروع پلن، پروژه‌ای بدون کد، executable، dependency lock یا framework آزمون است. مسیرهای
کد در این سند **پیشنهادی** هستند؛ structure نهایی بعد از T1/T2 انتخاب می‌شود.
مدارک خارجی و سورس قدیمی در [تحقیق](research.md) با حدود پوشش آمده‌اند.

## T1 — اثبات مرز frontend و هستهٔ Xray

- **نتیجه:** نشان دهیم D05/D11/D13 و پیش‌نیاز تشخیص خطا برای A05 با API واقعی نسخهٔ pinned قابل انجام‌اند؛
  قبل از این نتیجه، ساخت اصلی adapter آماده نیست.
- **دامنهٔ پیشنهادی:** یک check محدود در مسیر اختصاصی پروژه، نه سرویس نصب‌شده؛
  ابزار Go/Xray و کتابخانه‌های نامزد HTTP/SOCKS. هیچ چارچوب آزمون جدید بی‌تصمیم
  تحمیل نشود؛ پس از انتخاب نسخهٔ Go/toolchain، روش آزمون متناسب با پروژه تثبیت شود.
- **وابستگی:** مجوز شروع اجرای check از کاربر؛ دسترسی به toolchain و دانلودهای
  عمومیِ لازم. نمونهٔ خصوصی/شبکه‌ای نیاز به مجوز جدا دارد.
- **کار:** نسخهٔ Xray/toolchain را بررسی و pin؛ تفاوت core.Dial-return و اتصال
  واقعی، tracked error، cancel، first-byte، CONNECT/SOCKS replies و teardown را
  با peerهای محلی کنترل‌شده بررسی کن. مسیر direct از pool مستقل باشد.
- **کار:** candidate frontend را برای حفظ hostname، no local DNS قبل از pool dial،
  stream/body/status/redirect، no MITM و no non-idempotent replay بسنج.
- **کار:** روش probe با core فعال یا helper ایزوله را بررسی کن؛ از ایجاد چند core
  هم‌زمان در process با وضعیت global بدون شاهد خودداری کن. parsing reuse مانند
  libXray باید preservation، sanitization و گزارش invalid/quarantine را پشتیبانی کند.
- **آزمون مورد انتظار:** success واقعی، refused، DNS failure، timeout، reset پس از
  write، EOF عادی و cancel از تغییر حالت متمایز باشند؛ هیچ درخواست اصلی تکرار نشود؛
  feedback به مقصد و session درست برسد؛ زمان teardown اندازه‌گیری و باقی‌ماندن
  socket/goroutine بررسی شود؛ حد پذیرش عددی در T2 از این شواهد تعیین شود.
- **دروازهٔ handshake:** مشخص کن frontend چه زمانی HTTP CONNECT `2xx` یا SOCKS5
  `0x00` می‌فرستد. برگشت `core.Dial` کافی نیست. پذیرش نیازمند شاهد برقراری واقعی
  اتصال مقصد، یا راه جایگزینِ مستند و آزموده است که با قرارداد پروتکل و D11 سازگار
  باشد؛ راه جایگزینی که تضمین را تغییر دهد نیاز به تأیید کاربر دارد. refusal/timeout
  را پیش و پس از reply، از جمله transport دارای ارسال اولیه/early data، بررسی کن.
  نبود connected event یا readiness قابل اثبات نباید با TCP زنده به سرور واسط یا
  first-byte حدسی جایگزین شود؛ در این صورت D05 و مرز handshake باز می‌شوند.
- **آزمون مورد انتظار:** اتصال direct زنده و اتصال pool زنده را ثبت کن؛ mode switch
  اتصال ناسازگار و in-progress را ببندد و سازگار را حفظ کند؛ pool خالی/خطای tag به
  direct سقوط نکند. نمونه‌های TCP/TLS/WS/gRPC/XHTTP لازم بر اساس امکانات نسخه،
  با منابع کنترل‌شده اجرا شوند؛ هیچ credential عمومی/خصوصی در fixture نگذار.
- **آزمون مورد انتظار:** idle keep-alive pool و کانال hijacked CONNECT را هم ثبت
  کن؛ بعد از تغییر mode/rule هیچ اتصال pooled قبلی درخواست جدید را با مسیر متعارض
  حمل نکند. بستن یا drain/revalidation باید با counter/مشاهدهٔ peer اثبات شود؛
  بی‌کاربودن اتصال در لحظهٔ تغییر مجوز reuse مسیر قبلی نیست.
- **ثبت:** commands، نسخه/commit، خروجی، محدودهٔ مشاهده و transportهای آزموده‌نشده؛
  نتیجهٔ check جای ادعای امنیت کامل نیست.
- **دروازه:** اگر نتیجه ناموفق/مبهم شد، D05 و راه حل وابسته را با کاربر باز کن؛
  log heuristic، restart همهٔ اتصال‌ها یا کاهش تضمین را پنهانی جایگزین نکن.

## T2 — بستن قراردادهای فنی و امنیتی

- **نتیجه:** قرارداد data/control/pool و معیار آزمون عددی، بدون تصمیم پنهان.
- **وابستگی:** نتیجهٔ T1 و تصمیم کاربر برای شروع ساخت.
- **دامنهٔ پیشنهادی:** به‌روزرسانی `docs/architecture.md` و همین پلن؛ سپس config
  schema و ساختار `cmd/` و `internal/` در صورت شروع implementation.
- **کار:** فهرست مقصد مشترک، normalization، اولویت استثنای local، IP literal،
  حوزهٔ rule زیردامنه و رفتار hostname→IP را دقیق کن؛ resolver/CDN را مرز ادعا بدان.
- **کار:** مدیریت خصوصی Linux (socket permissions/peer checks)؛ config/state schema
  version، یک writer و singleton، atomic mutation/recovery؛ Go public libs را انتخاب
  و pin کن. persistent store/file format بر اساس mutation واقعی، نه حدس انتخاب شود.
- **کار:** formatهای ورودی subscription، export/backup، invalid node policy و مالکیت
  رکورد بین منابع؛ v2rayN schema را از نمونهٔ مجاز یا کد/مستند فعلی کشف کن.
- **کار:** سیاست quarantine برای insecure link (بدون مسیر رضایت در نسخهٔ اول؛ D18) و
  پذیرش pin گواهی با verification روشن؛ schema و sanitization fields، TLS/raw HTTP
  warnings و no root config execution.
- **کار:** نوع probe برای hostname/IP، triggerهای مجاز، cooldown/retention/limits؛
  رفتار background management در all-direct/stopped و bootstrap refresh هنگام pool
  خراب را صریح کن. توقف به معنی عدم شبکه/worker فعال، مگر عملیات صریح CLI مجاز باشد.
- **کار:** آستانه‌های سلامت/رتبه‌بندی را با check کنترل‌شده و دادهٔ مجاز تعیین کن؛
  retry deadline/backoff و stable selection، سرعت در برابر throughput و شکست را تفکیک کن.
- **کار:** روش انتقال اتمیک mode/rules و handling late errors/pending dials؛ public
  error model بدون چاپ secrets. فرمان‌های CLI/JSON خروجی و معادل منو را تثبیت کن.
- **کار:** حداقل Linux/arch و محیط دسکتاپ پشتیبانی‌شده را با کاربر انتخاب کن؛ restore
  و offline recovery، عدم دست‌کاری کاربر، service ownership و سیاست port collision.
- **دروازه:** گزینه‌های meaningful دربارهٔ scope/storage/privacy که باقی‌اند با
  کاربر حل شوند؛ مسیر کد و commands پس از آن actual شوند، نه از پیش اختراع‌شده.
- **آزمون مورد انتظار:** جدول مسیر/حالت و خطا برای ورودی‌های مرزی نوشته شود و
  هر A01–A14 به task و acceptance وصل باشد؛ review طرح تناقض نداشته باشد.

## T3 — مسیر TCP و مدیریت اتصال

- **نتیجه:** HTTP/CONNECT و SOCKS5 مطابق A02–A04/A08/A09/A12؛ direct مستقل.
- **وابستگی:** T1/T2.
- **دامنهٔ پیشنهادی:** `internal/proxy/`, `internal/routing/`, `internal/engine/`,
  `internal/connections/`, config/state و تست‌های همان حوزه؛ تقسیم پوشه تصمیم فنی است.
- **کار:** frontendهای آماده، adapter pinned Xray، explicit pool-only و error،
  registry/cancel، mode/rule generation، loop prevention و private-network policy.
- **آزمون:** تمام سلول‌های جدول حالت؛ pool empty/dead/tag missing؛ direct unaffected؛
  exact/suffix boundary/IP/CIDR/IPv6؛ cancel race؛ تغییر mode هنگام streaming/upload؛
  idle pooled HTTP و hijacked CONNECT و reuse پس از mode/rule change با counter؛
  proxy-to-self و دسترسی به مقصد مدیریت بدون ایجاد loop یا تغییر state؛
  status و redirect بدون تغییر، no request replay، HEAD/POST/body، CONNECT byte forwarding،
  هیچ MITM/تغییر DNS/UDP bypass. first release UDP command را صریح رد کند.

## T4 — pool، واردکردن و رتبه‌بندی

- **نتیجه:** A06/A07، با حفظ fidelity و secrets.
- **وابستگی:** T2/T3 برای dispatch/probe معتبر.
- **دامنهٔ پیشنهادی:** `internal/pool/`, `internal/imports/`, `internal/probes/` و
  persistence؛ importer v2rayN اختیاری و فقط‌خواندنی.
- **کار:** manual/file/URL/v2rayN import؛ node-level validation/quarantine، منبع و
  dedupe canonical، snapshot/export امن، refresh اتمیک با حفظ آخرین دادهٔ سالم.
- **کار:** health startup/cached last-good، rotating samples، cooldown، score/hysteresis،
  انتخاب دستی و refresh/rerank صریح؛ انتخاب خروجی جدید موتور را عمومی restart نکند.
- **آزمون:** duplicate در چند منبع؛ partial invalid، HTML/error/empty source، oversized،
  redirect/auth-secret handling، XHTTP extra/transport params، invalid verification؛
  fixture مخرب با root routing/dns/env/api/inbounds، script، مسیر فایل محلی و outbound
  dependency ناشناس؛ assert reject/quarantine و عدم اجرای کد/خواندن فایل/تغییر state
  خارج از import. XHTTP extra فقط با fields مجاز و به‌عنوان داده حفظ شود؛ موفقیت
  config builder به‌تنهایی شاهد sanitization یا sandbox نیست؛
  stale health، all cooling/dead، local outage vs exit failure، latency noisy، failed
  promotion و rollback بدون direct fallback؛ worker limits و قطع امن probe.
- **محدوده:** remote public pool زنده با درخواست کاربر برای check محدود مجاز است؛
  automated suite باید با fixtures/peerهای محلی کار کند.

## T5 — پیشنهادها و مدیریت کاربر

- **نتیجه:** A05/A09/A10، هیچ تغییر مسیر بدون تأیید.
- **وابستگی:** T3/T4 و قرارداد management/retention در T2.
- **دامنهٔ پیشنهادی:** `internal/diagnostics/`, `internal/control/`, CLI و terminal menu.
- **کار:** eligible failure → safe probe → evidence/proposal؛ accept/reject/recheck،
  پیشنهاد unroute با تأیید؛ command دستی fetch/diagnose با محدودهٔ روشن و no MITM.
- **کار:** rules/pool/status/list/doctor، mode/global direct، import/refresh/rerank،
  env/exec، config و خروجی machine-readable؛ منوی lightweight معادل فرمان‌ها.
- **آزمون:** disable cancels queue؛ failure هیچ rule نمی‌سازد؛ تأیید فقط مقصد انتخابی؛
  no cookie/auth/body/query در probe/evidence؛ IP probe claim محدود؛ TLS failure/EOF/
  cancellation origin errors درست؛ all-proxy هیچ direct comparison پنهانی ندارد؛
  unauthorized management و terminal escape در نام node مهار شوند.

## T6 — نصب، سرویس و اتصال برنامه‌ها

- **نتیجه:** A01/A09/A11/A13/A15 روی ماتریس منتخب Linux؛ A13/A15 در R13 (D26).
- **وابستگی:** T2–T5.
- **دامنهٔ پیشنهادی:** `cmd/routelatch/`, `internal/platform/`, `deploy/`, packaging و README.
- **کار:** `run --headless` foreground؛ `run` پیش‌فرض app/tray با supervisor child
  (D26)؛ XDG autostart؛ systemd user unit فقط opt-in با linger؛ wrapper مستقل، health
  identity و env cleanup؛ desktop proxy opt-in، حفظ مقدار قبلی، ownership-aware restore
  و offline recovery.
- **کار:** self-contained binary/package؛ version/upgrade policy pinned، private state
  directories، log rotation/retention، config migration و backup قابل بازگشت.
- **آزمون:** ماشین/محیط پاک بدون skill/websearch/runtime دستی (این آزمون را ما اجرا
  نکردیم؛ A01 در ۲۰۲۶-۱۱-۲۱ با شهادت کاربر بسته شد — ردیف A01 در «آنچه
  پذیرفته/اثبات نشده است»)؛ autostart/login، tray/child restart و service opt-in؛
  foreign listener، config corrupted، permissions ضعیف، graceful shutdown؛ inactive
  launcher هیچ silent direct injection نکند؛ set/restore و user-edited settings؛
  محیط فرزند launcher با HTTP_PROXY/HTTPS_PROXY/ALL_PROXY/NO_PROXY ارث‌رسیده و
  قواعد متعارض آزموده شود؛ برنامه‌های مستقلاً اجراشده خارج از تضمین cleanup ما هستند؛
  update خراب rollback داده را حفظ کند. نصب/حذف هیچ سرویس/فایل نامرتبط را عوض نکند.
- **اجازه:** نصب/تغییر proxy دسکتاپ/فعال‌کردن سرویس روی ماشین کاربر فقط با درخواست
  صریح؛ تست restore ترجیحاً در محیط مجاز ایزوله، نه تنظیم واقعی فعلی.

## T7 — پذیرش یکپارچه و آمادگی انتشار

- **نتیجه:** A01–A14، با گزارش واقعیِ passed/failed/not run و review مستقل.
- **وابستگی:** T1–T6.
- **کار:** تمام مسیر کاربر از install → import → rule → use → proposal → mode switch
  → pool failure → all-direct → stop/recovery را اجرا کن؛ تستِ فقط mock کافی نیست.
- **کار:** leak checks با counter/listenerهای direct و pool کنترل‌شده، سقف منابع،
  slow clients، streaming، crash/cancel و secret scan؛ معیار عددی از T2 نه ادعای حدسی.
- **کار:** مجوز D20 در R3 بسته شد؛ در T7 فقط artifact نهایی (notices، source offer و
  integrity) و نام/registry/trademark دوباره بررسی شود؛ push/release طبق سیاست
  `AGENTS.md` است و تغییر public repository/destination یا remote جدید مجوز جدا می‌خواهد.
- **دروازه:** reviewer مستقل باید کل coherent change را با guidance مناسب بررسی کند؛
  یافته‌های مادی رفع و effects بررسی شوند؛ verdict و محدودیت اجرای پلتفرم‌ها گزارش شود.

## Milestoneهای بعدی — خارج از v1 (تصمیم کاربر ۲۰۲۶-۱۱-۲۰)

این چهار مورد **کار باز v1 نیستند** و به تصمیم/مجوز تازه و یک milestone جدا نیاز دارند
(D24؛ «آزمون‌نشده» به‌معنای «در صف v1» نیست). TUN در D29 تصمیم‌گیری و به R16 تبدیل
شده است؛ بقیه همچنان تصمیم تازه می‌خواهند:

1. **Windows:** build واقعی، named-pipe/ACL مدیریت، SCM و proxy settings/restore؛
   chmod لینوکس کافی نیست. scope دقیق با کاربر بسته شود.
2. **UDP و TUN:** TUN در D29 (۲۰۲۶-۱۱-۲۶) به R16 تبدیل شد: پوشش دو-stack روی
   modeها، DNS مستقیم و UDP غیرDNS بلاک در فاز اول، helper یک‌باره و fail-closed.
   D30 مسیر بعدی را تعریف کرد: DNS-through-pool و UDP هر کدام یک task تحقیقی
   جدا (R16-I/J) دارند؛ DNS یک switch مستقل خواهد داشت. D32 UDP را به pilot
   opt-in و D42 (۲۰۲۶-۱۱-۲۸) دامنهٔ آن را تعیین کرد؛ R16-J-1 قرارداد/پذیرش را
   نوشت، R16-J-2 (۲۰۲۶-۱۱-۲۹) مسیر UDP را در engine/frontend پیاده کرد و
   R16-J-3 (۲۰۲۶-۱۱-۳۰) مسیر TUN/`tun.configure`/flush را پیاده کرد و
   R16-J-4 (همان تاریخ) transport/exit و ماتریس runtime را پیاده/اثبات کرد؛
   R16-J-5 نمونهٔ واقعی pool را اجرا کرد (۰/۱۰) و R16-J-6 در همان تاریخ A18 را
   ۲۰/۲۰ با محدودیت‌های مستند پذیرفت؛ R16-J کامل است و pilot در `v1.5.0`/`v1.5.1` منتشر شد.
   DNS capture/FakeDNS، per-app coverage و پایان pilot UDP همچنان مرحلهٔ جدا می‌خواهند.
   وجود TUN در Xray اثبات تکمیل R16 نیست؛ R16-A دروازه است. سیاست **منتشرشدهٔ**
   v1 همچنان no-UDP/QUIC است (`requirements.md` بخش «امنیت و موارد خارج از
   نسخهٔ اول» و `architecture.md §۳`)؛ pilot در source پذیرفته شده و در `v1.4.0`
   منتشر نشده بود؛ `v1.5.0` (minor) و patch `v1.5.1` آن را منتشر کردند؛
   `v1.11.0`، `v1.12.0`، `v1.13.0`، `v1.13.1`، `v1.14.0`، `v1.15.0`،
   `v1.16.0`، `v1.17.0`، `v1.18.0`، `v1.18.1`، `v1.19.0`، `v1.20.0`،
   `v1.21.0`، `v1.21.1`، `v1.21.2`، `v1.22.0`، patch `v1.22.1`، minor `v1.23.0`، minor `v1.24.0`، minor `v1.25.0`، patch `v1.25.1`، minor `v1.26.0`، patchهای `v1.26.1`–`v1.26.3`، minor `v1.27.0`، minor `v1.28.0`، patch `v1.28.1`، minor `v1.29.0`، minor `v1.30.0`، minor `v1.31.0`، major `v2.0.0`، minor `v2.1.0`–`v2.3.0`، patch `v2.3.1`، minor `v2.4.0`، major `v3.0.0`، patch `v3.0.1`، patch `v3.0.2`، minor `v3.1.0`، minor `v3.2.0` و minor `v3.3.0` منتشر شدند و `v3.3.0` آخرین ریلیز عمومی است.
3. **Android:** `VpnService`/foreground/per-app/protect/socket، VPN coexistence limits،
   یک Go runtime در artifact، policy مشترک و GUI بومی یا چندسکویی پس از تصمیم.
4. **GUI:** مصرف management contract مشترک؛ انتخاب framework و سرمایه‌گذاری TUI
   خارج از نسخهٔ اول و نیازمند تصمیم جدید است. **R15 سطح کنترل tray است، نه GUI؛**
   آن milestone جدا باقی می‌ماند و تصمیم D28 دامنهٔ GUI را باز نمی‌کند.

R15 (سطح کنترل tray) یک capability پس از v1 است که در بخش
[کارهای باز](#open-work) تعریف شده و جزو این چهار milestone آینده نیست.

### کار اختیاری (ثبت‌شده ۲۰۲۶-۱۲-۰۱؛ شروع‌نشده؛ بدون milestone) — `Details` برای هر exit در `Pool`

- **وضعیت:** کار اختیاری (optional)، **کار باز v1 نیست** و جزو چهار milestone بالا نیست؛
  هیچ task در [کارهای باز](#open-work) باز نمی‌کند. شروع آن به **تصمیم/مجوز جدای کاربر**
  نیاز دارد و درخواست «کارهای باز را شروع کن» به‌خودی‌خود آن را مجوز نمی‌دهد.
  این فقط ثبت برنامه است، نه پیاده‌سازی و نه تغییر نیازمندی.
- **چه کاری؟** برای هر exit در زیرمنوی `Pool` منوی tray یک زیرمنوی **`Details`
  read-only** (مثل `Details` قانون‌ها در `internal/trayui/menu.go`) اضافه شود که
  دلیل وضعیت و شاهدهای امن را نشان دهد؛ الان فقط برچسب
  `name · protocol · status · N ms|delay — · reason` و کنش‌های `Select exit`/
  `Test this exit`/`Remove` دارد.
- **چرا؟** `Re-rank now` الان **بی‌صدا** است و tray نمی‌گوید کدام exit auto انتخاب
  شده/چرا؛ `Cooling`/`Unsupported`/`Invalid` هم فقط `reason` کوتاه دارد. `Details`
  کم‌ریسک‌ترین و کارآمدترین افزودنیِ **جدا** برای پاسخ «چرا این exit انتخاب/کاندید/
  مستثنا نیست؟» است.
- **وضعیت فعلی (source-inspected، نه runtime-tested):** `pool.list`
  (`internal/control/ops_pool.go`, `pool.Pool.List` در `internal/pool/view.go`)
  `pool.Row{id,status,status_reason,display_name,protocol,server,port,transport,
  security,sources,health,insecure_tls,order}` و
  `contract.ExitHealth{status,last_success_at,last_failure_at,consecutive_failures,
  ewma_latency_ms,samples,transport_latency_ms,transport_success_at,cooldown_until,
  last_failure_kind}` برمی‌گرداند. اما tray `PoolRow` را کوچک می‌کند
  (`internal/trayui/types.go poolFromData`): `ID,Status,Reason,DisplayName,Protocol,
  InsecureTLS,DelayMS,Reachable`. **source kind** در `pool.Row` نیست (فقط `sources`
  IDها؛ kind در `contract.Source`). `Details` pool وجود ندارد.
- **محتوای پیشنهادی (تصمیم نهایی با کاربر پیش از شروع):** id کوتاه (`shortID`, نه id
  کامل)، protocol/transport/security، status + `status_reason`، `order`، pinned،
  `insecure_tls` (فقط نشان‌دادن flag و وجود pin verification، نه مقدار)، sourceهای
  sanitized کوتاه، health (`consecutive_failures`, `samples`, `ewma_latency_ms`,
  `transport_latency_ms`, `last_success_at`, `last_failure_at`, `last_failure_kind`,
  `cooldown_until`)، reachable، و برای auto (اگر `Re-rank now` دست‌نخورده ماند)
  `selected_before/after + skipped`.
- **ایمنی/D21 (الزامی):** **هیچ** credential، share link، token، UUID/password،
  pinned-cert value، **server hostname/IP/port** یا مقصد در tray label نمایش/log نشود.
  توجه: `pool.Row.server` الان در `pool.list` هست ولی tray عمداً drop می‌کند («Server,
  credentials and share links are deliberately not stored»); `Details` هم نباید بدون
  تصمیم کاربر + بازبینی امنیتی آن را نشان دهد. `SanitizeLabel`, `SanitizeTerminal`,
  `shortID`, bounding اعمال شود.
- **contract impact:** read-only؛ **هیچ تغییر رفتاری/routing/pool/state ندارد**.
  نیاز به **op جدید `pool.*` نیست** چون `pool.list` الان `health`+`order`+... می‌دهد؛
  ولی نیاز به **افزودن فیلدهای امن به `PoolRow`** و در صورت source kind افزودن آن به
  `pool.Row`/service. اگر `contract`/`pool.list`/`docs/contracts.md` عوض شود،
  `docs/contracts.md §7.3` + `README` tray + تست‌ها به‌روز و **بازبینی مستقل** طبق
  `AGENTS.md` لازم است.
- **check پیشنهادی برای پیاده‌سازی (الان اجرا نشده):** تست `internal/trayui` برای
  نمایش فیلدها، **عدم نشت secret/server**، sanitize، `PageSize`، disabled state؛
  `gofmt`, `go vet`, `go test ./internal/trayui`; طبق checks پروژه.

## پوشش پذیرش و recovery

| معیار | task و check یکپارچه |
| --- | --- |
| A01/A13/A15 | T6/R13، نصب روی artifact رسمی و lifecycle در T7؛ A01 در ۲۰۲۶-۱۱-۲۱ با شهادت کاربر بسته شد، بدون آزمون محیط پاک توسط ما؛ A13/A15 مدل D26 در R13 پیاده شد (F: Ready؛ محدودیت‌های واقعی در جدول «آنچه پذیرفته/اثبات نشده») |
| A02/A03/A04 | T1/T3، counters عدم bypass و mode races در T7 |
| A05 | T1 پیش‌نیاز feedback؛ T5/T7 پذیرش proposal/approval/disable/no replay |
| A06/A07 | T4، refresh failures و pool churn در T7 |
| A08/A12 | T1/T3، DNS/HTTP/stream/UDP boundaries در T7 |
| A09 | T2–T6، private management، perms، terminal/log/secret checks در T7 |
| A10/A11 | T5/T6، CLI/menu/launcher/desktop recovery در T7 |
| A16 | R15، سطح کنترل tray: نگاشت actionها، اجرای تک‌کلیکی (D33)، pagination، حالت unavailable/stopped، sanitize/D21، restart و Quit/restore؛ check نهایی در R15-H |
| A17 | R16، پوشش TUN: helper/setup، dual-stack، TCP→router/pool، sniffing، DNS مستقیم/UDP غیرDNS طبق `udp_mode` (محدودیت‌ها در `on-block`)، fail-closed، persistence، tray/icon، D21؛ check نهایی در R16-A/H و `contracts.md §۱۰.۸` |
| A18 | R16-J، pilot UDP: `udp_mode` سه‌حالتی، ماتریس سیاست، ECH/QUIC sniff، سقف/D13/D21 و status/CLI؛ J-2 مسیر SOCKS/engine، J-3 مسیر TUN/`tun.configure`/flush و J-4 transport/exit + ماتریس runtime را پیاده/اثبات کردند؛ J-5 نمونهٔ واقعی pool را اجرا کرد (۰/۱۰) و J-6 در ۲۰۲۶-۱۱-۳۰ ماتریس A18 را ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد؛ **A18 Accepted with limits و R16-J کامل است.** R16-I-1 (DNS) در ۲۰۲۶-۱۲-۰۷ پیشنهاد design/contract گرفت، در ۲۰۲۶-۱۲-۱۸ تحقیق جامع/شاهد runtime گرفت و در ۲۰۲۶-۱۲-۱۹ طرح/۱۶ تصمیم آن با D80/A25 تأیید شد؛ A..F در ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱ پیاده/با fixture محلی اثبات و Ready شدند و G مستندات نهایی/بازبینی‌شده است (verdict نهایی `Ready with findings`؛ non-blocking minors بسته شد)؛ D81/A26 در `6eaaf5c` ادغام شد و `v1.29.0` (minor؛ tag روی `3060e15`) در ۲۰۲۶-۱۲-۲۳ منتشر شد |
| A19 | R25 (D49–D53): env سه‌حالتی/فایل‌های managed/اتمیک و تراکنشی/revert روی stop/restore point `0600` و رد symlink؛ آیکن سه‌لایه + halo و بازخوانی ۲۰s؛ radio/checkbox و `rules.set-kind` (D13)؛ آلیاس‌ها؛ desktop entry در tarball/`.deb`/RPM و user-level؛ D21. checkها و محدودیت‌های واقعی در بخش R25 ثبت شده‌اند |
| A21 | R27 (D70): هشدار/نگهبان بر پایهٔ exit اثبات‌شده: ماتریس `healthy==0` با `usable>0` در targeted/all-proxy/all-direct/stopped؛ یک notification در هر episode و recovery یک‌باره بدون flapping؛ sweep سالم‌محور bounded با cadence ۶۰s و همان semaphore/بودجه، بدون تغییر mode/rules/selection/PolicyVersion/direct fallback؛ تأیید/لغو all-proxy در CLI/tray؛ status additive `usable_count`/`healthy_count`/`alert.reason` و tray/tooltip؛ D21 و رگرسیون D48/D35/D36. **check:** `TestGuardianNoHealthyAlertIsOneStableEpisode`/`TestGuardianNoHealthyTriggersBoundedSweepWithoutSelection`/`TestGuardianNoHealthyWithoutTargetDoesNotPromiseRetry`/`TestGuardianTargetlessRecoveryDoesNotPromiseRetry`/`TestGuardianManualRecoveryBetweenTicksReranksOnce` (control)؛ `TestPoolAlertNoHealthyReasonAndCounts`/`TestPoolAlertNoHealthyNothingProbeable`/`TestPoolAlertAndAllProxyConfirmationD21`/`TestAllProxySwitchConfirmsWhenNoHealthyExit`/`TestAllProxyConfirmationIsCancelledByAnotherAction` (trayui)؛ `TestModeAllProxyConfirmsWithoutHealthyExit` (cmd)؛ `TestA21NoHealthyAlertAndConfirmation` (acceptance). محدودیت: تأیید واقعی host tray و مسیر تعاملی CLI روی TTY اجرا نشد؛ acceptance فقط مسیر غیرتعاملی/`--json` را می‌سنجد |
| A14 | **مجوز/ممیزی/بسته (R3+R8):** Apache-2.0، ممیزی ۶۸ ماژول، بستهٔ release با checksum و source offer؛ طبق تصمیم کاربر بررسی رسمی نام لازم نیست، ایمیل committer قابل‌انتشار است، و push مجاز است — ./release-readiness.md |
| A25/A-DNS | R16-I-1/D80: DNS-through-pool طبق `contracts.md §۱۲`؛ A..F در ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱ پیاده، بازبینی و `Ready` شدند (A `82ca93f`/`cb516f2`، B `c88f3aa`/`e78399c`، D `34f0565`/`a428586`، C `7807153`/`81aea48`/`c4ae9a5`، E `0fa982b`/`7360855`، F `aab549c`/`694f987`/`c4da76d` + `75e64de`)؛ F فقط fixture محلی/کانتینر `--internal` و `resolv.conf` لوپ‌بک (۳۴۰ PASS/۰ FAIL/۰ BLOCKED؛ `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`) و full suite `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` روی ۳۴ پکیج ok؛ محدودیت‌ها: systemd-resolved/LAN/app-DoH فقط شبیه‌سازی source-faithful، پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 به‌عنوان limit نه fail-closed، tray فقط offline-unit، سازگاری helper قدیمی با fixture/seam؛ G مستندات نهایی/بازبینی‌شده است (`d9b469b`؛ verdict نهایی `Ready with findings`؛ minors بسته شد) و test مستقل در `6eaaf5c` سبز شد؛ D81/A26 در `6eaaf5c` ادغام شد؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد |

DNS-through-pool (D30/R16-I-1) در ۲۰۲۶-۱۲-۱۹ با D80/A25 معیار A و قرارداد
`contracts.md §۱۲` گرفت؛ طرح پیش از کد نوشته شد و A..F آن در ۲۰۲۶-۱۲-۲۱ با
fixture محلی/loopback اثبات و Ready شدند؛ G مستندات نهایی و بازبینی‌شده است و
`v1.29.0` (minor؛ همراه D81/A26 ادغام‌شده در `6eaaf5c`) در ۲۰۲۶-۱۲-۲۳ (commit `3060e15`، annotated tag `b37364a8…`) منتشر شد. پوشش UDP پس از R16-J-1 معیار A18 دارد، پیش از
کد نوشته شد (D42) و به A17 اضافه نمی‌شود.

دادهٔ dev ساخته‌شده برای بازبینی دستی حذف نشود. import قدیمی read-only؛ upgrade
از state قبلی backup خصوصی و schema version داشته باشد. rollback موتور و state
باید compatible باشد؛ حذف broad یا reset برای تست ممنوع است. credential در commit،
fixture، report یا سرویس بیرونی قرار نگیرد.

<a id="open-work"></a>

## کارهای باز و وضعیت ادامه

این بخش مرجع واحد ادامهٔ کار در جلسه‌های بعد است؛ وضعیت در `AGENTS.md` یا سند
جداگانه تکرار نشود. هنگام شروع/پایان task، وضعیت، شاهد check و قدم بعدی اینجا
به‌روز شوند. درخواست «کارهای باز را شروع کن» فقط taskهای رفع‌مانع‌شده را مجاز می‌کند؛
نصب سرویس، تغییر شبکه/دسکتاپ و انتشار به مقصد جدید/تغییر remote مجوز جدا می‌خواهند؛ انتشار batch واجد شرایط طبق سیاست `AGENTS.md` (مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶) بدون درخواست جدا مجاز است.

**هشدار فعال‌سازی TLS fragmentation / D76 (۲۰۲۷-۰۱-۰۱؛ درخواست کاربر پس از بررسی healthy نشدن exitها؛ پیاده‌سازی و checkها انجام شد).** در بررسی pool مشخص شد `privacy.tls_fragment=on` (finalmask/tlshello) روی endpointهای Cloudflare-fronted باعث timeout شدن ClientHello fragmentشده و در نتیجه unknown/بدون healthy شدن همهٔ exitها می‌شود؛ نمونهٔ موقت Xray بدون finalmask موفق بود و schema تولید config معتبر بود. طبق تصمیم کاربر، هنگام on کردن این گزینه هشدار به `config set` (notice/CLI/JSON)، پیام tray و تأیید منوی تعاملی اضافه شد: endpointهایی مثل exitهای Cloudflare-fronted ممکن است ClientHello fragmentشده را رد کنند و همهٔ اتصال‌های exit timeout شوند؛ در صورت قطع اتصال‌ها گزینه باید خاموش و engine restart شود. فایل‌ها: `internal/control/ops_status.go`، `internal/trayui/caller.go`، `cmd/routelatch/{menu,help}.go` و تست‌های `internal/control/updates_test.go`، `internal/trayui/controls_test.go`، `cmd/routelatch/tls_fragment_warning_test.go`؛ مستندات `README.md` و `docs/{requirements,contracts,architecture,security,usage}.md`. **checkهای اجراشده (۲۰۲۷-۰۱-۰۱):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./internal/control ./internal/trayui ./cmd/routelatch` تمیز؛ `go test -count=1 ./internal/control ./internal/trayui ./cmd/routelatch` همه ok (با overlay `-modfile=.build/xray-core/overlay.mod -overlay=.build/xray-core/overlay.json`). هیچ تغییر/restart روی سرویس، config یا شبکهٔ زندهٔ میزبان انجام نشد. **قدم بعد:** ندارد. **D60 — تصمیم (۲۰۲۷-۰۱-۰۱):** این batch هیچ migration/helper/lease/unit/packaging/state-schema تغییر یا اقدام دستی post-install نمی‌خواهد؛ یادداشت انتشار `v3.3.1` بخش `Post-install / migration commands` ندارد و چون تغییر رفتار/پیام کاربرمحور است patch است. **انتشار (۲۰۲۷-۰۱-۰۱):** commit `b01756fa5284df3ac8d0bfe034f7a806c44c6b47` با annotated tag `v3.3.1` (tag object `2db75f21cfb02dc0a60010fb50de48e95b1b6828`) به هر دو remote push شد؛ CI `main` run `53090051997` روی همان commit سبز شد؛ CI تگ run `53091135965` و Release workflow run `53091135989` سبز شدند؛ GitHub Release عمومی id `506145843` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.3.1، منتشرشده `2027-01-01T05:04:34Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body با tag message برابر است؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`OK`؛ sha256 `dda5e547e130d041a3dc593711eb9722a0db3f2ae4e5f54ccad467ba62b131d3`) و باینری استخراج‌شده `RouteLatch v3.3.1`، commit `b01756fa5284df3ac8d0bfe034f7a806c44c6b47` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.3.1` آخرین انتشار عمومی است.

**ردیابی redirect در پراب ثابت HTTP برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked / D93 (۲۰۲۶-۱۲-۳۱؛ درخواست کاربر در گزارش `labs.google.com`؛ مشخصات در گفت‌وگو تأیید شد؛ پیاده‌سازی/مستندات/رفع یافته‌های بازبینی/تست مستقل/checkها و انتشار minor `v3.3.0` انجام شد).** کاربر گزارش کرد باز کردن لینک گزارش‌شده در مرورگر ۴۰۳ می‌دهد ولی پیشنهادی ساخته نمی‌شود. بررسی نشان داد `GET /` مستقیم برای `labs.google.com` پاسخ ۳۰۱ به `https://labs.google/` می‌دهد که آن‌جا ۴۰۳ است و D85 redirect را دنبال نمی‌کرد؛ همچنین درخواست‌های تشخیصی curl همین جلسه روی `labs.google` (از مسیر live) باعث ساخت خودکار پیشنهاد `labs.google` توسط D85 شدند (نه ساخت دستی). تصمیم‌های تأییدشده (D93/A34): هر دو مرحلهٔ `direct_http` و `pool_http` redirectهای ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ را تا ۳ hop (حداکثر ۴ درخواست) با TLS/اتصال تازه در هر hop، فقط HTTPS:443 و دامنهٔ عمومی canonical/واجد شرایط matrix `evaluateHTTPS` (نه IP/localhost/single-label/pool endpoint/approved/bypass/permanently-rejected/mode غیر targeted)، فقط `GET <path>` با UA ثابت/`Accept: */*`/`Connection: close` و بدون query/fragment/userinfo/cookie/auth/body و no-replay دنبال کنند؛ `Location` دقیقاً یکی/غیرخالی/بدون کنترل/فاصله/backslash/`?`/`#` و relative/scheme-relative طبق RFC 3986 حل شود؛ loop/self/hop چهارم/Location نامعتبر/غیرمجاز `unconfirmed`/`destination_unconfirmed` با `http_status=0` و غیرشاهد/بدون درخواست بیشتر است؛ pool برای همهٔ hopها همان exit انتخاب‌شده و همان fence/PolicyVersion را نگه می‌دارد و accessible فقط status نهایی غیر۴۰۳/۴۵۱ با TLS کامل است (redirect غیرقابل‌دنبال‌کردن accessible نیست)؛ ۴۰۳/۴۵۱ یا `tls_blocked` نهایی شاهد است اما مقصد proposal/evidence دامنهٔ اولیه است نه host نهایی redirect؛ URL/Location/hopها در log/state/backup/status/evidence/attempts ذخیره نمی‌شوند (D21؛ attempts فقط kindهای موجود و `http_status` نهایی)؛ اولین مشاهده کافی و بدون retry/آستانه/تأخیر اضافه است؛ `diagnose`/`recheck` دستی همان زنجیره را اجرا می‌کنند؛ هیچ کلید config/تغییر routing نیست. **پیاده‌سازی:** `internal/probes/{engine.go,http_redirect.go,measure.go}`؛ `internal/diagnostics/{https.go,manager.go}` (`HTTPRedirectAllowed`, `diagnoseScope`)؛ wiring در `internal/control/service.go` (`redirectAllowedFromDiagSlot`)؛ `internal/contract/probe.go` comments؛ تست‌های `internal/probes/http_redirect_test.go` (`TestDirectHTTPSProbeFollowsRedirects` شامل cross-host/سه hop/hop چهارم/target غیرمجاز/Location غایب یا چندگانه/loop/nil callback/canary، `TestHTTPRedirectValidation`, `TestPoolHTTPProbeFollowsRedirects`, `TestPoolHTTPProbeRedirectFailures`, `TestDirectHTTPSRedirectHopTLSBlocked`) و `internal/diagnostics/https_redirect_test.go` (`TestHTTPRedirectAllowedReappliesHTTPSMatrix`) و `internal/control/https_redirect_test.go` (`TestServiceRedirectAllowedWiring`)؛ مستندات زندهٔ `docs/{requirements,contracts,architecture,security,usage}.md` (D93/A34)، `README.md` و `cmd/routelatch/help.go`. **checkهای اجراشده پس از آخرین اصلاح (۲۰۲۶-۱۲-۳۱):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/probes ./internal/diagnostics ./internal/control ./cmd/routelatch` همه ok؛ full non-acceptance overlay (`CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m` روی همهٔ packageها به‌جز acceptance) همهٔ packageها ok؛ acceptance ایزوله با namespace و tmpfs `/run/routelatch-tun` `ok routelatch/internal/acceptance 132.785s`؛ هیچ تغییر/restart روی سرویس/TUN/دسکتاپ/شبکهٔ زندهٔ میزبان انجام نشد. **بازبینی مستقل (read-only):** verdict `Ready`؛ بدون یافتهٔ Blocking/Important؛ nitها رفع شدند: سازگارکردن متن پایهٔ D85/D86/A30/A31 و §۳٫۵ contracts به‌جای اتکای صرف به یادداشت بازنگری، افزودن تست wiring سرویس، تست‌های `TestPoolHTTPProbeRedirectFailures`/`TestDirectHTTPSRedirectHopTLSBlocked`/canary نشت Location/redirect و به‌روزرسانی کامنت‌های `contract/probe.go`؛ یادداشت browsing URL path از plan حذف و به نام hostname محدود شد؛ suggestion کانونیکال‌سازی path (یک hop اضافه برای encoding معادل، همچنان سقف ۴ درخواست) به‌عنوان محدودیت غیرمسدودکننده باقی است. **تست مستقل:** verdict `PASS with gaps`؛ با real `probes.Engine` + real `diagnostics.Manager` و fixture loopback TLS/per-host listeners/pool preview fake: همهٔ کدهای redirect ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸، ۳ hop/چهارمین hop، relative/scheme-relative/uppercase/trailing-dot، 103 Early Hints، loop/headers/control bounds، pool همان exit/PolicyVersion/403/accessible/غیرمجاز، automatic/manual diagnose/recheck/evidence، cancellation/PolicyVersion bump، و JSON بدون نشت redirect/URL/attempts بررسی و PASS شدند؛ tester خود full non-acceptance و isolated acceptance `295 PASS/0 FAIL/15 NOTE` را هم اجرا کرد؛ gapها: هیچ درخواست live عمومی `labs.google.com`/exit عمومی و مسیر shipped-binary acceptance برای D93 end-to-end اجرا نشد (مقصد ترجیحی تست local/loopback). **D60 — تصمیم (۲۰۲۶-۱۲-۳۱):** رفتار جدید هیچ migration/helper/lease/unit/packaging/state schema تغییر یا اقدام دستی post-install نمی‌خواهد؛ یادداشت انتشار `v3.3.0` بخش `Post-install / migration commands` ندارد و batch چون قابلیت کاربرمحور جدید (تشخیص ۴۰۳ پس از redirect) است minor است. **انتشار (۲۰۲۶-۱۲-۳۱):** commit `e829733fc1f276e617912ef4f762c9116fbfa873` با annotated tag `v3.3.0` (tag object `972ae40f5a624e6bb5a4e77f6415f609883cef16`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `main` run `52912077622` روی همان commit سبز شد؛ CI تگ run `52913163071` و Release workflow run `52913163324` سبز شدند؛ GitHub Release عمومی id `504987087` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.3.0، منتشرشده `2026-12-31T06:14:47Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body با tag message برابر است؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`OK`؛ sha256 `b0d7f80622dc8b65d6a01398b12f747c61833e5bb2cecd49b9b98586f325e79c`) و باینری استخراج‌شده `RouteLatch v3.3.0`، commit `e829733fc1f276e617912ef4f762c9116fbfa873` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.3.0` آخرین انتشار عمومی است.**

**ریجکت همیشگی پیشنهادها / D92 (۲۰۲۶-۱۲-۲۹؛ درخواست کاربر؛ تصمیم‌های تأییدشده در گفت‌وگو؛ پیاده‌سازی/مستندات/رفع یافته‌های بازبینی/تست مستقل/checkها و انتشار minor `v3.2.0` انجام شد).** کاربر خواست پیشنهادهای ردشده برای همیشه ذخیره شوند تا دوباره پیشنهاد نشوند. تصمیم‌های تأییدشده: فهرست صریح `rejected_proposals` در state.json/backup (استثنای D21، additive/`omitempty` و schema ۳ بدون bump)، اقدام جداگانهٔ `Reject forever` کنار Reject موقت، پشتیبانی route و unroute (route با ID پایدار مقصد بدون پورت، unroute با ID پایدار قانون و prune خودکار وقتی قانون دیگر وجود ندارد)، حذف pending و ثبت رکورد دائمی، رد پیش از probe در مسیرهای خودکار با `reason=permanently_rejected`، گزارش probe در `diagnose` دستی با همان reason و بدون proposal/evidence، فهرست جدا `rejected_permanently` با redaction pool-endpoint، `proposals un-reject <id>`/Allow again، دست‌نزدن clear/clear --all به فهرست دائمی، عدم درج مقصد/ID در log/status/result notification، و CLI/tray/notification هم‌راست. **پیاده‌سازی:** `internal/contract/{probe,state}.go`؛ `internal/proposals/{rejections,proposals,unroute}.go`؛ `internal/diagnostics/{eligibility,https,manager}.go`؛ `internal/store/write.go`؛ `internal/control/{protocol,service,ops_props,ops_rules}.go`؛ `cmd/routelatch/{commands,execute,help,menu}.go`؛ `internal/trayui/{action,caller,controller,menu,types}.go` و تست‌های تازه/به‌روز `internal/proposals/{rejections_test}.go`، `internal/diagnostics/permanent_rejection_test.go`، `internal/store/permanent_rejection_test.go`، `internal/control/permanent_rejection_test.go`، `cmd/routelatch/permanent_proposal_test.go` و `internal/trayui/{permanent_rejection_test,action_test,loader_test,menu_test,rules_proposals_test,trayui_test}.go`. **مستندات زنده:** `docs/requirements.md` (D21/D47/D87 + D92/A33)، `docs/contracts.md` (§۳.۵/§۴.۳–§۴.۵/§۷.۱/§۷.۳)، `docs/architecture.md`، `docs/security.md`، `docs/usage.md`، `README.md` و `deploy/README.md`. **checkهای نهایی پس از آخرین اصلاح (۲۰۲۶-۱۲-۲۹):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ full non-acceptance overlay (`CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m` روی همهٔ packageها به‌جز acceptance) همهٔ packageها ok به‌جز `cmd/routelatch` که زیر بار در دو تست نامرتبط app-mode real-engine (`TestAppModeRealEnginePortConflict` و `TestAppModeRealEngineIsolatedDataDir`) timeout خورد؛ اجرای isolated همان package `ok 44.686s` بود؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/{proposals,diagnostics,store,control,trayui} ./cmd/routelatch` همه ok؛ acceptance ایزوله نهایی در namespace با tmpfs `/run/routelatch-tun` `133.321s` با ۲۹۵ PASS/۰ FAIL/۱۵ NOTE/۰ BLOCKED. **بازبینی مستقل:** دور اول verdict `Not ready` با یک یافتهٔ Blocking (اعتبارسنجی persisted فقط ID/kind/زمان را می‌سنجید و host غیرcanonical/control char را می‌پذیرفت) و یک nit (کامنت/assertion گمراه‌کنندهٔ تست old-checksum)؛ رفع شد با `validRejectionDestination` بر پایهٔ `routing.NormalizeDestination` (canonical بودن hostname/IP، پورت غیرصفر، رد TLS/Prefix/فیلد اضافه) و رد control char در ID/RuleID/Note، تست‌های proposals/control برای startup و restore آنلاین، پاک‌سازی تست store و تغییر نام به `TestPermanentRejectionsPersistBackupAndRestore`؛ بازبینی متمرکز مجدد verdict `Ready` با صفر یافته داد و مسیرهای restore آفلاین CLI و race تشخیص دستی را هم تأیید کرد. **تست مستقل:** verdict `PASS with gaps`؛ باینری ساخته‌شده با CLI واقعی/service واقعی و probeهای loopback، state/backup/restart/restore آنلاین و آفلاین، suppression خودکار/manual، unroute lifecycle، redaction pool endpoint، concurrent duplicate reject/un-reject، cleanup و tray/notification harness بررسی شدند و همه PASS بودند؛ gapهای اعلام‌شده: GUI/D-Bus واقعی، اجرای full packaged `run --headless`/supervisor، مسیر HTTP-forwarder تا diagnosticDialer، و interactive CLI pickerها اجرا نشدند. **D60 — تصمیم (۲۰۲۶-۱۲-۲۹):** فیلد `rejected_proposals` additive و خودکار است و هیچ migration/helper/lease/unit/packaging یا اقدام دستی post-install لازم ندارد؛ یادداشت انتشار `v3.2.0` بخش `Post-install / migration commands` ندارد و batch چون قابلیت کاربرمحور جدید است minor است. **انتشار (۲۰۲۶-۱۲-۲۹):** commit `9600e776002ac2c4563e897f55f681bdd1c5c8cb` با annotated tag `v3.2.0` (tag object `b9fdf94649ae583ca0146419a0d2642bfffdeec0`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `main` run `52477094762` روی همان commit سبز شد؛ CI تگ run `52478444368` سبز شد (attempt 2؛ تلاش اول flake نامرتبط `TestStalePoolEndpointProposalIsRedactedAndRecheckable` در `internal/control` بود و در rerun سبز شد) و Release workflow run `52478444069` سبز شد؛ GitHub Release عمومی id `502066457` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.2.0، منتشرشده `2026-12-29T08:14:46Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body با tag message برابر است؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `db5f5ff92fee4253f2885badc64718607cecf17e21faa4fe1d9ecf8c4fe05dee`) و باینری استخراج‌شده `RouteLatch v3.2.0`، commit `9600e776002ac2c4563e897f55f681bdd1c5c8cb` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ در آن زمان `v3.2.0` آخرین انتشار عمومی بود (اکنون `v3.3.0`).**

**سطح کامل کنترل tray و حذف گزینه‌های مرده / D91 (۲۰۲۶-۱۲-۲۹؛ درخواست کاربر؛ تصمیم‌های تأییدشده در گفت‌وگو؛ پیاده‌سازی/رفع یافته‌های بازبینی/تست مستقل/checkها و انتشار minor `v3.1.0` انجام شد).** کاربر خواست همهٔ کارهای RouteLatch از خود منوی tray ممکن باشد و گزینه‌های غیرفعال/بی‌کاربرد بازنگری شوند. تصمیم‌های تأییدشده: (۱) دامنه همهٔ عملیات runtime/داده/config، pool/rules/bypass، diagnose، backup/restore، DNS resolver/server-name، MAC، به‌روزرسانی و نصب/حذف TUN و env helper با تأیید سیستمی است؛ فقط تبدیل نمونهٔ در حال اجرا به سرویس systemd/`--headless`، مدیریت سرویس، `exec` و desktop-entry در CLI/`Terminal menu` می‌مانند؛ (۲) ورودی متن/فایل با دیالوگ بومی `kdialog`/`zenity` (allowlist ثابت، بدون shell، خروجی کاربر فقط transient و مستقیماً روی management socket؛ بدون argv/log/label/notification) و در نبود ابزار، خطای روشن `ErrDialogUnavailable` بدون fallback بی‌صدا؛ (۳) ردیف‌های اطلاع‌رسانی غیرقابل‌کلیک می‌مانند ولی ردیف‌های مرده حذف/شرطی می‌شوند و برای گزینه‌های مسدود با پیش‌نیاز قابل‌رفع، اقدام اصلاحی صریح نمایش داده می‌شود (تغییر حساس بی‌صدا نه)؛ اقدام‌های واقعاً ناممکن/موقت با دلیل روشن غیرفعال می‌مانند. امنیت خروجی D21 و قرارداد «tray کلاینت نازک مدیریت» حفظ می‌شود؛ helper setup ممتاز از `pkexec --disable-internal-agent` با argv ثابت استفاده می‌کند و `PKEXEC_UID` نیز به‌عنوان کاربر فراخوان پذیرفته می‌شود. بازنگری D28/D51/D84 را در همین حدود تغییر می‌دهد. **پیاده‌سازی:** `internal/trayui/{action,menu,controller,prompt,dialog,types,sanitize,caller,doc}.go`، `internal/app/{tray.go,tray_dialog.go,tray_admin.go,supervisor.go}`، `internal/tun/setup/setup.go`، `internal/systemproxy/setup/setup.go` و help/tests مرتبط `cmd/routelatch`؛ تست‌های تازه/به‌روز در `internal/trayui/{tray_control_config_test.go,tray_control_surface_test.go,action_test.go,menu_test.go,pool_menu_test.go,rules_proposals_test.go,env_menu_test.go,surface_test.go,terminal_test.go,trayui_test.go,job_scope_test.go}`، `internal/app/{tray_dialog_test.go,tray_admin_test.go,tray_test.go}`، `internal/tun/setup/setup_test.go` و `internal/systemproxy/setup/setup_test.go` (dialog/admin argv و exit mapping، rule/bypass dialogs، pool add/import/source/remove، real-delay target، diagnose و اشتراک probe/stop و gate حالت targeted، restore file picker/RefreshAll با StartDir مسیر canonical داخلی، DNS resolver/server-name و دلیل‌های امن، TUN/env helper gate و lifecycle و config-known، MAC corrective action، config/settings/restartPending/update-any و no-op already-installed/override، و source snapshot/redaction). **مستندات زنده:** `docs/requirements.md` (D28/D51/D84/A16/A29 + D91)، `docs/contracts.md` (§۴.۹/§۷.۱/§۷.۳/§۱۰.۳/§۱۰.۴/§۱۲.۵/§۱۲.۹)، `docs/architecture.md` (§۷/§۹/§۱۰)، `README.md`، `docs/usage.md`، `deploy/README.md`، `docs/README.md`، `docs/security.md`، یادداشت supersession در `docs/r16-i-1-dns-through-pool.md`، helper/usage در `docs` و همین رکورد. **بازبینی مستقل دور اول:** verdict `Not ready` با ۲ یافتهٔ Blocking و ۴ یافتهٔ Important + ۱ nit؛ همه رفع شدند: (۱) نصب helper فقط با config معلوم و حذف بدون آن؛ نصب system helper با `--proxy http://<configured HTTP listener>` و TUN helper با `host:port` پیکربندی؛ (۲) آداپتور دیالوگ stderr کران‌دار ۴ KiB را فقط برای تشخیص خروج ۱ واقعی از cancel بررسی می‌کند و متن آن هرگز نمایش/لاگ نمی‌شود، در حالی که خروج ۱ با stderr فقط‌فاصله هنوز cancel بی‌صداست؛ (۳) `ActionDiagnose` در probeJob مشترک است، probe هم‌زمان را می‌بندد و با Stop listening قطع می‌شود؛ (۴) پاسخ no-op «already installed» بر اساس Current/Version/override به‌درستی «already installed» را بدون ادعای نصب تازه یا restartPending اضافی در حالت already-current نمایش می‌دهد و حالت running-older/override را درست گزارش می‌کند؛ (۵) مسیر exact canonical state برای StartDir از `ROUTELATCH_STATE_PATH` (سوپروایزر) و fallback خام `config.path` در کنترلر داخلی نگه داشته می‌شود، NUL/مسیر غیرمطلق رد می‌شود، مسیر خام هرگز نمایش/لاگ نمی‌شود و نمایش `Paths` همچنان sanitize است؛ (۶) Diagnose فقط با mode معلوم targeted و engine آماده فعال است و در بقیه حالت‌ها ردیف ثابت `Diagnose unavailable: ...` و `ErrBlocked` دارد، مستقل از `diagnostics.enabled`؛ (۷) رشته‌های help در `cmd/routelatch/help.go` برای tray actionها به‌روز شدند. **بازبینی متمرکز مجدد:** verdict `Ready with findings`؛ سه یافتهٔ Low/nit غیرمسدودکننده: (الف) fallback `config.path` در سرویس sanitize می‌شود ولی مسیر shipped همیشه `ROUTELATCH_STATE_PATH` دقیق دارد (برای مسیر بدون env فقط safe fallback می‌ماند)، (ب) `ActionEnvSystemUninstall` در `EngineLoading` گیت نداشت که به `envSystemActionBlockedReasonLocked` اضافه شد و تست loading آن را `ErrUnavailable` می‌سنجد (حذف با config ناشناخته در حالت ready همچنان مجاز است)، (ج) برچسب docs برای narrow suffix به `Narrow suffix (typed host and subdomains)…` هم‌راست شد. **تست مستقل:** verdict `PASS`؛ focused/race tests روی `internal/trayui`، `internal/app`، `internal/control`، `cmd/routelatch`، `internal/tun/setup`، `internal/systemproxy/setup` سبز؛ full non-acceptance overlay ۳۳ package تست سبز و ۵ package بدون تست؛ isolated acceptance با namespace و tmpfs `/run/routelatch-tun` `133.035s` با ۲۹۵ PASS/۰ FAIL/۱۵ NOTE/۰ BLOCKED؛ تست‌های مستقل overlay برای menu coverage/dead/corrective rows، Diagnose gate/exclusivity/stop، restore StartDir/NUL/no-leak، helper config gate/operands، update no-op، dialog exit-1 stderr/cancel/overflow/no-fallback و pkexec argv/UID mapping PASS؛ تست ممنوعه/live اجرا نشد (GUI/pkexec واقعی، TUN/helper زنده، desktop proxy/autostart، public exit، GitHub download، DNS/long-reuse/hysteria2 gated cells). **checkهای نهایی پس از آخرین اصلاح:** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet` روی packageهای تغییرکرده تمیز؛ full non-acceptance overlay (`CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m` روی همهٔ packageها به‌جز acceptance) همه ok؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/trayui` ok `15.062s`؛ isolated acceptance نهایی `ok routelatch/internal/acceptance 129.281s`؛ هیچ تغییر/restart روی سرویس/TUN/desktop/proxy زندهٔ میزبان انجام نشد. **D60 — تصمیم (۲۰۲۶-۱۲-۲۹):** این batch helper/lease/schema/config migration نمی‌خواهد و هیچ فرمان دستی post-install/migration لازم ندارد؛ یادداشت انتشار `v3.1.0` بخش `Post-install / migration commands` ندارد (ارتقای عادی بسته/tarball و restart app/tray جریان معمول است). batch چون قابلیت کاربرمحور کنترل کامل tray را اضافه می‌کند minor است. **انتشار (۲۰۲۶-۱۲-۲۹):** commit `7872b0ce0544861a9a6f77d098375db25c9f097c` با annotated tag `v3.1.0` (tag object `2e6d01fa0b74763de0c525245de3716b3efb22a0`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `main` run `52421936830` روی همان commit سبز شد (attempt 3؛ دو تلاش اول به‌خاطر flakeهای timing نامرتبط `TestStopUnblocksBlockedReads` در `internal/engine` و `TestDNSServerNameChangeCancelsInflightQuery` در `internal/control` شکست خوردند و در rerun سبز شدند)، CI تگ run `52442895050` سبز شد (attempt 2؛ تلاش اول flake `TestDNSSwapCancelsInflightAndClosesOldUpstream` بود) و Release workflow run `52442895064` سبز شد؛ GitHub Release عمومی id `501833802` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.1.0، منتشرشده `2026-12-29T03:51:45Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body با tag message برابر است؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `14320839ffe830bae29893fbb45fd37e7e7b4428d00159c4d27324fcf8167276`) و باینری استخراج‌شده `RouteLatch v3.1.0`، commit `7872b0ce0544861a9a6f77d098375db25c9f097c` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.1.0` آخرین انتشار عمومی است.

**سازگاری موتور خارجی Xray با schema مسطح `26.12.22` / D90 (۲۰۲۶-۱۲-۲۸؛ گزارش کاربر؛ گزینهٔ ۲ تأییدشده در گفت‌وگو؛ پیاده‌سازی/check/بازبینی/تست مستقل و انتشار patch `v3.0.1` انجام شد).** کاربر پس از نصب `v3.0.0` گزارش کرد همهٔ exitهای pool به `unsupported`/`external_unavailable` رفتند. علت بازتولیدشده: Xray نصب‌شدهٔ `26.12.22` فرمت تودرتوی `settings.vnext`/`settings.servers` را برای VLESS/Trojan/Shadowsocks/VMess حذف کرده و تنها `settings` مسطح می‌پذیرد؛ `v3.0.0` طبق D89 فرمت قدیمی سازگار با `26.11.9` را می‌ساخت، پس process خارجی هنگام خواندن config خارج می‌شد و fail-closed همهٔ ۱۶۵ exit Xray-native را موقتاً `external_unavailable` نشان می‌داد (رکوردها پاک نشده بودند). کاربر گزینهٔ ۲ را انتخاب کرد: حداقل نسخهٔ موتور خارجی به `26.12.22` بالا برود و فقط schema مسطح تولید شود (پشتیبانی هم‌زمان دو schema لازم نیست). **پیاده‌سازی:** `internal/engine/config.go` برای هر چهار protocol فقط settings مسطح Xray `26.12.22` emit می‌کند (`address`/`port` و credential/flow/security مستقیم) و `internal/control/engine_external.go` حداقل را `26.12.22` می‌کند؛ `internal/xrayexec/config.go` کلیدهای حذف‌شدهٔ `vnext`/`servers` را در outbound refuse می‌کند؛ `internal/update/policy.go` (`MinimumVersion`) و `internal/control/ops_update.go` (`autoInstallMinimumVersion`) کف نسخه را در status و auto-install پس‌زمینه هم اعمال می‌کنند (دستکاری/نصب دستی و startup auto-install از قبل floor داشتند)؛ تست‌های engine/config_flow/external/control/xrayexec/update برای schema مسطح، gate نسخه، refusal legacy و floor به‌روز/اضافه شدند؛ هستهٔ pin‌شده/پچ‌شدهٔ TUN helper و وابستگی root module دست‌نخورده ماند و فقط `internal/xrayfixture/` به‌عنوان nested test module وابسته به Xray `26.12.22` (commit `cb0b20ee851d`) اضافه شد تا `internal/engine` و `internal/acceptance` باینری خارجی واقعی `26.12.22` بسازند (CI ماژول‌های fixture را با `GOFLAGS=` download می‌کند؛ `.github/workflows/ci.yml`)؛ `CONTRIBUTING.md`/`docs/usage.md` دستور download ماژول fixture را در build/test آفلاین دارند؛ cmd help و مستندات زندهٔ `requirements.md` (D90)، `contracts.md` (§۰/§۲.۸/§۶/§۷/§۱۱)، `architecture.md`، `usage.md`، `security.md`، `README.md` و `internal/acceptance/README.md` به‌روز شدند. **checkهای اجراشده (۲۰۲۶-۱۲-۲۸):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ full non-acceptance overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m` روی همهٔ packageها ok (engine `100.232s`)؛ acceptance ایزولهٔ namespace با tmpfs روی `/run/routelatch-tun` و حذف DAC override و fixture واقعی `26.12.22` `132.094s` با ۲۹۵ PASS/۰ FAIL/۱۵ NOTE؛ `CGO_ENABLED=1 go test -race -count=1` روی `internal/{contract,store,update,xrayexec,engine,control}` و `cmd/routelatch` سبز (engine `196.838s`)؛ fixture module با `GOFLAGS=`/`GOPROXY=off` ساخته و باینری reproducible `26.12.22` تأیید شد؛ config ۱۶۵ exit زندهٔ همین workstation با `xray 26.12.22 run -test` در temp `Configuration OK` داد (بدون credential در output و پاک‌شدن امن)؛ هیچ تغییر/restart روی سرویس/TUN/شبکهٔ زندهٔ میزبان انجام نشد. **بازبینی مستقل:** دور اول `Not ready` با یک یافتهٔ blocking (auto-install پس‌زمینه می‌توانست نسخهٔ پایین‌تر از floor نصب کند) و دو یافتهٔ non-blocking (تست لغو auto-install skip می‌شد و docs/cache fixture/GI flags)؛ هر سه رفع شدند و focused re-review verdict `Ready` داد؛ تنها observation غیرمسدودکننده: auto-install پس‌زمینه release زیر floor را بی‌صدا skip می‌کند ولی status دلیل را نشان می‌دهد (fail-closed، بدون نقص عملکردی). **تست مستقل:** verdict `Pass for requested fix`؛ با real Xray `26.12.22` و ۲۷ synthetic record از هر چهار protocol (شامل flow/REALITY/XHTTP/SS2022/cipherها) config مسطح، `xray run -test` = OK، child واقعی healthy؛ TCP/UDP loopback برای VLESS/Trojan/Shadowsocks/VMess عبور کرد؛ 26.11.9 و 26.12.21 fail-closed با `failure=gate` و no-direct-fallback (HTTP 502 pool_unavailable) شدند؛ help/docs min version درست؛ fixture reproducible و root overlay/TUN دست‌نخورده؛ تست‌های focused پس از رفع floor و auto-install refusal/cancel هم PASS؛ gapهای اعلام‌شده: full acceptance/GitHub نصب زنده/host TUN/public exit/tray اجرا نشدند. **D60 — تصمیم (۲۰۲۶-۱۲-۲۸):** چون حداقل نسخهٔ موتور خارجی بالا رفته، برای instanceهایی که external Xray قدیمی‌تر از `26.12.22` دارند یک اقدام دستی لازم است؛ یادداشت انتشار `v3.0.1` بخش `## Post-install / migration commands` دارد و فقط `routelatch update install xray` (با همان user/data-dir صاحب state؛ `--data-dir` در صورت استفاده) و سپس restart عادی/`systemctl --user restart routelatch.service` برای opt-in service را scope می‌کند؛ helper/TUN/state/config migration لازم نیست و اگر Xray از قبل `26.12.22`+ باشد هیچ فرمانی لازم نیست. **انتشار (۲۰۲۶-۱۲-۲۸):** commit `4eb64a698081996422bf005ecd737c53f2c0b21d` با annotated tag `v3.0.1` (tag object `69707a199c9936f76583ef5edf920e4a9de86388`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `52327221692` روی `main`، CI تگ `52328744364` و Release workflow `52328744324` سبز شدند؛ GitHub Release عمومی id `501101086` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.1، منتشرشده `2026-12-28T15:52:01Z`) با ۱۷ دارایی، بدون draft/prerelease، منتشر شد؛ body با tag message منطبق و شامل بخش شرطی `Post-install / migration commands` است؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `adbeecfb445d4c29ad8718de6241f02c109a4da7fd3822ddc2d3a5d5e1b790e2`) و باینری استخراج‌شده `RouteLatch v3.0.1`، commit `4eb64a698081996422bf005ecd737c53f2c0b21d` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.0.1` آخرین انتشار عمومی است.

**اولویت diagnose/recheck دستی بر تشخیص خودکار همان مقصد (۲۰۲۶-۱۲-۲۸؛ درخواست کاربر؛ گزارش «Recheck → نوتیف Failed: state_locked ولی نتیجه کمی بعد»؛ تصمیم تأییدشده در گفت‌وگو: گزینهٔ اولویت دستی؛ پیاده‌سازی/تست/بازبینی کامل؛ منتشرشده با patch `v3.0.2`).** بررسی کد نشان داد `state_locked` این مسیر قفل فایل نیست: `runManual` و jobهای خودکار D61/D81/D85/D86 برای یک مقصد از همان `lastProbe`/`inflight` و probe engine مشترک استفاده می‌کنند؛ cooldown یا probe خودکارِ در حال اجرا (به‌ویژه HTTP خودکار D85/D86 با کلید `https|` جدا از `targetKey` که در engine با همان kind برخورد می‌کرد) recheck دستی را رد یا در میانهٔ مسیر متوقف می‌کرد و همان job خودکار چند لحظه بعد شاهد را در proposal ثبت می‌کرد. **تصمیم تأییدشدهٔ کاربر (بازنگری D81/A26 و الحاق به D85/D86/A30/A31):** diagnose/recheck دستی برای یک مقصد بر کار خودکار همان مقصد اولویت دارد؛ candidateهای صف حذف و probe خودکار در جریان cancel و منتظر آزادشدن gate مشترک می‌ماند؛ cooldown خودکار مانع probe دستی نیست؛ cooldown ۶۰ثانیه‌ای بین خودِ فرمان‌های دستی حفظ می‌شود و تا پایان آن پنجره هیچ job خودکار همان مقصد پذیرفته یا اجرا نمی‌شود؛ `CancelOnPolicyChange` در حین انتظار دستی هم آن را cancel می‌کند و probeهای خودکار `TriggerFailure` در engine cooldown ثبت نمی‌کنند و probe canceled یا کند cooldown را از زمان شروع probe حساب می‌کند. کلید/cooldown مجزای job HTTP از D61/D81 و رفتار صف‌شدن D61 پشت D85 حفظ شد. **پیاده‌سازی:** `internal/diagnostics/manager.go` (کلید `manual|` برای cooldown دستی، `manualWaiting`/preempt/cancelEpoch/cond Broadcast و رد خودکار در پنجرهٔ دستی)، `internal/diagnostics/https.go` (همان رد دستی برای SubmitDirectHTTPS بدون حذف جدایی کلید HTTP)، `internal/probes/engine.go` (عدم ثبت cooldown برای destination probe با TriggerFailure، حذف cooldown probe canceled، ثبت از زمان شروع)، تست‌های `internal/diagnostics/manual_priority_test.go` و `internal/probes/probes_test.go`، و مستندات زندهٔ `README.md`، `docs/{requirements,contracts,architecture,security,usage}.md` و helpِ `proposals recheck`/`diagnose`. **یافته‌های بازبینی/تست مستقل دور اول و رفع:** (۱) `Disable` می‌توانست در حین انتظار دستی entry خودکار را حذف کند پیش از unwind واقعی worker و probe دستی با engine in-flight شکست بخورد؛ اکنون `active` تا پایان worker cleanup نگه داشته می‌شود، `Disable`/preempt آن را cancel می‌کند، `autoInflightLocked` شامل active است و worker cleanup Broadcast می‌کند؛ `manualWaiting` شمارشی شد و تست‌های fake/real-engine برای Disable و صف/در حال اجرا اضافه شدند. (۲) اختلاف cooldown مرحله‌ای engine با cooldown دستی می‌توانست probe چندمرحله‌ای دستی را در مرحلهٔ بعدی با `ErrProbeCooldown` نیمه‌کاره رد کند؛ `runManual` پس از ثبت inflight دستی و پیش از مراحل، `ClearDestinationCooldown` را روی engine صدا می‌زند (همهٔ cooldownهای per-kind مقصد پاک می‌شوند). (۳) `releaseProbe` برای probeهای مقصد از زمان شروع/بدون cooldown در cancel و failure است، اما برای transport/egress رفتار قبلی completion-time را حفظ می‌کند؛ قرارداد `contract/probe.go` و `docs/contracts.md` با TriggerFailure probeهای مقصد شامل مراحل D85/D86 هم‌راستا شد. (۴) assertionهای تست‌های قبلی که cooldown دستی را زیر کلید قدیمی می‌خواندند به `manualProbeKey` اصلاح شدند؛ A05 acceptance از انتظار conflict پس از cooldown دستی (۳s تست) به موفقیت داخل پنجرهٔ قدیمی ۶۰ثانیه‌ای engine به‌روز شد و F2 README هم اصلاح شد؛ ثبت مشاهدهٔ timeout طبق D81 همچنان مستقل از صف/cooldown است چون job خودکار نیست. **checkهای اجراشده تا این لحظه:** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` و `CGO_ENABLED=0 go build ./...` سبز؛ `go test -race -count=1 ./internal/{diagnostics,probes,control,trayui,proposals}` سبز؛ `go test -count=1 -v ./internal/acceptance/` در namespace ایزوله با tmpfs `/run/routelatch-tun` **PASS در ۱۳۳٫۱s**؛ full non-acceptance overlay همهٔ packageها ok به‌جز flake `TestDNSSwapCancelsInflightAndClosesOldUpstream` که isolated در ۰٫۰۱۶s سبز شد (در اجرای اول full هم همان package ok بود). **بازبینی/تست مستقل متمرکز روی رفع‌ها:** بازبینی مستقل verdict **Ready** داد (بدون یافتهٔ Blocking/Important؛ یافتهٔ Minor ثبت مشاهدهٔ timeout عمداً طبق D81 مستقل از صف/cooldown حفظ شد چون job خودکار نیست)؛ تست مستقل متمرکز **Pass** بود: real-engine Disable scenario دیگر `state_locked`/in-flight نمی‌دهد، `go test -race ./internal/diagnostics ./internal/probes -count=5` و تست‌های D85/D86 coexist سبز، acceptance `TestEndToEnd` در namespace ایزوله **PASS در ۶۶٫۸۰s** (A05 conflict داخل cooldown دستی و سپس موفقیت داخل پنجرهٔ قدیمی ۶۰ثانیه‌ای engine)، modified tracked files صفر؛ در اجرای خودمان هم `go test ./cmd/routelatch` isolated **ok ۲۸٫۰۰۹s** و full non-acceptance overlay packageها سبز شدند (تست مستقل `TestAppModeRealEnginePortConflict` را در اجرای هم‌زمان timeout دید که با اجرای isolated/package ما سبز است). **انتشار (۲۰۲۶-۱۲-۲۸; completed):** commit `cdcdbe4fb4438c260c26768c9a9e6bf37d55a65e` با annotated tag `v3.0.2` (tag object `045a6e2e8a89d78881bb60c2c5cc0e3109b32e4c`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote push شد؛ CI `main` run `52362437410`، CI تگ run `52365711677` و Release workflow `52365711834` سبز شدند؛ GitHub Release id `501354111` با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body با tag message برابر بود؛ tarball amd64 دانلودشده با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`) و باینری استخراج‌شده `RouteLatch v3.0.2`، commit `cdcdbe4fb4438c260c26768c9a9e6bf37d55a65e` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.0.2` آخرین انتشار عمومی است.**

**حذف موتور مسیریابی embedded و اجرای همیشهٔ موتور خارجی Xray / D89 (۲۰۲۶-۱۲-۲۸؛ درخواست کاربر؛ تصمیم‌های تأییدشده در گفت‌وگو؛ پیاده‌سازی/تست/بازبینی و انتشار major `v3.0.0` انجام شد).** کاربر تصمیم قدیمی «`engine.external` فقط با TUN خاموش و `udp_mode=off`» را رد کرد و خواست همیشه موتور خارجی قابل‌آپدیت استفاده شود و موتور داخلی مسیریابی حذف شود. تصمیم‌های تأییدشده: (۱) فقط موتور مسیریابی embedded حذف می‌شود و سرویس جداگانهٔ TUN با هستهٔ pin‌شده/پچ‌شده و `CAP_NET_ADMIN` خودش باقی می‌ماند؛ (۲) پاریتی کامل TCP+UDP و DNS-through-pool با موتور خارجی؛ (۳) نصب خودکار Xray در شروع/آپگرید وقتی باینری نیست، با کانال تأییدشدهٔ فعلی GitHub (digest/اندازه/smoke test) و در صورت شکست/offline رفتار fail-closed در شروع + retry پس‌زمینهٔ bounded با rate-limit/backoff؛ بدون restart خودکار engine و بدون fallback داخلی؛ (۴) با toggle شدن TUN، config موتور خارجی بازتولید و process کوتاه ری‌استارت می‌شود تا `sockopt.interface` به interface فیزیکی bind شود و شکست bind/ری‌استارت fail-closed است؛ (۵) حذف کلید `engine.external` از config/CLI/tray/help با migration configهای قدیمی و schema bump، و `status.engine` همیشه `mode=external`؛ (۶) به‌روزرسانی نسخه‌های جدیدتر Xray همچنان opt-in فعلی `updates.auto_install` است. مرزهای امنیتی/پروژه حفظ می‌شوند: proof خارجی `accepted` است نه اثبات مقصد، no direct fallback، D21، private state، و TUN helper root-owned. **پیاده‌سازی:** موتور فقط process خارجی Xray را برای outboundهای Xray-native به‌کار می‌گیرد (`internal/engine/{engine,external,udp,socks_udp}.go`)؛ `internal/control/engine_external.go` گیت/status/جایگزینی bypass runtime را دارد؛ `internal/control/engine_install.go` نصب خودکار ۴۵ثانیه‌ای شروع و retry پس‌زمینهٔ bounded (حداکثر ۵ شکست شامل شروع؛ ۱/۲/۴/۸ دقیقه؛ بدون زمان‌بندی وقتی installer نیست یا ریشه غیرنوشتنی است) را مدیریت می‌کند؛ `ops_tun.go` با `external_loop_risk` fail-closed، جایگزینی process پیش از توقف قبلی و حفظ bypass قبلی در شکست re-enable زنده؛ `internal/xrayexec/{config,runtime}.go` تولید config با `sockopt.interface`، فایل خصوصی `external/xray.json` (۰۶۰۰ در پوشهٔ ۰۷۰۰)، staging خصوصی `.xray-next.json` و promote اتمیک پس از readiness، پاک‌کردن مالکیت‌محور با هش محتوا تحت قفل مشترک هر `ConfigDir`، حذف روی خروج غیرمنتظرهٔ child، `Pdeathsig=SIGKILL` برای کشته‌شدن child با parent و پاک‌سازی فایل جامانده در شروع سرویس بعدی؛ UDP از همان handoff SOCKS احرازشدهٔ loopback هر exit؛ DNS-through-pool بدون exclusion قبلی؛ schema/state ۳ با پذیرش `engine_external` قدیمی در حافظه و حذف در نوشتن بعدی (`internal/contract/state.go`، `internal/store/store.go`، تست migration)؛ حذف `engine.external` از CLI/tray/menu/help و `status.engine` همیشه `mode=external`؛ acceptance harness باینری جداگانهٔ upstream `xray` را می‌سازد و مستندات زندهٔ `README.md`، `requirements.md` (D73/D74/D89)، `contracts.md`، `architecture.md`، `usage.md`، `security.md` و `internal/acceptance/README.md` به‌روز شدند. **checkهای اجراشده (۲۰۲۶-۱۲-۲۸):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ overlay کامل `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` سبز (۳۸ package بدون acceptance و `internal/acceptance` جداگانه 133.438s، ۲۹۵ PASS/۰ FAIL/۱۵ NOTE)؛ acceptance روی namespace ایزوله با tmpfs روی `/run/routelatch-tun` و حذف DAC override اجرا شد تا TUN زندهٔ میزبان دست‌نخورده بماند؛ `CGO_ENABLED=1 go test -race -count=1` روی `internal/{contract,store,update,xrayexec,engine,frontend,control,trayui}` و `cmd/routelatch` سبز؛ تست‌های تازه: shared-dir replacement success/rollback، race قدیمی cleanup/promotion (`TestOldCrashCleanupCannotDeleteReplacementConfig`)، خروج غیرمنتظره، parent SIGKILL، stale cleanup، startup cleanup و TUN re-enable. **بازبینی مستقل:** دور اول `Not ready` برای lifecycle فایل config/TUN replacement و orphan شدن child/config روی SIGKILL؛ همه رفع و تست‌های واقعی runtime اضافه شدند؛ بازبینی تکمیلی یک TOCTOU بین cleanup قدیمی و promotion پیدا کرد که با قفل مشترک `ConfigDir` و تست هم‌زمانی رفع شد؛ بازبینی مستقل تازه verdict `Ready with findings` داد: فقط دو نکتهٔ غیرمسدودکنندهٔ API سطح `xrayexec.Runtime` (هم‌زمانی مستقیم API خارج از مسیر محصول) باقی ماند و reviewer تست‌های focused `-race` شامل تست TOCTOU را ۱۰ بار اجرا کرد. **تست مستقل:** دور اول `PASS with gaps` و کشف orphan child/config روی SIGKILL؛ دور تکمیلی `PASS with gaps` پس از رفع: باینری تازه و real external Xray در namespace، SIGKILL parent باعث مرگ child و پاک‌شدن stale config در restart/stopped startup شد، خروج غیرمنتظره child فایل را حذف کرد، stop graceful همه را پاک کرد، replacement success/failure/old Stop/old crash canonical را حفظ کرد، و migration/`engine.external` refusal بررسی شد؛ gapهای اعلام‌شده: host TUN واقعی، GitHub auto-install زنده، public exit و tray فیزیکی اجرا نشدند. **D60 — تصمیم (۲۰۲۶-۱۲-۲۸):** این batch helper/lease/wire/unit/packaging را تغییر نمی‌دهد و migration schema/config خودکار است؛ هیچ فرمان دستی post-install لازم نیست، پس یادداشت انتشار `## Post-install / migration commands` ندارد (نصب بسته/tarball و restart سرویس/tray جریان عادی است). **انتشار (۲۰۲۶-۱۲-۲۸):** commit `ba099cd0256b5fa00d0c227ded26b305e2529b1f` با annotated tag `v3.0.0` (tag object `4bec2c90bd5afa9997f79f0d6d28fcc56ee04511`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `52215170182` روی `main` و CI تگ `52216254183` سبز شدند؛ Release workflow run `52216254212` موفق شد و GitHub Release عمومی id `500305758` (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.0، منتشرشده `2026-12-28T03:30:18Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `d5f279a56e80308986e6387c98fa16da9bc1c9a9e939ec545ce5a3bf61abf641`) و باینری استخراج‌شده `RouteLatch v3.0.0`، commit `ba099cd0256b5fa00d0c227ded26b305e2529b1f` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v3.0.0` آخرین انتشار عمومی است.


**operand پیش‌فرض قانون suffix بر پایهٔ eTLD+1 و `--narrow` / R50 (D88؛ ۲۰۲۶-۱۲-۲۷؛ درخواست کاربر؛ مشخصات تأییدشده در گفت‌وگو؛ پیاده‌سازی/تست/بازبینی و انتشار minor `v2.4.0` انجام شد).** کاربر گزارش کرد افزودن `developers.googleapis.com` به‌صورت suffix همان host را ذخیره می‌کند، در حالی که انتظار داشت `googleapis.com` به‌عنوان دامنهٔ اصلی ثبت شود تا بقیهٔ زیردامنه‌ها هم پوشش بگیرند. تصمیم‌های تأییدشده: (۱) این قاعده روی همهٔ مسیرهای ساخت suffix اعمال شود (`rules add --kind domain_suffix`، `bypass add --kind domain_suffix`، `rules set-kind ... suffix` و `proposals.accept rule_kind=domain_suffix` که D34 را بازنگری می‌کند)؛ (۲) پیش‌فرض eTLD+1 باشد و راه صریح `--narrow` (CLI) / `narrow_suffix` (request additive) / انتخاب Narrow در منوی ترمینال برای نگه‌داشتن operand تایپ‌شده بماند، در حالی که Convert to domain suffix در tray پیش‌فرض eTLD+1 را می‌فرستد؛ (۳) چون PSL خودِ `googleapis.com` را در بخش private دارد، مرزهای private PSL در استخراج نادیده گرفته شوند و فقط بخش ICANN مرز باشد (`developers.googleapis.com` → `googleapis.com`، `user.github.io` → `github.io`، `raw.githubusercontent.com` → `githubusercontent.com`، و entry تودرتو مثل `s3.amazonaws.com` → `amazonaws.com`)؛ (۴) پاسخ فقط `normalized`/operand ذخیره‌شده را نشان دهد و notice اضافه‌ای برای گشادشدن ساخته نشود؛ قانون‌های ذخیره‌شدهٔ موجود مهاجرت نمی‌شوند. پیاده‌سازی: `internal/routing/suffix.go` (استخراج ICANN-only با fallback موجود)، `internal/control/ops_rules.go`/`ops_bypass.go`/`protocol.go`/`service.go` (`normalizeSuffixPolicy` مشترک، `NarrowSuffix` additive)، `cmd/routelatch/commands.go`/`menu.go`/`help.go` (پرچم `--narrow` و prompt انتخاب در منوی ترمینال)، تست‌های routing/control/cmd/acceptance و مستندات `requirements.md` (D34/D51/D88)، `contracts.md`، `usage.md`، `README.md`، `architecture.md` و `security.md`. **checkهای اجراشده (۲۰۲۶-۱۲-۲۷):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ overlay کامل `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` سبز (acceptance 132.417s)؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/routing ./internal/control ./cmd/routelatch ./internal/trayui` سبز. تست‌های تازه: استخراج eTLD+1 و entryهای private/تودرتو/unknown-TLD، `--narrow` و URL/case/dot، reuse/refusal در rules/bypass/set-kind/proposal، مشترک‌بودن مسیر derivation. **تست مستقل (۲۰۲۶-۱۲-۲۷):** PASS؛ CLI/service واقعی با temp data-dir، درخواست خام JSON با `narrow_suffix`، تطبیق policy برای زیردامنه‌های هم‌خانواده و منوی ترمینال در pty روی باینری ساخته‌شده بررسی شدند؛ tray GUI کلیک فیزیکی و live public-exit اجرا نشدند و به‌عنوان gap گزارش شدند. **بازبینی مستقل (۲۰۲۶-۱۲-۲۷):** دور ۱ `Not ready` فقط به‌خاطر دو ناسازگاری مستندات زنده (تناقض D34 و توصیف entryهای private تودرتو) و چند نکتهٔ غیرمسدودکننده؛ همه رفع و تست‌های پوششی اضافه شدند. بازبینی تکمیلی `Ready with findings` با تنها یک اصلاح متنی باقی‌مانده (`برابر ICANN eTLD+1`) داد که اعمال و متن‌ها/تست‌های focused دوباره تأیید شدند؛ هیچ یافتهٔ رفتاری/کد باز نماند. **انتشار (۲۰۲۶-۱۲-۲۷):** commit `3e5b8b591d92424afddf7c5e3da22fda084af3eb` با annotated tag `v2.4.0` (tag object `d358d9f07d2a292bd7e3062362a64fbcd9a1dd2e`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `52098431332` روی `main` در تلاش اول فقط در timeout نامرتبط `TestDNSServerNameChangeCancelsInflightQuery` (`internal/control`) شکست خورد و پس از rerun سبز شد؛ CI تگ `52100044781` سبز شد؛ Release workflow run `52100044740` موفق شد و GitHub Release عمومی id `499471496` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.4.0، منتشرشده `2026-12-27T11:22:33Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `f4eb8effe9d8f5d4cf0d7ced5d4eaa826b3559e9d1b4c9ebe1a65bcc39c4df70`) و باینری استخراج‌شده `RouteLatch v2.4.0`، commit `3e5b8b591d92424afddf7c5e3da22fda084af3eb` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v2.4.0` آخرین انتشار عمومی است.

**هینت `transient` برای نوتیف پیشنهاد جدید / R49 (پیگیری D87/A32؛ ۲۰۲۶-۱۲-۲۷؛ درخواست کاربر؛ پیاده‌سازی/تست/بازبینی و انتشار patch `v2.3.1` انجام شد).** کاربر پس از `v2.3.0` پرسید آیا می‌توان مقصد نوتیف را از تاریخچه/لاگ میزبان حذف کرد؛ بررسی read-only روی این workstation (Plasma 6.7.5) نشان داد تاریخچهٔ نوتیف در Plasma 6 فقط در حافظه است (KDE bug 486483)، `~/.config/plasmanotifyrc` برای routelatch `ShowInHistory=false` دارد و در journald و فایل‌های config/local-share/cache اثری از متن نبود؛ API پاک‌کردن کل تاریخچه در Plasma 6 وجود ندارد (KDE bug 517489) و هینت `transient` در Plasma فعلی قابل اتکا نیست (KDE bug 523525). کاربر گفت برای Plasma کاری لازم نیست، پنهان‌کردن از دیمن لازم نیست و فقط هینت را بدهد؛ در شفاف‌سازی انتخاب کرد هینت فقط برای نوتیف‌های پیشنهاد جدید اضافه شود. پیاده‌سازی: `notifyWithActionsContext` پارامتر `transient` صریح می‌گیرد؛ `NotifyContext` مقدار false و مسیر tray با `proposalNotificationTransient(note)` از روی `!note.Persistent && len(note.Actions) > 0` انتخاب می‌کند (پس حتی با dispatcher در دسترس نبودن و attach نشدن دکمه‌ها، نوتیف پیشنهاد transient می‌ماند)؛ `notificationHints` نوتیف نتیجه و هشدار ماندگار را بدون تغییر نگه می‌دارد و فقط برای پیشنهاد `desktop-entry` + `transient=true` می‌دهد. تست‌های `TestNotificationHintsPersistentVersusNormal` و `TestProposalNotificationTransientSelection` و مستندات live (README/requirements/contracts/architecture/security/usage) به‌روزرسانی شدند. **checkها/بازبینی (۲۰۲۶-۱۲-۲۷):** `gofmt` خالی، `git diff --check` تمیز، overlay `go vet ./...` تمیز، overlay full `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همه ok (acceptance 133.357s)، `CGO_ENABLED=1 go test -race` روی تست‌های notification/tray lifecycle گذشت، تست disposable `dbus-run-session` با mock سرویس نوتیف هینت `transient=true` را برای proposal و نبودش را برای نتیجه/هشدار ماندگار روی D-Bus تأیید کرد؛ بازبینی مستقل read-only دو یافتهٔ Low (پوشش تست wiring و مسیر dispatcher unavailable) داد که هر دو رفع و در follow-up تأیید شدند (verdict نهایی Ready؛ nits مستندات/چک‌لیست رفع شد). **نتیجه/انتشار (۲۰۲۶-۱۲-۲۷):** commit `f0897812fa883ab114120dcdfd235390ca03bcb6` با annotated tag `v2.3.1` (tag object `96ab46395481dd7dbca5866a33e19aedd993ccf1`، `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `main` run `52070945221` سبز شد؛ CI تگ run `52076929704` در تلاش اول فقط در timeout نامرتبط `TestDNSServerNameChangeCancelsInflightQuery` (internal/control، بدون تغییر در این diff) شکست خورد و پس از rerun سبز شد (همان تست محلی ۱۰ بار و full suite سبز بودند)؛ Release workflow run `52076929790` موفق شد و GitHub Release عمومی id `499307966` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.3.1، منتشرشده `2026-12-27T07:55:35Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `80791b58770f985dbcf1668349cad2ac2edb7a6a3d9379d217f8f4b09bd3a2a3`) و باینری استخراج‌شده `RouteLatch v2.3.1`، commit `f0897812fa883ab114120dcdfd235390ca03bcb6` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v2.3.1` آخرین انتشار عمومی است.

**اعلان دسکتاپ پیشنهاد جدید با دکمه‌ها و تشخیص سریع / R48 (D87/A32؛ ۲۰۲۶-۱۲-۲۷؛ درخواست کاربر؛ پیاده‌سازی/تست/بازبینی و انتشار minor `v2.3.0` انجام شد).** کاربر خواست هر وقت پروپوزال جدید آمد نوتیف دسکتاپ بیاید و دکمه‌های همان حالت‌های مجاز منوی پیشنهاد روی همان نوتیف باشند؛ در گفت‌وگوی شفاف‌سازی تصمیم‌ها ثبت شد: نوتیف معمولی غیرماندگار، تشخیص سریع ~۲ثانیه‌ای با شمارندهٔ additive `status.diagnostics.pending_proposals` (پشتیبانی payload قدیمی)، اعلان یک‌بارهٔ pendingهای موجود در شروع tray و هر pending جدید (و اعلان مجدد اگر همان ID بعداً تازه pending شد)، متن زندهٔ دارای مقصد `New route proposal: <destination>` / `New unroute proposal: <destination>` با برچسب redacted، دکمه‌های Accept/Accept as domain suffix (فقط route hostname مجاز)/Reject/Recheck (بدون Recheck برای unroute؛ route redacted بدون Accept/suffix و unroute redacted با Accept)، و استثنای صریح D21 فقط برای همین نمایش حافظه‌ای: RouteLatch هیچ‌جا مقصد را log/state/backup/launch log نمی‌کند، notifier بدنهٔ actionable را برای dedupe نگه نمی‌دارد، نگاشت دکمه‌ها فقط تا نمایش Action/Target/labelهای sanitize‌شده را در حافظه دارد و با ActionInvoked/NotificationClosed/Close آزاد می‌شود؛ سرویس نوتیف میزبان تاریخچهٔ خودش را دارد. پیاده‌سازی: `internal/proposals` شمارش PendingCount شامل route و unroute؛ `internal/control/ops_status.go` شمارندهٔ additive؛ `internal/trayui` تشخیص سریع/refresh فوری proposals.list از poll دوثانیه‌ای، ساخت نوتیف و دکمه‌ها، مسیر ClickAction، guard سخت‌گیرانهٔ pending و رد خاموش stale (فقط پیام‌های ثابت stale، نه cooldown/in-flight یا rule-not-found)، رفع race ثبت نگاشت پیش از پردازش سیگنال؛ `internal/app` ارسال D-Bus با actions، صف FIFO proposal بدون حذف ثابت، حذف صف در Close، فیلتر sender `org.freedesktop.Notifications` و آزادسازی نگاشت. مستندات زندهٔ requirements/contracts/architecture/security/usage/README به‌روز شدند. **checkهای اجراشده (۲۰۲۶-۱۲-۲۷):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همهٔ packageها ok (acceptance ~132s)؛ `CGO_ENABLED=1 go test -race -count=1` روی `internal/trayui`/`internal/control`/`internal/proposals` سبز و `internal/app` پس از flake شناخته‌شدهٔ `TestSessionBusHandshakeHonoursDeadline/tray_probe` (isolated rerun PASS) سبز؛ تست D-Bus disposable روی `dbus-run-session` خصوصی برای Notify با actions و سیگنال ActionInvoked و فیلتر sender PASS (فایل موقت حذف شد). **بازبینی مستقل:** چند دور read-only انجام شد؛ یافته‌های Blocking/Important دور اول (شمارش unroute، دکمه‌های stale با نوتیف/LastAction، race ثبت نگاشت، drop صف ۳۲تایی، تخلیهٔ صف در Close، sender filter، doc.go) و سپس یافته‌های Important/Minor دور دوم (stale در پنجرهٔ refresh بین snapshot و سرویس، هم‌ترازی A32/checkها) و Medium دور سوم (تفکیک stale از cooldown/in-flight/rule-not-found) رفع شدند؛ بازبینی تأیید نهایی `no remaining concrete findings` داد. **محدودیت/قدم بعد:** آزمون تعاملی واقعی دسکتاپ/کلیک فیزیکی دکمه‌های نوتیف روی Plasma انجام نشد؛ D-Bus روی bus خصوصی با mock بررسی شد. اشتراک‌گذاری واقعی tray GUI آزمون نشد. **نتیجه/انتشار (۲۰۲۶-۱۲-۲۷):** commit `cc151ea3445b6f669af27e6494af1867494658f1` با annotated tag `v2.3.0` (tag object `aceb7f75eb16a71633e995379b99500b759d5aa3`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `52065868571` روی `main` و CI تگ `52066539794` سبز شدند؛ Release workflow run `52066539772` موفق شد و GitHub Release عمومی id `499240984` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.3.0، منتشرشده `2026-12-27T06:14:50Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `2fc7517a41567993850f9b267689c04fd7eefe97e9ba9ec1e32ec17a087436df`) و باینری استخراج‌شده `RouteLatch v2.3.0`، commit `cc151ea3445b6f669af27e6494af1867494658f1` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ در آن زمان `v2.3.0` آخرین انتشار عمومی شد.
**پیشنهاد از شکست انتقال TLS مستقیم با تأیید pool / R47 (D86/A31؛ ۲۰۲۶-۱۲-۲۷؛ درخواست کاربر در گزارش Vimeo؛ مشخصات تأییدشده در گفت‌وگو؛ پیاده‌سازی/تست/بازبینی و انتشار minor `v2.2.0` انجام شد).** کاربر گزارش کرد باز کردن لینک player.vimeo.com در مرورگر با وجود افزودن دستی ruleهای vimeo.com/vimeocdn.com پیشنهاد نمی‌سازد و همهٔ خطاها لزوماً ۴۰۳ نیستند. بررسی نشان داد در شبکهٔ کاربر این دامنه‌ها با DNS آلوده/SNI blackhole به TCP موفق ولی TLS timeout یا EOF/reset می‌رسند؛ D85 فقط ۴۰۳/۴۵۱ مستقیم با تأیید pool را می‌پذیرد، D61/D81 فقط timeout مستقیم را (با تأخیر و بدون تأیید pool) پیشنهاد می‌کند و EOF/reset در TLS طبق قرارداد `tls_failure` غیرشاهد است. تصمیم تأییدشدهٔ کاربر: (۱) پوشش شکست انتقال TLS مستقیم (timeout/EOF/reset/premature close پس از TCP موفق، نه TLS alert/گواهی/پروتکل/نسخه/record نامعتبر) و پیشنهاد فقط پس از تأیید فقط‌خواندنی TLS+HTTP از مسیر pool؛ (۲) حفظ کامل رفتار timeout فعلی D61/A26 و افزودن شاهد جدید additive pool-confirmed. شاهد جدید `direct_tls_blocked` با outcome `tls_blocked`، policy version/fence/cooldown/queue/cancel/D21/exclusionهای D85 است؛ `diagnose`/`recheck` برای TLS transport close/reset/premature close یک `pool_http` تأییدی اجرا می‌کنند و `pool_not_accessible` برمی‌گردانند؛ timeout دستی D61 دست‌نخورده می‌ماند؛ `close_notify` که Go آن را EOF می‌کند premature close پذیرفته است. **پیاده‌سازی:** `contract/probe.go` (Outcome `tls_blocked`، Evidence `direct_tls_blocked`)، `probes/measure.go` (طبقه‌بندی مثبت transport timeout/EOF/reset/premature close و رد alert/cert/protocol/record؛ حفظ timeout D61)، `diagnostics/{https,manager}.go` (تأیید pool فقط‌خواندنی مشترک/نسخه‌دار، branch خودکار و مسیر دستی `direct_tls`→`pool_http`، note/revalidation/cancel)، `proposals/proposals.go` (اعتبارسنجی evidence)، help/CLI text و تست‌های probes/diagnostics/proposals/control/help، و به‌روزرسانی مستندات زنده requirements/contracts/architecture/security/usage/README. **checkهای اجراشده (۲۰۲۶-۱۲-۲۷):** `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ overlay `go vet ./...` تمیز؛ overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همهٔ packageها ok (acceptance ۱۳۳٫۱۸۳s)؛ `CGO_ENABLED=1 go test -race -count=1` روی probes/diagnostics/proposals/control/cmd/frontend/pool سبز؛ تست‌های جدید targeted با ۲۰ تکرار سبز؛ پس از رفع یافته‌های بازبینی، focused tests و overlay suite/race دوباره سبز. تأیید offline با fixtureهای محلی TLS/HTTP و pool مصنوعی بود؛ درخواست زندهٔ مرورگر/exit عمومی/سرویس نصب‌شده اجرا نشد و سرویس زندهٔ v2.1.0 دست‌نخورده ماند. **بازبینی مستقل:** دور اول `Ready with findings` با سه یافتهٔ Low (ابهام help بین timeout دستی D61 و تأیید pool D86؛ چند جمله/کامنت D85-only؛ مستندنبودن `close_notify` به‌عنوان premature close) و چند شکاف پوششی؛ همه رفع و تست‌ها و کامنت‌ها/مستندات هم‌تراز شدند؛ تأیید کوتاه بازبین verdict `Ready` با بدون یافتهٔ باقی‌مانده داد. **نتیجه/انتشار (۲۰۲۶-۱۲-۲۷):** commit `003217009eafd759ce676b91a4d78add46df5ae4` با annotated tag `v2.2.0` (tag object `e2c181c8791936a6c8908f935e1b9cdd8bb1ea84`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `52011843369` روی `main` و CI تگ `52012620311` سبز شدند؛ Release workflow run `52012620366` موفق شد و GitHub Release عمومی id `498894110` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.2.0، منتشرشده `2026-12-26T21:49:02Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body برابر یادداشت‌های بازبینی‌شدهٔ v2.2.0 است. tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `ca22fa8116797634f374e6106688bf7105202f5cdd610b1ac718675ae98f30f5`) و باینری استخراج‌شده `RouteLatch v2.2.0`، commit `003217009eafd759ce676b91a4d78add46df5ae4` و build date `2023-11-14T22:13:20Z` را گزارش کرد. در زمان انتشار مشخص شد diff از `v2.1.0` هیچ تغییر helper/wire/lease/package/data/schema/config ندارد، پس طبق D60 بخش `Post-install / migration commands` لازم نبود. **قدم بعد:** ندارد؛ در آن زمان `v2.2.0` آخرین انتشار عمومی شد.
**پیشنهاد از HTTP ۴۰۳/۴۵۱ مستقیم با تأیید pool / R46 (D85/A30؛ ۲۰۲۶-۱۲-۲۶؛ درخواست کاربر؛ مشخصات تأییدشده در گفت‌وگو؛ پیاده‌سازی/تست/بازبینی و انتشار minor `v2.1.0` انجام شد).** کاربر گزارش داد در مرورگر پاسخ‌های ۴۰۳ openrouter.ai دیده ولی پیشنهادی ساخته نشده؛ پس از بررسی §۳.۵ و بررسی زندهٔ سرویس (targeted/diagnostics فعال/tun on/no rule)، مشخص شد HTTP status طبق طراحی شاهد نیست و برای HTTPS بدون MITM قابل مشاهده نیست. تصمیم‌های تأییدشدهٔ کاربر: (۱) روش تشخیص «هر دو» — probe خودکار روی اتصال direct دامنه:443 و نیز `diagnose`/`recheck` دستی؛ (۲) پیشنهاد فقط با تأیید probe دوم از مسیر pool ساخته شود (قابل‌دسترس = TLS کامل + هر پاسخ HTTP غیر۴۰۳/۴۵۱، حتی 404)؛ (۳) اولین مشاهده کافی است؛ (۴) شاهد ۴۰۳ و ۴۵۱. مشخصات در `requirements.md` D85/A30، `contracts.md §۳.۵/§۶.۱/§۶.۳/§۷.۱` و `architecture.md §۵` ثبت شد؛ پیاده‌سازی/tests/checkها و بازبینی مستقل در ادامهٔ همین ردیف به‌روز می‌شود. **پیاده‌سازی:** `ProbeDirectHTTP`/`ProbePoolHTTP` با TLS معتبر/SNI و `GET /` حداقلی ثابت (فقط status line، حداکثر ۴ پاسخ interim)؛ `PreviewPoolDialer` فقط‌خواندنی در `internal/pool` و `fencedPool`/`previewPolicyConn` در control؛ job/cooldown مجزای HTTP در diagnostics با eligibility و PolicyVersion revalidation؛ trigger فوری TLS در frontend؛ لغو کار تشخیصی خودکار/دستی با mode/rule/bypass/restore؛ `attempts` دستی با `http_status` و `reason=pool_not_accessible`؛ به‌روزرسانی CLI/help/usage/security/README و contracts/architecture. **checkهای اجراشده:** `gofmt -l cmd internal` خالی؛ `git diff --check`؛ overlay `go vet ./...`؛ overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همهٔ packageها ok (acceptance ۱۴۰٫۳۳۳s)؛ `CGO_ENABLED=1 go test -race -count=1` روی diagnostics/control/probes/frontend/proposals/pool/cmd سبز؛ تست‌های cancellation/version/cooldown جدید با ۲۵ تکرار سبز. **بازبینی مستقل:** چند دور read-only؛ دورهای پیشین یافته‌های Important/Blocking را گرفتند و رفع شدند؛ دور نهایی `Ready with findings` با یافته‌های Low (کلید/cooldown مجزای HTTP طبق قرارداد، حفظ cooldown واقعی engine برای probe دستی طبق قاعدهٔ موجود، و متن help/contract برای recheck) داد؛ یافتهٔ doc/help رفع شد و تأیید کوتاه فقط یک اصلاح متنی دیگر در همان help خواست که اعمال و تست شد؛ بدون یافتهٔ رفتاری. **نتیجه/انتشار (۲۰۲۶-۱۲-۲۶):** commit `23dcdaf223f07045d463da9ae3d16c052f671a2a` با annotated tag `v2.1.0` (tag object `95a17a2239a08da83aebd6dbdcc1dffab0d24d0b`، ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `51989057488` روی `main` و CI تگ `51989916087` سبز شدند؛ Release workflow run `51989916056` موفق شد و GitHub Release عمومی id `498734893` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.1.0، منتشرشده `2026-12-26T18:38:18Z`) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ body برابر یادداشت‌های بازبینی‌شدهٔ v2.1.0 است. tarball دانلودشدهٔ amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `17235c39e2067363d1775b4fb9b929ac5c7a9f64d4d769288f7bba83d4504551`) و باینری استخراج‌شده `RouteLatch v2.1.0`، commit `23dcdaf223f07045d463da9ae3d16c052f671a2a` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ در آن زمان `v2.1.0` آخرین انتشار عمومی شد.

**تست کامل pool test با cursor پایدار و ردیف Check all exits منوی ترمینال / R44 (D83/A28؛ ۲۰۲۶-۱۲-۲۶؛ درخواست کاربر؛ پیاده‌سازی/تست/بازبینی و انتشار minor `v1.31.0` انجام شد).** کاربر گزارش کرد `pool test` فعلی در pool بزرگ پس از ۶۹ رکورد با `truncated=true` متوقف می‌شود و خواست همه تست شوند؛ همچنین خواست گزینهٔ «Check all exits» مثل tray در منوی ترمینال باشد و آن هم truncated نکند. تصمیم‌های تأییدشدهٔ کاربر: برش‌های ادامه‌دار با cursor، معنای Check برابر `pool.scan` تری، و تغییر CLI+منو+tray. پیاده‌سازی: cursor کلید opaque بر پایهٔ `(Order, ID)` با `PoolTestData.NextCursor`/`Request.Cursor` (و `pool.scan` additive `cursor`/`next_cursor` با حفظ `offset`/`next` و fallback کلاینت جدید روی سرویس قدیمی)؛ `pool test` CLI و «Test all/First 20» tray تا نبودن `next_cursor`/پایان limit ادامه می‌دهند؛ بودجهٔ ۸ دقیقه‌ای برش حفظ شد، `pool.scan` پیش از هر exit بودجهٔ همهٔ probeهای لازم (transport + همهٔ targetها) را بررسی می‌کند، خطای transport مانع آزمایش همهٔ targetها نمی‌شود، قطع mid-exit ردیف/اندازه‌گیری آن exit را rollback می‌کند و cursor روی همان exit می‌ماند، و مجموعهٔ probeهای بزرگ‌تر از یک slice خطای configuration روشن می‌دهد؛ `pool.test` صفحهٔ limitدار پس از پایان probe نهایی همان صفحه دیگر `truncated=true` نمی‌دهد و ادامهٔ same-cursor حتی بدون `truncated` در CLI/tray شکست بدون‌پیشرفت است؛ فرمان جدید `pool check` (پیمایش کامل `pool.scan` با targetهای configure و skipped/بدون‌تأیید صادقانه؛ pool غیرخالی همه‌canceled/بدون‌تأیید شکست با exit 12 برای canceled، pool خالی موفق، و نتیجهٔ truncated/بدون‌پیشرفت شکست) و ردیف منوی ترمینال «Check all exits». فایل‌های تغییریافته: `internal/control/{ops_pool.go,pool_cursor.go,protocol.go}`، `internal/trayui/controller.go`، `cmd/routelatch/{pool_batch.go,commands.go,execute.go,menu.go,help.go}`، تست‌های واحد/منو/tray/CLI و `docs/{requirements,contracts,usage,README}.md` + همین پلن. **checkهای اجراشده:** `gofmt` روی فایل‌های تغییریافته؛ `CGO_ENABLED=0 go test -count=1 ./internal/control ./internal/trayui ./cmd/routelatch` سبز؛ overlay `go build ./...` و `go vet ./...` سبز؛ overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همهٔ packageها ok (acceptance ۱۳۲٫۱s)؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/control ./internal/trayui ./cmd/routelatch` سه بسته ok. **بازبینی/انتشار (۲۰۲۶-۱۲-۲۶):** چهار دور بازبینی مستقل انجام شد؛ سه دور اول یافته‌ها را گرفتند و رفع شدند، دور چهارم verdict `Ready` با سه یافتهٔ Low داد که هر سه رفع و در تأیید کوتاه بازبین `Ready` شدند. commit `fba57c57fb7343b997cf67223f5d5c28d43fef8a` با annotated tag object `398b4fc0b424347db260b3217a1ffde06afa7ecd` (ساخته‌شده با `--cleanup=verbatim`) به هر دو remote push شد؛ CI `51913738843` روی `main` و CI تگ `51914593116` سبز شدند؛ Release workflow run `51914593113` موفق شد و GitHub Release عمومی id `498155199` (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.31.0) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `abc8e0bc03a97cb265948236a80cb37775a25cb7297d1d4831e1712e3134f55f`) و باینری استخراج‌شده `RouteLatch v1.31.0`، commit `fba57c57fb7343b997cf67223f5d5c28d43fef8a` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ در آن زمان `v1.31.0` آخرین انتشار عمومی شد. سابقهٔ DNS زیر دست‌نخورده می‌ماند.

**نام‌گذاری و منطق v2rayN-وار pool (`tcping`/`real delay`) و target فقط‌ترمینالی / R45 (D84/A29؛ ۲۰۲۶-۱۲-۲۶؛ درخواست کاربر؛ پیاده‌سازی/تست/بازبینی و انتشار major `v2.0.0` انجام شد).** کاربر خواست نام‌ها و منطق سطح pool به کلاینت‌های VPN مانند v2rayN شبیه‌تر شود؛ در پرسش ۲۰۲۶-۱۲-۲۶ تصمیم گرفت: Tcping همان probe فعلی TCP/TLS endpoint بماند (نه TCP خالص)، Real delay همان egress probe فعلی با targetهای configure بماند (بدون HTTP payload جدید)، فرمان‌های v2rayN-وار جایگزین فرمان‌های قبلی شوند و alias سازگاری لازم نیست، یک گزینهٔ جدا برای تست با یک target فقط در ترمینال (منو و CLI) باشد و گزینهٔ ۲۰تایی از منوها حذف شود. پیاده‌سازی: `pool tcping` جای `pool test` و `pool real-delay` جای `pool check`؛ `pool real-delay --target HOST:PORT` (با `--exit`/`--limit` فقط همراه target) در CLI و ردیف جداگانهٔ «Test real delay with a target…» با prompt در منوی ترمینال؛ tray فقط «Test real delay»، «Test tcping»، «Test tcping selected exit» و ردیف «Test tcping this exit» و بدون target/۲۰تایی؛ حذف `ActionPoolTestFirst20`/`PoolTestQuickExits`؛ به‌روزرسانی نام job/پیام‌ها (`pool tcping`/`Tcping finished`، `pool real delay`/`Real delay finished`)، برچسب گروه `Reachable · tcping checked`، ستون `TCPING` و `· tcping —`؛ حفظ نام opهای management `pool.test`/`pool.scan` و فیلدهای cursor و همهٔ منطق budget/honesty/skip. فایل‌های تغییریافته: `cmd/routelatch/{commands,execute,help,menu,pool_batch}.go`، `internal/control/{ops_pool,protocol,ops_status}.go`، `internal/contract/limits.go`، `internal/trayui/{action,menu,controller}.go`، تست‌های واحد/منو/tray/CLI/acceptance و مستندات زنده (`docs/{requirements,contracts,architecture,security,usage,release-readiness}.md`، `README.md`، `internal/acceptance/README.md`). **checkهای اجراشده (دور دوم پس از رفع یافته‌های بازبینی):** `gofmt`/`git diff --check`؛ overlay `go vet ./...`؛ overlay `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` همهٔ packageها ok (acceptance ۱۳۳٫۰۴۷s)؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/control ./internal/trayui ./cmd/routelatch` هر سه بسته ok. **بازبینی مستقل:** دور اول `Ready with findings` (هم‌نامی command در error envelope برای `pool real-delay --target`، پاراگراف نادرست target در `contracts.md`، و سازگاری مستندات/کامنت‌ها)؛ همه رفع و تست‌های `TestCollectPoolRealDelayTargetRewritesErrorCommand`/`TestPoolRealDelayTargetErrorEnvelopeUsesRealDelayCommand` اضافه شدند؛ بازبینی کوتاه دوم `Ready` داد. **انتشار (۲۰۲۶-۱۲-۲۶):** commit `9ff65d86b1c1a59e1c880d509f40edcb6aba135c` با annotated tag object `06eafa0345a90c2ffc2439c92c201d975399c01e` (ساخته‌شده با `--cleanup=verbatim`) به هر دو remote push شد؛ CI `51927772076` روی `main` و CI تگ `51928484186` سبز شدند؛ Release workflow run `51928484136` موفق شد و GitHub Release عمومی id `498253055` (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.0.0) با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ tarball amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` = `OK`؛ sha256 `7a9083f18068a9358bbd5a85e700639a775473abdba643903302d47972c0fd6c`) و باینری استخراج‌شده `RouteLatch v2.0.0`، commit `9ff65d86b1c1a59e1c880d509f40edcb6aba135c` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ `v2.0.0` آخرین انتشار عمومی است (major چون نام فرمان‌های عمومی تغییر شکست‌آور بود؛ بدون alias سازگاری؛ بدون بخش `Post-install / migration commands` چون helper/wire/lease از `v1.31.0` تغییر نکرده).
**DNS-through-pool follow-up / R16-I-3 (D82/A27؛ ۲۰۲۶-۱۲-۲۴؛ A..D پیاده/runtime-اثبات‌شده تا ۲۰۲۶-۱۲-۲۵ و بازبینی مستقل `Ready`/تست مستقل PASS؛ E مستندات نهایی/آمادگی انتشار در ۲۰۲۶-۱۲-۲۶؛ انتشار minor `v1.30.0` در ۲۰۲۶-۱۲-۲۶ انجام شد).** طرح `docs/r16-i-3-dns-followup.md`، D82/A27 در `requirements.md`، §۱۲.۹ در `contracts.md`، به‌روزرسانی `architecture.md §۳/§۹` و مستندات زنده در ۲۰۲۶-۱۲-۲۴ ثبت شدند و گیت بازبینی مستقل spec پیش از کد گذشت. واحدها: A قرارداد/config key `dns_resolver_server_name`، parser/validation، canonical escaped-path helper، ثابت `dns_resolver_redirect_invalid` و semantics state/clear/change (`f56d3b0`؛ بازبینی `Ready` با یافته‌های cross-unit فقط؛ تست مستقل `PASS`)؛ B forwarder hostname/SNI/server-name، bounded redirect دستی (حداکثر ۳ hop/۴ درخواست؛ اتصال/TLS تازه؛ timeout مشترک؛ loop با canonical path؛ `FailureRedirectInvalid`) (`41dfd8f` + رفع `889052f`؛ یافته‌ها از جمله body-drain major رفع شد؛ بازبینی `Ready`؛ تست مستقل `PASS` با HTTP/2/HTTP1 و body bounded)؛ C pool `DestDomain` تحت exception DNS-egress، control destination/override/apply/invalidation/status/pair fail-closed/warning mapping، CLI `config set/get` hostname/server-name/redaction و menu/help/D21 (`e1df806`؛ بازبینی `Ready` با اصلاح trailer nit؛ تست مستقل `PASS`)؛ D harness محلی/loopback، acceptance گیت‌شده و شاهد (`784de43`→`ae916b0`→`a47b6cf`→`8540239`؛ کانتینر ایزولهٔ نهایی **۸۱۲ PASS/۰ FAIL/۰ BLOCKED**، full suite overlay ۳۴ پکیج ok با ۵ no-test، race/vet/gofmt/bash -n تمیز، بازبینی نهایی `Ready`، تست مستقل `PASS`، گارد host-safety فقط container). شاهد `spike/tun/evidence/r16i3-2026-12-25/RESULTS.md` و `matrix.tsv`. محدودیت‌ها: resolve در exit با fixture map محلی اثبات شد (بدون public resolver/real-exit probe)؛ `state=applying` unit-tested و runtime probeها نبود direct fallback را نشان دادند؛ `failed_closed` در پنجرهٔ swap وابسته به زمان و fail-closed پذیرفته‌شده است؛ OWS Location با HTTP/2 preservation + trim محصول در `doh.go` اصلاح شد؛ tray فقط offline-unit. E: به‌روزرسانی usage/security/README/docs README/release-readiness و هم‌ترازی وضعیت contracts/architecture/r16-i-3/requirements/plan، grepهای consistency و تصمیم D60. **D60 (تصمیم ۲۰۲۶-۱۲-۲۶):** diff از `v1.29.0`/`e2720f5` هیچ تغییر helper/wire/lease/unit/packaging نشان نداد؛ بخش `## Post-install / migration commands` در یادداشت انتشار `v1.30.0` لازم نیست و باید حذف شود. **تکمیل انتشار (۲۰۲۶-۱۲-۲۶):** commit `ae0aadccf4772e48c1375232ea371dc887e17a08` با annotated tag object `42bc9ba92f4e134824a2636b9e70245a2612419b` (ساخته‌شده با `--cleanup=verbatim`) به هر دو remote پیکربندی‌شده push شد؛ CI `51850931034` روی `main` و CI تگ `51851682953` سبز شدند؛ Release workflow run `51851682958` موفق شد و GitHub Release عمومی id `497754796` (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.30.0) با ۱۷ دارایی، بدون draft/prerelease، منتشر شد؛ body کامل شامل `RouteLatch v1.30.0` و بخش `Post-install / migration commands` ندارد. tarball amd64 با `SHA256SUMS` تطبیق کرد (`sha256sum --check` نتیجهٔ `OK`) و باینری استخراج‌شده `RouteLatch v1.30.0`، commit `ae0aadccf4772e48c1375232ea371dc887e17a08` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ هیچ کار باز v1 نمانده است. سابقهٔ `v1.29.0` زیر دست‌نخورده می‌ماند.
**رفع یافته‌های بازبینی مستقل پیش‌پیاده‌سازی R16-I-3 (۲۰۲۶-۱۲-۲۴؛ docs-only؛ spec-fix؛ رکورد تاریخی پیش از پیاده‌سازی).** سه یافتهٔ بازبینی رفع شدند: (۱) مالکیت/وابستگی در پلن صریح شد — ثابت `dns_resolver_redirect_invalid` در `internal/contract/dns.go` و تست‌هایش متعلق به A است، افزودن `FailureReason`/`Valid()` و تست‌ها در `internal/dnsforwarder/forwarder.go` متعلق به B است، مصرف warning/mapping/status/doctor متعلق به C است، و ترتیب `A → B → C` بدون وابستگی موازی به API لندنشده ثبت شد؛ (۲) هدف منقضی TUI حذف و فایل‌های واقعی `cmd/routelatch/menu.go`/`execute.go`/`help.go` برای D21/menu/help مشخص و دست‌نخورده‌بودن عمدی `internal/trayui` ثبت شد؛ (۳) یک قاعدهٔ واحد normative canonical path برای URL اولیه و redirectها (RFC 3986 §5.2.4 روی escaped path، عدم percent-decoding، uppercase hex، trailing slash معنادار، empty/`/`→`/dns-query`) هم برای request target واقعی و هم visited key در طرح و `contracts.md §۱۲.۹`/`requirements.md` D82/A27/معماری/مستندات زنده هم‌تراز شد. **قدم بعد (در آن زمان):** re-review مستقل read-only همان spec پیش از هر کد؛ سپس A..D طبق بخش R16-I-3 پیاده شدند.
**DNS-through-pool (D80/A25؛ R16-I-1؛ ۲۰۲۶-۱۲-۱۹ تا ۲۰۲۶-۱۲-۲۱؛ پیاده/تست/مستند؛ G نهایی/بازبینی‌شده؛ ادغام با D81/A26 در `6eaaf5c`؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ با annotated tag `b37364a8…` روی `3060e15` منتشر شد).** واحدهای A..F پیاده، بازبینی و با verdict `Ready` بسته شدند: A قرارداد/schema/validation (`82ca93f`، `cb516f2`)، B forwarder DoH (`c88f3aa`، `e78399c`)، D سرویس TUN/relay/lease (`34f0565`، `a428586`)، C exception DNS-egress/lifecycle (`7807153`، `81aea48`، `c4ae9a5`)، E CLI/ترمینال/tray/help (`0fa982b`، `7360855`) و F اثبات runtime/fixture/acceptance (`aab549c`، `694f987`، `c4da76d`؛ commit پشتیبان `75e64de`). شاهد F: `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md` و `matrix.tsv` (۳۴۰ PASS/۰ FAIL/۰ BLOCKED، گروه‌های S0–S9؛ فقط fixture محلی/`--internal` و `resolv.conf` لوپ‌بک، بدون resolver عمومی/real-exit) و `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` روی ۳۴ پکیج ok؛ گیت‌های `internal/tun` (`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1`)، `internal/acceptance` (`RL_ACCEPT_DNS_TEST=1`) و tray offline-unit سبز شدند. محدودیت‌های ثبت‌شده: systemd-resolved/LAN/app-DoH فقط شبیه‌سازی source-faithful، پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 به‌عنوان limit نه fail-closed، tray فقط offline-unit (GUI اجرا نشد)، سازگاری helper قدیمی با fixture/seam، و probes گذار bound به `rl-tun0`. G مستندات زنده/راهنما (`docs/usage.md`، `docs/security.md`، `docs/contracts.md`، `docs/architecture.md`، `docs/README.md`، `README.md`، `docs/release-readiness.md`) و سرصفحهٔ وضعیت `docs/r16-i-1-dns-through-pool.md` در `93fed5c`/`d9b469b` (R16-I-1G؛ docs-only) نهایی شد. بازبینی مستقل نهایی `d9b469b`+`6eaaf5c` verdict `Ready with findings` داد (بدون یافتهٔ blocking؛ minors غیر-blocking در commit نهایی مستندات بسته شدند). تست مستقل روی `6eaaf5c`: overlay setup، `gofmt -l cmd internal` خالی، `git diff --check` تمیز، `CGO_ENABLED=0 go build ./...` و `go vet ./...` exit 0؛ full suite با CI overlay GOFLAGS سه بار: run1 33 ok/1 fail/5 no-test (flake `TestStalePoolEndpointProposalIsRedactedAndRecheckable` — `${expires_at}` fractional digits matched `8443`؛ isolated rerun PASS)، run2 33 ok/1 fail/5 no-test (flake شناخته‌شدهٔ `TestSessionBusHandshakeHonoursDeadline/tray_probe`؛ isolated rerun PASS)، run3 34 ok/0 fail/5 no-test سبز؛ و `CGO_ENABLED=1 go test -race -count=1 ./internal/diagnostics ./internal/control ./internal/proposals ./internal/probes` 4/4 ok. بدون بررسی host/network/DNS/live (محدودهٔ offline). D81/A26 (`1ad1665` پیاده‌سازی، `9b198ba` رفع یافته‌ها، رکورد `818d673`) با verdict `Ready` و با تأیید کاربر پیش از انتشار در `6eaaf5c` روی main ادغام شد؛ scope `v1.29.0` (minor) شامل DNS-through-pool و D81/A26 است. یادداشت انتشار طبق D60 باید بخش دقیق `## Post-install / migration commands` با `sudo routelatch tun setup` برای کاربران TUN موجود داشته باشد (helper root-owned با upgrade جایگزین نمی‌شود؛ همان یوزر/unit/داده) را در خود دارد. **انتشار (۲۰۲۶-۱۲-۲۳):** commit `3060e15` با annotated tag object `b37364a86b75889a35d11668ca0124433dc902f3` به هر دو remote push شد؛ CI GitHub run `51423747090` روی `main` در همان commit سبز شد؛ Release workflow run `51425028593` موفق شد و GitHub Release عمومی id `495164993` (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.29.0) با ۱۷ دارایی، بدون draft/prerelease، منتشر شد؛ body شامل `RouteLatch v1.29.0` و heading دقیق D60 است. tarball دانلودشدهٔ amd64 با `SHA256SUMS` منتشرشده تطبیق کرد (`sha256sum --check` نتیجهٔ `OK`) و باینری استخراج‌شده `RouteLatch v1.29.0`، commit `3060e1579a63f6e34cc5878e49c0ea103002523b` و build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ هیچ کار باز v1 نمانده است.
**شناسایی خودکار timeoutهای متناوب مستقیم (D81/A26؛ ۲۰۲۶-۱۲-۲۰؛ درخواست کاربر؛ طرح/اعداد تأییدشده؛ پیاده‌سازی و تست شد؛ بازبینی مستقل دور اول یافته‌ها را گرفت، رفع و در دور دوم `Ready` شد).** کاربر گزارش داد مقصد HTTPS عمومی در مرورگر با `ERR_TIMED_OUT` باز نمی‌شود ولی در پیشنهادها نمی‌آید؛ `diagnose` موفق بود و بازتولید نشان داد TCP/TLS probe موفق است در حالی که تونل کاربر پس از `CONNECT 200` در TLS stall می‌ماند (خرابی متناوب). طبق D81/A26: ledger درون‌حافظه و bounded مشاهده‌های timeout واجد شرایط (coalescing ۵s، پنجرهٔ ۱۰m، آستانهٔ ۲، سقف ۶۴ مقصد، پاک‌شدن با disable/close، بدون persist/log/status)؛ retry خودکار probe تا ۳ دور با فاصلهٔ ۱s و توقف روی اولین شاهد/تغییر mode یا rule/disable/cancel؛ evidence جدید `observed_direct_timeout` با `probe_kind` خالی و `outcome=timeout` و note شفاف؛ معافیت cooldown per-kind فقط برای `TriggerFailure` direct probe با حفظ cooldown دستی/بین‌job؛ عدم شمردن IP-literal/pool_endpoint/mode/class/HTTP-status/EOF/cancel. فایل‌های تغییریافته: `internal/contract/{limits,probe}.go`، `internal/diagnostics/{manager,probe}.go`، `internal/probes/engine.go`، `internal/proposals/proposals.go`، تست‌های diagnostics/probes/proposals/control، و `README.md`/`docs/{requirements,contracts,architecture,security,usage}.md`. **checkهای اجراشده:** `gofmt -l internal cmd` خالی؛ `git diff --check` تمیز؛ `go test -count=1 ./internal/diagnostics ./internal/proposals ./internal/probes` سبز؛ overlay `go test -count=1 ./internal/control ./cmd/routelatch` سبز؛ overlay full suite `go test -count=1 -p 1 -timeout=15m ./...` سبز (acceptance ۱۳۵٫۰۸۵s؛ همهٔ پکیج‌ها ok). **محدودیت/قدم بعد:** یافته‌های Important/Blocking بازبینی دور اول (clean نبودن TLSFailure، توقف/گیت eligibility دورهای retry و ثبت evidence، ledger probe دستی، اعمال دوبارهٔ پنجره هنگام ثبت، تست pending برای disable) رفع شدند؛ full overlay suite دوم سبز (acceptance ۱۳۳٫۴۴۱s) و `-race` روی diagnostics/control/proposals/probes/cmd سبز. **بازبینی دور دوم verdict `Ready` داد** (همهٔ پنج یافته Closed؛ بدون یافتهٔ جدید). commitهای این task: `1ad1665` (پیاده‌سازی) و `9b198ba` (رفع یافته‌ها، rebase‌شده روی `7807153`). پس از rebase روی commit DNS R16-I-1C، full overlay suite سوم سبز شد (acceptance ۱۳۳٫۳۲۱s؛ همهٔ پکیج‌ها ok). آزمون زنده روی سرویس نصب‌شده/مرورگر اجرا نشد؛ `1ad1665`/`9b198ba` اکنون در `6eaaf5c` روی main ادغام شده‌اند (merge با تأیید کاربر پیش از انتشار)؛ `v1.29.0` همراه batch DNS در ۲۰۲۶-۱۲-۲۳ منتشر شد.
**رفع یافته‌های بازبینی پیش‌پیاده‌سازی DNS-through-pool (R16-I-1؛ ۲۰۲۶-۱۲-۱۹؛ docs-only؛ approved؛ رکورد تاریخی پیش از پیاده‌سازی).** بازبینی مستقل verdict
`Ready with findings` داد؛ یافته‌های D60/helper-copy، §۱۲-supersedes/مالکیت
R16-I-1D، relay binding/swap/bind-failure، resolver persistشده،
warnings/state mapping، DoH path، version skew/lease token، D21 surfaces و
unmap/validation در `contracts.md §۱۰/§۱۲`، `r16-i-1-dns-through-pool.md`،
`requirements.md` A25، `usage.md`/`security.md` و واحدهای A..G رفع شدند. هیچ
کد/تست/رفتار/سرویس/شبکه تغییر نکرد؛ **قدم بعد همان R16-I-1A است.**

**تأیید طرح DNS-through-pool و تصمیم‌های R16-I-1 (D80/A25؛ ۲۰۲۶-۱۲-۱۹؛ docs-only؛ تأییدشده برای پیاده‌سازی؛ milestone پیاده‌سازی R16-I-1A..G تعریف شد؛ رکورد تاریخی پیش از پیاده‌سازی).**
کاربر در جلسهٔ «شروع و ادامهٔ کار DNS تا پایان» پیشنهاد
`docs/r16-i-1-dns-through-pool.md` و هر ۱۶ تصمیم
`spike/tun/R16-I-2-DNS-RESEARCH.md §۳` را **به‌صورت توصیه‌شده** تأیید کرد و
concretizationها را تعیین کرد: resolver فقط IP-literal DoH بدون پیش‌فرض عمومی و
بدون hostname-via-exit/D31 revision؛ D15/D29 برای این milestone بدون تغییر و
بدون systemd-resolved integration؛ DoH-only (بدون DoT/DoQ/plain DNS/TCP از pool)؛
EDNS تا `min(client,1232)` با TC روی overflow، حفظ wire options، بدون افزودن
ECS و مستندسازی forwarding ECS کلاینت؛ transport تک‌تلاش با Go 1.27
`http.Transport.NewClientConn` + `ClientConn.RoundTrip`، `Proxy:nil`، dial
سفارشی و body یک‌بارمصرف با تست تزریق GOAWAY/REFUSED_STREAM (بدون retry loop
پیش‌فرض HTTP/2). تصمیم‌ها در `requirements.md` D80/A25، `contracts.md §۱۲`،
`architecture.md §۳/§۹` و doc design ثبت شدند؛ هیچ کد/تست/رفتار محصول تغییر
نکرد و DNS پیش‌فرض مستقیم می‌ماند. **محدودیت‌ها/الزام‌های پیاده‌سازی:** relay
لوپ‌بک سرویس TUN، swap زندهٔ `tun.configure` و lease-adopt هنوز در کد محصول
وجود ندارند و runtime-proven نیستند؛ باید در milestone پیاده‌سازی با fixture
محلی/کانتینر لوپ‌بک اثبات شوند؛ verification این milestone فقط local
fixtures/loopback containers است و resolver عمومی/real-exit probe ندارد (پلهٔ
گیت‌شدهٔ جدا با مجوز صریح). lease/helper قدیمی (`readLease` فیلد ناشناخته را
نادیده می‌گیرد) نباید lease «DNS on» را direct adopt کند و سازگاری باید
fail-closed طراحی/اثبات شود؛ `config set dns.resolver` مسیر apply/invalidation
صریح forwarder لازم دارد و تغییر selector/exit/policy باید queryهای upstream DNS
را باطل کند؛ TUN با `engine.external` اجرا نمی‌شود و DNS-through-pool این
exclusion را به ارث می‌برد؛ backup فعلی فقط `State` است و Config
(resolver/switch) در backup/restore نیست (R-43). **check این جلسه:** docs-only؛
grepهای consistency و `git diff --check` (جزئیات در گزارش commit). **قدم بعد:**
پیاده‌سازی واحد R16-I-1A پس از تعریف milestone در بخش R16-I-1 همین سند (ترتیب
`A → (B ∥ D) → C → E → F → G`؛ هر واحد بازبینی و تست مستقل دارد)؛ هیچ کار باز v1
وجود ندارد و R16-I-1 تنها کار باز R16 است.

**به‌روزرسانی موتور، موتور خارجی، MAC، حریم TLS و اصلاح پیشنهاد (D73–D77؛ ۲۰۲۶-۱۲-۱۴؛ درخواست کاربر؛ پیاده/تست/بازبینی؛ منتشرشده با `v1.27.0`).**
درخواست کاربر هفت محور داشت: بستن نشت آدرس exitهای pool در پیشنهادها، بازبینی صادق
پوشش UDP/QUIC، هم‌ترازی منوهای tray/TUI و تغییر برچسب Coverage به TUN همراه با
نمایش شمار healthy در ردیف اصلی Pool، قابلیت‌های حریم/پنهان‌سازی در سطح اپ و سیستم
(MAC، fingerprint، fragment)، به‌روزرسانی دوره‌ای Xray/sing-box با چک پیش‌فرض روشن و
نصب خودکار پیش‌فرض خاموش، موتور Xray بیرونی opt-in، و کوتاه‌کردن README.
تصمیم‌ها: **D73** موتور خارجی TCP-only با گیت TUN/`udp_mode=off`، باینری مطلق
env-first و نه قدیمی‌تر از embedded، proof=`accepted`، `external_unavailable`
گذرا و بدون fallback؛ **D74** بررسی از GitHub `/releases/latest` با digest/اندازهٔ
asset، اعتماد TOFU، نصب زیر `<state>/engines` با pointer/rollback، بدون restart
خودکار؛ **D75** MAC برگشت‌پذیر فقط روی پروفایل فعالِ default route با journal
خصوصی، نیازمند `settings.modify=yes` و TUN off؛ **D76** رد
`unsafe`/`hellogolang` در TLS/REALITY و fragment اختیاری ClientHello فقط برای
TCP-carried TLS/REALITY؛ **D77** redaction پیشنهاد pool-endpoint و فهرست avoid
کوتاه post-send فقط تحت `udp_failover`.

واحدهای تحویل‌شده (همه در **کامیت batch نهایی**؛ تاریخچه پیش از انتشار squash
می‌شود): redaction پیشنهاد، برچسب‌های TUN/هم‌ترازی منو و شمار healthy، اثبات
`udp_mode=off`/avoid opt-in، سخت‌سازی fingerprint و fragment، پکیج
check/install و اتصال config/control/CLI/status، موتور خارجی، پکیج و
CLI/منوی MAC، README کوتاه‌شده با `docs/usage.md`/`docs/security.md`، و
زیرمنوهای Updates/Privacy/Settings/TUN در tray و TUI. تصمیم‌ها/معماری هم در
همان کامیت batch نهایی ثبت شدند.

checkهای اجراشده (نهایی): `gofmt -l internal cmd` تمیز و `go build ./...` /
`go vet ./...` در دور تأیید UI سبز بودند؛ suite کامل
`go test -count=1 -p 1 -timeout=15m ./...` روی کامیت batch چهار بار سبز شد
(acceptance ۱۳۴٫۶۵۹s، ۱۳۴٫۵۲۸s، ۱۳۵٫۴۵۵s و ۱۳۴٫۱۰۰s). `-race` روی پکیج‌های
تغییرکرده (`engine`، `control`، `update`، `xrayexec`، `macrand`، `trayui`،
`frontend`) سبز شد؛ در اجرای اول یک flake در `internal/frontend`
(`TestCommittedTunnelKeepsUploadIndependentOfClientReads`) زیر بار کل پکیج دیده
شد و همان تست در ۵ اجرای تنها و ۲ اجرای کل پکیج سبز شد؛ مسیر TCP آن تست در
دلتای این batch نیست. تست‌های هدفمند واحدها (پروپوزال با کنترل منفی و CLI
واقعی با data-dir موقت؛ منو در PTY واقعی با `Pool · 7 healthy` و صفر برچسب قدیمی «Coverage»؛ `xrayexec` با handoff/مجوز/routing؛ MAC با ۷ سناریو و بدون تغییر
واقعی سیستم؛ آپدیت با چک زندهٔ GitHub: xray `26.11.9` و sing-box `1.14.9` با
asset/digest معتبر و `/releases/latest`؛ موتور خارجی و UDP با تست‌های
گیت/refuse/avoid) سبز بودند.

**نصب زنده (۲۰۲۶-۱۲-۱۴):** `update install xray` واقعاً از GitHub نسخهٔ
`26.11.9` را دانلود کرد، digest/اندازهٔ asset را تأیید کرد، باینری را زیر یک
data-dir موقت نصب کرد و `xray version` روی همان باینری اجرا شد؛ status
`installed=true` و `installed_version=26.11.9` داد. سرویس موقت و worktree پس
از تست حذف شدند و هیچ باینری سیستمی جایگزین نشد.

verdictهای بازبینی: پروپوزال دو دور `Ready with findings` و رفع یافته‌ها؛ منو
`Ready with findings`؛ آپدیت پکیج `Not ready`→`Ready` و اتصال `Not ready`→رفع
(تأیید نهایی در بازبینی UI/نصب همین batch)؛ موتور خارجی دو دور `Ready with findings` و رفع؛
MAC دو دور `Ready with findings` (دور دوم فقط Low) و رفع؛ حریم TLS یک یافتهٔ
wiring/import و رفع؛ UDP یافته‌های High/Medium و رفع. بازبینی نهایی UI/مستندات
verdict `Ready with findings` داد (بدون نقص blocking)؛ یافته‌های P2/P3 آن
(اعلام نصب بدون توجه به `ROUTELATCH_XRAY_EXEC`، گم‌شدن نصب مدیریت‌شده پس از
restart، پنهان‌شدن خطای یک engine در بررسی جزئی، over-redaction نام asset، و
overlay نصب managed در حالت embedded) در دور نهایی بسته شدند و بازبینی متمرکز
دلتا `Ready` شد؛ تست مستقل همان دلتا هم سبز بود.

گپ‌های runtime مستند: هیچ process واقعی Xray خارجی روی این host اجرا/آزموده
نشد؛ هیچ apply واقعی MAC روی NetworkManager انجام نشد؛ و عبور UDP از exit
واقعی همچنان unproven است (J-5/R43-1b).

**انتشار (۲۰۲۶-۱۲-۱۴):** batch در یک commit `a09c500` squash و به هر دو remote
push شد؛ CI main run `49200191614` و CI tag run `49200890651` سبز شدند. tag
annotated `v1.27.0` روی همان commit ساخته و push شد؛ Release workflow
`49200890606` سبز و Release عمومی id `481043734` با ۱۷ دارایی و بدون
draft/prerelease منتشر شد. tarball amd64 دانلود شد، خط `SHA256SUMS` را پاس کرد
و `RouteLatch v1.27.0` روی `a09c500` گزارش کرد؛ D60 لازم نبود. **قدم بعد:**
ندارد؛ runtime gapهای بالا (موتور خارجی واقعی، apply واقعی MAC، UDP از exit
واقعی) همچنان به‌عنوان محدودیت مستند باقی می‌مانند و در batchهای بعدی نیاز به
مجوز/محیط جدا دارند.

**نشانه‌های DNS برای برچسب پیشنهاد (D78؛ ۲۰۲۶-۱۲-۱۵؛ درخواست کاربر؛ پیاده/تست/بازبینی؛ منتشرشده با `v1.28.0`).**
کد و مستندات در یک commit batch یعنی `d80126d` روی `1f9cab6` (انتشار `v1.27.0`)
squash و منتشر شد؛ commitهای کاری پیش از squash: `30556c8`، `16b9357`، `906a309` و
commit مستندات.
درخواست کاربر برچسب‌گذاری مقصدهای IP در پیشنهادها با نام دامنهٔ مشاهده‌شده از
DNS بود، بدون تغییر DNS-through-pool، سیاست یا پذیرش. **واحد ۱ (`30556c8`):**
مشاهدهٔ passive پاسخ‌های plain DNS روی همان مسیر مستقیم پورت ۵۳ سرویس TUN
(D15 بدون تغییر: `rl-tun-dns` freedom، بدون DNS-through-pool)، نقشهٔ درون‌حافظه
با سقف ۱۲۸ ورودی، A/AAAA کلاس INET پس از CNAME، TTL clamp ۶۰s..۱h، نام lowercase
معتبر و بدون arpa معکوس، آخرین نام برنده، انقضا/eviction، پاک‌شدن با
disable/stop، و عدم persist/log/status عمومی؛ فرمان خصوصی UID-checked
`dns_hints`؛ `contract.TunDNSHint{Addr,Name,ExpiresAt}` و قابلیت اختیاری
`contract.TunDNSHintSource`؛ سقف پاسخ ۱۲۸ KiB برای کلاینت TUN. **اصلاح (`16b9357`):**
مشاهده روی `buf.Writer` لینک به‌جای `net.Conn` تا buffer/packet metadata، framing
و خطاها حفظ شوند؛ مالکیت پاسخ از زنجیرهٔ CNAME با حداقل TTL زنجیره و فقط INET؛
حداکثر frame TCP DNS برابر ۶۵۵۳۷ بایت. **واحد ۲ (`906a309`):** فیلدهای additive
`ProposalView` یعنی `destination_hint` و `destination_ip_only`؛ خواندن hint از
TUN با timeout تقریباً ۳۰۰ms مشتق از context و خطای بی‌اثر؛ فقط پیشنهاد
IP-literal غیر-redacted hint می‌گیرد (redacted pool exit هرگز، دامنه/CIDR
بدون تغییر)؛ نمایش `domain (ip:port)` یا `ip:port (IP only)` در جدول CLI،
انتخاب‌گر منوی ترمینال و tray با sanitize؛ hint فقط نمایشی است، Accept همچنان
قانون ذخیره‌شدهٔ IP را می‌سازد و چیزی از hint persist نمی‌شود؛ پیشنهاد IP موجود
اگر همان IP بعداً پرسیده شود در زمان نمایش نام می‌گیرد.

**checkهای اجراشده (گزارش‌شده برای همین batch):** overlay `gofmt`؛
`go test -count=1 ./internal/tun ./internal/contract`؛ `-race` متمرکز روی
`internal/tun`؛ `go build ./...`؛ `go vet ./...`؛ تست‌های متمرکز control/trayui/
cmd/app. بازبینی مستقل read-only هر دو واحد verdictهای `Ready` /
`Ready with findings` دادند و تنها یادداشت‌های Low دربارهٔ TTL زنجیرهٔ CNAME در
DNS مالفرم و سخت‌گیری برچسب نام نمایشی بودند. تأیید مستقل در worktree جداگانه
شامل تست‌های `buf.Writer` handler پچ‌شده بود. suite کامل
`go test -count=1 -p 1 -timeout=15m ./...` روی `16b9357` در worktree جداگانه
سبز شد (همهٔ بسته‌ها PASS).

**محدودیت‌ها و حدود تأیید:** فقط plain DNS عبوری از TUN نام می‌سازد؛ DoH/DoT،
کلاینتی که upstream آن TUN را دور می‌زند و خطاهای پیش از دیدن DNS/SNI hint
نمی‌گیرند. hintها گذرا و فقط نمایشی‌اند، شاهد تشخیص نیستند و سیاست
targeted/pool، مسیریابی، پذیرش و canary سابقهٔ مقصد D21 را تغییر نمی‌دهند؛
Accept همچنان قانون IP ذخیره‌شده می‌سازد و هیچ دادهٔ hint persist/log/status
نمی‌شود. **ترافیک واقعی DNS از TUN اجرا/آزموده نشد** (harness کانتینری
گیت‌شده)؛ این ادعای runtime verification برای TUN نیست.

**انتشار (۲۰۲۶-۱۲-۱۵):** batch (minor، چون برچسب نام دامنه/`IP only` رفتار
کاربرمحور را تغییر می‌دهد) در commit `d80126d` squash و به هر دو remote push
شد. CI main run `49390948810` و CI tag run `49392169030` سبز شدند؛ Release
workflow `49392169926` سبز و Release عمومی id `482303670` با ۱۷ دارایی و بدون
draft/prerelease منتشر شد. tarball amd64 از طریق asset API دانلود شد، خط
`SHA256SUMS` را پاس کرد و `RouteLatch v1.28.0` روی `d80126d` گزارش کرد؛ D60
لازم نبود (هیچ اقدام دستی پس از نصب لازم نیست). **قدم بعد:** ندارد؛ آزمون
runtime گیت‌شدهٔ DNS از TUN در محیط مجاز همچنان به‌عنوان محدودیت مستند باقی
می‌ماند.

**رد پیشنهاد خودکار IP-literal (D79؛ ۲۰۲۶-۱۲-۱۸؛ درخواست کاربر؛ پیاده/تست/بازبینی؛ منتشرشده با `v1.28.1`).**
کاربر پس از دیدن چند پیشنهاد IP-only (از جمله اتصال‌های پس‌زمینهٔ پورت ۵۲۲۸
گوگل و `IP:443` کلادفلر) گفت اگر دامنه‌ای برای تصمیم‌گیری قابل استخراج نیست،
این نوع پیشنهاد اصلاً ساخته نشود. تصمیم **D79/A24**: مسیر خودکار تشخیص
(`Evaluate`/`Submit` و بازبینی worker) هر مقصد `DestIP` (IPv4 یا IPv6، هر پورت)
را پیش از صف/پروب با `reason=ip_literal` رد می‌کند و هیچ probe/صف/پیشنهادی
نمی‌سازد؛ گارد `pool_endpoint` (D65) اولویت خود را حفظ می‌کند و پیشنهاد خودکار
دامنه‌ها بدون تغییر است. `diagnose` دستی روی `ip:port` و `proposals recheck`
پیشنهاد IP موجود همچنان کار می‌کنند؛ برچسب‌های D78، Accept، retention، D21،
routing و کلید config بدون تغییرند و پیشنهادهای IP موجود فقط در حافظه‌اند و با
restart سرویس از بین می‌روند. کد در `internal/diagnostics/eligibility.go` است.

تست‌ها: `TestAutomaticIPLiteralIsRefusedButManualStillWorks` و
`TestIPEvidenceIsTCPStageOnly` در `internal/diagnostics` (IPv4/IPv6،
`Evaluate`/`Submit`، اولویت `pool_endpoint`، diagnose/recheck دستی)؛ به‌روزرسانی
A05 در `internal/acceptance/flow_test.go` (رد IP-literal، پیشنهاد خودکار دامنه
به‌عنوان barrier قطعی worker، diagnose/accept/recheck دستی، disabled diagnostics
با دامنه) و `a05_wire_test.go` (نبود پیشنهاد IP پس از barrier دامنه). مستندات:
`requirements.md` (D79/A24)، `contracts.md` (§۳.۵، D79، §۱۰.۹، A24)،
`architecture.md`، `security.md`، `usage.md`، `README.md` و
`internal/acceptance/README.md`.

**checkهای اجراشده:** `gofmt` روی فایل‌های تغییریافته تمیز؛ `git diff --check`
تمیز؛ overlay `go build ./...` و `go vet ./...` سبز؛ overlay
`go test -count=1 ./internal/diagnostics ./internal/control ./internal/frontend ./internal/proposals ./cmd/routelatch`
سبز؛ overlay `-race -count=1 ./internal/diagnostics ./internal/control` سبز؛
overlay acceptance full سبز (۱۳۱٫۷۶۲s) و پس از سخت‌ترکردن assertionها یک اجرای
میانی full suite در A05 به‌خاطر کندی موقت resolver شکست خورد؛ انتظار barrier
به سقف دو probe کران‌دار (۴۵s در flow و ۲۵s در wire) اصلاح شد و اجرای نهایی
overlay full suite با `-count=1 -p 1 -timeout=15m ./...` سبز شد (acceptance
۱۳۶٫۹۷۱s). **بازبینی مستقل:** verdict `Ready with findings` با دو یافتهٔ
Important (ضعف assertion پذیرش برای پیشنهاد IP با تأخیر؛ نبود همین entry پلن) که
با barrier قطعی دامنه/queue 0 و این entry رفع شدند؛ بازبینی متمرکزِ همان بازبین
دو یافته را `Closed` و verdict `Ready` داد.

**انتشار (۲۰۲۶-۱۲-۱۸):** batch (patch، رفع نویز پیشنهادهای IP-literal) در commit
`808fed4` روی `ec4c041` به هر دو remote push شد. CI main run `50370145032` و CI
tag run `50371438334` سبز شدند؛ Release workflow `50371438490` سبز و Release
عمومی id `488385049` با ۱۷ دارایی و بدون draft/prerelease منتشر شد. tarball amd64
از طریق asset API دانلود شد، خط `SHA256SUMS` را پاس کرد و `RouteLatch v1.28.1`
با commit `808fed4` گزارش کرد؛ D60 لازم نبود (هیچ اقدام دستی پس از نصب لازم
نیست). **قدم بعد:** ندارد؛ پیشنهادهای IP-literal خودکار دیگر ساخته نمی‌شوند و
`diagnose`/`recheck` دستی همچنان در دسترس‌اند.

**پایدارسازی workflow CI (۲۰۲۶-۱۲-۰۸؛ انجام‌شده؛ CI سبز).**
در ۲۳۱ اجرای workflow «CI»، ۳۵ اجرا ناموفق بود و ۳۴ مورد در step «Test» (شامل
commitهای فقط‌مستندات) شکست خورد. علت‌ها: تست UDP sweep پیش از ثبت handle
sweep می‌کرد، fixture تست D-Bus با AUTH خوانده‌نشده `ECONNRESET` می‌داد، و
`go test ./...` چند باینری پکیج را هم‌زمان اجرا می‌کرد. رفع: صبر روی
`handleCount`، drain سوکت با حفظ assertion `DeadlineExceeded`، و
`go test -count=1 -p 1 -timeout=15m ./...` در CI. commit `5ff581d` روی هر دو
remote؛ CI run `48089029340` هر ۶ job سبز (Test step ۴m۱۵s). checkها: full
`-p 1` سبز (۳m۵۸s)، UDP ۱۰٬۰۰۰ اجرا زیر بار، D-Bus ۲۰۰۰ iteration. **قدم بعد:**
ندارد؛ این batch فقط CI/تست/مستندات است و ریلیز ندارد. جزئیات در بخش
«پایدارسازی دوبارهٔ CI».

**آیکن tray با رزولوشن بالا (D71؛ ۲۰۲۶-۱۲-۰۸، درخواست کاربر؛ پیاده/تست).**
پنل این workstation با `QT_SCREEN_SCALE_FACTORS=1.25` کار می‌کند و tray فقط یک
pixmap ۲۲px می‌گرفت، پس host آن را بزرگ می‌کرد و آیکن تار دیده می‌شد. حالا
`trayStatusPixmaps` همان هندسهٔ `packaging/routelatch.svg` را در ۲۲/۴۴/۸۸ به‌صورت
برداری و مستقل رندر می‌کند (supersample ۸× برای ۲۲px و ۴× برای بزرگ‌ترها) و
adapter deedles هر سه را در `IconPixmap` (کوچک‌ترین اول) می‌فرستد؛ host
کوچک‌ترین pixmapی را که اندازهٔ مقیاس‌شده را می‌پوشاند برمی‌دارد. بج‌ها هم به‌جای
پیکسل‌های دستی با دایره/حلقهٔ antialiased در همهٔ اندازه‌ها رندر می‌شوند؛ اندازهٔ
منطقی ۲۲px، رنگ‌ها/جای بج‌ها، tooltip/menu و سیاست مسیریابی تغییری نکردند.
`deedlesOps` رندر pixmap را برای تغییرهای فقط title/tooltip (شمار open در status)
کش می‌کند تا poll دوساعته رندر تکراری نسازد. فایل‌ها:
`internal/app/tray.go`، `internal/app/tray_menu.go`، `internal/app/tray_test.go`،
`internal/app/tray_backend_test.go`، `README.md` و
`docs/{requirements,contracts,implementation-plan,release-readiness}.md`.
check: `gofmt -l internal cmd` تمیز؛ overlay `go build ./...` و `go vet ./...`
سبز؛ `go test -count=1 ./internal/app` سبز شامل
`TestTrayStatusPixmapsCoverHighDPI` و `TestDeedlesIconCacheIgnoresTooltipOnlyChanges`;
suite کامل overlay با `-count=1 -p 1 -timeout=15m ./...` سبز (۳۰ پکیج ok؛
acceptance ۱۳۸٫۱s)؛ `-race` روی `internal/app` (۱۲۱٫۴s) و `internal/trayui`
(۸٫۷s) سبز؛ رندر تصویری ۲۲/۴۴/۸۸ و مقایسهٔ ۸× بررسی شد. **بررسی زنده
(۲۰۲۶-۱۲-۰۸):** پنل Plasma/X11 با `QT_SCREEN_SCALE_FACTORS=1.25`؛
`IconPixmap` نمونهٔ v1.26.0 فقط `(22, 22)` بود. بیلد موقت overlay-pinned
(`v1.26.1-dev`) پس از stop کردن unit موقت KDE با همان data-dir زنده اجرا شد؛
DBus سه ورودی `(22,22)`، `(44,44)`، `(88,88)` را تأیید کرد و کراپ ۸× از tray
مسیر/گوشهٔ نرم‌تر و همان بج‌ها را نشان داد (TUN پس از بررسی دوباره `on` شد).
**انتشار (۲۰۲۶-۱۲-۰۸):** tag annotated `v1.26.1` (object `b583ae5f…`) روی
commit `545786c`؛ CI main run `48158523271`، CI تگ `48159951313` و Release
`48159951535` سبز؛ Release عمومی id `474334933` با ۱۷ دارایی و بدون
draft/prerelease؛ tarball amd64 دانلودشده خط `SHA256SUMS` را پاس کرد و
`RouteLatch v1.26.1` روی `545786c` گزارش کرد؛ بخش D60 لازم نبود.
**قدم بعد:** ندارد؛ unit موقت بررسی متوقف شد، app از همان desktop entry
(KDE) دوباره راه‌اندازی شد و TUN on بازگردانده شد؛ نسخهٔ `v1.26.1` آمادهٔ نصب است.

**پیگیری آیکن tray: رندر هم‌اندازهٔ دستگاه (D71؛ ۲۰۲۶-۱۲-۰۹؛ درخواست کاربر).**
کاربر پس از نصب `v1.26.1` گزارش داد آیکن هنوز نرم است. مقایسهٔ پیکسلی کراپ
۱:۱ پنل با رندرهای کد نشان داد پنل ۱٫۲۵x یک آیکن ۲۸px فیزیکی می‌خواهد و Qt
pixmap ۴۴ را انتخاب و با فیلتر نرم به ۲۸ کوچک می‌کند (RMSE ۳٫۵ برابر ۱۱ برای
رندر بومی ۲۸ و ۱۳ برای ۲۲→۲۸)؛ یعنی host رزولوشن‌ها را می‌خواند ولی پلهٔ دقیق
۲۸px نداشت. اکنون `trayPixmapSizes` برابر ۲۲/۲۸/۳۳/۳۹/۴۴/۵۵/۶۶/۸۸ است
(scaleهای ۱، ۱٫۲۵، ۱٫۵، ۱٫۷۵، ۲، ۲٫۵، ۳ و ۴ برای اندازهٔ منطقی ۲۲px) و ۲۲px
اول می‌ماند تا host تک‌pixmap همان اندازهٔ قبلی را بگیرد؛ Qt کوچک‌ترین pixmap
با مساحت کافی را برمی‌دارد و دیگر ۴۴→۲۸ نرم نمی‌شود. رندر هر مجموعه حدود ۶۹ms
است و فقط برای تغییر واقعی ظاهر اجرا می‌شود (کش). فایل‌ها: `internal/app/tray.go`،
`internal/app/tray_test.go`، `README.md` و
`docs/{requirements,contracts,implementation-plan,release-readiness}.md`.
check: `gofmt -l internal cmd` تمیز؛ overlay `go build ./...` و `go vet ./...`
سبز؛ `go test -count=1 ./internal/app` سبز؛ suite کامل overlay با
`-count=1 -p 1 -timeout=15m ./...` سبز (۳۰ پکیج ok؛ acceptance ۱۳۵٫۹۸s)؛
`-race` روی `internal/app` (۱۲۷٫۴s) و `internal/trayui` (۱۳٫۷s) سبز؛
رندر یک مجموعه ۸ pixmap حدود ۶۹ms (فقط هنگام تغییر واقعی ظاهر)؛ DBus زنده هر
۸ اندازه را تأیید کرد. کراپ تازهٔ پنل پس از تغییر ممکن نشد چون نشست قفل بود؛
انتخاب exact-size با قاعدهٔ مستند «کوچک‌ترین pixmap با مساحت کافی» در Qt و
مقایسهٔ آفلاین ۲۸ بومی با ۴۴→۲۸ تأیید شد.
**انتشار (۲۰۲۶-۱۲-۰۹):** tag annotated `v1.26.2` (object `54af4d1a…`) روی
commit `8794893`؛ CI main run `48181346904`، CI تگ `48182709856` و Release
`48182709882` سبز؛ Release عمومی id `474453380` با ۱۷ دارایی و بدون
draft/prerelease؛ tarball amd64 دانلودشده خط `SHA256SUMS` را پاس کرد و
`RouteLatch v1.26.2` روی `8794893` گزارش کرد؛ D60 لازم نبود.
**قدم بعد:** ندارد؛ unit موقت check2 متوقف شد، app نصب‌شده (`v1.26.1`) از همان
desktop entry دوباره راه‌اندازی و TUN on بازگردانده شد؛ نصب `v1.26.2` رندر
دقیق را دائمی می‌کند.

**اندازهٔ اپتیکی و رفع هالهٔ آیکن tray (D72؛ ۲۰۲۶-۱۲-۱۳؛ درخواست کاربر).**
کاربر پس از `v1.26.2` باز هم آیکن را نرم دید. بررسی زنده نشان داد مقصر دیگر
host نیست: کراپ ۱:۱ آیکن روی پنل Plasma/X11 (۲۸px فیزیکی برای پنل ۲۲px در
۱٫۲۵x) با رندر ۲۸px کد **پیکسل‌به‌پیکسل** یکسان بود (RMSE ≈ ۰٫۱۵)، پس هر دو
تلاش قبلی درست بودند ولی کافی نبودند. دو علت باقی‌مانده پیدا و رفع شد:
(۱) **باگ premultiplied:** `finish()` میانگین پوشش را دوباره بر alpha تقسیم
می‌کرد و رنگ غیر-premultiplied را در `image.RGBA` می‌نوشت؛ deedles هنگام تبدیل
به ARGB32 یک‌بار دیگر تقسیم می‌کرد و دور لبهٔ antialiased هالهٔ صورتی/سبز
می‌ساخت. حالا مقادیر premultiplied ذخیره می‌شوند.
(۲) **نرمی هندسه در اندازهٔ کوچک:** مسیر `12/128` در ۲۸px فقط ۲٫۶px و حلقهٔ بج
۱٫۳px است. طبق D72 در ۲۲/۲۸/۳۳px نسخهٔ optical رندر می‌شود (مسیر `15/128`،
گره `12.5/128`، حلقه/میلهٔ بج ۱٫۵ برابر واحد ۲۲px) و ۳۹px+ همان هندسهٔ دقیق
`packaging/routelatch.svg` می‌ماند. فایل‌ها: `internal/app/tray.go`،
`internal/app/tray_test.go`، `README.md` و
`docs/{requirements,contracts,architecture,implementation-plan,release-readiness}.md`.
check: `gofmt -l internal/app` تمیز؛ overlay `go build ./...` و `go vet ./...`
سبز؛ `go test -count=1 ./internal/app` و `./internal/trayui` سبز (شامل
`TestTrayStatusIconOpticalSize` و `TestTrayStatusIconStoresPremultipliedAlpha`)؛
suite کامل overlay با `-count=1 -p 1 -timeout=15m ./...` سبز (۳۰ پکیج ok؛
acceptance ۱۳۵٫۳s). **بررسی زنده (۲۰۲۶-۱۲-۱۳):** بیلد موقت overlay پس از stop
کردن unit autostart با همان data-dir زنده اجرا شد؛ D-Bus هر ۸ اندازه را داد و
کراپ ۱:۱ پنل با رندر ۲۸px حالت واقعی (ready/targeted، desktop off، TUN off)
دقیقاً یکسان بود (RMSE ≈ ۰٫۱۰، max diff ≈ ۱٫۵/۲۵۵)؛ مسیر بولد هستهٔ سفید دارد و
هالهٔ رنگی لبه دیده نمی‌شود. سپس unit موقت متوقف، app نصب‌شده از همان desktop
entry راه‌اندازی و `tun on` بازگردانده شد (`rl-tun0` up، desired yes).
**انتشار (۲۰۲۶-۱۲-۱۳):** tag annotated `v1.26.3` (object `6b221c8f…`) روی
commit `c0c3c2e`؛ CI main run `49160844604`، CI تگ `49161471473` و Release
`49161471465` سبز؛ Release عمومی id `480796456` با ۱۷ دارایی و بدون
draft/prerelease؛ publish job همهٔ ۱۷ دارایی آپلودشده را بر حسب name/size/sha256
با build تطبیق داد و binary نسخهٔ `RouteLatch v1.26.3` را گزارش کرد؛
`SHA256SUMS` منتشرشده خط amd64 `e6da329a…` دارد (دانلود محلی tarball به‌دلیل
محدودیت شبکه time out شد). D60 لازم نبود. **قدم بعد:** نصب `v1.26.3` توسط کاربر
(بستهٔ نصب‌شده هنوز ۱٫۲۶٫۲ است).

**DNS-through-pool design (R16-I-1؛ ۲۰۲۶-۱۲-۰۷؛ design-only؛ pending تصمیم).**
**به‌روزرسانی ۲۰۲۶-۱۲-۱۹: با D80/A25 تأییدشده برای پیاده‌سازی؛ سابقهٔ زیر
تاریخی است و قدم بعد milestone پیاده‌سازی است.**
پیشنهاد design/contract در `docs/r16-i-1-dns-through-pool.md` نوشته شد: توصیهٔ DoH
از مسیر TCP موجود pool با forwarder متعلق به engine و exception صریح DNS-egress،
سوئیچ مستقل از mode و `udp_mode`، fail-closed بدون direct fallback (به‌جز پنجرهٔ
fail-open restart سرویس TUN طبق D29/R-25)، مدل additive
config/CLI/status/warning، ماتریس شکست، پذیرش پیشنهادی A-DNS (تأییدنشده)،
migration/rollback و محدودیت‌های پوشش. هیچ کد/تست/DNS/سرویس/شبکه تغییر نکرد؛
`docs/research.md` snapshot تازه لازم نداشت. **تصمیم‌های باز:** scope، resolver،
opt-in surface، fallback policy، `all-direct`، per-app، live switch، حفاظت listener
محلی، status shape و PolicyVersion. **قدم بعد:** تأیید/رد تصمیم‌ها و سپس یک
milestone پیاده‌سازی جدا؛ هیچ ادعای پیاده‌سازی یا تغییر DNS تا آن زمان مجاز نیست.

**تحقیق جامع DNS-through-pool (R16-I-1؛ ۲۰۲۶-۱۲-۱۸؛ اصلاح بازبینی مستقل ۲۰۲۶-۱۲-۱۹؛ research-only؛ verdict `Ready for decision`).**
**به‌روزرسانی ۲۰۲۶-۱۲-۱۹: پاسخ کاربر داده شد و طرح/۱۶ تصمیم با D80/A25
تأیید شدند؛ سابقهٔ زیر تاریخی است و قدم بعد milestone پیاده‌سازی با fixture
محلی/loopback است (بدون resolver عمومی/real-exit).**
گزارش `spike/tun/R16-I-2-DNS-RESEARCH.md` و شاهد اصلاح‌شده در
`spike/tun/evidence/r16i2-2026-12-19/` نوشته و proposal
`docs/r16-i-1-dns-through-pool.md` به‌روز رسید؛ `docs/research.md` هم snapshot
تازه گرفت. **بازبینی مستقل نسخهٔ اولیه را نپذیرفت** و اصلاحات انجام شد: شبکهٔ
Docker اکنون `--internal` و بدون gateway خارجی است، `resolv.conf` هر دو container
فقط loopback است (بدون listener) تا pre-TUN lookup به host DNS نرسد، Xray از
ماژول pin‌شده ساخته و SHA/build provenance آن ثبت می‌شود، و fixture
`doh-goaway` حملات HTTP/2 retry را آزمون می‌کند. harness با دو کانتینر موقت
Ubuntu 26.04 و fixtureهای محلی DoH/DoT/SOCKS5/مستقیم اجرا شد؛ هیچ resolver/exit
عمومی، credential یا سرویس/شبکهٔ host استفاده/تغییر نکرد و
container/network/workdir پاک شدند.
**شاهدهای runtime:** مسیر TUN→loopback forwarder (با static-redirect prototype؛
**relay متعلق به سرویس TUN اجرا/اثبات نشد**) → DoH از pool برای UDP/TCP،
A/AAAA، IPv4/IPv6، HTTP/2/TLS 1.3؛ IP-SAN/no-SNI و رد wrong SAN با صفر HTTP
query؛ NXDOMAIN/NODATA/TC، EDNS large/medium و TCP retry؛ concurrency با ID
یکسان؛ رد redirect/media-type/HTTP 500/timeout؛ fail-closed با exit/forwarder
مرده و صفر query مستقیم؛ hostname bootstrap با resolve در exit؛ DoT prototype
با ALPN `dot`؛ جداسازی `Proxy:nil` در برابر decoy env-proxy؛ و شبیه‌سازی
source-faithful systemd-resolved (`v261`): IPv4 UDP مستقیماً TUN را bypass کرد،
IPv6 UDP دوباره وارد TUN/DoH شد و TCP با reset شکست خورد؛ resolver روی subnet
متصل نیز bypass شد. `/etc/resolv.conf` (baseline loopback) هش ثابت داشت و D21
canary scan سطوح محصولی container A صفر match بود.
**یافته‌های اصلاحی:** stock HTTP/2 `Transport.RoundTrip` POST را روی
GOAWAY/REFUSED_STREAM/conn unusable دوباره می‌فرستد (`isReplayable` فقط HTTP/1
است)؛ prototype با Go `Transport.NewClientConn` + `ClientConn.RoundTrip` روی
یک اتصال و body یک‌بارمصرف کار می‌کند و در GOAWAY یک connection/SERVFAIL ثبت
کرد. `freedom.settings.redirect` در helper فعلی ثابت است؛ پس سرویس TUN به relay
کوچک loopback با outbound ثابت و ذخیرهٔ DNS mode/target در lease نیاز دارد
(adopt/dead-route fail-closed). parser EDNS باید answer/authority را skip کند؛
`DefaultTransport`/`ProxyFromEnvironment` مسیر DoH را از env منحرف می‌کند؛
systemd-resolved per-link sockets با `IP_UNICAST_IF`/`IPV6_UNICAST_IF` و
`SO_BINDTOIFINDEX`/unbind رفتار یکدست پوشش ندارند و تصمیم D15/D29 لازم است.
cache از توصیهٔ قبلی به **بدون cache در اولین release** تغییر کرد؛
hostname-via-exit (نیازمند D31 revision در صورت انتخاب)، سقف EDNS/UDP و
سیاست ECS/DoT/DoQ/FakeIP و transport تک‌تلاش در تصمیم‌های به‌روزشده (۱۶ مورد)
آمدند؛ D21 برای resolver URL به‌عنوان config صریح کاربر استثنای مستند دارد.
**checkهای اجراشده:** `gofmt` روی `spike/tun/r16i2/{fixture,forwarder}/main.go`؛
`go build`/`go vet` برای fixture/forwarder؛ `python3 -m py_compile` روی
`probe.py`؛ `bash -n` روی `run.sh`؛ اجرای کامل `bash spike/tun/r16i2/run.sh` با
exit 0 روی شبکهٔ internal (شاهد `07b-doh-goaway` با `goaway_connections=1` و
پوشش دقیق systemd)؛ پاک‌سازی container/network/workdir؛ `git diff --check` و
جست‌وجوی مسیر/secret/private. **بازبینی مستقل:** نسخهٔ اول audit نشد و یافته‌ها
اعمال شدند؛ بازبینی مستقل نهایی قرارداد/کد محصول موضوع milestone بعدی است.
**قدم بعد:** پاسخ کاربر به تصمیم‌های ۱–۱۶ (به‌ویژه تصمیم ۱۳ دربارهٔ
systemd-resolved و تصمیم ۱۶) و سپس نوشتن/تأیید contract و milestone پیاده‌سازی
جدا؛ هیچ تغییر رفتار/DNS تا آن زمان مجاز نیست.

**سازگاری `NO_PROXY` با httpx (پیگیری D64؛ ۲۰۲۶-۱۲-۰۴؛ درخواست کاربر؛ پیاده/تست؛ بازبینی مستقل `Ready with findings` و nitها رفع شد).**
روی یک VPS، پس از فعال‌شدن env مدیریت‌شده، یک سرویس پایتونی هنگام ساخت
`httpx.Client()` با `httpx.InvalidURL: Invalid port: ':'` مرد؛ علت، entryهای IPv6
CIDR در `NO_PROXY` (`fe80::/10` و `fc00::/7`) بود. بازتولید در venv تازه: httpx
0.27.2/0.28.1/0.29.0 روی هر IPv6 CIDR (شامل bypass) در ساخت کلاینت شکست می‌خورد؛
`::1`، IPv6 تکی، IPv4 CIDR، hostname، `requests` 2.34 و curl 8.18 سالم‌اند
(upstream: encode/httpx#3221، PR #3741). اصلاح: فهرست ثابت بدون IPv6 prefix
(فقط `::1`)، `NoProxyEntries` دیگر IPv6 CIDR نمی‌سازد، `bypass add` و tray همین
محدودیت را نشان می‌دهند؛ CIDRهای IPv6 همچنان در فهرست bypass معتبر و در router
direct هستند، پس سیاست مسیریابی/fail-closed تغییر نکرد و فقط یک hop لوپ‌بک برای
IPv6 local/LAN اضافه می‌شود. فایل‌ها: `internal/platform/targets.go`/`noproxy.go`
و تست‌ها، `internal/control/ops_bypass.go` و تست، `internal/trayui/menu.go` و تست،
`README.md`، `docs/{contracts,requirements,architecture,research}.md` و
`cmd/routelatch/help.go`. check: `gofmt` و `git diff --check` تمیز؛ overlay
`go build ./...` و `go vet ./...` سبز؛ overlay `go test -count=1 ./...` ۳۰/۳۰
پکیج ok (acceptance ۱۳۱٫۶s)؛ `-race` روی platform/control/trayui/cmd سبز.
بازبین فقط نقص رکورد/متن یافت (همین ورودی، تاریخ بازنگری D64، دقت «httpx
0.27–0.29» و شاهد research) و همه رفع شدند. **انتشار:** tag annotated `v1.21.1`
(object `ec8a86e590a0ea7d54f9b760b7e0bfc6ab484752`) روی commit
`2357349e2ecd52f31fab28ddcf3f1ebcec496b64`؛ CI main run `47354204277` سبز؛
Release run `47355329059` موفق و Release عمومی id `469288946` منتشرشده در
`2026-12-04T14:42:26Z` با ۱۷ دارایی و بدون بخش D60 (اقدام دستی ویژه لازم
نیست)؛ tarball amd64 دانلودشده خط `SHA256SUMS` را پاس کرد و `RouteLatch
v1.21.1` روی commit `2357349` را گزارش داد؛ build/upload محلی لازم نبود.
فایل‌های env با start بعدی بازنویسی می‌شوند و پروسه‌های در حال اجرا تا restart
خودشان env قبلی را دارند.

**گارد مقصدهای pool در پیشنهادهای تشخیصی (D65؛ ۲۰۲۶-۱۲-۰۴؛ درخواست کاربر؛ پیاده/تست، بازبینی مستقل در حال اجرا).**
پیشنهادهای خودکار برای آدرس `server` خود exitهای pool ساخته می‌شدند و لیست
پیشنهادهای واقعی را شلوغ می‌کردند. حالا `pool.EndpointMatches` مقصد را با
`Record.Server` (دامنه case-insensitive، IP پس از unmapping، مستقل از پورت و بدون
resolve) مقایسه می‌کند؛ `internal/diagnostics` با `IsPoolEndpoint` آن را در
eligibility رد می‌کند (reason ثابت `pool_endpoint`) و در مسیر خودکار حتی probe
نمی‌کند. `diagnose` دستی تلاش‌های bounded را نگه می‌دارد ولی `eligible=false`،
`reason=pool_endpoint` و بدون `proposal_id` برمی‌گرداند؛ `proposals.accept` هم
پیشنهاد pending با مقصد pool را با `policy_denied` رد می‌کند. بازبینی دور ۱
(`Ready with findings`) یک مورد مهم پیدا کرد: پذیرش suffix یک پیشنهاد معمولی
می‌توانست operand مشتق‌شده را روی `server` یکی از exitها بگستراند. `pool.EndpointCoveredBySuffix`
و گارد pending-only اضافه شد تا چنین suffixی رد شود ولی پذیرش exact همان پیشنهاد
باز بماند؛ خطاهای usage/وضعیت هم precedence خود را نگه می‌دارند. گزینه‌های
diagnostics به `Service.diagnosticsOptions` منتقل شد و تست production-wiring با
رکورد منطبق اضافه شد. فقط `server` مقایسه می‌شود؛ `SNI`/`Host`/`VerifyPeerCertByName`
عمداً خارج‌اند. `proposals recheck` برای پیشنهاد stale دستی می‌ماند ولی مسیر accept
آن بسته است. فایل‌ها:
`internal/pool/endpoint.go`/`endpoint_test.go`، `internal/diagnostics/{manager,eligibility,diagnostics_test}.go`،
`internal/control/{service,ops_props,ops_props_test}.go`، `cmd/routelatch/{execute,help,menu_filter_test}.go`،
`README.md` و `docs/{requirements,contracts,architecture}.md`. check: `gofmt` تمیز؛
`git diff --check` تمیز؛ overlay `go test -count=1 ./...` سبز (acceptance ۱۲۷٫۱۶s)؛
`-race` روی pool/diagnostics/control/cmd و `go vet` همان پکیج‌ها سبز. کامیت‌ها:
`a91998b` (گارد اصلی)، `beb54b6` (رفع یافته‌های دور ۱) و `99ee2ce` (nits دور ۲).
بازبینی مستقل: دور ۱ `Ready with findings` (پوشش suffix)، رفع؛ دور ۲
`Ready with findings` (تست/docs)، رفع؛ دور ۳ **`Ready`** بدون یافتهٔ ماده.
**انتشار (۲۰۲۶-۱۲-۰۴):** tag annotated `v1.21.2` (object
`0db746edd334bdbe1de6e5e2d5fa477b65ca6658`) روی commit
`28f8e944060f9a9e209774253438f63a12bb4678`؛ CI main run `47377374215` سبز؛
Release run `47381561219` موفق و Release عمومی id `469462944` منتشرشده در
`2026-12-04T17:04:25Z` با ۱۷ دارایی و بدون draft/prerelease؛ tarball amd64
دانلودشده خط `SHA256SUMS` را پاس کرد و `RouteLatch v1.21.2` روی commit
`28f8e94` را گزارش داد؛ بخش D60 لازم نبود. قدم بعد: R43 (پس از تصمیم/مجوز).

**گسترش پوشش UDP/QUIC (R43؛ پیشنهاد ۲۰۲۶-۱۲-۰۴؛ R43-11 انجام شد ۲۰۲۶-۱۲-۰۵؛ R43-1 در ۲۰۲۶-۱۲-۰۶ با R43-1b تکمیل شد (نمونهٔ اول باطل شد؛ یک exit SS AEAD و یک VMess عبور کردند)؛ R43-2 انجام و با `v1.23.0` منتشر شد ۲۰۲۶-۱۲-۰۶؛ R43-3 در ۲۰۲۶-۱۲-۰۷ با همین batch انجام و با `v1.24.0` منتشر شد؛ R43-6 انجام شد ۲۰۲۶-۱۲-۰۶؛ R43-7 انجام و با `v1.22.1` منتشر شد ۲۰۲۶-۱۲-۰۶؛ R43-9 انجام شد ۲۰۲۶-۱۲-۰۶ با verdict رد (D67)؛ R43-10 در ۲۰۲۶-۱۲-۰۷ با D68 انجام شد (verdict تعویق TPROXY/cgroup و تعویق/رد Windows/macOS/Android)؛ R43-4 در ۲۰۲۶-۱۲-۰۷ با D69 (passive-only) انجام شد و با `v1.25.0` منتشر شد؛ R43-8 در ۲۰۲۶-۱۲-۰۷ انجام شد (verdict: پیش‌فرض‌ها برای بارهای آزمون‌شده ثابت)؛ R43-5 در ۲۰۲۶-۱۲-۰۷ به‌صورت runtime ایزوله انجام شد (hysteria2/QUIC روی UDP/443، IPv6 و payload ۱۴۵۲، و Vision `-udp443` روی TCP/443 با مقصد UDP/443)؛ نمونهٔ provider/exit واقعی همچنان unproven است. R16-I-1 در ۲۰۲۶-۱۲-۱۹ با D80/A25 تأیید و A..F آن در ۲۰۲۶-۱۲-۲۱ پیاده/با fixture محلی اثبات و Ready شد، G مستندات نهایی/بازبینی‌شده است و `v1.29.0` (minor؛ همراه D81/A26 ادغام‌شده در `6eaaf5c`) در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد؛ R27 (D70) با `v1.26.0` منتشر شد).**
این بخش یک **نقشهٔ task پیشنهادی** است، نه مجوز شروع. مبنا `v1.21.2` (HEAD
`28f8e94`) و شاهدهای موجود است: ماتریس loopback در R16-J-4/J-6 PASS، نمونهٔ
exit واقعی در R16-J-5 صفر از ده (`0/10`) و محدودیت‌های مستند. هدف، بیشترین
پوشش **قابل‌اثبات** UDP/QUIC است؛ ادعای پوشش کامل بدون شاهد مجاز نیست. مرزهای
ثابت: `on-block` همچنان fail-closed، هیچ fallback مستقیم بی‌صدا، بدون DNS-through-pool
(R16-I-1 جداست)، بدون per-app/per-UID، بدون Windows/macOS/Android، بدون
root CA/MITM و بدون reimplement کردن transport. هر تغییر رفتار به اصلاح
قرارداد/پذیرش و بازبینی مستقل نیاز دارد. **check مشترک taskهای کد:** `gofmt`
تمیز، overlay `go build ./...`/`go vet ./...`، overlay `go test -count=1 ./...`،
`-race` روی پکیج‌های تغییرکرده، acceptance مربوطه و بازبینی مستقل پیش از اتمام.
`R43-11` انجام شد (۲۰۲۶-۱۲-۰۵)، `R43-1` اجرا شد (۲۰۲۶-۱۲-۰۶) ولی نمونه‌اش
بعداً به‌عنوان شاهد provider-block باطل شد (بیلد v1.21.2 پاسخ‌های pool را drop
می‌کرد)؛ J-5 (۰/۱۰، پیش از `6c03aad`) تنها نمونهٔ منفی معتبر می‌ماند و UDP/443
مستقیم هم روی این host عبور نکرد، و `R43-6` انجام و
با `v1.22.0` منتشر شد (۲۰۲۶-۱۲-۰۶). `R43-9` هم انجام شد (۲۰۲۶-۱۲-۰۶):
verdict **reject** (D67) — با pin فعلی هیچ engine‌ای CONNECT-UDP نمی‌دهد
(Xray فقط CONNECT-IP؛ sing-box 1.14.4 پیش از MASQUE/HTTP3)، Firefox تنها
مرورگر با CONNECT-UDP است ولی experimental/extension-only و trust گواهی
با H3 پیش‌فرض سازگار نیست؛ TUN تنها مسیر سیستم‌wide می‌ماند. قدم بعد (در آن
زمان): چون تنها نمونهٔ معتبر real-exit منفی بود (J-5 ۰/۱۰) و شاهد عبور UDP از
exit واقعی در دست نبود، `R43-7` (سخت‌کردن sniff QUIC،
offline) انجام شد و parser/تست/مستندات محلی را تقویت کرد؛
`R43-2` (UDP Shadowsocks/VMess) هم انجام شد (۲۰۲۶-۱۲-۰۶) و فقط loopback/source
اثبات می‌کند، نه real-exit. سپس `R43-1b` (۲۰۲۶-۱۲-۰۶، `v1.23.0`) اجرا شد و
یک exit واقعی SS AEAD (STUN/NTP/QUIC) و یک exit VMess (NTP) عبور کردند؛ بقیهٔ
exitها timeout/refusal بودند و پروتکل‌های دیگر همچنان unprovenاند. `R43-3`
(XHTTP) در ۲۰۲۶-۱۲-۰۷ انجام شد و H2/TLS، REALITY/H2 و H3/QUIC را روی loopback
(engine + محصول) اثبات کرد؛ real-exit آن unproven است. `R43-10` در ۲۰۲۶-۱۲-۰۷ با
verdict تعویق/رد بسته شد (D68: TPROXY/nftables/cgroup جایگزین capture است نه پوشش
بیشتر؛ Windows/macOS/Android milestone جدا می‌خواهند). `R43-4` در ۲۰۲۶-۱۲-۰۷ با
D69 (passive-only) انجام شد؛ `R43-8` در ۲۰۲۶-۱۲-۰۷ در محیط ایزوله انجام شد
(verdict: پیش‌فرض‌ها برای بارهای آزمون‌شده ثابت)؛ `R43-5` در ۲۰۲۶-۱۲-۰۷ با یک محیط hysteria2/UDP443 ایزوله انجام شد؛ فقط نمونهٔ provider/exit واقعی باقی می‌ماند. در سشن جدید،
پیش از شروع، gate همان task، وضعیت plan و `git status` بررسی شود؛ taskهای
«نیازمند تصمیم» بدون پاسخ صریح کاربر شروع نشوند.

**R43-1 — تشخیص علت `0/10` و شاهد واقعی UDP از exitهای عمومی.**
**دروازه:** استفاده از pool/exit عمومی/منبع واقعی نیازمند مجوز صریح همان جلسه و
پنجرهٔ تازهٔ D42 است. **خروجی:** سند شاهد در `spike/tun/`، نه تغییر کد محصول.
**کار:** حداکثر ۱۰ exit با اولویت providerهایی که UDP را فعال می‌دانیم؛ شامل
Trojan/VLESS (ترجیحاً `raw` و `ws+tls`)، SS/VMess پس از R43-2، یک hysteria2
غیر-cooling و در صورت وجود SOCKS5؛ IPv4 و یک نمونهٔ IPv6. برای هر exit حداکثر
۳ datagram (STUN binding، QUIC Initial به یک endpoint عمومی H3، و یک UDP echo)
با deadline ۲s و هم‌زمانی حداکثر ۲. کنترل: همان datagram از مسیر direct و یک
TCP به همان exit. اگر نوع probe از متن D42 فراتر رفت (مثلاً QUIC Initial به‌جای
STUN)، اصلاح/تأیید D42 و سقف‌ها قبل از اجرا لازم است. اگر دسترسی مجاز به پنل
provider بود، صرفاً وضعیت UDP relay بررسی شود؛ هیچ credential/link ثبت نشود. **پذیرش:** برای هر exit نتیجه
`carried`/`refused`/`ambiguous` با شاهد typed؛ تفکیک «block سمت provider» از
«عیب مسیر محصول»؛ اگر عیب محصول دیده شد، task جدا با reproduction باز شود.
در غیر این صورت نتیجه در `contracts §11.5` و README به‌عنوان limit واقعی
به‌روز شود. این task تعیین می‌کند آیا کارهای بعدی پوشش واقعی می‌سازند یا فقط
پوشش source/loopback را زیاد می‌کنند.

**انجام شد (۲۰۲۶-۱۲-۰۶).** مجوز کاربر: اجرای کامل R43-1 با سقف‌های مستند و
اصلاح محدود D42 برای سه probe (STUN binding، QUIC Initial/handshake به H3 عمومی،
UDP echo/echo-like غیر53) + کنترل same-datagram direct + یک TCP/exit + کپی
read-only pool. سقف اصلی همان اصلاح «≤۳ datagram به ازای هر exit» بود؛ چون یک
handshake واقعی QUIC چند datagram می‌فرستد، کاربر **۲۰۲۶-۱۲-۰۶ پس از اجرا**
انحراف را پذیرفت: سقف اکنون «≤۳ probe attempt به ازای هر exit» است و یک handshake
QUIC می‌تواند چند datagram بفرستد (E09: ۸ datagram؛ تعداد بقیهٔ handshakeها ثبت
نشد). قانون نمونهٔ `contracts.md §11.5` («≤۳ datagram ساختگی») بدون تغییر ماند؛
این استثنای محدود همان نمونه بود. اجرا: ۱۰ exit (۷ Trojan `ws+tls`، ۲ VLESS
`ws+tls`، ۱ VLESS `raw+tls` Vision)، همه IPv4؛ pin دستی و `all-proxy`؛ ۳۰ probe
class. نتیجه: TCP ۱۰/۱۰ carried؛ STUN ۰/۱۰ و NTP ۰/۱۰ (timeout مبهم، بدون
شمارنده)؛ QUIC ۰/۱۰ (۹ timeout و ۱ refusal با `blocked_capability` برای gap
مستند Vision/443)؛ کنترل direct STUN/NTP carried. **اصلاح پس از بازبینی
(۲۰۲۶-۱۲-۰۶):** برخلاف تفسیر اولیه، این نمونه شاهد provider-block یا «نبود عیب
مسیر محصول» نیست: بیلد آزمون‌شده v1.21.2 (`28f8e94`) شامل `6c03aad` است و reader
پاسخ pool در frontend برای مسیر pool شروع نمی‌شد، پس پاسخ‌های pool پیش از کلاینت
drop می‌شدند. کنترل direct این نقص را رد نمی‌کند چون از سوکت مستقیم frontend
استفاده می‌کند؛ پس timeoutهای STUN/NTP را نمی‌توان به provider/exit نسبت داد.
J-5 (۲۰۲۶-۱۱-۳۰، پیش از `6c03aad`) جدا معتبر می‌ماند. نقص relay در R43-2 اصلاح
شد؛ در آن تاریخ عبور UDP از exit واقعی unproven بود. شاهد: `spike/tun/R43-1-REAL-POOL.md` و
`spike/tun/evidence/r43-1-2026-12-06/`. **ایزوله/سکرت:** live instance در شروع
فعال بود (خلاف فرض بریف) ولی تغییر نکرد؛ isolated به‌خاطر peer guard، TUN زنده را
رها کرد و egress خود را روی interface فیزیکی bind کرد؛ before/after route/rule/env/
resolv و pids/listeners/TUN since یکسان ماند و یک capture مستقل post-run
(`04-postrun-state-check-2026-12-06.txt`، پس از اجرا نه هم‌زمان) همان route/rule/
env/resolv و TUN since را تکرار کرد؛ فقط source-address یک TCP probe بررسی شد و
برای کنترل‌های UDP مستقیم capture منبع گرفته نشد. هیچ credential/link/host/IP/port
در شاهد نیست. **check:** `git diff --check` تمیز؛ docs-only، بدون تست Go. **اثبات‌شده:**
مسیر محصول UDP را می‌پذیرد/تلاش می‌کند، TCP هر ۱۰ exit کار می‌کند، direct UDP کار
می‌کند، محصول موفقیت جعلی نمی‌سازد و gap Vision/443 را typed می‌کند. **اثبات‌نشده:**
عبور UDP از هر exit واقعی، hysteria2/QUIC واقعی، SOCKS5 exit، IPv6 واقعی، UDP/443
واقعی، `raw` Reality (cooling). **قدم بعد (پیش از R43-1b):** چون تنها نمونهٔ
معتبر real-exit منفی بود (J-5 ۰/۱۰) و شاهد عبور UDP از exit واقعی در دست نبود، اولویت به
R43-6/9/11 (صداقت پوشش و مسیر SOCKS5) داده می‌شود؛ R43-2/3 بعد از آن و بدون شاهد
exit تازه پوشش real-exit نمی‌سازند؛ R43-5 در محیط ایزوله انجام شد؛ فقط نمونهٔ provider/exit واقعی hysteria2/UDP443 باقی است.

**اجرای دوم — R43-1b (انجام شد ۲۰۲۶-۱۲-۰۶).** HEAD در شروع `5d86a84` (تمیز)؛
بیلد منتشرشدهٔ `v1.23.0` روی commit `47df063` استفاده شد (نه بیلد معیوب
v1.21.2). مجوز کاربر همان روز: نمونهٔ کامل با ≤۱۰ exit، ≤۳ probe attempt
(STUN binding، handshake واقعی QUIC به H3 عمومی، یک NTP echo-like)، deadline
۲s، هم‌زمانی ≤۲، یک TCP و کنترل same-datagram direct، و همان اصلاح «QUIC
handshake چند datagram می‌فرستد» با ثبت تعداد واقعی. ۱۰ exit IPv4 با pin دستی
در `all-proxy` و `on-block`: ۳ Trojan `ws+tls`، ۳ VLESS `ws+tls`، ۱ VLESS
`raw+tls` Vision، ۲ SS AEAD `raw` و ۱ VMess `raw+tls`. **نتیجه (مسیر SOCKS5 UDP ASSOCIATE؛ `tun_enabled=false`):** TCP control ۱۰/۱۰
(فقط SOCKS5 CONNECT reply؛ remote reachability مستقل اثبات نشد)؛ STUN فقط E08 (SS AEAD، ۳۰۵ms)؛ NTP در E08 (۲۷۶ms) و E10 (VMess،
۱۹۵۳ms)؛ QUIC فقط E08 (۳۳۶ms، ۹ datagram؛ بقیه ۸ datagram و timeout/refusal). E07
(Vision بدون `-udp443`) فقط UDP/443 را با `blocked_capability` (delta ۸) رد
کرد؛ بقیه timeout مبهم و بدون شمارندهٔ pool/payload/fallback؛ NTP E07 به
۵۰۴۵ms رسید چون deadline ۲s پیش از resolve نام شروع می‌شد و کار پیش از send
(بدون زمان‌گیری جدا) آن را مصرف کرد، پس آن نتیجه خارج از deadline مجاز (ambiguous، بدون reply) ثبت شد. کنترل direct
همان TCP/STUN/NTP را carried کرد و QUIC direct روی این host timeout شد، پس
E08 مسیر exit را نشان می‌دهد. **تغییر نسبت به نمونهٔ باطل:** این بیلد fix
relay پاسخ pool (R43-2) را دارد و همان مسیر end-to-end اجرا شد؛ همچنین SS/VMess
پس از R43-2 پوشش گرفتند. **اثبات‌شده (فقط همین محدوده، مسیر SOCKS5):** عبور UDP از یک exit
واقعی SS AEAD (`raw`/`aes-256-gcm`: STUN/NTP/QUIC) و NTP از یک exit واقعی VMess
(`raw+tls`). **اثبات‌نشده:** مسیر TUN تا exit واقعی، Trojan/VLESS، SS2022، hysteria2 (cooling)، SOCKS5،
REALITY (cooling)، XHTTP، IPv6 (بدون رکورد usable)، VMess STUN/QUIC و فرمان
سادهٔ 53/443. **ایزوله/سکرت:** live instance فعال ماند؛ isolated با HOME/XDG
موقت، data-dir و portهای 18317/18318، `tun_enabled=false` و peer guard، egress
را روی `wlp0s20f3` bind کرد (source-address یک TCP probe بررسی شد)؛ before/after
route/rule/env/resolv hash و pids/listeners/TUN since یکسان ماند؛ پس از توقف،
read-only re-check (`05-cleanup.txt`) نبود listener 18317/18318، process و
`/tmp/opencode/r43-1b-*` را نشان داد. شاهد: `spike/tun/R43-1b-REAL-POOL-2026-12-06.md`
و `spike/tun/evidence/r43-1b-2026-12-06/`. **check:** `git diff --check` تمیز؛
docs/evidence-only، بدون تست Go (کد محصول تغییر نکرد). **قدم بعد:** R43-3
(XHTTP) یا R43-5 (hysteria2/UDP443؛ ایزوله انجام شد، provider واقعی باقی است)؛ برای پروتکل‌های دیگر (Trojan/VLESS،
SS2022، hysteria2، SOCKS5، IPv6) یک پنجرهٔ مجاز D42 تازه با exitهای معلوم‌به‌UDP
لازم است. هیچ عیب مسیر محصول دیده نشد؛ task نقص جدا باز نشد.

**R43-2 — فعال‌کردن UDP برای Shadowsocks و VMess.**
**دروازه:** D42 پوشش حداکثری را می‌خواهد ولی D58 صریحاً UDP آن‌ها را خارج
دانسته بود؛ نیازمند اصلاح/تصویب قرارداد و افزودن ردیف‌های A18 است.
**دامنه:** `internal/engine/udp.go` (حذف gap ثابت و طبقه‌بندی refusal/timeout)،
`internal/engine/config.go` (اطمینان از outbound درست)، تست‌های
`internal/engine/*udp*_test.go` و `internal/frontend/udp_test.go`،
`docs/contracts.md §11.5` و README. **نکته‌های فنی:** Shadowsocks در هستهٔ
pin‌شده UDP را به‌صورت packet جداگانه می‌فرستد و stream/TLS روی آن اثر ندارد؛
پس سرور/شبکه باید UDP را باز بگذارد و نباید با موفقیت TCP اشتباه شود. VMess از
XUDP روی stream استفاده می‌کند و به mux.cool عمومی نیاز ندارد؛ cipherهای مجاز و
هر تنظیم `xudpConcurrency` که pin لازم دارد باید صریح بررسی شود. **پذیرش:** echo واقعی loopback
روی IPv4/IPv6 و payloadهای ۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲؛ در `on-block` drop +
`blocked_capability`/counter و در `on-fallback` direct + warning؛ timeout
مبهم نباید capability cache بسازد؛ health/ranking/cooldown TCP تغییر نکند.
**ریسک:** SS UDP مسیر جدا از TLS است؛ VMess UDP به پشتیبانی سرور و transport
وابسته است. ادعای exit واقعی فقط با یک نمونهٔ معتبر و تازه ممکن است، نه با
loopback؛ نمونهٔ R43-1 باطل شد (رگرسیون پاسخ‌های pool).

**انجام شد (۲۰۲۶-۱۲-۰۶).** مجوز/تصویب: کاربر در ۲۰۲۶-۱۲-۰۶ با «keep maximum
coverage» و «continue with what you think is best» اصلاح محدود D58 را مجاز کرد؛
این در D58/requirements ثبت شد. محدودیت‌های TCP import (SS AEAD/SS2022 بدون
plugin؛ VMess `alterId=0` و cipher/transport مجاز) باز نشدند. **کد:** gap ثابت
`Shadowsocks/VMess` از `udpStaticGap` حذف شد (XHTTP/HTTP/Vision gapها ماندند؛
XHTTP بعداً در R43-3 و فقط برای VLESS/Trojan حذف شد) و
`config.go` بدون تغییر ماند چون outbound فعلی SS/VMess دادهٔ UDP لازم را دارد
(VMess به `mux`/`xudpConcurrency` وابسته نیست). **اثبات runtime (loopback،
offline):** `TestUDPShadowsocksVMessMatrix` با هستهٔ pin‌شده، SS
`aes-128-gcm`/`aes-256-gcm`/`chacha20-poly1305`/`xchacha20-poly1305` و VMess
`auto`/`aes-128-gcm`/`chacha20-poly1305`، IPv4/IPv6، payloadهای
۱۲۰۰/۱۴۰۰/۱۴۷۲/۱۴۵۲ و drop over-cap ۱۴۷۳/۱۴۵۳ (مقصد غیر53/443). طبقه‌بندی
`TestUDPSSVMessRefusalClassification`: refusal صریح tracked →
`blocked_capability` + cache؛ timeout/خطای مبهم → `DestinationUnconfirmed` بدون
counter/cache. **acceptance محصول:** `TestSSVMessUDPThroughPinnedCore` با
binary واقعی، SS/VMess، مقصد domain روی IP محلی غیرloopback، echo برگشتی،
TCP health samples/EWMA/selection و `pool rerank` بدون تغییر، و canary D21 در
status، logها (stdout/stderr)، خروجی‌های CLI، `state.json` و `state.json.bak`. **یافتهٔ حین پذیرش:** reader پاسخ pool در
frontend از `6c03aad` (نسخهٔ v1.13.1، ۲۰۲۶-۱۲-۰۲) فقط برای route direct شروع
می‌شد و پاسخ‌های pool را drop می‌کرد؛ این رگرسیون تا v1.21.2 (`28f8e94`) هم
وجود داشت.
با `TestUDPPoolReplyRelayedToClient` و acceptance ثابت و در همین batch اصلاح شد
(reader برای pool هم شروع می‌شود؛ shared-direct همچنان با `serveDirect`). J-5
(۲۰۲۶-۱۱-۳۰) پیش از `6c03aad` اجرا شد، پس این یافته علت ۰/۱۰ J-5 نیست.
**check (اجرا‌شده ۲۰۲۶-۱۲-۰۶):** `gofmt -l internal cmd` خالی؛
`git diff --check` تمیز؛ overlay `go build ./...` و `go vet ./...` سبز؛
`go test -count=1 ./internal/engine ./internal/frontend` سبز (12.2s/6.8s)؛
full overlay `go test -count=1 ./...` سبز شامل acceptance (141.2s)؛
`go test -race -count=1` روی engine/frontend/acceptance سبز
(40.5s/7.9s/174.6s). یک اجرای هم‌زمان اولیهٔ `-race` یک failure نامشخص در
acceptance داد؛ rerun همان مجموعه و اجرای دوبارهٔ acceptance تنها سبز بود و
race دیگری دیده نشد. **اصلاح پس از بازبینی (۲۰۲۶-۱۲-۰۶):** ماتریس loopback با
SS `chacha20-poly1305`/`xchacha20-poly1305` و VMess `aes-128-gcm` گسترش یافت
(runtime PASS)؛ VMess 53/443 source-inferred علامت خورد؛ ادعای canary D21 به
سطوح واقعی تست (`status`، logها، خروجی‌های CLI، `state.json`، `state.json.bak`)
اصلاح شد؛ متن‌های R43-1 به‌عنوان شاهد provider باطل شدند. check دوباره:
`gofmt -l internal cmd` خالی؛ `git diff --check` تمیز؛ overlay `go build ./...`
و `go vet ./...` سبز؛ `go test -count=1 ./internal/engine ./internal/frontend
./internal/acceptance` سبز (12.0s/6.7s/131.1s)؛ full overlay
`go test -count=1 ./...` سبز (acceptance 134.7s)؛ `-race` روی
engine/frontend/acceptance سبز (46.8s/8.0s/172.2s). **مستندات:** D58 narrow amendment، A18، §11.5/§11.9،
README/architecture/doc.go/research. **محدودیت:** SS2022 فقط source-inferred؛
VMess 53/443 فرمان UDP ساده و فقط source-inferred (مقصد ممتاز bind نشد)؛ XHTTP
برای R43-3 و Vision `-udp443` gap دست‌نخورده‌اند. در زمان این batch هیچ سلول
real-exit ارتقا نیافت (J-5 ۰/۱۰ معتبر؛ نمونهٔ R43-1 باطل بود)؛ `R43-1b` بعداً
فقط سلول‌های SS AEAD و VMess را در محدودهٔ همان نمونه ارتقا داد.
**انتشار (۲۰۲۶-۱۲-۰۶):** tag annotated `v1.23.0` (object
`8b7bd48d5e351d4506295c0679f618c6b97ed649`، ساخته‌شده با `--cleanup=verbatim`)
روی commit `47df0636b3f78beaca6cee52d4cb7480973589a8`. اجرای CI روی commit اولیهٔ
`72533a8` در canary محیط status، `TestEnvStatusNeverLeaksRestorePointValues`،
شکست خورد چون رشتهٔ خالی «8080» با مسیر تصادفی temp تست برخورد می‌کرد؛ `47df063`
canary را به `":8080"` تغییر داد و اجرای CI main run `47685485911` روی همان
commit سبز شد (tag push run `47686100324` هم سبز). Release run `47686100279`
موفق و Release عمومی id `471441013` منتشرشده در `2026-12-06T18:42:42Z` با ۱۷
دارایی و بدون draft/prerelease؛ `routelatch-v1.23.0-linux-amd64.tar.gz`
دانلودشده خط `SHA256SUMS` را پاس کرد (`9504f349…`) و باینری استخراج‌شده
`RouteLatch v1.23.0` روی commit `47df063` را گزارش داد؛ بخش D60 لازم نبود.
flake قبلی `6b2a836` از قبل در backlog تأیید ثبت شده است.
**قدم بعد:** R43-3 (XHTTP) انجام شد؛ R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است؛ R43-2
real-exit نمی‌سازد.

**R43-3 — بستن gap انتقال XHTTP برای UDP.**
**دروازه:** XHTTP الان gap مستند است؛ نیازمند اصلاح قرارداد/پذیرش است.
**کار:** بررسی رفتار هستهٔ pin‌شده: XHTTP باید pure XUDP بفرستد و mux.cool
روی آن فعال نشود (شاهد تحقیق در `docs/research.md`). حذف gap ثابت برای
VLESS/Trojan (و VMess در صورت فعال‌شدن UDP) و اطمینان از عدم درج `mux`/XUDP
ناسازگار در config. **پذیرش:** ماتریس loopback XHTTP روی H2 (`tls`/REALITY) و
در صورت پشتیبانی pin روی H3، حالت‌های packet-up/stream-up، IPv4/IPv6 و
payload cap؛ اندازه‌گیری تأخیر/overhead و رفتار fallback. اگر core یا
server/transport قابلیت را نداد، gap حفظ و با شاهد مستند شود؛ «حدس موفقیت»
مجاز نیست. **ریسک:** H3 خودش QUIC است و لایه‌بندی UDP/XUDP/QUIC باید با
اندازه‌گیری تأیید شود.

**انجام شد (۲۰۲۶-۱۲-۰۷).** مجوز: کاربر در ۲۰۲۶-۱۲-۰۶ با «keep maximum
coverage» و «continue with what you think is best» حذف همین gap محدود و
به‌روزرسانی D24/D42/§11.5/README را مجاز کرد. **کد:** gap ثابت XHTTP فقط برای
رکوردهای flow-empty VLESS/Trojan در `internal/engine/udp.go` حذف شد؛ یک گارد
صریح، VLESS با flow `xtls-rprx-vision` یا `xtls-rprx-vision-udp443` روی XHTTP
را در هر پورت UDP به‌صورت gap نگه می‌دارد (`TestUDPVisionXHTTPIsCapabilityGap`).
HTTP، Vision/443 و VMess XHTTP (که import/engine آن را رد می‌کند) دست‌نخورده‌اند.
`config.go` تغییر نکرد چون `xhttpSettings` از قبل allow-list بود و هیچ
`mux`/`xudpConcurrency`/`downloadSettings` تولید نمی‌شود. **runtime-proven
(loopback):**
`TestUDPXHTTPTransportMatrix` با هستهٔ pin‌شده و UDP echo، VLESS/Trojan،
H2/TLS (packet-up/stream-up/stream-one)، REALITY/H2 (stream-one/stream-up) و
H3/QUIC با ALPN دقیق `["h3"]` (هر سه mode)، IPv4/IPv6 و payloadهای
۱۲۰۰/۱۴۰۰/۱۴۷۲(v4)/۱۴۵۲(v6)؛ over-cap ۱۴۷۳/۱۴۵۳ با `blocked_payload` drop شد.
**runtime-proven (محصول):** `TestXHTTPUDPThroughPinnedCore` با باینری واقعی و
`run --headless` در HOME/data-dir موقت، مسیر XHTTP (VLESS/Trojan ×
H2/H3/REALITY) را فقط روی IPv4 با payload ۱۴۰۰ و مقصد domain اجرا کرد؛ echo،
TCP health/EWMA/selection و `pool rerank` بدون تغییر، و canary D21 در
status/log/state PASS. IPv6 و بقیهٔ payload capها فقط در ماتریس engine اجرا شدند.
**config regression:** `TestXHTTPOutboundHasNoMuxOrXUDP`
نبود `mux`/`xudpConcurrency`/`xudpProxyUDP443`/`downloadSettings` و ALPN دقیق
H3 را پین می‌کند. **failure behavior:** refusal صریح tracked → cache؛
deadline expiry → `Timeout` و خطای مبهم → `DestinationUnconfirmed`، هر دو بدون
counter/cache (`TestUDPXHTTPFailureClassification` با subtest واقعی deadline)؛
on-block/on-fallback، caps، routing و TCP health/ranking در کد تغییر نکردند و
مسیرهای generic قبلی معتبرند، ولی هیچ سلول XHTTP-specific برای `on-fallback`
دوباره اجرا نشد و ادعای تازه‌ای برای آن ساخته نشد. **اندازه‌گیری
تأخیر/overhead:** benchmark مقایسه‌ای ثبت نشد؛ این ماتریس فقط عبور عملکردی
datagram و سقف payload را اثبات می‌کند. **source-inferred:** REALITY فقط H2 است،
`fp`/uTLS روی H3 اعمال نمی‌شود (Go TLS) و انتخاب mode در سورس pin‌شده دیده شد؛
XHTTP بدون TLS (H1) و انتخاب H3 برای TCP از قبل وجود داشت و در ماتریس R43-3
بررسی نشد (TCP-over-H3 فقط در سلول acceptance محصول عبور کرد). ALPN دقیق
`["h3"]` را هسته/config اعمال می‌کند، نه validation محصول؛ یک رکورد XHTTP
واردشده با ALPN چندعضوی H2 را انتخاب می‌کند و H3-proven نیست. ترکیب flow Vision
با XHTTP هم در import/config برای TCP پذیرفته می‌شود ولی برای UDP gap ثابت
می‌ماند و هیچ سلولی برای آن اجرا/ادعا نشد.
**check (اجرا‌شده ۲۰۲۶-۱۲-۰۷):** `gofmt -l internal cmd` خالی؛ `git diff --check`
تمیز؛ overlay `go build ./...` و `go vet ./...` سبز؛ `go test -count=1
./internal/engine ./internal/frontend ./internal/acceptance` سبز
(54.4s/6.6s/133.0s)؛ full overlay `go test -count=1 ./...` سبز (acceptance
131.3s)؛ `go test -race -count=1` روی engine/frontend/acceptance سبز
(98.0s/7.9s/172.0s).
**unproven:** هر سلول XHTTP/H3/REALITY روی exit/provider واقعی و IPv6 واقعی؛
HOL/MTU/latency روی H3 اندازه‌گیری نشد.
VMess XHTTP همچنان یک feature جدا (TCP+UDP) و بیرون از این batch است.
**انتشار (۲۰۲۶-۱۲-۰۷):** tag annotated `v1.24.0` (object
`5ee2bf951e63b98aa34dbab666b4a0957d45996d`، ساخته‌شده با `--cleanup=verbatim`)
روی commit `484801a088f6ce991f1b7b1a387899a97e32bc0a`. اجرای CI push روی main run
`47708970339` و اجرای tag push run `47709457914` سبز شدند. Release run
`47709458054` موفق و Release عمومی id `471591088` منتشرشده در
`2026-12-06T22:28:40Z` با ۱۷ دارایی و بدون draft/prerelease؛
`routelatch-v1.24.0-linux-amd64.tar.gz` (`2f2f025b…`) و
`routelatch_1.24.0_amd64.deb` (`6a968d49…`) دانلودشده هر دو خط `SHA256SUMS` را
پاس کردند و باینری استخراج‌شده `RouteLatch v1.24.0` روی commit `484801a` را
گزارش داد؛ بخش D60 لازم نبود (هیچ اقدام دستی پس از نصب/ارتقا نیست).
**قدم بعد:** R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است؛ R43-8 در ۲۰۲۶-۱۲-۰۷ در
محیط ایزوله انجام شد (verdict: پیش‌فرض‌ها برای بارهای آزمون‌شده ثابت)؛ R43-4 در
۲۰۲۶-۱۲-۰۷ با D69 (passive-only) انجام شد. R43-10 در ۲۰۲۶-۱۲-۰۷ با D68 بسته شد (تعویق/رد capture جایگزین و
پلتفرم‌های دیگر).

**R43-4 — انتخاب exit آگاه از UDP و failover کنترل‌شده.**
**دروازه:** تصمیم کاربر و قرارداد جدید؛ پیشنهاد opt-in، نه رفتار پیش‌فرض.
**وضعیت فعلی:** capability cache در حافظه و کلید exit+port است، فقط از refusal
صریح یاد می‌گیرد، ranking/failover جدا برای UDP ندارد و exit ناتوان فقط
block/direct می‌شود. **طرح پیشنهادی:** (۱) نمایش capability در `udp status`
و `pool list` بدون مقصد/دامنه؛ (۲) یادگیری از refusal موجود و در صورت تصویب
یک probe فعال bounded (STUN/QUIC، سقف شبیه D42) که health TCP را تغییر ندهد؛
(۳) در انتخاب خودکار، exit capable ترجیح داده شود؛ (۴) `udp_failover` opt-in
حداکثر یک exit دیگر را فقط در صورت refusal صریح امتحان کند و پین دستی را
بی‌صدا نشکند؛ (۵) اگر همه ناتوان بودند، همان block/direct سیاست فعلی؛
(۶) در صورت تصویب، NAT mapping سمت exit با STUN اندازه‌گیری و فقط به‌عنوان
وضعیت نمایش داده شود؛ full-cone تضمین نمی‌شود. اگر probe فعال تصویب شد، یک
سطح additive مثل `udp test`/`pool test --udp` برای سنجش دستی همان capability
بدون تغییر health TCP مفید است. **پذیرش:** تست capable/incapable، پین،
all-fail، تغییر `PolicyVersion`، عدم نشت مقصد/دامنه، عدم تغییر health TCP،
و شمارنده/هشدار failover. **ریسک:** probe فعال می‌تواند مصرف/دیده‌شدن exit را
زیاد کند؛ بودجه و رضایت صریح لازم است.

**انجام شد (۲۰۲۶-۱۲-۰۷) — passive-only، D69.** تصمیم کاربر: هیچ probe فعال UDP،
هیچ exit واقعی/TUN/سرویس/تغییر محیط، و هیچ «ترجیح اولیهٔ exit آگاه از UDP» در
این batch نیست؛ دلیل تعویق ترجیح اولیه: شاهد passive به ازای exit+port است و
انتخاب exit دیگر، انتخاب مشترک TCP را عوض می‌کرد. **پیاده‌سازی:** (۱) کش
capability همان bounded/TTL به شاهد مثبت passive (پاسخ datagram) و منفی
(رد صریح/گپ ثابت غیرشرطی) گسترش یافت؛ `pool list` فیلد `udp_capability`
سه‌حالتی دارد (capable فقط با شاهد مثبت بدون منفی؛ incapable فقط منفی؛
mixed/expired/absent/engine غایب → unknown) و هیچ port/مقصد/دامنه‌ای افشا
نمی‌شود. (۲) `udp_failover` additive در config (پیش‌فرض false، `omitempty`،
schema بدون تغییر) با `udp failover on|off` و `config set udp_failover on|off`؛
toggle زنده، بدون close/PolicyVersion/D13. (۳) در `frontend/udp.go` فقط پیش از
هر `Send` و فقط برای `*engine.UDPFlowError{Capability:true}` یک retry با همان
PolicyVersion و exclude exit اول؛ `PreviewUDPExit`/`PreviewForExcluding`
read-only است (نه `Selector.Current`/`switchedAt`، نه pin/health/ranking/
`state.SelectedExit`). pin دستی همان exit را برمی‌گرداند و retry نمی‌شود؛
timeout/ambiguous/payload/sidecar، بعد از Send و `migrateDirect` retry ندارند؛
bytes replay نمی‌شوند و exit نهایی registry می‌شود؛ all-fail همان block/direct
موجود است. (۴) شمارنده‌های flow `failover_attempts`/`failover_success`/
`failover_refused` و warning ثابت `udp_failover_used` بدون مقصد؛ `udp status`
setting + counters را additive نشان می‌دهد و human/JSON/tray build شدند (tray
در این batch آیتم failover ندارد و این صریح مستند است). **فایل‌ها:**
`internal/contract/{udp,state,udp_test}.go`،
`internal/engine/{udp,socks_udp,export_test,udp_test,udp_core_test}.go`،
`internal/pool/{select,select_exit,view,udp_select_test}.go`،
`internal/frontend/{frontend,udp,udp_helpers,helpers_test,udp_fakes_test,udp_test}.go`،
`internal/control/{udp,ops_udp,ops_pool,ops_status,service,protocol,ops_udp_test}.go` و
`internal/control/udp_failover_fence_test.go`،
`cmd/routelatch/{commands,execute,help,udp_test}.go`،
`docs/{requirements,contracts,architecture,implementation-plan}.md` و `README.md`.
**check:** `gofmt -l internal cmd` خالی؛ `git diff --check` تمیز؛ overlay
`go build ./...`/`go vet ./...` سبز؛ focused tests سبز: contract/pool، engine (UDP
capability و core reply)، frontend (failover/guards)، control (setting/pool
field/warning)، cmd/routelatch؛ full overlay `go test -count=1 ./...` همهٔ
پکیج‌ها ok (acceptance ۱۴۷٫۵۷۴s)؛ `-race` روی contract/pool/frontend/control/
cmd/routelatch و engine سبز. **اصلاح پس از بازبینی مستقل (۲۰۲۶-۱۲-۰۷):**
شمارندهٔ `blocked_capability` به واحد datagram برگشت: engine در open ردشده
چیزی نمی‌شمارد و frontend در `admit` همهٔ datagramهای queue را یک‌بار
(نه به‌ازای هر attempt) اضافه می‌کند؛ retry موفق صفر و all-fail یک-datagram
دقیقاً ۱ است (on-fallback که direct حمل می‌کند صفر). تست‌های تازه: مسیر واقعی
`pool.Dialer` + refusal تولیدشدهٔ engine، شاخهٔ مثبت capability در SOCKS5،
`unknown` بلافاصله پس از open در core، off/nil-wiring بدون preview، و
`fencedPool.PreviewUDPExit` واقعی برای stale/canceled که retry نمی‌سازد.
**check اصلاح:** `gofmt -l` خالی؛ `git diff --check` تمیز؛ overlay
`go build ./...`/`go vet ./...` سبز؛ engine/frontend/control/pool focused سبز؛
full overlay `go test -count=1 ./...` همهٔ پکیج‌ها ok (acceptance ۱۳۰٫۸۹۳s)؛
`-race` روی engine/frontend/control سبز. **شاهد/محدودیت:** همه تست‌ها
offline/loopback‌اند؛ هیچ UDP probe فعال، exit واقعی، TUN یا NAT-mapping
اندازه‌گیری نشد. نمایش `capable` فقط یعنی پاسخی برای همان exit+port دیده شده،
نه تحویل مقصد (R-32) و نه پوشش کامل؛ timeout همچنان entry نمی‌سازد. **قدم بعد:**
R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است و R43-8 در ۲۰۲۶-۱۲-۰۷ انجام شد؛ هر تصمیم تازه برای probe فعال یا
ترجیح اولیهٔ exit باید جدا و با شاهد/بودجه ثبت شود.
**انتشار (۲۰۲۶-۱۲-۰۷):** tag annotated `v1.25.0` (object
`68cba41814dabfb191303c43c8152b6d54320a41`، ساخته‌شده با `--cleanup=verbatim`)
روی commit `4c9c32d937465c437966e17e7189e4608da1134c`. اجرای CI push روی main run
`47777570091` و اجرای tag push run `47778440988` سبز شدند. Release run
`47778441036` موفق و Release عمومی id `471989426` منتشرشده در
`2026-12-07T08:22:10Z` با ۱۷ دارایی و بدون draft/prerelease؛
`routelatch-v1.25.0-linux-amd64.tar.gz` (`5b30e7e8…`) و
`routelatch_1.25.0_amd64.deb` (`e694dbbc…`) دانلودشده هر دو خط `SHA256SUMS` را
پاس کردند و باینری استخراج‌شده `RouteLatch v1.25.0` روی commit `4c9c32d` را
گزارش داد؛ بخش D60 لازم نبود (هیچ اقدام دستی پس از نصب/ارتقا نیست). دامنه
همان passive-only می‌ماند: هیچ probe فعال و هیچ ترجیح اولیهٔ exit آگاه از UDP
در این انتشار نیست (D69).

**R43-5 — شاهد واقعی hysteria2/QUIC، UDP/443 و IPv6. انجام شد با محدودیت / done-with-limits (۲۰۲۶-۱۲-۰۷؛ محیط ایزوله).**
**دروازه:** سرور واقعی hysteria2 و bind ممتاز UDP/443 نیازمند مجوز/محیط
ایزوله است. **کار:** یک exit hysteria2 غیر-cooling و سرور QUIC واقعی؛
UDP/443 با engine در netns و `CAP_NET_BIND_SERVICE` برای هر دو حالت Vision
`-udp443` و plain؛ IPv6 با payload ۱۴۵۲. **پذیرش:** datagram برگشتی با شاهد
typed یا ثبت صریح عدم‌دسترسی؛ به‌روزرسانی claimهای `contracts §11.5` و
A18. هیچ نتیجهٔ source-inferred به‌عنوان runtime ثبت نشود. کار برنامه‌ریزی‌شده
شامل Vision plain بود، ولی در اجرا فقط سلول `-udp443` ساخته شد؛ سلول اجرانشده
در پایین صریح ثبت شده است.
**اجرا:** `unshare -rn` (uid 0 و `CAP_NET_BIND_SERVICE` داخل netns،
`ip_unprivileged_port_start=1024`)، محصول ساخته‌شده از `2730a5c` با overlay و
Go 1.27.4، و sing-box 1.14.4 pin‌شده. دو exit hysteria2 محلی (IPv4/IPv6) با
گواهی محلی (CA موقت و leaf) import و در `all-proxy`/`udp_mode=on-block` pin شدند؛
probe مسیر SOCKS5 UDP ASSOCIATE با payload ۱۴۵۲ اجرا شد. سرور hysteria2 روی
UDP/443 و مقصد echo روی TEST-NET محلی bind شدند. برای Vision، یک سرور Xray
محلی با flow `xtls-rprx-vision-udp443` روی TCP/443 و echo مقصد UDP/443 اجرا
شد.
**نتیجه:** IPv4 و IPv6 هر دو datagram ۱۴۵۲ بایتی را byte-identical برگرداندند؛
AF_PACKET (aggregate، بدون مقصد) ۱۴ QUIC Initial و ۲۲ long-header با نسخهٔ
`00000001` را روی UDP/443 دید (تفکیک v4/v6: ۴۴/۷۴ packet). `ss` بایند ممتاز
`loopback-v4:443` و `loopback-v6:443` را برای sing-box و TCP/443 را برای
سرور Vision نشان داد. پس از توقف سرور hysteria2، probe همان exit با
`recv_timeout` (برچسب probe قدیمی) و بدون datagram جدید echo شد؛ همین کنترل برای سرور Vision هم
تکرار شد. مسیر Vision با flow `-udp443` یک echo ۱۴۵۲ بایتی را از طریق
۳۶ packet TCP/443 (شامل handshake/TLS) و مقصد واقعی UDP/443 عبور داد؛
رکورد Vision بدون flow اجرا نشد و `udp_capability` آن `unknown` ماند.
**سلول‌های اجرانشده (ثبت صریح عدم‌دسترسی):** (۱) Vision بدون flow (plain) —
اجرا نشد، چون این fixture فقط رکورد `-udp443` را pin و probe کرد؛ gap مستند آن
بدون تغییر می‌ماند. (۲) هر exit/provider واقعی، TUN، IPv6 عمومی و QUIC عمومی —
خارج از دامنهٔ ایزوله و اجرا نشد. (۳) payload بالاتر از ۱۴۵۲، loss/latency و
نشست طولانی — اندازه‌گیری نشد. هیچ‌کدام به‌عنوان runtime ثبت نمی‌شوند.
**محدودیت:** این شاهد **ایزوله/loopback** است: سرورها محلی‌اند، هیچ
provider/exit واقعی، TUN، IPv6 عمومی یا QUIC عمومی آزموده نشد و سلول‌های
real-exit همچنان unproven‌اند. `udp_capability=capable` فقط شاهد passive برای
همان exit+port است، نه تحویل مقصد. برچسب `recv_timeout` در شاهد 04/06 با probe
قبل از تفکیک stage ثبت شد و به‌تنهایی کنترل/associate را از recv رد نمی‌کند؛
شاهد معتبر no-fallback همان echo log با یک datagram موفق و بدون datagram جدید
پس از توقف سرور است (probe فعلی timeout هر stage را جدا برچسب می‌زند). هیچ
credential/link/UUID/آدرس سرور در شاهد ثبت نشد.
**شاهد:** `spike/tun/R43-5-HYSTERIA2-443.md` و
`spike/tun/evidence/r43-5-2026-12-07/`.
**check:** `git diff --check` تمیز؛ docs/evidence-only و harness فقط زیر
`spike/`؛ بدون تست Go محصول؛ snapshot قبل/بعد سرویس زنده، listenerها،
routeها، DNS، env و TUN یکسان. cleanup فقط حذف workdir، نبود process منطبق با
آن روی host، و نبود listener روی 443/8317/8318 (TCP+UDP) را ثبت کرد؛ netns
ناشناس `unshare -rn` در `ip netns list` دیده نمی‌شود و sweep داخل netns در
شاهد موجود فقط UDP بود، پس این cleanup اثبات عدم‌وجود namespace نیست.

**R43-6 — مسیر SOCKS5 UDP برای برنامه‌ها و صداقت env/desktop.**
**دروازه:** تغییر پیش‌فرض env لازم نیست؛ افزودن گزینهٔ `ALL_PROXY` با URL
SOCKS5 نیازمند تصمیم کوچک است. **کار:** مستندسازی این که listener SOCKS5
(`127.0.0.1:8318`) در `on-block`/`on-fallback` قابلیت UDP ASSOCIATE دارد و
برنامه‌های UDP-aware می‌توانند مستقیم از آن استفاده کنند؛ مرورگرها از SOCKS5
برای UDP استفاده نمی‌کنند (شاهد Chromium در `docs/research.md`). افزودن
گزینهٔ opt-in برای نوشتن `ALL_PROXY` به‌شکل SOCKS5 در حالی که `HTTP_PROXY`
/`HTTPS_PROXY` همان HTTP می‌مانند؛ مقدار باید remote-DNS باشد (`socks5h` در
curl و `socks5` برای کلاینت‌های عمومی، بسته به پشتیبانی) و انتخاب پیش‌فرض در
همان تصمیم ثبت شود؛ هشدار صریح که QUIC مرورگر فقط با TUN
پوشش دارد. `udp status`/tray می‌تواند «SOCKS5 UDP available / TUN needed for
QUIC» را بدون مقصد نشان دهد. **پذیرش:** تست env/default بدون تغییر، تست
کلاینت SOCKS5 UDP کنترل‌شده (نه مرورگر), README/help و هشدارهای روشن.
**فایل‌ها:** `internal/platform/launcher.go`، `proxyenv.go`،
`internal/control/ops_env.go`، `cmd/routelatch/help.go`، تست‌ها و README.

**ALL_PROXY اختیاری روی SOCKS5 (D66؛ ۲۰۲۶-۱۲-۰۶؛ درخواست/تصمیم کاربر؛ پیاده/تست؛ منتشرشده با `v1.22.0`).**
ترجیح additive `proxy_env.socks` (boolean، پیش‌فرض false، `omitempty`، schema state ۲ بدون تغییر) اضافه شد.
`platform.Targets.SOCKSAllProxy` تنها ورودی رندر است: با false خروجی
`BuildProxyEnvironment` بایت‌به‌بایت قبلی است (`ALL_PROXY=http://<HTTP listener>`) و با true
فقط `ALL_PROXY`/`all_proxy` به `socks5h://<SOCKS listener>` (پیش‌فرض
`socks5h://127.0.0.1:8318`، remote DNS) می‌رود؛ `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` و
هشت نام/ترتیب `ProxyEnvKeys` و مقادیرشان بدون تغییر ماند. `env.socks` با `socks=on|off`
پیش از نوشتن اعتبارسنجی می‌شود، `proxy_env.socks` را persist می‌کند و همان reconcile
listener-gated را صدا می‌زند؛ toggle در حالت applied فایل‌های managed و `Applied` map
restore point و `systemctl --user set-environment` را اتمیک بازنویسی می‌کند و در حالت off
فقط ترجیح را ذخیره می‌کند؛ stop/shutdown مقدار SOCKS را هم revert می‌کند. CLI
`env socks on|off` با prefix یکتای `on`/`of` (مبهم=`usage`/۲) اضافه شد؛ `env status`،
پاسخ JSON bare `env` (فیلد additive `socks`) و `exec` (که همان OpEnv را مصرف می‌کند) مقدار
را درست می‌بینند. tray تغییری نکرد. مستندات: D66، `contracts §4.9`/جدول CLI،
`architecture §10`، `help` و README (env + UDP/QUIC: SOCKS5 UDP برای برنامه‌های
UDP-aware، QUIC مرورگر فقط TUN). تست‌های تمرکزی: socks on/off و re-render،
idempotency/بدون بلوک تکراری، persistence و restart، revert مقدار قبلی socks5، env off/auto/
stopped، revert با listener بسته و `AppliedAt` ثبت‌شده، auto + desktop applied،
نگاشت `exec`/`replaceProxyEnv`، بودجهٔ ۳۰s برای `env.set`/`env.socks`،
JSON/help/CLI/control/bare-env، invalid usage. پوشش موجود UDP ASSOCIATE
(`internal/frontend/udp_test.go` و acceptance A12/A18) بدون شکاف و بدون شبیه‌سازی مرورگر اجرا شد؛
هیچ تست UDP جدید لازم نبود.
**check:** `gofmt -l` روی دایرکتوری‌های تغییریافته خالی؛ `git diff --check` تمیز؛ overlay
`go vet ./...` و `go build ./...` سبز؛ overlay `go test -count=1` روی
`internal/control`/`platform`/`store`/`contract`/`cmd/routelatch` سبز؛ overlay
`go test -count=1 ./...` سبز (acceptance ۱۳۰٫۰۸۹s)؛ `-race` روی همان بسته‌های تغییریافته سبز.
هیچ probe شبکه، نصب، TUN یا تغییر env/دسکتاپ روی محیط واقعی اجرا نشد؛ CLI mutating روی
temp HOME/XDG نبود چون فقط در تست‌های Go با fake runner اجرا شد.
**انتشار (۲۰۲۶-۱۲-۰۶):** tag annotated `v1.22.0` (object
`feb280b911549570a94e655a6d2df39dddb340af`، ساخته‌شده با `--cleanup=verbatim`)
روی commit `79332aa1c659743ac1b929e969e64a78b9f26e7d`؛ CI main run
`47643936696` پیش از تگ روی همان commit سبز شد؛ Release run `47644469869`
موفق و Release عمومی id `471137517` منتشرشده در `2026-12-06T11:43:05Z` با ۱۷
دارایی و بدون draft/prerelease؛ `routelatch-v1.22.0-linux-amd64.tar.gz`
دانلودشده خط `SHA256SUMS` را پاس کرد (`e079ff2e…`) و باینری استخراج‌شده
`RouteLatch v1.22.0` روی commit `79332aa` را گزارش داد؛ بخش D60 لازم نبود
(هیچ اقدام دستی پس از نصب/ارتقا نیست؛ `env socks` opt-in است).
**قدم بعد:** R43-6 کامل شد و منتشر شد؛ R43-7 (سخت‌ترکردن sniff QUIC، offline)
هم کامل شد؛ R43-8 (سنجش سقف/MTU در محیط ایزوله) بعداً در ۲۰۲۶-۱۲-۰۷ انجام شد؛ R43-2 بعداً انجام
شد (۲۰۲۶-۱۲-۰۶؛ loopback/source) و R43-3 هم در ۲۰۲۶-۱۲-۰۷ با همین batch انجام
شد؛ R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است و R43-9 انجام شد
(reject، D67)؛ R43-4/8 تصمیم/محیط‌محور بودند و هر دو انجام شدند.
R43-6 هیچ task باز دیگری را مسدود نمی‌کند و رفتار UDP/routing/TUN را تغییر نداد.

**R43-7 — سخت‌ترکردن sniff QUIC برای پوشش دامنه.**
**کار:** پشتیبانی مطمئن‌تر از Initialهای coalesced/چندبخشی (از جمله
ClientHello بزرگ/PQ)، 0-RTT، نسخه‌های v1/v2/draft29 و ورودی خراب؛ حفظ guard
ECH و سقف ۴ datagram/8KiB/10ms. **پذیرش:** تست‌های parser و frontend؛ دامنه
برای Initial تقسیم‌شده کار کند؛ ECH/نسخهٔ ناشناس همچنان IP/CIDR-only بماند؛
افزایش تأخیر مسیر غیرQUIC <۱۰ms و بدون persist دامنه.

**انجام شد (۲۰۲۶-۱۲-۰۶).** parser هدر بلند نسخه‌محور شد (v1/draft29:
Initial=0، 0-RTT=1، Handshake=2، Retry=3؛ v2: Initial=1، 0-RTT=2،
Handshake=3، Retry=0) تا v2 Retry با Length جعلی skip نشود و v2
Handshake به‌عنوان Retry رد نشود. coalesced Initial+Initial و Initial+0-RTT،
skip بسته‌های غیرInitial با Length، و بازسازی CRYPTO تکراری/هم‌پوشان/
خارج‌از‌ترتیب تا ۴ datagram/8KiB پوشش داده شد؛ ClientHello بزرگ/PQ در همان
سقف دامنه می‌دهد و ClientHello بیش از 8KiB یا نیازمند بیش از ۴ datagram
IP-only می‌ماند. guard ECH به ESNI/ECH قدیمی `0xffce` گسترش یافت. ورودی
خالی/zero-filled/truncated/خراب بدون panic و بلافاصله IP-only است، ولی
Initial واقعاً split تا سقف منتظر می‌ماند؛ مسیر غیرQUIC همچنان بدون انتظار
است. fuzz seed برای datagram/CRYPTO/ClientHello افزوده شد و تست frontend با
parser واقعی، دامنهٔ Initial تقسیم‌شده را با dial target همان IP هدر تأیید
می‌کند. فایل‌ها: `internal/engine/{sniff.go,sniff_test.go,sniff_fuzz_test.go}`،
`internal/frontend/udp_sniff_test.go`، `docs/contracts.md` (§۱۱.۳/§۱۱.۶)،
`README.md` و همین plan. check: `gofmt` تمیز؛ `git diff --check` تمیز؛ overlay
`go build ./...`/`go vet ./internal/engine ./internal/frontend` سبز؛ overlay
`go test -count=1 ./internal/engine ./internal/frontend` سبز؛ overlay
`go test -count=1 ./...` سبز (acceptance ۱۳۲٫۵s)؛ `-race` روی engine/frontend
سبز. بازبینی مستقل «Ready with findings» بود؛ متن‌های Initial/split با پشتیبانی
واقعی هم‌راست شد، ورودی خراب از سقف ۴ datagram تفکیک شد، assertion D21 تست
frontend به canary محلی/سطوح درون‌حافظه محدود و به sweep معتبر control ارجاع
شد، و کران wall-clock غیرقطعی با sanity جایگزین شد. سقف‌ها، routing/`udp_mode`
و D21 بدون تغییر؛ هیچ دامنه‌ای persist/log نشد. **انتشار (۲۰۲۶-۱۲-۰۶):** tag annotated
`v1.22.1` (object `4e3f246b114c52b9ef6bca2fb2dbe076fa17cf87`، ساخته‌شده با
`--cleanup=verbatim`) روی commit `6b2a83688b68d68fd01515bf3bf4ef03f4b57800`؛ اجرای
اول CI main run `47671684537` در تست ناپایدار و بی‌ربط
`TestManualRestartDoesNotConsumeAutomaticBudget` (`internal/app/restart_test.go:447`،
«engine was not replaced»، ۸٫۲۸s) شکست خورد؛ diff به supervisor/restart دست نمی‌زند،
همان تست محلی ۲۰/۲۰ بار پاس شد (۲۰٫۲۸۵s) و re-run (attempt ۲) سبز شد، پس دروازهٔ
انتشار آن را پذیرفت؛ Release run `47672994826` موفق و Release عمومی id `471347687`
منتشرشده در `2026-12-06T16:33:02Z` با ۱۷ دارایی و بدون draft/prerelease؛
`routelatch-v1.22.1-linux-amd64.tar.gz` دانلودشده خط `SHA256SUMS` را پاس کرد و
باینری استخراج‌شده `RouteLatch v1.22.1` روی commit `6b2a836` را گزارش داد؛ بخش
D60 لازم نبود. **قدم بعد:** R43-7 کامل و با `v1.22.1` منتشر شد؛ R43-3 بعداً در ۲۰۲۶-۱۲-۰۷ انجام شد؛
R43-4/8 (تصمیم/محیط ایزوله) انجام شدند؛ R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است؛
R43-10 در ۲۰۲۶-۱۲-۰۷ با D68 بسته شد (تعویق/رد)؛ این task هیچ‌کدام را مسدود یا آزاد نکرد.

**R43-8 — اعتبارسنجی سقف‌ها/MTU و بار کنترل‌شدهٔ QUIC/WebRTC/high-churn.**
**کار:** اندازه‌گیری ۱۰۲۴ flow، صف ۶۴، idle ۱۲۰s و payload ۱۴۷۲/۱۴۵۲ زیر
بار کنترل‌شده در netns ایزوله؛ مقایسه با سقف‌های بالاتر؛ بررسی QUIC/PQ-like،
WebRTC-like، UDP بزرگ، datagram fragment‌شده، `blocked_frag` و high-churn/
چند-flow کوتاه (شکل synthetic؛ torrent واقعی اجرا نشد). تصمیم بر اساس داده:
ثابت ماندن یا config additive. **پذیرش:**
بدون رشد نامحدود حافظه/goroutine، dropها شمارش‌شده، بدون truncation بی‌صدا،
و ثبت baseline عملکرد. تغییر پیش‌فرض بدون داده مجاز نیست.
**انجام شد (۲۰۲۶-۱۲-۰۷) — verdict: پیش‌فرض‌ها برای بارهای آزمون‌شده ثابت
ماندند؛ هیچ تغییر کد/سقف/product patch انجام نشد.** محیط: `unshare -rn` (uid 0
در userns، `CAP_NET_ADMIN`، `/dev/net/tun` 0666، MTU 1500)، kernel
`7.0.0-48-generic`، product code `67cb4d4`، Go 1.27.4 و overlay pin‌شده. دو
harness زیر `spike/tun/capval/` (فقط test، با `RL_CAP_SPIKE=1`): (۱) stack
واقعی patch‌شده با `Stack.Input` و یک smoke با `/dev/net/tun` واقعی؛ (۲) باینری
ساخته‌شده از product code با exit محلی SOCKS5 UDP و
`udp_mode=on-block`/all-proxy. **اندازه‌گیری:** flow cap 1024 → 1024 flow، ۶۴
overflow و **۶۴ drop**، +۳٫۱MiB heap/+۶٫۹MiB RSS، goroutine 3→1027 و بازگشت به
baseline؛ variant اندازه‌گیری 4096 flow → +۱۲٫۴MiB/+۲۳٫۳MiB (خطی). queue 64 →
۶۴ پذیرش و **۱۰۰ drop**، ۸۹٬۶۰۰B صف، ۶۴ read دقیق ۱۴۰۰B؛ variant 256 →
۳۵۸٬۴۰۰B. idle 120s در **۲m00.011s** بسته شد (در 110s هنوز باز بود).
high-churn در-process: ۴۰۹۶ flow کوتاه در batchهای ۲۵۶تایی → ۴۰۹۶/۴۰۹۶ تحویل،
**۰ drop**، flow نهایی ۰ و goroutine 4→4 در ۳۸ms (variant: ۴۶ms).
fragment: ۳۰۰۰B خارج‌از‌ترتیب reassemble و محتوا تأیید شد؛ **کران ۶۴ واقعاً
آزموده شد**: ۶۴ مجموعهٔ ناقص با ۶۴ ID یکتا نگه داشته شدند (۰ flow اضافه، ۰ drop
flow، goroutine ثابت)؛ ID ۶۵ام قدیمی‌ترین را evict کرد، آن مجموعه دیگر کامل
نشد (drop مورد انتظار) ولی مجموعهٔ باقی‌مانده و یک مجموعهٔ کامل تازه پس از
flood با ID یکتا محتوایشان تأیید شد؛ overlap drop؛ ۳۰۰۰/۹۰۰۰B روی TUN واقعی
دقیق. eviction reassembly شمارندهٔ محصول ندارد؛ «شمارش» یعنی عدم‌تحویل مشاهده‌شده
و counter مربوط به flow-drop صفر ماند. product payload: ۱۴۷۲/۱۴۵۲ carried و
۱۴۷۳/۱۴۵۳/۹۰۰۰/۶۰۰۰۰ + `FRAG=1` drop؛ `blocked_payload=4` و `blocked_frag=1`
دقیق. burst ۲۰۰۰×۱۲۰۰B با پنجرهٔ ۱۶ → ۲۰۰۰/۲۰۰۰ echo، ۲۲٫۱–۲۶٫۷k pkt/s و
۲۵٫۳–۳۰٫۵MiB/s، صفر drop/truncation؛ overflow ۱۲۸تایی → ۷۸–۱۲۶ echo + ۲–۵۰
drop = ۱۲۸ دقیق؛ WebRTC-like ۶ association × ۳۲ مقصد × ۴ → ۷۶۸/۷۶۸ echo؛
high-churn محصول: ۳۲ association کوتاه × ۸ مقصد → ۲۵۶ flow، ۲۵۶/۲۵۶ echo و ۰ drop؛ سقف
per-association 300 مقصد → **۴۴ drop** دقیق. baseline ترتیبی: mean ۶۴–۱۷۹µs،
p95 ۸۹–۳۷۳µs؛ RSS محصول ۳۵٫۷–۳۶٫۲MiB و peak ۶۲٫۶–۶۶٫۶MiB در سلول‌های
many-flow/cap/churn (۴۵۱ flow قبل از churn + حداکثر ۲۵۶ flow کوتاه). **تصمیم:**
سقف‌ها برای بارهای آزمون‌شده کافی و کران‌دارند؛ ۱۰۲۴ flow برای بار WebRTC-like
(۱۹۲–۴۵۱ flow) و churn دسته‌ای ۲۵۶تایی بس است و فقط سلول عمدیِ پرکردن سقف به
۱۰۲۴ رسید، payload سقف MTU است و بالاتر بردن آن fragment را روی لینک واقعی
تحمیل می‌کند؛ config additive پیشنهاد نمی‌شود. شاهد:
`spike/tun/R43-8-CAP-VALIDATION.md` و `spike/tun/evidence/r43-8-2026-12-07/`.
**محدودیت:** exit محلی SOCKS5 (بدون real-exit/hysteria2/QUIC عمومی)؛ torrent
واقعی/سوآرم peer اجرا نشد و high-churn فقط synthetic است؛ سلول‌های cap
در-process (به‌جز smoke واقعی TUN)؛ RSS بدون heap/goroutine پروفایل محصول؛
idle محصول دوباره time نشد؛ eviction کران ۶۴ شمارندهٔ اختصاصی ندارد. یک `status`
اولیه (پیش از mount mask) helper نصب‌شده را socket-activate کرد؛ وضعیت دقیق
helper پیش از آن حفظ نشده، پس «هیچ `tun.disable` ارسال نشد» اثبات‌شده نیست
(مسیر source فقط `status` را محتمل می‌داند). آنچه اندازه‌گیری شد: PID/start
helper (`165311`، 16:34:41) و state=off و نبود `rl-tun0`/route پیش و پس یکسان
ماند؛ اجراهای بعدی و آینده با `/run/routelatch-tun` ماسک‌شده و fail-closed
(بررسی mount و نبود socket) هستند. check: `git diff --check` تمیز؛
`gofmt`/`go vet` overlay سبز؛ اجراهای spike (netns تازه) سبز؛ docs/evidence-only
و بدون تست Go محصول. قدم بعد: R43-5 در محیط ایزوله انجام شد و provider واقعی باقی است.

**R43-9 — امکان‌سنجی CONNECT-UDP/MASQUE برای QUIC مرورگر. انجام شد (۲۰۲۶-۱۲-۰۶) — verdict: reject (D67).**
**نوع:** تحقیق/تصمیم؛ هیچ کد، تست، probe شبکه، نصب یا تغییر سرویس/TUN/DNS/proxy
اجرا نشد. **مجوز:** فقط پژوهش/تصمیم (درخواست کاربر ۲۰۲۶-۱۲-۰۶). **خروجی:**
D67 در `docs/requirements.md` و snapshot شواهد در `docs/research.md`.
**شواهد (تفصیل و URLها در snapshot):**
- Chromium (main `4bc2d359…`، ۲۰۲۶-۱۲-۰۶؛ Stable 158.0.8127.107): فقط
  `DIRECT`/`HTTP`/`HTTPS`/`SOCKSv4`/`SOCKSv5`؛ HTTPS proxy حداکثر H2 و
  «not QUIC»؛ SOCKSv5 فقط TCP. QUIC/MASQUE proxy قابل‌تنظیم وجود ندارد.
- Firefox (main `3e9b55ee…`؛ release 161.0.1): CONNECT-UDP فقط روی HTTP/3؛
  H2/H1 fallback تونل UDP را غیرفعال می‌کند؛ نوع `masque` فقط از WebExtension
  `proxy.onRequest`/`ProxyInfo` با `masqueTemplate` (مستند از 146) و
  «still experimental» (Bug 1978893) است؛ مسیر Settings/سیستم‌wide ندارد.
  رفتار origin-H3 روی MASQUE هم هنوز باگ باز دارد (Bug 2005211).
- موتور pin‌شده: Xray فقط MASQUE **CONNECT-IP** (RFC 9484) با Basic auth و
  تخصیص آدرس دارد؛ `connect-udp` در سورس pin‌شده نیست. sing-box 1.14.4
  (۲۰۲۶-۱۰-۲۴) پیش از MASQUE/HTTP3 است؛ CONNECT-UDP فقط از 1.15.0-alpha.7
  (۲۰۲۶-۰۹-۲۲) و هنوز alpha است. پس listener محلی با pin فعلی بدون
  reimplement کردن transport ساخته نمی‌شود.
- گواهی: Firefox با root غیر built-in به‌طور پیش‌فرض H3 را خاموش می‌کند
  (`network.http.http3.disable_when_third_party_roots_found=true`؛
  `Http3Session::Authenticated` → `IsBuiltCertChainRootBuiltInRoot`), پس
  self-signed/CA محلی دقیقاً CONNECT-UDP را از کار می‌اندازد؛ راه‌حل global
  pref یک کاهش امنیتی ماندگار و بدون enterprise policy است (Bug 2006660).
  import root/CA با D18 نمی‌خواند؛ per-host exception برای proxy H3 اثبات نشده.
- پوشش/عملیات: فقط Firefox با extension/پروفایل دستی؛ Chrome/Edge/سیستم‌اپ‌ها
  بیرون می‌مانند، پس D42 برآورده نمی‌شود. listener UDP/H3 بدون auth یک open
  UDP relay محلی و سطح حملهٔ جدید است؛ مقصد در path است (D21)؛ fallback
  H3→H2/H1 خارج از کنترل RouteLatch است. TUN (D29) تنها مسیر سیستم‌wide QUIC
  می‌ماند. DNS-through-pool همچنان R16-I-1 جداست.
**اثبات‌شده:** محدودیت‌های مرورگر/موتور/trust در اسناد و سورس نسخه‌های ثبت‌شده.
**اثبات‌نشده:** اجرای واقعی Firefox 161 با listener محلی، مسیر exception گواهی،
رفتار دقیق UDP پس از fallback، performance، Windows/macOS و interop
Xray/sing-box. **قدم بعد:** R43-7 انجام شد؛ R43-2 انجام شد (۲۰۲۶-۱۲-۰۶) و R43-3 هم در
۲۰۲۶-۱۲-۰۷ انجام شد؛ R43-4/5/8 باقی‌مانده‌اند و R43-10 در ۲۰۲۶-۱۲-۰۷ با D68 بسته شد. D67 هیچ پیاده‌سازی‌ای را مجاز نمی‌کند.

**R43-10 — گزینه‌های capture بدون TUN و پلتفرم‌های دیگر. انجام شد (۲۰۲۶-۱۲-۰۷) — verdict: تعویق/رد (D68).**
**نوع:** تصمیم/تحقیق؛ هیچ کد محصول، تست، نصب، probe شبکه یا تغییر سرویس/TUN/DNS/proxy
اجرا نشد. **مجوز:** «keep maximum coverage» و «continue with what you think is best»
(کاربر ۲۰۲۶-۱۲-۰۶). **TPROXY/nftables/cgroup:** این‌ها «افزایش پوشش» نیستند؛ مکانیزم
capture جایگزین با همان ترافیک‌اند و root/`CAP_NET_ADMIN`، nftables + mark/TProxy،
policy routing/`ip rule`/fwmark، fail-closed (شامل پنجرهٔ startup/restart)، استثنای
local/LAN، observability/status و جلوگیری از leak را از نو می‌سازند. cgroup خودش
per-app/per-UID است (خارج از دامنه) و TPROXY هم ICMP/غیر TCP/UDP یا DNS-through-pool
را باز نمی‌کند؛ دو مسیر capture هم‌زمان سطح حمله و هزینهٔ تست را زیاد می‌کند. TUN
موجود (D29) تنها مسیر capture سیستم‌wide می‌ماند. **شرایط بازگشایی:** TUN در محیط
کاربر ممکن نباشد (نبود `/dev/net/tun`/کرنل/قابلیت یا محدودیت container/namespace)
**و** نیاز مشخصی باشد که TUN برآورده نمی‌کند؛ آن‌گاه تصمیم/قرارداد، طراحی fail-closed،
مدل privilege، دامنهٔ per-app (در صورت نیاز) و acceptance/بازبینی امنیتی جدا لازم است.
**Windows/macOS/Android:** برای v1 تعویق/رد می‌شوند؛ هر کدام milestone جدا با مدل
سرویس/capture بومی، signing/entitlements/notarization، packaging، GUI و acceptance
می‌خواهند (Windows: SCM/named pipe/ACL/WFP؛ macOS: launchd/System یا Network
Extension؛ Android: `VpnService` و Go runtime/native packaging). هیچ پشتیبانی
جزئی/آزمایشی ادعا نمی‌شود. **شرایط بازگشایی:** تصمیم کاربر برای یک پلتفرم مشخص +
milestone و قرارداد/acceptance مستقل + طراحی capture/service/privilege + برنامهٔ
signing/distribution + بازبینی امنیتی. **مرز فعلی بدون تغییر:** Linux-only artifact،
TUN تنها مسیر capture سیستم‌wide، listenerهای SOCKS5/HTTP loopback، بدون per-app/per-UID،
بدون ICMP/غیر TCP/UDP، بدون DNS-through-pool (R16-I-1)، بدون MITM/root CA؛ «حداکثر
پوشش» یعنی پوشش قابل‌اثبات روی مسیرهای Linux، نه ادعا برای پلتفرم دیگر. **وضعیت امروز
(فقط زمینه، بدون ارتقا):** R43-1b روی مسیر SOCKS5 UDP ASSOCIATE با `tun_enabled=false`
یک exit واقعی SS AEAD (STUN/NTP/QUIC) و NTP یک VMess را carried کرد؛ TUN تا exit واقعی
unproven است. R43-3 XHTTP را روی loopback (flow-empty VLESS/Trojan، H2/TLS، REALITY/H2، H3/QUIC)
و R43-2 UDP SS/VMess را روی loopback اثبات کرد؛ real-exit XHTTP/Trojan/VLESS/SS2022/
hysteria2/SOCKS5 و IPv6 unproven می‌ماند. **خروجی:** D68 در `docs/requirements.md`،
این ورودی، `docs/architecture.md` §۸/§۳ و `README.md` (مرز پشتیبانی). **check:**
`git diff --check` تمیز؛ بازبینی متن و هم‌خوانی با D24/D29/D42/D43/D44/D67؛ docs-only،
بدون تغییر کد/رفتار/artifact و بدون تست Go. **قدم بعد:** R43-4/8 (تصمیم/محیط ایزوله)
R43-5 در محیط ایزوله انجام شد (provider واقعی باقی است)؛ R43-10 بسته شد و هیچ ادعای پلتفرم/capture
جدیدی باز نکرد.

**R43-11 — حقیقت‌نمایی مستندات و ماتریس پوشش. انجام شد (۲۰۲۶-۱۲-۰۵).**
**فایل‌ها:** `docs/contracts.md` (بند ۱۱.۵)، `README.md` (بخش UDP pilot) و همین
رکورد. **کار انجام‌شده:** ماتریس protocol × transport × UDP با سه وضعیت
`runtime-proven`/`source-inferred`/`unproven` به §۱۱.۵ اضافه شد؛ ستون
loopback/local از ستون exit واقعی جدا شد و معادل فشرده در README آمد. جدول
per-exit و متن سیاست/fail-closed حفظ شد؛ Shadowsocks/VMess طبق D58 خارج از
پوشش اعلام شدند. **مبنای شاهد:** J-4/J-6 فقط سلول‌های loopback
VLESS/Trojan روی `raw`/`tls`/`ws`/`grpc` (هر transport جدا، IPv4/IPv6)،
Vision-udp443 روی TLS (پذیرش flow/XUDP)، hysteria2 از `mixed` loopback،
hysteria2 QUIC محلی و SOCKS5 loopback را runtime-اثبات می‌کنند؛ J-5 عبور exit
واقعی را ۰/۱۰ نگه می‌دارد؛ UDP/443 واقعی source-inferred و XHTTP،
hysteria2/QUIC روی deployment واقعی و IPv6-real-exit unproven ماندند. هیچ limit
تازه‌ای از R43-1/5 اضافه نشد چون آن taskها اجرا نشدند.
**check:** `git diff --check` تمیز؛ بازبینی متن و هم‌خوانی سه برچسب/ادعاها با
§۱۱.۵، R-32..R-39 و README انجام شد؛ docs-only، بدون تغییر رفتار/artifact و
بدون تست Go. **قدم بعد:** R43-1 در ۲۰۲۶-۱۲-۰۶ اجرا شد (۰/۱۰ عبور UDP با سه probe، TCP ۱۰/۱۰) ولی
نمونه بعداً باطل شد (بیلد v1.21.2 پاسخ‌های pool را drop می‌کرد). `R43-1b`
(۲۰۲۶-۱۲-۰۶، `v1.23.0`) سپس یک exit SS AEAD (STUN/NTP/QUIC) و یک VMess (NTP)
را carried کرد و فقط همان سلول‌ها ارتقا یافتند؛ J-5 (۰/۱۰) و بقیهٔ پروتکل‌ها
unproven می‌مانند؛ R43-5 در محیط ایزوله انجام شد؛ provider واقعی باقی است.
**پذیرش:** `git diff --check`، بازبینی متن، و هم‌خوانی claimها با شاهدها؛
هیچ رفتار/artifact تغییر نمی‌کند.

**نگاشت پذیرش:** پوشش پروتکل/transport خروجی → R43-2/3؛ پوشش برنامه‌ها و
مسیرهای غیر-TUN → R43-6 (SOCKS5)؛ R43-9 رد شد (D67) و مسیر MASQUE/listener
جدید ندارد؛ مرز پلتفرم/capture → R43-10 (D68: TPROXY/cgroup و Windows/macOS/Android
تعویق/رد، بدون قابلیت جدید)؛ قابلیت اطمینان/تشخیص → R43-1/4/5/7/8؛ صداقت شواهد و مستندات →
R43-11. TUN موجود همچنان تنها مسیر سیستم‌wide برای QUIC است و R43 آن را
بازطراحی نمی‌کند.

**خارج از R43:** DNS-through-pool (R16-I-1)، per-app/per-UID، ICMP و
پروتکل‌های غیر TCP/UDP، mux/XHTTP عمومی، و گسترش پروتکل‌های pool
(MASQUE/WireGuard/mKCP) هر کدام تصمیم/قرارداد جدا می‌خواهند. اگر شاهد معتبر
آینده نشان دهد provider سمت UDP را می‌بندد، اولویت به R43-6/9/11 و صداقت
محدودیت‌ها منتقل می‌شود، نه ادعای پوشش.

**اصلاح قاعدهٔ Post-install در یادداشت ریلیز (بازنگری D60؛ ۲۰۲۶-۱۲-۰۴؛ درخواست کاربر؛ انجام‌شده).**
کاربر گفت بخش «Post-install / migration commands» فقط وقتی در یادداشت ریلیز بیاید که آن
ریلیز اقدام دستی پس از نصب/ارتقا لازم دارد، و فقط همان دستورهای لازم را بگوید؛ تکرار
آموزش عمومی نصب در همهٔ ریلیزها لازم نیست. D60 در `docs/requirements.md`، بند `AGENTS.md`،
قالب/چک‌لیست `docs/release-readiness.md` و اشاره‌های `README.md`، `packaging/README.md` و
`deploy/README.md` به شکل شرطی بازنویسی شدند و جملهٔ اجباری «No manual post-install action
is required» حذف شد؛ یادداشت ریلیزهای گذشته بازنویسی نشد. check: `git diff --check` و
بازبینی متن؛ این تغییر فقط قاعدهٔ مستندات است و کد، رفتار یا artifact را تغییر نمی‌دهد.

**پذیرش پیشنهاد suffix روی دامنهٔ registrable (بازنگری D34؛ ۲۰۲۶-۱۲-۰۴؛ درخواست کاربر؛ پیاده/تست؛ بازبینی مستقل دور ۱ `Ready with findings` (دو شکاف تست مهم + موارد جزئی)، رفع آن‌ها؛ دور ۲ `Ready with findings` (precedence وضعیت)، رفع آن؛ دور ۳ `Ready` بدون یافتهٔ ماده).**
کاربر خواست وقتی پیشنهاد hostname با «Accept as domain suffix» پذیرفته می‌شود، operand
از خود لینک به‌صورت دامنهٔ registrable (eTLD+1) استخراج شود؛ مثال:
`shared.akamai.steamstatic.com:443` → `steamstatic.com`. پیاده‌سازی:
`routing.RegistrableDomain` با `publicsuffix.EffectiveTLDPlusOne` (fallback به خود
host وقتی host یک entry خصوصی PSL است)، `acceptProposal` برای `domain_suffix` روی
eTLD+1 قانون می‌سازد و operand را **پیش از** مصرف پیشنهاد با `NormalizeRuleAs`
اعتبارسنجی می‌کند (فقط برای پیشنهاد pending تا خطای وضعیت expired/decided حفظ شود)،
`ProposalAcceptData.RuleID` از نتیجهٔ `addRule` می‌آید (مسیر duplicate/قانون موجود هم
پوشش دارد)، و پاسخ additive `proposals.list` فیلد `suffix` را برای پیشنهاد hostname
می‌دهد تا tray label `Accept as domain suffix (<eTLD+1>)` را نشان دهد. exact Accept
روی همان hostname و مسیر IP/CIDR/unroute بدون تغییر ماند؛ D21 حفظ شد (suffix فقط
نمای زنده است و notification بدون مقصد می‌ماند). فایل‌ها:
`internal/routing/suffix.go`/`suffix_test.go`،
`internal/control/ops_props.go`/`ops_props_test.go`،
`internal/trayui/types.go`/`menu.go`/تست‌ها، `docs/requirements.md` (D34)،
`docs/contracts.md` و `README.md`.
check: `gofmt` تمیز؛ overlay `go build ./...` و `go vet ./...` سبز؛ overlay
`go test -count=1 ./...` سبز (acceptance ۱۳۸٫۲۲۶s)؛ `-race` روی
routing/control/trayui/cmd سبز. تست‌های جدید: eTLD+1 و private PSL، refusal قبل از
مصرف با pending، precedence وضعیت decided، استفادهٔ مجدد از rule موجود برای دو
endpoint هم‌دامنه، hint در `proposals list`، و label با/بدون hint. **محدودیت:** tray
و D-Bus واقعی در این جلسه اجرا نشد؛ تغییر فقط label/نمای زنده است و رفتار سرویس با
تست پوشش دارد.
**انتشار:** tag annotated `v1.21.0` (object
`a1949caf1a798aae929345152798de4cd6e140dd`) روی commit
`19b40ebd82d3d33d3b11e19424014204cf61c613`؛ CI main run `47233092295` سبز
(هر شش job)؛ Release run `47233999383` موفق و Release عمومی id `468522104`
منتشرشده در `2026-12-04T00:18:04Z` با ۱۷ دارایی و body دارای heading
`## Post-install / migration commands` (D60). tarball amd64 دانلودشده خط
`SHA256SUMS` را پاس کرد و `RouteLatch v1.21.0` روی commit `19b40eb` را گزارش
داد؛ build/upload محلی لازم نبود.

**فهرست bypass مستقیم (R41/D64، ۲۰۲۶-۱۲-۰۳؛ درخواست کاربر؛ پیاده‌سازی/تست؛ بازبینی مستقل دورهای ۱ `Not ready`، ۲ `Ready with findings` (desktop restore)، ۳ `Ready with findings` (env restore)، ۴ `Not ready` (مالکیت دو-instance)، ۵ `Ready`، ۶ `Not ready` (state با `bypass:[]`) و رفع آن با verdict نهایی `Ready`).**
کاربر خواست دامنه/IP را هر زمان به یک «whitelist» اضافه کند که در پروکسی دسکتاپ،
env و TUN اثر کند. تصمیم D64: فهرست مستقل `bypass` با همان انواع rule
(domain/domain_suffix/ip/cidr)، اولویت بر Approved، direct در targeted/all-proxy،
پوشش TCP و UDP/QUIC، `PolicyVersion` + sweep طبق D13. exact domain در NO_PROXY
نوشته نمی‌شود (کلاینت آن را suffix می‌فهمد)؛ suffix/IP/CIDR اضافه می‌شوند و
env/npm/desktop best-effort تازه می‌شوند (استثنای IPv6 CIDR: رکورد ۲۰۲۶-۱۲-۰۴ در همین
بخش)؛ TUN قاعدهٔ جدید نمی‌گیرد چون از همان
router عبور می‌کند. فایل‌ها: `internal/contract/state.go`/`destination.go`،
`internal/routing/policy.go`، `internal/store/store.go`،
`internal/control/ops_bypass.go`/`protocol.go`/`service.go`/`ops_env.go`/
`ops_status.go`/`ops_props.go`، `internal/platform/noproxy.go`/`targets.go`/
`launcher.go`/`proxyenv.go`/`desktop.go`/`desktop_keys.go`، `cmd/routelatch/
commands.go`/`execute.go`/`help.go`/`menu.go`، `internal/trayui/*` و
`internal/acceptance/a20_bypass_test.go` و
`internal/frontend/udp_test.go` (UDP bypass direct در `on-block`). checkهای
اجراشده: `gofmt` تمیز؛ overlay `go build ./...` و `go test ./...` سبز
(acceptance ۱۵۵٫۸۷s)؛ `go test ./internal/{routing,store,platform,control,trayui,acceptance,frontend}
./cmd/routelatch` سبز؛ `-race` روی control/platform/routing/trayui/cmd سبز؛ A20
روی frontend واقعی: bypass در all-proxy با ۰ exit dial و HTTP 502 (تلاش مستقیم
به دامنهٔ تست resolve‌نشدنی) و بازگشت به pool پس از حذف. **رفع دور اول بازبینی:**
(۱) backupهای قبل از D64 با `json:"bypass,omitempty"` و تست payload قدیمی دوباره
verify می‌شوند؛ (۲) بودجهٔ `bypass add|remove` از ۵s به ۳۰s رفت تا refresh
دسکتاپ/env بعد از commit به timeout جعلی تبدیل نشود؛ (۳) `restore` آنلاین هم
NO_PROXY/desktop را از state بازیابی‌شده تازه می‌کند و شکست را در `notice`
گزارش می‌کند (restore آفلاین notice صریح دارد)؛ (۴) تست UDP bypass مستقیم و
نوشتن npm `noproxy` اضافه شد؛ (۵) متن‌های `NO_PROXY: eligible`، هشدار port،
نمونهٔ README و D21 اصلاح شدند. **رفع دور دوم/سوم:** restore اکنون desktop را با
marker زندهٔ قبل از restore (نه marker بکاپ) refresh می‌کند و env را دوطرفه
reconcile می‌کند: restored `on`/active را apply و restored `off`/`auto` بدون
desktop یا `stopped` را با شاهد applied بودن snapshot قبلی revert می‌کند؛
`view`/refresh در حالت stopped هم revert را انجام می‌دهد. تست‌های
`TestRestoreRefreshesDesktopNoProxyUsingLiveOwner`،
`TestRestoreToEnvOffRevertsStaleManagedNoProxy` و
`TestRestoreEnvRefreshRevertsWhenListenerClosed` اضافه شدند. **رفع دور چهارم:** اثبات
مالکیت برای force-revert فقط `AppliedAt` همان instance قبل از restore است؛
`Inspect` مشترک حذف شد تا restore یک data-dir فایل‌های instance دیگر (با HOME
مشترک) را حذف نکند. `TestRestoreDoesNotForceRevertAnotherInstancesEnv` دو
data-dir/یک HOME را پوشش می‌دهد. همچنین اگر timestamp از دست رفته باشد ولی
فایل‌های managed هنوز روی دیسک باشند، restore آن‌ها را حذف نمی‌کند و notice
می‌دهد (`TestRestoreLostTimestampWarnsAndKeepsManagedEnv`). full suite
(acceptance ۱۳۰٫۲۲s) و `-race` روی control/platform/store/cmd سبز. **verdict
نهایی `Ready` بدون یافتهٔ ماده.** محدودیت غیرمادی: notice فقط وقتی کامل‌شدن
whole files + یک rc block را `Inspect` ببیند می‌آید؛ state ناقص/درفت در
`env status` دیده می‌شود. restore بکاپ صریح `off` همچنان طبق معنای قبلی `off`
رفتار می‌کند (خارج از مسیر forceRevert). **سازگاری rollback (دور ۶):** فیلد با
`omitempty` نوشته می‌شود تا حذف آخرین entry هم کلید را از state/backup حذف
کند؛ empty non-nil در read به nil نرمال می‌شود تا `policyVersionAdvanced` آن
را تغییر policy نبیند و mutationهای معمولی روی state قدیمیِ دارای
`"bypass":[]` رد نشوند (`TestLegacyEmptyBypassStateStillMutates`). backup
میانیِ build منتشرنشدهٔ قبلی با `"bypass":[]` جزو artifact پشتیبانی‌شده نیست.
full suite نهایی (acceptance ۱۳۱٫۱۶۱s) و `-race` روی
store/control/platform/contract/cmd سبز.
**محدودیت:** TUN به‌صورت runtime جدا آزموده نشد؛ چون TUN برای TCP/UDP همان
router/SOCKS را صدا می‌زند و قاعدهٔ TUN تغییر نکرده، شاهد A20/UDP مسیر policy را
پوشش می‌دهد، ولی رفتار sniffing/interface در یک جلسهٔ TUN واقعی ادعا نمی‌شود.
**منتشر شد:** commitهای `9d50ccb`، `66d6a9e` و `1a27e99`؛ CI `47216938867`
روی `1a27e99` سبز؛ tag annotated `v1.20.0` (object
`5bcc76315a2b0ece13251e591d2207cd7c8f644f`)؛ Release `47218053588` موفق با
۱۷ asset و بدنهٔ دارای D60. یک CI روی `66d6a9e` فقط به‌دلیل race تست
quit-callback در trayui شکست خورد و با ثبت callback قبل از trigger رفع شد.
قدم بعد: R16-I-1 (DNS)؛ R27 (D70) با `v1.26.0` منتشر شد؛ کار باز دیگری از R41 نمانده
است.

**آزمون همهٔ exitها و شمارش اختیاری (R40/D63، ۲۰۲۶-۱۲-۰۳؛ درخواست کاربر؛ پیاده/تست، بازبینی مستقل دو دور و verdict نهایی `Ready`؛ منتشرشده با `v1.19.0`).**
`pool test` بدون `--exit` دیگر به ۲۰ مورد اول محدود نیست و همهٔ exitهای usable
غیر-sidecar را با ترتیب پایدار pool می‌سنجد؛ `--limit N` فقط N مورد اول را
می‌سنجد، مقدار صفر/منفی یا ترکیب با `--exit` خطای usage است. ثابت قبلی
`MaxPoolTestExits` با `PoolTestQuickExits = 20` جایگزین شد تا فقط batch سریع
tray را نام‌گذاری کند. منوی تعاملی `Test all usable exits` را اجرا می‌کند؛ tray
`Test selected exit`، `Test all usable exits` (بدون limit) و `Test first 20 usable`
(`limit=20`) را دارد و `Check all exits` با `pool.scan` جدا مانده است. `pool test`
حالا `PoolTestBudget` (۸ دقیقه) دارد تا پیش از deadline ۱۰ دقیقه‌ای مدیریت متوقف
شود، measurementهای انجام‌شده را با context معتبر commit کند و rows ناقص را با
`truncated` برگرداند. خروجی انسانی `pool test` حالا `truncated` را هم روی stderr
گزارش می‌کند. فایل‌ها:
`internal/control/ops_pool.go`، `internal/contract/limits.go`،
`cmd/routelatch/commands.go`، `cmd/routelatch/execute.go`،
`cmd/routelatch/help.go`، `cmd/routelatch/menu.go`، `internal/trayui/*`،
تست‌های `pool_test_batch_test.go`/`cli_test.go`/`pool_menu_test.go`،
`docs/requirements.md` (D63)، `docs/contracts.md §۴.۶/§۷.۳`، `README.md` و
`docs/README.md`.
check: `gofmt -l cmd/routelatch internal/control internal/trayui internal/contract`
تمیز؛ overlay `go vet ./...` و `go build ./...` exit 0؛ overlay full suite سبز
(`go test -count=1 ./...`، acceptance ۱۲۸٫۵۵۴s)؛ overlay
`go test -race ./internal/control ./internal/trayui ./cmd/routelatch` سبز؛ تست
budget دو حالت cutoff میان‌batch و روی آخرین exit را پوشش می‌دهد و ثابت می‌کند
probe قطع‌شده canceled/بدون‌شاهد است.
**بازبینی مستقل:** دور اول `Ready with findings` (deadline می‌توانست partial را
پیش از commit از دست بدهد)؛ رفع با `PoolTestBudget` ۸ دقیقه و `poolTestWithBudget`.
دور دوم `Not ready` (اگر cutoff روی آخرین exit می‌افتاد `truncated=false` می‌ماند و
probe قطع‌شده timeout/cooling ثبت می‌شد)؛ رفع با بررسی post-measurement و ثبت
canceled/بدون‌شاهد؛ تست دو حالت mid/final اضافه شد. دور سوم **`Ready`** بدون یافتهٔ
ماده. محدودیت: بودجهٔ ثابت ۱۰ دقیقه‌ای management و بودجهٔ probe داخلی ۸ دقیقه حفظ
شده‌اند؛ برای pool بزرگ یا exitهای کند، batch کامل ممکن است `truncated` برگرداند
و «کامل» اعلام نشود. **انتشار:** commit `352bcad` روی هر دو remote؛ CI main
`47167755939` سبز؛ tag annotated `v1.19.0` (object
`7295533e8aa88e843f1908f3a14baaad2c57451a`) روی `352bcad`؛ Release run
`47168740207`؛ Release عمومی id `468149735` (published
`2026-12-03T18:09:44Z`) با ۱۷ دارایی، بدون draft/prerelease؛ `SHA256SUMS` با
sha256 `0b3c13b8…`؛ tarball amd64 `3cdc3553…` دانلود و checksum آن تأیید شد و
باینری `v1.19.0` روی `352bcad3…` را گزارش کرد. D60 در پیام تگ موجود بود؛ نصب
محلی لازم نبود. قدم بعد: ندارد.

**انتخاب exit در طول probe jobها (R39/D56 بازنگری‌شده، ۲۰۲۶-۱۲-۰۳؛ درخواست کاربر؛ پیاده/تست، بازبینی مستقل دو دور با verdict نهایی `Ready`؛ منتشرشده با `v1.18.1`).**
شکایت کاربر: وقتی «Test selected exit»/«Test first 20»/«Check all exits» در حال اجراست،
`Select exit` و `Auto select` در منوی tray غیرفعال می‌شوند، ولی این دو با probe تعارض
ندارند. اکنون `Controller.selectionAllowedDuringJobLocked` انتخاب را در طول probe job
(pool test/scan و proposal recheck) باز می‌گذارد؛ probe هدف صریح exit را می‌سنجد و
`pool.select` فقط selection/policy version را در یک commit اتمیک عوض می‌کند و رکورد،
health یا probe target را نمی‌نویسد. jobهای refresh (و هر job غیر-probe در این دامنه)
همچنان مالک record set‌اند و انتخاب را می‌بندند؛ `remove` مثل قبل با jobهای همین دامنه
بسته می‌شود؛ TUN/restart/quit+restore نیز به‌عنوان job انحصاری همه را می‌بندند.
فایل‌ها: `internal/trayui/controller.go`، `internal/trayui/job_scope_test.go`،
`docs/requirements.md` (D35/D56)، `docs/contracts.md §۷.۳`، `docs/architecture.md` و
`README.md`.
check: `gofmt -l internal cmd` تمیز؛ overlay `go vet ./...` تمیز؛ full overlay suite سبز
(acceptance ۱۳۴٫۳۹s)؛ `-race ./internal/trayui` سبز؛ تست جدید هر سه probe job
(Test selected/Test first 20/Check all exits) را پوشش می‌دهد. **بازبینی مستقل:** دور اول
`Ready with findings` با سه nit (پوشش ناقص ActionPoolTest/Scan، تناقض خلاصهٔ README و
نبود architecture)؛ هر سه رفع و دور دوم `Ready` بدون یافتهٔ ماده بود. محدودیت: فقط tray؛
terminal menu job state ندارد و بدون تغییر است؛ interleaving سرویس با یک harness
throwaway بررسی شد، نه با exit واقعی Xray. **انتشار:** commit `f95f501` روی هر دو
remote؛ CI main `47145258406` سبز؛ tag annotated `v1.18.1` (object
`286df93c…`) روی `f95f501`؛ Release run `47146637190`؛ Release عمومی id
`468009783` (published `2026-12-03T16:14:59Z`) با ۱۷ دارایی، بدون draft/prerelease؛
`SHA256SUMS` با sha256 `261ccab0…`؛ tarball amd64 `5105cc5f…` دانلود و تأیید شد و
باینری آن `v1.18.1` روی `f95f501` را گزارش کرد. D60 در پیام تگ موجود بود؛ نصب
محلی لازم نبود. قدم بعد: ندارد.

**پیشنهاد TLS stall مستقیم (R37، ۲۰۲۶-۱۲-۰۲؛ درخواست کاربر؛ پیاده‌سازی/تست/بازبینی/انتشار/نصب انجام؛ runtime-verified).**
وقتی هاست‌نامهٔ HTTPS مستقیم TCP را می‌پذیرد ولی handshake TLS بی‌پاسخ می‌ماند
(نمونهٔ واقعی: `coderabbit.link` و `blacksmith.sh` روی Vercel)، قبلاً هیچ پیشنهادی
ساخته نمی‌شد چون خطا در مرحلهٔ TLS بود، نه dial. الان (D61):
`frontend.directTLSStallWatch` تونل direct هاست‌نامهٔ پورت ۴۴۳ را بدون deadline/بستن
می‌بیند؛ اگر ۳ بایت اول stream (حتی بین چند write) یک TLS record باشد و تا
`DirectTLSStallWindow=10s` هیچ بایتی از مقصد نرسد، `reportDirectTLSStall` یک
candidate به diagnostics می‌دهد. هیچ payload کاربر buffer/replay نمی‌شود و فقط همان
۳ بایت امضا نگه داشته می‌شود. شاهد فقط probe مستقل است: `measureDirectTLS`
حالا timeout در handshake را `Eligible` می‌کند (kind همان `timeout`،
`ProbeKind=direct_tls`) و `noteFor` متن «did not complete within the probe deadline»
را می‌دهد؛ `tls_failure`/گواهی/alert/EOF/HTTP status همچنان شاهد نیست. `diagnose`
دستی هم همین رفتار را دارد. فایل‌ها: `internal/frontend/stall.go`،
`internal/frontend/frontend.go`، `internal/control/service.go`،
`internal/probes/measure.go`، `internal/diagnostics/probe.go`،
`internal/contract/limits.go`، تست‌های `stall_test.go`/`probes_test.go`/
`diagnostics_test.go`/`control/tls_stall_test.go` و docs (`requirements.md` D61،
`contracts.md §۲.۲/§۳.۴/§۳.۵`، `architecture.md §۵`، `README.md`).
**رفع دور اول بازبینی:** manager به‌جای خواندن `s.diag` در timer، به‌صورت
`atomic.Pointer` در همان generation سیم‌کشی می‌شود (trigger دیررس فقط manager بستهٔ
خودش را می‌بیند)؛ watch فقط برای `targeted` + `ClassOther` مسلح می‌شود؛ متن note خنثی
شد؛ تست reporter→manager→proposal و تست‌های net-timeout/canceled/alert/early-window
اضافه شدند. check: `gofmt -l internal cmd` تمیز؛ `go vet` با overlay تمیز؛ full
overlay suite سبز (acceptance ۱۳۱٫۵s)؛ `-race` روی frontend/probes/diagnostics/control
سبز. **بازبینی مستقل:** دور اول `Not ready` با یک race مادی (خواندن بدون
همگام‌سازی `s.diag` از timer) و یک شکاف تست (نبود تست مسیر reporter→proposal) و
نیت‌ها؛ رفع در `0e9fd9f`؛ دور دوم `Ready with findings` با نیت‌ها؛ رفع در `babbedd`؛
دور سوم `Ready with findings` بدون یافتهٔ material. محدودیت: فقط TCP/۴۴۳ و
هاست‌نامه (IP literal و پورت غیر۴۴۳ مسیر evidence TLS-stage ندارند)؛ trigger برای
TLS recordهای split پشتیبانی می‌شود ولی QUIC/HTTP3 و DNS-under-TUN خارج‌اند؛
مسلح‌شدن trigger بر اساس تصمیم همان dial است، پس تغییر mode در طول پنجره همان تونل
را مسلح نمی‌کند؛ آزمون end-to-end روی سرویس نصب‌شده با proposal خودکار
`schemastore.org` (بخش انتشار/نصب) انجام شد.
**وضعیت انتشار (۲۰۲۶-۱۲-۰۲):** پس از رفع outage، tag `v1.17.0` از `4f4a19e` به
`abc9769` (commit با CI سبز `46952995330`) منتقل و دوباره push شد؛ tag object
نهایی `4120cce6db92fa51f47aba9e67a26e80f345fb6a`؛ CI تگ `46955275655` و Release
`46955275650` سبز شدند. Release عمومی id `466807484` (published
`2026-12-02T19:52:35Z`) با ۱۷ دارایی، بدون draft/prerelease؛ `SHA256SUMS`
`c3c31df9…`، tarball amd64 `a22593ea…` و باینری `a4c5b913…` (نسخه v1.17.0 روی
`abc9769`). **نکتهٔ D60:** `git tag -a -F` به‌طور پیش‌فرض خطوط `#` را حذف کرد و
پیام تگ headingها را از دست داد؛ body عمومی از طریق API اصلاح شد و heading دقیق
اکنون موجود است. از این پس تگ با `git tag -a --cleanup=verbatim -F` ساخته می‌شود
(در `release-readiness.md` ثبت شد). **نصب روی این ماشین (مجوز صریح کاربر،
۲۰۲۶-۱۲-۰۳):** tarball دانلود و checksum تأیید شد
(`routelatch-v1.17.0-linux-amd64.tar.gz: OK`) و دستور نصب را کاربر اجرا کرد؛
`/usr/bin/routelatch` اکنون v1.17.0 با sha256 `a4c5b913…` (commit `abc9769`) است
(نسخهٔ قبلی v1.16.0 با sha256 `2f21f102…` از release asset قابل rollback است).
`/usr/bin/sing-box` با sidecar همان tarball یکسان است (v1.14.4) و به‌روزرسانی
لازم نداشت. واحد transient `app-routelatch@4d4d38bf…` با
`systemctl --user restart` در حدود ۳ ثانیه ready شد: mode targeted (policy 289)،
TUN on، pool 167/167/78، diagnostics enabled؛ warningها همان قبلی‌ها هستند.
**شاهد runtime:** بدون `diagnose` دستی، پیشنهاد `schemastore.org:443` با note جدید
«direct TLS probe … did not complete within the probe deadline» ساخته شد (pending
ماند)؛ یک پیشنهاد IP دیگر با `direct_refused` هم دیده شد. این نشان می‌دهد trigger
خودکار + probe مستقل + eligibility جدید روی سرویس واقعی کار می‌کند.

**گسترش env proxy به Git/npm/pip و پکیج‌منیجرهای سیستمی (R38/D62، ۲۰۲۶-۱۲-۰۳؛ درخواست کاربر؛ پیاده/تست، بازبینی مستقل `Ready with findings`، منتشرشده با `v1.18.0`).**
D49 سه لایهٔ per-user (Git include، npm، pip block) و یک helper اختیاری root برای
APT/DNF5 گرفت. helper با `sudo routelatch env system setup` نصب می‌شود،
socket-activated است و فقط دو drop-in ثابت را با marker/atomic write مدیریت
می‌کند؛ `env on/auto/off` و stop/shutdown همهٔ لایه‌ها را همگام می‌کنند. فایل‌های
اصلی apt/dnf/pacman/zypper ویرایش نمی‌شوند. جزئیات، checks و محدودیت‌ها در بخش
R38 همین سند و D62 ثبت می‌شوند.

**یک job به‌ازای هر دامنه در منوی tray (R36، ۲۰۲۶-۱۲-۰۲؛ درخواست کاربر؛ انجام، بازبینی مستقل سه دور `Ready` و منتشرشده با `v1.16.0`).**
زیرمنوی Coverage هنگام «Check/Test all exits» بسته می‌ماند چون TUN خودش job بود و
قاعدهٔ slot تکی آن را می‌بست. مدل به «هر دامنه حداکثر یک job و اجرای هم‌زمان
دامنه‌های مستقل» تغییر کرد: Coverage، Env/Desktop، Backup، Doctor و Autostart در
طول pool probe باز می‌مانند؛ probe مشترک یک job در هر زمان دارد؛ restart/quit+restore
با job list خالی شروع می‌شوند و TUN هنگام اجرا همهٔ mutationهای جدید را می‌بندد.
جزئیات، کد، تست و محدودیت‌ها در بخش R36.

**نگهداری pool و حذف منبع B (R35، ۲۰۲۶-۱۲-۰۲؛ تصمیم کاربر، انجام شد).**
منبع `s-99c8d2dca8fb` («B»، لیبل `dead.txt`) صفر رکورد داشت و مانند
`s-6134f5a86ecb` («A») هرگز refresh نمی‌شد چون فایل مبدأش در درخت `/tmp`
حذف‌شده قرار داشت؛ با `pool remove-source` و **بدون** `--purge-records` حذف شد
(`records_removed: 0`، `closed: 0`) و پیش از تغییر یک بکاپ state تازه گرفته شد.
منبع A با ۱۶۴ رکورد **عمداً نگه داشته می‌شود**: فایل مبدأش برای همیشه از دست
رفته، پس refresh آن ناممکن و هر purge برگشت‌ناپذیر است؛ رکوردهایش بخش عمدهٔ pool
کارآمدند. ۱۰ رکورد `vless / engine_record_rejected` (VLESS plaintext به exit
عمومی؛ گیت امنیتی موتور) و رکوردهای cooling (۵ رکورد در مشاهدهٔ ابتدایی و ۰ در
زمان ثبت، به‌خاطر drift معمول probe) هم عمداً حذف نشدند، چون حذف برگشت‌ناپذیر است
و ممکن است در محیط دیگری کار کنند. بعد از حذف: total ۱۷۷ (بدون تغییر)، usable
۱۶۷، unsupported ۱۰، cooling ۰، healthy ۷۴ و unknown ۹۳؛ منبع A با ۱۶۴ و منبع C
(`s-6ad01b355042`) با ۱۳ رکورد دست‌نخورده ماندند. این تغییر فقط مستندات است؛ push
می‌شود ولی release ندارد. قدم بعد: ندارد.

**VMess raw host inert (R34، ۲۰۲۶-۱۲-۰۲؛ درخواست کاربر؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready with findings` با یک nit متنی که رفع شد).**
یک نود واقعی VMess با `net=tcp`، header `none`، `security=tls` و `host` غیرخالی با
`transport_unsupported` رد می‌شد. چون هستهٔ pin‌شده با header `none` هرگز `host` را
نمی‌خواند، import فقط برای VMess روی `raw` آن را نادیده می‌گیرد (پس از validate و پیش از
محاسبهٔ `DedupeKey` پاک می‌شود تا کلید و streamSettings تغییر نکنند)؛ `ws` مثل قبل
host/path را نگه می‌دارد، `path` روی `raw`، `gRPC` + host و header غیر-`none` رد
می‌شوند، و Shadowsocks/SOCKS5/hysteria2 هم `host` را رد می‌کنند؛ VLESS/Trojan روی
`raw` از قبل `host` را می‌پذیرند و رفتارشان تغییر نکرده است. جزئیات، تست‌ها و checkها
در بخش R34.

**بازیابی منبع فایل خراب (R33، ۲۰۲۶-۱۲-۰۲؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready`).**
کاربر مجوز داد منبع فایل‌محوری که فایلش از دست رفته بدون ویرایش دستی state بازیابی
شود: `pool sources` فهرست و آخرین خطای منابع، `pool repoint <source-id> <path>`
تغییر مسیر با حفظ هویت منبع و رکوردها/سلامت (با اعتبارسنجی فایل جدید پیش از
commit)، و `pool remove-source <source-id> [--purge-records]` که بدون فلگ فقط وقتی
منبع را حذف می‌کند که هیچ رکوردی بی‌منبع نشود و در غیر این صورت با شمارش رکوردهای
قربانی به `--purge-records` ارجاع می‌دهد. رفتار refresh شکست‌خورده (حفظ آخرین
دادهٔ سالم) تغییر نکرد. جزئیات، تست‌ها، checkها و محدودیت‌ها در بخش R33.

**REALITY (R31، ۲۰۲۶-۱۲-۰۲؛ انجام شد؛ بازبینی مستقل دو دور `Ready`).**
REALITY از فهرست «خارج از v1» خارج شد و برای outboundهای VLESS/Trojan روی
transportهای `raw`/`gRPC`/`XHTTP` پشتیبانی می‌شود. import فیلدهای `pbk`/`sid`/`spx`
و `fp`/`sni` را می‌سازد و موارد بدشکل (pbk نامعتبر، fp غیر-uTLS، transport
ناسازگار، pin/verify، `allowInsecure` و ALPN صریح) را با دلیل دقیق رد می‌کند؛
engine بلوک `streamSettings.realitySettings` را از رکورد می‌سازد، `DedupeKey` این
پارامترها را شامل می‌شود، و probe/pool دیگر REALITY را «unverified» نمی‌داند.
ECH، mKCP، HTTPUpgrade، mux/XUDP عمومی و XHTTP روی h3/QUIC بیرون از pilot همچنان خارج‌اند (R43-3 بعداً فقط gap ثابت UDP روی XHTTP را برای رکوردهای flow-empty VLESS/Trojan برداشت؛ flow Vision روی XHTTP gap ماند و انتخاب H3 برای TCP از قبل با ALPN رکورد بود و تغییر نکرد)؛ هیچ
مسیر plaintext، `allowInsecure` یا pin برای REALITY وجود ندارد. جزئیات check و
بازبینی در R31 ثبت شده‌اند؛ این batch همراه R32 با `v1.14.0` (minor) منتشر شد
و گیت‌های انتشار در `docs/release-readiness.md` ثبت شده‌اند.

**Shadowsocks و VMess (R32، ۲۰۲۶-۱۲-۰۲؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready`).** این batch یک تصمیم
تازهٔ کاربر است: `ss://` و `vmess://` از لینک، فهرست base64 و v2rayN نوع ۱/۳
import می‌شوند و روی همان مسیر Xray pin‌شده dial می‌شوند (بدون sidecar). VMess فقط
با `alterId = 0` و cipher از `{auto, aes-128-gcm, chacha20-poly1305}` پذیرفته
می‌شود؛ `alterId != 0` با دلیل `vmess_alter_id_unsupported` و cipher
`none`/ناشناخته با `vmess_security_unsupported` رد می‌شود. Shadowsocks فقط
methodهای AEAD/SS2022 همان هستهٔ pin‌شده را می‌پذیرد
(`shadowsocks_method_unsupported` برای ناشناخته) و plugin
(`obfs-local`/`v2ray-plugin`/`shadow-tls`) با دلیل
`shadowsocks_plugin_unsupported` رد می‌شود؛ هیچ plugin runtime اضافه نمی‌شود.
شکل کلید SS2022 (طول exact پس از base64/raw و تک‌key بودن chacha) هم در import
و engine بررسی می‌شود (`shadowsocks_key_invalid`)، چون core آن را در ساخت
handler اعمال می‌کند و یک رکورد بد نباید `Start` را بشکند. VMess TLS فیلدهای
`pin`/`verify` را نگه می‌دارد و `allowInsecure` را فقط با آن‌ها نادیده می‌گیرد.
`method` و cipher فیلد typed و بخشی از `DedupeKey`اند (کلید رکوردهای غیر-SS/VMess
تغییر نمی‌کند) و هر رکورد خراب per-record quarantine می‌شود. UDP این دو پروتکل در
این batch نیست. ECH، mKCP، HTTPUpgrade و mux/XUDP همچنان خارج‌اند. **checkها:**
`gofmt -l internal cmd` تمیز؛ `go vet` با overlay تمیز؛ full overlay suite سبز
(acceptance ۱۳۰٫۴۶۸s)؛ acceptance آفلاین جدا سبز (۱۳۰٫۰۸۸s)؛ `-race` روی
imports/engine/pool/probes سبز. بازبینی دور اول `Not ready` (B1: کلید SS2022
پیش از ساخت handler اعتبارسنجی نمی‌شد و می‌توانست Start را بشکند؛ I1: pin/verify
در `vmess://` حذف می‌شد) و پس از رفع در `38c6259` دور تأیید `Ready with findings`
با یک nit (کلید percent-encoded `plugin`) که رفع شد و دور سوم کوتاه `Ready`
بود. SS2022 فقط تا config/handler/Start اثبات شده و handshake واقعی آن آزمون
نشده است. این batch همراه R31 با `v1.14.0` (minor) منتشر شد؛ CI `main`
(`46825783753`)، CI تگ (`46826464029`) و `Release` (`46826464037`) سبز بودند.

**کار جاری پیشین (۲۰۲۶-۱۲-۰۲): رفع full-cone مسیر direct UDP (شکایت صدا در
جیتسی/WebRTC زیر TUN).** با `v1.13.1` (patch) منتشر شد؛ `v1.14.0` آخرین ریلیز
عمومی است. علت ریشه‌ای: مسیر
direct برای هر destination یک سوکت connected باز می‌کرد، پس mapping NAT برای
یک source socket endpoint-dependent می‌شد و پاسخ peer به پورتی که STUN دیده بود
(peer-reflexive) دور ریخته می‌شد. اصلاح: یک سوکت unconnected مشترک
per-association/per-family برای مقصد IP غیرloopback؛ مسیر pool بدون تغییر.
شاهد unit: `TestUDPSharedDirectOneSessionPerAssociation`,
`TestUDPSharedDirectDeliversPeerReflexiveSource`,
`TestDirectUDPAssociationCarriesPeerSource` سبز. شاهد gated در container
دورانداختنی (`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1`): `TestTunEngineUDPMatrix`
PASS با subtest جدید `on-block/direct-peer-reflexive` (reply از
`198.51.104.2:9996` که client هرگز به آن نفرستاده به app رسید)؛ همان subtest
با غیرفعال‌کردن موقت `directSessionFor` در کپی آزمایشی FAIL (timeout) شد، پس
تست واقعاً رگرسیون را می‌گیرد. `go test ./internal/frontend ./internal/control
./internal/egress` سبز. **بازبینی مستقل دو دور (verdict نهایی `Ready`) انجام و
batch با `v1.13.1` منتشر شد** (جزئیات انتشار در R30). قدم بعدی: بررسی صدا در
جلسهٔ واقعی کاربر؛ R27 (D70؛ با `v1.26.0` منتشر شد) و R16-I-1 (DNS،
design-only) همچنان تصمیم‌محور و باز هستند.

**مدیریت healthy و بازبینی egress (۲۰۲۶-۱۲-۰۱، درخواست کاربر؛ R29/D57؛ پیاده‌سازی/تست انجام، بازبینی مستقل در انتظار).** هیچ سقف healthy وجود ندارد؛ با target، sweep خودکار egress-only است، healthyهای قدیمی‌تر از ۱۵ دقیقه بازبینی می‌شوند، مسیر سریع ۳۰s حداکثر ۴ egress probe اضافه می‌کند و دو شکست غیرقابل‌انتساب healthy را به unknown (نه cooling) می‌برد. بدون target همان transport می‌ماند. پاسخ auto select: healthy-first از همان رکوردهای usable. جزئیات، checkها و محدودیت‌ها در R29.

**پاسخ‌گویی منوی tray در طول job (۲۰۲۶-۱۲-۰۱؛ R28/D56 با `v1.12.0` منتشر شد؛ ۲۰۲۶-۱۲-۰۲ با R36 به «یک job به‌ازای هر دامنه» گسترش یافت).** مدل فعلی: هر job فقط دامنهٔ منبع خودش را می‌بندد و jobهای دامنه‌های مستقل (pool probe، Coverage، Env/Desktop، Backup، Doctor، Autostart) هم‌زمان اجرا می‌شوند؛ probe engine مشترک است و jobهای process (restart/quit+restore) با job list خالی شروع می‌شوند؛ TUN هنگام اجرا همهٔ mutationهای جدید را می‌بندد اما در کنار jobهای غیرانحصاری شروع می‌شود. جزئیات R28/R36.

**ترمینال/VPS UX (۲۰۲۶-۱۲-۰۱، درخواست کاربر؛ انجام شد؛ D55).** منوی تعاملی از
یک فهرست تخت ۴۰آیتمی به دو سطح تبدیل شد: صفحهٔ اصلی `Status`، گروه‌ها و
`Quit`؛ هر گروه فرمان‌های خودش را با `← Back` دارد. فیلتر از اولین کلید فعال
است (بدون `/`) و در همهٔ selectها کار می‌کند؛ عنوان/action در description
می‌ماند، راهنمای `/ filter` پنهان است و `backspace` فیلتر را پاک می‌کند.
شناسه‌ها برای حذف/تبدیل rule، حذف/انتخاب exit و accept/reject/recheck proposal
از فهرست‌های زنده (`rules.list`/`pool.list`/`proposals.list`) انتخاب می‌شوند
(با id و نشانگر `current`/`current pin`؛ ورودی دستی هم می‌ماند). accept پیش از
اجرا بر اساس kind (`route` در برابر `unroute`) تأیید می‌گیرد، recheck فقط
`route` را فهرست می‌کند و `pool.select` هم تأیید دارد. در SSH/VPS بدون display،
`run` (tray) و گروه Desktop پنهان می‌شوند و
`service status|install|uninstall` به منو اضافه شد؛ `run --headless` با هشدار
مسدودکردن منو برچسب خورد. خروجی انسانی `pool list`/`rules list`/
`proposals list` جدول هم‌تراز با health/delay/reason شد، `diagnose` و
`proposals list` مقصد را به‌جای map چاپ می‌کنند، `config path` مسیر
`log/routelatch.log` را می‌دهد، `doctor` آفلاین و `desktop proxy restore` آفلاین
خروجی انسانی می‌دهند و نبود `log` در سرویس قدیمی صریح گزارش می‌شود. فایل‌ها:
`cmd/routelatch/menu.go`، `execute.go`، `help.go`، `menu_filter_test.go`،
`internal/control/ops_status.go`، `status_json_test.go`، `docs/contracts.md
§۷٫۳`، `docs/requirements.md` (D55) و `README.md`. check: `gofmt -l cmd internal`
تمیز؛ `go vet ./...`؛ `go test -count=1 ./...` سبز (acceptance ۱۳۲٫۶s)؛ اجرای
واقعی منو در tmux: فیلتر تایپی، گروه‌ها، Back، پرامپت mode، حذف راهنمای `/` و
`doctor` آفلاین. **بازبینی مستقل:** دور اول `Not ready` با سه یافتهٔ مهم (notice
آفلاین desktop restore، عنوان/تأیید picker، راهنمای `/` و نبود فیلتر در
پرامپت‌ها)؛ رفع و دور تکمیلی یک یافتهٔ مهم (accept برای unroute و recheck) و سه
nit داد که رفع شد؛ دور دوم بدون یافتهٔ مسدودکننده بود و دو nit آخر (بریدن راهنما
در سقف ۱۲۰ rune و مسیر دستی recheck) پس از آن رفع و با تست/tmux تأیید شد.
**انتشار (۲۰۲۶-۱۲-۰۱):** commit `b036da8` روی هر دو remote؛ CI main
`46653826722` سبز؛ تگ annotated `v1.11.0` (object
`919c912f8fbd7e14b4f58381d70f03f0057f73f3`) روی `b036da8`؛ CI تگ
`46656588193` (attempt 2؛ یک flake در
`TestSessionBusHandshakeHonoursDeadline/tray_probe` دیده شد، rerun بدون تغییر
کد سبز شد)؛ `Release` `46656588253`؛ Release عمومی id `464824946` با ۱۷ دارایی،
بدون draft/prerelease. **قدم بعد:** ندارد؛ R16-I-1 باز است و R27 (D70) با `v1.26.0` منتشر شد.

**آیکن tray (۲۰۲۶-۱۲-۰۱، درخواست کاربر؛ نهایی با `v1.10.2`؛ `v1.10.1` تاریخی).**
`v1.10.1` بدنهٔ دایره+نقطه را به مربع گردگوشه با مسیر دو-ایستگاهی فشرده تغییر
داد؛ چون در tray ناجالب دیده شد، `v1.10.2` همان **آیکن برنامه
(`packaging/routelatch.svg`)** را بدون تغییر شکل در tray می‌گذارد: هندسهٔ ۱۲۸px
(مربع گردگوشهٔ full-bleed، مسیر S با stroke ۱۲ و دو گرهٔ r۱۱) با scale 22/128
روی شبکهٔ ۸× و box-filter. حالت فقط از **رنگ بدنه** می‌آید (mode در ready، رنگ
چرخهٔ عمر در گذراها)؛ نشان‌های داخلی dash/×/restart حذف شدند. مسیر برای بج‌ها
جابه‌جا یا کوچک نمی‌شود، پس بج بالا-راست دسکتاپ گرهٔ بالای مسیر را می‌پوشاند
(تصمیم کاربر ۲۰۲۶-۱۲-۰۱)؛ بج‌های بالا-چپ/پایین-راست و رنگ‌ها/جای آن‌ها همان
D50/§۱۰.۲ است. آیکن desktop entry همان SVG بسته است و تغییر نکرد. فایل‌ها:
`internal/app/tray.go`، `internal/app/tray_test.go` و متن
`contracts.md §۱۰.۲`/`architecture.md`/`README`. تست
`TestTrayStatusIconUsesAppIcon` گوشهٔ AA، لبهٔ بدنه و ثابت‌بودن هر دو گرهٔ مسیر
در همهٔ حالت‌ها را می‌سنجد. check: `gofmt -l internal cmd` خالی،
`go build`/`go vet` و suite کامل با overlay پین‌شده سبز (۲۷ بستهٔ دارای تست +
یکی بدون تست؛ acceptance ~۱۳۴٫۵s)؛ بررسی چشمی ۱۲× برای ready (سه mode)، ترکیب
بج‌ها و رنگ‌های چرخهٔ عمر. انتشار `v1.10.2`: تگ annotated `v1.10.2` (object
`71a25fb3…`) روی `5dd909d`؛ CI main `46601858074`، CI تگ `46602508136`،
Release `46602508127`، Release عمومی id `464445768` با ۱۷ دارایی. قدم بعد: ندارد.

**R16-J-6 (۲۰۲۶-۱۱-۳۰) — پذیرش A18 انجام شد؛ A18 با محدودیت‌های
مستند پذیرفته شد و R16-J کامل است.** روی درخت محصول `be630ef` + تست‌های همان واحد (بعداً `ca4b174`؛ تست/شاهد؛ بدون تغییر کد
محصول) ماتریس کامل A18/`contracts.md §۱۱.۹` اجرا شد: هر ۲۰ ردیف PASS (چند ردیف
PASS with documented limit) و هیچ ردیف NOT RUN نیست. شاهد:
`spike/tun/R16-J-6-A18-ACCEPTANCE.md` + `spike/tun/evidence/r16j6-2026-11-30/`
(۰۰ محیط، ۰۱ checkهای غیرممتاز، ۰۲ ماتریس TUN گیت‌شده در کانتینر، ۰۳ engine/
transport، ۰۴ frontend، ۰۵ control/D21، ۰۶ TUN unit/status، ۰۷ سطح tray،
۰۸ acceptance D21/A12، ۰۹ suite کامل، ۱۰ race).

- **ردیف‌های تازه‌اجراشده:** all-proxy routing (`TestUDPAllProxyRouteMatrix`)؛
  ماتریس oversize دو family (`TestUDPOversizePayloadMatrix`؛ ۱۴۷۳/۱۵۰۰ IPv4 و
  ۱۴۵۳/۱۵۰۰ IPv6 در `on-block` و `on-fallback`)؛ TUN disable/enable با flow فعال؛
  دو مقصد متمایز از یک source به‌عنوان flowهای جدا؛ canary D21 در
  state/log/backup/status (و lease/status helper/tray)؛ سقف association per peer؛
  flood bounded چندمنبعی که پس از sweep آزاد می‌شود؛ هدر domain صریح SOCKS؛ حفظ
  reason ECH در fallback؛ drop+count خطای نوشتن direct. ردیف‌های J-3/J-4/J-5
  عمداً دوباره اثبات نشدند ولی تست‌های مربوط با درخت فعلی دوباره اجرا شدند.
- **نتیجه:** هیچ نقص محصول در دامنهٔ pilot پیدا نشد؛ فقط تست و شاهد اضافه شد و
  کد/patch تغییر نکرد. جزئیات J-2..J-4 در بخش R16-J و شاهدهای خودشان است.
- **محدودیت‌های ثبت‌شده (نه PASS بی‌صدا):** نمونهٔ pool واقعی J-5 صفر از ۱۰ exit
  را carried کرد (۸ Trojan + ۲ VLESS، همه `ws+tls`؛ ۳۰ datagram، همه timeout ۲s،
  بدون refusal صریح/provider-side) و کنترل direct در ~۹۶ms عبور کرد؛ پس هیچ
  ادعای UDP روی exit واقعی نیست و نمونهٔ بیشتر پنجرهٔ مجاز D42 تازه می‌خواهد.
  سرور واقعی hysteria2/QUIC و UDP/443 واقعی اثبات نشده‌اند؛ XHTTP در R43-3 فقط loopback (H2/REALITY/H3، flow-empty) اثبات شد و real-exit آن unproven است؛
  sampling حافظه با RSS انجام نشد و شاهد leak سقف‌های bounded + بازگشت goroutine
  است؛ D21 سطح tray ساختاری/source-inspected است (نوع status فیلد مقصد ندارد)؛
  per-app/per-UID، DNS-through-pool و Windows/Android/GUI خارج از دامنه‌اند.
- **checkهای اجراشده (overlay wrapper):** `gofmt -l internal cmd` تمیز؛
  `go build ./...`؛ `go vet ./...`؛ `go test -count=1 ./...` سبز (acceptance
  ~۱۱۸s)؛ `go test -count=1 -race ./internal/engine ./internal/frontend
  ./internal/control ./internal/tun` سبز؛ ماتریس TUN گیت‌شده در کانتینر
  privileged دورانداختنی. محیط: Go 1.27.4 کاربری، `GOTOOLCHAIN=local`؛ build
  بدون overlay عمداً شکست می‌خورد.
- **بازبینی مستقل:** سه دور بازبینی (A18/شاهد، مستندات/انتشار، دور تأیید) بدون
  یافتهٔ مسدودکننده و بدون نقص محصول؛ verdict نهایی `Ready with findings` و
  یافته‌ها (واژهٔ «opt-in» در برابر پیش‌فرض `on-block`، ثبت محدودیت `applying`،
  ردیابی revision، نام تست، sanitizing شاهد) در `77e7c9d` اصلاح شدند.
- **انتشار (۲۰۲۶-۱۱-۳۰):** این batch user-facing است (capability UDP با پیش‌فرض
  `on-block`، یعنی تغییر رفتار UDP نسبت به `v1.4.0`؛ `udp_mode=off` رفتار قبلی را
  برمی‌گرداند) و طبق معنای نسخه در `AGENTS.md` یک **minor** از `v1.4.0` به
  `v1.5.0` است. CI `main` روی `77e7c9d` (run `46351226769`) سبز بود؛ تگ annotated
  `v1.5.0` (شیء `8d6a0754…`) روی همان commit ساخته و push شد؛ CI خود تگ (run
  `46351722189`) و `Release` (run `46351722192`) موفق بودند و Release عمومی id
  `462910089` (نه draft، نه prerelease) با ۱۷ دارایی شامل `SHA256SUMS` منتشر شد.
- **رفع race پس از انتشار (۲۰۲۶-۱۱-۳۰، commit `7dcb4bb`):** CI روی commit
  مستنداتی `b2d774e` (run `46353562176`) در job «Build, vet and test» با
  `TestUDPModeFallbackToBlockClosesFallbackFlows` → `switch closed = 0, want 1`
  قرمز شد. بازتولید محلی نادر بود (۳۰۰× تست و `-race -count=5` سبز)، ولی بررسی
  ریشه‌ای نشان داد این یک race واقعی محصول است، نه assertion شکننده: sweep
  `ApplyUDPMode` فقط `isFallback()` را می‌دید که پیش از باز شدن سوکت direct
  (در admit یا migration) ست می‌شد؛ flowِ در حال مهاجرت از این پنجره عبور می‌کرد،
  «سازگار» شمرده و نگه داشته می‌شد و بعد مسیر direct را زیر `on-block` منتشر
  می‌کرد — نقض §۱۱.۴ (D13) و §۱۱.۲ بند ۳. **رفع:** کلاس fallback پیش از dial
  منتشر می‌شود (`markFallback`) و هر دو commit (admit/migration) به mode جاری
  گیت شده‌اند تا dialِ دیررس دور ریخته شود؛ لغو dial بازیابی دیگر
  `blocked_direct_rejected` نمی‌شمارد. **تست:** دو regression با pause-hook
  (`TestUDPModeFallbackToBlockClosesFallbackFlows` و
  `TestUDPModeSwitchDuringMigrationClosesFlow`) که پیش از رفع قطعاً شکست
  می‌خورند و نبودِ تحویل datagram پس از سوئیچ را assert می‌کنند. **checkها:**
  `gofmt` تمیز؛ `go build ./...`؛ `go vet ./...`؛ `go test -count=1 ./...` سبز؛
  `-race` روی frontend/conns/control؛ دو تست `-count=200`؛ پکیج
  `-shuffle=on -count=20`.
- **فلیک دوم CI (۲۰۲۶-۱۱-۳۰، commit `2ed6d52`، test-only):** CI روی `afed0bd`
  (run `46378429946`) در `internal/tun`
  `TestClientConfigureOldHelperIsUnsupported/unknown_command` با `error=` قرمز شد.
  علت، fixture خود تست بود: helper جعلی بدون خواندن درخواست پاسخ می‌نوشت و اتصال
  را می‌بست، پس روی runner سریع/پربار نوشتن client به `EPIPE` می‌خورد و به‌جای
  نگاشت `unsupported/helper_unavailable` خطای `Internal` می‌داد؛ محصول درست
  fail-closed بود. **رفع:** fixture اول درخواست را می‌خواند؛ `-count=500` و
  `GOMAXPROCS=2 go test -count=1 ./...` سبز. CI روی `2ed6d52` (run
  `46379917397`) سبز شد.
- **انتشار `v1.5.1` (۲۰۲۶-۱۱-۳۰):** چون `v1.5.0` آن race را داشت، patch
  `v1.5.1` (تغییر رفتار برنامه) واجد شرایط بود. CI `main` روی `68e07dd` (run
  `46380801308`) سبز بود؛ تگ annotated `v1.5.1` (شیء `e1464948…`) روی همان commit
  push شد؛ CI تگ (run `46381539052`) و `Release` (run `46381538683`) موفق بودند و
  Release عمومی id `463090665` (نه draft، نه prerelease) با ۱۷ دارایی شامل
  `SHA256SUMS` منتشر شد. **قدم بعد:** R16-I-1
  (design/contract DNS، بدون کد) با تصمیم/تأیید جدا؛ هیچ کار باز v1 نمانده است.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۹ (D43/D44 — مدل سه‌حالتی UDP):** کاربر ابتدا
fallback مستقیم UDP (D43) و سپس مدل سه‌حالتی `udp_mode` (D44) را تأیید کرد:
`off` (UDP proxy خاموش؛ TUN همهٔ UDP غیرDNS را مستقیم می‌فرستد، SOCKS `0x07`)،
`on-block` (**پیش‌فرض**؛ pool-first و محدودیت‌ها block/drop) و `on-fallback`
(pool-first و محدودیت‌ها direct؛ اگر engine کاملاً قطع شود، TUN UDP را مستقیم
می‌فرستد). TCP و قطع engine برای TCP همیشه fail-closed؛ DNS/53، local/LAN و
Self دست‌نخورده. §۱۱/A18/R-32/R-39 و acceptance بازنویسی شدند.

**بازبینی مستقل delta D44 (۲۰۲۶-۱۱-۲۹، docs-only):** دور اول `Not ready`
(۱۲ finding: بلوک بی‌صدا در `on-block`، تناقض‌های direct fallback، مالکیت
`tun.udp`، نبود `tun.configure`/flush، دید engine-down، رجیستری و معیارهای
کهنه). پس از رفع: `Ready with findings` (F1–F8: مالکیت شمارنده‌ها، ادعای
`tun.udp`، ضمانت atomic/flush، پایداری `engine_down`، shapeهای status)؛ سپس
`Ready with findings` (N1–N7: truthfulness مسیر خام، شمارندهٔ engine-down،
تعریف flush/rollback، origin/reset، محل counters، پلن)؛ و پس از اصلاح شکل
`engine_down.route`: **`Ready`**. هیچ کد/تست محصول اجرا نشد (`go` در این محیط
نیست)؛ `git diff --check` سبز و تغییرات فقط شش فایل `docs/`. یافته‌های باز
مادی نداریم. **قدم بعد:** R16-J-2 (engine/frontend) در ۲۰۲۶-۱۱-۲۹ و R16-J-3
(TUN/configure/flush) در ۲۰۲۶-۱۱-۳۰ انجام شدند («کار جاری»)؛ سپس J-4
(transport/exit) در جلسهٔ جدا — که در ۲۰۲۶-۱۱-۳۰ انجام شد.

### R20 — سطح کنترل UDP (D45؛ انجام و منتشرشده با `v1.6.0`، ۲۰۲۶-۱۱-۳۰)

**وضعیت واحد: پیاده‌سازی شد (commit `16139f5`، ۲۰۲۶-۱۱-۳۰)، بازبینی مستقل
`Ready with findings` داد و یافته‌ها رفع شدند (بودجهٔ ۶۰/۶۵s برای `udp.mode` و
`config set udp_mode` چون `tun.configure` تا ۳۵s طول می‌کشد؛ ست exit کامل
`0,1,2,3,6,7,8`؛ هم‌سوسازی README با `v1.5.1`؛ تست‌های تطابق
`udp.status`↔`status`، refresh نوار tray، prompt سه‌گزینه‌ای و grammar)؛ دور
تأیید `Ready` بدون یافتهٔ مادی.** D45 سطح کنترل کامل pilot را از tray/CLI/منوی تعاملی اضافه
کرد و جملهٔ قبلی «pilot toggle مستقل tray ندارد» را فقط برای `udp_mode`
بازنگری کرد؛ TCP و سایر رفتارهای tray تغییر نکردند.

- **CLI/op:** `udp status` (`udp.status` بدون فیلد request) کلیدهای
  `udp_mode, tun_state, udp_desired, udp_state, udp_applied_route, udp_last,
  engine_down, udp_counters, warnings` را می‌دهد و پنج فیلد route-view فقط با
  `tun_state=on` حاضرند. `udp mode <on-block|on-fallback|off>` (`udp.mode`) با
  اعتبارسنجی پیش از apply، پاسخ `{udp_mode, closed{count,pending}, notice}`
  می‌دهد و همان `applyUDPModeSetting` مسیر `config set udp_mode` را صدا می‌زند
  (TUN configure → relay → close report → persist با rollback؛ idempotent).
  مقدار غایب/نامعتبر `usage`/`2` و بدون apply/persist؛ خطای apply/persist
  `unsupported`/`7` یا `internal`/`1`.
- **tray:** زیرمنوی ریشهٔ `UDP` با خط وضعیت disabled
  `UDP: <mode>[ · route direct|proxied|blocked]` (واژهٔ route فقط با TUN
  تأییدشده on) و سه رادیوی تک‌کلیکی `udp.mode.off|on-block|on-fallback` با
  `ActionUDPMode`/`Target.UDPMode`؛ گیت مثل modeها: job → `ErrBusy`،
  loading/starting/unavailable/restarting غیرفعال، stopped برای تغییر
  preference مجاز، نبود `status.tun`/mode ناشناخته با ردیف ثابت
  `udp.mode.reason`. نتیجه `UDP mode: <mode>` به‌همراه closeهای غیرصفر در
  Last action/notification.
- **منوی تعاملی:** «UDP status» → `udp status` و «UDP mode» → `udp mode <m>`
  با همان سه انتخاب.
- **checkهای اجراشده:** `gofmt -l` تمیز؛ `go build ./...`؛ `go vet ./...`؛
  `go test -count=1 ./internal/trayui ./cmd/routelatch ./internal/control
  ./internal/app` و `go test -count=1 ./...` سبز (Go 1.27.4 کاربری،
  `GOTOOLCHAIN=local`، overlay wrapper).
- **انتشار (۲۰۲۶-۱۱-۳۰):** این batch یک capability user-facing است، پس طبق
  `AGENTS.md` یک **minor** از `v1.5.1` به `v1.6.0` است. CI `main` روی `96e0b9e`
  (run `46416667716`) سبز بود؛ تگ annotated `v1.6.0` (شیء `593e4906…`) روی همان
  commit push شد؛ CI تگ (run `46417522152`) و `Release` (run `46417522301`) موفق
  بودند و Release عمومی id `463342326` (نه draft، نه prerelease) با ۱۷ دارایی
  شامل `SHA256SUMS` منتشر شد. تنها کار باز دیگر، R16-I-1 (DNS، design-only) است.

### R21 — قانون suffix برای namespaceهای خصوصی PSL (D46؛ بازبینی `Ready`؛ منتشرشده با `v1.7.0`، ۲۰۲۶-۱۱-۳۰)

**وضعیت واحد: پیاده‌سازی شد (۲۰۲۶-۱۱-۳۰).** کاربر خواست یک قانون واحد برای کل
`githubusercontent.com` و موارد مشابه داشته باشد؛ N11 قبلاً هر entry فهرست Public
Suffix را رد می‌کرد و `--kind=suffix` هم کمکی نمی‌کرد چون N11 پیش از اعمال kind
اجرا می‌شد. تصمیم کاربر در D46 ثبت شد: public suffixهای ICANN رد می‌مانند، ولی
namespaceهای بخش private PSL با قانون `domain_suffix` صریح مجازند.

- **تغییر کد:** `internal/routing/normalize.go` شرط N11 را به
  `icann && ps == ascii` محدود کرد و `IsPrivateSuffix(host)` اضافه شد؛
  `internal/control/ops_rules.go` با `ruleAddNotice` برای قانون exact روی یک
  private suffix هشدار می‌دهد که فقط خود میزبان را match می‌کند و برای زیردامنه‌ها
  `--kind domain_suffix` لازم است. رفتار suffix مطابق §۱.۵ بدون تغییر است.
- **پیامد مستند:** hostهای private PSL به‌عنوان destination هم پذیرفته می‌شوند
  (قبلاً apex مثل `github.io` یا `pages.dev` در frontend رد می‌شد) و
  `github.io`/`pages.dev`/`cloudfront.net` نیز به‌عنوان suffix صریح قابل تأییدند.
  بسیاری از این entryها رجیستری مشترک‌اند، پس یک suffix می‌تواند میزبان مشتریان
  مستقل را هم تأیید کند؛ این پوشش گسترده انتخاب صریح کاربر است، نه یک قاعدهٔ
  خودکار. یک قانون exact روی همان دامنه فقط خود میزبان را match می‌کند و notice
  این تفاوت را نشان می‌دهد.
- **بازبینی مستقل:** دور اول `Ready with findings` با یک یافتهٔ Important: ادعای
  «namespace در کنترل یک ارائه‌دهنده» برای entryهای shared-hosting نادرست بود و
  می‌توانست informed consent را کم‌برآورد کند. D46/README/notice و R21 اصلاح
  شدند (shared registry بودن و تأیید مستأجران مستقل صریح شد)، مسیر duplicate-add
  راهنمای suffix را حفظ کرد، `IsPrivateSuffix` به case/نقطهٔ انتهایی مقاوم شد و
  تست match برای exact-vs-suffix اضافه شد. دور دوم فقط یک Nit لحن notice داشت که
  با پیشنهاد خود بازبین اصلاح شد و دور سوم verdict نهایی **`Ready` بدون یافته**
  داد. هیچ یافتهٔ مادی باز نماند و کد رفتار مسیریابی/ذخیره‌سازی در دورهای رفع
  تغییر نکرد.
- **checkهای اجراشده:** `gofmt -l internal cmd` تمیز؛ `go build ./...` و
  `go vet ./...` با overlay؛ `go test -count=1 ./...` سبز (acceptance ~۱۱۹s)؛
  `go test -count=1 -race ./internal/routing ./internal/control ./internal/frontend`
  سبز؛ تست‌های تازه: apexهای private PSL در normalization و rule، رد شدن `co.uk`،
  `IsPrivateSuffix`، notice exact و shared-registry، duplicate-add، و
  exact-vs-suffix در `Match`. محیط: Go 1.27.4 کاربری (`~/sdk/go1.27.4`)،
  `GOTOOLCHAIN=local`، `.toolchain` mod/gocache.
- **انتشار (۲۰۲۶-۱۱-۳۰):** این batch یک contract extension سازگار و user-facing
  است، پس طبق `AGENTS.md` یک **minor** از `v1.6.0` به `v1.7.0` است. CI `main`
  روی `04393db` (run `46448456148`) سبز بود؛ تگ annotated `v1.7.0` (شیء
  `780e1c5b…`) روی همان commit push شد؛ CI تگ (run `46449544912`) و `Release`
  (run `46449544938`) موفق بودند و Release عمومی id `463567620` (نه draft، نه
  prerelease) با ۱۷ دارایی شامل `SHA256SUMS` منتشر شد. `docs/release-readiness.md`
  و README با همین نسخه هم‌سوسازی شدند.

### R22 — پوشش صادق probe، rotation بر پایهٔ تلاش و جداسازی direct/scan (۲۰۲۶-۱۱-۳۰؛ منتشرشده با `v1.8.0`)

**وضعیت واحد: پیاده‌سازی، تست، بازبینی مستقل و انتشار شد؛ منتشرشده با `v1.8.0`.** این واحد
دو تغییر به‌هم‌پیوسته دارد: (۱) اثبات اینکه `pool.scan` و نگهبان/rotation فقط شاهد
سلامت‌اند و در نبود exit، direct و fail-closed دست‌نخورده می‌مانند؛ (۲) اصلاح
پوشش probe برای hysteria2 و رکوردهایی که نتیجهٔ غیرقابل‌انتساب batch را قفل می‌کرد.

- **تغییر تست/قرارداد (`e6e6158`):** `internal/acceptance/a03_scan_direct_test.go`
  با process واقعی headless ثابت می‌کند در targeted و صفر exit قابل استفاده،
  HTTP/SOCKS مستقیم بالا می‌مانند، scan هم‌زمان mode/`PolicyVersion`/selection/
  listener را عوض نمی‌کند و مقصد تأییدشدهٔ TCP همچنان fail-closed است؛ حالت
  empty-at-startup و all-direct هم پوشش دارند. `internal/control/direct_bypass_test.go`
  و `pool_scan_live_test.go` همین مرز را در سطح control نگه می‌دارند و
  `docs/contracts.md §۶.۳` ضمانت «health-only» را صریح می‌کند.
- **تغییر محصول (`a92a7d5`):** `internal/probes/engine.go` یک map حافظه‌ای
  `attempts` اضافه می‌کند که با رکوردهای زنده هرس می‌شود؛ rotation زمان آخرین
  تلاش واقعی را هم در ترتیب می‌بیند تا نتیجهٔ canceled/غیرقابل‌انتساب/unconfirmed
  رکورد را در سر batch نگه ندارد. `internal/probes/measure.go` با
  `transportProbeable`/`Probeable`/`TransportProbeable` پروتکل `RequiresSidecar`
  (hysteria2، QUIC/UDP روی sidecar) را از transport probe TCP کنار می‌گذارد.
  `internal/control/ops_pool.go`: `pool.scan` برای sidecar بدون target هیچ health
  نمی‌نویسد و آن را در فیلد additive `skipped` (`json:"skipped,omitempty"`)
  گزارش می‌کند؛ `tested` فقط exitهای واقعاً probe‌شده است و cursor پیش می‌رود.
  `pool test` بدون target رکورد sidecar را رد می‌کند و `--exit` صریح sidecar بدون
  target خطای usage با راهنمای `pool test --exit <id> <host:port>` می‌دهد؛ اگر تنها
  exitهای usable از نوع sidecar باشند، پیام صریح به egress target راهنمایی می‌کند
  و «no usable exit» فقط برای مجموعهٔ واقعاً خالی می‌آید.
  `internal/trayui/controller.go` پیشرفت job را `tested+skipped` می‌شمارد، نتیجه را
  `Pool checked (T of N exits; K unverified: no egress target)` می‌گوید و اگر
  `T=0` باشد job را شکست‌خورده اعلام می‌کند.
- **فایل‌های تغییرکرده:** `internal/acceptance/a03_scan_direct_test.go`،
  `internal/control/direct_bypass_test.go`، `pool_scan_live_test.go`،
  `pool_scan_sidecar_test.go`، `pool_test_sidecar_test.go`، `ops_pool.go`،
  `internal/probes/engine.go`، `measure.go`، `coverage_test.go`،
  `internal/trayui/controller.go`، `pool_menu_test.go`، `trayui_test.go`،
  `docs/contracts.md`.
- **checkهای اجراشده:** `gofmt` تمیز؛ `go build ./...`؛ `go vet ./...`؛
  `go test -count=1 ./...` و suite پذیرش سبز (حدود ۱۲۵s)؛ `-race` روی
  control/probes/pool/frontend/routing/egress و trayui/app سبز. محیط: Go 1.27.4
  user toolchain، `GOTOOLCHAIN=local`، xray overlay.
- **runtime-آزمون‌نشده (ادعا نشده):** سرور واقعی sing-box/QUIC، exitهای عمومی
  واقعی و رفتار provider-side؛ فقط fixture و سرور/کنترل محلی اجرا شدند.

### R23 — نگهبان صفر-usable و هشدار ماندگار tray (D48؛ ۲۰۲۶-۱۱-۳۰؛ منتشرشده با `v1.8.0`)

**وضعیت واحد: پیاده‌سازی، تست، بازبینی مستقل و انتشار شد؛ منتشرشده با `v1.8.0`.**

- **سرویس (`bf1ab36`):** `internal/control/guardian.go` نگهبان را در همان
  goroutine/حلقهٔ probe اجرا می‌کند (بدون goroutine تازه). در targeted/all-proxy
  با usable=0: ثبت `since` فقط-حافظه، batch روی کل رکوردهای probeable با
  cooling-first و شروع چرخشی (`offset`)، sweep فوری در t0 و سپس حداکثر هر ۶۰s،
  بودجهٔ ۳۰s، `min(config.probes.timeout_ms, 5s)`، chunk دوتایی روی همان healthSem،
  توقف بین chunkها به‌محض usable>0. تا فعال‌بودن alert، rotation عادی skip می‌شود.
  در all-direct/stopped هیچ probe/alert/انتخابی نیست و mode، قوانین،
  `PolicyVersion`، listener، engine و اتصال‌های زنده تغییر نمی‌کنند. `Rerank`
  موجود (hysteresis و احترام به pin) فقط در گذار recovery، وقتی انتخاب خودکار فعلی
  خالی است (bootstrap)، یا وقتی exit خودکار فعلی دیگر usable نیست اجرا می‌شود؛
  تیک عادی و پایدار انتخاب را دست نمی‌زند. `internal/control/ops_status.go` فیلدهای additive
  `pool.active_exit` و `pool.alert{active,since?,retrying,next_retry_at?}` را
  می‌دهد (`since` فقط فعال، `next_retry_at` فقط با retry زمان‌بندی‌شده).
  `internal/pool/dialer.go` فقط `Current()` خواندنی اضافه می‌کند و
  `internal/probes/engine.go`/`measure.go` مسیر `RunBatchBounded` و helperهای
  probeable را برای همین تلاش محدود فراهم می‌کنند.
- **tray (`79c9099`):** `internal/trayui/controller.go` گذارهای alert را با
  `alertKnown`/`alertActive` مدیریت می‌کند تا status ناموفق alert/recovery جعلی
  نسازد؛ فقط engine آماده + mode targeted/all-proxy + `alert.active` باعث attention
  می‌شود. `internal/trayui/menu.go` ردیف ریشهٔ disabled را با متن وابسته به
  `retrying` («No usable exit — checking the pool every 60s» یا «… add or import
  an exit, or configure a probe target») و هدر `… · no usable exit · retrying`/`… · nothing to check`
  اضافه می‌کند و `backend.go`/`types.go` پرچم `PoolAlert` و parse امن
  `since`/`next_retry_at` را می‌دهند. `internal/app/tray.go` badge کهربایی مستقل
  (artwork موتور و TUN badge دست‌نخورده) و hintهای `urgency=2`/`expire_timeout=0`
  را برای notification ماندگار می‌فرستد؛ `tray_lifecycle.go` یک slot کران‌دار جدا
  برای notification ماندگار و یکی برای نتیجهٔ عادی نگه می‌دارد تا job هشدار را
  جایگزین نکند. recovery یک notification عادی
  «Pool recovered: an exit is available again» می‌فرستد و attention را پاک می‌کند.
  متن‌ها ثابت و بدون مقصدند (D21).
- **فایل‌های تغییرکرده:** `internal/control/guardian.go`،
  `guardian_test.go`، `ops_status.go`، `service.go`، `internal/pool/dialer.go`،
  `internal/probes/engine.go`، `measure.go`، `internal/trayui/controller.go`،
  `menu.go`، `backend.go`، `caller.go`، `types.go`، `pool_alert_test.go`،
  `trayui_test.go`، `internal/app/tray.go`، `tray_lifecycle.go`،
  `tray_lifecycle_test.go`، `tray_test.go`.
- **checkهای اجراشده:** همان مجموعهٔ batch در R22 (gofmt/build/vet/full tests و
  suite پذیرش ~۱۲۵s؛ `-race` روی control/probes/pool/frontend/routing/egress و
  trayui/app).
- **runtime-آزمون‌نشده (ادعا نشده):** نمایش واقعی notification روی host D-Bus و
  پایبندی host به `urgency=2`/`expire_timeout=0`، ظاهر badge روی panel واقعی،
  helper واقعی TUN، سرور واقعی sing-box/QUIC و exitهای عمومی واقعی.

### R24 — حذف صریح همهٔ پیشنهادها و help کامل هر فرمان (D47؛ ۲۰۲۶-۱۱-۳۰؛ منتشرشده با `v1.8.0`)

**وضعیت واحد: پیاده‌سازی، تست، بازبینی مستقل و انتشار شد؛ منتشرشده با `v1.8.0`.**

- **help (`80c3a67`):** `cmd/routelatch/help.go` یک registry واحد برای usage ریشه و
  صفحهٔ هر فرمان/زیرفرمان است (usage، آرگومان، flag با پیش‌فرض، زیرفرمان‌ها و
  یادداشت). `routelatch help <command> [<subcommand>]`، `<command> --help|help` و
  `-h` کار می‌کنند؛ `help` بعد از `exec --` به فرزند می‌رسد؛ entrypointهای داخلی
  supervisor/tray/TUN-service در registry/usage ظاهر نمی‌شوند. `execute.go`/
  `commands.go`/`tun.go`/`autostart.go`/`service.go` همین مسیر را صدا می‌زنند.
- **clear-all (`f285a66`):** `internal/proposals/proposals.go` متد `ClearAll` را
  اضافه می‌کند که همهٔ `byID` را پاک می‌کند (بدون retention و شامل pending) و
  idempotent است؛ `internal/control/ops_props.go`/`protocol.go`/`service.go` op
  `proposals.clear_all` را سرو می‌کنند. `cmd/routelatch/commands.go` گزینهٔ `--all`
  را برای `proposals clear` اضافه می‌کند و `menu.go` از `proposals.clear_all`
  استفاده می‌کند (منوی تعاملی تأیید صریح می‌گیرد). `internal/trayui` action و آیتم
  تک‌کلیکی «Clear all proposals (including pending)» را جدا از Clear decided/expired
  اضافه می‌کند. قوانین تأییدشده و وضعیت مسیریابی هرگز لمس نمی‌شوند.
- **فایل‌های تغییرکرده:** `cmd/routelatch/help.go`، `help_test.go`، `commands.go`،
  `execute.go`، `menu.go`، `cli_test.go`، `autostart.go`، `service.go`، `tun.go`،
  `internal/control/ops_props.go`، `ops_props_test.go`، `protocol.go`، `service.go`،
  `internal/proposals/proposals.go`، `proposals_test.go`، `internal/trayui/action.go`،
  `action_test.go`، `controller.go`، `menu.go`، `menu_test.go`،
  `rules_proposals_test.go`، `trayui_test.go`.
- **checkهای اجراشده:** همان مجموعهٔ batch در R22؛ تست‌های focused برای هر صفحهٔ
  help، پرچم‌های `--all`/usage، ClearAll در registry/control/tray و منوی تعاملی.
- **انتشار (۲۰۲۶-۱۱-۳۰):** این batch طبق معنای نسخه در `AGENTS.md` یک **minor** از
  `v1.7.0` به **`v1.8.0`** است (capability جدید و contract extension سازگار؛ بدون
  تغییر config/state-schema/data-format). checkهای پیش از تگ: `gofmt` تمیز؛
  `go build ./...`؛ `go vet ./...`؛ `go test -count=1 ./...` سبز (wall 2:08.86،
  acceptance 127.2s)؛ `-race` روی control/probes/pool/trayui/app/frontend/routing/
  egress سبز (1:52.89)؛ `git diff --check` تمیز. CI `main` روی commit
  `0dbe35fafa492d4bc7173fef175f9362d2aac841` (run `46500497264`) سبز بود؛ تگ
  annotated `v1.8.0` (شیء `b54e56e5316403ff79c6aaffe8b6f09eddf02f6a`) روی همان
  commit push شد؛ `Release` (run `46501326257`) موفق بود و Release عمومی id
  `463882232` (نه draft، نه prerelease) با ۱۷ دارایی شامل `SHA256SUMS` و notes از
  پیام تگ منتشر شد. بازبینی مستقل نهایی `Ready` بود (یک ناسازگاری non-blocking در
  fixture تست، بدون assertion وابسته). دامنه/limits/checkها در بخش v1.8.0 در
  `docs/release-readiness.md` است. تنها کار باز بعدی R16-I-1 (DNS، design-only)
  است.

### R25 — محیط پروکسی سیستم، آیکن وضعیت چندلایه، set-kind، desktop entry و آلیاس‌ها (D49–D53؛ ۲۰۲۶-۱۲-۰۱؛ بازبینی `Ready`؛ منتشرشده با `v1.9.0`)

**وضعیت واحد: انجام و منتشر شد (۲۰۲۶-۱۲-۰۱).** دو دور یافتهٔ بازبینی مستقل اعمال
شد و verdict نهایی `Ready` بود؛ commitهای `53e825d` (کد) و `4a15628` (مستندات)
روی `main`، CI `main` (run `46542350651`)، CI تگ (run `46544599501`) و `Release`
(run `46544599535`) سبز، تگ annotated `v1.9.0` (شیء `88e21b70…`) و Release عمومی
id `464114791` با ۱۷ دارایی.
پنج تصمیم ۲۰۲۶-۱۲-۰۱ (D49–D53) در چهار واحد مستقل اجرا شدند و به‌صورت
`53e825d` (کد) و `4a15628` (مستندات) روی `main` ثبت و با `v1.9.0` منتشر شدند.
کد مرجع است؛ این بخش فقط دامنه، شاهد check و محدودیت‌ها را ثبت می‌کند.

- **تصمیم‌ها:** D49 محیط پروکسی سه‌حالتی برای پروسه‌های جدید؛ D50 آیکن سه‌بجی و
  بازخوانی ۲۰ثانیه‌ای پروکسی دسکتاپ؛ D51 یکدستی radio/checkbox و `rules.set-kind`؛
  D52 menu entry در بسته/تاربال و `desktop entry`؛ D53 آلیاس‌های `ls`/`rm`.
- **محیط پروکسی (D49؛ `internal/platform/proxyenv.go`، `internal/control/ops_env.go`):**
  مالک دو فایل کامل (`~/.config/environment.d/90-routelatch-proxy.conf` و
  `~/.config/routelatch/env.sh`) و یک بلوک marker‌دار در `.zshrc`/`.bashrc`/
  `.bash_profile`/`.profile` است؛ `env.sh` غیرمالک overwrite نمی‌شود، فایل‌ها
  اتمیک و با حفظ mode نوشته می‌شوند، و هر شکست نوشتن کل apply همان تماس را
  برمی‌گرداند (فایل تازه حذف/فایل قبلی بازگردانده می‌شود)؛ `applied_at` فقط پس از
  موفقیت کامل ثبت می‌شود. فایل کامل symlink‌شده در preflight با `conflict` رد
  می‌شود تا apply/revert متقارن بمانند؛ rc symlink فقط بلوک را عوض می‌کند.
  فراخوانی `systemctl --user set-environment` فقط best-effort است و پیش از اولین
  set، `show-environment` خوانده و مقادیر قبلی هشت کلید موجود در یک restore point
  `0600` زیر state dir ذخیره می‌شوند؛ revert همان‌ها را بازمی‌گرداند و فقط کلیدهای
  بدون مقدار قبلی را unset می‌کند. revert بدون restore point هیچ تماسی با user
  manager ندارد؛ نبود systemctl/user bus = notice، نه خطای مسیریابی. `auto`
  دنباله‌روی marker پروکسی دسکتاپ است و `on`/`off` صریح با گذار دسکتاپ بازنویسی
  نمی‌شود؛ `stopped`/shutdown فقط چیزی را برمی‌گرداند که همین state ثبت apply
  کرده و `on`/`auto` در start دوباره اعمال می‌شود. CLI `env status|on|off|auto` (بدون
  زیرفرمان، `env` قبلی دست‌نخورده) و زیرمنوی `Env proxy` در tray با سه رادیو،
  refresh و فهرست فایل‌ها. مقادیر از همان `BuildProxyEnvironment` می‌آیند
  (HTTP listener، `NO_PROXY` ثابت، بدون secret) و در دو حالت بزرگ/کوچک نوشته
  می‌شوند.
- **بسته‌بندی (D52؛ `packaging/routelatch.desktop`، `packaging/routelatch.svg`،
  `scripts/package.sh`، `scripts/check-package.sh`):** tarball
  `share/applications/routelatch.desktop` + `share/icons/hicolor/scalable/apps/`
  و `.deb`/RPM همان دو مسیر زیر `/usr/share/...` را دارند؛ entry
  `Type=Application`، `Exec=/usr/bin/routelatch run`، `Terminal=false`، بدون
  `NoDisplay` است. checker فقط همین دو مسیر را می‌پذیرد و هر `.desktop`/autostart
  دیگر یا unit را رد می‌کند.
- **rules/آلیاس/desktop entry (D51، D52، D53؛ `internal/control`،
  `cmd/routelatch`، `internal/desktopentry`):** op `rules.set-kind` با `{id, kind}`
  نوع `domain`↔`domain_suffix` را در جای خود عوض می‌کند (ID/Note/Origin/AddedAt
  حفظ، normalize/validate مثل rule تازه، duplicate رد، اتصال‌های متعارض طبق D13
  بسته)؛ معادل CLI `rules set-kind <id> <exact|suffix>` و آیتم‌های Convert در tray
  (برای ip/cidr غیرفعال با دلیل). آلیاس‌های `ls`/`rm` فقط در dispatch ورودی نرمال
  می‌شوند، صفحهٔ help جدا ندارند و نام canonical در help/JSON/پیام‌ها می‌ماند.
  `desktop entry install|status|remove` فقط فایل `applications/routelatch.desktop`
  را با marker و مسیر مطلق باینری فعلی می‌سازد/می‌شناسد/حذف می‌کند (آیکن جداگانه
  نصب می‌شود، idempotent، فایل غیرمالک overwrite نمی‌شود).
- **tray (D50، D51؛ `internal/app/tray.go`، `internal/trayui/{backend,menu,runner}.go`):**
  آیکن ۲۲px چهار سیگنال مستقل دارد: بدنهٔ مربع گردگوشه با نشان مسیر دو-ایستگاهی
  (هم‌شکل آیکن desktop) که رنگش در ready همان mode است (targeted آبی،
  all-proxy بنفش، all-direct خاکستری) و رنگ چرخهٔ عمر در حالت‌های گذرا/خرابی؛ بج
  بالا-چپ هشدار pool، بالا-راست پروکسی دسکتاپ (on توپر، off حلقه، conflict/failed
  نارنجی `!`، unknown بدون بج) و پایین-راست TUN (on سبز، error نارنجی، pending آبی،
  off حلقه). tooltip و ردیف ریشهٔ منو همین‌ها را با واژه‌های ثابت می‌گویند و hostname/
  مسیر ندارند. پروکسی دسکتاپ هر ۲۰s جدا از poll ۲sای status و ۱۵sای listها
  بازخوانی می‌شود و خطای خواندن engine را unavailable نمی‌کند. همهٔ محورهای
  انحصاری radio و toggleهای مستقل checkbox رندر می‌شوند.
- **checkهای اجراشده (به گزارش واحدهای پیاده‌سازی):** env: `gofmt`، build، vet،
  test سبز و `-race` روی control+platform سبز؛ اجرای اول flake شناخته‌شدهٔ
  session-bus در `internal/app` را دید و در rerun سبز شد. **دور رفع یافته‌های
  بازبینی (۲۰۲۶-۱۲-۰۱):** restore point `0600` و restore/unset درست، apply
  تراکنشی، رد symlink فایل کامل، fallback `XDG_CONFIG_HOME` نسبی، halo بج
  دسکتاپ و تست‌های جدید platform/control/app اضافه شدند و دوباره `gofmt`، build،
  vet، test و `-race` روی سه بستهٔ touched اجرا شد. packaging: `bash -n`،
  `desktop-file-validate`، `xmllint`، `ARCHES=amd64 scripts/package.sh` و
  `check-package.sh` PASS، `SHA256SUMS` بازتولیدپذیر؛ در آن worker `rpmbuild`/`go`
  نبود، پس RPM باینری ساخته نشد و از باینری‌های stamped موجود استفاده شد.
  rules/aliases/desktop-entry: `gofmt`، build، vet، test سبز. tray: `gofmt`،
  build، vet، test سبز و `-race` روی trayui+app سبز؛ یک flake نامرتبط
  TempDir-cleanup در `internal/app` یک‌بار دیده و بازتولید نشد. **دور دوم رفع
  یافته‌ها (۲۰۲۶-۱۲-۰۱):** rollback روی شکست persist، restore point اتمیک
  (temp+rename، JSON خراب = غایب)، احترام به کلید دست‌کاری‌شده در revert و اصلاح
  متن قرارداد/README؛ `gofmt`/build/vet/test و `-race` سبز. یک اجرای کامل در پایان
  تست timing-sensitive `TestUDPFlowSweepAndAssociationCloseReleaseFlows` در
  `internal/frontend` را زیر بار دید؛ آن بسته در این batch دست‌نخورده است، ۲۱
  اجرای مجزا و اجرای کامل بعدی سبز شدند. **بازبینی مستقل:** دو دور رفع + تأیید
  نهایی؛ verdict نهایی `Ready` با یک finding متنی که همان‌جا اعمال شد.
- **محدودیت‌های ثبت‌شده (نه PASS بی‌صدا):** env هرگز روی login/systemd session
  واقعی اعمال نشد (فقط تست‌های HOME/runner جعلی)؛ جفت‌شدن end-to-end پروکسی
  دسکتاپ→env روی این ماشین آزمون نشد؛ runtime تری در برابر status notifier زنده
  اجرا نشد؛ بازبینی مستقل `Ready` شد و batch با `v1.9.0` منتشر شد؛ و فایل‌های env
  per-user‌اند نه
  per-data-dir، پس دو instance مستقل آن‌ها را شریک‌اند — آخرین apply برنده است،
  revert/stop یکی برای دیگری هم اثر دارد و instance دیگر drift نشان می‌دهد (در
  README بخش «Proxy environment for apps» و `deploy/README.md` مستند شد).

### R26 — گسترش سازگار CLI: آلیاس‌های سطح‌بالا و prefix مقدارها (D54؛ ۲۰۲۶-۱۲-۰۱؛ بازبینی `Ready with findings` + رفع nit؛ منتشرشده با `v1.10.0`)

**وضعیت واحد: انجام و منتشر شد (۲۰۲۶-۱۲-۰۱).** سه nit بازبینی (رفتار مقدار خالی،
تست آلیاس در جای operand، ستون exit در قرارداد) اعمال شد؛ commit `98ef899` روی
`main`، CI `main` (run `46587342003`، تلاش ۲ پس از یک flake زمان‌بندی‌محور در
`internal/app`)، CI تگ (run `46588719710`) و `Release` (run `46588719688`) سبز،
تگ annotated `v1.10.0` (شیء `6c866311…`) و Release عمومی id `464361197` با ۱۷
دارایی. این batch یک contract extension سازگار است و رفتار مسیریابی، opها، tray،
بسته‌بندی و state را عوض نمی‌کند.

- **دامنه (D54؛ `cmd/routelatch`):** `-v` و `--version` فقط در موقعیت فرمان آلیاس
  `version` هستند: همان خروجی انسانی و envelope با `command: "version"`، بدون
  آرگومان اضافه (`usage`/`2`)، پس از global flagها هم کار می‌کنند و flag هیچ فرمان
  دیگری نیستند. `st`→`status` و `diag`→`diagnose` فقط توکن دقیق در موقعیت فرمان و
  `help`‌اند و پیش از dispatch و help resolution نرمال می‌شوند؛ نام canonical در
  help/خروجی/envelope می‌ماند و آلیاس صفحهٔ جدا ندارد. `mode` مقادیر `t`، `all-p`،
  `all-d`، `s` و `udp mode` مقادیر `of`، `on-b`، `on-f` را به‌عنوان prefix یکتای
  حساس به حروف می‌پذیرند؛ تطابق کامل مقدم است، prefix مبهم (`a`، `all-`، `o`،
  `on-`) `usage`/`2` با فهرست کاندیدهاست، مقدار ناشناخته رفتار قبلی را دارد و CLI
  همیشه مقدار canonical را به control می‌فرستد. help/usage ریشه،
  `docs/contracts.md §۷.۱`، README و D54 به‌روز شدند.
- **فایل‌ها:** `cmd/routelatch/execute.go` (آلیاس‌های سطح‌بالا)، `commands.go`
  (prefix helper و دو فرمان)، `help.go` (alias/prefix lineها) و
  `cli_extension_test.go`؛ به‌همراه docs.
- **checkهای اجراشده (۲۰۲۶-۱۲-۰۱):** `gofmt -l internal cmd` تمیز؛
  `go build ./...` سبز؛ `go vet ./...` سبز؛ `go test -count=1 ./...` سبز (۲۷
  بستهٔ دارای تست + یک بستهٔ بدون تست؛ acceptance ۱۲۷.۲s). تست‌های تازه: خروجی
  یکسان `-v`/`--version` با `version` (انسانی و `--json`)، آرگومان اضافه `2`،
  کار پس از global flagها و مستقل‌بودن از فرمان‌های دیگر؛ dispatch و `help` هر دو
  آلیاس با `command` canonical؛ expansion همهٔ prefixهای بالا، اولویت تطابق کامل،
  پیام ابهام شامل همهٔ کاندیدها با exit `2`، مقدار ناشناختهٔ بدون تغییر، و
  canonical‌بودن مقدار در پاسخ control/status. تست‌ها offline و کوتاه‌اند و از
  همان سرور management درون‌پروسه‌ای استفاده می‌کنند.
- **محدودیت‌ها:** prefixها فقط ورودی CLI‌اند؛ `config set udp_mode` و سطح
  management همچنان تطابق کامل دارند و تغییر نکرده‌اند. طبق معنای نسخه این batch
  چون رفتار برنامه را عوض می‌کند یک **minor** از `v1.9.0` بود و بدون impact روی
  artifact منتشر شد. یک شکست CI در گام Test (`internal/app`،
  `TestManualRestartDoesNotConsumeAutomaticBudget`، «engine was not replaced» پس
  از ۸s) در rerun سبز شد؛ بسته و تست در این batch دست‌نخورده‌اند، ۱۵ اجرای محلی و
  اجرای قبلی همان تست سبز بودند، پس به‌عنوان flake زمان‌بندی‌محور زیر بار ثبت شد،
  نه رگرسیون این batch.

### رفع حذف درخواست restart دستی پس از ready (patch `v1.25.1`، ۲۰۲۶-۱۲-۰۷)

**وضعیت واحد: رفع، تست و منتشر شد (۲۰۲۶-۱۲-۰۷).**

- **شکاف:** drain صف restart پس از انتشار رکورد/رویداد `ready` اجرا می‌شد؛ درخواست
  دستی که پس از دیده‌شدن `ready` می‌رسید `queued_during_restart` تلقی و حذف می‌شد و
  engine تعویض نمی‌شد. همین رفتار در اجرای اول CI `v1.22.1` در
  `TestManualRestartDoesNotConsumeAutomaticBudget` به‌صورت flake دیده شده بود.
- **رفع:** صف پیش از انتشار `ready` drain می‌شود؛ درخواست‌های پنجرهٔ واقعی restart
  همچنان نادیده گرفته می‌شوند و درخواست‌های مشاهده‌شده پس از ready به loop می‌رسند.
  تست رگرسیون نوشتن `ready` را با `ownerWrite` باز نگه می‌دارد، یک درخواست دوم در
  همان پنجره صف می‌کند و generation بعدی engine را می‌خواهد.
- **فایل‌ها:** `internal/app/supervisor.go` و `internal/app/restart_test.go`. هیچ
  CLI، management، state/config، مسیر بسته، unit، helper یا چیدمان ۱۷-دارایی عوض نشد.
- **check/انتشار:** CI main run `47910920171` و tag push run `47912224922` سبز
  (شامل تست رگرسیون)؛ tag annotated `v1.25.1` (object
  `4a53062394e9f83340d0459e6e288b98fa712b82`) روی commit
  `9f84cf54d47fd9f238a551ddf9bfcb91017931da`؛ Release run `47912224916` و Release
  عمومی id `472860930` در `2026-12-07T20:39:35Z` با ۱۷ دارایی و بدون
  draft/prerelease؛ tarball amd64 خط `SHA256SUMS` را پاس کرد و باینری استخراج‌شده
  `RouteLatch v1.25.1` روی `9f84cf5` را گزارش داد؛ D60 لازم نبود. **محدودیت:**
  شاهد، suite درون‌پروسه‌ای است؛ جلسهٔ restart واقعی tray/دسکتاپ در این ثبت نیامده
  است.

### R27 — هشدار و نگهبان بر پایهٔ exit «اثبات‌شده» (ثبت ۲۰۲۶-۱۲-۰۱؛ تصمیم کاربر ۲۰۲۶-۱۲-۰۷؛ پیاده/تست/انتشار با `v1.26.0`، ۲۰۲۶-۱۲-۰۸)

**وضعیت: D70 با هر چهار بخش A–D پیاده، بازبینی و با `v1.26.0` منتشر شد؛
متن گزینه‌ها و شکاف زیر سابقهٔ تصمیم را نگه می‌دارد؛ D48 حذف/جایگزین
نشده و رفتار `usable==0` آن با یک trigger سالم‌محور additive گسترش یافته است.**

- **شاهد (۲۰۲۶-۱۲-۰۱، همین ماشین):** `status` در بازهٔ بررسی
  `pool: 176 total, 146–149 usable, 0–1 healthy, 8–11 cooling` داد. در همان بازه
  یک تست دودی ۱۶ ثانیه `all-proxy` را فعال کرد (`04:54:58 policy=223`؛ بازگشت
  `04:55:14 policy=224`) و ترافیک session در آن پنجره قطع شد؛ قطعی طولانی‌تر
  (۰۴:۵۷:۵۹ تا ۰۵:۱۴:۵۵) در واقع `mode=stopped` بود (listener بسته) نه all-proxy.
  شاهد: `~/.local/state/routelatch/log/routelatch.log` (خطوط `policy=223..226` و
  `supervisor.quit requested=tray`). درس عملیاتی: تست دودی CLI باید با
  `--data-dir` موقت اجرا شود، نه روی سرویس زنده (یادداشت پروژه ثبت شد).
- **شکاف:** D48 نگهبان/هشدار را فقط روی `usable == 0` تعریف می‌کند و D36 می‌گوید
  فقط exit با egress اثبات‌شده `healthy` است. نتیجه: `usable > 0 && healthy == 0`
  نه هشدار دارد، نه sweep فوری، و نه نشانهٔ روشنی در `status`/tray/tooltip؛ در
  حالی که در targeted مقصدهای تأییدشده و در all-proxy **همهٔ** مقصدها شکست
  می‌خورند و عدد `usable` در نگاه اول مثل «کار می‌کند» خوانده می‌شود.
- **گزینه‌های تصمیم (ترکیب قابل انتخاب؛ همه با D21 سازگار، بدون مقصد در متن):**
  - **A)** هشدار ماندگار سبک D48 (`urgency=2`، متن ثابت) وقتی در targeted/all-proxy
    `healthy == 0` است، با notification recovery.
  - **B)** trigger sweep نگهبان D48 علاوه بر `usable == 0` در `healthy == 0` هم
    فعال شود (همان cadence ۶۰s، بودجهٔ bounded، بدون تغییر mode/rules/انتخاب و
    بدون direct).
  - **C)** هنگام تغییر به all-proxy با صفر exit اثبات‌شده، notice/confirmation در
    CLI و tray (بدون بلاک دائمی و بدون fallback مستقیم).
  - **D)** نمایش: جدا کردن «usable» و «healthy» در `status`/tray/tooltip تا تفاوت
    روشن باشد (فیلدهای additive).
- **قیدها:** هیچ fallback مستقیم (D11/A03)؛ پروب‌storm نکردن (D35 rotation و
  semaphore موجود)؛ D48 (bounded، بدون تغییر PolicyVersion/انتخاب) دست‌نخورده؛
  `healthy == 0` هرگز به تغییر خودکار mode تبدیل نشود؛ `usable`/`healthy` در
  log/notification بدون مقصد.
- **کار و check پیشنهادی:** ماتریس `healthy==0, usable>0` در
  targeted/all-proxy/all-direct/stopped؛ هشدار یک‌بار در هر گذار (بدون flapping) و
  notice recovery؛ trigger شدن sweep بدون تغییر state و bounded بودن آن؛ فیلد
  additive status (مثل `pool.healthy_count` و دلیل alert)؛ تست‌های
  `internal/pool`/`internal/control`/`internal/trayui` با health store جعلی؛
  به‌روزرسانی `docs/contracts.md §7/§8`، یک D تازه در requirements و A19/R27.
- **فایل‌های محتمل:** `internal/pool`، `internal/control/ops_status.go`،
  `internal/probes`، `internal/trayui/{menu,backend,controller}.go`،
  `docs/contracts.md`، `docs/requirements.md`، همین پلن.
- **وابستگی/مجوز:** تصمیم کاربر روی ترکیب A–D، سپس implementation + بازبینی
  مستقل. اگر فقط D انتخاب شود patch است؛ A/B/C رفتار را عوض می‌کنند و minor.

- **پیاده‌سازی (۲۰۲۶-۱۲-۰۸):** `internal/contract.PoolAlertReason` با
  `no_usable_exit`/`no_healthy_exit`؛ `internal/control/guardian.go` یک episode
  حافظه‌ای مشترک با `zeroUsable` برای حفظ rerank فقط روی recovery از usable=0،
  sweep سالم‌محور تا healthy>0، startup بدون بازنویسی state برای healthy-only،
  بدون target: هشدار صادقانه با `retrying=false` و ادامهٔ rotation عادی به‌جای
  sweep ۶۰ثانیه‌ای، و همان بودجه/cadence/semaphore؛ rerank D48 اگر یک تست/تشخیص
  دستی بین تیک‌ها usable را برگرداند ولی healthy صفر بماند، یک‌بار داخل همان
  episode اجرا می‌شود و هشدار را عوض نمی‌کند؛ post-attempt targetless هم
  `retrying` را دوباره false نگه می‌دارد؛ `ops_status.go` reason و
  `usable_count`/`healthy_count` additive و warning ثابت؛ `internal/trayui` یک
  `PoolAlert.Reason`، متن/ردیف هدر جدا، و تأیید دو مرحله‌ای فقط برای all-proxy با
  healthy=0؛ `cmd/routelatch` notice/confirm تعاملی cancelable (JSON/غیرتعاملی:
  notice و ادامه) و help همان قاعده را می‌گوید. هیچ mode/rule/selection/PolicyVersion/
  direct fallback در guardian یا تأیید تغییر نمی‌کند و متن‌ها مقصد ندارند (D21).
- **checkهای اجراشده:** `gofmt -l` روی فایل‌های تغییریافته خالی؛ `git diff
  --check` تمیز؛ overlay `go build ./...`/`go vet ./...`؛ `go test -count=1`
  روی `internal/control`/`internal/trayui`/`cmd/routelatch`/`internal/pool`/
  `internal/probes` و `internal/acceptance` (A13 recovery و A21 D70/D21)؛ full
  overlay `go test -count=1 ./...` (acceptance سبز)؛ `-race` روی بسته‌های
  تغییریافته.
- **آزمون‌نشده/محدودیت:** تأیید واقعی tray روی Plasma/KDE و رفتار host با منوی
  در حال refresh آزمون‌نشده؛ CLI فقط روی stdin تعاملی می‌پرسد، پس `--json` و
  scriptها فقط notice می‌گیرند و ادامه می‌دهند؛ light alert با pool بدون target
  ممکن است تا traffic واقعی یا target سالم نشود (همان صداقت D36/D57)؛ هیچ
  سلول real-exit/provider یا TUN در این task اجرا نشد.
- **انتشار (۲۰۲۶-۱۲-۰۸):** tag annotated `v1.26.0` (object
  `637ff1904ba9d74dc797c0470ffb71120fe6cfc3`) روی commit
  `c7be6e89e9482935e48179cc60b60abc7705068e`. CI main run `48054782760` سبز
  شد. اجرای اول CI تگ run `48056372838` فقط در flake شناخته‌شدهٔ D-Bus
  `TestSessionBusHandshakeHonoursDeadline/tray_registration` (۰٫۲۰s) شکست خورد و
  attempt ۲ همان run سبز شد. Release run `48056372646` و Release عمومی id
  `473687605` در `2026-12-08T12:16:22Z` با ۱۷ دارایی و بدون draft/prerelease
  منتشر شد؛ tarball amd64 (`23e1951a…`) و `.deb` (`3bcaf336…`) خط `SHA256SUMS`
  را پاس کردند و باینری استخراج‌شده `RouteLatch v1.26.0` روی `c7be6e8` را گزارش
  داد؛ D60 لازم نبود (هیچ اقدام دستی پس از نصب/ارتقا نیست).

### R28 — پاسخ‌گویی منوی tray در طول job (D56؛ انجام و منتشرشده با `v1.12.0`، ۲۰۲۶-۱۲-۰۱)

**وضعیت واحد: انجام، بازبینی دو دور و منتشر شد (۲۰۲۶-۱۲-۰۱).** commit
کد/تست/مستندات `b4862cb` روی `main`؛ CI main (run `46709726547`)، CI تگ (run
`46711978930`) و `Release` (run `46711978806`) سبز؛ تگ annotated `v1.12.0`
(object `0b308dfd…`) و Release عمومی id `465210133` با ۱۷ دارایی (بدون
draft/prerelease). **بازنگری ۲۰۲۶-۱۲-۰۲:** D56 با R36 به «یک job به‌ازای هر
دامنه» گسترش یافت؛ این بخش سابقهٔ تصمیم اولیه (slot تکی) را نگه می‌دارد.

- **درخواست کاربر (۲۰۲۶-۱۲-۰۱):** هنگام «Check all exits»/«Test all exits» کل منوی
  tray disable می‌شد و تغییر mode ممکن نبود؛ همین مشکل برای کارهای دیگر هم وجود
  داشت. خواسته: actionهای بی‌ارتباط در طول job فعال بمانند، نه فقط mode.
- **تصمیم و مرز:** D56 در `docs/requirements.md`؛ `contracts.md §۷.۳` (UDP/Env/
  Pool/Proposals/D33/بند jobها) و `§۶.۱` (نسخهٔ سیاست probe دستی) به‌روز شدند؛
  `README` (UDP، اجرای تک‌کلیکی، Check all exits) و `D33`/`D35` با ارجاع به D56
  بازنگری شدند. در آن نسخه یک job همچنان slot تکی داشت (R36 آن را به «یک job
  به‌ازای هر دامنه» گسترش داد)؛ jobهای انحصاری restart،
  quit+restore و TUN enable/disable همهٔ mutationها را می‌بندند.
- **کد:** `internal/trayui/action.go` جدول `jobDomain`/`actionDomain` و
  `exclusiveJob`؛ `controller.go` قاعدهٔ واحد `jobBlocksLocked` در
  `allowedLocked` و reason rows (TUN/UDP/Env)؛ `internal/probes/measure.go` probe
  دستی (trigger manual با exit pin) نسخهٔ سیاست را هنگام dial از سیاست جاری
  می‌گیرد تا تغییر mode در میانهٔ scan بقیهٔ probeهای همان صفحه را canceled نکند
  (fence همچنان exit حذف/unusable‌شده را رد می‌کند و dialی را که از commit
  مسیرعوض‌کننده عبور کند revalidate می‌کند؛ commit سازگار/audit-only می‌تواند
  dial را نگه دارد).
- **تست:** `internal/trayui/job_scope_test.go` (ماتریس دامنه/انحصار، click
  path، Stop-during-job و پوشش کامل دامنهٔ actionهای تغییردهنده)،
  `internal/control/pool_scan_policy_test.go` (fencedPool واقعی: تغییر mode در
  میانهٔ یک page، موفقیت هر دو egress probe و health)، به‌روزرسانی
  `controller_test.go`، `pool_menu_test.go`، `env_menu_test.go`،
  `trayui_test.go` و `udp_menu_test.go`، و `internal/probes/probes_test.go`
  (manual=current version، rotation=batch version).
- **checkهای اجراشده:** `gofmt -l` روی فایل‌های تغییرکرده خالی؛ `go build ./...`
  و `go vet ./...` با overlay پین‌شده سبز؛ `go test -count=1 ./...` سبز
  (acceptance ۱۴۰٫۱۹۲s؛ trayui ۱٫۶۴۹s، probes ۰٫۹۵۹s)؛ `go test -race` روی `internal/trayui`،
  `internal/probes` و `internal/control` سبز؛ `-count=5` روی همین سه پکیج سبز.
  تست جدید control با شرط قدیمی probe (`version == 0`) بازتولید و fail شد و با
  شرط جدید سبز است.
- **بازبینی مستقل (دور ۱):** verdict `Ready with findings`؛ دو یافتهٔ مهم
  (Stop listening می‌توانست job وابسته به probe را بی‌صدا abort کند و نتیجهٔ
  truncated «finished» گزارش می‌شد؛ متن Env در contract خلاف رفتار بود) و
  nitهای fence/opMu/تست end-to-end/کامل‌بودن دامنه. رفع شد: `probeJob` +
  `jobEndedByStop` + `interruptProbeJob`، پیام «Pool test stopped early»،
  اصلاح متن Env/fence/opMu، تست control با fencedPool واقعی و تست کامل‌بودن
  دامنهٔ actionها. **دور ۲: verdict `Ready with findings`؛ هیچ یافتهٔ Blocking یا
  Important نماند** و دو nit مستندات (جملهٔ fence در همین پلن و reconcile خط
  full-suite) پیش از commit اصلاح شدند؛ یک edge غیرمادی (صفحهٔ تماماً canceled
  ممکن است `Failed: canceled` بدهد نه `Interrupted`) ثبت شد.
- **انتشار (۲۰۲۶-۱۲-۰۱):** commit `b4862cb` روی هر دو remote push شد؛ CI
  main `46709726547` سبز؛ تگ annotated `v1.12.0` (object
  `0b308dfd8b92d3df6188bb7e04a63676f0b4167f`) روی `b4862cb`؛ CI تگ
  `46711978930` و `Release` `46711978806` سبز؛ Release عمومی id `465210133`
  با ۱۷ دارایی از جمله `SHA256SUMS`، بدون draft/prerelease. سند
  `release-readiness.md` بخش v1.12.0 را دارد.

### R29 — مدیریت healthy بدون سقف و بازبینی egress (D57؛ پیاده‌سازی/تست ۲۰۲۶-۱۲-۰۱؛ بازبینی مستقل دو دور، verdict نهایی `Ready`؛ منتشرشده با `v1.13.0`)

**وضعیت واحد: پیاده‌سازی، تست، مستندات و بازبینی مستقل کامل شد (دور ۱
`Ready with findings`، دور تأیید `Ready`) و با `v1.13.0` منتشر شد.** این batch رفتار سلامت و زمان‌بندی probe را تغییر می‌دهد (user-facing)
و طبق سیاست `AGENTS.md` نامزد یک minor (از `v1.12.0`) است، مشروط به گذراندن
دروازه‌های review/CI/ریلیز.

- **درخواست کاربر (۲۰۲۶-۱۲-۰۱):** سیاست pool باید همیشه تعداد خوبی healthy نگه دارد؛
  چرخهٔ دوره‌ای فقط «در دسترس بودن خود exit» را می‌سنجد و جایگزین‌ها دیر پیدا می‌شوند؛
  اگر healthy خالی شود باید سریع جایگزین پیدا شود؛ و سؤال «auto select از کجا انتخاب
  می‌شود، آیا از همان healthyها؟».
- **پاسخ سؤال:** بله. `internal/pool/select.go` فقط رکوردهای usable (healthy یا
  unknown و غیر cooling) را رتبه‌بندی می‌کند؛ healthy پیش از unknown، سپس EWMA
  صعودی و ترتیب کاربر، با hysteresis D16. پین دستی از رتبه‌بندی عبور می‌کند. کد
  انتخاب تغییر نکرد.
- **تصمیم کاربر:** D57 — هیچ سقفی برای healthy (هر چه هست بماند و اضافه شود)؛ بازبینی
  egress هر ۱۵ دقیقه؛ تنزل healthy→unknown پس از ۲ شکست غیرقابل‌انتساب؛ مسیر سریع
  promotion به‌جای انتظار برای sweep. حد «۳» فقط به‌عنوان پیشنهاد اولیه مطرح شد و با
  پاسخ «حدی نداشته باشد» کنار گذاشته شد.
- **کد:** `internal/contract/limits.go` (`HealthReverifyInterval=15m`،
  `HealthVerificationFailures=2`، `HealthUrgentBatch=4`)؛ `internal/contract/pool.go`
  (`last_egress_success_at`، `egress_check_failures`)؛ `internal/pool/health.go`
  (شمارنده/تنزل/ریست بدون cooling)؛ `internal/probes/engine.go` (با target صف
  egress-only برای healthy کهنه + همهٔ non-healthy، `Replenish` سریع، target چرخشی،
  backoff ۶۰s/۱۵m، skip cooling با cooldown فعال و لغو backoff ۱۵m وقتی healthy=0؛
  `Engine.Targets` برای مرز startup؛ بدون target همان transport)؛
  `internal/control/service.go` (ترتیب guardian → sweep → replenish و
  بودجه/timeout مسیر سریع)؛ `internal/control/guardian.go` (recovery با target
  egress-first با targetهای startup prober). `internal/probes/measure.go` یک
  لغو داخلی read را Canceled می‌کند (نه unconfirmed). فایل‌های
  ranking/selection دست‌نخورده‌اند.
- **رفتار نتیجه:** healthy سقف ندارد؛ sweep با target همهٔ کاندیدهای غیرhealthy را
  promote می‌کند و healthyهای قدیمی‌تر از ۱۵ دقیقه را بازبینی می‌کند؛ مسیر سریع هر
  ۳۰s تا ۴ egress probe اضافه می‌کند و هر exit را حداکثر هر ۶۰s (پس از ۲ شکست هر
  ۱۵m، مگر وقتی healthy صفر است) دوباره امتحان می‌کند؛ cooling با cooldown فعال را
  به sweep/نگهبان واگذار می‌کند؛ شکست غیرقابل‌انتساب (TLS/اولین بایت/EOF) cooling
  نمی‌سازد ولی healthy را پس از ۲ بار به unknown می‌برد؛ شکست قابل‌انتساب مثل قبل
  cooling است. بدون target هیچ promotion خودکار healthy وجود ندارد و healthy فقط از
  استفادهٔ واقعی می‌آید.
- **تست:** `internal/pool/pool_test.go`
  (`TestEgressVerificationDemotesAfterTwoFailedChecks`: آستانه، عدم cooling،
  usable ماندن، ریست با موفقیت، عدم تنزل با probe دستی، cooling قابل‌انتساب،
  transport بدون egress freshness؛ `TestAutomaticEgressCheckFailureClassification`:
  timeout/unconfirmed/local-outage/refused/DNS/internal/canceled)؛
  `internal/probes/probes_test.go`
  (`TestRotateSkipsFreshHealthyAndReverifiesStale`،
  `TestEmptySweepDoesNotConsumeTheInterval`،
  `TestReplenishAddsEveryNonHealthyExitWithoutACap` شامل ۶۰s/۱۵m backoff،
  `TestReplenishSkipsCoolingAndRecoversWhenHealthyEmpty`، به‌روزرسانی تست‌های
  rotation/target/sidecar)؛ `internal/probes/batch_test.go`
  (assert شدن Canceled برای read لغوشدهٔ egress)؛
  `internal/control/guardian_test.go`
  (`TestProbeLoopReplenishesThinHealthySetWithEgress`،
  `TestGuardianRecoveryWithTargetUsesEgressForPlainExit`،
  `TestGuardianRecoveryUsesProberTargetsNotLiveConfig`)؛ تست‌های قبلی rotation
  برای ترکیب egress-only بازنویسی شدند.
- **checkهای اجراشده:** `gofmt -l` تمیز؛ `go build ./...`؛ `go vet ./...`؛
  `go test -count=1 ./...` سبز (acceptance ۱۳۴٫۴۸۲s؛ probes ۱٫۰۳۸s؛ control
  ۳٫۱۱۷s)؛ `go test -count=1 -race ./internal/pool ./internal/probes
  ./internal/control` سبز؛ `-count=3` روی probes/control سبز. (Go 1.27.4،
  `GOTOOLCHAIN=local`، overlay پین‌شده.)
- **محدودیت‌های ثبت‌شده:** تازگی/بازبینی ۱۵دقیقه‌ای برای pool بزرگ‌تر از batch
  ۱۰۰تایی best-effort است و قدیمی‌ترین‌ها اول می‌آیند؛ قطعی target می‌تواند چند
  healthy را پس از دو بازبینی موقتاً به unknown ببرد (ترافیک همچنان usable است)؛
  افزایش تماس هر exit با targetهای پیش‌فرض D41 یک پیامد حریم خصوصی/هزینهٔ پذیرفته‌شده
  است؛ آزمون شبکهٔ واقعی انجام نشد.
- **بازبینی مستقل (دور ۱):** verdict `Ready with findings`؛ هیچ یافتهٔ Blocking
  نبود. دو یافتهٔ Important و سه nit:
  (۱) مسیر سریع cooling با cooldown فعال را هر ۶۰s دوباره probe می‌کرد و cooldown را
  تمدید می‌کرد — رفع: cooling فعال در `Replenish` skip می‌شود و به sweep/نگهبان
  می‌ماند؛ backoff ۱۵m پس از ۲ شکست فقط وقتی healthy>0 است و با healthy=0 تلاش ۶۰s
  ادامه دارد.
  (۲) نگهبان recovery از config زندهٔ targetها استفاده می‌کرد ولی prober فقط
  targetهای startup را می‌شناسد — رفع: `Engine.Targets` و استفادهٔ
  `guardianRecoveryBatch` از همان مجموعه؛ تست mismatch اضافه شد.
  nitها: read لغوشدهٔ egress به‌جای unconfirmed اکنون Canceled است (تست assert شد)؛
  کامنت/ماک کهنهٔ تست sidecar و کامنت‌های interleave اصلاح شدند. تست‌های classification
  و cooling/healthy=0 اضافه شدند. **دور تأیید همان reviewer: verdict `Ready`؛ هیچ
  یافتهٔ مادی باقی نماند.** nitهای باقی‌مانده (غیرمسدودکننده): نبود تست لغو TLS/
  transport (فقط plain egress اول‌بایت تست شده)، دقت کمتر جملهٔ README دربارهٔ
  استثنای cooling/healthy=0، و timeout پیش‌فرض ۵s مسیر سریع که در D57 انتخاب شده
  ولی کالیبره نشده است. checkهای reviewer: `gofmt`/`go vet` تمیز، full suite سبز
  (acceptance ۱۳۱٫۸۳۰s)، `-race` روی pool/probes/control و `-count=3` سبز.
- **انتشار (۲۰۲۶-۱۲-۰۱):** `main` با commitهای `0e42b8a` (پیاده‌سازی)، `1f18e67`
  (رفع یافته‌ها) و `5df19be` (ثبت verdict) روی هر دو remote push شد؛ CI `main`
  (run `46733884838`) سبز؛ تگ annotated `v1.13.0` (object
  `02c1bcd4fc028daf688fe87efdd27d1f04c7f56b`) روی `5df19be`؛ CI تگ
  (`46735072370`) و `Release` (`46735072126`) سبز؛ Release عمومی id `465383476`
  با ۱۷ دارایی، بدون draft/prerelease. بخش v1.13.0 در
  `docs/release-readiness.md` و فهرست ریلیزها در `docs/README.md` ثبت شد
  (commit مستنداتی بعدی، بدون تگ تازه).
- **قدم بعد:** ندارد؛ run IDها/فهرست ریلیز در همین سند، `docs/README.md` و
  `docs/release-readiness.md` ثبت شدند. R27 (D70؛ با `v1.26.0` منتشر شد) و R16-I-1 (DNS،
  design-only) همچنان باز هستند.

### R30 — full-cone مسیر direct UDP برای STUN/ICE (۲۰۲۶-۱۲-۰۲؛ درخواست کاربر: صدای جیتسی زیر TUN)

**وضعیت واحد: پیاده‌سازی، تست، رفع یافته‌ها، بازبینی مستقل (دور تأیید نهایی
`Ready`) و انتشار انجام شد؛ منتشرشده با `v1.13.1` (patch، ۲۰۲۶-۱۲-۰۲).**
گزارش کاربر: در جلسهٔ آنلاین Jitsi زیر TUN صدا نمی‌آمد (مشکوک به UDP/QUIC) و
سایت در rules نبود. پیکربندی بررسی‌شده: mode=`targeted`، rules فقط
domain/domain_suffix (بدون IP/CIDR)، `udp_mode=on-block`، helper نصب‌شده.
بنابراین هم TCP و هم UDP آن سایت در ماتریس targeted **direct** بودند؛ pool در این
شکایت دخالت نداشت و رفع باید روی مسیر direct باشد.

- **علت ریشه‌ای (source-inspected + runtime-verified):** `directUDPDialer` برای
  هر flow یک سوکت **connected** باز می‌کرد. NAT آن سوکت برای هر destination
  mapping جدا می‌دهد (endpoint-dependent/symmetric)؛ STUN پورت mapping مربوط به
  سرور STUN را گزارش می‌کرد و پاسخ peer (peer-reflexive، از source دیگری) توسط
  سوکت connected دور ریخته می‌شد. همین رفتار ICE را می‌شکست. این با الزام
  endpoint-independent mapping در RFC 8445/ICE سازگار نیست.
- **اصلاح:** `UDPDirectSession`/`UDPAssociationDialer` اختیاری؛
  `udpAssociation` حداکثر یک سوکت unconnected برای IPv4 و یکی برای IPv6 نگه
  می‌دارد و همهٔ flowهای direct با header IP غیرloopback همان association از آن
  استفاده می‌کنند. reader پاسخ را با source واقعی به client می‌فرستد (peer-
  reflexive هم)، فقط تا وقتی حداقل یک flow زندهٔ shared direct روی association
  باشد. domain header در SOCKS صریح و loopback همان مسیر connected قبلی را
  دارند. egress bind با `egress.Controller.Bind` در زمان ساخت سوکت اعمال می‌شود.
  مسیر pool تغییر نکرد (per-destination؛ full-cone سمت exit تضمین نمی‌شود).
- **تست/شاهد:** `internal/frontend/udp_shared_test.go` (یک session برای دو
  destination؛ reply از peer-reflexive؛ on-fallback admit و Send→shared؛ gate
  در برابر header یک flow pool؛ reader خطا سوکت مرده را دور می‌ریزد)،
  `internal/control/udp_direct_assoc_test.go` (سوکت production + source ناشناس +
  IPv6 loopback)، و subtest جدید
  `TestTunEngineUDPMatrix/on-block/direct-peer-reflexive` در container
  privileged/isolated: reply از `198.51.104.2:9996` (که app هرگز به آن
  نفرستاده) به app رسید. کنترل منفی: با برگرداندن موقت
  `directSessionFor` به مسیر قدیمی، همان subtest با timeout FAIL شد. کل ماتریس
  gated PASS (۱۰.۰۹s)؛ تست‌های frontend/control/egress و `-race` سبز.
- **بازبینی مستقل (دور ۱):** verdict `Ready with findings`، بدون یافتهٔ Blocking.
  Important 1: lookup هدر قبل از gate، یک flow زندهٔ pool یا flow
  هنوز-admit‌نشده را «known» می‌گرفت و می‌توانست پاسخ shared را پس از بسته‌شدن
  آخرین flow shared تحویل دهد؛ رفع: فقط `udpRouteDirectShared` زنده معتبر است،
  وگرنه gate یک flow زندهٔ shared لازم دارد (تست
  `TestUDPSharedGateNotBypassedByPoolHeader`). Important 2: مسیر
  on-fallback→shared و gate فاقد تست بود؛ رفع: `TestUDPOnFallbackUsesSharedSession`
  (شکست admit)، `TestUDPOnFallbackSendFailureMigratesToSharedSession` (شکست
  Send→migrateDirect) و تست gate. nit 3: جملهٔ «full-cone تضمین نمی‌شود» با
  مسیر direct جدید
  متناقض بود؛ به «فقط مسیر pool» محدود شد (code comment و contract). nit 5:
  reader خطاخورده slot را پاک نمی‌کرد؛ `dropDirectSession` اضافه و با
  `TestUDPSharedReaderExitReopensSession` پوشش داده شد. nit 4 (سوکت shared
  ساخته‌شده قبل از TUN تا بسته‌شدن association rebind نمی‌شود) به‌عنوان محدودیت
  مستند شد (همان semantics already-dialed sockets؛ بدون bypass/loop). IPv6
  production session با `TestDirectUDPAssociationIPv6` پوشش داده شد. **دور
  تأیید نهایی همان بازبین: verdict `Ready`؛ همهٔ پنج یافته resolved؛ بدون ریسک
  مادی تازه.** تست Send→migrate با overlay موقت (غیرفعال‌کردن `migrateDirect` یا
  حذف `fl.ds = session`) FAIL می‌شود، پس مسیر migration را واقعاً می‌گیرد.
- **محدودیت/پیامد:** سوکت shared یک mapping per-association است، پس هر پاسخ
  اینترنتی به آن پورت (full-cone) به app می‌رسد؛ این همان رفتار NAT معمول و
  لازمهٔ ICE است، ولی سطح تماس UDP را نسبت به connected بیشتر می‌کند. تحویل
  پاسخ فقط وقتی است که source به یک flow زندهٔ shared direct تعلق داشته باشد
  یا association حداقل یک flow زندهٔ shared direct داشته باشد؛ header یک flow
  pool یا flow هنوز-admit‌نشده این gate را دور نمی‌زند (D13). reader خطا خورده
  slot را پاک می‌کند تا flow بعدی سوکت مرده را استفاده نکند. سوکت shared که پیش
  از TUN ساخته شده تا بسته‌شدن association دوباره bind نمی‌شود (همان semantics
  already-dialed sockets)؛ policy bypass/loop ندارد ولی flowهای بعدی همان
  association تا آن زمان یک hop اضافه دارند. مسیر pool و exitهای غیرfull-cone
  همچنان می‌توانند ICE را نشکنند؛ `udp_mode=off` یا direct (targeted) مسیر
  full-cone است.
- **انتشار (۲۰۲۶-۱۲-۰۲):** commit `6c03aad` روی هر دو remote push شد؛ CI
  `main` (run `46754536815`) سبز؛ تگ annotated `v1.13.1` (object
  `8e2f1e1a9ae12480edc1d92afbe7d1928b6ae586`) روی `6c03aad`؛ CI تگ
  (`46755634505`) و `Release` (`46755634283`) سبز؛ Release عمومی id `465516181`
  با ۱۷ دارایی (شامل `SHA256SUMS`)، بدون draft/prerelease. بخش v1.13.1 در
  `docs/release-readiness.md` و فهرست ریلیزها در `docs/README.md` ثبت شد
  (commit مستنداتی بعدی، بدون تگ تازه).
- **قدم بعد:** ندارد؛ بررسی صدا در جلسهٔ واقعی کاربر (خارج از محیط CI) باقی
  است.

### R31 — پشتیبانی REALITY (۲۰۲۶-۱۲-۰۲؛ درخواست/تصمیم کاربر همان روز؛ انجام شد؛ بازبینی مستقل دو دور `Ready`)

**وضعیت واحد: پیاده‌سازی، تست، و بازبینی مستقل دو دور (`Ready`) انجام شد.**
این task یک تصمیم تازهٔ کاربر است: REALITY از مجموعهٔ
«خارج از v1» بیرون آمد، ولی ECH، mKCP، HTTPUpgrade، mux/XUDP و XHTTP روی
h3/QUIC همچنان خارج‌اند. Shadowsocks و VMess در این batch نیستند.

- **دامنه:** outboundهای core-backed VLESS/Trojan؛ transportهای `raw`، `gRPC` و
  `XHTTP` (همان سه‌تایی که هستهٔ pin‌شده برای REALITY می‌پذیرد). فیلدهای
  `pbk`/`sid`/`spx` و `fp`/`sni` از لینک و پروفایل v2rayN به
  `Record.PublicKey`/`ShortID`/`SpiderX`/`Fingerprint`/`SNI` نگاشت می‌شوند.
- **دروازه‌های حذف‌شده:** `imports/record.go` و `imports/link.go` دیگر
  `reality_not_verified` نمی‌سازند؛ `engine/config.go` دیگر «REALITY is outside
  v1» نمی‌دهد؛ `pool/view.go` و `probes/measure.go` دیگر REALITY را
  غیرقابل‌dial/غیرقابل‌probe نمی‌دانند. reason کهنه از `imports/sanitize.go`
  حذف شد.
- **اعتبارسنجی/امنیت:** pbk باید base64url بدون padding و ۳۲ بایت باشد؛ sid
  حداکثر ۱۶ کاراکتر hex و می‌تواند خالی باشد؛ `spx` اگر بیاید باید با `/` شروع
  شود (پیش‌فرض core همان `/` است)؛ fp باید از جدول uTLS همان هستهٔ pin‌شده باشد
  و `unsafe`/`hellogolang` رد می‌شوند. REALITY با pin/verify، `allowInsecure`،
  ALPN صریح یا transport `ws`/alias `tls` پذیرفته نمی‌شود؛ هیچ fallback به
  plaintext/TLS وجود ندارد. `allowInsecure` همان quarantine قبلی را نگه می‌دارد.
- **هویت:** `DedupeKey` حالا `public_key`، `short_id` (lowercase) و `spider_x`
  را شامل می‌شود؛ چون برای رکوردهای غیر-REALITY خالی‌اند، کلید آن‌ها تغییر
  نمی‌کند. دو exit با pbk/sid/spx متفاوت جدا می‌مانند.
- **engine/سلامت:** خروجی `streamSettings.realitySettings` با
  `serverName`/`fingerprint`/`publicKey`/`shortId`/`spiderX` و
  `security: "reality"` ساخته می‌شود؛ مسیر pool همان `ProofAccepted` هسته را
  دارد و transport probe فقط endpoint TCP را می‌سنجد (بدون ادعای handshake
  REALITY). هیچ gate handshake/teardown تضعیف نشد.
- **تست/شاهد:** `internal/imports` برای پذیرش دقیق فیلدها و همهٔ حالت‌های منفی؛
  `internal/engine/config_flow_test.go` برای بلوک `realitySettings` و پذیرش
  هستهٔ pin‌شده روی `raw`/`gRPC`/`XHTTP`؛ `internal/pool`/`internal/probes` برای
  dialable/probeable؛ و cell محلی جدید `TestRealityPeer` در `internal/acceptance`
  با سرور REALITY loopback (X25519، cover TLS محلی) که CONNECT را دقیقاً یک‌بار
  به مقصد می‌رساند و با pbk غلط هیچ داده‌ای به مقصد نمی‌فرستد.
- **checkهای اجراشده:** `gofmt -l internal cmd` تمیز؛ `go vet ./...` با overlay
  تمیز؛
  `GOTOOLCHAIN=local go test -modfile=.build/xray-core/overlay.mod
  -mod=readonly -overlay=.build/xray-core/overlay.json -count=1 ./...` سبز
  (acceptance ~۱۲۸٫۴s)؛ `go test -count=1 -v ./internal/acceptance/` با overlay
  سبز (~۱۲۸٫۹s؛ شامل `TestRealityPeer`)؛ `-race` روی imports/engine/pool/probes
  سبز. اجرای بدون overlay فقط به‌خاطر patchهای TUN (پیش از این تغییر) build
  نمی‌شود.
- **محدودیت/پیامد:** رکورد قدیمی که پیش از این تغییر با status/reason کهنهٔ
  `unsupported`/`reality_not_verified` ذخیره شده، تا refresh بعدی همان وضعیت را
  نگه می‌دارد (state بازنویسی نمی‌شود)؛ refresh آن را با قواعد جدید دوباره
  می‌سازد. PBK/SID/SPX جزئی از هویت‌اند، پس تغییر آن‌ها رکورد تازه می‌سازد.
  REALITY روی `gRPC`/`XHTTP` فقط در سطح بارگذاری config هستهٔ pin‌شده تأیید شده
  است؛ cell runtime فقط `raw` را پوشش می‌دهد. خروجی عمومی/provider واقعی REALITY
  (مثل هر خروجی عمومی دیگر) در این task آزموده نشد.
- **بازبینی مستقل (دور ۱):** verdict `Ready with findings`، بدون یافتهٔ
  Blocking. Important 1: کلید غلط در تست منفی می‌توانست با احتمال ۱/۶۴ همان کلید
  درست باشد و تست را red کند؛ رفع: decode/flip/re-encode با assert تفاوت.
  Important 2: یک پروفایل v2rayN از نوع SOCKS5 با `streamSecurity=reality`
  `unknown`/usable وارد می‌شد و engine بعداً quarantine می‌کرد؛ رفع: دروازهٔ
  protocol (فقط VLESS/Trojan) در import. nit 3: فیلدهای REALITY روی پروفایل
  غیر-REALITY وارد DedupeKey می‌شدند؛ رفع: projection فقط وقتی امنیت REALITY است
  (کلید رکوردهای موجود تغییر نمی‌کند). nit 4: فهرست §۵.۱ قرارداد کهنه بود و
  spiderX خالی با `/` یکسان هش نمی‌شد؛ رفع: فهرست به‌روز و default `/` در hash.
  **دور تأیید همان بازبین: verdict `Ready`، بدون یافتهٔ باقی‌مانده.** پیشنهاد
  غیرمسدودکنندهٔ همان دور (pin کردن gRPC/XHTTP REALITY در config) با یک تست
  engine جدا اعمال و در دور سوم کوتاه `Ready` تأیید شد.
- **انتشار:** این batch رفتار کاربر را تغییر می‌دهد، پس طبق معنای نسخه در
  `AGENTS.md` یک **minor** از `v1.13.1` به `v1.14.0` است و همراه R32 منتشر شد.
  CI `main` (`fd8057a`، run `46825783753`)، CI تگ (`46826464029`) و `Release`
  (`46826464037`) سبز بودند؛ Release عمومی id `465916898` با ۱۷ دارایی شامل
  `SHA256SUMS`، بدون draft/prerelease. جزئیات در `docs/release-readiness.md`.

### R32 — پشتیبانی Shadowsocks و VMess (۲۰۲۶-۱۲-۰۲؛ درخواست/تصمیم کاربر همان روز؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready`)

**وضعیت واحد: انجام شد.** این task یک تصمیم تازهٔ کاربر است: Shadowsocks و
VMess از مجموعهٔ unsupported بیرون می‌آیند و روی همان مسیر core-backed
(`prepareExit` → `buildOutbound`) dial می‌شوند؛ هیچ sidecar یا plugin runtime
اضافه نمی‌شود. ECH، mKCP، HTTPUpgrade و mux/XUDP همچنان خارج‌اند.

- **دامنهٔ import:** `ss://` در شکل SIP002 با userinfo base64 (standard/URL-safe،
  با/بدون padding)، شکل SS2022 با userinfo سادهٔ `method:password` و شکل legacy
  کاملاً base64؛ `vmess://` به‌صورت base64 JSON سبک v2rayN؛ و v2rayN type
  `1=VMess`/`3=Shadowsocks` هم در profile و هم در outbound object. فهرست
  base64 و فایل متنی همان مسیر خط‌به‌خط موجود را استفاده می‌کنند. هر فیلد
  untrusted است و فقط allow-list به record typed می‌رسد.
- **فیلدهای typed/هویت:** `Record.ShadowsocksMethod` و `Record.VMessSecurity`
  اضافه می‌شوند؛ SS password در `Credentials.Password` و VMess UUID در
  `Credentials.UserID` می‌ماند. `DedupeKey` این دو فیلد را فقط برای همان پروتکل
  شامل می‌شود، پس کلید رکوردهای موجود تغییر نمی‌کند و دو SS با method متفاوت یا
  دو VMess با cipher/credential متفاوت جدا می‌مانند. method/cipher به شکل
  canonical (lowercase و aliasهای همان هسته) ذخیره می‌شوند.
- **مرزهای رد (تصمیم، نه جاماندگی):** VMess فقط `alterId = 0`؛ مقدار غیرصفر یا
  نامعتبر با `vmess_alter_id_unsupported` رد می‌شود و هیچ‌گاه با نادیده‌گرفتن
  `aid` import نمی‌شود، چون هستهٔ pin‌شده فیلد `alterId` ندارد. cipherهای
  پذیرفته‌شده دقیقاً `auto`، `aes-128-gcm` و `chacha20-poly1305` هستند (همان
  سه‌تایی `VMessAccount.Build`)؛ `none`/`zero`/ناشناخته با
  `vmess_security_unsupported` رد می‌شوند و به AUTO تبدیل نمی‌شوند. Shadowsocks
  فقط methodهای `cipherFromString` (aes-128/256-gcm، chacha20-poly1305،
  xchacha20-poly1305 و aliasهای underscore) و SS2022
  (`2022-blake3-aes-128-gcm`، `2022-blake3-aes-256-gcm`،
  `2022-blake3-chacha20-poly1305`) را می‌پذیرد؛ ناشناخته
  `shadowsocks_method_unsupported` است. هر plugin (از جمله `obfs-local`،
  `v2ray-plugin` و `shadow-tls`) با `shadowsocks_plugin_unsupported` رد می‌شود.
  شکل کلید SS2022 هم دقیقاً مثل `ParseKey`/`ParsePSKList` هسته بررسی می‌شود
  (base64 استاندارد یا raw با طول ۱۶/۳۲ و تک‌key بودن chacha) و نقض آن
  `shadowsocks_key_invalid` است؛ این بررسی در import و engine لازم است چون هسته
  آن را در ساخت handler اعمال می‌کند و یک رکورد بد نباید Start را بشکند.
  base64 خراب `invalid_json` و فیلدهای اجباری غایب reasonهای موجود
  (`invalid_server`/`invalid_port`/`missing_or_invalid_credential`/`missing_credential`) می‌گیرند.
- **سطح transport:** SS فقط `raw`/`none` و بدون plugin/stream option؛ VMess روی
  `raw`/`ws`/`gRPC` با security `none` یا `tls` (بدون REALITY، XHTTP، flow یا
  header obfuscation). TLS ناامن همان قرنطینهٔ D18 را دارد و `pin`/`verify` برای
  VMess TLS حفظ می‌شوند؛ SS/VMess بدون TLS
  مجازند چون رمزنگاری/auth در خود پروتکل است و قاعدهٔ «VLESS/Trojan plaintext به
  exit عمومی» شامل آن‌ها نمی‌شود؛ هیچ fallback به پروتکل دیگر وجود ندارد.
- **engine/سلامت:** outboundهای `shadowsocks` (`servers[0]` با method/password)
  و `vmess` (`vnext[0].users[0]` با id/security و بدون `alterId`) از فیلدهای
  typed ساخته می‌شوند؛ config نهایی همان دو root key `log`/`outbounds` را دارد.
  خطای build همان per-record quarantine موجود (`engine_record_rejected`) است.
  مسیر pool همان `ProofAccepted` هسته را دارد و probe انتقالی endpoint TCP را
  می‌سنجد (SS/VMess روی TCP هستند). UDP این دو پروتکل در این batch باز نمی‌شود.
- **تست/شاهد:** جدول‌های inline در `internal/imports` برای هر شکل لینک مثبت و
  negative برای `alterId`، cipher `none`، method ناشناخته، plugin (شامل کلید
  percent-encoded)، کلید SS2022، query غیر-plugin، base64 خراب و فیلد غایب؛
  هویت/dedupe و pin/verify VMess؛ `internal/engine/config_flow_test.go` برای
  بارگذاری config و `core.New` با کلید معتبر SS2022 و رد کلید بد؛
  `TestBadSS2022RecordDoesNotAbortStart` برای تضمین per-record quarantine؛ و
  `TestShadowsocksVMessPeers` به‌عنوان cell پذیرش loopback واقعی برای هر دو
  پروتکل (۱ درخواست مقصد و بدنهٔ درست).
- **checkهای اجراشده:** `gofmt -l internal cmd` تمیز؛
  `GOTOOLCHAIN=local go vet -modfile=.build/xray-core/overlay.mod -mod=readonly
  -overlay=.build/xray-core/overlay.json ./internal/...` تمیز؛
  `GOTOOLCHAIN=local go test -modfile=.build/xray-core/overlay.mod -mod=readonly
  -overlay=.build/xray-core/overlay.json -count=1 ./...` سبز (acceptance
  ۱۳۰٫۴۶۸s)؛ acceptance آفلاین جدا با همان overlay سبز (۱۳۰٫۰۸۸s)؛
  `-race` روی `./internal/imports ./internal/engine ./internal/pool
  ./internal/probes` سبز. `-race`/suite با overlay اجرا شد چون `./...` بدون
  overlay به‌خاطر patchهای TUN پیش از این تغییر build نمی‌شود. آزمون گیت‌شدهٔ
  شبکهٔ واقعی اجرا نشد.
- **بازبینی مستقل:** دور اول `Not ready` با دو یافته: (B1) کلید SS2022 در
  import/engine اعتبارسنجی نمی‌شد و core آن را در ساخت handler (پس از config
  load) اعمال می‌کند، پس یک رکورد بد می‌توانست Start را بشکند؛ (I1) `vmess://`
  فیلدهای `pinSHA256`/`verifyPeerCertByName` را حذف می‌کرد و pin را از دست
  می‌داد. رفع در `38c6259`: بررسی exact `ParseKey`/`ParsePSKList`، حفظ/اعتبارسنجی
  pin/verify و مسیر D18، برچسب protocol در ردهای زودهنگام SS، رد پارامترهای
  query غیر-plugin، و محدودکردن `shadowsocks_method` به پروفایل SS. دور تأیید
  همان بازبین `Ready with findings` داد: B1/I1 با core واقعی و Start تأیید شدند
  و تنها یک nit (کلید percent-encoded `plugin` که `invalid_json` می‌داد) ماند که
  رفع و با تست پوشش داده شد.
- **محدودیت/پیامد:** SS2022 فقط تا config load، `core.New` و Start اثبات شده
  است؛ handshake/dial واقعی SS2022 آزمون نشده (cell پذیرش از AEAD استفاده
  می‌کند). VMess فقط `raw`/`ws`/`gRPC`؛ SS2022 multi-key برای AES پذیرفته و
  برای chacha رد می‌شود. رکورد قدیمی با verdict کهنهٔ `unsupported` تا refresh
  همان status را نگه می‌دارد. `outline=1`/`group=` روی `ss://` هم اکنون
  `shadowsocks_setting_unsupported` می‌گیرند (تغییر سازگاری عمدی). state schema
  bump نمی‌خواهد چون دو فیلد additive هستند.
- **انتشار:** همراه R31 با `v1.14.0` (minor) منتشر شد؛ CI `main`
  (`fd8057a`، run `46825783753`)، CI تگ (`46826464029`) و `Release`
  (`46826464037`) سبز بودند و Release عمومی id `465916898` با ۱۷ دارایی شامل
  `SHA256SUMS` ساخته شد. جزئیات در `docs/release-readiness.md`.

### R34 — نادیده‌گرفتن `host` بی‌اثر در VMess روی `raw` (۲۰۲۶-۱۲-۰۲؛ درخواست کاربر همان روز؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready with findings` با یک nit متنی که رفع شد)

**وضعیت واحد: انجام شد.** یک نود واقعی pool با `net=tcp` (raw)، header type
`none`، `security=tls` و `host` غیرخالی با `transport_unsupported` رد می‌شد، چون
`internal/imports/record.go` برای VMess هر transport غیر-`ws` را با `host`/`path`
غیرخالی رد می‌کند (سیاست D58: «رد، نه حذف فیلد نامرتبط»). این task فقط همان یک ترکیب
را باز می‌کند و هیچ transport/header تازه‌ای اضافه نمی‌کند.

- **شاهد هستهٔ pin‌شده (source-inspected):** builder خروجی VMess فقط
  `id`/`security`/`experiments` را مصرف می‌کند
  (`.build/xray-core/v1.260327.1-0.20261109052709-676eaf66f8f0/infra/conf/vmess.go:18-44,123-184`)
  و header تنظیمات TCP فقط وقتی header config وجود دارد نصب می‌شود
  (`infra/conf/transport_method.go:39-43,45-114,214-238,247-263`). با header `none`
  هیچ‌گاه `host` خوانده نمی‌شود؛ `host` فقط برای header `http` معنا دارد که import
  از قبل با `vmess_header_unsupported` رد می‌کند (`internal/imports/ss_vmess.go:216-218`
  و `internal/imports/v2rayn.go:257-263`).
- **رفتار:** `validateNode` برای VMess روی `raw` مقدار `host` را می‌پذیرد و
  `buildRecord` آن را فقط برای رکورد تأییدشده (`RecordUnknown`) پس از validate و
  پیش از محاسبهٔ `DedupeKey` پاک می‌کند؛ پس رکورد ذخیره‌شده `Host` خالی دارد،
  `DedupeKey`/`ID` همان نود بدون host است و engine (که برای `raw` هیچ hostی در
  `streamSettings` نمی‌سازد) آن را می‌پذیرد. رکوردهای ردشده فیلد اصلی خود را نگه
  می‌دارند تا شاهد کانفیگ از دست نرود. `ws` همچنان host/path را ذخیره می‌کند؛ `path`
  روی `raw`، `gRPC` + host و هر header غیر-`none` همان رد قبلی را دارند. در این بررسی
  تأیید شد که VLESS/Trojan روی `raw` از قبل `host` را می‌پذیرند (بدون تغییر در این
  batch) و فقط Shadowsocks/SOCKS5/hysteria2 `host` را رد می‌کنند؛ بنابراین ادعای قبلی
  «همهٔ پروتکل‌های دیگر host را رد می‌کنند» درست نبود و اصلاح شد. برای اینکه شرط
  «header `none`» در شکل nested هم واقعاً بررسی شود،
  `applyStreamSettings` برای VMess حالا `streamSettings.tcpSettings.header.type`
  غیر-`none` را با همان `vmess_header_unsupported` رد می‌کند (این یک tightening
  VMess-only است که یک silent drop قبلی در outbound شکل nested را هم می‌بندد). host
  بدشکل روی `raw` اکنون با `invalid_host_header` رد می‌شود، نه `transport_unsupported`؛
  رکورد همچنان رد است و شاهد host حفظ می‌شود. این حذف بی‌صدا نیست: فیلد در این ترکیب
  هیچ رفتاری ندارد و مبنای هسته در بالا ثبت شده است.
- **تست‌ها:** `TestVMessLinkForms` (positive `vmess://` raw/tcp + header `none` +
  host، و برابری `DedupeKey`/`ID` با همان لینک بدون host)،
  `TestV2rayNVMessRawHostIsInert` (profile v2rayN)، و negativeهای
  `raw path`، `grpc host`، header obfuscation/profile header/nested header
  (profile و outbound)، و `profile ss host` برای نشان‌دادن اینکه استثنا به VMess
  محدود است؛ در `internal/engine` نیز stream خروجی `raw` بدون wsSettings بررسی و
  رکورد raw+host به‌عنوان defense-in-depth رد می‌شود.
- **checkهای اجراشده (revision کاری روی `52eeb53`):** `gofmt -l internal cmd`
  تمیز؛ `GOTOOLCHAIN=local go vet -modfile=.build/xray-core/overlay.mod
  -mod=readonly -overlay=.build/xray-core/overlay.json ./...` تمیز؛ same overlay
  `-count=1 ./...` سبز (acceptance ۱۲۸٫۲۴۷s؛ یک اجرای قبلی در
  `TestTrayTerminalStartsDetachedWithoutPipes` با خطای cleanup موقت
  `RemoveAll ... bad file descriptor` شکست خورد و همان تست و کل پکیج app و
  full suite دوباره سبز شدند)؛ `-race` روی imports/engine سبز.
  `pool add` CLI آفلاین قابل اجرا نیست (management socket می‌خواهد) و اجرا نشد؛
  هیچ سرویس/daemon/پورت زنده‌ای در این task بالا نیامد.
- **محدودیت/پیامد:** هیچ نود واقعی، daemon، سرویس یا pool زنده در این task اجرا
  نشد؛ شاهد هسته source-inspected است، نه runtime-tested. VLESS/Trojan روی `raw`
  با host رفتار قبلی خود را دارند (این task آن‌ها را تغییر نمی‌دهد)؛ در بررسی این
  batch دیده شد که برخلاف فرض اولیه، آن‌ها host را در import رد نمی‌کنند و فقط در
  engine بی‌اثر می‌مانند، ولی host هنوز در `DedupeKey` آن‌ها می‌ماند — همان کلاس
  «host بی‌اثر هویت را fork می‌کند» برای آن‌ها باز است و این batch عمداً آن را
  تغییر نمی‌دهد. نود VMess تازه‌پذیرفته‌شده ID/DedupeKey متفاوت از رکورد
  `unsupported` قبلی دارد؛ رکورد قدیمی فقط وقتی جایگزین می‌شود که همهٔ منابعی که آن
  را دارند (فایل، v2rayn یا manual) refresh شوند یا خود رکورد/منبع حذف شود.
- **بازبینی مستقل:** دور ۱ `Ready with findings` با یک یافتهٔ مهم (شکل nested
  `tcpSettings.header.type=http` همراه با `requestHost` تخت پس از این استثنا
  پذیرفته می‌شد و header مؤثر را بی‌صدا drop می‌کرد؛ با رد VMess-only همان header در
  `applyStreamSettings` و دو تست profile/outbound رفع شد) و سه nit (تست dedupe
  ممکن بود vacuous شود، نبود تست مرز VMess-only، و متن «تنها تفاوت» در قرارداد)؛
  دور ۲ `Ready with findings` با دو nit مستندات؛ دور ۳ `Ready with findings` با
  یک nit باقی‌مانده در متن «همهٔ منابع» که رفع شد. بازبین full suite/acceptance و
  `-race` را دوباره اجرا نکرد و شاهد هسته source-inspected ماند.
- **انتشار و نصب (۲۰۲۶-۱۲-۰۲):** commitهای `52eeb53`، `a9c16ee`، `f38e02d`،
  `23ad61f` و `e344f0e` روی `main` و هر دو remote هستند؛ CI برای `e344f0e` سبز شد
  (run `46860745736`) و تگ annotated `v1.15.0` با release منتشر شد (run
  `46861758988`، ۱۷ asset). checksum باینری منتشرشده با build محلی از همان تگ برابر
  بود و با مجوز صریح کاربر روی این ماشین نصب و سرویس restart شد. نتیجهٔ refresh و
  شاهد egress در `docs/release-readiness.md` ثبت شده است.

### R33 — بازیابی منبع فایل خراب (۲۰۲۶-۱۲-۰۲؛ درخواست/مجوز کاربر همان روز؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready`)

**وضعیت واحد: انجام شد.** منبع `file`/`v2rayn` که فایلش حذف/جابه‌جا شده بود برای
همیشه شکست می‌خورد و رکوردهای قدیمی‌اش بدون راه خروج در pool می‌ماندند. این task
فقط مسیر بازیابی را اضافه کرد؛ سیاست refresh شکست‌خورده (حفظ آخرین دادهٔ سالم،
§۵.۷ قرارداد) عوض نشد.

- **`pool sources`:** فهرست read-only از state ذخیره‌شده با
  `id/kind/label/ok/records/refreshed_at/error/last_error_at`؛ `records` از
  رکوردهای واقعی مشتق می‌شود، `origin` هرگز در نما نیست و label/error با
  `SanitizeTerminal` امن می‌شوند. refresh همه‌منبعیِ شکست‌خورده اکنون state
  ذخیره‌شده (LastError) را هم publish می‌کند تا همین فرمان بلافاصله منبع خراب را
  نشان دهد.
- **`pool repoint <source-id> <path>`:** فقط `file`/`v2rayn`؛ فایل جدید با همان
  `ReadFileSource`/`ImportWithAudit`/`BuildCheck` یک refresh اعتبارسنجی می‌شود و
  مسیر با `filepath.Abs` ذخیره می‌شود. `ID`، `Order`، `AddedAt`، رکوردها،
  `SourceIDs` و `ExitHealth` حفظ و `LastError` پاک می‌شود؛ repoint خودش import
  نمی‌کند و refresh بعدی داده را می‌آورد. منبع دیگرِ هم‌kind با همان origin با
  `state_locked`/exit `6` رد می‌شود. چون ID دستگیرهٔ پایدار است، استثنای عمدی
  نسبت به فرمول مشتق‌شدهٔ §۵.۱ است؛ `sourceIDForImport` برای جلوگیری از تصاحب
  منبع repoint‌شده هنگام import دوبارهٔ origin قدیمی یک ID جایگزین deterministic
  می‌سازد و origin فعلی همان ID را نگه می‌دارد.
- **`pool remove-source <source-id> [--purge-records]`:** preview و حذف در یک
  `Store.Mutate` انجام می‌شوند تا refresh هم‌زمان نتواند بین شمارش و حذف رکورد را
  عوض کند. بدون فلگ، اگر رکورد orphan باشد refusal با تعداد و نام
  `--purge-records` (detail: `source_id`/`records`، exit `6`) برمی‌گردد؛ با فلگ
  منبع و رکوردهای بی‌منبع حذف، health هرس، `PolicyVersion` در صورت تغییر
  dialable بالا می‌رود و exitهای حذف‌شده از engine برداشته و با `CloseExitGone`
  بسته می‌شوند. منبعی که همهٔ رکوردهایش shared است بدون فلگ حذف می‌شود.
- **refresh هم‌زمان:** `Refresher.Refresh` حالا `Origin`/`Kind` زمان prepare را در
  mutation دوباره بررسی می‌کند؛ اگر repoint منبع را جابه‌جا کرده باشد نتیجهٔ کهنه
  دور ریخته می‌شود (`ok=false`، پیام discard) و خطا/رکورد مسیر قدیمی روی منبع
  repoint‌شده نوشته نمی‌شود.
- **سطح CLI/کنترل:** opهای `pool.sources`/`pool.repoint`/`pool.remove-source` در
  `protocol.go`/`service.go`، بودجهٔ ۶۰s برای repoint، گرامر flat در
  `pool <verb>`، `--json` با شکل‌های همسایه و خروجی انسانی جدول/پیام امن؛
  `--purge-records` قبل یا بعد از source id پذیرفته می‌شود. help، README و
  `contracts.md §۵.۱/۵.۲/۵.۷/۷.۱` به‌روزرسانی شدند؛ مسیر/URL/credential چاپ
  نمی‌شود.
- **تست‌ها:** `internal/pool` برای preview حذف منبع و repoint خالص (هویت/رکورد/
  سلامت/version)؛ `internal/control` برای repoint موفق + refresh بعدی، فایل
  غایب/دایرکتوری/خالی/بدنام، منبع غیرفایل، ID ناشناخته، v2rayn، مسیر نسبی
  (ذخیرهٔ absolute)، refusal origin تکراری، discard refresh هم‌زمان، remove-source
  با refusal/با فلگ/shared/ID ناشناخته و sanitize برچسب/خطای ذخیره‌شده؛
  `cmd/routelatch` برای مسیر کامل CLI (import → break → sources → repoint →
  refusal → refresh → purge) و امن‌بودن خروجی انسانی.
- **checkهای اجراشده (revision کاری روی `79b04d9`):** `gofmt -l internal cmd`
  تمیز؛ `GOTOOLCHAIN=local go vet -modfile=.build/xray-core/overlay.mod
  -mod=readonly -overlay=.build/xray-core/overlay.json ./...` تمیز؛ same overlay
  `-count=1 ./...` سبز (acceptance ۱۳۳٫۴۵۹s)؛ `-race` روی
  pool/imports/control/cmd-routelatch سبز؛ `help pool` و
  `help pool remove-source` دستی بررسی شدند. Go 1.27.4 با `GOTOOLCHAIN=local`.
- **بازبینی مستقل:** دور ۱ `Ready with findings` (N1–N6: کامنت SourceID،
  origin تکراری، پنجرهٔ refresh هم‌زمان، مسیر نسبی، کامنت status، شکاف تست)؛
  رفع‌ها و دور ۲ `Ready with findings` (تست sanitize به‌خاطر snapshot منتشرنشده
  vacuous بود)؛ رفع تست/متن و دور ۳ `Ready`. بازبین مستقل full suite/acceptance و
  `-race` را دوباره اجرا نکرد (گزارش نویسنده پذیرفته شد) و بستن اتصال زنده/
  `engine.RemoveExit` برای `--purge-records` فقط source-inspected است.
- **محدودیت/پیامد:** حذف از engine و `CloseExitGone` برای `--purge-records` در
  unit runtime-verified نیست (state/health/records تست شده‌اند)؛ هیچ daemon واقعی،
  binary، سرویس یا اتصال زنده در این task اجرا نشد. push/tag/release در این واحد
  انجام نشد؛ commit `52eeb53` محلی است.
- **انتشار و نصب (۲۰۲۶-۱۲-۰۲):** commitهای `52eeb53`، `a9c16ee`، `f38e02d`،
  `23ad61f` و `e344f0e` روی `main` هستند؛ CI سبز، تگ/انتشار `v1.15.0` و نصب/restart
  با مجوز صریح کاربر انجام شد (جزئیات در `docs/release-readiness.md`). در refresh
  پس از نصب، این دو منبع همان خطای فایل غایب را گزارش کردند و دادهٔ سالم قبلی حفظ شد.

### R38 — گسترش env proxy به Git/npm/pip و پکیج‌منیجرهای سیستمی (D62؛ ۲۰۲۶-۱۲-۰۳؛ درخواست کاربر؛ پیاده/تست، رفع یافته‌های بازبینی، تأییدشده با `Ready with findings`؛ منتشرشده با `v1.18.0`)

**دامنه:** D49 فقط envهای shell/systemd را می‌نوشت. این task سه ابزار per-user
(Git/npm/pip) و یک لایهٔ root اختیاری برای APT/DNF5 اضافه می‌کند. تصمیم کاربر:
helper root خودکار (نه فقط دستور sudo جدا) و Git + npm + pip.

**پیاده‌سازی:**
- `internal/platform/proxyenv.go`: سه integration جدید با همان marker/atomic
  transaction؛ Git include در `~/.gitconfig` به فایل کامل
  `$XDG_CONFIG_HOME/routelatch/gitconfig`؛ npm block در `~/.npmrc`؛ pip block
  داخل `[global]` موجود یا ساخته‌شده (بدون section تکراری). `applied` پایه
  تغییر نمی‌کند؛ status هر integration را جدا نشان می‌دهد.
- `internal/systemproxy`: render/inspect/apply/revert دو drop-in ثابت، اعتبارسنجی
  URL loopback، marker و نوشتن اتمیک. `internal/systemproxy/setup`: نصب/حذف helper
  با unitهای socket-activated، config root-owned، tmpfiles، binary زیر
  `/usr/libexec/routelatch/` و sandbox سخت‌گیرانه.
- `internal/control/ops_env.go`: `system` در payload، apply/revert همگام با
  `SystemProxy` و notice در نبود/خطای helper؛ `cmd/routelatch`: hidden
  `__systemproxy-service`، `env system setup|uninstall` قبل از resolve شدن
  instance، help و خروجی انسانی. `internal/trayui`: یک ردیف وضعیت helper و
  فایل‌های system در نمای files.
- **بازبینی مستقل (دور اول):** `Not ready` با pip blocker (duplicate `proxy` در
  `[global]` که configparser رد می‌کند)، major (revert helper-unavailable بی‌صدا)
  و چند nit (mode drift، leftover skeleton، upgrade story، contract URL). رفع:
  pip حالا `proxy` موجود کاربر را دست‌نمی‌زند/بلوک متعارض را برمی‌دارد، revert
  unavailable با خواندن read-only فایل‌های marker‌دار هشدار می‌دهد و stop آن را
  log می‌کند، setup modeها را می‌نویسد و listener قبلی را در rerun حفظ می‌کند؛
  تست‌های pip-existing-proxy، revert-unavailable، mode repair و listener
  preservation اضافه شدند. محدودیت‌ها: DNF4/pacman/zypper فایل اصلی‌شان ویرایش
  نمی‌شود؛ نصب واقعی root/systemd در این جلسه انجام نشد (unit/fake-manager و
  `systemd-analyze verify`). فایل‌های per-user بین data-dirها share می‌شوند.
- **Checkهای اجراشده:** `gofmt -l cmd internal` تمیز؛ `go vet` و `go build` با
  overlay تمیز؛ full overlay suite در `072be8e` سبز (acceptance ۱۲۹٫۳s؛ یک flake
  unrelated `internal/app` session-bus در اجرای implementation یک‌بار دیده و در
  rerun سبز شد)؛ تست‌های هدفمند systemproxy/setup/platform/control/tray و CLI
  handoff. بازبین `systemd-analyze verify` روی unitها و پذیرش tmpfiles را اجرا
  کرد؛ pip 25.1.1 فایل‌های repair‌شده را parse کرد.
- **بازبینی نهایی:** دور ۳ روی `072be8e` verdict **`Ready with findings`**؛ یافتهٔ
  باقی‌مانده minor است (در حالت خطای واقعی helper + وجود فایل marker‌دار، هشدار
  stale جای پیام خطا را می‌گیرد؛ warning عملی است و خطا در log path از دست
  نمی‌رود). stop/uninstall log pathها code-verified هستند.
- **انتشار:** `v1.18.0` (minor) از `81f5e28`؛ CI main `47128552720`، Release run
  `47129524282` و Release عمومی id `467892588` با ۱۷ دارایی و بخش D60. جزئیات در
  R38 `release-readiness.md`.

### R36 — یک job به‌ازای هر دامنه در منوی tray (D56 بازنگری‌شده؛ درخواست کاربر ۲۰۲۶-۱۲-۰۲؛ انجام شد؛ بازبینی مستقل سه دور، verdict نهایی `Ready`؛ منتشرشده با `v1.16.0`)

**وضعیت واحد: پیاده‌سازی، تست، بازبینی مستقل سه دور و انتشار با `v1.16.0` کامل شد.**
کاربر گزارش کرد پس از R28 هنوز زیرمنوی Coverage هنگام اجرای «Check/Test all exits» و
jobهای مشابه غیرقابل‌کلیک می‌شود. علت: TUN enable/disable خودش job است و قاعدهٔ
«یک job هم‌زمان» آن را (و Env/Desktop/Backup/Doctor/Autostart و jobهای
Pool/Proposal را) در طول هر job می‌بست. کاربر مدل کامل «یک job به‌ازای هر دامنه»
را انتخاب کرد.

- **مدل:** `Controller` چند job را در `jobs []*job` نگه می‌دارد. در هر دامنه
  حداکثر یک job؛ jobهای دامنه‌های مستقل هم‌زمان‌اند؛ ریشه برای هر job یک ردیف
  `Job: … running` با کلید `job` (اولی) و `job.<action>` (بقیه) دارد و
  `View.Jobs` همه را برمی‌گرداند. probe engine مشترک است، پس pool probe و
  proposal recheck هم‌زمان نمی‌شوند.
- **گیت:** `jobBlocksLocked` فقط دامنهٔ job در حال اجرا (برای actionهای غیر-job)
  یا دامنهٔ اشغال‌شده/همان probe (برای jobهای جدید) را می‌بندد؛
  restart/quit+restore فقط با job list خالی شروع می‌شوند؛ TUN در کنار jobهای
  غیرانحصاری شروع می‌شود اما هنگام اجرا همهٔ mutationهای جدید را می‌بندد.
  `processJob` (engine/process) از `exclusiveJob` (engine/coverage) جدا شد.
- **عمر jobها:** `finishJob`، `interruptLocked`، `interruptProbeJob`،
  `HandleEvent` (restarting/ready)، `expireLocked` و `Close` روی لیست کار
  می‌کنند؛ job متوقف‌شده تا بازگشت goroutine در فهرست می‌ماند تا دامنه‌اش آزاد
  نشود.
- **کد:** `internal/trayui/action.go` (`processJob`)، `controller.go`
  (job list، گیت دامنه/انحصار/probe، View.Jobs، fingerprint)، `menu.go` (ردیف
  هر job).
- **تست:** `job_scope_test.go` ماتریس کامل هر job (enabled/disabled)، اجرای
  هم‌زمان pool probe + TUN، رد job دوم در طول TUN، ادامهٔ probe پس از پایان
  TUN، رد restart/quit+restore در طول یک job با همان گیت منو/کلیک، و ارتقای
  job دوم به ردیف/`View.Job` اصلی پس از پایان job اول؛ به‌روزرسانی
  `controller_test.go` و `env_menu_test.go`.
- **docs:** D56 و D33/D35/A16 در `requirements.md`، بخش‌های Coverage/Env/Pool/
  Proposals/jobها و D33 در `contracts.md`، و پاراگراف tray در
  `architecture.md` بازنگری شدند.
- **بازبینی مستقل:** دور ۱ `Ready with findings` (هیچ Blocking؛ یک Important برای
  نبود تست رفتاری رد quit+restore و nitهای README/tail slice/فهرست jobها/تست
  ارتقای ردیف). رفع شد: `TestProcessJobsWaitForRunningJobs`،
  `removeJobLocked` با پاک‌کردن tail، `TestPrimaryJobPromotesAfterFirstFinishes`،
  اصلاح README/contracts. دور ۲ `Ready with findings` (سه یافتهٔ مستنداتی:
  نبود محدودیت start برای process jobها در README، ذکر اشتباه probe مشترک به‌عنوان
  blocker برای `env.set`، و بیش‌بیانی retention در R36)؛ هر سه اصلاح و دور ۳
  verdict نهایی **`Ready`** بدون یافتهٔ باقی‌مانده.
- **checkهای اجراشده:** `gofmt -l internal/trayui` خالی؛ `git diff --check` تمیز؛
  overlay `go vet ./...` تمیز؛ full overlay `go test -count=1 ./...` سبز
  (acceptance ۱۳۷٫۸۴۸s، ۲۷ پکیج)؛ `go test -race -count=1 ./internal/trayui`
  سبز (۱۵٫۲۴۸s)؛ `-count=5 ./internal/trayui` سبز (۱۳٫۹۹۸s)؛ بازبین
  `./internal/trayui` و `-race` و تست‌های جدید را تا `-count=30` سبز دید. Go
  1.27.4 با overlay پین‌شده و `GOTOOLCHAIN=local`.
- **محدودیت:** هر job نتیجهٔ خودش را گزارش می‌کند، اما تنها یک فیلد «Last action»
  وجود دارد و آخرین نتیجه برنده است؛ notification معمولی در `internal/app` یک
  slot کران‌دار دارد و دو نتیجهٔ هم‌زمان ممکن است coalesce شوند. status/list ناموفق
  مثل قبل همهٔ jobهای غیر-restart را interrupted می‌کند. هم‌زمانی TUN با probe در
  سرویس با fake caller اثبات شده است، نه با engine واقعی: `tunEnable`/`tunDisable`
  تمام `opMu` را در مدت گذار نگه می‌دارند و `setSidecarDefaultInterface` می‌تواند
  sidecar را stop/start کند؛ یک probe در حال اجرای hysteria2 ممکن است canceled شود
  و tray آن را صادقانه canceled/unverified گزارش می‌کند، نه «checked».

- **انتشار (۲۰۲۶-۱۲-۰۲):** commit `e129cd3` روی هر دو remote push شد؛ CI main
  (run `46888119786`) سبز؛ تگ annotated `v1.16.0` (object `5681b86c…`) روی
  `e129cd3`؛ CI تگ (run `46889127347`) و `Release` (run `46889127337`) سبز؛
  Release عمومی id `466337127` با ۱۷ دارایی، بدون draft/prerelease.
  `SHA256SUMS` با digest دارایی‌های API مطابقت دارد. نصب محلی با مجوز صریح
  کاربر انجام شد: باینری amd64 منتشرشده (`2f21f102…`) جای
  `/usr/bin/routelatch` را گرفت، transient user unit با `systemctl --user`
  restart شد و در ~۲ ثانیه ready بود؛ mode/listeners/TUN بدون تغییر ماندند
  (جزئیات در `release-readiness.md`). تعامل زندهٔ منوی tray در این واحد انجام
  نشد.

### رفع یافته‌های بازبینی batch R33/R34 (۲۰۲۶-۱۲-۰۲؛ فقط مستندات + یک بودجهٔ محدود؛ بازبینی مستقل همان batch)

**وضعیت واحد: انجام شد.** بازبینی read-only سطح batch روی `52eeb53` و `a9c16ee`
هفت یافته داد؛ هیچ‌کدام رفتار مسیریابی/امنیتی را عوض نکرد:

- **حذف منبع:** جملهٔ §۵.۲ قرارداد که حذف خودکار رکورد بی‌ارجاع را توصیف می‌کرد،
  به رفتار لایهٔ state پس از عبور از گارد D59 محدود شد؛ پیش‌فرض «بدون
  `--purge-records` رد شو» دست‌نخورده ماند.
- **host در پروتکل‌های دیگر:** ادعای «همهٔ پروتکل‌های دیگر host را رد می‌کنند» در
  قرارداد و همین بخش اصلاح شد: VLESS/Trojan روی `raw` از قبل host را می‌پذیرند و
  فقط Shadowsocks/SOCKS5/hysteria2 آن را رد می‌کنند؛ کد تغییر نکرد.
- **exitها:** جدول §۷.۱ برای `pool repoint` و `pool remove-source` با کدها/تست‌های
  واقعی هم‌تراز شد (`repoint` → `1` برای فایل غایب/غیرقابل‌استفاده، `remove-source`
  → `1` و `8`).
- **allow-empty:** استثنای `ValidateFileSource` (پذیرش فایل خالی/بدون رکورد معتبر
  فقط وقتی فیلد ذخیره‌شدهٔ `allow_empty` منبع true است) در قرارداد و D59 مستند شد؛
  هیچ مسیر CLI/management این فیلد را برای منبع جدید set نمی‌کند، پس استثنا فعلاً
  فقط از state دست‌ویرایش‌شده قابل‌دسترسی است و این صریح ثبت شد. کد درست بود.
- **بودجهٔ purge:** `pool remove-source` از بودجهٔ پیش‌فرض ۵s به ۶۰s سرور/۶۵s کلاینت
  رفت، چون هر `RemoveExit` روی exit هیتستریا۲ تا ۱۵s طول می‌کشد و state پیش از
  teardown commit می‌شود؛ محدودیت باقی‌مانده (چند exit sidecar یا sweep طولانی →
  احتمال exit `8` پس از commit) در §۵.۲ مستند شد. تست بودجه در
  `internal/control/server_test.go` اضافه شد.
- **قدم/انتشار:** «commit محلی» در R33/R34 با هش‌های واقعی و گام بعدی (push،
  نصب/ارتقا، انتشار `v1.15.0`) جایگزین شد؛ README نیز نحو واقعی
  `config set probes.targets ''` و نیاز به restart را می‌گوید.
- **checkهای اجراشده (revision کاری روی `a9c16ee`):** `gofmt -l internal cmd`
  تمیز؛ `GOTOOLCHAIN=local go vet -modfile=.build/xray-core/overlay.mod
  -mod=readonly -overlay=.build/xray-core/overlay.json ./internal/control` تمیز؛
  same overlay `-count=1 ./...` سبز (acceptance ۱۲۹٫۴۳۳s)؛ `-race` روی
  `./internal/control` سبز؛ `git diff --check` تمیز.

### R19 — چرخهٔ سلامت، بررسی کامل pool، ترتیب قوانین و منوی tray (تعریف/پیاده‌سازی ۲۰۲۶-۱۱-۲۸؛ بازبینی Ready؛ منتشرشده با `v1.4.0`)

**وضعیت واحد: انجام و منتشر شد (۲۰۲۶-۱۱-۲۸).** پیاده‌سازی در `fad271f` (کد و
تست) و `13d4b4f` (مستندات) روی `main` ثبت شد، full suite سبز بود، و بازبینی
مستقل پس از دو دور رفع به verdict **Ready** رسید. CI `main` روی `14e8040`
(run `46147534900`) سبز بود و تگ annotated `v1.4.0` (شیء `bc2a3196…`) روی همان
commit منتشر شد: Release عمومی id `461570166` با ۱۷ دارایی؛ `Release` run
`46147968895` موفق. **آخرین commit تست‌فقط `2b838da` است و پس از انتشار،
ریلیز تازه‌ای ساخته نشد.**
درخواست کاربر و پاسخ‌های تأییدشده در D34–D41 ثبت شدند. تغییرها:

- **Accept as domain suffix:** `internal/trayui` آیتم را فقط برای پیشنهاد `route`
  با مقصد hostname نشان می‌دهد، آن را با همان گیت Accept/Reject/Recheck فعال
  می‌کند و `proposals.accept` را با `rule_kind=domain_suffix` می‌فرستد.
  `acceptProposal` اکنون `rule_kind` را می‌خواند: `domain_suffix` روی پیشنهاد
  hostname یک قانون `domain_suffix` روی همان hostname می‌سازد، مقدار خالی (یا
  `domain`) همان قانون دامنهٔ دقیق قبلی را، و kind ناشناخته، ناسازگار با مقصد
  (مثل suffix روی پیشنهاد IP) یا ارسال آن برای پیشنهاد `unroute` پیش از مصرف
  پیشنهاد با خطای usage رد می‌شود تا هیچ قانونی ساخته نشود.
  **check:** `gofmt -w` روی فایل‌های تغییریافته، `gofmt -l` تمیز؛ `go build ./...`
  و `go vet ./internal/control ./internal/contract` سبز؛
  `go test -count=1 ./internal/control ./internal/contract ./internal/routing ./internal/trayui`
  سبز، شامل تست‌های `internal/control/ops_props_test.go` برای suffix/exact،
  مصرف و replay پیشنهاد، رد kindهای ناسازگار بدون ساخت قانون و match
  مرز-برچسب (`example.com` و `api.example.com` بله، `badexample.com` نه).
- **چرخهٔ خودکار:** `HealthProbeBatch=100`، `HealthCycleBudget=5m`، انتخاب
  unseen-first/قدیمی‌ترین شاهد، استخر کارگر محدود به `healthSem` (۲)، timeout
  مؤثر سقف‌خورده به نصف headroom، درهم‌آمیزی egress/transport زیر cutoff و یک
  mutation در `applyMeasurements`. `Rotate` دیگر cursor ندارد.
- **`pool.scan`:** cursor/limit، batch ۱۰۰، بودجهٔ ۸ دقیقه در هر فراخوانی،
  transport و سپس egress برای targetهای پیکربندی‌شده، اعمال health در یک mutation
  و `Next=-1` در پایان؛ timeout مدیریتی ۱۰ دقیقه. scan کاربرآغازشده است و از
  trigger `manual` استفاده می‌کند، پس در all-direct هم probe واقعی اجرا می‌شود؛
  ترتیب walk همان ترتیب پایدار pool است (best-first فقط ترتیب نمایش گروه‌های
  Healthy/Reachable است) و label «Check all exits» است. job tray تا پایان cursor
  را دنبال می‌کند، نام job را با `pool check x/y` به‌روز می‌کند و صفحهٔ بدون
  پیشرفت یا تماماً canceled را شکست گزارش می‌کند، نه موفقیت.
- **تأخیر/Reachable:** `ExitHealth.TransportLatencyMS`/`TransportSuccessAt`، پاک‌شدن
  شواهد endpoint با شکست transport و عدم ارتقا به Healthy؛ گروه‌های Healthy /
  Reachable · delay checked / Untested / Cooling / Unsupported با sort تأخیر
  صعودی و label `· N ms`/`· delay —`. تأخیر نمایشی از `TransportLatencyMS` و
  برای exit سالم بدون نمونهٔ endpoint از EWMA می‌آید. `pool scan` می‌تواند با
  handshake کامل TLS، Healthy واقعی بسازد.
- **قوانین جدیدترین‌اول:** prepend در `addRule`، حفظ ترتیب در `removeRule`،
  هم‌سوشدن نمایش tray با همان ترتیب (بدون معکوس‌سازی دوم)، `schema_version` ۲ با مهاجرت یک‌بارهٔ ۱→۲/۰→۲ پس از backup
  اجباری و بدون bump `policy_version`؛ checksum بکاپ با schema داخل payload
  بررسی می‌شود تا بکاپ v1 پس از ارتقا معتبر بماند.
- **Clear desktop proxy:** `desktop.clear` با/بدون marker، در حالت stopped و
  already-disabled؛ snapshot کلیدها به‌عنوان restore point، نوشتن فقط کلید disable،
  `applied+cleared`، حفظ restore point در Apply بعدی و rollback در شکست. restore
  point پیش از نوشتن desktop به store سپرده می‌شود (مثل marker در Apply) و اگر
  نوشتن شکست بخورد، desktop و marker با هم به حالت قبلی برمی‌گردند.
- **تشخیص فقط targeted:** `diagnose`/`recheck` در all-proxy/all-direct با
  `PolicyDenied`؛ گیت خودکار در `evaluate` از قبل همان بود و تست رگرسیون D21 در
  `internal/control/d21_mode_gating_test.go` اضافه شد (بدون مقصد در reply، log یا
  state).
- **صفحه‌بندی تودرتو:** حذف `ActionPageNext/ActionPagePrevious` و page state؛
  زنجیرهٔ `Page n/m` در انتهای هر صفحه، `PageSize=20` و سقف عمق منو ۵۱۲.

**checkها (اجراشده در ۲۰۲۶-۱۱-۲۸):** `gofmt -w`/`gofmt -l` تمیز؛ `go build ./...`
و `go vet ./...` سبز؛ `go test -count=1 ./...` کامل سبز (acceptance ۱۱۴٫۴۹۶s،
app ۱۸٫۲۶۰s، engine ۱۰٫۸۳۵s)؛ `CGO_ENABLED=1 go test -race -count=1
./internal/probes ./internal/control ./internal/trayui` سبز. یک اجرای اول full
suite یک flake نامرتبط در `internal/app`
(`TestSessionBusHandshakeHonoursDeadline/tray_probe` با connection reset به‌جای
deadline) داد؛ تست ایزوله سبز شد و اجرای کامل بعدی هم سبز بود. تست‌های رگرسیون
افزوده‌شده: mode-matrix برای `pool.scan` (targeted/all-proxy/all-direct × TUN
on/off)، گیت Quit/Mode/Restart برای cleared+conflict، پایداری marker پیش از
desktop write، شکست job وقتی همهٔ ردیف‌های scan canceled‌اند، و scrub یک
envelope واقعی v1. دو تست acceptance
(`TestLegacyStoredCoolingRecordsDeriveUnsupported` و `TestR13BDifferingRuntimeOneLock`)
با TMPDIR طولانی به‌خاطر سقف مسیر socket شکست می‌خورند؛ با TMPDIR کوتاه سبزند و
به این batch مربوط نیستند.

**بازبینی مستقل:** دور اول verdict **Not ready** با یک یافتهٔ مسدودکننده (B1:
`pool.scan` در all-direct از trigger rerank ردشده استفاده می‌کرد و موفقیت کاذب
گزارش می‌داد) و دو یافتهٔ مهم (I1: ذخیرهٔ marker مربوط به Clear پس از نوشتن
desktop؛ I2: نادیده‌گرفتن cleared+conflict در گیت Quit/Mode/Restart) و چند nit.
رفع‌ها در `60aa7a1` اعمال شدند و دور follow-up verdict **Ready with nits**
داد؛ nitهای پایانی در `14e8040` اعمال و verdict نهایی **Ready** بود.

**انتشار:** تگ annotated `v1.4.0` (شیء `bc2a3196…`) روی `14e8040`؛ Release
عمومی id `461570166` (نه draft، نه prerelease) با ۱۷ دارایی و `Release` run
`46147968895` موفق؛ CI `main` روی `14e8040` (run `46147534900`) سبز.

**فلیک post-release:** اجرای CI خود تگ `v1.4.0` (run `46147969068`، job
`Build, vet and test`) در `internal/engine`
`TestStopClosesPendingSocksHandshake` با `fds 3, baseline 3` شکست خورد: تست
شمارش `/proc/self/fd` در سطح process را با expectation مقایسه می‌کرد و
socketهای باقی‌مانده از تست‌های قبلی که ناهمگام بسته می‌شدند آن را می‌شکستند؛
رفتار محصول درست بود. رفع test-only در `2b838da` به‌جای آن روی اتصال peer
ردیابی‌شده assert می‌کند؛ CI `main` روی `2b838da` (run `46149749355`) سبز است.
چون تغییر فقط تست است، طبق `AGENTS.md` تگ/ریلیز تازه ساخته نشد و `v1.4.0`
منتشرشده همان تگ دست‌نخورده می‌ماند.

**قدم بعد:** بازبینی میدانی Clear و منوهای تودرتوی عمیق روی یک دسکتاپ واقعی
GNOME/KDE با D-Bus واقعی، و تأیید TLS egress از خروجی‌های عمومی واقعی؛ هر دو
مجوز محیط جدا می‌خواهند. شکاف باقی‌ماندهٔ crash بین ذخیرهٔ marker مربوط به Clear
و نوشتن کلید desktop باز می‌ماند: گیت conflict امن است، ولی وفاداری mode در
restore تضمین نمی‌شود. برای تغییرات test-only ریلیز تازه‌ای برنامه‌ریزی نشده
است.

### R17 — حذف تأیید دو مرحله‌ای از tray (تعریف/انجام ۲۰۲۶-۱۱-۲۸)

**وضعیت واحد: انجام شد (۲۰۲۶-۱۱-۲۸).** به درخواست کاربر، مرحلهٔ تأیید دوم از
منوی tray حذف شد: هر action با همان کلیک روی آیتم اجرا می‌شود و pending/Confirm/
Cancel، `ResultConfirmationRequired`، `Pending` و `ActionConfirm`/`ActionCancel`
از `internal/trayui` حذف شدند. D28/A16 با **D33** بازنگری شدند و درخت منو/نگاشت
actionها در `contracts.md §۷.۳` به‌روز شد. دلیل: host منو را با کلیک می‌بندد، پس
مرحلهٔ دوم نیازمند بازکردن دوبارهٔ منو و ناوبری بود. guardهای واقعی حفظ شدند:
Quit ساده با desktop proxy applied/unknown پیشنهاد نمی‌شود (و پیش از آن یک
`desktop.status` تازه خوانده می‌شود)، زیر Mode/Advanced و ریشه یک warning دائمی
برای قطع desktop proxy نمایش داده می‌شود، یک Quit سادهٔ کهنه پس از خواندن تازه
با پیام «restore or keep» (یا «keep» وقتی restore در دسترس نیست) رد می‌شود، تا
پایان job actionهای تغییردهنده disabled
می‌مانند (این بند در ۲۰۲۶-۱۲-۰۱ با D56 بازنگری شد)، و نتیجهٔ هر action با notification/«Last action» گزارش می‌شود.
**checkها:** `go build ./...` و `go vet ./...` سبز؛ `go test -count=1 ./...` سبز
(trayui 1.466s، acceptance 125.823s، app 19.842s)؛ `go test -race ./internal/trayui` و
`-count=5` trayui سبز؛ تست `TestQuitRestoreFailureDoesNotQuit` با
`GOMAXPROCS=8 -count=1000` سبز (رفع race تست)؛ تست‌های تأیید به تست‌های اجرای
تک‌کلیکی/job/availability تبدیل شدند. یک اجرای کامل قبلی یک flake در
`internal/app` (launch cancellation) داد که ۲۰ بار ایزوله سبز شد و به این تغییر
مربوط نیست. **بازبینی مستقل:** دو دور بازبینی و دو دور رفع؛ verdict نهایی
**Ready with findings** با هیچ یافتهٔ مسدودکننده/مادی (دو یافتهٔ مادی اولیهٔ
مستندات عمومی و race تست رفع شدند؛ nitهای باقی‌مانده هم اعمال شدند).
**تحویل:** commit `7b25e14` روی `main` به هر دو remote push شد. رفع flake CI
در R18 اضافه شد و batch R17+R18 با تگ annotated `v1.3.0` (شیء `e0acb5f2…`)
روی `dae857a` منتشر شد: Release عمومی id `461181047` با ۱۷ دارایی. CI `main`
روی `dae857a` (run `46085313237`) ۶/۶ job سبز بود؛ اجرای CI خود تگ بعداً یک
فلیک متفاوت داد که در R18 ثبت/رفع شد.

### R18 — پایدارسازی job «Build, vet and test» (۲۰۲۶-۱۱-۲۸)

**وضعیت واحد: انجام شد (۲۰۲۶-۱۱-۲۸).** چند اجرای اخیر CI در job
`Build, vet and test` با فلیک‌های `internal/app` قرمز شدند. چهار ریشه رفع شد:
1. `TestDeletedMarkerIsRecreatedLockedWhileReady`: رکورد `ready` بر اساس ترتیب
   مستند repair (`create→write→flock→write`) پیش از گرفتن flock قابل خواندن است؛
   تست به `assertLockedEventually` تغییر کرد و دیگر در همان لحظه قفل نمی‌خواهد.
2. `TestSecondRunWhileStoppingIsConflict`: SIGTERM در پنجرهٔ بین گزارش `ready`
   و نصب handler سیگنال می‌رسید و با action پیش‌فرض supervisor را می‌کشت، پس
   marker روی `ready` می‌ماند. handler پیش از readiness نصب می‌شود، startup
   waitها context لغوشده را می‌بینند و از مسیر shutdown معمولی (نوشتن
   `stopping` و توقف childها) عبور می‌کنند.
3. `TestTrayQuitRacingExitStopsApp`: پیام `quit` و exit status تری روی دو کانال
   مستقل مسابقه می‌دادند؛ اگر exit اول برنده می‌شد، quit گم می‌شد یا startup با
   «tray exited with status 0» شکست می‌خورد. `drainTrayQuit` پیش از تصمیم روی
   exit، خطوط نهایی همان generation را می‌خواند؛ quit صریح بر exit مقدم است و
   در startup، `ready`+`quit` پس از گزارش readiness به loop سپرده می‌شود.
4. `TestLaunchCancellationStopsSupervisorAndChildren`: همان پنجرهٔ سیگنال
   می‌توانست child را یتیم و teardown را `teardown_incomplete` کند؛ handler
   زودهنگام cancel را از مسیر shutdown تمیز عبور می‌دهد.

**checkها:** `go build ./...` و `go vet ./...` سبز؛ `go test -count=1 ./...`
سبز (۱۷/۱۷ پکیج، acceptance 117.289s، app 18.986s) روی درخت rebaseشده روی
`7b25e14`/`f2f64f9`؛ `go test -race -count=1 ./internal/app` سبز؛ روی ext4
`TestDeletedMarkerIsRecreatedLockedWhileReady` ۳۰۰/۳۰۰ سبز (baseline
`2ca5c3b`: ۱ شکست در ۲۰۰) و ۱۰۰× `TestSecondRunWhileStoppingIsConflict`، ۴۰×
`TestTrayQuitRacingExitStopsApp` و ۱۰۰×
`TestLaunchCancellationStopsSupervisorAndChildren` سبز. **بازبینی مستقل:**
verdict `Ready with nits`؛ یافتهٔ مادی نبود و nitها (حذف helper بی‌استفاده،
کامنت صف پیام‌ها، اولویت fail-closed بر cancel، مستندسازی coupling کد خروج
tray) اعمال و در دور follow-up تأیید شد. **commitها:** `fb0392f` و `a2e42ae`
روی `f2f64f9`؛ commit مستندات `dae857a`. **انتشار:** تگ annotated `v1.3.0`
(شیء `e0acb5f2…`) روی `dae857a` و Release عمومی id `461181047` با ۱۷ دارایی؛
`Release` run `46086807630` ۵/۵ job و CI `main` run `46085313237` ۶/۶ job سبز.
**فلیک post-release:** اجرای CI خود تگ `v1.3.0` (run `46086807593`) در job
`Build, vet and test` با `TestLaunchSupervisorPIDFDOpenFailureUsesRawKill`
شکست خورد: اسکن procfs یک entry زنده با token دید که در پنجرهٔ کوتاه fork→exec
(یا خواندن cmdline در همان لحظه) هنوز argv والد را نشان می‌داد؛ `Wait` قبلاً
child مستقیم را reap کرده بود. رفع
test-only در `87cc759`: `liveProcessWithArg` فقط process زنده
(non-zombie/non-X) را survivor می‌داند و `noProcessWithArg` تا ۳s با poll
می‌گردد؛ nitهای بازبینی (حذف helper و اصلاح توضیح) در `a259cf2`. رفتار محصول
تغییر نکرد؛ چون این batch فقط test است، طبق `AGENTS.md`
تگ/ریلیز تازه ساخته نشد و `v1.3.0` تا انتشار `v1.4.0` آخرین ریلیز عمومی ماند. **قدم بعدی:**
push `87cc759`+`a259cf2` و سبزشدن CI؛ سپس R16-I/J (design-only، شروع‌نشده).

### پایدارسازی دوبارهٔ CI — بستن فلیک‌های باقی‌ماندهٔ `Build, vet and test` (۲۰۲۶-۱۲-۰۸)

**وضعیت واحد: ریشه‌یابی و رفع شد (۲۰۲۶-۱۲-۰۸، HEAD `fb5a543`).** درخواست کاربر
بررسی علت شکست تکرارشوندهٔ job «Build, vet and test» بود. تاریخچهٔ ۲۳۱ اجرای
workflow «CI» با API عمومی/مجاز GitHub بررسی شد: ۳۵ اجرا ناموفق بودند؛ ۳۴ مورد
دقیقاً در step «Test» و یک مورد در job RPM (پنج شکست دیگر در workflow «Release»،
یعنی release gate/dry-run). شکست‌ها شامل commitهای فقط-مستندات هم بودند، که
نشان می‌دهد شکست به تغییر کد وابسته نیست. log jobهای
ناموفق استخراج و signatureها دسته‌بندی شد: `TestManualRestartDoesNotConsumeAutomaticBudget`
(رفع‌شده در `v1.25.1`/`9f84cf5`)، `TestEnvStatusNeverLeaksRestorePointValues`
(رفع canary)، `TestQuitRestoreDesktopRestoresThenQuits` (رفع `1a27e99`)،
`TestClientConfigureOldHelperIsUnsupported` (رفع fixture)،
`TestStopClosesPendingSocksHandshake` (رفع مشاهدهٔ fd)، و فلیک‌های app/procfs
که در R18 رفع شدند. دو سطح همچنان باز بود:

1. **`TestUDPFlowSweepAndAssociationCloseReleaseFlows`:** تست فقط منتظر
   `udpFlowCount` بود، ولی این شمارنده پیش از ثبت handle در registry افزایش
   می‌یابد؛ بنابراین `CloseAll` می‌توانست snapshot خالی بگیرد و flow پس از sweep
   ثبت شود. حالا تست تا `registry.handleCount()==1` (و در ماتریس دو flow،
   `==2`) صبر می‌کند و sweep فقط پس از ثبت انجام می‌شود؛ bounded waitهای
   asynchronous این پکیج هم از ۱s به ۵s رسیدند. رفتار محصول تغییر نکرد
   (`CloseConflicting` production با version bump، ثبت دیرهنگام را رد می‌کند)؛
   این fence مخصوص Registry تولیدی است و `testRegistry` حافظه‌ای نسخه را اعمال
   نمی‌کند، پس تست ترتیب «ثبت handle سپس sweep» را تثبیت می‌کند.
2. **`TestSessionBusHandshakeHonoursDeadline`:** fixture سوکت UNIX را می‌پذیرفت
   ولی AUTH را نمی‌خواند؛ بستن سوکت با دادهٔ خوانده‌نشده می‌تواند در سمت دیگر
   `ECONNRESET` بدهد. fixture اکنون داده را drain می‌کند و assertion سختِ قبلی
   (`context.DeadlineExceeded`) حفظ شده است؛ تست همچنان deadline ۲۰۰ms و
   مکث بیش از ۳s را FAIL می‌کند و صرفاً sentinel را شل نکرده است. اجرای
   **۲۰۰۰ iteration** این تست در یک process سبز بود. نکتهٔ محیطی: اجرای
   هم‌زمان چند باینری این تست (بدون `-p 1`) در همین workstation چند بار
   تایمرهای ۲۰۰ms/۳s را متوقف کرد و با `-timeout` مرد؛ `-p 1` در CI این
   هم‌زمانی را حذف می‌کند.

**ریشهٔ سیستمی و تنظیم CI:** `go test ./...` چند باینری پکیج را هم‌زمان اجرا
می‌کرد و acceptance/app/engine/frontend روی CPU runner برای bounded waitهای
واقعی رقابت می‌کردند. step «Test» به `go test -count=1 -p 1 -timeout=15m ./...`
تغییر کرد: پکیج‌ها سریال اجرا می‌شوند، بار deterministic است و مجموع زمان محلی
۳m۵۸s (acceptance ۱۳۱s) همچنان بسیار کمتر از timeout ۳۰m job است. این تغییر
رفتار، قرارداد یا artifact محصول را عوض نمی‌کند؛ فقط CI/تست است.

**checkهای اجراشده:** `gofmt` روی سه فایل تست تمیز؛ `go vet ./internal/app
./internal/frontend` سبز؛ `TestUDPFlowSweepAndAssociationCloseReleaseFlows`
به‌همراه ماتریس دو-flow **۱۰٬۰۰۰ اجرا** زیر بار CPU (taskset دو هسته) سبز؛
`TestSessionBusHandshakeHonoursDeadline` **۲۰۰۰ iteration** در یک process سبز؛
`go test -count=5 -p 1 ./internal/app ./internal/frontend ./internal/trayui`
سبز؛ full `go test -count=1 -p 1 -timeout=15m ./...` سبز (acceptance ۱۳۰٫۷۰۵s،
engine ۵۴٫۷۱۳s، app ۲۰٫۵۱۷s). **تحویل:** commit `5ff581d` روی هر دو remote؛
CI run `48089029340` هر ۶ job را سبز کرد (Test step ۴m۱۵s). batch فقط
CI/تست/مستندات است، پس طبق `AGENTS.md` تگ/ریلیز ندارد. **قدم بعد:** ندارد.

### R16 — پوشش TUN (تعریف ۲۰۲۶-۱۱-۲۶؛ R16-A/B/C/D/E/F/G/H انجام شدند؛ A17 Accepted with limits؛ v1.2.0 و v1.2.1 (patch) منتشر شدند؛ TUN-active واقعی host روی یک Plasma/X11 PASS؛ R16-I/J research: `Ready for decision`؛ R16-I-1 = design/contract approved for implementation 2026-12-19 (D80/A25), R16-I-1A..F implemented and reviewed Ready 2026-12-21 with local-fixture runtime proof (340 PASS/0 FAIL/0 BLOCKED), G docs finalized/reviewed (`Ready with findings`; non-blocking minors closed) and independent offline testing green at `6eaaf5c`, released as `v1.29.0` on 2026-12-23 (tag on `3060e15`); R16-J-1 = contract/acceptance written, reviewed Ready and user-approved 2026-11-29; R16-J-2 = engine/frontend UDP path implemented and reviewed Ready 2026-11-29; R16-J-3 = TUN UDP route/configure/flush implemented, runtime-verified and reviewed Ready with findings 2026-11-30; R16-J-4 = transport/exit UDP and payload matrix implemented, runtime-proven per matrix and reviewed Ready with findings 2026-11-30; R16-J-5 = real-pool sample run 2026-11-30, 0/10 exits carried UDP (evidence `spike/tun/R16-J-5-REAL-POOL.md`); R16-J-6 = A18 acceptance matrix run 2026-11-30, 20/20 PASS with documented limits, A18 accepted with limits and R16-J complete (evidence `spike/tun/R16-J-6-A18-ACCEPTANCE.md`), independent review of the J-6 docs batch reviewed Ready with findings; R16-I-1 design approved 2026-12-19, A..F implemented and reviewed Ready 2026-12-21, G docs finalized/reviewed (`Ready with findings`; minors closed) with independent offline tests green at `6eaaf5c` and released as `v1.29.0` on 2026-12-23; releases v1.5.0–v1.8.0 published; R30 (2026-12-02) fixed the direct path's endpoint-independent mapping for STUN/ICE)

**وضعیت واحد (a): R16 در ۲۰۲۶-۱۱-۲۶ فقط تعریف شد؛ هیچ کد، تست، TUN، route،
سرویس، unit، tray icon یا بسته تغییر نکرد و هیچ فرمان میزبان اجرا نشد.**
HEAD هنگام تعریف `e9a0cc9` و working tree پاک بود. این milestone پس از v1 است،
v1.1.0 و R1–R15 را باز نمی‌کند و **مجوز پیاده‌سازی R16-A به بعد را نمی‌دهد**؛
شروع هر task به درخواست/مجوز همان جلسه نیاز دارد. تصمیم محصول D29، معیار A17،
طراحی در `docs/architecture.md §۹` و قرارداد در `docs/contracts.md §۱۰` ثبت
شدند. این سند فقط ترتیب و دروازه‌ها را نگه می‌دارد.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۶ (شروع R16-A/B):** R16-A با مجوز صریح کاربر در یک
کانتینر Docker دورانداختنی با netns ایزوله شروع شد؛ TUN/route/unit موقت فقط
داخل همان کانتینر مجاز است و هیچ تغییر DNS/firewall/route/سرویس هاست مجاز نیست.
R16-B (مدل داده/قرارداد) طبق پلن به‌صورت موازی شروع شد. تا اعلام verdict هیچ
نتیجه‌ای پذیرفته نیست و C/D/F/G مجاز نیستند؛ وضعیت نهایی هر دو task با شاهد
checkها در همین بخش ثبت می‌شود.

**دامنه و تصمیم‌های بسته‌شده (D29):**

- TUN **لایهٔ پوشش** روی `targeted|all-proxy|all-direct` است، نه mode پنجم؛
  سیاست/فهرست تأییدشده/registry/D11/D13/D21 همان مدل فعلی می‌مانند.
- helper ممتاز **یک‌باره** با `sudo routelatch tun setup` نصب می‌شود؛ سپس
  `routelatch tun status|on|off` و toggle در tray. engine/tray با root اجرا
  نمی‌شوند و بسته هیچ unit ممتازی ندارد.
- مسیر داده: TUN دو-stack → Xray TUN inbound با sniffing → SOCKS5 لوپ‌بک
  engine → router/registry → direct/pool. سرویس TUN هیچ سیاست مستقلی ندارد.
- DNS سیستم تغییر نمی‌کند؛ plain DNS (53) داخل TUN دریافت و **مستقیم** فرستاده
  می‌شود. UDP/QUIC غیرDNS در فاز اول بلاک است. دامنه فقط برای TLS/HTTP قابل
  sniff است؛ ECH/غیرTLS فقط IP/CIDR.
- **DNS-through-pool و UDP بخش A17 نیستند (D30):** هر کدام یک task تحقیقی جدا
  (R16-I/R16-J) پس از H گرفتند؛ DNS یک switch مستقل و جدا از mode/سایر ترافیک
  خواهد داشت. D80/A25 در ۲۰۲۶-۱۲-۱۹ طرح DNS را تأیید کرد و R16-I-1A..F در
  ۲۰۲۶-۱۲-۲۱ پیاده/با fixture محلی اثبات و Ready شدند؛ G مستندات نهایی/بازبینی‌شده
  است (verdict `Ready with findings`؛ minors بسته شد) و `v1.29.0` (minor؛ همراه
  D81/A26 ادغام‌شده در `6eaaf5c`) در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد؛
  پیش‌فرض DNS همچنان خاموش و مستقیم است؛ UDP در D32/D42/D44 تکمیل شد.
- IPv6 هم capture می‌شود (dual-stack). fail-closed تا زنده‌بودن سرویس TUN؛
  خرابی/restart خود سرویس یک پنجرهٔ کوتاه fail-open دارد.
- انتخاب TUN ماندگار است و پس از restart/Login خودکار فعال می‌شود؛ نبود helper
  با warning و آیکن روشن دیده می‌شود. `stopped` TUN را می‌بندد و اجازهٔ فعال‌شدن
  نمی‌دهد.
- آیکن tray رنگ/حالت TUN active/error/desired-off را جدا نشان می‌دهد.

**مسیرهای پیشنهادی کد (پس از R16-A نهایی می‌شوند):**
`internal/tun/` (client/service/config/lifecycle)، `internal/contract/tun.go`،
`internal/control/ops_tun.go`، `cmd/routelatch/tun.go` و hidden
`__tun-service`، `internal/app/tray*.go`، `internal/trayui/{action,types,menu}.go`،
و لمس نقطه‌های egress در `internal/control/service.go`، `internal/probes/engine.go`،
`internal/imports/fetch.go`، `internal/engine/config.go` و `internal/singbox/config.go`.

#### R16-A — دروازهٔ امکان‌سنجی TUN جدا (اولین task؛ فقط با مجوز محیط)

**نتیجه:** ثابت کند معماری D29 با نسخهٔ pin‌شدهٔ Xray و systemd روی Linux
امکان‌پذیر است، بدون آنکه policy/registry به سرویس دوم منتقل شود. تا verdict
`Ready` هیچ کد محصول/normal-run تغییر نمی‌کند.

**دامنه:** یک نمونهٔ دورانداختنی (container/VM یا host مجاز) با data-dir و
پورت‌های اختصاصی؛ هیچ تغییر DNS سیستم، firewall، سرویس زنده، پروکسی دسکتاپ یا
شبکهٔ کاربر. مجوز ساخت TUN/route و نصب موقت unit در همان محیط صریح گرفته شود.
اگر محیط اجازه نداد، verdict `Not verified` ثبت شود؛ R16-B فقط می‌تواند مدل
داده را ادامه دهد، ولی C/D/F/G شروع نمی‌شوند.

**کار و شاهد مورد انتظار:**

1. یک systemd **system** unit موقت با `User=<uid>`،
   `AmbientCapabilities=CAP_NET_ADMIN`، `CapabilityBoundingSet=CAP_NET_ADMIN` و
   hardening اجرا شود؛ باینری از یک کپی root-owned اجرا شود و ثابت شود سرویس
   غیرroot می‌تواند TUN بسازد/route اضافه کند و socket `0600` با peer uid کار
   می‌کند. شکست capability/hardening → بازنگری مدل helper، نه root engine.
2. Xray TUN با `gateway` دو-stack، `autoSystemRoutingTable` نیمه‌ها،
   `autoOutboundsInterface=auto`، sniffing `http,tls` و SOCKS outbound به یک
   fixture لوپ‌بک اجرا شود. شاهد: link/routeها، TCP از یک برنامهٔ محلی جدا از
   engine، دامنهٔ sniff‌شده در SOCKS، IPv4/IPv6، و پاک‌شدن route/link در stop.
3. DNS/53 به `freedom` bind‌شده به interface فیزیکی و UDP غیر53 به blackhole
   route شود. شاهد: DNS پاسخ می‌دهد، QUIC/UDP مستقیم دیده نمی‌شود، DNS سیستم
   تغییر نکرده و `autoSystemDnsToGateway` خاموش است.
4. engine egress: direct/probe/fetch و embedded-Xray pool dial در حضور TUN به
   interface فیزیکی bind شوند و شمارندهٔ loop صفر بماند. sidecar hysteria2 با
   `route.default_interface` (یا فیلد معادل همان نسخه) آزموده شود؛ اگر نسخهٔ
   pin‌شده پشتیبانی نکند، exitهای hysteria2 در حالت TUN با دلیل امن
   `unsupported`/`sidecar_loop_risk` کنار گذاشته می‌شوند و هرگز loop نمی‌کنند.
5. fail-closed: kill engine، TUN/route بماند و TCP refuse/blackhole شود؛ restart
   engine بازیابی کند؛ restart سرویس با lease بازسازی کند؛ `tun off`/stop routeها
   را پاک کند؛ SIGKILL سرویس هیچ route/DNS دائمی باقی نگذارد. پنجرهٔ fail-open
   اندازه‌گیری و ثبت شود.
6. تصادم ثابت‌ها: `rl-tun0`، gateways `198.18.0.1/15` و `fc00::1/64` با
   interface/routeهای موجود، LAN معمول و یک VPN/TUN خارجی (در محیط مجاز)
   تصادم نداشته باشند؛ نام/آدرس نهایی pin شود و conflict روشن گزارش شود.
7. D21: logهای Xray/TUN هیچ مقصد/دامنه‌ای در هیچ سطحی چاپ نکنند؛ sniffing فقط
   در حافظه باشد. این با تست منفی canary بررسی شود.

**ثبت:** نسخه/commit، kernel/systemd/iproute2، commands، خروجی‌ها، محدودهٔ
مشاهده، fail-open window و موارد آزمون‌نشده. verdict یکی از `Ready`، `Blocked`
یا `Not verified` است؛ هیچ fallback بی‌صدا (root engine، TUN در engine، حذف
fail-closed) مجاز نیست.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-A — انجام شد؛ verdict `Ready`):** دروازهٔ فنی در
دو کانتینر Docker دورانداختنی با netns ایزوله اجرا شد (Ubuntu 26.04، kernel
7.0.0-44، systemd 259.9، iproute2 6.19.0، Docker 29.10.1)؛ هیچ تغییر DNS/
firewall/route/interface/سرویس هاست انجام نشد. شاهد: `spike/tun/FINDINGS.md` و
`spike/tun/evidence/`؛ بازتولید با `spike/tun/run.sh`.
- **runtime-verified:** unit system با uid غیرroot 1500 و فقط `CAP_NET_ADMIN`،
  باینری root-owned 0755، ساخت TUN/route، socket `0600` با peer-uid (root رد
  شد)؛ Xray `26.11.9` با `rl-tun0` دو-stack، routeهای نیمه، sniffing TLS/HTTP و
  IPv6 تا SOCKS لوپ‌بک؛ DNS/53 مستقیم از eth0 و UDP غیر53 blackhole؛
  `autoSystemDnsToGateway` خاموش و DNS سیستم بدون تغییر؛ direct و embedded-Xray
  pool dial با bind به eth0 و loop counter صفر (کنترلِ بدون controller یک بار
  loop شد)؛ sing-box 1.14.4 `route.default_interface` و hysteria2 هر دو پشتیبانی
  شدند (نیازی به exclude نبود)؛ engine kill → accept-then-EOF در ۱۲۰۵ms بدون
  direct؛ restart engine/SOCKS بازیابی کرد؛ restart سرویس با lease در ~۲۷ms؛
  SIGKILL fail-open ۱۱۷۰ms (۲۲ms teardown + ۱۱۴۷ms systemd restart)؛ `tun off`
  پاک‌سازی ۲۱ms؛ پس از SIGKILL هیچ route/link/DNS یتیم نماند؛ ثابت‌ها با
  routeهای واقعی هاست (read-only) و LAN/VPN شبیه‌سازی‌شده تصادم نداشتند.
- **constraint 1 (D21):** سرویس باید `logLevel: "none"` و `access: "none"` را
  ثابت نگه دارد و هیچ knob سطح لاگ نداشته باشد؛ stock Xray در info/debug مقصد را
  لاگ می‌کند (`proxy/tun/handler.go:246`). canary در تنظیمات shipped صفر بود؛
  تضمین «حتی debug» با Xray دست‌نخورده برآورده نمی‌شود و یک debug آینده نیازمند
  patch/redaction و تصمیم جدید است. این محدودیت در `contracts.md §۱۰.۵` ثبت شد.
- **constraint 2:** مسیر DNS با `autoOutboundsInterface=auto` آزموده و پذیرفته شد
  (معادل مجاز §۱۰.۵)؛ bind صریح `sockopt.interface` روی سرویس غیرroot timeout داد
  و استفاده نمی‌شود.
- **untested:** ترافیک عمومی/off-link، تضمین literal debug D21، bind صریح DNS،
  sidecar زیر unit hardened، R-28/R-30 (تغییر interface/هم‌زمانی VPN کامل)،
  per-app/ECH/QUIC غیر از blackhole. این‌ها C/D/H یا تصمیم جدا هستند.
**next:** C/D/F/G با Ready شدن A باز شدند؛ C با B موجود شروع می‌شود و B اکنون
وابستگی برآورده‌شده دارد.

#### R16-B — قرارداد، state/status و opها

**وابستگی:** R16-A `Ready` برای تصمیم‌های فنی؛ ولی مدل داده می‌تواند موازی
شروع شود. **نتیجه:** D29/A17/§۱۰ به تایپ‌ها، opها و تست‌های قراردادی تبدیل شوند،
بدون تغییر رفتار فعلی.

- `internal/contract/tun.go` (یا معادل): `TunState`، `TunStatus`، ثابت‌های
  `off|starting|on|stopping|error|unavailable`، دلیل‌های امن، فیلد `TunEnabled`
  در `Config` (additive، پیش‌فرض false).
- `internal/control/protocol.go`: `OpTunStatus/OpTunEnable/OpTunDisable`؛
  `StatusData.tun`؛ `warnings` جدید؛ بدون ErrorKind تازه.
- `internal/control/ops_tun.go`: اعتبارسنجی mode غیر stopped، helper/platform،
  state_locked/tun_conflict، idempotency؛ `tun disable` همیشه مجاز؛ `mode stopped`
  اول disable.
- تست‌های قراردادی: JSON قدیمی بدون `tun` → nil/false و سازگاری؛ schema version
  ۱ بدون migration؛ خطاهای stopped/unsupported/state_locked؛ صفر مقصد در payload.
- `docs/contracts.md §۱۰` و `requirements.md D29/A17` مرجع‌اند؛ تغییر نام/فیلد
  نیازمند به‌روزرسانی همان‌ها است.

**check:** `go test ./internal/contract/... ./internal/control/...` واحدهای
جدید/مرتبط سبز؛ `go vet ./...`؛ decode payload قدیمی و جدید؛ هیچ فیلد مقصدی در
status نیست.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-B — انجام شد):** مدل داده/قرارداد TUN اضافه شد:
`internal/contract/tun.go` با `TunState`/`TunStatus`/دلیل‌ها/هشدارها،
`Config.TunEnabled` (`tun_enabled`، additive، schema 1)، `StatusData.Tun`،
`OpTunStatus/Enable/Disable` و `internal/control/ops_tun.go` با seam صادق
«unavailable»، idempotency و اعتبارسنجی mode/helper/platform/state_locked؛
`mode stopped` فقط با گزارش مثبت `off` از disable رد می‌شود و در `unavailable`
fail-closed می‌بندد. `dns`/`udp` به `direct`/`blocked` pin و `detail` sanitize
شدند؛ ErrorKind/exit تازه ساخته نشد. مستندات §۴.۲/§۷.۱/§۱۰ به‌روز شدند.
**checkها:** `gofmt -l` خالی؛ `go vet ./...` و `go build ./...` سبز؛
`go test -count=1 ./internal/contract/... ./internal/control/...` و full
`go test -count=1 ./...` سبز (acceptance ۱۱۵s)؛ `-race` contract/control سبز.
بازبینی مستقل **Ready with findings** بود؛ پنج یافتهٔ جزئی رفع و با تأیید
متمرکز همان reviewer بسته شدند. **معوق تا C/D:** restore-to-stopped و
cross-validation نوع/دلیل خطا؛ helper در حالت خطا به‌صورت محافظه‌کارانه
`missing` (unverified) گزارش می‌شود. **next:** C/D/F/G تا verdict `Ready`
شدن R16-A قفل‌اند؛ runtime واقعی TUN هنوز وجود ندارد.

#### R16-C — سرویس TUN (`internal/tun`, hidden `__tun-service`)

**وابستگی:** R16-A و R16-B. **نتیجه:** سرویس جدا که TUN/routes را می‌سازد،
TCP را به SOCKS لوپ‌بک می‌دهد، DNS/53 را مستقیم و UDP غیرDNS را بلاک می‌کند،
بدون هیچ سیاست مقصدی.

- config ثابت §۱۰.۵: `rl-tun0`, MTU، gatewayهای تأییدشده، routeهای نیمه،
  sniffing، routing به `rl-tun-socks`/`rl-tun-dns`/`rl-block`؛ log error/access
  خاموش.
- lifecycle: start core تازه در هر enable؛ stop کامل در disable؛ lease
  `/run/routelatch-tun/lease.json` برای restart همان boot؛ `/run` در boot پاک
  می‌شود و auto-enable قبل از login وجود ندارد؛ core در process restart نمی‌شود.
- control socket `0600` + peer uid + فقط `enable|disable|status` + listener
  لوپ‌بک؛ هیچ arg دلخواه.
- stop ترتیب TUN→core→route/link؛ خطای پاک‌سازی گزارش شود؛ orphan route/link
  تست منفی.
- `internal/singbox/config.go`: در حالت TUN `route.default_interface` معادل
  نسخهٔ pin‌شده اضافه شود (پس از تأیید R16-A) و از import پذیرفته نشود.
- tests: fake core/control برای lifecycle و config؛ gated TUN integration با
  fixture لوپ‌بک؛ بدون تغییر شبکهٔ پیش‌فرض در `go test ./...`.

**check:** unit tests + gated `RL_TUN_TEST=1` روی محیط مجاز؛ route/link cleanup؛
no destination log؛ dual-stack.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-C — انجام شد):** سرویس جدا در `internal/tun/`
و hidden `__tun-service` پیاده شد: config ثابت (`rl-tun0`، MTU 1500،
gatewayهای `198.18.0.1/15`/`fc00::1/64`، نیمه‌ها، sniffing `http,tls`،
`logLevel/access: none`، `autoOutboundsInterface=auto`)، TCP→SOCKS لوپ‌بک،
DNS/53 مستقیم و UDP غیر53 بلاک؛ fresh core در هر enable، teardown با ترتیب
down→stop→remove و cleanup گزارش‌شده؛ control socket `0600` با peer-uid و فقط
`enable|disable|status`؛ lease با boot_id و rebuild؛ `internal/singbox`
additive `DefaultInterface` (فقط از config تولیدی، نه import).
**checkها:** gofmt/vet/build سبز؛ full `go test -count=1 ./...` سبز (acceptance
۱۱۸s)؛ `-race` روی `internal/tun` و `cmd/routelatch` سبز؛ gated
`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1` در کانتینر دورانداختنی **PASS**
(۱.۶s؛ link/route واقعی، sniffing TLS/HTTP+IPv6، UDP غیر53 zero-datagram،
SIGKILL→lease rebuild، disable cleanup؛ بدون تغییر هاست).
بازبینی مستقل **Ready with findings** بود؛ هشت یافته رفع و آخرین latch
(Start+Stop ناموفق) پس از تأیید متمرکز بسته شد. **معوق تا D/G:** `DefaultInterface`
به engine wire نشده؛ socket unit/`tun setup` (G) باید `routelatch-tun.socket` را
وصل کند چون disable process را خارج می‌کند؛ SIGTERM عمداً lease را
`desired=on` نگه می‌دارد برای rebuild؛ DNS-direct در C دوباره runtime نشد
(شاهد A). **next:** R16-D.

#### R16-D — یکپارچگی engine: enable/disable، ماندگاری و bypass

**وابستگی:** R16-B/C. **نتیجه:** engine config/status/ops و مدل اجرا TUN را
به‌عنوان پوشش می‌شناسد و dialهای خودش loop نمی‌کنند.

- `Config.TunEnabled` از CLI/tray؛ auto-enable پس از start/restart/Login اگر
  helper سالم است؛ نبود helper → warning و TUN off، بدون fail کل proxy.
- شروع: اگر desired و mode غیر stopped، engine اول interface فیزیکی/bypass
  خودش را تنظیم می‌کند، سپس سرویس TUN را پیش از listenerها با آدرس SOCKS
  پیکربندی‌شده بالا می‌آورد (پنجرهٔ blackhole کوتاه)؛ شکست TUN مانع listener
  readiness نمی‌شود ولی status/tray error می‌دهد. `status.ready` فقط
  listener-based می‌ماند. اگر mode stopped و TUN از crash فعال است، اول disable
  و سپس مدیریت عادی؛ شکست disable خطای روشن است. اگر bind listener پس از
  فعال‌شدن TUN شکست بخورد، engine باید TUN را disable کند؛ در غیر این صورت
  supervisor/CLI مسیر recovery را نشان می‌دهد.
- stop/Quit/uninstall: اول disable TUN؛ شکست → عملیات متوقف شود؛ `mode stopped`
  TUN را می‌بندد و در stopped اجازهٔ enable نمی‌دهد؛ preference فقط با `tun off`
  پاک می‌شود؛ mode switch TUN را restart نمی‌کند و sweep معمولی D13 را اجرا
  می‌کند؛ تغییر آدرس SOCKS فقط با disable/re-enable.
- egress bypass مشترک: direct/probe/fetch/resolver و embedded-Xray pool dial
  به interface فیزیکی؛ loopback مستثنا؛ kernel <5.7 → `unsupported`. یک
  controller یک‌بار در start ثبت شود و فقط در TUN active bind کند؛ بعد از
  disable روی dial عادی اثر نداشته باشد.
- restart engine: TUN سرویس/route می‌ماند، اتصال‌ها fail-closed؛ engine جدید
  adopt/disable می‌کند؛ supervisor restart طبق R13 دست‌نخورده.
- doctor/status: helper installed/missing/incompatible، service error، DNS
  direct/UDP blocked، conflict، desktop-proxy overlap، all-direct warning؛
  target SOCKS کهنه → disable/re-enable، نه تغییر بی‌صدا؛ بدون مقصد.

**check:** unit/fake برای enable/stop/quit/restart/persistence؛ gated TUN
end-to-end با loopback pool/direct/probe/refresh؛ شمارندهٔ loop=0؛ no orphan
TUN پس از Quit/SIGTERM.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-D — انجام شد):** runtime واقعی C در control
wire شد: startup با bypass→TUN→listener، stop/Quit/mode disable-first،
adoption/marker supervisor، egress controller مشترک برای direct/probe/fetch/
resolver و embedded-Xray pool، sidecar `DefaultInterface` فقط از config تولیدی،
status/doctor واقعی و stale-target. fail-closed: پوشش crash-left که خاموش‌شدنش
اثبات نمی‌شود، با bypass فعال و warning باز می‌شود؛ abort فقط در stopped یا وقتی
bypass هم ممکن نیست. بودجهٔ opهای tun/mode ۶۰s و client ۶۵s با ctx کامل.
**checkها:** gofmt/vet/build سبز؛ full `go test -count=1 ./...` سبز (acceptance
~۱۱۸s)؛ `-race` control/tun/egress/engine/app/cmd؛ gated
`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1` در کانتینر دورانداختنی **PASS**
(TUN before listeners، non-loopback peer + gated refresh، pool loop counter ۰،
Quit/SIGTERM بدون orphan؛ بدون تغییر هاست). بازبینی مستقل **Ready with
findings**؛ هشت یافته + دامنهٔ fail-closed startup رفع و با تأیید متمرکز بسته
شدند. **معوق/محدود:** R-28 (تغییر interface در runtime) بدون watcher؛
socket/unit و `tun setup` در G؛ helper/unit نصب واقعی gated در G/H؛ helper
گیرکرده به‌صورت `unavailable`+`tun_conflict` گزارش می‌شود. **next:** R16-E.

#### R16-E — CLI و Terminal menu

**وابستگی:** R16-B/D. **نتیجه:** `routelatch tun status|on|off` با JSON/exit
مستند و `tun setup|uninstall` privileged/CLI-only.

- `cmd/routelatch/tun.go` + `execute.go`/usage؛ `tun status|on|off` به opها؛
  `tun setup|uninstall` با sudo، idempotent، ownership marker، refusal unit
  غیرمالک؛ پیام‌های روشن برای helper/kernel/systemd.
- `cmd/routelatch/menu.go`: آیتم TUN coverage با status/on/off/help؛ نصب helper
  فقط نمایش دستور `sudo routelatch tun setup` (D28).
- تست CLI: exit codeها، JSON additive، stopped/unsupported/state_locked،
  idempotency setup با fake systemctl/paths، بدون لمس manager واقعی.
- README/`deploy/README.md` در R16-G به‌روزرسانی می‌شوند؛ در این task فقط
  command surface.

**check:** `go test ./cmd/routelatch/...`؛ run واقعی `--json` روی محیط مجاز؛
help/usage؛ no secret/destination.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-E — انجام شد):** `routelatch tun status|on|off`
روی opهای موجود با JSON/exit مستند §۷.۲؛ `tun setup|uninstall` فقط CLI/ممتاز با
root+SUDO_UID، marker/ownership، `--force`، پیام‌های kernel/systemd/`/dev/net/tun`،
unit/socket/config و کپی root-owned در `/usr/libexec/routelatch/`، idempotent و
stop-before-delete؛ منوی TUN با status/on/off/help و نمایش فقط دستور setup
(D28)؛ usage/help. اجرای واقعی ایزوله: status exit 0 (`off`، helper missing)،
`on` exit 7 `tun_helper_unavailable`، setup غیرroot exit 9؛ بدون تغییر هاست.
**checkها:** gofmt/vet/build؛ `go test ./cmd/routelatch/...` ۲.۳۵s؛ full
`go test -count=1 ./...` سبز (acceptance ۱۱۸.۶s)؛ `-race` بسته‌های تغییرکرده.
بازبینی مستقل **Ready with findings**؛ E-scope بدون blocking. **معوق به G:**
`/run` socket dir بعد از boot (DirectoryMode/root:root 0700)، سخت‌گیری
mode&022/owner و converge، `/proc/self/exe` به‌جای path، `LookPath` برای
systemctl، و تأیید نصب/readiness/boot واقعی. **معوق به D/G قبل از F/H:** `tun off`
با helper غایب باید wish را پاک کند (اکنون internal/1). `reason:tun_setup_not_root`
باید typed/مستند شود یا حذف؛ پیام/uid uninstall و docs §۱۰.۴ force semantics
اصلاح شوند. `--socks` (پیش‌فرض `127.0.0.1:8318`) پذیرفته شد؛ G می‌تواند از
config مشتق کند. **next:** R16-F.

#### R16-F — tray: Coverage menu و آیکن رنگ‌دار

**وابستگی:** R16-B/D. **نتیجه:** toggle/status TUN در tray و رنگ/حالت آیکن،
بدون منطق دوم.

- `internal/trayui/action.go`: `ActionTunEnable/ActionTunDisable` (یا toggle) و
  mapping به op؛ `allActions` و تست mapping؛ labelها sanitize.
- `internal/trayui/menu.go`: زیرمنوی Coverage با وضعیت on/off/starting/error،
  helper missing، DNS direct/UDP blocked warning؛ actionهای نامعتبر disabled.
- `internal/trayui/types.go`: `Status.Tun` از `StatusData`؛ snapshot/fingerprint.
- `internal/app/tray.go`: `trayStatusIcon` حالت‌های TUN active/error/desired-off
  با رنگ/علامت متمایز؛ تست تمایز رنگ‌ها و عدم تصادم؛ tooltip امن.
- رفتار تأیید: enable (تغییر پوشش سیستم) و disable (کاهش پوشش) سیاست مشخص و
  تست‌شده؛ بدون مقصد/URL در label/notification.
- GNOME/Wayland و tray hostهای دیگر همچنان محدودیت R-16 را دارند.

**check:** `go test ./internal/trayui/... ./internal/app/...`؛ gated واقعی KDE
روی محیط مجاز؛ اسکرین‌شات/رفتار icon و toggle.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-F — انجام شد (کد؛ KDE گیت‌شده)):** `Status.Tun`
از `StatusData.Tun` (state/desired/helper/dns/udp/ipv6/last_error/detail و
warningهای شناخته‌شده) با `Known=false` برای payload قدیمی و fingerprint شامل آن؛
زیرمنوی **Coverage** با state/desired/helper/interface/خطای امن و زیرمنوی
warnings (DNS direct، UDP blocked، conflict، all-direct، desktop overlap، …)؛
`ActionTunEnable`/`ActionTunDisable` به `tun.enable`/`tun.disable` با تأیید
دو مرحله‌ای و job، disabled با دلیل برای stopped/engine نامعتبر/helper
missing/incompatible/state فعال یا درحال‌گذار (disable در stopped و برای
پاک‌کردن wish باز می‌ماند)؛ label/notification بدون مقصد/URL (interface فقط با
شکل نام مجاز). آیکن ۲۲px badge مستقل TUN active/error/pending/desired-off با
رنگ/علامت و tooltip امن (`TUN on|off|error`) دارد؛ تغییر TUN بدون rebuild روی
دادهٔ یکسان، tray را به‌روز می‌کند. `go test ./internal/trayui/... ./internal/app/...`
سبز؛ full `go test -count=1 ./...` سبز (acceptance ۱۱۷.۵s)؛ `-race` trayui/app
سبز؛ `-count=20` trayui سبز. `-count=20` app یک‌بار در cleanup یک تست lifecycle
(بدون ارتباط با tray) با `TempDir ... bad file descriptor` شکست خورد؛ همان الگو
(به‌همراه شکست‌های process-teardown) روی کپی تمیز HEAD `c678f20` هم بازتولید شد،
پس به این milestone نسبت داده نمی‌شود. **اجرانشده/گیت:** KDE واقعی، اسکرین‌شات
icon و toggle میزبان اجرا نشد (مجوز این جلسه نبود)؛ R-16
(GNOME/Wayland/tray host) بدون تغییر. بازبینی مستقل F **Ready with findings**
بود؛ یافته‌های docs/controller/warnings/app/test رفع و با تأیید متمرکز بسته
شدند (به‌جز KDE که گیت محیطی است). **next:** R16-G (setup امن/packaging/docs).

#### R16-G — setup ممتاز، packaging و مستندات

**وابستگی:** R16-C/D/E. **نتیجه:** `tun setup` یک‌باره امن و قابل حذف؛ بسته
همچنان بدون unit/privileged payload؛ مستندات/بسته سازگار.

- `internal/tun/setup` (یا معادل): نوشتن unit/socket/config/root ownership،
  `systemctl daemon-reload/enable/start socket`، readiness، rollback؛
  `uninstall` فقط مالک را پاک می‌کند و اول disable. setup باید یک کپی
  root-owned از باینری در `/usr/libexec/routelatch/` بگذارد و unit همان را
  اجرا کند؛ هرگز باینری قابل‌نوشتن کاربر را با `CAP_NET_ADMIN` اجرا نکند
  (`BindReadOnlyPaths` روی فایل کاربر کافی نیست). `RuntimeDirectory` با
  مالکیت uid برای lease/socket لازم است.
- بررسی امنیتی: کپی root-owned باینری در `/usr/libexec/routelatch/`،
  permissionها، socket `0600`/peer uid، عدم پذیرش arg دلخواه، hardening unit
  (از جمله `/dev/net/tun`)، log بدون مقصد.
- packaging: `scripts/check-package.sh` همچنان «هیچ unit/postinst در بسته» را
  تأیید کند؛ `tun setup` تنها سازندهٔ unit است؛ README/packaging/README/
  deploy/README/CONTRIBUTING و docs/README به‌روزرسانی شوند؛ release notes
  فقط اگر batch منتشر شد.
- مستندات کاربر: پیش‌نیاز Linux ≥5.7/systemd/CAP_NET_ADMIN، DNS مستقیم، UDP
  بلاک، ECH، همهٔ کاربران host، fail-open window، و recovery روشن: `tun off`
  نیازمند engine است، ولی `sudo routelatch tun uninstall`/`systemctl stop
  routelatch-tun.service` مسیر مستقل است.
- migration/upgrade: config additive، بکاپ/restore، نبود unit قبلی؛ uninstall
  هیچ state/داده کاربر را حذف نکند.

**check:** `check-package.sh`, `check-artifact.sh` (بدون تغییر payload)؛
idempotent setup/uninstall با fake manager؛ gated نصب واقعی فقط روی محیط مجاز.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-G — انجام شد):**
HEAD هنگام شروع `c575d6d` بود و تغییرات G عمداً unstaged/uncommitted در working
tree مانده‌اند تا بازبینی مستقل روی همان درخت انجام شود. `internal/tun/setup` حالا `/etc/tmpfiles.d/routelatch-tun.conf` (root-owned، خط
`d /run/routelatch-tun 0755 <uid> - -`) را می‌نویسد و با
`systemd-tmpfiles --create` اعمال می‌کند؛ socket unit `DirectoryMode=0755` و
service `RuntimeDirectoryMode=0755` دارد. باینری از `/proc/self/exe` کپی
می‌شود و `systemctl`/`systemd-tmpfiles` با مسیر `LookPath` اجرا می‌شوند.
`statSafe`/`ensureDir` مالکیت root و نبود symlink را نگه می‌دارند و modeهای
unit/config/tmpfiles `0644`، binary `0755` و دایرکتوری‌ها `0755` را حتی با
محتوای یکسان همگرا می‌کنند؛ `mode&022` در فایل‌های نصب‌شده صفر است. setup پس
از `enable --now` تا socket واقعی `0600` و مالک uid مجاز آماده نشود موفق
نمی‌شود و در شکست فایل‌های قبلی/وجود‌ونبود، mode/owner دایرکتوری runtime و
حالت enable قبلی socket را rollback می‌کند. `uninstall` اول socket را
disable/stop و بعد service را متوقف می‌کند و فقط unit/socket/config/tmpfiles/
helper و lease/socket مالک را پاک می‌کند؛ `allowed_uid` دیگر ۰ گزارش نمی‌شود.
`reason:tun_setup_not_root` حذف شد (خطای CLI-only بدون detail، بدون ErrorKind
تازه)؛ usage متن حذف config/binary را روشن می‌کند و `--socks` پیش‌فرض
`127.0.0.1:8318` مستند است. unit با `DevicePolicy=closed` و allow صریح
`/dev/net/tun`/`null`/`zero`/`random`/`urandom` سخت‌تر شد. README،
packaging/README، deploy/README، CONTRIBUTING، docs/README، contracts §۱۰ و
architecture §۹ به‌روزرسانی شدند؛ بسته همچنان هیچ unit/tmpfiles/helper/postinst
ندارد و `tun setup` تنها سازنده است.
**checkها:** gofmt/vet/build سبز؛ full `go test -count=1 ./...` سبز
(acceptance ۱۱۸.۲s)؛ `-race` setup/cmd سبز؛ `scripts/build.sh` +
`package.sh` + `check-package.sh` + `check-artifact.sh` در `DIST` ایزوله
(`/tmp/opencode/rl-dist`) برای چهار معماری PASS و payload بدون unit؛
`systemd-analyze verify` روی unitهای تولیدشده PASS؛ gated در کانتینر
Docker/systemd دورانداختنی privileged و netns ایزوله: `tun setup` موفق،
socket `0600`/uid ۱۰۰۰ و دایرکتوری `0755`/uid ۱۰۰۰، setup دوم
`changed=false`، boot/restart دایرکتوری و socket را از tmpfiles بازساخت،
`tun on` لینک/route دو-stack را ساخت و `tun off` پاک کرد، توقف مستقل
`socket`+`service` بدون engine لینک را برداشت، و `tun uninstall` همهٔ فایل‌های
مالک را حذف کرد و config/state کاربر را نگه داشت. یک شکست عمدی `enable`
(با wrapper محلی) rollback فایل‌ها/دایرکتوری و disable سوکت را نشان داد و پس
از حذف تزریق، setup دوباره موفق شد. container حذف شد؛ هیچ نصب/تغییر هاست انجام
نشد. بازبینی مستقل G **Ready with findings** بود؛ JSON قرارداد setup
(`tmpfiles`/`allowed_uid`)، architecture/doctor، unit-as-owner و chmod
دایرکتوری‌های مشترک رفع و با تأیید متمرکز بسته شدند. **محدود:** KDE/Wayland،
پذیرش A17 و review نهایی در H؛ نصب واقعی فقط در همان محیط disposable آزموده
شد و روی هاست اجرا نشد. **next:** R16-H.

#### R16-H — پذیرش A17 و بازبینی نهایی

**وابستگی:** R16-A..G. **نتیجه:** A17 با شاهد اجرایی و review مستقل.

- سناریوی کامل: `tun setup` → `tun on` در targeted → app بدون proxy (TLS/HTTP/IP)
  → mode all-proxy/all-direct/stopped → DNS/53/UDP/QUIC → IPv6 → engine kill/restart
  → tray icon/menu → `tun off`/Quit → `tun uninstall`.
- fail-closed: kill engine، TUN/route باقی، TCP refuse؛ restart بازیابی؛
  restart سرویس/lease؛ SIGKILL و route cleanup؛ پنجرهٔ fail-open ثبت.
- leak/counter: pool empty/dead روی مقصد تأییدشده → خطا نه direct؛ localhost/LAN
  direct؛ DNS سیستم بدون تغییر؛ zero UDP leak؛ zero loop؛ zero destination log.
- persistence: restart app/service/Login؛ helper missing → warning نه silent.
- network change: تغییر interface پیش‌فرض/route (در محیط مجاز) رفتار مستند
  R-28 را نشان دهد؛ تا `tun off/on` هیچ loop/leak بی‌صدا نباشد.
- platform: فقط amd64/arm64 ادعا؛ kernel/systemd matrix مستند؛ Windows/Android
  خارج از دامنه.
- review مستقل کل change (C/D/F/G) با guidance مربوط؛ یافته‌های مادی رفع و
  effects دوباره بررسی؛ verdict/limits در همین بخش.

**check نهایی:** `go build ./...`، `go vet ./...`، `go test -count=1 ./...`،
acceptance پیش‌فرض offline، gated `RL_TUN_TEST=1` روی محیط مجاز، package
checks، و گزارش passed/failed/not-run. انتشار فقط طبق `AGENTS.md` و پس از
گیت‌های release.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-H — انجام شد؛ A17 = Accepted with limits):**
- H-TUN روی `7ff128c`: **158/158 PASS**، 0 fail؛ شامل setup/on/off/uninstall،
  modeها، TLS/HTTP/IP و sniffing، IPv4/IPv6، DNS/53 v4 و IPv6 (UDP/TCP),
  UDP/QUIC غیر53 بلاک، D13 sweep، engine kill/restart، service restart/lease،
  SIGKILL fail-open (۰٫۶۰۵–۱٫۳۹۰s)، Quit، persistence، R-28 (on-link),
  localhost/LAN، D21 canary، zero orphan؛ StartLimit 20/300 و recovery مستند؛
  دو-engine/peer، socket/link witness و sidecar دیراضافه PASS.
- H-Tray روی `7ff128c` (Plasma/X11، data-dir ایزوله، بدون helper): real
  helper-missing/off/error و `tun on` exit 7؛ fake-status (visual-only)
  active/starting/conflict/incompatible/unknown، confirmation/cancel/stale،
  D21، آیکن/رنگ‌ها. **آزمون‌نشده:** TUN-active واقعی روی هاست (نصب helper مجاز
  نبود؛ بعداً در ۲۰۲۶-۱۱-۲۷ روی یک هاست Plasma/X11 PASS شد — H-TRAY-HOST)،
  Wayland/GNOME، pointer/hover؛ **panel contrast بعداً (۲۰۲۶-۱۱-۲۷) روی
  BreezeDark PASS شد** و فقط محدودیت light-theme باز است (پایین را ببینید).
- checkها: `go build`/`go vet`/`go test -count=1 ./...` روی `7ff128c`؛ package
  checks در isolated DIST (هیچ unit/tmpfiles/helper/postinst) و gated tests؛
  CI `45974444673` روی `7ff128c` سبز.
- **review:** final code review findings (سه blocking: peer ownership، socket/
  link witness، sidecar late-add) رفع و با تأیید متمرکز بسته شدند؛ قرارداد
  `tun off` همسایه هم رفع/تأیید شد؛ H validator **Accepted with limits**.
- **limits (ثبت‌شده و به‌روزشده ۲۰۲۶-۱۱-۲۷):** fail-open error/icon visibility
  NOT RUN (در بازبینی VPN-خاموش، status در gap فقط block/timeout شد و on جعلی
  نداد)، Login/autostart auto-enable NOT RUN، tray TUN-active واقعی نیازمند نصب
  helper بود (بعداً در ۲۰۲۶-۱۱-۲۷ روی یک هاست Plasma/X11 PASS شد — H-TRAY-HOST)،
  Wayland/GNOME، DNS-through-pool و UDP (R16-I/J)، D21 debug
  caveat، arm64 runtime. **panel contrast در ۲۰۲۶-۱۱-۲۷ روی BreezeDark PASS شد**
  و فقط محدودیت light-theme دارد (به‌روزرسانی panel contrast را ببینید). R-28
  on-link و off-link (با warning) تأیید شد؛ start-limit recovery هم PASS است.
- **بازبینی ۲۰۲۶-۱۱-۲۷ (VPN هاست خاموش):** ایزوله‌بودن کانتینر (بدون
  interface/route وابسته به VPN) و H 158/158، R16-I DoH/fail-closed و R16-J
  latency/exit دوباره تأیید شدند؛ هیچ نتیجهٔ قبلی تغییر نکرد. شاهد:
  `spike/tun/VPN-OFF-RECHECK.md` + `spike/tun/evidence/recheck-vpn-off-2026-11-27/`.
- **انتشار (۲۰۲۶-۱۱-۲۷):** تگ annotated `v1.2.0` (object
  `cda1fe352a2b1144633415f8b3071b2dcf542382`) روی `a8ee4d3` در هر دو remote
  push شد؛ CI `a8ee4d3` (attempt 2) سبز؛ `Release` `45985695347` موفق؛ Release
  عمومی `v1.2.0` (id `460485888`، بدون draft/prerelease) با ۱۷ دارایی
  (۴ tarball، ۴ `.deb`، ۴ spec، ۴ RPM و `SHA256SUMS`) منتشر شد:
  <https://github.com/m-hosseinpour/routelatch/releases/tag/v1.2.0>.
  body با «RouteLatch v1.2.0 — opt-in TUN coverage» شروع می‌شود. انتشار طبق
  مجوز ایستادهٔ `AGENTS.md` و پس از CI/package gates انجام شد.
- **next:** R16-I/J research انجام شد (`Ready for decision`) و تصمیم مسیر در
  D31/D32 ثبت شد. R16-J-1 در ۲۰۲۶-۱۱-۲۸ قرارداد/پذیرش pilot UDP را نوشت
  (`contracts.md §۱۱`)، بازبینی مستقل آن **Ready** و در ۲۰۲۶-۱۱-۲۹ با شرط
  پوشش حداکثری **تأیید شد**؛ R16-J-2 در همان تاریخ مسیر UDP را در engine و
  frontend پیاده کرد و بازبینی **Ready** گرفت؛ R16-J-3 در ۲۰۲۶-۱۱-۳۰ مسیر TUN،
  `tun.configure` و flush را پیاده و runtime-verified کرد (جزئیات/checkها در
  «کار جاری»)؛ R16-J-4 در همان تاریخ transport/exit و ماتریس payload را پیاده و
  runtime-verified کرد (`Ready with findings`)؛ R16-J-5 در ۲۰۲۶-۱۱-۳۰ نمونهٔ
  واقعی pool را اجرا کرد ولی عبور UDP را نشان نداد (۰/۱۰؛ شاهد
  `spike/tun/R16-J-5-REAL-POOL.md`). **R16-J-6 در ۲۰۲۶-۱۱-۳۰ ماتریس A18 را
  ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد و A18 پذیرفته شد؛ R16-J کامل است.**
  R16-I-1 (DNS) در ۲۰۲۶-۱۲-۱۹ با D80/A25 تأیید شد و A..F آن در ۲۰۲۶-۱۲-۲۱ با
  fixture محلی پیاده/اثبات و Ready شدند؛ G مستندات (`93fed5c`/`d9b469b`) نهایی و
  بازبینی‌شده است (`Ready with findings`؛ non-blocking minors بسته شد) و تست مستقل
  offline در `6eaaf5c` سبز شد؛ `v1.29.0` (minor؛ همراه D81/A26 ادغام‌شده در
  `6eaaf5c`) در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد. نمونهٔ واقعی pool فقط در R16-J-5 مجاز بود و
  اجرا شد (بدون شاهد عبور).

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-H/R-28 post-release — انجام شد؛ v1.2.1 منتشر شد):**
- **بازبینی پس از انتشار (rev `899b036`):** R-28 off-link از نظر ایمنی PASS بود
  (fail-closed، بدون direct/loop) ولی `status`/`tun status` همچنان clean و
  `pool list` سالم می‌ماند؛ شکاف نمایش وضعیت ثبت شد.
- **رفع (`cd1c848` + `2d4da2a`):** `status.warnings` سطح بالا پس از یک dial
  ناموفق مسیر تأییدشده با kind `exit_unreachable` برای ۶۰ ثانیه متن ثابت
  `recent approved egress dial failed; traffic remains fail-closed with no direct fallback`
  را نشان می‌دهد؛ اولین dial موفق pool پاکش می‌کند. `handshake_rejected`/`timeout`
  عمداً ثبت نمی‌شوند (از شکست/stall مقصد قابل تفکیک نیستند). هیچ تغییر
  health/ranking/cooldown/routing یا persistence ندارد؛ `tun status` و پوشش tray
  فقط coverage باقی می‌مانند و این warning را نشان نمی‌دهند.
- **review:** بازبینی مستقل پس از محدودکردن به `exit_unreachable` PASS شد؛
  تست‌های attribution کلاس‌های حذف‌شده را پوشش می‌دهند:
  `TestOverBroadTransportKindsDoNotSetEgressWarning`،
  `TestDestinationFailuresDoNotSetEgressWarning`، TTL/clear/health/no-persist و
  `TestPrintStatusPrintsEgressWarning`.
- **اجرای off-link روی `2d4da2a`:** ۳۶ PASS / ۰ FAIL / ۰ NOTRUN؛ warning پس از
  dial ناموفق ظاهر شد، در ۶۲٫۱s غایب بود، با dial موفق (۴۲۹ms) پاک شد، در
  `tun off/on` داخل TTL ماند و ایمنی fail-closed/بدون loop برقرار بود.
- **H addendum rerun (VPN خاموش):** ۱۴ PASS / ۲ NOTRUN؛ IPv6 DNS/53 (UDP/TCP)
  و package checks PASS. **start-limit recovery PASS است** (۲۰/۳۰۰ قطعی، سپس
  `start-limit-hit`، و `reset-failed` + socket start بازیابی می‌کند)؛ ردیف
  backlog آن کهنه بود و حذف شد. R-28 off-link اکنون با warning PASS است.
  fail-open in-gap status visibility همچنان NOT RUN است: فراخوانی‌های status در
  gap block/timeout می‌شوند و on جعلی گزارش نشد.
- **محدودیت:** timeout واقعی dial به exit از stall مقصد قابل تفکیک نیست و عمداً
  ثبت نمی‌شود؛ warning در حافظهٔ فرآیند است و با restart از بین می‌رود؛ فقط یک
  break shape و amd64/headless آزموده شد؛ `tun status`/tray آن را نشان نمی‌دهند.
- **شاهد:** commit `d36361b` و addendum در
  `spike/tun/POST-RELEASE-VERIFICATION.md` (+
  `spike/tun/evidence/post-v1.2.0-verification-2026-11-27/`).
- **check این جلسه:** docs-only؛ `git diff --check`؛ هیچ تست محصول اجرا نشد.
- **انتشار (`v1.2.1`، ۲۰۲۶-۱۱-۲۷):** تگ annotated
  `0361006377656a70af94b4fd40401fadc4c2a7ba` روی `d90e17a` در هر دو remote push
  شد؛ CI `d90e17a` (run `46037851906`) سبز؛ `Release` `46038540738` موفق؛ Release
  عمومی `v1.2.1` (id `460876153`، بدون draft/prerelease، منتشرشده در
  ۲۰۲۶-۱۱-۲۷T۱۷:۱۰:۱۱Z) با ۱۷ دارایی (۴ tarball، ۴ `.deb`، ۴ spec، ۴ RPM و
  `SHA256SUMS`) منتشر شد:
  <https://github.com/m-hosseinpour/routelatch/releases/tag/v1.2.1>.
  body با «RouteLatch v1.2.1 — R-28 status warning» شروع می‌شود. رفع روی
  `cd1c848`+`2d4da2a` با شاهد `d36361b` است و `v1.2.0` تاریخی است.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (H-TRAY-HOST — انجام شد؛ TUN-active واقعی روی هاست PASS با limits):**
- **نصب helper واقعی (`pkexec … tun setup --socks 127.0.0.1:45691`): PASS.** unitها،
  باینری، config و tmpfiles با مالک root ساخته شدند؛ socket فعال `0600` با uid
  1000 و `tun status` مقدار `helper=installed` داد.
- **tray واقعی `Enable…` + confirm: PASS.** `Coverage: on · desired on`،
  `Interface: rl-tun0`، badge سبز RGB `46,160,67` و tooltip `TUN on`؛ وضعیت فعال
  `state=on/desired=true`؛ `rl-tun0` با `198.18.0.1/15` و `fc00::1/64` و
  نیم‌مسیرهای v4/v6؛ default route و DNS hash وای‌فای بدون تغییر؛ پنجرهٔ فعال ≈۱s
  و هیچ ترافیک عمومی.
- **tray واقعی `Disable…` + confirm: PASS.** link حذف شد، `state=off/desired=false`
  و آیکن off.
- **Restore: PASS.** routeهای IPv4/IPv6 و `ip rule` بایت‌به‌بایت برابر baseline؛
  sha256 `/etc/resolv.conf` بدون تغییر.
- **Uninstall: PASS.** unitها/فایل‌ها/tmpfiles/socket/link حذف شدند؛
  `/etc/routelatch` و `/usr/libexec/routelatch` خالی با `pkexec rmdir` هم حذف شدند.
- **ایزولاسیون:** instance زندهٔ RouteLatch دست‌نخورده ماند (PIDهای جدید
  `2970371/2970384/2970399/2970416` پیش و پس یکسان؛ PIDهای قدیمی پیش از هر تغییر
  میزبان به‌صورت خارجی restart شده بودند).
- **limits (ثبت‌شده):** رویدادهای منو از طریق D-Bus ارسال شدند، نه کلیک فیزیکی
  pointer/panel؛ در این اجرا screenshot پنل گرفته نشد؛ یک هاست/یک session؛ هیچ
  ترافیک عمومی نه فرستاده شد و نه اثبات شد؛ Wayland/GNOME، Login/autostart و
  runtime arm64 همچنان آزمون‌نشده‌اند.
- **شاهد:** `spike/tun/H-TRAY-HOST.md` و
  `spike/tun/evidence/h-tray-host-2026-11-27/`؛ evidence commit `39c6c4f`
  (اجرای محصول روی `6f51554`). این commit فقط مستندات است.
- **check این جلسه:** docs-only؛ `git diff --check`؛ هیچ تست محصول اجرا نشد.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (panel contrast — انجام شد؛ BreezeDark PASS، محدودیت light-theme):**
- **BreezeDark واقعی (Plasma 6.6.7/X11، scale 1.25، Papirus-Dark، پنل `#202326`): PASS.**
  کمترین contrast هستهٔ آیکن **4.21:1** (بدنهٔ آبی)، white mark **15.79:1**،
  off ring **14.48:1** و badgeها **4.68–6.25:1**؛ stateهای helper-missing/off،
  error/desired-on و fake off/error/active/starting/conflict همه ≥3:1. صفحه در
  طول اجرا قفل بود؛ شاهد، محتوای پنجرهٔ panel در X11 است نه screenshot دسکتاپ.
- **محدودیت light-theme:** یک composite **مصنوعی** (نه اجرای واقعی light theme)
  نشان داد white mark/core روی `#eff0f1` **1.14:1** و روی `#fcfcfc` **1.03:1**
  است (زیر 3:1)؛ بدنهٔ آبی 3.28/3.65، off ring 1.05/1.06، starting badge 2.21/2.46
  و on/error روی `#eff0f1` 2.96/2.95 (مرزی). silhouette قابل‌تشخیص می‌ماند چون
  white mark و ring داخل بدنهٔ آبی محصورند (white-vs-blue 3.75:1، ring-vs-blue
  3.44:1). هیچ رندر واقعی Breeze-Light، translucency، hover یا theme recoloring
  آزموده نشد و **هیچ تغییر محصول** انجام نشد؛ رفع light-theme نیازمند رنگ‌های
  theme-aware است و خارج از این verification می‌ماند.
- **شاهد:** `spike/tun/PANEL-CONTRAST.md` و
  `spike/tun/evidence/panel-contrast-2026-11-27/`؛ commits `3616d11` (اولیه) و
  `9f89518` (addendum مصنوعی light-panel). این commit فقط مستندات است.
- **backlog:** «contrast پنل» با همین محدودیت بسته شد؛ TUN-active واقعی host
  بعداً در همان تاریخ روی یک هاست Plasma/X11 PASS شد (H-TRAY-HOST بالا)؛ بقیهٔ
  موارد backlog (Wayland/GNOME، Login/autostart، fail-open in-gap، arm64،
  D21 debug) باز و آزمون‌نشده‌اند.

#### R16-I — DNS-through-pool و switch مستقل (D80/A25؛ طرح ۲۰۲۶-۱۲-۱۹ تأییدشده؛ R16-I-1A..F پیاده/اثبات‌شده با fixture محلی و Ready؛ G مستندات نهایی/بازبینی‌شده؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد)

**وابستگی:** R16-A برای واقعیت‌های TUN، و R16-H برای پذیرش فاز اول. این task
**بخشی از A17 نیست** و تا verdict آن، رفتار DNS مستقیم/UDP بلاک دست‌نخورده
است. تصمیم D30 مرجع است.

**نتیجه:** مشخص شود DNS از pool چطور و با چه تضمین‌هایی انجام می‌شود؛ یک
switch مستقل (`dns_via_pool` یا نام نهایی) فقط مسیر DNS را عوض کند، نه mode،
نه routing مقصد و نه پوشش TUN. اگر شواهد کافی نبود، verdict `Blocked`/`Not
verified` ثبت شود؛ پیاده‌سازی ناقص یا fallback مستقیم بی‌صدا مجاز نیست.

**پرسش‌های تحقیق (پیش از کد):**

- transport: DoH/DoT/DNS-over-TCP از طریق exit؛ کدام exitها پشتیبانی می‌کنند؛
  bootstrap resolver بدون وابستگی به DNS سیستم؛ loop با TUN؛ رفتار با IPv6.
- policy: همهٔ queryها یا فقط دامنه‌های تأییدشده؛ رابطه با targeted/all-proxy/
  all-direct؛ pool خالی/مرده → خطای روشن DNS، نه direct؛ cache/retry و سقف
  latency؛ DNS سیستم همچنان تغییر نکند.
- switch: کلید مستقل config + CLI (`config set` یا `tun dns ...`)، پیش‌فرض
  امن، رفتار در restart/backup، و اینکه tray فقط status/switch داشته باشد یا
  نه؛ عملیات متنی در CLI بماند (D28).
- D21: no query/domain in log/state/tray؛ exit فقط resolver را می‌بیند؛
  resolver عمومی/خصوصی و trust boundary مستند شود.
- سازگاری: DNS مستقیم فعلی، captive portal، resolver محلی، DoH مرورگر و
  hostname resolution برنامه‌ها؛ اگر switch خاموش است، رفتار فاز اول عیناً.

**پیاده‌سازی (فقط پس از verdict و تصمیم جدا):** DNS path در سرویس TUN/engine،
انتخاب exit و fail-closed، status/CLI/switch، تست‌های fixture و canary D21.

**check:** گزارش verdict، transport/exit matrix، تست DNS با pool سالم/مرده،
switch off/on، عدم تغییر DNS سیستم، no loop/leak، صفر مقصد در log/state.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-I — research انجام شد؛ verdict `Ready for decision`):**
DoH از مسیر exit موجود با Xray pin کار می‌کند (A/AAAA و IPv4/IPv6 upstream؛ exit فقط
TLS می‌بیند) و با exit مرده fail-closed و بدون direct fallback است. DoT در Xray
pin‌شده client-native نیست؛ DNS-over-TCP کار می‌کند ولی query در exit plaintext
است. **گپ اصلی:** policy فعلی `targeted` resolver تأییدنشده را direct می‌فرستد؛
switch به exception صریح DNS-egress در engine نیاز دارد. systemd-resolved/
`127.0.0.53`، DoH مرورگر، captive portal و split DNS بدون تغییر system DNS (که
ممنوع است) پوشش داده نمی‌شوند. D21: `logLevel: none` الزامی می‌ماند. شاهد:
`spike/tun/R16-I-DNS-RESEARCH.md` + `spike/tun/evidence/r16i-2026-11-27/`.
**تصمیم‌های لازم:** scope (approved-only/all)، pool DNS در all-direct، resolver
trust/bootstrap (پیشنهاد IP-literal DoH از کاربر، بدون default)، exception
engine، live-switch vs `tun off/on`، wording پوشش. implementation تا تصمیم/
قرارداد جدید شروع نمی‌شود.

**تصمیم کاربر ۲۰۲۶-۱۱-۲۷ (D31):** DNS-through-pool اول design/contract است، نه
کد؛ هیچ کد محصول و هیچ تغییر رفتار DNS تا تأیید پیشنهاد و یک milestone
پیاده‌سازی جدا مجاز نیست و v1.2.0 DNS مستقیم می‌ماند. **next:** R16-I-1
(design/contract، بدون کد)؛ شروع آن درخواست/تأیید کاربر می‌خواهد.

**به‌روزرسانی ۲۰۲۶-۱۲-۰۷ (R16-I-1 — پیشنهاد design/contract نوشته شد؛ design-only و pending تصمیم):**
پیشنهاد کامل در `docs/r16-i-1-dns-through-pool.md` است: ماتریس گزینه‌ها (DNS
مستقیم، DNS/UDP از pool، FakeIP، DoH/DoT)، توصیهٔ **DoH از مسیر TCP موجود pool با
forwarder متعلق به engine** و سوئیچ مستقل از mode/`udp_mode`، exception صریح
DNS-egress برای truthful بودن در `targeted`/`all-direct`، fail-closed با SERVFAIL و
بدون direct fallback (به‌جز پنجرهٔ مستند R-25 در restart سرویس TUN که DNS
uncaptured ممکن است direct شود؛ engine crash همچنان fail-closed است)، مدل additive
config/CLI/status/warning، ماتریس شکست، پذیرش
پیشنهادی A-DNS (تأییدنشده)، migration/rollback و محدودیت‌های پوشش (systemd-resolved/
stub، DoH مرورگر، captive portal، split DNS). هیچ کد محصول، تست، DNS، سرویس یا
شبکه تغییر نکرد؛ `docs/research.md` snapshot تازه لازم نداشت. **تصمیم‌های باز:**
scope (همه/approved-only)، resolver (IP-literal DoH بدون default)، opt-in surface،
fallback policy، رفتار `all-direct`، per-app، live switch، حفاظت listener محلی،
status shape و PolicyVersion. **پیاده‌سازی تا تأیید کاربر و milestone جدا شروع
نمی‌شود.**

**به‌روزرسانی ۲۰۲۶-۱۲-۱۸؛ اصلاح‌شده ۲۰۲۶-۱۲-۱۹ (R16-I-1 — تحقیق جامع و اصلاح بازبینی مستقل؛ design proposal به‌روز؛ همچنان pending تصمیم و بدون کد):**
گزارش کامل `spike/tun/R16-I-2-DNS-RESEARCH.md` و شاهد اصلاح‌شده
`spike/tun/evidence/r16i2-2026-12-19/` (reproducer: `spike/tun/r16i2/run.sh`)
verdict `Ready for decision` دارد. نسخهٔ اولیهٔ ۲۰۲۶-۱۲-۱۸ پس از audit رد شد
(شبکهٔ غیرinternal، pin اثبات‌نشدهٔ Xray، ادعای نادرست single-attempt در
HTTP/2، شبیه‌سازی غیردقیق TCP systemd) و اصلاحات در اجرای ۱۹-۱۲ اعمال شدند:
`--internal` bridge با `resolv.conf` فقط loopback، ساخت Xray از ماژول pin‌شده
با SHA/build provenance، fixture `doh-goaway` (یک connection/SERVFAIL)، و
`probe.py` با `SO_BINDTOIFINDEX`/unbind مطابق source systemd v261 (excerpt در
شاهد). شواهد runtime: DoH از pool با HTTP/2/TLS 1.3، IPv4/IPv6، IP-SAN/no-SNI
و رد wrong SAN؛ NXDOMAIN/NODATA/TC/EDNS/TCP retry؛ concurrency؛ fail-closed
exit/forwarder مرده با صفر direct؛ hostname resolve در exit؛ DoT prototype؛
`Proxy:nil` در برابر env-proxy decoy؛ پوشش systemd: IPv4 UDP bypass مستقیم،
IPv6 UDP recapture در DoH، TCP reset؛ و LAN resolver bypass. **محدودیت‌ها:**
relay متعلق به سرویس TUN و `tun.configure` زنده اجرا/اثبات نشدند (prototype با
static redirect مستقیم به loopback forwarder بود)؛ systemd daemon واقعی و
resolver/exit عمومی اجرا نشدند. **اصلاح معماری:** چون `freedom.redirect` در
helper فعلی ثابت است، `tun.configure` باید target را به relay متعلق به سرویس TUN
بدهد و DNS mode/target در lease ذخیره شود؛ dead-route و restart/adopt باید
fail-closed شروع کنند. proposal با توصیهٔ **بدون cache**، EDNS/ECS/validation،
D31 revision برای hostname-via-exit در صورت انتخاب، و ۱۶ تصمیم باز به‌روز شد.
`docs/research.md` هم بخش اصلاح‌شده گرفت. هیچ کد محصول، تست محصول، DNS سیستم،
سرویس، TUN یا شبکهٔ host تغییر نکرد؛ container/network/workdir پاک شدند.
**checkها:** `gofmt`؛ `go build`/`go vet`؛ `py_compile`؛ `bash -n`؛ harness
کامل exit 0؛ پاک‌سازی و جست‌وجوی secret/private. **تصمیم‌های باز (تاریخی):** ۱۶ مورد
proposal؛ به‌ویژه ۱۳ (systemd/D15-D29) و ۱۶ (single-attempt). **next (تاریخی):**
پاسخ کاربر به تصمیم‌ها و سپس contract/milestone پیاده‌سازی جدا.

**به‌روزرسانی ۲۰۲۶-۱۲-۱۹ (R16-I-1 — طرح و هر ۱۶ تصمیم تأیید شدند؛ D80/A25؛ docs-only؛ رکورد تاریخی پیش از پیاده‌سازی):**
کاربر در جلسهٔ «شروع و ادامهٔ کار DNS تا پایان» پیشنهاد
`docs/r16-i-1-dns-through-pool.md` و هر ۱۶ تصمیم تحقیق §۳ را به‌صورت توصیه‌شده
تأیید کرد (resolver فقط IP-literal DoH بدون default و بدون hostname-via-exit/
D31 revision؛ D15/D29 بدون تغییر و بدون systemd-resolved integration؛ DoH-only؛
EDNS `min(client,1232)`/TC/no ECS/document client ECS؛ transport تک‌تلاش با
Go 1.27 `NewClientConn`+`ClientConn.RoundTrip`، `Proxy:nil`، dial سفارشی،
body یک‌بارمصرف، تست GOAWAY/REFUSED_STREAM). تصمیم‌ها/قرارداد/پذیرش در
`requirements.md` (D80/A25)، `contracts.md §۱۲` و `architecture.md §۳/§۹` ثبت
شدند؛ کد/تست/رفتار محصول تغییر نکرد و DNS مستقیم می‌ماند. **check:** docs-only؛
grepهای consistency و `git diff --check`. **محدودیت‌ها/گام بعد:** milestone
پیاده‌سازی جدا (واحد جدا برنامهٔ تفصیلی را می‌نویسد)؛ relay لوپ‌بک سرویس TUN،
swap زندهٔ `tun.configure` و lease-adopt در کد محصول وجود ندارند و باید با
fixture محلی/loopback در همان milestone اثبات شوند؛ verification فقط local
fixtures/loopback containers است و resolver عمومی/real-exit probe ندارد؛
سازگاری lease/helper قدیمی (`readLease` فیلد ناشناخته را نادیده می‌گیرد) باید
fail-closed طراحی/اثبات شود؛ `config set dns.resolver` مسیر apply/invalidation
صریح forwarder لازم دارد؛ TUN با `engine.external` سازگار نیست و DNS-through-pool
این exclusion را به ارث می‌برد؛ backup فعلی فقط `State` است و Config
(resolver/switch) در backup/restore نیست (R-43). هیچ کار باز v1 وجود ندارد؛
R16-I-1 تنها کار باز R16 است.

**به‌روزرسانی ۲۰۲۶-۱۲-۱۹ (R16-I-1 — milestone پیاده‌سازی تعریف شد؛ approved؛ وضعیت آن تاریخ پیش از پیاده‌سازی):**
واحدهای پیاده‌سازی در بخش `R16-I-1` پایین‌تر تعریف شدند
(`R16-I-1A..G`؛ ترتیب `A → (B ∥ D) → C → E → F → G`). طرح/قرارداد همچنان
تأییدشده بود و پیاده‌سازی هنوز آغاز نشده بود؛ DNS مستقیم رفتار فعلی می‌ماند و verification این
milestone فقط fixture محلی/کانتینر لوپ‌بک با مجوز محیط است (بدون resolver عمومی
یا real-exit probe).

**به‌روزرسانی ۲۰۲۶-۱۲-۱۹ (R16-I-1 — رفع یافته‌های بازبینی پیش‌پیاده‌سازی؛ docs-only؛ approved؛ رکورد تاریخی پیش از پیاده‌سازی):**
بازبینی مستقل pre-implementation طرح/پلن (commits `e104194`/`c575e46`) verdict
`Ready with findings` داد؛ همهٔ یافته‌ها در محدودهٔ D80/A25 و بدون بازکردن
تصمیم‌ها اعمال شدند: D60 و اجرای دوبارهٔ `sudo routelatch tun setup` برای
helper root-owned؛ یادداشت‌های `§۱۲ supersedes` در §۱۰.۳–§۱۰.۵ و مالکیت
هم‌ترازی با R16-I-1D؛ relay همیشه bindشده برای عمر core/inert خاموش و رفتار
شکست bind؛ resolver نامعتبر persistشده fail-closed؛ جایگاه `status.warnings` و
نگاشت state TUN off/stopped/external؛ path پیش‌فرض DoH؛ نسخه‌کشی helper/lease با
توکن `desired` خارج از `on|off`؛ سطوح D21 شامل `diagnose`/`doctor`/helper
diagnostics؛ و unmap/`0.0.0.0/8` در validation. هیچ کد/تست/رفتار محصول، DNS
سیستم، سرویس یا شبکه تغییر نکرد. **check:** grepهای consistency و
`git diff --check`؛ **next:** R16-I-1A.

**به‌روزرسانی ۲۰۲۶-۱۲-۲۱ (R16-I-1 — پیاده‌سازی/اثبات A..F و مستندات G؛ آمادهٔ بازبینی/تست مستقل نهایی و انتشار minor):**
واحدهای A تا F پیاده، بازبینی و با verdict `Ready` بسته شدند: A (`82ca93f`، رفع `cb516f2`)، B (`c88f3aa`، رفع `e78399c`)، D (`34f0565`، رفع `a428586`)، C (`7807153`، اصلاح `81aea48`، `c4ae9a5`)، E (`0fa982b`، رفع `7360855`) و F (`aab549c`، اصلاح harness `694f987`، تازه‌سازی شاهد `c4da76d`؛ commit پشتیبان تست `75e64de`). اثبات runtime F فقط با fixture محلی/کانتینر `--internal` و `resolv.conf` لوپ‌بک انجام شد: `spike/tun/evidence/r16i3-2026-12-21/matrix.tsv` ۳۴۰ PASS/۰ FAIL/۰ BLOCKED در گروه‌های S0–S9، `90-full-go-test.txt` و `RESULTS.md`؛ `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` روی ۳۴ پکیج سبز است؛ گیت‌های `internal/tun` (`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1`)، `internal/acceptance` (`RL_ACCEPT_DNS_TEST=1`) و تست‌های offline tray نیز سبز شدند. **محدودیت‌ها (ثبت صادقانه نه شکست پنهان):** systemd-resolved/LAN/app-DoH فقط شبیه‌سازی source-faithful‌اند؛ پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 محدودیت است نه fail-closed؛ tray GUI اجرا نشد و فقط offline-unit آزموده شد؛ سازگاری helper قدیمی با fixture/seam آزموده شد؛ probeهای گذار به `rl-tun0` bound بودند؛ D21 در schema موجود (نام نمایشی pool در state/backup) طبق تصمیم مستند رفتار می‌کند. **G (docs-only؛ `93fed5c`/`d9b469b`):** `docs/usage.md`، `docs/security.md`، `docs/contracts.md` (فقط وضعیت/زبان/منو؛ معنای §۱۲ دست‌نخورده)، `docs/architecture.md`، `docs/README.md`، `README.md`، `docs/release-readiness.md` و سرصفحهٔ `docs/r16-i-1-dns-through-pool.md`؛ یادداشت آیندهٔ انتشار طبق D60 باید بخش دقیق `## Post-install / migration commands` را با `sudo routelatch tun setup` برای کاربران TUN موجود (root-owned helper با upgrade جایگزین نمی‌شود؛ همان user/unit/data-dir و گام‌های اختیاری علامت‌دار) داشته باشد. **checkهای G:** grepهای consistency (`A25`، `D80`، `§۱۲`/`§12`، `R16-I-1A..G`، نبود وضعیت کهنه در بخش‌های باز/قدم بعد، بخش D60)، `git diff --check` و اسکن D21/secret/مسیر شخصی. **بازبینی/تست مستقل نهایی (۲۰۲۶-۱۲-۲۳):** بازبینی مستقل نهایی `d9b469b`+`6eaaf5c` verdict `Ready with findings` داد (بدون یافتهٔ blocking؛ پنج minor غیر-blocking در commit نهایی مستندات بسته شدند). تست مستقل در `6eaaf5c` (offline؛ بدون host/network/DNS/live): overlay setup؛ `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛ `CGO_ENABLED=0 go build ./...` و `go vet ./...` exit 0؛ full suite با CI overlay GOFLAGS سه بار: run1 33 ok/1 fail/5 no-test (flake `TestStalePoolEndpointProposalIsRedactedAndRecheckable` — `${expires_at}` fractional digits matched `8443`؛ isolated rerun PASS)، run2 33 ok/1 fail/5 no-test (flake شناخته‌شدهٔ `TestSessionBusHandshakeHonoursDeadline/tray_probe`؛ isolated rerun PASS)، run3 34 ok/0 fail/5 no-test سبز؛ `CGO_ENABLED=1 go test -race -count=1 ./internal/diagnostics ./internal/control ./internal/proposals ./internal/probes` 4/4 ok. **D81/A26:** `1ad1665` پیاده‌سازی، `9b198ba` رفع یافته‌ها، رکورد `818d673`؛ بازبینی `Ready` و با تأیید کاربر پیش از انتشار در `6eaaf5c` روی main ادغام شد؛ scope `v1.29.0` (minor) شامل DNS-through-pool و D81/A26 است. **انتشار (۲۰۲۶-۱۲-۲۳):** `v1.29.0` روی commit `3060e15` با annotated tag `b37364a8…` و heading دقیق D60 منتشر شد؛ CI `51423747090`، Release `51425028593` (id `495164993`، ۱۷ دارایی) و بررسی checksum/tarball موفق بودند. **قدم بعد:** ندارد.

#### R16-I-1 — milestone پیاده‌سازی DNS-through-pool (D80/A25؛ approved؛ تعریف‌شده ۲۰۲۶-۱۲-۱۹؛ A..F انجام و Ready؛ G مستندات نهایی/بازبینی‌شده؛ منتشرشده با `v1.29.0` در ۲۰۲۶-۱۲-۲۳)

**وضعیت:** طرح/قرارداد `docs/r16-i-1-dns-through-pool.md` و `docs/contracts.md §۱۲`
با D80/A25 تأیید شده و این milestone فقط توالی، مالکیت فایل‌ها، دروازه‌ها و
checkها را تعیین می‌کند؛ **جزئیات رفتار و قرارداد تکرار نمی‌شود** و مرجع
`contracts.md §۱۲.۱–§۱۲.۸` و `requirements.md` A25 است. هیچ کد/تست/رفتار محصول،
DNS سیستم، سرویس، firewall یا شبکهٔ host در تعریف این milestone تغییر نکرد.
verification runtime این milestone فقط fixture محلی/loopback-container است؛
resolver عمومی یا real-exit probe نیست (پلهٔ گیت‌شدهٔ جدا با مجوز صریح). هر واحد
پس از پیاده‌سازی، `gofmt`/build/vet و تست‌های هدفمند/مرتبط خود را اجرا می‌کند و
**بازبینی مستقل و تست مستقل** پیش از پذیرش آن ثبت می‌شود؛ یافتهٔ مادی یا شکست
دروازه به همان واحد برمی‌گردد و بی‌صدا ضعیف نمی‌شود.

**وضعیت اجرا (به‌روزرسانی ۲۰۲۶-۱۲-۲۳):** A..F پیاده، بازبینی و Ready شدند و G
مستندات (`93fed5c`/`d9b469b`) نهایی و بازبینی‌شده است؛ بازبینی مستقل نهایی
`d9b469b`+`6eaaf5c` verdict `Ready with findings` داد (non-blocking minors در commit
نهایی مستندات بسته شدند) و تست مستقل offline در `6eaaf5c` سبز شد (جزئیات در
به‌روزرسانی بالاتر)؛ شاهد F (۳۴۰ PASS/۰ FAIL/۰ BLOCKED با fixture محلی و full suite
۳۴ پکیج) و محدودیت‌ها بالاتر ثبت‌اند؛ D81/A26 (`1ad1665`/`9b198ba`، رکورد `818d673`)
در `6eaaf5c` ادغام شد؛ `v1.29.0` (minor؛ همراه بخش D60) در ۲۰۲۶-۱۲-۲۳ روی `3060e15` منتشر شد.

**ترتیب و مالکیت فایل‌های مشترک:**

```text
R16-I-1A ──► R16-I-1B (forwarder) ──┐
    │                               ├──► R16-I-1C (engine/pool/control) ──► R16-I-1E (CLI/tray) ──► R16-I-1F (runtime proof/acceptance) ──► R16-I-1G (docs/release)
    └───────► R16-I-1D (TUN service)┘
```

- **A** تنها مالک `internal/contract/*` و `internal/store/*` (و هم‌ترازی متن
  enum pin‌شده در `docs/contracts.md §۱۰.۲/§۱۰.۵` با §۱۲.۵) است؛ هر تغییر
  بعدی contract/schema باید به A برگردد، نه ویرایش موازی.
- **B** فقط بستهٔ جدید `internal/dnsforwarder/` را می‌سازد/می‌تستد.
- **D** فقط `internal/tun/*` (سرویس، control/client، route/core/xrayconfig،
  lease، relay جدید و تست‌های واحد TUN) و هم‌ترازی متن زندهٔ `docs/contracts.md
  §۱۰.۳–§۱۰.۵` (control/lease/rule target) را تغییر می‌دهد؛ `internal/contract` را
  ویرایش نمی‌کند و typeها را از A می‌گیرد.
- **C** فقط `internal/control/*` (ops/protocol/status/tun/udp/service)،
  `internal/engine/*` و `internal/pool/*` را تغییر می‌دهد؛ از API بستهٔ B و
  client/کنترل D استفاده می‌کند و `internal/tun/*`/`internal/contract/*` را
  ویرایش نمی‌کند. C بعد از B و D شروع می‌شود تا هر دو seam آماده باشند.
- **E** فقط `cmd/routelatch/*` و `internal/trayui/*` را تغییر می‌دهد.
- **F** فقط فایل‌های جدید تست/fixture/harness گیت‌شده و شواهد را اضافه می‌کند؛
  یافتهٔ محصول به واحد مالک (A–E) برمی‌گردد.
- **G** فقط مستندات زنده/انتشار/گزارش را به‌روز می‌کند.

- **R16-I-1A — قرارداد، config/state schema و resolver validation.**
  **فایل‌ها:** `internal/contract/state.go` (فیلدهای additive
  `DNSViaPool` بدون `omitempty` و `DNSResolver` با `omitempty`؛ schema روی `2`)،
  `internal/contract/dns.go` جدید (parser/validator resolver و enumهای ثابت
  `DNSMode`/`DNSActual`/`DNSState`/`DNSResolverState`، warningهای ثابت §۱۲.۵ و
  شکل `status.dns` بدون هیچ فیلد URL)، `internal/contract/tun.go` (بسط
  `TunDNSMode` به `direct|pool|unavailable` و type/قرارداد capability نسخهٔ
  helper/کنترل مصرفی C/D)، تست‌های `internal/contract`/`internal/store` و تست
  رگرسیون sanitizer import؛ هم‌ترازی متن enum pin‌شده در `contracts.md §۱۰.۲/§۱۰.۵`
  با §۱۲.۵. **رفتار:** config قدیمی `false`/خالی decode کند و store فایل config
  با resolver غایب/نامعتبر persistشده را رد نکند؛ `dns_resolver` فقط
  DoH با IP-literal (IPv4 یا IPv6 bracket) و port/path اختیاری طبق §۱۲.۲؛ path
  خالی یا `/` = `/dns-query` و query string (حتی خالی) رد؛ IP پیش از قوانین
  IPv4 با `Unmap`/normalize شود (`::ffff:a.b.c.d`) و hostname/userinfo/fragment/
  query/loopback/link-local/unspecified (`0.0.0.0/8`, `::`)/multicast/zoned رد؛
  TLS verification روشن بدون insecure/credential/CA خصوصی؛
  `state.json`/State هیچ query/cache/URL/مقصد نمی‌گیرد؛ backup فعلی فقط `State`
  است و Config را دست نمی‌زند. **check:** `gofmt`؛ overlay `go build ./...` و
  `go vet ./...`؛ `go test -count=1 ./internal/contract ./internal/store`؛
  جدول URL معتبر/نامعتبر (path پیش‌فرض/سفارشی، query رد) و edgeهای unmap
  (`::ffff:127.0.0.1`، `::ffff:0.0.0.1`، `0.1.2.3` از `0.0.0.0/8`، link-local،
  multicast، zoned)، decode فایل قدیمی/معتبرنشده، JSON backup/restore (Config
  دست‌نخورده)، سکن status/warning برای URL/query. **پوشش:** A25 #1/#11/#12
  (نیمهٔ schema/status)؛ `§۱۲.۶` ردیف resolver غایب/نامعتبر و migration/backup/
  downgrade؛ `§۱۲.۸`. **بازبینی/تست مستقل الزامی** (قرارداد عمومی و config
  ذخیره‌شده).

- **R16-I-1B — بستهٔ forwarder DoH (`internal/dnsforwarder`).**
  **فایل‌ها:** فقط بستهٔ جدید `internal/dnsforwarder/` (forwarder، transport DoH،
  parser/wire DNS، listener loopback UDP+TCP و تست‌های fixture محلی). **رفتار:**
  listener فقط حلقهٔ loopback روی port موقت، فقط source loopback، سقف
  size/concurrency/queue/rate و timeout کران‌دار ۳–۴s؛ DoH `POST` به path
  پیکربندی‌شدهٔ resolver طبق §۱۲.۲ با
  `Content-Type`/`Accept: application/dns-message`، HTTP/2 (HTTP/1.1 فقط اگر
  negotiate شود)، بدون cookie/credential/userinfo/query/fragment و بدون redirect،
  فقط HTTP 200 با media type درست؛ `http.Transport` اختصاصی با **`Proxy:nil`** و
  dial تزریقی (exception از C)، TLS verification با system roots،
  ServerName=resolver host و IP-literal → IP SAN/بدون SNI؛
  **تک‌تلاش** با Go 1.27 `Transport.NewClientConn` + `ClientConn.RoundTrip` و
  body یک‌بارمصرف (`GetBody=nil`)، بدون retry خودکار HTTP/2 و بدون تلاش روی
  resolver/exit دیگر (اتصال شکست‌خورده برای query بعدی تازه می‌شود)؛ rewrite ID
  به `0`، اعتبارسنجی کامل پاسخ (ID=0/QR/sections/یک question منطبق) و بازگردانی
  ID، SERVFAIL برای question معتبر در شکست، عدم forward/cache پاسخ
  malformed/mismatched؛ حفظ qtype/rcode/authority/additional؛ UDP EDNS تا
  `min(client,1232)` با TC=1 حداقلی روی overflow، حفظ wire options و بدون
  افزودن ECS (forwarding ECS کلاینت مستند)؛ قاعدهٔ FORMERR/drop query
  malformed/short با تست pin؛ TCP framing دو‌بایتی، سقف پیام، idle timeout و
  نوشتن سریال‌شده؛ **هیچ cache‌ای** (هر query به upstream)؛ cancel/close
  in-flight هنگام shutdown؛ هیچ log/error حاوی URL/query/destination/exit.
  **check:** `gofmt`؛ overlay build/vet؛ `go test -count=1 ./internal/dnsforwarder`
  و `-race`؛ fixture محلی IP-SAN/گواهی غلط/no-SNI، redirect/status/media-type بد،
  timeout، malformed/mismatched ID/question، NXDOMAIN/NODATA، EDNS/TC/TCP retry،
  IPv4/IPv6، تزریق GOAWAY/REFUSED_STREAM (یک اتصال/تلاش و SERVFAIL)، decoy
  `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` با صفر hit، سقف‌ها/flood، دو query
  یکسان با دو hit upstream (بدون cache) و اسکن D21 log/error. **پوشش:** A25
  #2/#3/#4/#5/#10/#12؛ `§۱۲.۶` ردیف‌های NXDOMAIN/NODATA، malformed/mismatch،
  TLS/IP SAN، IPv6/exit بدون IPv6، timeout، EDNS، no-cache. **بازبینی/تست
  مستقل الزامی** (TLS/fail-closed/عدم replay).

- **R16-I-1C — exception DNS-egress در engine/pool و lifecycle کنترل.**
  **فایل‌ها:** `internal/engine/*` (dial resolver از pool با exception صریح؛
  `routing.Policy.Decide`/فیلتر approved-destination دست‌نخورده)،
  `internal/pool/*` (dial/fence/selection فعلی بدون تغییر health/ranking/cooldown
  یا replay؛ فقط resolver IP و selector جاری)، `internal/control/protocol.go`،
  `ops_dns.go` جدید، `ops_status.go` (config/status/doctor)، `ops_tun.go`
  (normalizer/tunWarnings/helper capability)، `service.go` (commit/snapshot/sweep/
  routeKeep و DNS-53 special case حفظ شود), `udp.go`/`ops_udp.go` فقط در حد seam
  مشترک؛ تست‌های همان بسته‌ها. **رفتار:** `dns status [--json]`، `dns on|off`؛
  `dns on` resolver و capability سرویس TUN را پیش از commit اعتبارسنجی می‌کند
  (resolver غایب/نامعتبر `invalid`/usage error؛ external فعال
  `unsupported`/`dns_pool_unsupported`)، `dns off` همیشه موفق؛
  `config set dns.resolver` مسیر apply/invalidation **صریح** دارد (نه write
  عمومی `configSet`) و ورودی نامعتبر را رد می‌کند و `config get` می‌تواند resolver
  را نشان دهد؛ `dns_via_pool` فقط از `dns on|off` عوض می‌شود و هیچ مسیر config
  bypass نمی‌سازد؛ `dns on` با TUN خاموش/stopped فقط wish را ذخیره می‌کند،
  `actual=direct`/`state=off` و warning `dns_pool_requires_tun` می‌دهد و listener
  نمی‌سازد؛ **startup/reconcile/status resolver غایب/نامعتبر persistشده:** store
  config را load می‌کند و فایل را رد نمی‌کند؛ با desired=pool روی TUN فعال TUN قاعدهٔ
  pool/relay را نصب می‌کند (هرگز direct)، forwarder برای هر query SERVFAIL می‌دهد و
  `status.dns` `actual=unavailable`/`state=error` با warning ثابت
  `dns_resolver_missing`/`dns_resolver_invalid` نشان می‌دهد؛ با TUN فعال forwarder
  loopback را شروع و target/mode را در `tun.enable`/`tun.configure` می‌فرستد؛
  تغییر resolver قاعده/relay را نگه می‌دارد، in-flight را cancel و upstream را
  می‌بندد، `state=applying` و SERVFAIL در swap می‌دهد بدون پنجرهٔ direct؛ خاموشی
  TUN/stopped/Quit listener/target را می‌بندد و قاعده را direct/حذف می‌کند (اگر
  disable تأیید نشد forwarder زنده می‌ماند و عدم‌قطعیت گزارش می‌شود)؛ engine crash
  با TUN روشن قاعدهٔ pool/lease را نگه می‌دارد و `dns_pool_unavailable`/
  `actual=unavailable` می‌دهد (relay SERVFAIL نمی‌سازد)؛ `engine.external` فعال
  `dns on` را رد و desired=pool ذخیره‌شده را `actual=unavailable`/`state=error` با
  `dns_pool_unsupported` نشان می‌دهد (TUN refusal به ارث می‌رسد)؛
  `targeted` warning `dns_pool_unapproved_visible`، `all-proxy` بدون warning،
  `all-direct` مجاز با warning `dns_pool_all_direct` و نیاز pool قابل‌استفاده
  (در نبودش fail-closed)، `stopped` بدون مسیر؛ تغییر mode/selector/exit/policy
  queryهای upstream/in-flight DNS را cancel/invalidate می‌کند ولی `PolicyVersion`
  را بالا نمی‌برد و اتصال‌های غیرDNS را نمی‌بندد؛ `status.dns` authoritative با
  فیلدهای ثابت §۱۲.۵ (بدون `warnings`) و `since` فقط زمان runtime؛ warningهای DNS
  فقط در `status.warnings` سطح بالا و doctor همان شرایط را می‌خواند؛
  `status.tun.dns` همان `direct|pool|unavailable` و `tun_dns_direct` فقط وقتی
  actual واقعاً direct است؛ normalizer مقدار ناشناخته را به direct پنهان نمی‌کند؛
  نگاشت pin‌شدهٔ state (`desired=direct`→`actual=direct,state=off`؛ desired=pool با
  TUN off/stopped→`actual=direct,state=off` + `dns_pool_requires_tun`؛
  external→`actual=unavailable,state=error` + `dns_pool_unsupported`)؛ همهٔ
  warningها/`last_error` فقط شناسهٔ ثابت و بدون URL/query/domain/exit. **check:** `gofmt`؛ overlay
  build/vet؛ `go test -count=1 ./internal/engine ./internal/pool
  ./internal/control ./internal/routing` و `-race` روی engine/pool/control؛
  تست‌های lifecycle با fake TUN client + forwarder/DoH fixture محلی و dial
  تزریقی: on/off/status، apply hook برای `config set dns.resolver`، resolver
  change/swap، mode/selector/exit change بدون PolicyVersion bump و دست‌نخورده‌بودن
  routeKeep/اتصال‌های غیرDNS، استقلال از `udp_mode` و DNS/53 special case،
  all-direct، `engine.external`، resolver غایب/نامعتبر persistشده در startup/
  reconcile/status (SERVFAIL/صفر direct/قاعدهٔ pool)، نگاشت state برای TUN
  off/stopped/external و جایگاه warning در `status.warnings`، crash/cleanup/
  unconfirmed disable، warningها و normalizer، backup/restore و اسکن D21
  log/status/state/backup/diagnose/doctor. **پوشش:** A25
  #1/#3/#5/#6/#7 (نیمهٔ کنترل)/#8/#9/#10 (کنترل)/#11؛ `§۱۲.۶` ردیف‌های
  switch off/TUN off/stopped، resolver غایب/نامعتبر، pool/exit مرده، resolver
  change، engine crash، all-direct، external engine، mode change. **بازبینی/تست
  مستقل الزامی** (lifecycle/fail-closed/D13/D21).

- **R16-I-1D — سرویس TUN: relay loopback، redirect ثابت، swap زنده و
  lease/adopt/سازگاری helper.** **فایل‌ها:** `internal/tun/xrayconfig.go`
  (دو outbound ثابت `rl-tun-dns-direct` و `rl-tun-dns-relay` با `redirect` ثابت
  به relay سرویس؛ builder مسیر با UDP mode + DNS mode؛ dead-route builder حفظ
  DNS mode)، `internal/tun/core.go`، `route.go` (atomic swap قاعدهٔ DNS و UDP
  در همان replace-all/swaps و rollback/flush موجود)، `service.go` (enable/disable/
  adopt/statusLocked/capability)، `lease.go`، `control.go` و `client.go`
  (فیلدهای DNS، loopback-only validation، capability/version check و
  `DisallowUnknownFields`) و `internal/tun/dnsrelay.go` جدید؛ تست‌های واحد TUN.
  **رفتار:** خاموش = core همیشه هر دو outbound ثابت `rl-tun-dns-direct` و
  `rl-tun-dns-relay` را دارد، قاعدهٔ port 53 به direct می‌رود و سرویس سوکت‌های
  relay loopback UDP+TCP را برای عمر core bind و target را در lease ثبت می‌کند؛
  در حالت خاموش relay inert است (drop/refuse بدون parse/forward/log)؛ اگر bind
  relay در enable/adopt شکست بخورد core/TUN شروع نمی‌شود و هیچ fallback به direct
  نیست؛ روشن + TUN فعال = relay خام loopback UDP+TCP روی port موقت (فقط source
  loopback، سقف size/concurrency/rate، بدون دانش resolver/policy و بدون
  parse/log query؛ target غایب/مرده یا mode=direct → drop/refuse و هرگز direct)؛
  `tun.enable`/`tun.configure` فقط loopback target معتبر و `dns_mode=direct|pool`
  می‌گیرند (config ریشه‌دار `tun.json` فیلد resolver دلخواه نمی‌گیرد)؛ swap زنده
  port 53 را بین `rl-tun-dns-direct` (خاموش) و `rl-tun-dns-relay` (pool) عوض
  می‌کند و جدول UDP/dead-route را در همان swap حفظ می‌کند و dead-route بعدی DNS
  mode را حفظ می‌کند؛ `tun enable` mode/target مطلوب DNS را در اولین build حمل
  می‌کند؛ با هر start/adopt سوکت‌های relay تازه bind و target lease به‌روزرسانی
  می‌شود و اگر pool مطلوب باشد قاعده همان ابتدا به relay نصب می‌شود (target
  کهنه/مرده تا reconfig → timeout/failure، هرگز direct)؛ `dns off` forwarder را
  می‌بندد و relay را inert و قاعده را direct می‌کند؛ TUN off/stopped/Quit
  relay را می‌بندد و مسیر حذف می‌شود؛ **سازگاری fail-closed lease/helper:** lease
  DNS pool با توکن `desired` خارج از `on|off` (مثلاً `on-pool`) نوشته می‌شود تا
  `readLease` helper قدیمی آن را رد/رها کند و lease فاز اول `desired=on` می‌ماند؛
  کنترل جدید با DNS خاموش فیلدهای DNS را حذف می‌کند تا helper قدیمی فاز اول کار
  کند و `bad_request` helper قدیمی برای فیلد جدید `unsupported`/
  `dns_pool_unsupported` می‌شود؛ helper جدید فیلدهای DNS حذف‌شده را فقط وقتی
  legacy/فاز اول می‌پذیرد که lease/desire نیاز pool نداشته باشد وگرنه fail-closed
  می‌ماند؛ `status.tun.dns` مقدار واقعی `direct|pool|unavailable` و capability را
  گزارش می‌کند؛ lease/status/relay/helper output هیچ resolver URL/query/exit
  ندارد. **check:** `gofmt`؛ overlay build/vet؛ `go test -count=1 ./internal/tun`
  و `-race`؛ تست‌های outbound/redirect سند xray، ماتریس route برای هر `udp_mode`
  × هر DNS mode × dead/alive، fake core برای configure/swap بدون restart core،
  relay non-loopback/سقف‌ها/target مرده/no-log/inert خاموش، شکست bind relay
  (عدم شروع core/TUN و نبود fallback direct)، rebind و به‌روزرسانی lease در
  start/adopt، ماتریس lease/adopt/restart (pool مطلوب با engine غایب/زنده)،
  سازگاری lease با `readLease` helper قبلی (رد شدن `desired` pool)، new engine +
  old helper با DNS خاموش (فاز اول کار کند) و با pool مطلوب (`bad_request` →
  `dns_pool_unsupported`)، new helper + old engine بدون فیلد DNS و با pool
  requirement (fail-closed)، اسکن D21 lease/status/log/diagnostics. **پوشش:** A25
  #1/#2 (نیمهٔ TUN/relay)/#6/#7/#8/#10/#13-جزء؛ `§۱۲.۶` ردیف‌های TUN service
  crash/restart (پنجرهٔ ~۱٫۲s R-25 به‌عنوان limit ثبت می‌شود، نه PASS
  fail-closed)، version skew، engine crash، dead target، switch off/TUN off.
  **بازبینی/تست مستقل الزامی** (fail-closed/lease/helper compatibility).

- **R16-I-1E — CLI، منوی ترمینال، tray و help/wording.** **فایل‌ها:**
  `cmd/routelatch/execute.go`، `commands.go`، `help.go`، `menu.go` (و فایل
  فرمان `dns` جدید در صورت نیاز)؛ `internal/trayui/types.go`، `backend.go`،
  `menu.go`، `action.go`، `controller.go` و تست‌های همان بسته‌ها. **رفتار:**
  CLI `routelatch dns status [--json]`، `dns on|off`،
  `config set dns.resolver https://<ip>[:port]/<path>` و `config get`؛
  `dns on` resolver/capability را پیش از commit می‌سنجد و resolver غایب/نامعتبر
  `invalid`/usage error و external فعال `dns_pool_unsupported` می‌دهد؛ `dns off`
  همیشه موفق است؛ `config get` تنها جای
  نمایش resolver (config صریح کاربر) است و status/tray هرگز URL را ندارند؛
  متن `dns status`/warnings/exit codeها مطابق §۱۲.۵ (warningها فقط از
  `status.warnings` سطح بالا؛ `dns status --json` شکل `{dns, warnings}` و بدون
  `dns.warnings`)؛ نگاشت state برای desired=pool با TUN off/stopped (`state=off`)
  و engine.external (`state=error`/unavailable) صادقانه نمایش داده می‌شود؛ منوی
  ترمینال ویرایش متنی
  resolver و کنترل DNS را پوشش می‌دهد (D28)؛ tray فقط خط وضعیت
  `DNS: Direct|Pool (DoH)|Pool unavailable` + checkbox تک‌کلیکی (D33) با نگاشت
  به همان op کنترل دارد، هیچ URL/query/domain/destination/exit نشان نمی‌دهد،
  state ناشناخته/stopped/job را طبق قواعد controller غیرفعال/صادق نشان می‌دهد و
  `status.tun.dns` را mirror می‌کند؛ help کامل فرمان `dns` و warningهای ثابت.
  **check:** `gofmt`؛ overlay build/vet؛ `go test -count=1 ./cmd/routelatch
  ./internal/trayui` و در صورت نیاز `-race`؛ تست‌های CLI (JSON/text shape،
  `dns on` بدون TUN + `dns_pool_requires_tun`، resolver غایب/نامعتبر، `dns off`،
  `config get` در برابر status، همهٔ warningها فقط در `status.warnings`/خروجی
  `dns status`، state mapping TUN off/stopped/external، all-direct/targeted
  warnings)، منوی ترمینال، toggle تک‌کلیکی tray و disabled/state، menu parity/help
  و اسکن D21 برچسب/tooltip/help/notification/diagnose/doctor (resolver فقط در
  config get). **پوشش:** A25 #6/#8/#11؛ `§۱۲.۶` ردیف‌های resolver غایب/نامعتبر،
  switch on با TUN خاموش، all-direct و نمایش state ناشناخته. **بازبینی/تست مستقل الزامی** (D21 و سطح
  کاربر).

- **R16-I-1F — اثبات runtime با fixture محلی/کانتینر گیت‌شده و ماتریس
  A25/شکست/D21.** **فایل‌ها:** فقط فایل‌های جدید تست/fixture/harness:
  تست گیت‌شدهٔ TUN در `internal/tun` (با gate موجود `RL_TUN_TEST=1` +
  `RL_TUN_ISOLATED_NETNS=1` در کانتینر/root/netns دورانداختنی)، تست‌های
  `internal/acceptance` با fixtureهای محلی DoH/exit/pool و مسیر واقعی محصول، و
  در صورت نیاز `spike/tun/r16i3/run.sh` الگوبرداری‌شده از
  `spike/tun/r16i2/run.sh` با شبکهٔ `--internal`، `resolv.conf` فقط loopback و
  fixtureهای محلی؛ شواهد در `spike/tun/evidence/r16i3-<date>/` پاک‌سازی/سنتایز
  شوند. **رفع نقص محصول به واحد مالک A–E برمی‌گردد.** **پوشش runtime:** مسیر
  کامل محصول (سرویس TUN + engine/pool + forwarder + relay + CLI/status و در
  صورت امکان tray) با fixture محلی: پیش‌فرض خاموش (بدون forwarder/listener
  خدمت‌دهندهٔ DNS؛ relay inert/drop-refuse بدون parse/forward/log، بدون تغییر
  hash `/etc/resolv.conf`/DNS مستقیم فاز اول)؛ روشن با resolver IP-literal DoH
  IPv4/IPv6: UDP/TCP و A/AAAA از pool، resolver مستقیم صفر canary، exit فقط TLS
  به resolver (نه qname)، decoy env-proxy صفر hit؛ ماتریس fail-closed: pool/exit
  مرده/خالی، resolver غایب/نامعتبر persistشده با pool مطلوب (SERVFAIL/صفر direct/
  قاعدهٔ pool؛ `actual=unavailable`/`state=error`)، forwarder/target مرده، timeout،
  malformed/mismatched، redirect/status/media-type بد، گواهی/IP SAN غلط،
  NXDOMAIN/NODATA pass-through، EDNS `min(client,1232)`/TC/TCP retry، exit بدون
  IPv6، تزریق GOAWAY/REFUSED_STREAM (یک تلاش/اتصال و SERVFAIL بدون replay)،
  بدون cache (query تکراری/شکست‌خورده stale ندارد) و صفر direct canary در همهٔ
  ردیف‌ها؛ path پیش‌فرض/سفارشی DoH و اعتبارسنجی resolver (edgeهای unmap/`0.0.0.0/8`/
  query string)؛ lifecycle زنده: `tun.configure` swap DNS + حفظ UDP/dead-route،
  TUN off/on، `dns on` پیش از `tun on` بدون پنجرهٔ direct اولیه، restart/adopt
  سرویس TUN با lease pool، target مرده تا reconfig و rebind relay (fail-closed)،
  شکست bind relay (عدم شروع core/TUN و نبود fallback direct)، helper/lease قدیمی
  ناسازگار (old helper + lease pool با توکن `desired` آن را adopt نکند/به‌صورت
  DNS direct نیندازد؛ new engine + old helper با DNS خاموش فاز اول کار کند و با
  pool مطلوب `bad_request`→`dns_pool_unsupported`)،
  engine crash با TUN روشن (relay SERVFAIL نمی‌سازد؛ timeout/failure و status
  unavailable)؛ policy/D13: targeted/all-proxy/all-direct/stopped،
  استقلال از `udp_mode` (بدون SOCKS UDP برای DNS/53)، warningها (فقط
  `status.warnings`) و state mapping TUN off/stopped/external، تغییر
  resolver/mode/selection بدون replay به resolver/exit دیگر، بسته‌شدن upstream و
  cancel in-flight، دست‌نخورده‌بودن اتصال‌های غیرDNS و عدم bump
  `PolicyVersion` برای تغییر DNS-only؛ `engine.external` → unavailable/
  `dns_pool_unsupported`؛ listenerها فقط loopback و سقف‌دار بدون log query؛
  D21 canary روی log/state/backup/status/tray/relay/`diagnose`/`doctor`/helper
  diagnostics output در `logLevel:none` (resolver URL فقط در Config)؛
  backup/restore فقط State و
  دست‌نخورده‌بودن Config؛ ثبت صادقانهٔ محدودیت systemd-resolved/LAN/app-DoH
  (شبیه‌سازی source-faithful، بدون اجرای daemon/تغییر DNS سیستم) و پنجرهٔ
  مستند ~۱٫۲s سرویس‌پایین D29/R-25 به‌عنوان limit نه PASS fail-closed.
  **check:** `gofmt`؛ `git diff --check`؛ overlay `go build ./...` و
  `go vet ./...`؛ `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...`؛
  اجرای گیت‌شدهٔ `internal/tun`/`internal/acceptance` و harness محلی r16i3؛
  پاک‌سازی کانتینر/شبکه/workdir و دست‌نخورده‌بودن `rl-tun0`/سرویس زندهٔ host؛
  اسکن secret/private/D21؛ **بدون resolver عمومی یا real-exit probe** (آن پلهٔ
  جدا با مجوز صریح است). **پوشش:** A25 #1–#14 (به‌ویژه #7 و #14) و همهٔ ردیف‌های
  `§۱۲.۶`. **بازبینی و تست مستقل الزامی.**

- **R16-I-1G — مستندات، جمع‌بندی بازبینی/تست مستقل و انتشار minor.**
  **فایل‌ها:** `docs/usage.md` (بخش DNS-through-pool: فرمان‌ها، resolver
  IP-literal بدون default، warningها، all-direct، fail-closed/بدون cache،
  محدودیت backup فقط-State، downgrade با `dns off`، محدودیت صادقانهٔ
  systemd-resolved per-link/LAN resolver/app DoH و نبود systemd-resolved
  integration، D21؛ به‌روزرسانی/حفظ راهنمای ارتقای TUN با `sudo routelatch tun
  setup` و ذکر بخش D60)، `docs/security.md` (مرز اعتماد، resolver sees query/exit و
  exit فقط TLS/آدرس resolver را می‌بیند، عدم MITM/root CA/تغییر DNS سیستم،
  استثنای config صریح resolver، پوشش‌ها)، `README.md` فقط در صورت نیاز به اشارهٔ
  کوتاه کاربرمحور، `docs/release-readiness.md` و یادداشت انتشار؛ در صورت نیاز
  به‌روزرسانی نهایی `docs/contracts.md`/`docs/architecture.md` فقط برای هم‌ترازی
  وضعیت پیاده‌سازی (قرارداد §۱۲ تغییر نمی‌کند؛ research snapshot تاریخی
  می‌ماند). **انتشار:** این batch یک قابلیت جدید کاربرمحور است (سوئیچ مستقل DNS
  + CLI/tray/status) → **minor** طبق معنای نسخه در `AGENTS.md`؛ پس از سبز شدن
  گیت‌ها (CI روی commit تگ، artifactهای بازتولیدپذیر با checksum، یادداشت/notices
  به‌روز، بدون secret/دادهٔ خصوصی، بدون remote جدید/تغییر مقصد) push و tag و
  release طبق **مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ `AGENTS.md`** بدون درخواست جدا انجام
  می‌شود؛ **D60 برای این batch لازم است:** کپی root-owned helper با upgrade
  جایگزین نمی‌شود، پس یادداشت انتشار باید بخش دقیق `## Post-install / migration
  commands` را با `sudo routelatch tun setup` برای کاربران TUN موجود (یوزر
  فراخوان/نصب/حالت TUN) داشته باشد و `docs/usage.md`/`docs/release-readiness.md`
  همین را ثبت کنند؛ هرچند هیچ unit/tmpfiles/firewall/`resolv.conf`/root-CA جدیدی
  اضافه نمی‌شود، helper موجود عوض می‌شود (یادداشت محدودیت/راهنمای downgrade را هم
  ذکر می‌کند). **check:** grepهای consistency (`A25`, `D80`, `§۱۲`,
  `R16-I-1A..G`، نبود وضعیت کهنه در رکوردهای باز/قدم بعد، بخش D60 یادداشت)؛
  `git diff --check`؛
  اسکن D21/secret/مسیر شخصی؛ ثبت verdict بازبینی و تست مستقل نهایی و نتایج
  checkهای واقعی در همین پلن/شواهد. **پوشش:** A25 #11/#13/#14 (مستندات صادقانه)
  و بستن milestone. **بازبینی/تست مستقل نهایی الزامی.**

**راهبرد verification و مرز انتشار:** تست‌های واحد/آفلاین بسته‌های تغییرکرده با
overlay پین‌شده (`scripts/xray-overlay.sh`) و fixtureهای loopback (DoH/بازنویسی
ID/EDNS/GOAWAY/proxy decoy/relay caps) اجرا می‌شوند؛ تست‌های integration
گیت‌شدهٔ `internal/tun`/`internal/acceptance` و harness کانتینر محلی
`spike/tun/r16i3/` فقط در محیط دورانداختنی/مجاز، مسیر کامل محصول را برای relay
سرویس TUN، swap زندهٔ `tun.configure` و lease/adopt و DoH-over-pool با fixture
محلی اثبات می‌کنند؛ هیچ resolver عمومی یا real-exit probe در این milestone نیست.
هر واحد پیش از عبور به واحد بعد، بازبینی مستقل read-only و تست مستقل (جدا از
implementer) دارد و verdict/یافته‌های مادی‌اش در همین پلن ثبت می‌شود؛ در پایان
سوئیت کامل `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` و انتشار
minor طبق مجوز ایستاده انجام می‌شود (هر شکست گیت یا یافتهٔ مادی مانع انتشار است).

#### R16-I-3 — DNS-through-pool follow-up: hostname resolver، server-name override و bounded redirectها (D82/A27؛ طرح ۲۰۲۶-۱۲-۲۴؛ A..D پیاده/runtime-اثبات‌شده و بازبینی مستقل `Ready`/تست مستقل PASS؛ E مستندات نهایی/آمادگی انتشار؛ انتشار `v1.30.0` در ۲۰۲۶-۱۲-۲۶ انجام شد)

**طرح/قرارداد:** `docs/r16-i-3-dns-followup.md`، `docs/contracts.md §۱۲.۹`،
`docs/requirements.md` D82/A27، `docs/architecture.md §۳/§۹` و به‌روزرسانی
مستندات زنده. **گیت ورود:** بازبینی مستقل read-only همین spec پیش از هر کد
(با یافته‌ها/verdict در این پلن) و سپس مجوز عادی پیاده‌سازی. **دامنه:** فقط
افزودن hostname resolver URL با resolve در exit، `dns.resolver_server_name`
اختیاری برای IP-literal، و حداکثر سه redirect hop؛ هیچ تغییری در default
خاموش، DoH-only، عدم cache، عدم local/system DNS، routing/rules/mode/udp_mode،
helper/wire/lease، backup State-only یا D21 ایجاد نمی‌شود. **خارج از دامنه:**
DoT/DoQ/plain DNS از pool، IDNA/Unicode hostname، query/fragment در resolver/
redirect URL، query/fragment در target، retry/HTTP2 replay، DNS سیستم،
systemd-resolved، public resolver/real-exit probe بدون مجوز جدا.

**گراف وابستگی/مالکیت:** `spec review → R16-I-3A → R16-I-3B → R16-I-3C →
R16-I-3D → R16-I-3E`. هر واحد یک مالک پیاده‌سازی، یک بازبین read-only مستقل
(جدا از implementer) و یک تست/اثبات مستقل جدا دارد. B و C موازی نیستند: A
قرارداد/parser/canonical path و ثابت warning مشترک را می‌نشاند؛ B forwarder را
با همان قرارداد A می‌سازد؛ C پس از B، pool/control/config/CLI/menu را با
API/failure reasonهای لندشدهٔ B و قرارداد A اعمال می‌کند. تغییر contract مشترک
فقط از A می‌آید، هیچ واحدی فایل واحد دیگر را ویرایش نمی‌کند و هیچ واحدی به
مقدار/API لندنشدهٔ واحد بعد وابسته نیست. D پس از C و E فقط پس از Ready شدن
A..D.

- **R16-I-3A — قرارداد، config schema، parser/validation و apply rules.**
  افزودن `dns_resolver_server_name` به `contract.Config` (omitempty، schema ۲)،
  افزودن ثابت مشترک `DNSWarningResolverRedirectInvalid = "dns_resolver_redirect_invalid"`
  به `DNSWarning`/`DNSWarnings`/`DNSReason` و تست‌های vocabulary/Valid (تنها
  مالک این vocabulary؛ B/C آن را مصرف می‌کنند و ویرایشش نمی‌کنند)، پذیرش
  hostname در `ParseDNSResolver` با grammar دقیق §۲.۲ طرح (ASCII/LDH/
  lowercase canonical/حداقل دو label/بدون trailing dot/label آخر غیرعددی/
  ≤۲۵۳ بایت/port/no-query/no-fragment/no-userinfo) و پیاده‌سازی helper مشترک
  canonical path §۲.۱ طرح (RFC 3986 §5.2.4 `remove_dot_segments` فقط روی `.`/`..`
  literal روی escaped path، uppercase کردن hex هر `%XX` بدون decode/re-encode،
  حفظ trailing slash معنادار، empty/`/`→`/dns-query`) که همان path canonical را
  برای parser/URL اولیه و (برای B) targetهای redirect برمی‌گرداند؛ اعتبارسنجی
  جدول server-name (فقط IP-literal معتبر، خود hostname نه IP)، محاسبهٔ ترکیبی
  `configured|missing|invalid`، reject تغییر به hostname با override ذخیره‌شده،
  clear با `''`، و fail-closed ذخیره‌شده. **فایل‌ها:** `internal/contract/dns.go`،
  `internal/contract/state.go`، تست‌های contract/store/config. **acceptance:**
  A27 بندهای URL/override/invalid/schema/D21 persistence و canonical path/
  config warning constant. **check:** `gofmt`، `go test -count=1
  ./internal/contract ./internal/store`، تست‌های table-driven منفی/مثبت برای
  hostname/server-name، canonical path (dot-segment/`%2e` literal/hex case/
  trailing slash/default) و `dns_resolver_redirect_invalid` در `DNSWarnings`/
  `Valid`/`DNSReason`؛ `go vet`, `go build ./...`. **مالک/بازبینی:** پیاده‌سازی A
  فقط قرارداد/helper را تغییر می‌دهد؛ بازبینی مستقل و تست جدا الزامی است. B و C
  به این قرارداد/helper لندشده وابسته‌اند و آن را ویرایش نمی‌کنند.

- **R16-I-3B — forwarder DoH: hostname/TLS authority، server-name، redirect
  loop، FailureReason و دسته‌بندی خطا.** **وابستگی:** فقط پس از Ready شدن A؛ از
  parser/helper canonical path و ثابت `contract.DNSWarningResolverRedirectInvalid`
  لندشده A استفاده می‌کند، contract را ویرایش نمی‌کند و C پس از آن API/failure
  reasonهای این واحد را مصرف می‌کند. پیاده‌سازی hop loop دستی (بدون redirect
  خودکار `http.Client`) برای 301/302/303/307/308 تا سه hop، POST/body
  یک‌بارمصرف تازه، Location یکتا/trim/حل relative طبق RFC 3986 §5.2، اعمال همان
  canonical path واحد A بر request target و visited key، اعتبارسنجی target با
  همان parser/helper A، canonical visited loop، ممنوعیت query/fragment/userinfo/
  non-HTTPS/بازهٔ ممنوع، اتصال و TLS/cert verification تازه هر hop با
  session cache nil و بدون coalescing/ reuse، shared timeout (۳–۴s) و بدون
  retry/replay/cache/direct، SNI/cert/Host authority از hostname یا override،
  و نگاشت `dns_pool_unavailable`/`dns_resolver_tls_invalid`/redirect invalid.
  **فایل‌ها:** `internal/dnsforwarder/forwarder.go` (خطوط ۳۱–۴۵: افزودن
  `FailureRedirectInvalid` به `FailureReason` و `Valid()` تا `report` در خطوط
  ۴۴۳–۴۴۵ شکست redirect را به `dns_pool_unavailable` تنزل ندهد؛ به‌روزرسانی
  توضیح/سازنده/options در صورت نیاز برای hostname/override)،
  `internal/dnsforwarder/doh.go` (loop/TLS/authority/classification و بازگرداندن
  `FailureRedirectInvalid`) و تست‌های `internal/dnsforwarder` (fixture HTTPS
  محلی/loopback). **acceptance:** A27 بند redirect/SNI/server-name/failure و
  canonical path/request-visited equality. **check:** `go test -count=1
  ./internal/dnsforwarder`، `-race`، تست‌های hop=3/4،
  loop/self/relative/absolute/query/fragment/non-HTTPS/expired timeout/TLS
  failure/fresh-connection، canonical path (dot-segment/`%2e`/hex case/trailing
  slash/default) یکسان در request و visited، و `FailureRedirectInvalid.Valid()`
  بدون تنزل به `dns_pool_unavailable`؛ `go vet`, `go build ./...`.

- **R16-I-3C — pool/control/config/CLI/menu/help و D21.** **وابستگی:** فقط پس از
  Ready شدن A و B؛ parser/helper/ثابت warning A و API/FailureReasonهای B را مصرف
  می‌کند، contract و `internal/dnsforwarder` را ویرایش نمی‌کند و
  `internal/trayui` عمداً دست‌نخورده می‌ماند. پذیرش `DestDomain` در
  `pool.Dialer.DialDNS`/fenced path تحت exception DNS-egress با حفظ selector/
  fence/no-health/no-replay/no-direct؛ به‌روزرسانی مسیر control که destination
  می‌سازد (hostname به‌عنوان `DestDomain`، IP به‌عنوان `DestIP`) و عبور
  server-name/hostname به forwarder؛ اعمال apply/invalidation صریح
  resolver/server-name (cancel in-flight، بستن upstream، `state=applying` بدون
  direct، عدم bump `PolicyVersion`)؛ `config set dns.resolver`/
  `dns.resolver_server_name` و clear با `''`، echo redaction؛ status/resolver
  enum از کل جفت و mapping/نمایش warning ثابت A یعنی
  `dns_resolver_redirect_invalid` در status/doctor/warnings (بدون تنزل به
  `dns_pool_unavailable` و بدون فیلد عمومی جدید)؛ Terminal menu پرامپت resolver
  (پذیرش hostname و canonical path) و پرامپت set/clear معادل server-name با
  validation ثابت بدون echo مقدار؛ help. **فایل‌ها:** `internal/pool`،
  `internal/control` (ops DNS/status/config/service)، `cmd/routelatch/menu.go`
  (ردیف menu، `menuArgs` برای `dns.resolver_server_name`، `promptDNSResolver`/
  `validateDNSResolverInput` و prompt/clear جدید server-name با validation ثابت)،
  `cmd/routelatch/execute.go` (`redactJSONResolver` خطوط ۴۶۲–۴۸۹ باید هر دو
  `dns_resolver` و `dns_resolver_server_name` را از echo های JSON همهٔ فرمان‌ها
  جز `config get` حذف کند و نمایش human `config get` خطوط ۸۸۲–۸۸۷ هر دو مقدار
  را صریح نشان دهد)، `cmd/routelatch/help.go` (hostname resolver/server-name/
  clear/redirect/canonical path/warning جدید)، و تست‌های مربوط
  pool/control/CLI/menu. **acceptance:** A27 بندهای pool/control/config/CLI/
  menu/status/D21/PolicyVersion و warning mapping. **check:** تست‌های هدفمند
  pool/control/CLI/menu، D21 canary برای هر دو مقدار و target redirect، تست
  invalid persisted + resolver-change rejection + clear idempotent + hostname
  dial destination + `dns_resolver_redirect_invalid` در status/doctor/warning
  mapping و help/menu parity؛ `gofmt`, `go vet`, `go build ./...`.

- **R16-I-3D — اثبات runtime، harness محلی و تست‌های گیت‌شده.** **وابستگی:**
  پس از Ready شدن A..C؛ API/قرارداد لندشده را مصرف می‌کند و فایل هیچ واحد دیگری
  را ویرایش نمی‌کند. گسترش harness محلی/loopback (`spike/tun/r16i3/` یا fixture
  جدا) برای اثبات: hostname resolver فقط در exit resolve می‌شود و canary
  resolver محلی hit صفر دارد؛ HTTPS fixture محلی redirect/TLS/SNI/Host/authority
  و hop تازه؛ timeout مشترک، loop/سقف؛ یکسان بودن canonical path در request
  target واقعی و visited key (dot-segment/`%2e`/hex case/trailing slash/default)
  برای URL اولیه و redirect؛ fail-closed با pool مرده و بدون direct؛
  mapping `dns_resolver_redirect_invalid` تا status؛ swap/apply بدون پنجرهٔ
  direct؛ relay/TUN/lease موجود بدون regression؛ D21/redaction. تست‌ها فقط fixture
  محلی/کانتینر loopback و gateشده‌اند؛ **هیچ resolver عمومی یا real-exit probe
  بدون مجوز صریح جدا اجرا نمی‌شود.** **check:** تست‌های گیت‌شدهٔ
  `internal/tun`/`internal/acceptance` در محیط مجاز، `go test -race` روی
  بسته‌های تغییرکرده، full suite `CGO_ENABLED=0 go test -count=1 -p 1
  -timeout=15m ./...` (overlay پین‌شده)، ثبت RESULTS/matrix و محدودیت‌ها.
  **acceptance:** A27 #6 و همهٔ رفتارهای قابل مشاهده.
  **وضعیت D (۲۰۲۶-۱۲-۲۵؛ پیاده/runtime-اثبات‌شده؛ بازبینی مستقل نهایی `Ready` و تست مستقل `PASS`؛ تکمیل‌شده):**
  harness `spike/tun/r16i3/` (`run.sh` + `fixture/main.go`) با S10 و fixtureهای
  `doh-follow`/`socks -map`/canary DNS محلی گسترش یافت؛ `TestR16I1F...` گیت‌شدهٔ
  acceptance به‌روزرسانی و `TestR16I3D...` اضافه شد. شاهد
  `spike/tun/evidence/r16i3-2026-12-25/RESULTS.md` و `matrix.tsv`: **۸۱۲ PASS،
  ۰ FAIL، ۰ BLOCKED** (S10 شامل ۴۵۱ PASS؛ S0–S7 ۳۳۳، S8/S9 ۲۶، دو ردیف مستقل
  گام‌شده؛ harness کامل دو بار در containerهای ایزوله اجرا شد و هر دو ۸۱۲
  PASS/۰ FAIL/۰ BLOCKED و rc=0 دادند؛ شمارش مجاز `failed_closed` در پنجره‌های
  transition بین دو اجرا 1/0 نوسان داشت) — DestDomain/ATYP3 فقط در exit و canary
  محلی صفر؛ SNI/Host/`:authority` برای hostname و IP+override؛ همهٔ
  redirectهای ۳۰۱/۳۰۲/۳۰۳/۳۰۷/۳۰۸ با POST/body/اتصال+TLS تازه؛ سقف ۳ hop/۴
  request؛ timeout مشترک؛ canonical path یکسان در request target و visited
  (dot/`%2e`/hex case/trailing slash/default) و loop؛ fail-closed pool مرده و
  mapping `dns_resolver_redirect_invalid` تا status/doctor؛ swap/clear بدون
  direct-fallback (transition probe ممکن است ورودی fail-closed مجاز SERVFAIL/
  unsent ثبت کند و `bad` صفر است) و بدون PolicyVersion bump؛ D21/backup
  State-only؛ S0–S9 relay/TUN/lease بدون regression. **رفع یافته‌های
  بازبینی/تست (۲۰۲۶-۱۲-۲۵، فقط harness/تست/شاهد/سند؛ بدون تغییر محصول):**
  سلول‌های گام‌شدهٔ acceptance با `RL_ACCEPT_DNS_ISOLATED=1` فقط در container
  ایزوله اجرا می‌شوند، بدون آن skip و با وجود helper socket/config میزبان
  refuse می‌کنند؛ `diagnose` در S10 در حالت targeted واقعاً proposal می‌سازد و
  log در `log_level=info` غیرخالی و اسکن‌های absence غیرتهی‌اند؛ سلول گیت‌شدهٔ
  R16I3D در `log_level=info` با اسکن log غیرخالی و ورودی‌های startup اجرا
  می‌شود؛ بدنهٔ redirect ۲MiB (bounded discard/fresh hop) در S10 runtime پوشش
  دارد؛ fixture `relows` یک `Location` با OWS padding می‌فرستد؛ Go `net/http` در
  نوشتن/خواندن هدر HTTP/1.1 OWS را trim می‌کند اما HTTP/2 whitespace ابتدا/انتهای
  مقدار هدر را حفظ می‌کند؛ S10 روی HTTP/2 اجرا می‌شود، پس trim محصول در
  `internal/dnsforwarder/doh.go` واقعاً end-to-end آزموده می‌شود
  (`/base/start` -> `/abs/trimmed`) و تست واحد
  `TestDoHRedirectRelativeAndAbsoluteTargets/trimmed-ows` در
  `internal/dnsforwarder/followup_test.go` نیز از Go `net/http` عبور می‌کند و
  منطق trim را همراه مسیر HTTP/2 E2E پوشش می‌دهد؛ `run.sh` با هر cell
  FAIL/BLOCKED پس از cleanup غیرصفر خارج می‌شود (تست منفی با cell تزریق‌شده:
  rc=1) و خلاصهٔ handshake در S10 با offset خطوط log قبل از هر probe فقط
  رخدادهای همان درخواست را می‌شمارد تا port بازاستفاده‌شده handshake قدیمی را
  نشمارد یا handshake گم‌شده پنهان نشود؛ شمارش‌ها و دامنهٔ `-race` با واقعیت
  شاهد هم‌تراز شدند. full suite با overlay پین‌شده در container
  ایزولهٔ `--network none`/uid 1000/`--init` هر ۳۴ پکیج را ok کرد
  (`90-full-go-test.txt`؛ برای دوری از helper socket زندهٔ host؛ یک اجرای اولیهٔ
  گیت‌شدهٔ host موقتاً helper زنده را on-pool کرد و با `dns off` به direct/on
  بازگردانده شد، بدون تغییر host config/network/resolv.conf)؛ `-race` روی
  تست‌های پکیج‌های تغییرکرده (`contract`/`dnsforwarder`/`pool`/`control`/
  `cmd/routelatch`) و فرایند تست acceptance گیت‌شده انجام شد (binary محصول در
  acceptance با `-race` ساخته نمی‌شود؛ fixture فقط compile-check است)
  (`91-race-test.txt`)؛ `gofmt`، `bash -n`، `git diff --check` و `go vet`
  تمیز و skip/refusal گارد در `89-tool-checks.txt` ثبت شد. **بازبینی/تست
  مستقل نهایی (۲۰۲۶-۱۲-۲۶):** بازبینی مستقل `Ready` و تست مستقل `PASS`؛ گارد
  host-safety فقط container-only؛ بدون public resolver/real-exit probe و بدون
  release/push/tag در این واحد. **قدم بعد:** واحد E (مستندات/آمادگی انتشار).

- **R16-I-3E — مستندات نهایی، آمادگی انتشار و انتشار minor.** به‌روزرسانی
  `docs/usage.md`، `docs/security.md`، `README.md`، `docs/README.md`،
  `docs/release-readiness.md` و در صورت نیاز هم‌ترازی وضعیت
  `contracts.md`/`architecture.md`/`r16-i-3-dns-followup.md` با واقعیت پیاده‌شده؛
  ثبت checkها/verdictهای مستقل در همین پلن؛ grepهای consistency
  (`D82`, `A27`, `R16-I-3`, `dns_resolver_server_name`, `dns_resolver_redirect_invalid`,
  `§۱۲.۹`، قاعدهٔ واحد canonical path (dot-segment/percent-encoding/trailing
  slash)، مالکیت warning در `internal/contract/dns.go` و FailureReason/Valid در
  `internal/dnsforwarder/forwarder.go`، نبود هدف منقضی TUI، فایل‌های D21
  `cmd/routelatch/menu.go`/`execute.go`، نبود ادعای کد پیش از پیاده‌سازی، D60)؛
  `git diff --check` و اسکن
  secret/مسیر شخصی. **انتشار:** batch قابلیت کاربرمحور است و release **minor
  `v1.30.0`** پس از تحقق گیت‌ها طبق مجوز ایستادهٔ `AGENTS.md` در ۲۰۲۶-۱۲-۲۶
  منتشر شد؛ commit `ae0aadc`، annotated tag `42bc9ba9…`، ۱۷ دارایی. **D60 (تصمیم ۲۰۲۶-۱۲-۲۶):** diff از
  `v1.29.0`/`e2720f5` نبود هیچ تغییر helper/wire/lease/unit/packaging را
  تأیید کرد؛ یادداشت انتشار `v1.30.0` بخش `Post-install / migration commands`
  ندارد و نباید داشته باشد؛ فرض نیاز به `sudo routelatch tun setup` از batch
  `v1.29.0` به این batch تعمیم داده نمی‌شود.

  **وضعیت E (۲۰۲۶-۱۲-۲۶؛ docs-only؛ گیت‌های انتشار انجام و منتشر شد):** مستندات
  `docs/usage.md`/`docs/security.md`/`README.md`/`docs/README.md`/
  `docs/release-readiness.md` و وضعیت `docs/requirements.md` D82/A27،
  `docs/contracts.md §۱۲.۹`، `docs/architecture.md` و همین سند با واقعیت
  پیاده‌شدهٔ A..D هم‌تراز شدند؛ D82/A27 و `dns_resolver_server_name` و
  `dns_resolver_redirect_invalid` و `§۱۲.۹`/§12.9 و قاعدهٔ واحد canonical path
  در اسناد و کد هم‌خوان‌اند؛ مالکیت warning در `internal/contract/dns.go` و
  `FailureReason`/`Valid()` در `internal/dnsforwarder/forwarder.go` تأیید شد؛
  هدف منقضی TUI وجود ندارد و فایل‌های D21 `cmd/routelatch/menu.go`/
  `execute.go` و help/validation پوشش داده شده‌اند؛ ادعای کد پیش از پیاده‌سازی
  در اسناد وضعیت حذف/تاریخی شد؛ `git diff --check` تمیز و اسکن secret/مسیر
  شخصی روی فایل‌های تغییریافته clean بود. تنها فایل untracked موجود
  (`docs/` research) دست‌نخورده و unstaged/untracked ماند. یادداشت انتشار
  `v1.30.0` بیرون از repo آماده و بازبینی شده بود و طبق D60 هیچ بخش `Post-install / migration commands` نداشت؛
  در orchestrator با `--cleanup=verbatim` روی `ae0aadc` tag شد و `v1.30.0`
  در ۲۰۲۶-۱۲-۲۶ منتشر شد (github Release id `497754796`، ۱۷ دارایی).

**acceptance کل:** A27 در `requirements.md` و §۸ طرح؛ همهٔ A25 invariants
دست‌نخورده. **checkهای پایانی:** هر واحد بازبینی/تست مستقل جدا، D21 canary،
canonical path واحد در request/visited، مالکیت ثابت warning/FailureReason و
نبود ویرایش موازی فایل‌ها، full suite، race، `gofmt`, `go vet`, `go build`,
`git diff --check`, secret/private-path scan، grepهای consistency و شاهد fixture
محلی. هر شکست گیت یا یافتهٔ مادی مانع عبور به واحد بعد/انتشار است.

#### R16-J — پوشش UDP/QUIC (تحقیق؛ بعد از H)

**وابستگی:** R16-A/H و D30. **بخشی از A17 نیست** و تا verdict، UDP غیرDNS
بلاک می‌ماند. این task فقط امکان‌سنجی و تصمیم است، نه اجازهٔ ضعیف‌کردن
سیاست no-UDP فعلی.

**پرسش‌های تحقیق:**

- کدام exitها UDP را واقعاً پشتیبانی می‌کنند (hysteria2، VLESS/Trojan/XUDP،
  SOCKS5 UDP) و با چه هزینه/نرخ شکست؛ comport با sidecar.
- TUN UDP flow، session/NAT، DNS/53، QUIC/HTTP3، IPv6، idle timeout، resource
  limits و teardown؛ loop با برنامه‌های UDP خود RouteLatch.
- policy: targeted/all-proxy/all-direct، approved domain بدون sniff، fail-closed
  در pool خراب، no direct leak، D21 (no flow log)، per-app/per-UID خارج از دامنه.
- switch/policy: UDP همراه TUN یا opt-in جدا؛ اثر بر no-UDP/QUIC v1 و
  A12/A17؛ نیاز به acceptance/decision جدید.

**check:** verdict با شواهد منبع/اجرا، matrix exitها، تست fixture UDP/QUIC در
صورت امکان، صفر leak/direct در pool خراب، و تصمیم صریح برای ادامه یا توقف.
اگر نتیجه مثبت بود، contract/acceptance جدید پیش از کد نوشته شود.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۷ (R16-J — research انجام شد؛ verdict `Ready for decision`):**
توصیه: non-DNS UDP در خط فعلی بلاک بماند؛ این research مجوز implementation نیست.
matrix کنترل‌شده: hysteria2، Trojan، VLESS (cone→XUDP؛ Vision UDP/443 را رد
می‌کند) و SOCKS5 UDP datagram را حمل کردند؛ 1200/1400B OK و 8192/60000B timeout؛
هزینه/رفتار متفاوت (VLESS/Trojan UDP-over-TCP با HOL و setup RTT؛ hysteria2
QUIC-native ولی burstier). TUN UDP flow منبع‌محور/cone-ish، queue 1024 در flow،
idle 300s، dual-stack؛ dead relay fail-closed با صفر direct. **finding جدید:**
sniffing فعلی TUN حدود ۲۰۳–۲۰۵ms به هر UDP flow جدید (حتی DNS/53) اضافه می‌کند؛
QUIC SNI برای v1/v2/draft29 قابل sniff است ولی ECH، Vision/443 و domain-only
policy باز است. real-pool UDP failure rate **Not verified** و engine UDP path
ندارد. شاهد: `spike/tun/R16-J-UDP-RESEARCH.md` + `evidence/r16j-udp-2026-11-27/`.
**تصمیم‌های لازم:** pursue/keep blocked؛ اگر pursue: separate opt-in vs bundled،
pilot، domain-only rule، QUIC sniff/ECH، 200ms sniff fix، Vision `-udp443`/XUDP،
real-pool sample، caps/D13/status contract.

**تصمیم کاربر ۲۰۲۶-۱۱-۲۷ (D32):** UDP/QUIC یک **pilot جداگانهٔ opt-in** است، نه
همراه TUN و نه تغییر A17/D30؛ قرارداد/پذیرش جدید پیش از کد لازم است و نمونهٔ
واقعی از pool مجوز صریح جدا می‌خواهد. تا آن زمان UDP غیرDNS بلاک می‌ماند.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۸ (R16-J-1 — قرارداد/پذیرش نوشته شد؛ بدون کد):**
کاربر با حفظ رفتار TCP برای UDP (فقط دامنه‌های موجود در rules از pool؛ بقیه
مستقیم)، پوشش حداکثری transport (hysteria2 + VLESS/XUDP + Vision
`-udp443` + Trojan + SOCKS5)، نمونهٔ واقعی کوچک pool و انتخاب «بهترین حالت»
برای QUIC sniff/تأخیر، دامنه را در **D42** ثبت کرد و تحویل این جلسه را فقط
قرارداد/پلن تعیین کرد. خروجی `contracts.md §۱۱` است: مدل سه‌حالتی `udp_mode`
(سه‌حالت، پیش‌فرض `on-block`)، ماتریس هم‌ارز TCP، مسیر TUN→engine، UDP ASSOCIATE
کنترل‌شده، fail-closed بدون proof مقصد، transport matrix، QUIC sniff با
guard ECH، رفع تأخیر ~۲۰۰ms به‌عنوان دروازه، سقف‌ها/D13/D21 و A18.
**check این جلسه:** docs-only؛ `git diff --check` سبز (go toolchain در این محیط
نصب نیست، پس هیچ build/test محصول اجرا نشد). **قدم بعد:** تأیید کاربر قرارداد؛
سپس R16-J-2..J-6. نمونهٔ واقعی pool هنوز اجرا نشده است.

**بازبینی مستقل دور اول (۲۰۲۶-۱۱-۲۸): `Not ready`.** یافتهٔ مسدودکننده:
ادعای رسیدن دامنهٔ QUIC از TUN به engine غلط بود؛ `proxy/tun/udp_fullcone.go`
هر packet را با IP می‌فرستد، dispatcher فقط flow destination را override
می‌کند و SOCKS UDP header هم `0.0.0.0:0` است، پس دامنه در exit دیده نمی‌شد و
QUIC تأییدشده در targeted مستقیم می‌رفت. **رفع:** sniff به engine منتقل شد
(از payload اولین datagramها، با ECH guard/split-Initial)؛ TUN فقط TCP sniff
می‌کند و UDP را بدون انتظار می‌فرستد. یافته‌های مادی دیگر هم اعمال شدند: Self
refuse، بازگفت R-26/phase-one، سقف سمت TUN، live semantics سوئیچ، reply/relay
loopback، سقف payload ۱۴۷۲/۱۴۵۲، taxonomy خطا پس از پذیرش، bypass UDP egress،
کلید سقف‌ها، و nitها. دور دوم `Ready with findings` (۳ مورد + flow key) داد؛
رفع‌ها (شامل scope شدن check 15 برای direct) و تأیید نهایی در دور هدفمند
**`Ready` بدون finding مادی** شد. کاربر در ۲۰۲۶-۱۱-۲۹ قرارداد را با شرط
«پوشش حداکثری» تأیید کرد؛ این شرط در بند ۱۱.۵ (همهٔ پروتکل‌ها/transportها با
capability gap مستند) تفسیر و ثبت شده است.

**taskهای پیاده‌سازی UDP (تعریف ۲۰۲۶-۱۱-۲۸؛ R16-J-2 در ۲۰۲۶-۱۱-۲۹ و R16-J-3/J-4/J-5/J-6 در ۲۰۲۶-۱۱-۳۰ انجام شدند؛ R16-J کامل است):**

- **R16-J-2 — مسیر دادهٔ engine و frontend UDP (بدون TUN). انجام شد (۲۰۲۶-۱۱-۲۹؛
  بازبینی `Ready`؛ جزئیات و checkها در همین bullet).** UDP ASSOCIATE
  کنترل‌شده روی SOCKS loopback (peer/source binding، FRAG drop، reply/relay
  loopback مشخص)، flow key بر اساس header destination (IP برای TUN، domain
  برای SOCKS صریح) با `PolicyDestination`/`DialTarget` جدا، flow table/caps/idle،
  router/registry/`socks5_udp`، direct/pool، **fallback فقط در `on-fallback`**
  (`RouteDirect` + `udp_direct_fallback` + warning) برای pool/exit/pin/payload
  limitation و drop در `on-block`، D13 sweep، D21/redaction، و
  `config set udp_mode` زنده؛ سه mode. شمارنده‌های engine-owned
  (`blocked_pool/capability/payload/direct_rejected/frag`، `policy_fallbacks`)
  و warning `udp_blocked` در همین task ساخته شدند (`flushed_flows` در J-3).
  **QUIC sniff از payload اولین datagram(ها) با ECH guard و split-Initial
  buffer** (هویت سیاست = دامنه؛ dial target = IP datagram) در همین task است،
  چون بدون آن approved QUIC در targeted به direct می‌رفت. **دروازه (گذشت):**
  R16-J-1 تأییدشده؛ تست‌های unit/integration با peer محلی/QUIC fixture؛ صفر
  direct برای approved؛ split/ECH. **محدودیت در زمان J-2:** مسیر TUN عوض نشده
  بود، پس ASSOCIATE فقط برای کلاینت SOCKS صریح کار می‌کرد؛ R16-J-3 مسیر TUN را
  وصل کرد و A18 بعداً در R16-J-6 پذیرفته شد.
- **R16-J-3 — TUN UDP + حذف sniff UDP/رفع تأخیر. انجام شد (۲۰۲۶-۱۱-۳۰؛ بازبینی
  `Ready with findings`؛ شاهد/جزئیات در
  `spike/tun/R16-J-3-UDP-TUN.md`).** مسیر UDP بر اساس `udp_mode` (`off`→direct،
  `on-block`/`on-fallback`→SOCKS)، نگه‌داشتن TCP sniff، **بدون UDP sniff/انتظار
  در TUN**، TUN-side caps (flow ۱۰۲۴/queue ۶۴/idle ۱۲۰s با reaper)،
  status/`tun.udp`/`udp_desired`/`udp_state`/`udp_applied_route`/`udp_last`/
  `engine_down`/counters (`blocked_engine_down`، `flushed_flows`،
  `dropped_caps`) و warningهای
  `udp_direct`/`udp_direct_unexpected`/`udp_direct_fallback`/
  `udp_direct_engine_down`/`tun_udp_blocked`/`tun_udp_mode_mismatch`،
  helper/engine قدیمی → blocked صادق، **`tun.configure` با replace-all
  (`AddRule(shouldAppend=false)`) و probe دوره‌ای TCP+SOCKS5 UDP ASSOCIATE
  (exempt از registry/caps/D13، بستن relay socket)**، **patch core برای
  flush کردن source-keyed `udpConns`** (bounded، سقف ۵۰۰ms)،
  و engine-down route-switch (`on-fallback`→direct، `on-block`→blackhole/drop).
  **دروازه (گذشت):** J-2؛ اولین datagram غیرQUIC/DNS با میانهٔ ۰٫۷۲ms/۰٫۵۶۹ms
  (<۱۰ms)، QUIC-through-TUN (engine sniff → pool)، TCP sniff بدون رگرسیون،
  **flow فعال از همان source port در `off→on-block`/engine-down/switch-back و
  دیده‌شدن `flushed_flows`**. **محدودیت باقی:** ماتریس transport/exit در J-4
  انجام شد؛ نمونهٔ pool واقعی هنوز J-5 است؛ پنجرهٔ `applying` عددی سنجیده نشد.
- **R16-J-4 — پوشش transport/exit. انجام شد (۲۰۲۶-۱۱-۳۰؛ بازبینی `Ready with
  findings`؛ جزئیات/checkها در همین bullet و `contracts.md §۱۱.۵`).** importer/engine برای
  `xtls-rprx-vision-udp443` (فقط سه flow مجاز)، XUDP فقط در مسیر UDP، hysteria2
  sidecar UDP از `mixed` inbound، SOCKS5 exit UDP با adapter خودمان، و matrix
  runtime برای VLESS/Trojan روی `raw`/`tls`/`ws`/`grpc`، IPv4/IPv6،
  ۱۲۰۰/۱۴۰۰/۱۴۷۲ (v4) و ۱۴۵۲B (v6) پیاده/اثبات شد. Vision `-udp443` روی TLS
  عبور کرد؛ bind واقعی پورت 443 ممکن نشد. ۱۴۷۳/۱۵۰۰ IPv4 و ۱۴۵۳/۱۵۰۰ IPv6
  `blocked_payload` می‌گیرند (۱۴۷۳ در J-4 runtime؛ ۱۴۵۳ و ۱۵۰۰ بعداً در J-6
  runtime)؛
  oversize در `on-fallback` یک‌بار direct و در `on-block` بدون تلاش drop می‌شود؛
  مسیر direct عادی برای LAN/DNS سقف ندارد. exit ناتوان → `on-block` drop و
  `on-fallback` direct/capability. **دروازه (گذشت):** J-2؛ fixture محلی برای هر
  transport. **آزمون‌نشده تا پایان pilot:** UDP/443 واقعی و hysteria2/QUIC
  واقعی؛ XHTTP در R43-3 (۲۰۲۶-۱۲-۰۷) روی loopback برای H2/TLS، REALITY/H2 و
  H3/QUIC (رکورد flow-empty) اثبات شد و فقط real-exit آن آزمون‌نشده است؛ J-6 ماتریس oversize ۱۴۵۳/۱۵۰۰ IPv6 را محلی پوشش داد، ولی ترکیب
  ws/grpc با TLS و exit واقعی همچنان آزمون‌نشده‌اند.
- **R16-J-5 — نمونهٔ واقعی pool (مجاز D42). انجام شد (۲۰۲۶-۱۱-۳۰؛ شاهد
  `spike/tun/R16-J-5-REAL-POOL.md`).** ≤۱۰ exit، ≤۳ datagram ساختگی، timeout 2s،
  هم‌زمانی ۲، data-dir/port اختصاصی، بدون مقصد خصوصی/credential/link در evidence.
  **نتیجه:** ۱۰ exit (۸ Trojan و ۲ VLESS، همه `ws+tls`) و ۳۰ datagram STUN در
  `all-proxy` با pin دستی و `on-block`؛ **۰ carried** (همه timeout مبهم، بدون
  شمارنده/`udp_blocked`/entry capability). کنترل direct در targeted عبور کرد
  (۹۶٫۴ms، `udp_unapproved_direct`) و health/ranking/cooldown و proofs بدون تغییر
  ماند. snapshot فقط یک source قابل‌استفاده داشت؛ hysteria2 cooling، SOCKS5 غایب،
  raw فقط unsupported/cooling، و IPv6/UDP-443 واقعی نمونه نشد. **دروازه:**
  J-3/J-4 گذشتند؛ این نمونه شاهد «عبور واقعی از exit» تولید نکرد، پس A18
  نمی‌تواند ادعای real-exit کند و کاهش دامنه بی‌صدا مجاز نیست.
- **R16-J-6 — پذیرش A18 و انتشار. انجام شد (۲۰۲۶-۱۱-۳۰؛ شاهد
  `spike/tun/R16-J-6-A18-ACCEPTANCE.md` + `spike/tun/evidence/r16j6-2026-11-30/`).**
  ماتریس A18/§۱۱.۹ روی درخت محصول `be630ef` + تست‌های همان واحد (بعداً `ca4b174`؛
  تست/شاهد، بدون تغییر کد محصول) اجرا شد: هر
  ۲۰ ردیف PASS (با محدودیت‌های مستند) و هیچ NOT RUN؛ A18 با limits پذیرفته شد.
  ردیف‌های تازه: all-proxy routing، oversize هر دو family، TUN disable/enable با
  flow فعال، چند مقصد از یک source، D21 canary، سقف association per peer، flood
  bounded، هدر domain صریح SOCKS، reason ECH در fallback و drop+count نوشتن
  direct. **محدودیت‌ها:** real-exit صفر از ۱۰ (پنجرهٔ D42 تازه)، hysteria2/QUIC
  و UDP/443 واقعی، XHTTP real-exit (loopback آن در R43-3 اثبات شد)، نبود RSS sampler (سقف bounded + goroutine)، D21
  tray ساختاری، و per-app/DNS-through-pool/Windows/Android/GUI خارج از دامنه.
  بازبینی مستقل batch J-6 `Ready with findings` بود. **انتشار:** batch user-facing
  `v1.5.0` (minor) منتشر شد؛ جزئیات در بخش R16-J-6 بالا آمده است.
  **دروازه:** همهٔ موارد قبل گذشتند؛ کاهش دامنه صریح و مستند است، نه بی‌صدا.

#### کارهای باز بعدی (به‌روزرسانی ۲۰۲۶-۱۲-۲۹؛ D92 ریجکت همیشگی پیشنهادها با فهرست صریح state/backup و un-reject در CLI/tray/notification پیاده‌سازی/تست/بازبینی و با `v3.2.0` در ۲۰۲۶-۱۲-۲۹ منتشر شد؛ D93/A34 دنبال‌کردن bounded redirect در پراب HTTP تشخیصی D85/D86 برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked با تأیید pool و مقصد اصلی پیاده‌سازی/تست/بازبینی و با `v3.3.0` در ۲۰۲۶-۱۲-۳۱ منتشر شد؛ D91 سطح کامل کنترل tray با dialog بومی و helperهای pkexec پیاده‌سازی/تست/بازبینی و با `v3.1.0` در ۲۰۲۶-۱۲-۲۹ منتشر شد؛ D81/A26 اولویت diagnose/recheck دستی بر تشخیص خودکار همان مقصد پیاده‌سازی/تست/بازبینی و با `v3.0.2` در ۲۰۲۶-۱۲-۲۸ منتشر شد؛ D90 سازگاری flat schema با Xray 26.12.22 پیاده‌سازی/تست/بازبینی و با `v3.0.1` در ۲۰۲۶-۱۲-۲۸ منتشر شد؛ D89 حذف موتور مسیریابی embedded و اجرای همیشهٔ موتور خارجی Xray پیاده‌سازی/تست/بازبینی و با `v3.0.0` در ۲۰۲۶-۱۲-۲۸ منتشر شد؛ R50 operand پیش‌فرض eTLD+1 برای suffix و `--narrow` پیاده‌سازی/تست/بازبینی و با `v2.4.0` در ۲۰۲۶-۱۲-۲۷ منتشر شد؛ R49 هینت `transient` نوتیف پیشنهاد پیاده/تست/بازبینی و با `v2.3.1` در ۲۰۲۶-۱۲-۲۷ منتشر شد؛ R48 اعلان دسکتاپ پیشنهاد جدید با دکمه‌ها و تشخیص سریع پیاده/تست/بازبینی و با `v2.3.0` در ۲۰۲۶-۱۲-۲۷ منتشر شد؛ R47 پیشنهاد از شکست انتقال TLS مستقیم با تأیید pool پیاده/تست/بازبینی و با `v2.2.0` در ۲۰۲۶-۱۲-۲۷ منتشر شد؛ R45 نام‌گذاری v2rayN-وار `pool tcping`/`pool real-delay` و target فقط‌ترمینالی پیاده/تست/بازبینی و با `v2.0.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد؛ R44 تست کامل `pool test` با cursor پایدار و Check all exits منوی ترمینال پیاده/تست/بازبینی و با `v1.31.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد؛ R16-I-3 A..D پیاده/runtime-اثبات/بازبینی/تست‌شده و E مستندات/آمادگی انتشار و `v1.30.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد؛ R16-J-1 تا J-6 انجام شدند؛ R16-I-1A..G پیاده/تست/مستند و بازبینی‌شده؛ D81/A26 در `6eaaf5c` ادغام و بازنگری اولویت دستی آن با `v3.0.2` در ۲۰۲۶-۱۲-۲۸ منتشر شد؛ `v3.3.0` آخرین انتشار عمومی در ۲۰۲۶-۱۲-۳۱ است)

- **R16-I-3 — DNS-through-pool follow-up (D82/A27؛ ۲۰۲۶-۱۲-۲۴؛ A..D پیاده/runtime-اثبات‌شده تا ۲۰۲۶-۱۲-۲۵ و بازبینی مستقل `Ready`/تست مستقل PASS؛ E مستندات/آمادگی انتشار؛ minor `v1.30.0` در ۲۰۲۶-۱۲-۲۶ منتشر شد).** طرح `docs/r16-i-3-dns-followup.md`، §۱۲.۹ `contracts.md`، D82/A27 `requirements.md` و `architecture.md §۳/§۹`؛ A (`f56d3b0`)، B (`41dfd8f`/`889052f`)، C (`e1df806`)، D (`784de43`→`ae916b0`→`a47b6cf`→`8540239`) با بازبینی مستقل `Ready` و تست مستقل `PASS` بسته شدند. شاهد D: `spike/tun/evidence/r16i3-2026-12-25/RESULTS.md` و `matrix.tsv` (۸۱۲ PASS/۰ FAIL/۰ BLOCKED؛ S10 شامل ۴۵۱ PASS) و full suite overlay ۳۴ پکیج ok با ۵ no-test، race/vet/gofmt/bash -n تمیز؛ resolve در exit با fixture map محلی (بدون public resolver/real-exit probe)، `state=applying` unit-tested و runtime probeها نبود direct fallback را نشان دادند. E مستندات نهایی/آمادگی انتشار و تصمیم D60 (بدون بخش `Post-install / migration commands`؛ diff از `v1.29.0`/`e2720f5` بدون تغییر helper/wire/lease/unit/packaging) انجام شد. **انتشار (۲۰۲۶-۱۲-۲۶):** commit `ae0aadccf4772e48c1375232ea371dc887e17a08` با annotated tag object `42bc9ba92f4e134824a2636b9e70245a2612419b` (`--cleanup=verbatim`) به هر دو remote push شد؛ CI `51850931034` (main) و `51851682953` (tag) سبز شدند؛ Release run `51851682958` موفق شد و GitHub Release id `497754796` با ۱۷ دارایی، بدون draft/prerelease، منتشر شد؛ body شامل `RouteLatch v1.30.0` و بدون بخش D60 است؛ tarball amd64 با `SHA256SUMS` تطبیق کرد (`OK`) و باینری استخراج‌شده `RouteLatch v1.30.0`/commit `ae0aadccf4772e48c1375232ea371dc887e17a08`/build date `2023-11-14T22:13:20Z` را گزارش کرد. **قدم بعد:** ندارد؛ هیچ کار پیاده‌سازی باز نیست.
- **R16-I-1 — DNS-through-pool (D80/A25؛ A..F انجام و Ready؛ G مستندات نهایی/بازبینی‌شده؛ منتشرشده با `v1.29.0` در ۲۰۲۶-۱۲-۲۳؛ tag روی `3060e15`).** طرح/قرارداد در `docs/r16-i-1-dns-through-pool.md`، `contracts.md §۱۲`، `architecture.md §۳/§۹` و `requirements.md` (D80/A25) ثبت شد و A..F با fixture محلی پیاده/اثبات شدند: A `82ca93f`/`cb516f2`، B `c88f3aa`/`e78399c`، D `34f0565`/`a428586`، C `7807153`/`81aea48`/`c4ae9a5`، E `0fa982b`/`7360855`، F `aab549c`/`694f987`/`c4da76d` + `75e64de`. شاهد F `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md` (۳۴۰ PASS/۰ FAIL/۰ BLOCKED؛ `matrix.tsv` گروه‌های S0–S9؛ `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` ۳۴ پکیج ok) فقط fixture محلی/`--internal` و `resolv.conf` لوپ‌بک است (بدون resolver عمومی یا real-exit probe). محدودیت‌ها: systemd-resolved/LAN/app-DoH فقط شبیه‌سازی source-faithful، پنجرهٔ ~۱٫۲s سرویس‌پایین D29/R-25 به‌عنوان limit نه fail-closed، tray فقط offline-unit، سازگاری helper قدیمی با fixture/seam، probeهای گذار bound به `rl-tun0`. G مستندات زنده/راهنما و `release-readiness` در `93fed5c`/`d9b469b` نهایی شد؛ بازبینی مستقل نهایی `d9b469b`+`6eaaf5c` verdict `Ready with findings` داد (non-blocking minors در commit نهایی مستندات بسته شدند) و تست مستقل offline در `6eaaf5c` سبز شد (جزئیات در به‌روزرسانی بالاتر). یادداشت انتشار minor `v1.29.0` طبق D60 بخش دقیق `## Post-install / migration commands` با `sudo routelatch tun setup` برای کاربران TUN موجود (root-owned helper با upgrade جایگزین نمی‌شود؛ همان user/unit/data-dir) را داشت؛ D81/A26 (`1ad1665`/`9b198ba`، رکورد `818d673`) با تأیید کاربر پیش از انتشار در `6eaaf5c` ادغام شد و scope `v1.29.0` را ساخت. **انتشار (۲۰۲۶-۱۲-۲۳):** `v1.29.0` روی `3060e15` با annotated tag `b37364a8…`، CI `51423747090`، Release `51425028593` (id `495164993`، ۱۷ دارایی) و بررسی checksum/tarball موفق منتشر شد. **قدم بعد:** ندارد؛ هیچ کار باز v1 تازه‌ای نیست.
- **R16-J-1 — contract/acceptance برای pilot UDP (مدل سه‌حالتی D44، بدون کد): نوشته شد
  (۲۰۲۶-۱۱-۲۸؛ بازبینی Ready؛ تأیید کاربر ۲۰۲۶-۱۱-۲۹).** ورودی‌ها:
  `spike/tun/R16-J-UDP-RESEARCH.md`، D30/D32، `contracts.md §۱۰` و A17. خروجی
  `contracts.md §۱۱` + D42/D43/D44/A18: دامنهٔ pilot، مسیر UDP در transport/engine،
  سیاست هم‌ارز TCP، سه‌حالت `udp_mode` با مسیر direct اعلام‌شده، QUIC sniff/ECH، Vision/443
  و XUDP، رفع تأخیر ~۲۰۰ms، caps/صف‌ها/D13/status، IPv6، idle/teardown، soak،
  نمونهٔ واقعی pool با مجوز D42، و acceptance. پیاده‌سازی در R16-J-2..J-6 انجام
  شد.
  دروازه: بازبینی مستقل + تأیید کاربر؛ ضعیف‌کردن بی‌صدای سیاست no-UDP مجاز
  نیست.
- **R16-J-2 — engine/frontend UDP (بدون TUN): انجام شد (۲۰۲۶-۱۱-۲۹؛ بازبینی
  `Ready`).** مسیر SOCKS/engine، `udp_mode`، sniff/ECH، سقف/D13 و status/CLI
  پیاده شدند؛ جزئیات و checkها در bullet همان task بالا آمده است.
- **R16-J-3 — TUN UDP/route swap/flush: انجام شد (۲۰۲۶-۱۱-۳۰؛ بازبینی
  `Ready with findings`؛ runtime-verified در کانتینر ایزوله).** `tun.configure`،
  route سه‌حالتی، liveness/engine-down، lease/status و patch overlay پیاده شدند؛
  جزئیات/checkها در bullet همان task بالا و `spike/tun/R16-J-3-UDP-TUN.md`
  است. **UDP از TUN در
  `on-*` proxied و در `off` direct است** (نه بلاک سرتاسری)؛ A18 بعداً در J-6
  پذیرفته شد.
- **R16-J-4 — transport/exit و ماتریس runtime: انجام شد (۲۰۲۶-۱۱-۳۰؛ بازبینی
  `Ready with findings`؛ جزئیات در bullet همان task بالا).** Vision `-udp443`، SOCKS5 UDP،
  hysteria2 sidecar، VLESS/Trojan روی raw/tls/ws/grpc برای IPv4/IPv6، سقف
  payload، bypass seam و cancellation پیاده/اثبات شدند؛ XHTTP در آن زمان تنها
  gap transportی بود و در R43-3 (۲۰۲۶-۱۲-۰۷) برای رکوردهای flow-empty VLESS/Trojan
  روی loopback بسته شد؛ flow Vision روی XHTTP و Vision ساده/443 جدا gap
  می‌مانند و خروجی واقعی بدون شاهد عبور
  (J-5: ۰/۱۰)، hysteria2/QUIC واقعی و UDP/443 واقعی آزمون‌نشده‌اند. **J-5 اجرا
  شد و شاهد real-exit نداد؛ J-6 در ۲۰۲۶-۱۱-۳۰ A18 را با limits پذیرفت و آخرین
  task بود.**
- **R16-J-5..J-6 — پذیرش pilot UDP: انجام شدند.** **J-5 (نمونهٔ واقعی pool) در
  ۲۰۲۶-۱۱-۳۰ اجرا شد و شاهد مثبتِ real-exit تولید نکرد (۰/۱۰)؛** J-6 ماتریس A18
  را ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد و A18 را پذیرفت. شکاف real-exit
  صریح نگه داشته شد و ادعای پوشش کامل UDP مجاز نیست؛ بستن آن نمونهٔ مجاز جدید
  (exit با UDP فعال) و پنجرهٔ D42 تازه می‌خواهد.
- **Verification backlog (باز، شروع‌نشده؛ به‌روزشده ۲۰۲۶-۱۱-۲۸):** Wayland/GNOME،
  دیده‌شدن fail-open در status/آیکن (in-gap calls فقط block/timeout می‌شوند)،
  Login/autostart auto-enable، runtime arm64 (تعویق کاربر)، caveat D21 debug؛
  نرخ شکست UDP روی pool واقعی (J-5 اجرا شد؛ ۰/۱۰ و نمونهٔ بیشتر پنجرهٔ D42 تازه
  می‌خواهد). **`TestManualRestartDoesNotConsumeAutomaticBudget` در اجرای اول CI
  `47671684537` (۲۰۲۶-۱۲-۰۶) یک‌بار زیر بار flake کرد** («engine was not replaced»،
  ۸٫۲۸s)؛ با commit `9f84cf5` و patch `v1.25.1` (۲۰۲۶-۱۲-۰۷) رفع شد: صف restart
  پیش از انتشار `ready` drain می‌شود و تست رگرسیون پنجرهٔ ready را pin می‌کند.
  **اجرای اول CI تگ `v1.26.0` (run `48056372838`، ۲۰۲۶-۱۲-۰۸) نیز یک‌بار در flake
  شناخته‌شدهٔ D-Bus `TestSessionBusHandshakeHonoursDeadline/tray_registration`
  (۰٫۲۰s) شکست خورد و attempt ۲ سبز شد؛** fixture همان تست در ۲۰۲۶-۱۲-۰۸
  ریشه‌یابی/اصلاح شد (drain سوکت با حفظ assertion `DeadlineExceeded`) و
  bounded waitهای UDP هم اصلاح شدند؛ جزئیات و checkها در بخش «پایدارسازی
  دوبارهٔ CI» بالا ثبت است. **TUN-active
  واقعی host دیگر باز نیست:** روی یک هاست Plasma/X11 با
  tray/آیکن/route/restore/uninstall PASS شد، با محدودیت رویدادهای D-Bus
  به‌جای کلیک فیزیکی panel و نبود ترافیک عمومی (`spike/tun/H-TRAY-HOST.md`).
  **panel contrast هم باز نیست:** روی BreezeDark PASS شد و محدودیت light-theme
  (synthetic) ثبت است؛ شاهد `spike/tun/PANEL-CONTRAST.md` و commits
  `3616d11`/`9f89518`. H addendum rerun انجام شد (۱۴ PASS / ۲ NOTRUN)؛
  **R-28 off-link و start-limit recovery دیگر باز نیستند** (هر دو PASS؛ warning
  R-28 در `status` دیده می‌شود ولی در `tun status`/tray نه).
- پیاده‌سازی و پذیرش UDP در R16-J-2..J-6 کامل شد؛ نمونهٔ pool فقط در R16-J-5 و
  دقیقاً در مرز D42 (کوچک/خواندنی/ساختگی/بدون دادهٔ خصوصی) اجرا شد. رفتار
  منتشرشدهٔ v1.4.0 (DNS مستقیم و UDP غیرDNS بلاک) با این batch تغییر کرد؛
  pilot از `v1.5.0` (minor) منتشر شد و اکنون در `v1.8.0` است.

#### ترتیب، موازی‌کاری و دروازه‌ها

```text
R16-A (gate) ──► R16-B ──► R16-C ──┐
                    │              ├──► R16-D ──► R16-E ──► R16-F ──► R16-H
                    └──────────────┘                     └──► R16-G ──┘
                                                                     │
                                          R16-I-1 (DNS؛ D80/A25؛ A..F پیاده/Ready، G مستندات نهایی/بازبینی‌شده؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ منتشر شد)
                                                                     │
                                          R16-J-1 (contract، انجام/تأیید ۲۰۲۶-۱۱-۲۹)
                                                                     │
                                          R16-J-2 (engine/frontend، انجام ۲۰۲۶-۱۱-۲۹)
                                                                      │
                              ┌───────────────────────────────────────┴──┐
                              ▼                                          ▼
                       R16-J-3 (TUN، انجام ۲۰۲۶-۱۱-۳۰)    R16-J-4 (transport، انجام ۲۰۲۶-۱۱-۳۰)
                              └───────────────────┬──────────────────────┘
                                                  ▼
                                          R16-J-5 (انجام ۲۰۲۶-۱۱-۳۰؛ ۰/۱۰) ──► R16-J-6 (A18 با limits، ۲۰۲۶-۱۱-۳۰)
```

- R16-A تنها دروازهٔ فنی است؛ تا `Ready` نشدن، C/D/F/G شروع نشوند. B می‌تواند
  روی مدل داده موازی شود.
- C و D به‌ترتیب سرویس و engine را می‌سازند؛ E/F روی قرارداد B/D؛ G بعد از
  C/D/E. H آخرین task فاز اول است.
- R16-I/J پس از H شروع می‌شوند و **بخشی از A17 نیستند**؛ تحقیق آن‌ها می‌تواند
  از شواهد R16-A استفاده کند. J-1 قرارداد را نوشت، بازبینی و تأیید شد؛ J-2 مسیر
  engine/frontend را پیاده کرد و بازبینی `Ready` گرفت؛ J-3 مسیر TUN/configure/
  flush را پیاده و runtime-verified کرد (`Ready with findings`)؛ J-4
  transport/exit و ماتریس payload را پیاده و runtime-verified کرد (`Ready with
  findings`)؛ **J-5 اجرا شد و شاهد real-exit نداد؛ J-6 ماتریس A18 را ۲۰/۲۰ با
  limits پذیرفت و R16-J کامل است.** I-1 مستقل، approved (D80/A25)؛ A..F آن با
  fixture محلی پیاده/اثبات و Ready شدند و G مستندات نهایی/بازبینی‌شده است (verdict
  نهایی `Ready with findings`؛ minors بسته شد)؛ ترتیب `A → (B ∥ D) → C → E → F → G`؛
  D81/A26 در `6eaaf5c` ادغام شد و `v1.29.0` (minor؛ همراه D60) در ۲۰۲۶-۱۲-۲۳ منتشر شد.
- هیچ taskی مجوز نصب واقعی systemd، تغییر شبکه، تست با خروجی عمومی یا انتشار
  نیست؛ این‌ها در R16-A/G/H/I/J با مجوز همان جلسه/محیط انجام می‌شوند. نمونهٔ
  واقعی pool فقط در J-5 و در مرز D42 مجاز است، نه زودتر.
- اگر R16-A `Blocked` شد، تصمیم D29 باز می‌شود؛ کاهش بی‌صدا (root engine، TUN
  در engine، حذف fail-closed، direct کردن UDP) مجاز نیست. دروازهٔ J-2
  (sniff/ECH/engine data path)، دروازهٔ J-3 (delay/TUN caps/switch/flush) و
  دروازهٔ J-4 (transport/exit و payload matrix) گذشتند؛ دروازهٔ J-5 (نمونهٔ واقعی
  pool) نتیجهٔ منفی داد (۰/۱۰) و pilot با محدودیت صریح و مستند پذیرفته شد، نه با
  ادعای پوشش؛ J-6 A18 را با limits بست.

### R15 — سطح کنترل tray (تعریف ۲۰۲۶-۱۱-۲۵؛ R15-0 تا R15-H انجام شدند؛ v1.1.0 در ۲۰۲۶-۱۱-۲۶ منتشر شد)

**وضعیت واحد (a): R15-0 تا R15-H انجام شدند و `v1.1.0` در ۲۰۲۶-۱۱-۲۶ منتشر شد؛ هیچ کار باز R15 نمانده است.** تصمیم D28 و معیار A16
ثبت شدند و طراحی در `docs/contracts.md §۷.۳`/`§۷.۵` و
`docs/architecture.md §۷` آمده است. در جلسهٔ تعریف (۲۰۲۶-۱۱-۲۵) هیچ کد، تست،
بسته، سرویس، autostart، تنظیم دسکتاپ یا tray واقعی تغییر نکرد. HEAD هنگام تعریف
`cff2884` و working tree پاک بود. commit تعریف این سند در پایان همان جلسه انجام
شد؛ self-review پلن علیه چک‌لیست coverage/grounding/sequence/verification انجام
شد و verdict برای کار رفع‌مانع **Ready for R15-A** بود؛
R15-B به نتیجهٔ دروازهٔ A وابسته بود. R15 یک milestone **پس از v1** است و
R1–R14/v1.0.1 را باز نمی‌کند؛ R14 بسته می‌ماند.

**انتشار v1.1.0 — انجام شد (۲۰۲۶-۱۱-۲۶):** تگ annotated `v1.1.0` (شیء
`7abe9704f66cbcc78fe6340093e8a365324b9407`) روی commit
`532c1697da6140fdfd5258dc98da2c1f7927cc61` (`532c169`) در هر دو remote push شد.
`CI` `45796357850` روی همان commit سبز بود و `Release` `45800238447` همهٔ jobها
(plan/build/package/RPM/assemble/publish) را سبز گذراند. Release عمومی `v1.1.0`
(id `459257636`، بدون draft/prerelease) با ۱۷ دارایی (چهار tarball، چهار
`.deb`، چهار spec، چهار RPM باینری و `SHA256SUMS`) منتشر شد:
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.1.0>. body با
«RouteLatch v1.1.0 — tray control surface» شروع می‌شود (پیام تگ annotated).
انتشار طبق مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ در `AGENTS.md`/همین پلن انجام شد، بدون
درخواست جدا. جزئیات در `docs/release-readiness.md`.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۵ (R15-A):** دروازهٔ فنی منو روی Plasma 6.6.7/X11 و
bus ایزوله اجرا شد؛ شاهد در `spike/tray/MENU-FINDINGS.md` و
`spike/tray/evidence/menu-*-2026-11-25.*` است. verdict: R15-A **انجام شد** و
R15-B0 **Ready** است؛ R15-D1 باید live apply را با key پایدار پیاده کند و
صفحه‌گردانی را برای جلوگیری از ۵۱ `GetLayout` در هر صفحه دسته‌بندی کند. شکاف‌های
ثبت‌شده: اسکرین‌شات checkmark/سطح سوم و آزمون Wayland/GNOME.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۵ (R15-B0):** `status.resume_requires_restart` به‌صورت
فیلد additive در `StatusData` پیاده شد: فقط وقتی true که همین process وارد
stopped شده باشد (`s.stopped && s.stoppedByThisProcess`)؛ process تازه در
stopped مقدار false صریح دارد؛ payload قدیمی بدون فیلد در مشتری `nil`/unknown
می‌ماند و `schema_version` تغییر نکرده است. هشدار `status` بین stopped-by-process
و process تازه فرق می‌کند. `go vet`/`go build`/`go test ./internal/control/...`
سبز و full tests (acceptance ۱۳۰٫۱s) سبز؛ بازبینی مستقل **Ready** با یک nit
رفع‌شده. قاعدهٔ encode/decode در `docs/contracts.md §۷.۱` ثبت شد.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۵ (R15-B):** بستهٔ `internal/trayui` به‌عنوان
model/controller خالص (بدون DBus) اضافه شد: `Caller` هم‌شکل `control.Client`،
`Lifecycle` برای Quit/RestartEngine و رویدادهای `restarting`/`ready`، `Notifier` و
`AutostartManager`؛ درخت منو با key پایدار و enum بستهٔ actionها؛ یک pending
confirmation با expiry/replacement/cancel؛ یک job slot با منع درخواست تکراری؛
refresh با fingerprint؛ stopped بر اساس `resume_requires_restart` (true→Restart،
false→resume، nil→محافظه‌کارانه)؛ sanitize/truncate همهٔ labelها. تست‌های fake
caller/control server در-process، جدول کامل actionها، `OK=false`، fixture ۱۷۶
pool/۱۱۷ rule، label مخرب و race سبز؛ `go vet`/`go build`/full tests سبز. یک
اجرای `internal/acceptance` پیش از rerun فوری flake کرد و signature آن در خروجی
truncate‌شده گم شد؛ `internal/trayui` در همان اجرا سبز بود. بازبینی مستقل
B0/B/C پس از R15-C انجام می‌شود.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۵ (R15-C):** `restart-engine` سطح process در supervisor
پیاده شد: کانال دوم per-tray-generation (`ROUTELATCH_TRAY_EVENT_FD`) برای
`restarting`/`ready` و پذیرش فرمان فقط از pipe کنترل همان-uid tray؛ marker
`starting` قبل از teardown، teardown کامل child با pidfd و spawn child جدید،
readiness با generation + `status.ready` + listener mode-aware + همان tray، و
سپس `ready`؛ رد `ready` کهنه با generation/token/pipe تازه. شکست‌ها fail-closed
با exitهای مستند 1/7/8 و بدون `ready` کاذب؛ restart دستی budget خودکار را مصرف
نمی‌کند و quit/lost/error سریال می‌مانند. تست‌های fake child/tray، `-race` و
full tests سبز و بازبینی lifecycle مستقل **Ready**. adapter واقعی deedles
همچنان R15-D2 است.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۵ (R15-D1):** `internal/trayui` یک لایهٔ `Backend`/
`Binder`/`Runner` گرفت: درخت با key پایدار از View ساخته/به‌روز می‌شود (add/
remove/move/update، صفحه در یک Apply دسته‌ای)، View بدون تغییر هیچ فراخوانی
نمی‌سازد، خطای Apply rebuild اجباری و `LastError` دارد، و Runner با cadenceهای
status/list/restart/core، forward رویداد lifecycle، worker غیرمسدودکنندهٔ کلیک و
Stop/Close تمیز کار می‌کند. بدون DBus و بدون کد tray محصول؛ adapter deedles در
D2. تست‌های recording sink، idempotency، ترتیب/حذف، fake clock، race،
`-count=20`/`-race -count=5` و leak سبز و بازبینی مستقل **Ready** (یک panic در
retry اولیه رفع شد). D2 باید کلید batch را با Parent سپس Key حل کند (Add می‌تواند
موقتاً کلید descendant را تکرار کند) و icon/tooltip سطح item را از controller
پر کند.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۶ (R15-D2):** منوی ثابت سه‌آیتمی با controller/runner
واقعی جایگزین شد: `TrayOptions.Socket`/`DataDir` از `store.Paths` و env؛ adapter
deedles با identity مسیر کامل (رفع collision کلید تودرتو)، یک Apply در هر View،
add/move/remove/update، radio/check، separator/submenu، icon/tooltip و
click→Runner.Click؛ lifecycle با نوشتن غیرمسدودکنندهٔ `quit`/`restart-engine` و
خواندن ordered `restarting`/`ready` با رد token کهنه/ready بی‌گیت؛ Notifier
coalesce/dedupe/bounded؛ `ready` فقط پس از registration و `tray.New` failure به
exit 7. اجرای KDE gated با data-dir ایزوله (Plasma/X11، ۰۳:۰۸Z) radio sync،
stop/stopped header، restart فقط تا `ready`، all-direct resume، `kill -9` tray و
re-register و Quit پاک را ثبت کرد؛ هیچ تنظیم میزبان تغییر نکرد. آزمون‌نشده:
Wayland/GNOME، تأیید بصری/اسکرین‌شات، desktop proxy واقعی و actionهای
pool/rules/proposals. **اثر جانبی probe:** اجرای اشتباه `plasmashell/kwin_x11
--version` بدون DISPLAY یک DrKonqi ساخت که بسته شد؛ نشست زنده (PIDهای
۴۳۴۹/۴۳۷۴) دست‌نخورده ماند و هیچ تنظیمی تغییر نکرد.

**به‌روزرسانی ۲۰۲۶-۱۱-۲۶ (R15-E):** audit منوی pool نشان داد ساختار/اکشن‌های
موجود تقریباً کامل است؛ دو انحراف رفع شد: ترتیب `Test selected exit` پیش از
`Test first 20 usable` و label سقف بر پایهٔ `contract.MaxPoolTestExits`. تست‌های
جدید ۱۷۶رکورد/صفحه‌ها/groups ۱۰۰-۴۰-۲۰-۱۶، gating رکوردهای healthy/unknown/
cooling/unsupported/invalid/insecure/stopped، auto-pin، select/remove با
confirmation، job سقف‌دار و `ErrBusy`، legacy unsupported با `state_locked` و
notification sanitize را پوشش می‌دهند. **rerank طبق contracts §۷.۳ sync است، نه
job؛ متن ردیف E اصلاح شد.** KDE برای این ردیف اجرا نشد؛ cap ۲۰ فقط
source-inspected است.

**هدف و نتیجهٔ قابل مشاهده.** tray desktop از یک آیکن با چند آیتم ثابت به سطح
کنترل runtime تبدیل می‌شود: status، mode (شامل stop/restart)، proposals،
approved rules، pool، desktop proxy، diagnostics، backup، autostart toggle و
quit. هر action به همان management op موجود یا پیام lifecycle supervisor نگاشت
می‌شود؛ tray هیچ منطق مسیریابی/pool مستقل ندارد. عملیات نیازمند متن در CLI
می‌مانند و یک آیتم `Terminal menu…` منوی کامل CLI را باز می‌کند.

**تصمیم‌های کاربر (D28، ۲۰۲۶-۱۱-۲۵).**
- عملیات متنی (add rule، add/import pool، diagnose، `config set`، restore بکاپ)
  در CLI/`Terminal menu` می‌مانند؛ دیالوگ `kdialog`/`zenity` یا ورودی متن در tray
  اضافه نمی‌شود.
- زبان منو و notification **English** است؛ i18n خارج از این milestone است.
- کنترل کامل runtime با تأیید دو مرحله‌ای، شامل حذف rule/exit، clear proposals،
  restore پروکسی دسکتاپ، `Stop listening` و `Restart engine` سطح process.
  **(به‌روزرسانی D33، ۲۰۲۶-۱۱-۲۸): تأیید دو مرحله‌ای حذف شد و این actionها
  تک‌کلیکی‌اند؛ بقیهٔ تصمیم‌ها بدون تغییرند.**
- pool/rules گروه‌بندی و صفحه‌بندی می‌شوند (۲۰–۲۵ آیتم در هر صفحه).
- مدیریت service/systemd، restore بکاپ دلخواه، diagnose متنی و GUI کامل خارج از
  دامنه‌اند. D21/D26 و invariantهای مسیر/pool تغییر نمی‌کنند.

**مرز و واقعیت‌های پایه (بررسی ۲۰۲۶-۱۱-۲۵).**
- tray فعلی در `internal/app/tray.go` فقط Quit، نمایش log path و راهنمای restore
  پروکسی دسکتاپ را دارد؛ هیچ `control.Client` ندارد و فقط pipe
  `quit`/`lost`/`error` به supervisor دارد. پیام `restart-engine` در R15-C
  اضافه می‌شود، نه بخشی از وضعیت فعلی.
- همهٔ عملیات لازم از قبل وجود دارند: `status`، `mode`، `rules.*`، `pool.*`،
  `proposals.*`، `desktop.*`، `backup`، `doctor` و `autostart` محلی. **op جدید
  management لازم نیست.** `pool test` سقف `MaxPoolTestExits=20` دارد و proposals
  فقط در حافظهٔ process هستند (D21).
- `deedles.dev/tray v0.2.0` زیرمنو، separator، radio/checkmark،
  visible/enabled، تغییر label و add/remove آیتم را از source دارد؛ R13-A
  registration/menu click/notification را روی Plasma 6.6.7 اثبات کرد، ولی
  زیرمنوی تودرتو، toggle و به‌روزرسانی زندهٔ منو **آزمون‌نشده**اند.
- مسیرهای canonical instance و socket همان §۷.۵ هستند؛ tray باید socket را از
  `store.Paths.Socket` بگیرد و از همان peer check same-uid استفاده کند.
- `status` در stopped معتبر است؛ ترک stopped در همان process ممنوع است و
  restart سطح process لازم دارد (R-4). R15-B0 یک فیلد additive
  `resume_requires_restart` اضافه می‌کند تا tray (و CLI) بین stopped-by-process
  و process تازه‌ای که در stopped بالا آمده فرق بگذارند؛ بدون آن، وضعیت با
  restart خود tray گم می‌شود. این حالت در UI باید صریح و قابل‌بازیابی باشد.
- toolchain همان Go **1.27.4** pin‌شده در `go.mod` است. در این محیط `go` در
  `PATH` نیست؛ روش R13-A (toolchain module zip تأییدشده زیر `/tmp/opencode`،
  `GOTOOLCHAIN=local`) مرجع است. نصب system-wide Go بدون مجوز لازم نیست.

**قرارداد.** درخت منو، جدول actionها، اجرای تک‌کلیکی (D33)، job/refresh، حالت
stopped، Quit/پروکسی دسکتاپ، Terminal menu و امنیت خروجی در
[`contracts.md`](contracts.md) §۷.۳ آمده‌اند. پیام `restart-engine` و
transitionهای supervisor در [`contracts.md`](contracts.md) §۷.۵ هستند. خلاصهٔ
منو:

```text
Status · Mode · Proposals · Approved rules · Pool · Desktop proxy
Diagnostics · Data · Settings · Advanced · Last action · Quit
```

**دامنهٔ پیشنهادی فایل‌ها.** R15-B0 در `internal/control/ops_status.go` و
تست‌های status؛ R15-B/D1 در بستهٔ جدید `internal/trayui` (model/controller/
runner، مسیر پیشنهادی)؛ R15-C در `internal/app/supervisor.go` و تست‌های موجود
`internal/app/app_test.go`/`integration_test.go` (یا فایل جدید)؛ R15-D2 در
`internal/app/tray.go`/`tray_menu.go` و
`cmd/routelatch/run.go` برای `TrayOptions`؛ R15-E..G2 در فایل‌های domain همان
`internal/trayui` و تست‌هایشان. مسیرهای جدید پیشنهادی‌اند و پس از R15-A/B
تثبیت می‌شوند؛ تغییر هم‌زمان فایل‌های مشترک منو/supervisor بین workerها ممنوع
است.

**کارها.**

| ID | task | نتیجه | وابستگی | check اصلی |
| --- | --- | --- | --- | --- |
| R15-0 | **ثبت و بازبینی پلن — انجام شد (۲۰۲۶-۱۱-۲۵)** | D28/A16/contracts/architecture/plan هم‌خوان و بدون ادعای پیاده‌سازی؛ مسیرها/opها/رفتارها با کد فعلی سنجیده شدند؛ self-review پلن شکاف مادی نداشت و verdict برای R15-A **Ready** است | — | `git diff --check`؛ لینک‌های سند؛ grep برای ادعای کهنه؛ بازبینی با پرسش‌های coverage/grounding/sequence/verification؛ commit مستندات |
| R15-A | **spike قابلیت‌های منوی tray — انجام شد (۲۰۲۶-۱۱-۲۵)** | شاهد واقعی روی Plasma 6.6.7/X11: زیرمنوی تودرتو/separator، radio (بصری)، checkmark (layout/host، بدون اسکرین‌شات)، visible/enabled (D-Bus/host، بدون تصویر پنهان/خاکستری)، add/remove/relabel **در منوی باز**، صفحهٔ ۲۰آیتمی از fixture ۱۷۶ با clamp، و label بلند/Unicode کار می‌کنند؛ `AboutToShow`/`Opened`/`Clicked`/`Closed`، زمان `GetLayout`/`Event` و amplification host ثبت شد. نتیجه برای R15-D1: live apply کافی است و reopen-only لازم نیست؛ صفحه‌گردانی ۲۰ردیفی ۵۱ `GetLayout` می‌سازد و باید دسته‌بندی شود. شکاف‌ها: اسکرین‌شات checkmark و سطح سوم زیرمنو، و آزمون Wayland/GNOME. شاهد: `spike/tray/MENU-FINDINGS.md` و `spike/tray/evidence/menu-*-2026-11-25.*`؛ build چهار معماری static؛ هیچ کد محصول | R15-0 | KDE gated انجام شد (یک آیتم موقت، حذف‌شده)؛ offline با fake watcher؛ `GetLayout`/`Event`/`SetProps` در `evidence/`؛ snapshot در `research.md`؛ verdict برای R15-B0 **Ready** |
| R15-B0 | **`status.resume_requires_restart` — انجام شد (۲۰۲۶-۱۱-۲۵)** | فیلد `ResumeRequiresRestart *bool` (tag `resume_requires_restart`) در `StatusData`؛ `status()` همیشه مقدار صریح true/false می‌فرستد و منبع واحد `s.stopped && s.stoppedByThisProcess` است؛ process تازه در stopped → false؛ targeted/all-proxy → false؛ payload قدیمی بدون فیلد در مشتری `nil`/unknown می‌ماند؛ `schema_version` ۱ بدون تغییر؛ هشدار stopped-by-process و process تازه متفاوت؛ قاعدهٔ encode/decode در `docs/contracts.md §۷.۱`؛ تست‌های focused و full tests سبز (acceptance ۱۳۰٫۱s)؛ بازبینی مستقل **Ready** با یک nit رفع‌شده | R15-A | تست control برای stopped-by-process، process تازه در stopped و targeted؛ JSON additive؛ هشدار درست؛ decode JSON بدون فیلد؛ سازگاری مشتری قدیمی؛ `go test ./internal/control/...` |
| R15-B | **controller/model در `internal/trayui` — انجام شد (۲۰۲۶-۱۱-۲۵)** | بستهٔ جدید `internal/trayui` (فقط model/controller، بدون DBus): snapshot تایپ‌شده از status/rules/pool/proposals/desktop/autostart/env/config/paths؛ `Caller` هم‌شکل `control.Client` (envelope با `OK=false` شکست است)، `Lifecycle` (Quit/RestartEngine + رویدادهای bounded `restarting`/`ready`) و `Notifier`/`AutostartManager` برای adapter آینده؛ `Controller.View/Refresh*/Trigger/Confirm/HandleEvent/Tick/SetPage`؛ درخت با key پایدار و enum بستهٔ ۳۲ action با نگاشت صریح به request/target؛ یک pending confirmation با expiry ۶۰s/replacement/cancel و یک job slot با منع تکرار؛ fingerprint روی snapshot پاک‌شده + pending/job/page/restart (بدون rebuild در دادهٔ ثابت)؛ sanitize همهٔ labelهای داینامیک با `control.SanitizeTerminal` و truncate؛ stopped با tri-state `resume_requires_restart` (true → Restart engine، false → resume، nil → محافظه‌کارانه)؛ بدون dependency جدید و بدون منطق routing/pool | R15-A/B0 | fake caller و control server در-process؛ جدول کامل actionها؛ sequence رویداد restart؛ pending expiry/replacement/cancel؛ `OK=false`؛ fixture ۱۷۶ pool و ۱۱۷ rule؛ page clamp؛ label مخرب ESC/CR/bidi؛ no duplicate request؛ `go test -race`، `go vet`، full tests سبز (یک اجرای acceptance flaked با signature گم‌شده، rerun فوری سبز؛ `internal/trayui` در همان اجرا سبز بود) |
| R15-C | **restart engine در supervisor — انجام شد (۲۰۲۶-۱۱-۲۵)** | کانال دوم per-tray-generation (fd 5، `ROUTELATCH_TRAY_EVENT_FD`) با write غیرمسدودکنندهٔ `restarting <token>`/`ready <token>`؛ `restart-engine` فقط از pipe کنترل همان-uid tray؛ marker `starting` پیش از teardown، سپس `restarting`؛ teardown کامل child قدیمی با pidfd، spawn `run --headless` جدید، readiness با generation نسل جدید + `status.ready` + listener mode-aware + همان tray ثبت‌شده، سپس `ready` marker/event؛ رد `ready` کهنه با generation/token/pipe تازه؛ شکست marker/teardown/spawn → fail-closed exit 1، timeout/child exit/tray گم‌شده → exit 8/1/7 مستند و هرگز `ready`؛ restart دستی از budget خودکار مصرف نمی‌کند؛ restart دستی حین startup/restart خودکار نادیده گرفته می‌شود، پیام‌های صف‌شده حین یک restart دستی در drain بعدی حذف می‌شوند (tray سریال می‌کند؛ best-effort)، و quit/lost/error سریال می‌مانند؛ هیچ restart درون‌process | R15-B | fake child/tray: success، quit حین restart، شکست child، tray گم‌شده، marker transition، stopped؛ نبود موفقیت کاذب با `ready` کهنه؛ timeout/رویداد گم‌شده → unconfirmed؛ no in-process restart؛ `go test ./internal/app/...` ۱۹s، `-race` ۱۰۸s و full tests (acceptance ۱۱۸٫۵s) سبز؛ بازبینی lifecycle مستقل **Ready** (۱۵ تست و F2×۱۰ rerun) |
| R15-D1 | **binder/runner با backend ساختگی — انجام شد (۲۰۲۶-۱۱-۲۵)** | `Backend{Build,Apply,Close}` روی `MenuItem` با key پایدار/نوع/visible/enabled/radio/checkbox/icon/tooltip و `Tray`؛ `Binder` اعتبارسنجی کلید/عمق، `Build` اولیه و یک `Apply` deterministic در هر View تغییرکرده (removal/add/move/update؛ صفحهٔ ۴۰عملیاتی در یک فراخوان)، View ثابت بدون فراخوان؛ خطای Apply کلیک‌ها را پاک و rebuild اجباری می‌کند و `LastError`/log دارد؛ `Runner` با Loading اولیه و `RefreshAll` async، cadenceهای status/list/restart/core، forward رویداد lifecycle، worker غیرمسدودکنندهٔ کلیک با همان مسیر Trigger/Confirm، رد کلیک disabled/unknown/stopped و Stop/Close تمیز | R15-B/C | recording sink؛ apply دوباره idempotent؛ تغییر ترتیب/حذف/relabel؛ event/click؛ handler غیرمسدودکننده؛ fake clock؛ `-count=20` و `-race -count=5` سبز؛ نبود fd/goroutine leak؛ full tests (acceptance ۱۱۶٫۹s) سبز؛ بازبینی مستقل **Ready** (یک panic در retry اولیهٔ Start پیدا و رفع شد) |
| R15-D2 | **اتصال واقعی tray و actionهای هسته — انجام شد (۲۰۲۶-۱۱-۲۶)** | `TrayOptions.Socket`/`DataDir` از `store.Paths` و env (`ROUTELATCH_TRAY_SOCKET`/`ROUTELATCH_DATA_DIR`)؛ `internal/app/tray_menu.go` adapter واقعی deedles برای Build/Apply/Close با identity مسیر کامل (رفع collision کلید تودرتو)، add/move/remove/update، radio/check clearing، separator/submenu، icon/tooltip و click→Runner.Click؛ `tray_lifecycle.go` نوشتن غیرمسدودکنندهٔ `quit`/`restart-engine`، خواندن ordered `restarting`/`ready` با رد token کهنه/ready بی‌گیت، Notifier coalesce/dedupe/bounded؛ wiring `control.Client{Path: Socket}`، autostart/paths و `ready` فقط پس از registration؛ `tray.New` failure→`tray_unavailable`/exit 7 | R15-D1 | واحد/race/full tests سبز (acceptance ۱۲۴٫۰s)؛ build استاتیک چهار معماری؛ KDE واقعی Plasma/X11 با data-dir ایزوله (۰۳:۰۸Z): radio sync، stop/stopped header، restart فقط تا event `ready`، all-direct resume، `kill -9` tray و re-register، Quit پاک؛ بدون تغییر تنظیم میزبان. **آزمون‌نشده:** Wayland/GNOME، تأیید بصری/اسکرین‌شات، desktop proxy واقعی، actionهای pool/rules/proposals. **اثر جانبی ثبت‌شده:** probe اشتباه `plasmashell/kwin_x11 --version` بدون DISPLAY یک DrKonqi ساخت که بسته شد؛ نشست زنده (PIDهای ۴۳۴۹/۴۳۷۴) دست‌نخورده ماند |
| R15-E | **pool — انجام شد (۲۰۲۶-۱۱-۲۶)** | audit نشان داد pool tree/actionها تقریباً کامل بودند؛ دو انحراف قراردادی رفع شد: ترتیب `Test selected exit` قبل از `Test first 20 usable` (مطابق §۷.۳) و label بر پایهٔ `contract.MaxPoolTestExits` به‌جای ۲۰ hardcoded. بقیهٔ summary/auto-pin/groups/pagination/remove confirmation/refresh-test jobs/disabledها از B/D2 موجود بود. **rerank مطابق contracts §۷.۳ sync است، نه job؛ ادعای job در این ردیف اصلاح شد** و کد قرارداد را دنبال می‌کند | R15-D2 | fixture ۱۷۶ رکورد و گروه‌ها ۱۰۰/۴۰/۲۰/۱۶؛ صفحه ۲۰ردیفی و clamp؛ select/test gating برای healthy/unknown/cooling/unsupported/invalid/insecure/stopped؛ auto/pin radio؛ select+remove confirmation یک‌بار؛ job سقف‌دار بدون ID و `ErrBusy` تکراری؛ selected-exit target؛ legacy unsupported از `pool.Build` واقعی و خطای `state_locked`؛ notification sanitize؛ race/`-count=20`؛ full tests (acceptance ۱۱۸٫۰s) سبز. **آزمون‌نشده:** cap ۲۰ به‌صورت end-to-end اجرا نشد (source-inspected در `ops_pool.go`)؛ KDE برای این ردیف skip شد |
| R15-F | **rules + proposals — انجام شد (۲۰۲۶-۱۱-۲۶)** | audit نشان داد implementation کامل بود؛ یک ناسازگاری availability رفع شد: `allowedLocked` اکنون Recheck را برای proposalهای unroute رد می‌کند تا منو و کلیک کهنه یک قاعده داشته باشند و override جدا در `menu.go` حذف شد. rules با pagination/remove confirmation/selected ID؛ proposals pending/decided/expired؛ accept route و unroute؛ reject/recheck/clear دقیقاً یک‌بار؛ unroute recheck blocked؛ malicious ID/key/confirm label؛ stale confirm همان proposal ID و expired confirm بدون request؛ concurrent confirm/refresh. بدون management op/persistence جدید | R15-D2 (پس از E) | fixture ۱۱۷ rule در ۶ صفحه بدون تکرار؛ accept route/unroute؛ reject/recheck/clear؛ label مخرب؛ D21 scan (بدون file-write در trayui؛ canary destination/URL/provider در notification/result/last-action نیست)؛ race و full tests (acceptance ۱۱۷٫۷s) سبز. **آزمون‌نشده:** KDE برای این ردیف؛ `proposals clear` retention ۳۰روزه همان semantics موجود است |
| R15-G1 | **desktop/diagnostics/data/settings — انجام شد (۲۰۲۶-۱۱-۲۶)** | audit چهار gap کاربرمحور را رفع کرد: `Desktop Refresh status` در محیط unsupported غیرفعال شد (failed read همچنان recovery دارد)؛ نتیجهٔ `desktop.restore` برای no-op/user-modified صریح شد («nothing to restore» / «N user-modified settings left unchanged»)؛ `notice` (changed/unverifiable ownership) به‌صورت یک ردیف disabled نمایش داده می‌شود؛ `conflict=service` به‌جای کلمهٔ خام، تعارض unit مدیریت‌شده را توضیح می‌دهد. desktop set/restore با confirmation و single request؛ stopped/listenerless/unsupported/read-failure؛ doctor/warnings/env/log path؛ backup؛ custom data-dir/config path؛ autostart conflict/foreign/error/no-manager؛ D21 outcome scan و static no-fs-import | R15-D2/E/F | fake desktop/autostart؛ set/restore confirmation؛ custom data-dir؛ D21؛ race؛ trayui/app/full tests سبز (acceptance ۱۱۷٫۹s). **آزمون‌نشده:** desktop/autostart واقعی (KDE/live)؛ ردیف notice افزودنی است و در درخت قرارداد صریح نیامده ولی از الگوی reason-row پیروی می‌کند |
| R15-G2 | **Terminal menu و Quit — انجام شد (۲۰۲۶-۱۱-۲۶)** | Terminal menu که قبلاً فقط «requested» بود، با boundary `trayui.Terminal` و `internal/app/tray_terminal.go` واقعی شد: `konsole -e`/`gnome-terminal --`/`xterm -e` با argv صریح و `<exe> [--data-dir <abs>] menu`، `Setsid`، بدون shell/$TERMINAL/user text؛ terminal گم‌شده `ErrNoTerminal` با دستور دستی sanitized و بدون request؛ fdهای سوپروایزر close-on-exec. Quit سطح کامل audit شد: applied/unknown warning و restore/keep صریح، شکست restore بدون quit، keep بدون restore، job confirmation و Last action نهایی | R15-G1 | fake terminal در PATH (argv دقیق، failure، missing، hostile `$TERMINAL`، descriptor sealing)؛ quit not-applied/applied/unknown/restore-success/restore-failure/keep/job؛ action-surface invariant در loading/ready/applied/stopped/unavailable/pending-job؛ D21 canary؛ race/full tests (acceptance ۱۱۷٫۱s) و static چهار معماری سبز. **ریسک:** بدون KDE/live؛ دستور دستی space-joined برای مسیرهای دارای فاصله مبهم است؛ restore-and-quit هنگام job دیگر disabled می‌ماند. **بازبینی سطح کامل پس از G2:** Ready with findings؛ پنج یافته (پیام restore در Quit، دستور دستی بلند، identity pending، Loading، متن‌ها) رفع و با تأیید متمرکز بسته شدند |
| R15-H | **acceptance/docs/review/release gate — انجام شد (۲۰۲۶-۱۱-۲۶)** | acceptance روی `22cb97d` + H changes: gofmt/vet/build، `go test ./...` (۱۳۴s)، `-race` trayui/app/control (۱۰۹s)، build استاتیک چهار معماری، `check-artifact.sh` و `check-package.sh` در `DIST` ایزوله با `REQUIRE_SINGBOX=1` سبز. A16 روی data-dir ایزوله/Plasma/X11: status/radio، stop+confirm، restart تا ready، resume، unavailable/recovery، rules/pool pagination و rule-remove، ESC/۸۰rune، canary proposal+Reject، desktop read-only، doctor/log/env، backup ایزوله، fake-konsole Terminal argv، plain Quit و ۱۲ notification بدون مقصد/URL/credential. **نقص واقعی:** `-race` اول در ۳/۲۰۰ اجرا یک ترتیب label/click-target را نشان داد؛ `internal/trayui/backend.go` اکنون targetها را پیش از Apply منتشر و در failure پاک می‌کند، با regression deterministic؛ rerunها سبز. D21 canary فقط در proposal زنده دیده شد و در data/config/state/backup/XDG/log/notification نبود؛ diff scan بدون secret/private path. README/deploy/docs/contracts/architecture به‌روز؛ شاهد: `spike/tray/evidence/r15h-acceptance-2026-11-26.md` و `r15h-2026-11-26/`. بازبینی نهایی مستقل **Ready with findings** (شاهد گم‌شده copy شد، claimهای غیرآرشیوی شفاف شدند) | R15-B0–G2 | checks بالا؛ KDE gated؛ D21 scan با `dbus-monitor`؛ no-secret scan؛ push با runهای سبز CI `45795386223` (fe155c4) و `45795547961` (71b3c05)؛ انتشار `v1.1.0` با مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶. **آزمون‌نشده:** Wayland/GNOME، اسکرین‌شات/بصری، desktop set/restore واقعی، autostart، proposal accept/recheck/clear، pool remove/test، non-amd64 runtime و service install |

**ترتیب و دروازه‌ها.** R15-0 → R15-A (دروازهٔ فنی) → R15-B0 → R15-B → R15-C →
R15-D1 → R15-D2 → R15-E → R15-F → R15-G1 → R15-G2 → R15-H. R15-A باید
مشخص کند تغییرات زنده در همان منوی باز دیده می‌شوند یا فقط در `GetLayout`
بعدی؛ اگر فقط دومی، refresh روی بازشدن دوباره fallback پذیرفته است و actionها
عوض نمی‌شوند. اگر R15-A یک قابلیت لازم را رد کرد،
قبل از B با کاربر تصمیم بگیر؛ fallback بی‌صدا یا حذف یک action بدون ثبت تصمیم
ممنوع است. E و F فقط وقتی می‌توانند موازی شوند که D2 رابط‌های مشترک را freeze
کرده و مالکیت فایل‌ها جدا باشد؛ پیش‌فرض، ترتیب است. بازبینی مستقل پس از C
(controller + restart) و پس از G2 (کل سطح action) و verdict نهایی در H انجام
می‌شود؛ هر دور بعدی فقط یافته‌های باز و اثر رفع‌ها را بررسی می‌کند.

**اجرا با orchestrator.** هر session با `AGENTS.md`، همین بخش، D28/A16 و
`contracts.md §۷.۳/§۷.۵` شروع می‌شود. orchestrator وضعیت `git status`/HEAD و
آخرین checkها را با رکورد مقایسه می‌کند، یک task رفع‌مانع را انتخاب می‌کند و به
worker یک brief خودکفا می‌دهد: هدف، مرز، تصمیم‌های بسته، فایل‌های مالکیت،
checkهای مورد انتظار و ممنوعیت تغییرات نامرتبط. worker پس از هر تغییر تست‌های
مربوط را اجرا می‌کند؛ orchestrator نتیجه را می‌سنجد، ردیف R15 را با شاهد واقعی
به‌روز می‌کند و تغییر منسجم را commit می‌کند. push پس از batch تأییدشده طبق
`AGENTS.md` است؛ tag/release یک batch واجد شرایط طبق همان سیاست (مجوز ایستادهٔ
۲۰۲۶-۱۱-۲۶) مجاز است. اگر worker به
تصمیم کاربر رسید، سؤال را به کاربر می‌رساند و gate را ضعیف نمی‌کند. هیچ worker
نباید هم‌زمان با دیگری روی فایل‌های مشترک منو/supervisor کار کند.

**پذیرش (A16).** R15-B0..G2 باید هر ردیف A16 را پوشش دهند: نگاشت کامل actionها،
اجرای تک‌کلیکی (D33)، صفحه‌بندی، حالت‌های unavailable/stopped، sanitize، عدم
مقصد/URL در log/notification، Quit/restore و restart. A10/A15 و رفتار v1
باید رگرسیون‌نشده بمانند؛ D21 با یک مقصد یکتا در proposal و سپس grep
log/state/config/backup بررسی می‌شود. ادعای «menu روی KDE کار می‌کند» فقط با
شاهد D-Bus/بصری ثبت‌شده معتبر است. KDE gated برای منو و actionهای
غیرمیزبانی است؛ `desktop proxy set/restore` واقعی فقط با مجوز جدا و در محیط
ایزوله اجرا می‌شود و در آزمون پیش‌فرض نیست.

**ریسک‌ها و مجوز.** (۱) رفتار host در update زنده/زیرمنو ممکن است با source
فرق کند؛ R15-A آن را می‌بندد. (۲) restart supervisor مسیر lifecycle حساس است؛
تست/بازبینی مستقل لازم دارد. (۳) حالت stopped و بازگشت آن نیازمند state machine
صریح در tray است. (۴) notification rate limit در Plasma دیده شده؛ notification
ها باید coalesce شوند. (۵) ترمینال ممکن است نصب نباشد؛ fallback دستور دستی
لازم است. (۶) autostart محلی wiring از `cmd` می‌خواهد؛ نباید به سرویس/state
دوم تبدیل شود. (۷) GNOME/سایر DEها همچنان آزمون‌نشده‌اند. (۸) `pool test`
فقط ۲۰ exit و بدون progress است؛ UI نباید بیشتر ادعا کند. (۹) jobها با
restart/unavailable قطع می‌شوند و پیام «interrupted» لازم دارند. (۱۰) i18n
خارج از دامنه است. **مجاز:** کد/تست/build محلی و commit مستندات. **نیازمند
مجوز جدا:** اجرای tray روی KDE واقعی با data-dir ایزوله (می‌تواند یک آیتم tray
و listener موقت بسازد؛ هیچ تنظیم دسکتاپ تغییر نکند)، تغییر واقعی پروکسی دسکتاپ،
و نصب/فعال‌سازی autostart/service. tag/release یک batch واجد شرایط طبق سیاست
`AGENTS.md` مجاز است.

**قدم بعد.** R15-0 تا R15-H بسته شدند؛ شاهد منو در
`spike/tray/MENU-FINDINGS.md`، `status.resume_requires_restart`، controller/model
`internal/trayui`، binder/runner، اتصال واقعی deedles و رکورد پذیرش
`spike/tray/evidence/r15h-acceptance-2026-11-26.md` ثبت شده‌اند. بازبینی‌های
مستقل B0/B/C، D2 و سطح کامل action انجام و یافته‌هایشان رفع شدند؛ بازبینی نهایی
H نیز **Ready with findings** بود و شاهد گم‌شده/claimهای غیرآرشیوی اصلاح شدند.
انتشار `v1.1.0` نیز انجام شد (تگ `7abe9704` روی `532c169`، `Release`
`45800238447`، Release id `459257636`)؛ هیچ کار باز R15 نمانده است. موارد
آزمون‌نشده (Wayland/GNOME، اسکرین‌شات، desktop set/restore، autostart، proposal
accept/recheck/clear، pool remove/test، runtime غیر-amd64 و service install)
فقط با مجوز/محیط جدا انجام می‌شوند و کار باز R15 نیستند.

### R14 — ساخت و انتشار ریلیز در GitHub Actions (تعریف ۲۰۲۶-۱۱-۲۴؛ انجام و بسته ۲۰۲۶-۱۱-۲۵)

**وضعیت واحد (a) — انجام شد (۲۰۲۶-۱۱-۲۴):** `.github/workflows/release.yml` و
`scripts/release-assets.sh` نوشته و روی branch `release-dryrun` اجرا شدند.
dry-run سبز `45397329232` (commit `57e162c`) و dry-run نهایی دور اول `45400769014`
(commit `2cdf05f`) هر ۱۷ دارایی را ساختند/تأیید کردند، publish skip شد و
releases API هیچ Release عمومی تازه‌ای نداشت (listing بدون احراز هویت draftها را
نشان نمی‌دهد). شکست کنترل‌شده `45399453678`
(commit `37208c8`؛ خرابی موقت یک tarball پیش از `check-package.sh`) job را fail
کرد و jobهای RPM/assemble/publish skip شدند؛ سپس injection حذف شد. پس از دور
اصلاح، dry-run سبز `45422318159` روی commit `952276e` (اصلاح guard/cleanup) هر
چهار job ساخت/تأیید را گذراند (SHA256SUMS یکسان در دو اجرا، `sha256sum -c`، چهار
RPM بازرسی‌شده و مجموعهٔ دقیق ۱۷ دارایی) و publish skip شد. سپس commit `2c8fa1c`
mode فایل `scripts/release-verify-upload.sh` را از `100644` به `100755` رساند
(blob بدون تغییر، runهای سبز Release `45427473470` و CI `45427473102`) و commit
`02e3226` پیام شکست همان script را برای نام‌بردن دارایی گم‌شده/اضافی اصلاح کرد؛
dry-run سبز نهایی `45463989732` روی `02e3226` دوباره هر چهار job ساخت/تأیید را
گذراند (CI `45463989826` سبز)، publish skip شد و releases/tags API بدون تغییر
ماند (۵ Release عمومی و ۵ تگ). blob نهایی workflow در همهٔ این runها
`e723d83a83a9e86bf3c5c0d3e1ae7abf5fffd2c3` است و commitهای بعدی فقط مستندات را
تغییر می‌دهند، نه workflow یا script. **بازبینی و تحویل (۲۰۲۶-۱۱-۲۴):** دور اول
**Not ready** بود چون پاک‌سازی `if: failure()` می‌توانست در اجرای دوباره، Release
عمومی موجود را حذف کند؛ رفع در `952276e` و دور دوم **Ready with findings** شد و
دو یافتهٔ جزئی (استناد کهنهٔ مستندات و نام‌بردن دارایی در پیام شکست) در
`02e3226`/`e85b9b7` رفع و با تأیید کوتاه بسته شدند. branch `release-dryrun` با
fast-forward به `main` (`0183e3f`) رسید و به هر دو remote push شد؛ تگ‌ها و
ریلیزها دست‌نخورده‌اند. تنها قدم باقی‌مانده (c) اولین تگ/انتشار واقعی با مجوز
صریح است. `RELEASE_BUILD=1` فقط
برای بسته‌های CI متن `PACKAGE-NOTES` و هدر spec را عوض می‌کند و
`check-package.sh` در همین حالت ادعای «local build» را رد می‌کند؛ رفتار محلی
بدون این متغیر دست‌نخورده و آزموده شد. **دور اصلاح بازبینی:** guard انتشار
اصلاح شد؛ `scripts/release-guard.sh` وجود Release عمومی یا draft از پیش موجود را
با پیام قابل‌اقدام رد می‌کند و چیزی را حذف نمی‌کند، و پاکسازی فقط draftی را حذف
می‌کند که output مرحلهٔ ساختِ همان run (`created=true`) آن را مجاز کرده و
بلافاصله پیش از حذف دوباره `.draft == true` خوانده شده باشد. بررسی آپلود با
`scripts/release-verify-upload.sh` به‌جای یک خواندن، digest/size را با polling
محدود می‌سنجد و publish تا کامل‌شدن آن اجرا نمی‌شود. RPMهای باینری با rpm
بدون‌pin رانر ساخته می‌شوند؛ متن `PACKAGE-NOTES`/README همین را می‌گوید و
`RELEASE_BUILD=1` فقط همراه `GITHUB_ACTIONS=true` پذیرفته می‌شود. **در آن زمان
آزمون‌نشده بود:** job انتشار (draft، ۱۷ آپلود، مقایسهٔ digest و publish) هرگز
اجرا نشده بود و اولین run آن همان اولین تگ واقعی با مجوز جداست؛ gateهای
tag/on-main/CI-green در dry-run اجرا نمی‌شوند.
guard/cleanup و polling digest فقط با `curl`/`gh` stubشده در یک dir موقت آزموده
شدند (۳۱ check، شامل Release عمومی موجود، draft از پیش موجود، خطای API، حذف
فقط draft همان run و digest ناقص)؛ رفتار واقعی API گیت‌هاب آزموده نشده است.
تلاش سوم (پایین) تا ساخت draft و آپلود ۱۷ دارایی رسید، ولی verify/publish هنوز
pass نشده‌اند. جزئیات و شواهد در `docs/release-readiness.md` («CI release pipeline»).

**تلاش سوم و رفع دو نقص (۲۰۲۶-۱۱-۲۵):** commit `4121481` push شد و CI آن سبز
بود؛ تگ `v1.0.1` (شیء `cce34dcb`) روی آن بازسازی شد. اجرای `Release`
`45510002182` تا job انتشار `138857993885` رسید: draft ساخته و ۱۷ دارایی آپلود
شد، ولی step تأیید آپلود شکست خورد؛ چیزی منتشر نشد. علت اول: GitHub برای draft
در `GET /releases/tags/{tag}` مقدار 404 می‌دهد، بنابراین بررسی از اولین درخواست
شکست خورد (نه به‌خاطر دارایی گم‌شده) و cleanup هم با همان lookup 404 دید و draft
(id `457460945`) را باقی گذاشت. علت دوم: step یادداشت‌ها
`git tag -l --format='%(contents)'` را روی ref lightweight همان checkout اجرا
می‌کرد و پیام commit را می‌خواند؛ body همان draft پیام commit بود، نه پیام تگ
annotated. **رفع:** create، id عددی draft را از listing احرازشده (شامل draftها،
صفحه‌بندی‌شده) با retry کوتاهِ محدود می‌گیرد و فقط بعد از آن `created=true`
می‌دهد؛ verify با
`GET /releases/{id}` و الزام tag/draft/۱۷ دارایی/digest و retry محدود 404/5xx
کار می‌کند؛ `check` همهٔ صفحه‌های listing را می‌خواند و هر Release با همان tag
(draft یا عمومی) را با id و وضعیت رد می‌کند و خطای API را fail-closed می‌بندد؛
`delete-draft` فقط با id و پس از تأیید دوبارهٔ draft و tag حذف می‌کند؛ step
یادداشت‌ها تگ واقعی را force-fetch می‌کند، نوع `tag` را الزام می‌کند و
`%(contents)` را از همان شیء می‌خواند. آپلود (`gh release upload`) و publish
(`gh release edit`) همچنان با نام tag کار می‌کنند و draft را خود gh پیدا می‌کند؛
فقط create/verify/cleanup با id عددی کار می‌کنند. trigger/permission/gate تغییر نکرد.
**آزمون:** ۳۱/۳۱ در `/tmp/opencode/rl-draft-id` با `curl`/`gh` stub و یک remote
محلی (شامل بازتولید شکست قدیمی و نقص پیام commit)؛ `sh -n`/`bash -n` و YAML pass.
**باقی (اکنون بسته):** draft `457460945` با مجوز صریح کاربر حذف شد و listing
احرازشده نبود هیچ Release یا draftی برای `v1.0.1` را تأیید کرد؛ سپس تگ روی commit
جدید CI-سبز بازسازی شد.

**نتیجهٔ نهایی (۲۰۲۶-۱۱-۲۵):** تگ annotated `v1.0.1` (شیء `4462cc86`) روی
`d14da10` ساخته و به هر دو remote push شد؛ `CI` `45517940277` روی همان commit سبز
بود. `Release` `45521099138` (job انتشار `138895476159`) منتشر شد و Release عمومی
`v1.0.1` (id `457516096`) با ۱۷ دارایی، نام‌های نسخه‌درست، digests منطبق با
`SHA256SUMS` و body برابر پیام تگ تأیید شد. R14 بسته است.

تصمیم D27: از این پس ریلیز در CI ساخته و منتشر می‌شود و هیچ دارایی‌ای از ماشین
محلی آپلود نمی‌شود. trigger انتخاب‌شده **push تگ annotated `v*`** است و همان
push مجوز انتشار خودکار است؛ توقف برای تأیید دستی در جریان عادی وجود ندارد
(draft فقط برای اتمیک‌بودن آپلود است و همان workflow آن را عمومی می‌کند).

**نتیجهٔ قابل مشاهده:** push یک تگ نسخه، یک GitHub Release عمومی با همان ۱۷
دارایی (چهار tarball، چهار `.deb`، چهار spec، چهار RPM باینری و `SHA256SUMS`)
می‌سازد؛ هیچ مرحله‌ای روی ماشین کاربر اجرا نمی‌شود. ریلیزهای `v0.1.0` تا
`v1.0.0` و دارایی‌هایشان دست‌نخورده می‌مانند و `v1.0.1` اولین ریلیزی است که از
همین مسیر منتشر شده است. Forgejo فقط ref/tag را mirror
می‌کند و دارایی Release ندارد.

**دامنه:**
- workflow جدید `.github/workflows/release.yml` (نام پیشنهادی) با
  `on: push: tags: ['v*']` و `permissions: contents: write` فقط برای job
  انتشار؛ checkout با تاریخچهٔ کامل برای خواندن پیام تگ annotated.
- بازاستفاده از `scripts/build.sh`، `scripts/package.sh`،
  `scripts/check-artifact.sh` و `scripts/check-package.sh` با `VERSION` برابر
  نام تگ، `COMMIT` برابر commit تگ، `CGO_ENABLED=0` و
  `SOURCE_DATE_EPOCH=1700000000`.
- دانلود آرشیوهای رسمی pin‌شدهٔ sing-box v1.14.4 برای amd64/arm64، تأیید
  SHA-256 با مقادیر داخل `scripts/package.sh` و استخراج در `dist/singbox`؛
  `REQUIRE_SINGBOX=1` تا release بدون sidecar منتشر نشود.
- ساخت چهار RPM باینری در CI (همان روش job `rpm-packages` یا container
  `ubuntu:26.04`)، بازرسی متادیتا/payload و افزودن آن‌ها به دارایی‌ها؛
  `SHA256SUMS` نهایی باید هر ۱۶ فایل را پوشش دهد.
- publish اتمیک: ابتدا draft Release ساخته شود، هر ۱۷ دارایی آپلود و
  نام/اندازه/digest آن‌ها از API تأیید شود، سپس همان workflow draft را عمومی
  کند؛ اگر هر مرحله شکست بخورد Release عمومی ناقص باقی نمی‌ماند.
- یادداشت انتشار از پیام تگ annotated خوانده شود؛ release note خالی مجاز
  نیست. مستندات `README.md` و `packaging/README.md` دربارهٔ مسیر release،
  sidecar و PACKAGE-NOTES در همان تغییر به‌روز شوند؛ PACKAGE-NOTES بسته‌های
  CI نباید بگوید «local build, not published».

**خارج از دامنه:** بازسازی/جابه‌جایی ریلیزهای گذشته؛ انتشار دارایی روی Forgejo؛
امضای GPG، مخزن بسته، Windows و آزمون runtime معماری‌های غیر amd64؛ تغییر
رفتار محصول.

**پیش‌نیازها و ریسک‌ها:**
- تگ باید annotated و روی `main` باشد و full CI روی همان commit سبز باشد
  (اجرای دوبارهٔ همان jobها در release workflow یا خواندن نتیجهٔ CI همان SHA)؛
  هیچ releaseای از commit ناموفق ساخته نمی‌شود.
- «انتشار خودکار با push تگ» یعنی یک تگ اشتباه می‌تواند عمومی شود؛ محافظ‌ها
  الگوی `v*`، الزام annotated tag، بررسی `main`، اجرای کامل gate و publish
  فقط پس از تأیید دارایی‌هاست. اصلاح/حذف Release اشتباه یک عملیات دستی جدا و
  نیازمند مجوز است.
- `GITHUB_TOKEN` تنها credential است؛ هیچ secret، مسیر شخصی یا ابزار محلی
  وارد workflow نمی‌شود.
- برای آزمون بدون انتشار، یک حالت `workflow_dispatch` با `publish=false`
  (یا اجرای همان jobها روی branch) پیش‌بینی شود که کل ساخت و بازرسی را اجرا
  می‌کند و Release نمی‌سازد؛ اولین انتشار واقعی همچنان مجوز صریح کاربر
  می‌خواهد.

**معیار پذیرش:**
- YAML و shellها parse شوند؛ dry-run کامل روی branch، هر ۱۷ دارایی را بسازد،
  `check-artifact.sh` و `check-package.sh` pass شوند، دو اجرای packaging همان
  `SHA256SUMS` را بدهد و `sha256sum -c` سبز باشد، بدون ایجاد Release.
- یک شکست کنترل‌شده در dry-run (مثلاً checker) ثابت کند Release عمومی ساخته
  نمی‌شود.
- اولین push تگ واقعی (با مجوز جدا) Release عمومی با ۱۷ دارایی بسازد؛ API
  نام/اندازه/digest هر دارایی را برابر artifact CI نشان دهد، تگ به commit
  موردنظر اشاره کند و هیچ دارایی اضافه/ناقص نباشد.
- شاهد ثبت‌شده در `docs/release-readiness.md` و همین بخش: run id، commit،
  checksumها و نتیجهٔ verify.

### R13 — مدل اجرای app/tray و سرویس اختیاری (شروع ۲۰۲۶-۱۱-۲۳)

**وضعیت:** تصمیم D26 ثبت شد و مستندات طراحی (`requirements.md`، `architecture.md`،
`contracts.md`، `research.md`) به‌روز شدند. در آن مرحله هیچ کد، بسته، unit،
autostart یا تنظیم میزبان تغییر نکرده بود؛ R13-A/B بعداً کد افزودند. HEAD پیش از
commit مستندات: `de70f20`؛ commit D26:
`5dbc070`؛ commit اصلاحات دور اول: `973d5a8`؛ دور دوم `76dd6d6`؛ دور سوم
`a7fa3b6`؛ دور چهارم `b623567`؛ دور پنجم `f9bcd45`؛ دور ششم `5a28874`؛ دور هفتم
`53ebf68`؛ دور هشتم `eddcc4e`؛ دور نهم `58c4430`؛ دور دهم `2d5db69`؛ دور یازدهم
`7407a6d`؛ دور دوازدهم `ee28f23`. بازبینی‌های دور اول تا یازدهم **Not ready**
بودند
(current-state unit، singleton/app marker، tray lifetime، coexistence، migration،
ownership، startup-in-progress، readiness/rollback، managed-path symlink،
adoption، دادهٔ run، lock legacy migration، attribution marker، readiness
listener، rollback branch، exit `1/9`، teardown timeout، legacy lock set، marker
false-0 و in-place write، XDG base pinning، rollback stop-flag، exit-1 restart
race، repair re-flock، newline framing، inactive rollback branch، grandchild
teardown، legacy symlink dedupe، unit path shell/manager، PID/PGID reuse، ready
زودهنگام در startup-phase repair، pidfd open/identity order، child-death wait،
ready کهنه پس از engine death/Quit/tray-loss، deleted-marker stopping،
stopping-write failure، startup pidfd failure/ESRCH، انتشار R-21 به autostart/
docs، استثنای SIGKILL خام در خطای pidfd supervisor، ترتیب آزادکردن lock در
پنجرهٔ fail-closed، پوشش second-run stopping و still-absolute «تا خروج» در
متن مالکیت). اصلاحات دور دوازدهم طول عمر lock را به عملیات عادی محدود می‌کند،
ترتیب آزادسازی fail-closed را در همهٔ متن‌ها یکسان می‌کند و شروع مجاز پس از
آزادشدن `app.lock` را به تست R13-B اضافه می‌کند (commit `ee28f23`). بازبینی
متمرکز دوازدهم **Ready** بود: هیچ یافتهٔ باز مادی در §۷.۵، architecture §۷ یا
ردیف‌های R13 نماند؛ verdict فقط متن قرارداد/معماری/پلن را پوشش می‌دهد، نه اجرای
R13.

**R13-A انجام شد (۲۰۲۶-۱۱-۲۳):** `deedles.dev/tray v0.2.0`
(`acf85aba49de5147897736198745658a5ed8d157`، MIT) برای R13-B انتخاب و pin شد؛
`gogpu/systray v0.3.0` گزینهٔ جایگزین مستند است (registration ناموفق را فقط warn
می‌کند، `Id` را نادیده می‌گیرد و `Remove()` دوم panic می‌کند). شواهد: `spike/tray/`
(`FINDINGS.md`، `evidence/`، prototypeها؛ commit `77a5d22`) و snapshot تاریخ‌دار در
`research.md`. build استاتیک `CGO_ENABLED=0` برای چهار معماری، اجرای واقعی Plasma
6.6.7 (registration، icon ۲۲×۲۲، dbusmenu، menu event، notification)، تشخیص
no-watcher (exit 3) و watcher-without-host (exit 5)، و prototype pidfd برای
parent-death (child در ۱۴–۱۹ms؛ حالت arm-late ۴۵۳ms) گذشتند. اپ باید probe
watcher/host و notification را خودش داشته باشد (deedles notifications ندارد) و
`New()` را در حلقهٔ retry نکند (نشت fd). **آزمون‌نشده:** تأیید بصری آیکن/منو، GNOME
بدون extension/SSH واقعی، runtime `riscv64`/`ppc64le`، `ENOSYS`/`EPERM` pidfd، و
زنده‌ماندن پس از restart واقعی watcher.

**R13-B انجام شد (۲۰۲۶-۱۱-۲۳):** در سه commit: `332fa97` (فاز ۱: `run --headless`،
InstanceDir canonical، lockهای legacy پنجرهٔ migration، و `status.ready`/
`listeners_open`)، `ab78768` (فاز ۲: launcher detached/supervisor،
`app.lock`/`app.owner`/marker، tray با `deedles.dev/tray`، pidfd، readiness/exit،
منوی دو حالت) و `3a141a2` (رفع بازبینی: کانال کنترل per-generation tray، context
لغوپذیر، log واحد، ترتیب engine-lock/tray، سخت‌سازی استثنای engine، و تست‌های
منفی R13-B). بازبینی مستقل اول **Not ready** داد (نقص tray generation + تست‌های
غایب + متن‌های کهنه)؛ پس از اصلاح، بازبینی متمرکز **Ready** بود. checks:
`gofmt`/`go vet`/`go build` سبز، `go test -count=1 ./...` همهٔ پکیج‌ها سبز
(acceptance ~۱۱۸s)، `go test -race -count=1 ./internal/app` سبز،
`go mod verify` سبز و `scripts/check-artifact.sh` PASS. **آزمون‌نشده:** tray
واقعی KDE/DBus (تست‌ها fake؛ شاهد library در R13-A)، بستن ترمینال واقعی،
`ENOSYS`/`EPERM` pidfd روی kernel واقعی، runtime غیر-amd64، و failure-injection
مستقیم مسیر repair سه‌شکست.

**R13-C انجام شد (۲۰۲۶-۱۱-۲۳):** `autostart enable|disable|status` و helper
`internal/systemd` در `c113dde` پیاده شد و در `bd16367` پس از بازبینی اصلاح شد
(احراز/Hello اتصال private no-autolaunch، probe دارای deadline در
supervisor/autostart/doctor، حذف نشت goroutine، رد `--data-dir` با exit 2
به‌عنوان default-instance-only، exit 6 برای مسیر ناامن در status، و عدم chmod
دایرکتوری موجود). بازبینی مستقل اول **Not ready** (hang واقعی `ProbeTray`) و پس
از اصلاح **Ready** بود. checks: `gofmt`/`go vet`/`go build`، full tests،
`scripts/check-artifact.sh`، و تست گیت‌شدهٔ واقعی KDE با XDG موقت **PASS** (real
`~/.config/autostart` و سرویس میزبان دست‌نخورده). **آزمون‌نشده:** تست مالکیت
root (skip چون non-root)، رفتار `disable`/`status` علیه user manager واقعی، و
`umask` غیرعادی.

**R13-D انجام شد (۲۰۲۶-۱۱-۲۴):** `service install|uninstall|status` و helper
`internal/service` در `ea18f31` پیاده شد: unit دقیق §۷.۵ در base همان user
manager، pin کردن baseهای XDG یا `--data-dir`، quoting systemd،
idempotent/force/adoption، تعارض autostart/engine، readiness واقعی
(`status.ready`/`listeners_open`)، نگاشت exitهای child، snapshot/rollback با
precedence، linger hint بدون sudo، refuse کاربر دیگر، و uninstall
ownership-first. بازبینی مستقل یافته‌های مادی (از جمله هویت argv دقیق و تست
prefix-collision) داد که رفع و **Ready** شد. checks: `gofmt`/`go vet`/`go
build` (همراه `CGO_ENABLED=0`)، full tests (acceptance ~۱۱۹s)، `-race` روی
service/cmd، `scripts/check-artifact.sh`، و `systemd-analyze verify` روی unit
موقت. **آزمون‌نشده:** نصب/stop/restart/rollback/linger واقعی user manager
(سرویس زندهٔ میزبان دست‌نخورده)، branchهای PID/starttime فقط unit-tested، و
گیت‌شدهٔ status واقعی پیش‌فرض skip است.

**R13-E انجام شد (۲۰۲۶-۱۱-۲۴):** در `e6d0100`، unit از tarball/`.deb`/RPM/CI/
checker حذف شد و فایل منبع `deploy/systemd/routelatch.service` هم حذف شد؛
`README`، `packaging/README` (INSTALL)، `deploy/README` (SERVICE)،
`CONTRIBUTING`، `internal/acceptance/README` و `docs/README` مدل اجرای D26
(app/tray، `--headless`، autostart پیش‌فرض‌محور، `service install`، pidfd/
seccomp و migration از unit قدیمی) را توصیف می‌کنند. تست lifecycle قدیمی
systemd بازنشسته شد، corrupt-state به `run --headless` آفلاین تبدیل شد، و یک
تست migration برای unit تاریخی R12 از مسیر `service install --force` اضافه
شد. checks: full tests با **۲۷۴ PASS / ۰ FAIL / ۱۵ NOTE** (~۱۲۰s)، build
چهارمعماری و `package.sh`/`check-package.sh` در `DIST` ایزوله،
`check-artifact.sh`، `sh -n`، YAML parse، و grep بدون `deploy/systemd` در
مستندات عمومی. **آزمون‌نشده:** `service install`/uninstall/rollback/linger
و autostart واقعی در login (فقط fake-manager و status خواندنی)؛ سلول
default+data-dir به‌خاطر engine زندهٔ R12 در host NOTE می‌شود؛
`docs/release-readiness.md` snapshot تاریخی می‌ماند.

**R13-F انجام شد (۲۰۲۶-۱۱-۲۴):** بازبینی مستقل کل `9f678bb..1ae5f6a`
**Ready with findings** داد؛ دو یافتهٔ کد (نگاشت خطای tray، بازسازی marker
بدون probe) و ناسازگاری مستندات رفع شد و بازبینی متمرکز **Ready** شد. checks:
full tests **۲۷۴ PASS / ۰ FAIL / ۱۵ NOTE** (~۱۲۰s)، `gofmt`/`go vet`/
`go build` و build استاتیک، `-race` روی app/service/cmd، package چهارمعماری و
`check-package.sh`/`check-artifact.sh`، smoke واقعی KDE app/tray (readiness،
tray registration، SIGHUP/بستن pty، SIGTERM/SIGKILL بدون orphan)، و
گیت‌شدهٔ autostart واقعی PASS؛ tarball/deb/spec بدون unit/autostart/postinst.
**آزمون‌نشده (نیازمند مجوز/محیط):** نصب/rollback/linger واقعی user manager و
upgrade unit قدیمی `/usr/lib`، کلیک Quit در tray، GNOME/SSH واقعی، pidfd
`ENOSYS`/`EPERM`، runtime غیر-amd64، و سلول default+data-dir (NOTE به‌خاطر
engine زندهٔ R12). **انتشار:** در واحد جدا با مجوز کاربر انجام شد (پایین).

**انتشار v1.0.0 انجام شد (۲۰۲۶-۱۱-۲۴):** تگ annotated `v1.0.0` (شیء
`e6515c47d47f28510b942d7e2fc7e662bc82cc3c`) روی `782e243` ساخته و به هر دو
remote push شد. GitHub Release عمومی id `456148592` است:
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.0.0>. **۱۷ دارایی**
(چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM و `SHA256SUMS`؛ SHA-256 برابر
`5b6964a1…aed7`) از `git archive 782e243` با `VERSION=v1.0.0`،
`COMMIT=782e243` و `SOURCE_DATE_EPOCH=1700000000` ساخته شدند؛
`check-artifact`/`check-package` pass، packaging دوم بایتیکسان، RPMها در
container یک‌بارمصرف rpm 6.0.1 ساخته/بازرسی و payload x86_64 اجرا شد؛ CI سبز
`45293072576` روی `782e243` دروازه بود. جزئیات و digestها در
`docs/release-readiness.md`. **آزمون‌نشده:** نصب/rollback/linger واقعی service،
upgrade unit قدیمی `/usr/lib`، کلیک Quit، GNOME/SSH، pidfd
`ENOSYS`/`EPERM`، runtime غیر-amd64 و default+data-dir.

**هدف و معیار:** A13/A15 — `run --headless` به‌عنوان engine foreground پایدار بماند؛
`run` پیش‌فرض app/tray باشد، بعد از readiness برگردد و با بستن ترمینال متوقف نشود؛
`autostart` و `service install` idempotent باشند؛ بسته هیچ unit/postinst نداشته باشد؛
نبود tray صریح fail شود.

**مرز و ریسک:** این تغییر behavior/نصب/قرارداد عمومی را عوض می‌کند و در صورت انتشار
breaking است (نه patch). تا پایان R13 هیچ release/tag انجام نمی‌شود. اجرای واقعی
tray/autostart/service روی میزبان و نصب/فعال‌سازی سرویس مجوز جدا می‌خواهد.

| ID | task | نتیجه | وابستگی | check اصلی |
| --- | --- | --- | --- | --- |
| R13-A | **spike tray pure-Go** | یک library/implementation برای StatusNotifierItem انتخاب شود که static `CGO_ENABLED=0` بماند و روی KDE آیکن/منو/نوتیفیکیشن کار کند؛ نبود tray روی GNOME بدون extension/SSH قابل تشخیص باشد؛ parent-death/child lifetime قابل پیاده‌سازی باشد | — | build static چهار معماری؛ اجرای واقعی KDE؛ بررسی license/deps/version؛ تشخیص نبود watcher؛ parent-death prototype |
| R13-B | **runtime `run`/`--headless`** | `run --headless` رفتار foreground فعلی را حفظ کند؛ `run` پیش‌فرض launcher detached، readiness، tray supervisor و child engine باشد؛ `InstanceDir` canonical زیر state/data (state.lock/app.lock/app.owner/socket، مستقل از XDG_RUNTIME_DIR)، flock `app.lock` + flock دوم `app.owner` (no-follow، inode پایدار، هرگز unlink، supervisor owner در عملیات عادی؛ در fail-closed ابتدا `app.owner` آزاد و سپس `app.lock` پس از توقف child/tray، CLOEXEC برای child)، marker `starting/ready/stopping` با invalidate قبل از flock، رکورد کامل/`data_dir`، transitionهای readiness و negative socket veto، repair/fail-closed (بدون socket-only already_running)، singleton per data-dir، lockهای legacy **همان data-dir** در پنجرهٔ migration، startup-in-progress → exit `6`، Quit/مرگ supervisor → توقف child، readiness deadline با teardown محدود به supervisor/فرزندان خودی (exit `8` فقط پس از مرگ تأییدشده؛ survivor/identity → `1`؛ pidfd unavailable → `7`)، `status.ready`/`listeners_open` mode-aware، لاگ/نوتیفیکیشن/`--json`، menu دو حالت؛ restart فقط با child جدید | R13-A | CLI tests؛ fake tray/child؛ بستن ترمینال؛ second-run ready/starting/stopping/stale-marker/lock-liveness/never-0-on-stale؛ app-vs-headless **صرف‌نظر از marker**؛ data-dir متفاوت؛ PID reuse/concurrent/corrupt/symlink/foreign marker؛ marker truncate/rewrite/newline/partial-read/repair-reflock-after-unlink/startup-phase-repair/repair-failure/engine-death/Quit/tray-loss stale-ready/deleted-marker-stopping/stopping-write-failure؛ lock delete/recreate؛ XDG_RUNTIME_DIR متفاوت (desktop/SSH)؛ legacy lock فعال/stopped با و بدون runtime و فقط برای همان data-dir؛ دو data-dir هم‌زمان؛ default+data-dir؛ runtime سفارشی مستند؛ stopped mode بدون listener؛ readiness timeout + concurrent-run + pidfd preflight (ENOSYS/EPERM) + supervisor-pidfd-open-failure (SIGKILL direct child, no reused PID) + child-pidfd-failure cleanup + signal-ESRCH/EPERM + child-death-wait/group-identity + fail-closed window (app.lock held + app.owner free → 6؛ پس از آزادشدن app.lock شروع مجاز) + no-orphan؛ port/corrupt/state؛ SIGKILL supervisor/child؛ `check-artifact.sh` |
| R13-C | **autostart** | `autostart enable\|disable\|status` با `$XDG_CONFIG_HOME/autostart`، keyهای کامل `.desktop` و quoting، idempotent، managed/stale/foreign، no-follow/regular/uid برای مسیر، بررسی tray host و pidfd مجاز (R-21)، `tray_available`/`pidfd_available` در status و doctor، منع هم‌زمان با service و `conflict` در status؛ فقط instance پیش‌فرض (رد `--data-dir` با exit 2) | R13-B | temp XDG؛ رد `--data-dir`؛ محتوای فایل؛ re-run no-op؛ stale/foreign/symlink conflict؛ tray-unavailable؛ pidfd-unavailable (ENOSYS/EPERM)؛ service-coexistence/status conflict؛ اجرای واقعی KDE (گیت‌شده) |
| R13-D | **service** | `service install\|uninstall\|status` با systemd user unit، `run --headless`، restart policy (`RestartPreventExitStatus=1 4 6 7 9 10`)، readiness واقعی با `status.ready`/`listeners_open` (listener فقط در mode غیر-stopped، نه فقط active؛ timeout exit `8`)، resolve/pin کردن **baseهای** XDG config/state در unit (Environment یا `--data-dir`) و نوشتن unit در base config همان user manager، linger hint، بدون sudo، `--force` با start/restart/adopt فقط پس از inactive، marker مالکیت، preflight unit خودش با attribution lockهای legacy خودش، snapshot/rollback با precedence (previous-active + MainPID/starttime یکسان، نصب تازه، inactive/adoption، restart/start failure)، exit mapping `1→1` و `4→6`/`6→6`/`7→7`/`9→9`/`10→10` (همه terminal)، quoting ExecStart/Environment، no-follow unit، `uninstall` اول ownership | R13-B | fake systemctl/loginctl/show-environment؛ temp XDG؛ unit content/marker/quoting/pinned base env/unit path (manager vs shell base)؛ second-run no-op؛ differing/foreign/symlink unit؛ force active/inactive/disabled/adoption (enabled-inactive و disabled-inactive)؛ own-service active با legacy locks؛ app/other headless refuse؛ stopped/timeout/readiness-before-bind/port/corrupt/unsupported/child-exit 1/4/6/7/9/10؛ rollback failed-restart-after-stop/active-disabled/fresh/adoption؛ autostart conflict/status؛ foreign uninstall بدون تغییر؛ gated real user manager |
| R13-E | **packaging/docs/migration** | حذف unit از tarball/`.deb`/RPM/CI/checker؛ به‌روزرسانی README، `packaging/README.md` (INSTALL)، `deploy/README.md` (SERVICE)، `CONTRIBUTING.md` و `internal/acceptance/README.md`؛ ثبت مرز pidfd مجاز (R-21) و جایگزین `--headless`/service در READMEها؛ migration از unit قدیمی (tarball و `/usr/lib`) و از lock/socket legacy R12 (default: `<StateDir>` + runtimeهای شناخته‌شده؛ `--data-dir`: فقط همان ریشه) به `InstanceDir` با نگه‌داشتن lockهای legacy برای یک نسخه؛ icon/desktop assets در صورت نیاز؛ rlch حفظ شود | R13-C/R13-D | `scripts/package.sh`/`check-package.sh`؛ بازرسی tarball/deb/spec؛ stale-unit upgrade با نتیجهٔ «unit قدیمی stop/disabled، بدون loop/orphan/direct، مسیر جدید سالم»؛ engine قدیمی active و stopped با/بدون `XDG_RUNTIME_DIR` → exit `4`؛ دو data-dir هم‌زمان و default+data-dir بدون lock سراسری نادرست؛ duplicate path/inode dedupe با Lstat/fstat بدون follow؛ symlink lock رد شود؛ default-old + data-dir-new صریحاً stop؛ `XDG_RUNTIME_DIR` سفارشی مستند و در migration stop صریح؛ desktop/SSH با runtime متفاوت یک lock؛ اسکریپت‌ها/تست‌ها به `run --headless`؛ README/INSTALL/SERVICE شامل pidfd/Linux ≥5.3/seccomp و جایگزین headless؛ CI |
| R13-F | **acceptance/review/release** | A13/A15 و harness؛ بازنشستگی تست‌های systemd-first یا تبدیل آن‌ها به service opt-in؛ بازبینی مستقل؛ تصمیم انتشار جدا | R13-E | `gofmt`/`go vet`/`go build`؛ `go test -count=1 ./...`؛ تست‌های گیت‌شده؛ package checks؛ verdict بازبین |

**ترتیب:** R13-A اول؛ سپس B. پس از B، C و D می‌توانند مستقل/موازی باشند. E بعد از
C/D و F بعد از E. B1 (افزودن `run --headless` و مهاجرت تست‌ها/اسکریپت‌ها) و B2
(تغییر پیش‌فرض به app/tray) در یک batch و بدون release میانی انجام شوند.

**تصمیم‌های قطعی:** user unit + linger برای VPS؛ `autostart enable` وجود دارد؛
`tray`/`gui` فرمان جدا نیستند؛ tray در حالت پیش‌فرض اجباری است و fallback بی‌صدا
ندارد؛ service فرمان opt-in است و بسته unit ندارد؛ نبود tray `unsupported`/`7` +
دلیل `tray_unavailable` است؛ `service install --force` unit را update و enable
می‌کند و اگر قبلاً active بود restart و اگر inactive بود start می‌کند؛ اجرای service
با `SUDO_USER`/`PKEXEC_UID` برای کاربر دیگر refuse می‌شود. invariant سخت
«یک engine در هر data directory» است، نه هر کاربر؛ app-mode flock `app.lock` را
نگه می‌دارد و flock دوم روی `app.owner` (inode پایدار) دارد؛ marker
`starting/ready/stopping` دادهٔ already_running است و فقط وقتی `ready` معتبر است
که flock آن در اختیار supervisor زندهٔ همان app.lock باشد و یک negative socket
check آن را رد نکند؛ transitionهای restart/Quit/tray-loss ابتدا `starting`/
`stopping` می‌نویسند؛ singleton از `app.lock` و readiness از `app.owner` می‌آید،
نه PID؛ startup در حال اجرا exit `6` می‌دهد، نه موفقیت کاذب؛ Quit/مرگ supervisor
child را متوقف می‌کند؛
مسیرهای XDG (`$XDG_CONFIG_HOME` با fallback `~/.config`) مبنا هستند؛ `autostart` و
`service` برای یک کاربر هم‌زمان فعال نمی‌شوند؛ unit/autostart مالک با marker از
غیرمالک جدا می‌شوند. `InstanceDir` canonical از state/data (`<StateDir>/run` یا
`<data-dir>/run`) می‌آید، نه `XDG_RUNTIME_DIR`؛ liveness app با flock روی
`InstanceDir/app.lock` است و supervisor مالک آن است (child با CLOEXEC آن را به
ارث نمی‌برد)، نه PID؛ `app.owner` هم با flock دوم و نوشتن در همان inode است و
در عملیات عادی تا خروج نگه داشته می‌شود؛ در پنجرهٔ fail-closed `app.owner` اول
آزاد و `app.lock` تا توقف child/tray نگه داشته می‌شود، و `app.owner` آزاد
به‌تنهایی هرگز مجوز شروع/`0` نیست. قواعد stale/corrupt/symlink در §۷.۵ آمده‌اند. پنجرهٔ migration R13 فقط lockهای
legacy همان data-dir را probe/نگه می‌دارد (برای `--data-dir` هیچ lock سراسری
runtime نه) تا engine قدیمی دوم (حتی stopped) ممکن نباشد و instanceها مستقل
بمانند. `service install` unit خودش را در preflight مجاز می‌شمارد و lockهای legacy
همان unit را تعارض نمی‌داند، unit/فایل غیرمالک را فقط با `--force` (regular
file/مالکیت و inactive) adopt می‌کند، baseهای XDG config/state را در unit pin
می‌کند و unit را در مسیر user manager می‌نویسد، readiness را از
`status.ready`/`listeners_open` (با stopped معتبر و timeout exit `8`) می‌سنجد،
exitهای `1/4/6/7/9/10` child را terminal map می‌کند، و در هر شکست پس از نوشتن
(شامل start/restart) با snapshot و precedence `MainPID`/starttime محتوا و
enabled/active را restore می‌کند؛ `uninstall` اول ownership/no-follow را می‌سنجد.

**تصمیم‌های باز تا R13-F:** آزمون واقعی user manager/linger روی توزیع‌های
مختلف؛ مرز GUI آینده؛ و تصمیم release/tag جدا. انتخاب/pin library tray و
اجرای R13-B/C/D/E بسته شدند.

**قدم بعدی:** هیچ کار پیاده‌سازی یا انتشار باز v1 نمانده است. آزمون‌های واقعی
user manager/linger، upgrade unit قدیمی، کلیک Quit و پلتفرم‌های غیر-amd64 فقط
با مجوز/محیط جدا انجام می‌شوند.

### وضعیت فعلی

- **R15-A — انجام شد (۲۰۲۶-۱۱-۲۵):** menu spike (`spike/tray/cmd/menu-spike`) روی
  Plasma 6.6.7/X11 و bus ایزوله آزموده شد؛ زیرمنو/separator، radio/checkmark،
  visible/enabled، add/remove/relabel **در منوی باز**، صفحهٔ ۲۰آیتمی از ۱۷۶ و
  label بلند/Unicode کار می‌کنند؛ eventها/زمان‌ها و محدودیت host ثبت شد. verdict:
  R15-D1 به live apply بسنده می‌کند (reopen-only لازم نیست) و باید صفحه‌گردانی را
  دسته‌بندی کند. جزئیات/شاهد: `spike/tray/MENU-FINDINGS.md` و
  `docs/research.md`. هیچ کد محصول/سرویس/تنظیم میزبان تغییر نکرد.

- **R15-B0 — انجام شد (۲۰۲۶-۱۱-۲۵):** `status.resume_requires_restart` به‌عنوان
  فیلد additive در `StatusData` اضافه شد؛ فقط stopped-by-process مقدار true
  می‌دهد، process تازه در stopped و حالت‌های targeted/all-proxy مقدار false صریح،
  payload قدیمی در مشتری unknown می‌ماند و `schema_version` تغییر نمی‌کند؛ هشدار
  `status` بین دو حالت stopped متفاوت است. `docs/contracts.md §۷.۱`، تست‌های
  focused و full tests سبز (acceptance ۱۳۰٫۱s)؛ بازبینی مستقل **Ready** (nit
  رفع‌شده).

- **R15-B — انجام شد (۲۰۲۶-۱۱-۲۵):** بستهٔ `internal/trayui` به‌عنوان
  model/controller خالص (بدون DBus) اضافه شد: snapshot تایپ‌شده، درخت منو با key
  پایدار، enum بستهٔ actionها، `Caller`/`Lifecycle`/`Notifier`، confirmation
  دو مرحله‌ای با expiry، یک job slot، refresh با fingerprint، sanitize/truncate و
  حالت stopped مبتنی بر `resume_requires_restart`. تست‌های fake caller/control
  server، `OK=false`، fixture ۱۷۶ pool/۱۱۷ rule، label مخرب و race سبز؛ `go vet`/
  `go build`/full tests سبز (یک اجرای acceptance flaked و rerun فوری سبز). بازبینی
  مستقل پس از C انجام شد.

- **R15-C — انجام شد (۲۰۲۶-۱۱-۲۵):** `restart-engine` سطح process در supervisor
  پیاده شد: کانال دوم per-tray-generation برای `restarting`/`ready`، پذیرش فرمان
  فقط از pipe کنترل همان-uid tray، marker `starting` قبل از teardown، teardown
  کامل child با pidfd و spawn child جدید، readiness با generation + `status.ready`
  + listener mode-aware + همان tray، سپس `ready`؛ رد `ready` کهنه با
  generation/token/pipe تازه. شکست‌ها fail-closed با exit 1/7/8 و هرگز `ready`
  کاذب؛ restart دستی budget خودکار را مصرف نمی‌کند و quit/lost/error سریال
  می‌مانند. `internal/app` focused/race/full tests سبز و بازبینی lifecycle مستقل
  **Ready**. adapter واقعی deedles در R15-D2 می‌آید.

- **R15-D1 — انجام شد (۲۰۲۶-۱۱-۲۵):** `Backend`/`Binder`/`Runner` در
  `internal/trayui` اضافه شد: apply دسته‌ای idempotent با key پایدار، add/remove/
  move/update، rebuild پس از خطا، runner با cadenceها و رویداد lifecycle، worker
  غیرمسدودکنندهٔ کلیک و shutdown تمیز؛ بدون DBus. تست‌های recording sink، fake
  clock، race، `-count=20`/`-race -count=5` و leak سبز؛ full tests (acceptance
  ۱۱۶٫۹s) سبز؛ بازبینی مستقل **Ready** (یک panic retry رفع شد). R15-D2 قدم بعد است.

- **R15-D2 — انجام شد (۲۰۲۶-۱۱-۲۶):** منوی ثابت با controller/runner و adapter
  واقعی deedles جایگزین شد: `TrayOptions.Socket/DataDir`، identity مسیر کامل،
  Apply دسته‌ای، lifecycle `quit`/`restart-engine` و `restarting`/`ready` ordered با
  رد token کهنه، Notifier coalesce/bounded و `ready` پس از registration. KDE gated
  با data-dir ایزوله radio/stop/restart/all-direct/`kill -9`/Quit را ثبت کرد؛
  full/race tests و build چهار معماری سبز؛ بازبینی مستقل **Ready** پس از رفع
  collision کلید تودرتو. آزمون‌نشده: Wayland/GNOME، اسکرین‌شات، desktop proxy
  واقعی و actionهای pool/rules/proposals. **CI:** commit `97aa8bc` در job
  `Test` قرمز شد؛ commit بعدی `dd2f216` (همان اصلاح runner) سبز شد. log
  GitHub بدون دسترسی خوانده نشد، پس علت دقیق تأیید نشده است.

- **R15-E — انجام شد (۲۰۲۶-۱۱-۲۶):** منوی pool audit شد؛ ترتیب `Test selected
  exit` و label سقف بر پایهٔ `contract.MaxPoolTestExits` اصلاح شد؛ تست‌های
  ۱۷۶رکورد/groups/pagination/gating/confirmation/job cap/legacy `state_locked`/
  sanitize/race اضافه شدند. rerank مطابق §۷.۳ sync است (متن ردیف اصلاح شد).
  full tests سبز (acceptance ۱۱۸٫۰s).

- **R15-F — انجام شد (۲۰۲۶-۱۱-۲۶):** rules/proposals audit شد؛ Recheck برای
  unroute proposal در `allowedLocked` رد می‌شود و override منو حذف شد. تست‌های
  ۱۱۷ rule در ۶ صفحه، remove confirmation، pending/decided/expired، accept
  route/unroute، reject/recheck/clear، stale/expired confirm، malicious label،
  D21 scan و race اضافه/سبز شدند؛ full tests (acceptance ۱۱۷٫۷s) سبز.

- **R15-G1 — انجام شد (۲۰۲۶-۱۱-۲۶):** desktop/diagnostics/data/settings audit شد و
  چهار gap رفع شد: Refresh در unsupported غیرفعال، نتیجهٔ restore برای no-op/
  user-modified صریح، notice به‌صورت ردیف disabled، و توضیح conflict=service.
  تست‌های fake desktop/autostart، set/restore confirmation، custom data-dir،
  doctor/log path، backup، D21 و no-fs-import سبز؛ full tests (acceptance
  ۱۱۷٫۹s) سبز.

- **R15-G2 — انجام شد (۲۰۲۶-۱۱-۲۶):** Terminal menu با argv صریح
  (`konsole -e`/`gnome-terminal --`/`xterm -e` + `menu`)، `Setsid`، بدون
  shell/$TERMINAL و fd sealing واقعی شد؛ terminal گم‌شده پیام sanitized و بدون
  request می‌دهد. Quit applied/unknown/restore-failure/keep/job و Last action
  پوشش داده شد؛ fake terminal/D21/race/full tests سبز. بازبینی مستقل کل سطح
  action انجام شد (Ready with findings) و پنج یافته در batch اصلاح و تأیید
  شدند. R15-H پذیرش نهایی را انجام داد و `v1.1.0` در ۲۰۲۶-۱۱-۲۶ منتشر شد.

- **R15-H — انجام شد (۲۰۲۶-۱۱-۲۶):** acceptance روی data-dir ایزوله/Plasma/X11
  و full checks (tests/race/build/package/check-artifact) سبز؛ A16 matrix با
  شاهد D-Bus و D21/no-secret ثبت شد. یک race واقعی در binder (label پیش از
  click target، ۳/۲۰۰) پیدا و با انتشار target پیش از Apply و regression
  deterministic رفع شد. README/deploy/docs/contracts/architecture به‌روز شدند؛
  شاهد: `spike/tray/evidence/r15h-acceptance-2026-11-26.md` و
  `r15h-2026-11-26/`. بازبینی نهایی مستقل **Ready with findings** بود و شاهد
  گم‌شده/claim غیرآرشیوی اصلاح شد. آزمون‌نشده: Wayland/GNOME، اسکرین‌شات، desktop
  set/restore واقعی، autostart، proposal accept/recheck/clear، pool remove/test،
  non-amd64 runtime و service install. `v1.1.0` پس از این ردیف منتشر شد (تگ
  `7abe9704` روی `532c169`، `Release` `45800238447`، id `459257636`، ۱۷ دارایی).

- **R15-0 — انجام شد (۲۰۲۶-۱۱-۲۵، همان جلسه):** سطح کنترل tray با D28/A16
  و قرارداد `contracts.md §۷.۳/§۷.۵` تعریف شد: کلاینت نازک روی management
  socket، منوی grouped/paginated، confirmation دو مرحله‌ای، jobهای async،
  status/mode/proposals/rules/pool/desktop/diagnostics/backup/autostart/quit،
  `Terminal menu` برای عملیات متنی و `restart-engine` سطح process. **هیچ کد،
  تست، بسته، سرویس، autostart، تنظیم دسکتاپ یا tray واقعی تغییر نکرد.**
  HEAD هنگام تعریف `cff2884` بود و working tree پاک. self-review پلن انجام شد
  و verdict برای R15-A **Ready** بود. R15 پس از v1 است؛ R1–R14/v1.0.1 باز
  نمی‌شوند. قدم بعد در آن زمان R15-A بود؛ اکنون R15 بسته و `v1.1.0` منتشر شده است.

- **R14 — واحد (a) انجام شد (۲۰۲۶-۱۱-۲۴، ارکستریتور):** مسیر انتشار D27 در
  `.github/workflows/release.yml` پیاده شد: تگ annotated `v*` (یا branch دائمی
  `release-dryrun` برای dry-run) چهار tarball، چهار `.deb`، چهار spec، چهار RPM
  باینری و `SHA256SUMS` ۱۶ فایلی را در CI می‌سازد، digests آرشیوهای pin‌شدهٔ
  sing-box و ادعای `PACKAGE-NOTES` را می‌سنجد و فقط بعد از draft→upload→verify
  منتشر می‌کند. runهای `45397329232` و `45400769014`، پس از دور اصلاح `45422318159`
  و dry-run نهایی `45463989732` (روی `02e3226`، پس از اصلاح mode اجرایی و پیام
  شکست اسکریپت تأیید) سبز و `45399453678` (شکست کنترل‌شده) fail شد؛ هیچ Release عمومی
  تازه‌ای ساخته نشد (listing بدون احراز هویت draftها را نشان نمی‌دهد). دور اصلاح:
  guard وجود Release عمومی/draft را رد می‌کند، پاکسازی فقط draft همان run را پس
  از بازخوانی `.draft == true` حذف می‌کند، digest با polling محدود سنجیده می‌شود و
  `RELEASE_BUILD=1` بدون `GITHUB_ACTIONS=true` رد می‌شود؛ این مسیرها با stub
  آزموده شدند، نه روی API واقعی. blob نهایی
  `e723d83a83a9e86bf3c5c0d3e1ae7abf5fffd2c3`. بازبینی مستقل دور اول **Not ready**
  بود (خطر حذف Release عمومی در پاک‌سازی اجرای دوباره)، پس از رفع دور دوم
  **Ready with findings** و پس از رفع دو یافتهٔ جزئی، تأیید کوتاه بسته شد؛ branch
  با fast-forward روی `main` رسید (`0183e3f`، سپس همین commit مستندات) و به هر دو
  remote push شد.
  **آزمون‌نشده:** job انتشار و اولین تگ واقعی؛ gateهای tag/on-main/CI-green در
  dry-run اجرا نمی‌شوند. جزئیات در `docs/release-readiness.md`.
  **واحد (c) — انجام شد (۲۰۲۶-۱۱-۲۵):** انتشار `v1.0.1` (patch) با مجوز کاربر
  پس از سه تلاش و یک دور رفع، منتشر شد. تلاش اول: `CI` `45490941645` روی
  `fb969fb` سبز شد و تگ `v1.0.1` (شیء `da6307e`) push شد، ولی `Release`
  `45492100825` در gate annotated شکست خورد. تلاش دوم: تگ روی `5ebbf57` بازسازی
  شد (شیء `3b9a8620`) و `Release` `45502745805` (job `138829983146`) با پیام
  `tag v1.0.1 is not annotated` و `SHA: 5ebbf57...` شکست خورد؛ بدون Release.
  علت واقعی: `actions/checkout` با `fetch-depth: 0` با refspec
  `+<commit>:refs/tags/<tag>` تگ محلی را lightweight می‌کند، نه اینکه
  `github.sha` شیء تگ باشد. gate اصلاح شد: تگ واقعی از `origin` force-fetch
  می‌شود و نوع آن باید `tag` باشد؛ ۱۴/۱۴ سناریوی محلی pass. تلاش سوم روی
  `4121481` (تگ `cce34dcb`) از gate گذشت و `Release` `45510002182` (job انتشار
  `138857993885`) draft ساخت و ۱۷ دارایی را آپلود کرد، ولی verify با endpoint تگ
  برای draft (404) شکست خورد و cleanup هم draft را ندید (id `457460945`)؛
  یادداشت‌ها هم به‌جای پیام تگ، پیام commit را خواندند. رفع idمحور و رفع منبع
  یادداشت‌ها در `d14da10` با بازبینی مستقل **Ready with findings** (بدون یافتهٔ
  مسدودکننده) بسته شد. draft با مجوز کاربر حذف و نبود Release/draft با listing
  احرازشده تأیید شد؛ تگ قدیمی محلی و روی هر دو remote حذف و تگ annotated تازه
  `4462cc86` روی `d14da10` ساخته شد. `CI` `45517940277` روی همان commit هر شش
  job سبز بود و `Release` `45521099138` (job انتشار `138895476159`) نسخهٔ عمومی
  `v1.0.1` را با ۱۷ دارایی منتشر کرد. **R14 بسته است؛ هیچ کار باز v1 نمانده.**

- **R13 — R13-A..F بسته شدند (۲۰۲۶-۱۱-۲۳/۲۴، ارکستریتور):** D26 ثبت و
  A13/A15/§۷.۵ به‌روز شد؛ بازبینی متمرکز دوازدهم **Ready** بود. R13-A
  `deedles.dev/tray v0.2.0` (MIT) را pin کرد (`77a5d22`؛ Plasma 6.6.7، build
  استاتیک چهار معماری، pidfd parent-death؛ تأیید بصری/GNOME/SSH/runtime دو
  معماری آزمون‌نشده). R13-B در `332fa97`، `ab78768` و `3a141a2` پیاده شد:
  `run --headless` foreground، launcher/supervisor و tray پیش‌فرض، InstanceDir/
  lock/marker/pidfd/readiness و تست‌های جدول. R13-C در `c113dde` و `bd16367`
  پیاده شد: autostart، helper `internal/systemd`، probe احرازشده با deadline،
  رد `--data-dir`، و gated KDE واقعی **PASS**. R13-D در `ea18f31` پیاده شد:
  `service install/uninstall/status`، unit دقیق، base pinning، readiness،
  rollback، force/adoption و تعارض‌ها. R13-E در `e6d0100` unit را از
  بسته‌ها/CI/checker حذف و README/INSTALL/SERVICE/migration را به‌روز کرد
  (۲۷۴ PASS/۰ FAIL/۱۵ NOTE). R13-F بازبینی مستقل کل change را با
  **Ready with findings** گذراند؛ `2f1e60d` (tray error mapping و marker
  repair) و مستندات پس از آن **Ready** شدند. smoke واقعی KDE app/tray
  (readiness، tray registration، SIGHUP، SIGTERM/SIGKILL بدون orphan) و
  package checks چهارمعماری pass. **آزمون‌نشده:** نصب/rollback/linger واقعی
  user manager، upgrade unit قدیمی `/usr/lib`، کلیک Quit، GNOME/SSH، pidfd
  ENOSYS/EPERM، runtime غیر-amd64 و default+data-dir (NOTE). هیچ سرویس، unit،
  autostart یا تنظیم دسکتاپ تغییر نکرد. `v1.0.0` با ۱۷ دارایی منتشر شد
  (release id `456148592`؛ `e6515c4` روی `782e243`).

> **توجه به هشها:** تاریخچه در انتشار بازنویسی شد؛ هشهای کوتاهی که در ردیفهای پایین
> برای کارهای R1–R10 آمدهاند مربوط به قبل از بازنویسیاند و در مخزن عمومی وجود
> ندارند. مرجع معتبر، HEAD انتشارشده است.
>
> **یادداشت وضعیت جاری (۲۰۲۶-۱۱-۲۲):** هرجا در رکوردهای تاریخی زیر «wire-level replay
> باز/اثبات‌نشده» آمده، وضعیت جاری همان رکورد ۲۰۲۶-۱۱-۲۲ بالاست: این مورد روی مسیر
> واقعی pool با gate/مقصد تحت کنترل کاربر اثبات شد (یک مقصد/دو exit، بدون تعمیم).
> رکوردهای تاریخی بازنویسی نشده‌اند.
  **بستن چرخه و تصمیم انتشار — ۲۰۲۶-۱۱-۲۱ (ارکستریتور):** این چرخه بسته شد و
  `git status` پیش از commit همین سند پاک و HEAD `4367e14` بود. واحدهای بسته‌شده و
  commitها: `ccdb4df` (بازطبقه‌بندی ترنسپورت‌های پشتیبانی‌نشده)، `77fc0b6` (آزمون
  reuse طولانی‌مدت)، `645f5ed` (سلول‌های obfs هیستریا۲)، `cdb99bd` (اثبات sidecar
  منتشرشده)، `c2dad43` (corrupt-state زیر unit موقت)، `42b9e4e` (بهداشت مستندات و
  checker)، `15d2acb` (اعتبارسنجی import برای `missing_obfs_password`)، اجرای payload
  RPM روی amd64 در container یک‌بارمصرف (بدون نوشتن در repo)، `6f5b987` (README و
  snapshot)، `c5d48b4` (ادعاهای کهنهٔ RPM) و `4367e14` (status مشتق برای رکوردهای
  ذخیره‌شده). هر واحد کد/تست بازبینی مستقل را گذراند؛ آخرین اجرای ثبت‌شدهٔ
  `go test -count=1 ./...` **۱۷/۱۷** سبز است؛ و snapshot شاهد پذیرش **۲۲۲ PASS / ۱۳ NOTE / ۰ FAIL**
  متعلق به HEAD کد `15d2acb` است (سلول‌های گیت‌شده به شمارش پیش‌فرض اضافه نمی‌شوند).
  **تصمیم انتشار:** نسخهٔ `v0.1.3` برای همین batch در نظر گرفته شده است — patch، چون
  فقط اصلاح اعتبارسنجی import، اصلاح status مشتق، تست و مستندات دارد و قابلیت
  کاربرمحور، قرارداد عمومی یا فرمت دادهٔ ذخیره‌شده را تغییر نمی‌دهد. push، تگ و انتشار
  این batch در ۲۰۲۶-۱۱-۲۱ صریحاً توسط کاربر مجاز شد.
  **بازخوانی پیشین ۲۰۲۶-۱۱-۲۱ (ارکستریتور، پیش از بستن این چرخه):** `git status` پاک و HEAD `15d2acb`. این چرخه reuse طولانی‌مدت ترنسپورت (ب/۱)، hysteria2 obfs salamander/gecko و هر دو حالت منفی (ب/۲)، اثبات sidecar از بستهٔ منتشرشدهٔ v0.1.2 (ب/۴)، corrupt-state زیر unit موقت `systemd --user` (ب/۵)، رفع `missing_obfs_password` در import، بهداشت مستندات/checker و اجرای payload RPM روی amd64 (ردیف ۲۰۲۶-۱۱-۲۱) را بست. snapshot تازه روی همین HEAD: `gofmt -l` خالی، `go vet ./...` و `go build ./...` exit 0، `go test -count=1 ./...` سبز (۱۷/۱۷ پکیج، acceptance ۱۱۵٫۸s) و `go test -count=1 -v ./internal/acceptance/` → **۲۲۲ PASS، ۱۳ NOTE، ۰ FAIL** (۱۲۱٫۹s). عدد ۲۲۲ ردیف قدیمی مربوط به HEAD `db6a50f` است؛ این snapshot مستقل روی `15d2acb` است.
  **بازخوانی ۲۰۲۶-۱۱-۲۰ (ارکستریتور):** `git status` پاک، HEAD `75a7183` (یک commit صرفاً سندپسند بالای `db6a50f`) و باینری نصبشده `/usr/bin/routelatch` دقیقاً v0.1.2 / commit `88d04b1` (همان اصلاح re-apply دسکتاپ) است؛ sidecar `/usr/bin/sing-box` 1.14.4 (با `sing-box version`). در همین بازخوانی `systemctl --user is-enabled/is-active routelatch.service` هر دو `enabled`/`active` و `ExecMainStatus=0`/`NRestarts=0` گزارش کردند؛ `status` سالم (targeted/policy 117، pool ۱۷۶ رکورد / ۱۵۷ usable / ۱ healthy). مسیر `~/.local/bin` در یادداشت قدیمیتر مربوط به نصب پیشین است؛ مرجع فعلی `/usr/bin` است.
  (snapshot تاریخی ۲۰۲۶-۱۱-۱۹: HEAD پیش از R12 فاز ۲ `6a7580f` و commitهای فاز ۲ `3839d6a` + اصلاح `505a650`اند. بررسیها روی معادل قبل از بازنویسی `3425c3f` اجرا و روی `3cb7bd7` پس از بازنویسی تأیید شد —
هنگام شروع، `git log` را ببین)
   **بازخوانی سرد ۲۰۲۶-۱۱-۱۸ (ارکستریتور):** `git status` پاک و HEAD واقعی `b01661d` بود — دو commit صرفاً سندپسند (`4106da5` بستن ادعای کهنهٔ انتشار، `b01661d` ثبت R11) بالای `efc73c3` که رکورد به آن اشاره میکرد. تنها HEAD بهروز شد؛ هیچ کد/سرویس/تنظیم میزبان تغییر نکرد. commit بازخوانی: `a18dd97`.)

- **نام کوتاه `rlch` (۲۰۲۶-۱۱-۲۲، ارکستریتور؛ درخواست کاربر):** نام `rlch` به‌عنوان symlink نسبی به `routelatch` در tarball، `.deb` و اسپک RPM نصب می‌شود؛ `routelatch` نام اصلی و `ExecStart` می‌ماند. `rtlch` به‌دلیل پیشوند شلوغ `rtl` (rtl-sdr و معنای right-to-left) رد شد. تغییر فقط بسته‌بندی/مستندات است (بدون کد Go): `scripts/package.sh` لینک `bin/rlch -> routelatch` را می‌سازد، `.deb` آن را با `cp -a` حفظ می‌کند، اسپک `ln -s routelatch %{buildroot}%{_bindir}/rlch` و `%{_bindir}/rlch` در `%files` دارد؛ `scripts/check-package.sh` و CI وجود/هدف لینک را می‌سنجند. اسناد: D25، §۷.۱ قراردادها، README، packaging/README و deploy/README. **شواهد:** `sh -n` و YAML parse سبز؛ `scripts/package.sh` و `check-package.sh` روی کپی `dist` موجود (`ARCHES='amd64 arm64'`، v0.1.0، با sidecar) برای هر دو معماری **PASS**؛ `tar -tvzf` و `dpkg-deb --fsys-tarfile` لینک `lrwxrwxrwx ... rlch -> routelatch` را نشان دادند و `env -i .../bin/rlch version` از tarball و `.deb` استخراج‌شده exit 0 داد؛ اجرای دوم packaging همان `SHA256SUMS` را داد؛ تست منفی با جایگزینی لینک با کپی باینری با پیام `bin/rlch is not a symlink to routelatch` fail شد. **اجرا نشد:** build/تست Go (در PATH این محیط `go` موجود نیست؛ تغییر کد Go ندارد) و ساخت باینری RPM (rpmbuild نصب نیست)؛ CI این دو را پوشش می‌دهد. **بازبینی مستقل:** **Ready with nits** — بدون یافتهٔ مسدودکننده؛ بازبین بسته‌بندی دو معماری و تست‌های منفی (جایگزینی لینک با فایل معمولی و هدف مطلق) را تکرار کرد و شواهد متن را تأیید کرد؛ nitها (مسیر `bin/rlch` در متن، دقت `argv[0]`، ثبت شواهد نام در research، ابهام README و دقت ردیف پلن) اعمال شدند. **تحویل:** commit `e181733` به هر دو remote push شد؛ CI `45037281497` روی همان commit هر ۶ job را سبز کرد، شامل `rpm-packages` (ساخت واقعی RPM و بررسی symlink). **قدم بعدی:** انتشار/تگ تصمیم جدا.

- **گروه ج — D22 روی مسیر واقعی pool اثبات شد (۲۰۲۶-۱۱-۲۲، ارکستریتور؛ یک مقصد، دو exit، بدون تعمیم؛ بدون تغییر کد محصول):** instrument تحت کنترل کاربر روی یک VPS عمومی بالا بود: gate روی پورت عمومی، مقصد شمارنده روی loopback، `/_count/<token>` بدون increment، و اولین اتصال هر توکن پس از forward شدن به شمارنده بدون هیچ بایت پاسخ reset می‌شد؛ اتصال‌های بعدی همان توکن relay می‌شدند. این gate یک **مقصد** تحت کنترل است، نه exit؛ exitها از pool واقعی و سالم بودند. دسترس‌پذیری از بیرون `OK 0` در ~۹۳ms (تأیید هماهنگ‌کننده) و از همین میزبان هم `OK 0`. **نمونهٔ ایزوله:** data-dir زیر `/tmp/opencode/rl-d22-real/instance` (0700؛ فایل‌ها 0600) با portهای ۱۸۳۱۷/۱۸۳۱۸ و process foreground تحت setsid بدون unit؛ seed همان کپی فقط‌خواندنی `state.json` سرویس زنده (۱۷۶ رکورد) بود که source/rules/desktop در آن حذف و فقط یک rule `ip` برای IP عمومی instrument اضافه شد؛ mode `targeted` و policy ۱۲۷→۱۲۸؛ usable ۱۵۶. **آزمون اصلی (توکن تازه):** شمارنده پیش **۰**؛ یک CONNECT با `curl --proxytunnel` (بدون `--retry`، timeout ۶۰s) از proxy ایزوله: **rc=0**، `200 Connection Established`، سپس **دقیقاً یک** `HTTP/1.1 200 OK` با **۴ بایت** و بدنهٔ **`OK 2`** در **۲۱٫۰۲s**؛ شمارنده پس **۲** (بازبینی دوباره ۲). تلاش اول درخواست را به مقصد رساند (در اجرای تشخیصی، شمارنده پیش از retry **۱** بود) و تا ~۲۰٫۵s هیچ بایت پاسخ نداشت و `proofs.accepted` پیشرفت نکرد؛ سپس با kind **`destination_unconfirmed`** شکست خورد و cooling شد. retry به exit دوم در ~۰٫۵s همان بایت‌های بافرشده را طبق قرارداد §۲.۲ (نه مشاهدهٔ instrument) replay کرد و با اولین بایت پاسخ commit شد؛ instrument تعداد درخواست‌ها را شمرد، نه محتوای بایتی. پس مقصد همان درخواست را دو بار دید و `proofs.accepted` (نه تحویل بایت) یک واحد جلو رفت؛ `confirmed=0`. دو exit متمایز بودند (هر دو trojan/ws/tls)؛ اولی نمونهٔ شکست و دومی نمونهٔ egress مثبت گرفت. **اجرای تشخیصی قبلی با timeout ۲۰s (بدون `--retry`)** در لحظهٔ timeout **rc=28** و ۰ بایت و شمارنده ۱ داد، ولی ~۱s بعد شمارنده ۲ شد: replay رخ داده بود و فقط کلاینت زودتر رها کرده بود؛ با timeout بلندتر پاسخ رسید. **کنترل pin (توکن تازه):** همان exitی که در آزمون اصلی پاسخ داده بود به‌صورت دستی pin شد و `selected_exit` پس از شکست هم حفظ شد؛ یک CONNECT بدون retry: **rc=52** و «Empty reply from server» در **۲۰٫۰s**، فقط ۲۰۰ CONNECT و **۰ بایت بدنه**؛ شمارنده پیش **۰**، پس **۱** و بازبینی دوباره **۱**؛ `proofs.accepted` بدون تغییر (بدون commit)، فقط همان pin یک نمونهٔ `destination_unconfirmed` گرفت و cooling شد. یعنی همان exit/مقصد، توکن تازه و pin دستی؛ gate اولین اتصال آن توکن را reset کرد (در آزمون اصلی همان exit اتصال دوم بود و relay شد) و replay رخ نداد. **حدود:** یک مقصد/یک gate، دو exit واقعی (هر دو trojan/ws/tls)، یک ترتیب موفق + یک ترتیب تشخیصی و در مجموع سه CONNECT محصول (تشخیصی/اصلی/کنترل)؛ تأخیر ~۲۰s در آشکارشدن شکست pre-byte در همین دو exit دیده شد، علتش تعیین نشد و به بقیه تعمیم نمی‌یابد؛ شمارنده روی VPS کاربر است، نه این میزبان، و `gate.log`/`dest.log` در دسترس این واحد نبود، پس شاهد، count و رفتار کلاینت است (هماهنگ‌کننده می‌تواند لاگ را تأیید کند)؛ پنجره time-bounded نیست و کلاینتی که پیش از آشکارشدن شکست exit timeout کند پاسخ را نمی‌بیند — این با قرارداد §۲.۲ هم‌خوان است، ولی برای کلاینت‌های دارای timeout کوتاه یک محدودیت کاربرمحور است؛ به‌عنوان نقص محصول شناسایی نشد و دخالت محصول در این تأخیر رد نشده است. **ایزولاسیون/secrets:** سرویس زنده پیش و پس `active` با `MainPID=79606`، `NRestarts=0`، `ExecMainStatus=0` و listenerهای ۸۳۱۷/۸۳۱۸؛ پروکسی دسکتاپ دست نخورد؛ نمونهٔ ایزوله با portهای ۱۸۳۱۷/۱۸۳۱۸ و بدون unit، پس از آزمون خاموش و بدون listener/process؛ کپی seed، state/log ایزوله و tokenها حذف شدند؛ شاهد نگه‌داشته فقط aggregate و خروجی curl بدون لینک/UUID/credential/node host:port است. **HEAD پیش از commit: `9b1993f`؛ بدون تغییر کد محصول؛ در دامنهٔ این اندازه‌گیری (replay) نقصی دیده نشد؛ teardown/اتصال‌های باقی‌مانده پس از بستن کلاینت بررسی مستقل نشد.**

- **گروه ج — بخش ۳ انجام شد (۲۰۲۶-۱۱-۲۱، ارکستریتور؛ شکست TLS-pin روی یک عضو واقعی اثبات شد، بدون تعمیم؛ wire-level replay روی pool واقعی اثبات نشد):** طبق دامنهٔ همین واحد فقط دو مورد باقی‌مانده تعیین شد. **نمونهٔ ایزوله:** data-dir زیر `/tmp/opencode/rl-part3/instance` (0700؛ فایل‌ها 0600) با portهای ۱۸۳۱۷/۱۸۳۱۸ و process foreground بدون unit؛ seed همان کپی فقط‌خواندنی `state.json` سرویس زنده (۱۷۶ رکورد) بود که sourceهای حاوی origin و همهٔ rules در آن حذف و فقط یک rule دقیق برای مقصد آزمون اضافه شد. **pin:** یک عضو واقعی TLS pool (trojan/ws/tls) با افزودن `pinned_peer_cert_sha256` اشتباه (۶۴ hex صفر) و بدون تغییر هیچ فیلد دیگر انتخاب شد. یک CONNECT به مقصد تأییدشده از proxy ایزوله: curl با **rc=35** و «TLS connect error: unexpected eof» در **۰٫۲۵s**، **۰ بایت** پاسخ، **۰ درخواست در شمارندهٔ سمت مقصد** (سرویس ثبت درخواست عمومی؛ بازبینی دوباره پس از فاز کنترل هم ۰)، `proofs={accepted:0,confirmed:0}` و `open=0`، بدون fallback مستقیم؛ رکورد cooling شد و دو نمونهٔ شکست ثبت شد؛ مسیر CONNECT کاربر شکست pre-byte را با kind `destination_unconfirmed` ثبت می‌کند و reason نهایی **`cooling:exit_unreachable`** فقط از یک نمونهٔ probe همان رکورد می‌آید (probe هم pin را بررسی می‌کند؛ tick خودکار ۳۰s با gate چرخش ۱۰ دقیقه)، پس هر دو نمونه به یک CONNECT نسبت داده نمی‌شوند؛ `status` سرویس خوانا ماند. پس از شکست، pin حفظ می‌شود: مسیر شکست فقط health/status را می‌نویسد و هیچ کدی `pinned_peer_cert_sha256` را پاک یا `insecure_tls` را فعال نمی‌کند (تأیید منبع‌کدی؛ state ایزوله حذف شد؛ `internal/pool/health.go`، `internal/engine/config.go`). **کنترل در همان نمونه (همان data-dir/ports؛ process فقط برای بازگرداندن رکورد ری‌استارت شد):** پس از حذف pin، انتخاب دستی همان رکورد cooling پذیرفته شد و یک CONNECT به همان مقصد **200 با ۱۵۶ بایت** در **۰٫۹۰s** و **دقیقاً ۱ درخواست** در شمارندهٔ مقصد داد؛ `proofs.accepted=1`/`confirmed=0` و رکورد دوباره healthy شد. **wire-level replay:** شمارندهٔ سمت مقصد اکنون در دسترس است، ولی پنجرهٔ D22 به exitی نیاز دارد که درخواست را بپذیرد/forward کند و پیش از اولین بایت پاسخ بمیرد؛ exit عمومی ثالث را نمی‌توان دقیقاً در آن نقطه شکست داد و شکست pre-byte آن از این میزبان قابل مشاهده نیست. در مسیر core-backed، CONNECT محلی پیش از تماس با exit برمی‌گردد (proof class `accepted`) و شکست pin بعد از آن تونل را می‌بندد؛ exit هرگز درخواست را نپذیرفت و شمارندهٔ مقصد ۰ ماند، پس pin غلط پنجرهٔ replay را فعال نکرد. بنابراین نیمهٔ pool واقعی **اثبات‌نشده** ماند و اجرا نشد؛ شاهد fixture محلی بخش ۲ (exit اول ۱۳۹ بایت را forward کرد و origin درخواست ۱ را دید، exit دوم همان درخواست را دید و کلاینت فقط یک پاسخ گرفت) به‌عنوان کران بالای پنجره معتبر است. **قابلیت گمشده در آن تاریخ:** یک exit تحت کنترل ما (مثلاً VPS) در لبهٔ pool که درخواست نشان‌دار را forward کند و پیش از اولین بایت پاسخ قطع شود، به‌همراه مقصد شمارنده. **در ۲۰۲۶-۱۱-۲۲ این نیاز با یک gate/مقصد تحت کنترل (نه exit) و دو exit واقعی برآورده شد** (رکورد بالاتر)؛ واریانت «exit تحت کنترل» جداگانه آزموده نشد. **حدود:** فقط یک عضو TLS و یک تلاش pin آزموده شد و نتیجه به سایر exitها/پروتکل‌ها تعمیم نمی‌یابد؛ کنترل نیازمند ری‌استارت process بود (نه همان process)؛ شمارندهٔ مقصد یک سرویس ثالث است، نه میزبان ما؛ pin failure در سطح محصول `exit_unreachable` گزارش شد و خطای Xray عمداً لاگ نمی‌شود. **ایزولاسیون/secrets:** سرویس زنده پیش از آزمون و بلافاصله پس از خاموشی نمونه `active` با `MainPID=2026`، `NRestarts=0`، `ExecMainStatus=0` و listenerهای ۸۳۱۷/۸۳۱۸ بود؛ در بازبینی نهایی (۱۶:۴۲:۴۱) یک restart تمیز که این واحد صادر نکرد (`Stopping`→`Started`، بدون failure و با `NRestarts=0`) با `MainPID=79606` و باینری عادی `/usr/bin/routelatch` دیده شد، نه باینری/دادهٔ ایزوله؛ علت آن تعیین نشد و هیچ فرمان تغییردهنده‌ای از این واحد به unit زنده فرستاده نشد. هیچ listener/process آزمایشی نماند؛ اسکن پیش از حذف روی log و شاهد حفظ‌شده **۰** hit برای server/display/credential هر ۱۷۶ رکورد و **۰** URL/UUID داد (خروجی خام اسکن نگه داشته نشد؛ خلاصه در شاهد)؛ کپی seed، state/log ایزوله، بدنه‌ها و token مقصد حذف شدند. **HEAD پیش از commit: `d50db6f`؛ بدون تغییر کد محصول؛ نقص محصول یافت نشد.** این مورد در ۲۰۲۶-۱۱-۲۲ با gate/مقصد تحت کنترل کاربر اثبات شد (رکورد جدید بالاتر)؛ محدودیت‌های همان اثبات به قوت خود باقی است.

- **پس‌گرفتن ریلیز `v0.1.4` و اصلاح قاعدهٔ تحویل (۲۰۲۶-۱۱-۲۱، ارکستریتور):** batch شواهد گروه ج (`1be8e9f`، `79c0e53`) فقط push شد و ریلیز نمی‌شود. تگ annotated `v0.1.4` (شیء تگ `8e224a7`) و ریلیز عمومی GitHub آن (id `453655267`، ۱۵ دارایی از ۱۷ آپلود شده) در همان روز به درخواست کاربر پس‌گرفته شدند، چون ریلیزی که ارزش کاربری اضافه نمی‌کند نباید منتشر شود: ریلیز با API حذف شد (HTTP 204) و تگ محلی و روی هر دو remote حذف شد. **تأیید:** `git tag -l v0.1.4` خالی است، `git ls-remote --tags` روی `github` و `origin` هیچ `v0.1.4` ندارد، `main` هر دو remote روی `79c0e53` است و `v0.1.0`–`v0.1.3` دست‌نخورده‌اند؛ آخرین ریلیز در آن تاریخ همان `v0.1.3` بود. قاعدهٔ تحویل در `AGENTS.md` بازنویسی شد: push همچنان بدون درخواست جدا انجام می‌شود، ولی tag/release فقط برای batchی است که چیزی را که کاربر دریافت می‌کند تغییر می‌دهد (رفتار برنامه، قابلیت، بسته‌بندی/artifact، امنیت یا قرارداد کاربرمحور)؛ batch فقط‌مستند/شاهد push می‌شود و ریلیز نمی‌شود. جزئیات در `docs/release-readiness.md` است.

- **رد gecko بدون رمز obfs در import (۲۰۲۶-۱۱-۲۱، ارکستریتور — رفع یافتهٔ ب/۲):** لینک `hysteria2://…?obfs=gecko` بدون `obfs-password` (یا با مقدار خالی) حالا در import با status `invalid` و دلیل پایدار **`missing_obfs_password`** رد می‌شود؛ پیش از این `unknown` وارد می‌شد و sing-box v1.14.4 بعداً کانفیگ تولیدشده را با «missing obfs password» رد می‌کرد، خلاف invariant «اعتبارسنجی پیش از ساخت engine». تغییر در `internal/imports/record.go` (دروازهٔ `validateNode`) و ثابت/متن دلیل در `internal/imports/sanitize.go` است؛ `obfs` همچنان اختیاری است، salamander بدون رمز رفتار پیشین (`invalid_obfs`) را نگه می‌دارد و نوع ناشناخته هم `invalid_obfs` می‌ماند. همین دروازه برای outbound JSON هیستریا۲ هم کار می‌کند. قرارداد عمومی در `docs/contracts.md` §۵.۴ ثبت شد. **شواهد:** تست `TestHysteria2ObfsPasswordRequired` پیش از تغییر روی gecko بدون رمز `status=unknown` داد و پس از تغییر pass (شامل `hy2://`، alias `obfsPassword` و رمز خالی)؛ `gofmt -l` روی چهار فایل Go تغییریافته خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./internal/imports/...` سبز؛ `go test -count=1 ./...` سبز (۱۷/۱۷ پکیج، acceptance **۱۱۶٫۹۹۷s**، گیت‌ها خاموش). **بازبینی مستقل:** `Ready with nits` — یک نادرستی سند در توضیح مکانیسم دادهٔ قدیمی و دو nit (کامنت فیلد قرارداد، پوشش alias شامل حالت مثبت `obfsPassword`) رفع شدند؛ دور تأیید: **Ready** (تنها nit باقی‌مانده، مثبت‌کردن تست alias بود که همان‌جا اعمال شد). **باقی (که بعداً رفع شد — «تصمیم‌های باز» مورد ۱، ۲۰۲۶-۱۱-۲۱):** در آن زمان رکورد gecko بدون رمزی که پیش از این تغییر ذخیره شده بود در import جدید ساخته نمی‌شد؛ اگر در state قدیمی می‌ماند، دو validator آن دورهٔ engine/singbox (که رمز را فقط برای salamander اجباری می‌کردند) آن را نمی‌گرفتند و هنگام Sync کانفیگ sidecar، sing-box آن را رد می‌کرد و همهٔ exitهای hysteria2 با `sidecar_unavailable` کنار گذاشته می‌شدند — fail-closed و بدون direct، ولی بدون جداسازی per-record. رفع بعدی مشتق‌سازی `unsupported`/`missing_obfs_password`، کنارگذاری per-record و validator جدید gecko را اضافه کرد، بدون migration یا بازنویسی state. commit محلی: `fix(imports): reject gecko obfs without obfs-password`.

- **اجرای payload باینری RPM روی amd64 (۲۰۲۶-۱۱-۲۱، worker؛ ثبت توسط ارکستریتور):** یک RPM واقعی `x86_64` از HEAD `42b9e4e` در container یک‌بارمصرف `ubuntu:26.04` ساخته شد: داخل آن Go 1.27.4، `GOPROXY=off`، `scripts/build.sh` و `scripts/package.sh` با `ARCHES=amd64` (sidecar از `dist/singbox`، `REQUIRE_SINGBOX=1`) اجرا شد و سپس `rpmbuild` 6.0.1 اسپک تولیدشده را ساخت. خروجی `routelatch-0.1.2.8.g42b9e4e-1.x86_64.rpm` با Version `0.1.2.8.g42b9e4e`، Release `1`، Arch `x86_64`، اندازهٔ ۱۱۷٬۱۷۳٬۶۷۳ بایت و sha256 `e83afdf1…4c46da`؛ ۱۴ فایل شامل `/usr/bin/routelatch`، `/usr/bin/sing-box`، `LICENSE`/`NOTICE` در `/usr/share/licenses/routelatch/`، اسناد در `/usr/share/doc/routelatch/` و unit در `/usr/lib/systemd/user/routelatch.service` با `ExecStart=/usr/bin/routelatch run`. `rpm -qp --scripts` خالی است: بدون scriptlet، بدون فعال‌سازی سرویس و بدون هیچ ورودی `/etc/systemd`. **اجرای payload:** `bin/routelatch version` → `RouteLatch v0.1.2-8-g42b9e4e`، commit `42b9e4e`، exit 0؛ `--json version`، `--help` و `doctor` هر سه exit 0 (هشدارهای doctor فقط «سرویس در حال اجرا نیست» و «pool خالی»)؛ `bin/sing-box version` → 1.14.4 / `c005f353`، exit 0. `rpm -i --nodeps` exit 0؛ `/usr/bin/routelatch version` پس از نصب همان خروجی بود؛ `rpm -V` فقط وابستگی عمداً ردشدهٔ `ca-certificates` را گزارش کرد. **حدود:** systemd واقعی/شروع سرویس در container اجرا نشد، بسته امضا نشده است، و `brp-strip` به دلیل نبود `strip`/`objdump` رد شد (باینری از قبل `-s -w` است). **پاک‌سازی:** container و دایرکتوری‌های موقت حذف شدند، چیزی روی host نصب نشد و در آن واحد هیچ نوشتنی در repo انجام نشد. **وضعیت:** ادعای «اجرای payload روی amd64» بسته شد؛ arm64/سایر معماری‌ها و نصب واقعی + سرویس تحت RPM همچنان آزمون‌نشده‌اند.

- **رفع مشکل `desktop proxy set` بعد از ویرایش دستی (۲۰۲۶-۱۱-۲۰، ارکستریتور):** کاربر گزارش کرد که پس از apply، تغییر دستی تنظیمات پروکسی دسکتاپ باعث میشود `set` مجدداً با پیام «اول restore کن» رد شود. تصمیم صریح کاربر: `set` دوباره اعمال کند و فقط کلیدهای ویرایششدهٔ کاربر را بهعنوان نقطهٔ restore جدید ثبت کند و بقیهٔ کلیدها Previous اصلیشان را حفظ کنند. پیادهسازی در `internal/platform/desktop.go`: مسیر `Previous.Applied` بهجای رد کردن، مقادیر زنده را میخواند و در صورت تغییر، marker تازه (با `Previous` = مقدار دستی کاربر تنها برای کلیدهای ویرایششده، و Previous اصلی برای بقیه) را قبل از نوشتن ذخیره و سپس مقادیر هدف را مینویسد؛ حالت بدون تغییر no-op میماند و تغییر محیط دسکتاپ یا listenerها همچنان مستلزم restore دستی است. حلقهٔ نوشتن/rollback برای یکسانشدن apply تازه و re-apply به helper استخراج شد. تست ردکنندهٔ قدیمی با چهار تست re-apply جایگزین شد (ثبت نقطهٔ restore، rollback تا مقدار کاربر، رد مقدار غیرقابل restore، لغو هنگام شکست ذخیرهٔ marker). اسناد `docs/contracts.md`، `docs/requirements.md` و README بهروز شدند. **شواهد:** `gofmt` پاک؛ `go vet ./...`، `go build ./...` و `go test -count=1 ./...` سبز (۱۷/۱۷ پکیج، acceptance ۱۱۷s). **اجرا نشد:** جریان زندهٔ گیتشدهٔ دسکتاپ (`ROUTELATCH_DESKTOP_TEST=1`)، چون تغییر تنظیمات دسکتاپ میزبان مجوز جدا میخواهد؛ روی نصب فعلی چیزی اعمال نشد. **بازبینی مستقل:** دور اول `Not ready` با نقص Blocking (جایگزینی `Previous` تمام کلیدها با مقدار فعلی، باعث میشد `restore` کلیدهای دستنخورده را به وضعیت RouteLatch برگرداند) و ۴ nit؛ نقص مادی و nitها در همان مرحله رفع و تست رگرسیون `TestKDERestoreAfterReapplyReturnsEveryKey` اضافه شد. شواهد مجدد: تمام پنج تست جدید روی کد قبلی (`HEAD:desktop.go`) fail و روی کد فعلی pass؛ `go vet`/`go build`/`go test -count=1 ./...` سبز (۱۷/۱۷، acceptance ۱۱۷s). دور دوم بازبینی **Ready** بود (تنها nit غیرمسدودکنندهٔ متن کامنت هم رفع شد). **باقی:** هیچکدام — commit در `88d04b1` و همان کد بهعنوان v0.1.2 در `/usr/bin/routelatch` نصب و سرویس روی آن active است (بازخوانی ۲۰۲۶-۱۱-۲۰).

- **ریلیز `v0.1.2` منتشر شد (۲۰۲۶-۱۱-۲۰، با مجوز صریح کاربر):** تگ annotated `v0.1.2` (شیء تگ `3d1c181a`) روی commit اصلاح پروکسی دسکتاپ `88d04b1` ساخته و همراه با commit به هر دو remote (`github`، `origin`/forgejo) push شد. اجرای سبز CI `44736109624` روی `88d04b1` (هر شش job شامل `rpm-packages`) دروازهٔ انتشار بود. بستهها در `DIST` ایزوله با `VERSION=v0.1.2`، `COMMIT=88d04b1` و `SOURCE_DATE_EPOCH=1700000000` ساخته شدند؛ `check-artifact.sh` و `check-package.sh` pass، دو اجرای packaging همان `SHA256SUMS` بایتیکسان دادند و `sha256sum -c` سبز بود. چهار RPM باینری `routelatch-0.1.2-1.*` با ابزار استخراجشدهٔ rpm 6.0.1 (نصب نشده) ساخته و از نظر متادیتا، فهرست فایلها و نبود scriptlet بازرسی شدند. نخستین تلاش آپلود با `urllib` پیش از ذخیرهٔ هیچ دارایی timeout خورد؛ ریلیز نگه داشته شد و ۱۷ دارایی با `curl` جریانپذیر آپلود شدند. بررسی نهایی API عمومی name/size/digest دقیقاً برابر فایلهای محلی، بدون دارایی اضافی، و تگ annotated روی `88d04b1` را تأیید کرد. جزئیات و checksumها در `docs/release-readiness.md` است.
- **ریلیز `v0.1.3` منتشر شد (۲۰۲۶-۱۱-۲۱، با مجوز صریح کاربر):** تگ annotated `v0.1.3` (شیء تگ `6f226688c8e48ecbc7570383b6e86df259b7b58c`) روی `a32b033` ساخته و همراه با commit به هر دو remote (`github`، `origin`/forgejo) push شد؛ `git ls-remote` هر دو remote همان شیء تگ و peeled commit `a32b033` را نشان می‌دهد. اجرای سبز CI `44883729124` روی `a32b033` (هر شش job شامل `rpm-packages`) دروازهٔ انتشار بود. بسته‌ها از export پاک `git archive a32b033` در `DIST` ایزوله با `VERSION=v0.1.3`، `COMMIT=a32b033` و `SOURCE_DATE_EPOCH=1700000000` ساخته شدند؛ `check-artifact.sh` (amd64) و `check-package.sh` (چهار معماری، یک اجرا) pass، یک اجرای packaging بدون sidecar هم pass، دو اجرای packaging همان `SHA256SUMS` را داد (`sha256 7658f5a0…`) و `sha256sum -c` روی `dist` و `dist/packages` سبز بود. آرشیوهای رسمی sing-box v1.14.4 با digestهای pin‌شده تأیید و محتوایشان بایت‌به‌بایت با باینری عرضه‌شده مقایسه شد. چهار RPM باینری `routelatch-0.1.3-1.*` داخل container یک‌بارمصرف `ubuntu:26.04` با rpm 6.0.1 (بدون نصب روی host) با `rpmbuild --target <arch> -bb` ساخته و از نظر متادیتا، فهرست دقیق فایل‌ها (۱۴ فایل با sidecar روی x86_64/aarch64 و ۱۳ فایل روی riscv64/ppc64le)، نبود scriptlet/trigger و نبود ورودی `/etc/systemd` بازرسی شدند؛ payload `x86_64` با `rpm -i --nodeps` نصب و `version` آن `v0.1.3`/`a32b033` و `sing-box version` برابر 1.14.4/`c005f353` بود. ۱۷ دارایی (چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM و `SHA256SUMS`) با curl جریان‌پذیر آپلود شدند؛ تلاش اول به‌دلیل `Content-Type` پیش‌فرض curl با HTTP 422 رد شد و هیچ دارایی نساخت. بررسی نهایی API عمومی نام/اندازه/digest هر ۱۷ دارایی را دقیقاً برابر فایل‌های محلی، بدون دارایی اضافی، و تگ annotated را روی `a32b033` تأیید کرد. جزئیات و checksumها در `docs/release-readiness.md` است.

- **گروه ج — بخش ۲ انجام شد (۲۰۲۶-۱۱-۲۱، ارکستریتور؛ A04/A06 با اثبات مقصد واقعی، بدون تغییر کد):** طبق تصمیم همان روز مقاصد یک فهرست ثابت GETمحور بودند: `https://github.com/`، `https://www.wikipedia.org/`، `https://example.com/` و `https://www.cloudflare.com/cdn-cgi/trace`، با سقف **حداکثر ۲ درخواست به‌ازای هر exit** و بدون حلقه/ترافیک پایدار. **seed و نمونهٔ ایزوله:** CLI فرمان export ندارد، پس کل pool از **کپی فقط‌خواندنی `state.json` سرویس زنده** (۱۷۶ رکورد، mode 0600، سپس حذف‌شده؛ مسیر `/tmp/opencode/rl-part2/instance`) در نمونهٔ ایزوله با پورت‌های ۱۸۳۱۷/۱۸۳۱۸ بار شد؛ ۳۸ قانون موجود فقط در همان کپی حذف و چهار قانون `domain` دقیق برای همان چهار host اضافه شد (policy ۱۲۳→۱۷۹). یک fixture محلی جداگانه (پورت‌های ۱۸۳۲۷/۱۸۳۲۸ و listenerهای loopback) فقط برای D22 استفاده شد. **بار:** ۱۱ تونل مقصد از pool روی ۶ exit (A–F، هر exit حداکثر ۲) و در مجموع **۲۰ تلاش مقصد** (۱۱ تونل pool، ۷ درخواست مستقیم: ۴ baseline، یک fetch دوم github برای سنجش نوسان، یک CONNECT مستقیم در all-direct برای churn و یک مقصد تأییدنشده، و ۲ تلاش روی pin مرده که به مقصد نرسید)؛ هیچ loop یا ترافیک پیوسته‌ای نبود. **اثبات هر مقصد:** wikipedia از exit B: وضعیت ۲۰۰، ۱۲۲٬۵۰۶ بایت، sha256 **دقیقاً برابر** fetch مستقیم؛ example.com از E و C (و نیز در حالت all-direct): ۲۰۰، ۵۷۷ بایت، sha256 **دقیقاً برابر** مستقیم؛ github از D و F: ۲۰۰ با ۵۳۷٬۲۱۷ و ۵۳۷٬۳۶۹ بایت، اما sha خام **نابرابر** مستقیم است چون صفحهٔ github توکن‌های per-request دارد (`fetch-nonce`، `request-id`، `html-safe-nonce`، `visitor-payload/hmac`، نوار زندهٔ `DataMarquee` و `recentEvents`). دو fetch مستقیم هم با همین کلاس تفاوت نابرابر بودند؛ پس مقایسه **canonical** شد: با mask مستندشده (همان metaها، UUID، `recentEvents`، نوار DataMarquee و پرچم `data-cookie-consent-required`) هر چهار بدنهٔ github (دو مستقیم و دو exit) به sha256 یکسان `802d7a…` و طول ۵۰۲٬۳۲۰ بایت رسیدند — این «برابری canonical» است، نه byte-identity. trace از B و E: ۲۰۰؛ `loc=DE`/`colo=FRA` در برابر `loc=IR`/`colo=LLK` مستقیم، و `ip` خروجی **متفاوت** از IP مستقیم (خود IPها چاپ/نگه‌داری نشدند؛ فقط hash کوتاه و نتیجهٔ مقایسه). **یک تونل در هر تلاش:** هر تلاش pin‌شده بود و pin پنجرهٔ failover را خاموش می‌کند؛ در CONNECT نگه‌داشته‌شده `open=1`, `dialing=0`, `proofs.accepted=1`, `proofs.confirmed=0` (این proof فقط «پذیرش درخواست توسط exit» است، نه تأیید مقصد) و پس از بستن `open=0` دیده شد؛ درخواست‌ها با فاصلهٔ >۱s اجرا شدند تا coalescing یک‌در‌ثانیه‌ای نمونه را پنهان نکند، و افزایش نمونه‌های سلامت با تعداد موفقیت‌ها هم‌خوان بود (B +۲، C +۱، F +۱، A صفر). **محدودیت صریح:** تعداد تماس سمت مقصد روی سرورهای ثالث قابل مشاهده نیست؛ تنها شمارش wire-level همان fixture محلی D22 است و ادعای بالاتر از «یک تونل/یک dial در سمت ما + بدنهٔ منطبق» نمی‌شود. **health (نیمهٔ گمشدهٔ A04/A06):** healthy از ۱ به ۲ و سپس ۳ رسید: B از `unknown` با نمونه‌های ۳۲→۳۴ و EWMA ۲۸۱۴→۱۷۲۵ms به `healthy`؛ E از `unknown` به `healthy` (نمونهٔ نهایی ۴۵، EWMA ۹۸۰ms)؛ D با موفقیت github به `healthy` رسید (شمارش healthy ۱→۲) و بعد با شکست pre-byte در trace به `cooling` و سپس `unknown` برگشت؛ C هم با یک downlink نمونهٔ موفق گرفت (+۱) و سپس با شکست trace سرد شد؛ F (تنها healthy اولیه، ۱۵ نمونه) با یک downlink به ۱۶ رسید و بعد با شکست trace سرد شد؛ A با شکست github بدون هیچ نمونهٔ موفق تازه ماند. مقادیر «قبل» فقط برای A/B/C نگه داشته شد و برای D/E/F گم شد؛ برای آن‌ها شاهد، گذار وضعیت است نه delta. پایان: healthy ۲ (B,E)، cooling مؤثر ۰، usable ۱۵۶، total ۱۷۶، unsupported ۲۰ = ۱۹ سرویس زنده + یک hysteria2 که در نمونهٔ ایزوله چون sidecar نصب نیست unsupported است. rerank/انتخاب خودکار دوباره اجرا نشد؛ این واحد فقط تغییر مشتق health را ثبت کرد. **مقصد تأییدنشده:** `cloudflare.com` (apex؛ فقط `www.cloudflare.com` قانون دارد) ۲۰۰ از مسیر **مستقیم** گرفت: `ip` برابر IP مستقیم، `loc=IR`/`colo=LLK`، و نمونه‌های سلامت A–E بدون تغییر → صفر دخالت exit. **exit مرده/سرد:** یک رکورد fixture از نوع trojan به `127.0.0.1:1` (پورت بستهٔ محلی) اضافه و بعد حذف شد. CONNECT به مقصد تأییدشده از این pin: **۲۰۰ و سپس بستن تونل با صفر بایت مقصد**، بدون fallback — این رفتار مستند `ProofAccepted` برای exitهای core-backed است و **۵۰۲ نیست**؛ همان pin با forwarder سادهٔ HTTP (`http://example.com/`) دقیقاً **`HTTP/1.1 502 Bad Gateway`** با صفر تماس مقصد داد، در حالی که همان مقصد مستقیم ۲۰۰ بود (پس fallback مستقیم رخ نداد). probe این exit را `refused`/`exit_unreachable` و cooling کرد (۲ شکست متوالی)؛ انتخاب دستی همان exit سردشده پذیرفته شد، چون §۲.۴ انتخاب دستی صریح cooling را مجاز می‌داند — پیام خطای `pool select` هنوز cooling را در فهرست «غیرقابل‌استفاده» می‌آورد، اما آن مسیر فقط برای invalid/unsupported/غیرقابل‌dial اجرا می‌شود؛ **ناسازگاری متنی، نه نقص رفتاری**. **churn (نیمهٔ موکول‌شده از بخش ۱):** با یک CONNECT زندهٔ pool به github از F (`open=1`, `proofs.accepted=1`) گذار targeted→all-direct نتیجهٔ `closed={count:1,pending:0}, kept=0, 0ms` و سپس `open=0` داد؛ با یک CONNECT زندهٔ **مستقیم** به example از طریق پروکسی در all-direct (`open=1`) گذار all-direct→targeted هم `closed={count:1,pending:0}, kept=0, 0ms` و `open=0` داد — مطابق جدول §۲.۶. **D22 (اختیاری، فقط fixture محلی):** دو رکورد socks5 محلی به یک origin شمارنده؛ exit اول ۱۳۹ بایت درخواست را forward کرد (origin درخواست ۱ را دید) و پیش از هر بایت پاسخ تونل را بست؛ exit دوم همان درخواست را دید (origin درخواست ۲) و پاسخ را برگرداند؛ کلاینت **فقط یک پاسخ** گرفت و exit اول cooling و دوم healthy شد → **ریسک مستند D22 واقعی است**: در پنجرهٔ pre-first-byte، failover بایت‌های درخواست را در مقصد تکرار می‌کند. این آزمون fixture است، نه pool واقعی؛ replay wire-level روی pool واقعی باز می‌ماند. **حدود:** تنها ۶ exit و ۴ مقصد اثبات شدند، نه همهٔ ۱۵۷ عضو؛ IP خروجی فقط برای B و E با trace اثبات شد و تلاش trace از C/D/F (و github از A) پیش از بایت اول شکست خورد و exit را سرد کرد (علت تعیین نشد؛ رفتار با ثبت مستند `destination_unconfirmed` و cooling هم‌خوان است و شاهدی بر نقص محصول نیست)؛ سه تلاش trace از پنج تلاش شکست خورد و این رفتار مطابق ثبت `destination_unconfirmed` است؛ بدنهٔ github canonical است نه بایتیکال؛ UDP واقعی موضوعیت ندارد چون v1 هیچ پشتیبانی UDP ندارد؛ arm64/GNOME/سایر موارد موکول‌شده دست نخوردند. **ایزولاسیون/secrets:** سرویس زنده پیش و پس `active` با همان `MainPID=2026`، `NRestarts=0`، `ExecMainStatus=0` و listenerهای ۸۳۱۷/۸۳۱۸؛ از این نمونه هیچ فرمان نویسنده‌ای به data-dir زنده فرستاده نشد (فقط کپی فقط‌خواندنی و دو خواندن `config path`/`status`)؛ state زنده در همین بازه توسط خود سرویس rewrite شد، پس hash آن نه شاهد نوشتن ما است و نه رد آن؛ پس از shutdown هیچ listener/process آزمایشی نماند؛ کپی seed، state/log ایزوله، بدنه‌ها و فایل‌های pool/rules حذف شدند و اسکن پیش از حذف روی شاهدهای fetch **۰** hit برای server/display/credential هر رکورد داد؛ شاهد باقی‌مانده فقط aggregate و fetchهای عمومی است (بدون لینک، UUID یا exit id). **HEAD پیش از commit: `1be8e9f`**؛ باینری dev/unstamped از همین HEAD با go1.27.4 و `CGO_ENABLED=0`. **نقص محصول یافت نشد؛ هیچ کد محصول تغییر نکرد.**
- **گروه ج — بخش ۱ انجام شد (۲۰۲۶-۱۱-۲۱، ارکستریتور؛ A06 کامل و A04 در بخش keep/local، بدون تغییر کد):** طبق تصمیم‌های همان روز، pool کاربر یک اشتراک **پرداختی و نیمه‌خصوصی** است (او pool خصوصی ندارد) و استفادهٔ **فقط‌خواندنی** مجاز است؛ سقف بار **یک transport probe به‌ازای هر عضو pool**، **هیچ ترافیک مقصدی** در این واحد، و churn فقط با mode switch/refresh روی نمونهٔ **ایزوله** با data-dir زیر `/tmp/opencode` و دو پورت اختصاصی. مسیر seed: CLI هیچ فرمان export ندارد، پس pool کامل از **کپی فقط‌خواندنی `state.json` سرویس زنده** (۱۷۶ رکورد، mode 0600، سپس حذف‌شده) در نمونهٔ ایزوله بار شد و مسیر import هم جداگانه با کپی فایل منبع زنده اثبات شد. **import تازه:** valid ۳، invalid ۰، unsupported ۱۰ پیش از dedupe و ۱۲ ردیف ذخیره‌شده (یک dedupe از دو رکورد unsupported طبق `dedupe_key`)؛ تفکیک ۹ ردیف unsupported ذخیره‌شده: ۶ `protocol_unsupported` (۵ ss، ۱ vmess) و ۳ `reality_not_verified` (شمارندهٔ import طبق قرارداد پیش از dedupe است و اختلاف ۱۰ با ۹ از همین‌جاست)؛ هیچ ردیفی با protocol/status تهی و هیچ رکورد غیرقابل‌dial به‌عنوان `unknown` گزارش نشد (۳ ردیف پذیرفته‌شده تا پیش از probe همان `unknown` سلامت‌اند). **pool کامل:** ۱۷۶ رکورد (۱۴۹ trojan، ۲۰ vless، ۵ ss، ۱ hysteria2، ۱ vmess) با ۱۹ unsupported: ۱۰ `engine_record_rejected`، ۶ `protocol_unsupported`، ۳ `reality_not_verified`. **`refresh --all`:** هر سه منبع یک pass؛ ۲ منبع چون فایل مبدأشان دیگر وجود ندارد fail شدند و **last-good حفظ شد**، ۱ منبع ok با ۳ رکورد valid؛ total همان ۱۷۶ ماند (قاعدهٔ A06). **transport:** ۱۵۷ عضو usable **دقیقاً ۱۵۷ probe** (۱۳ از دو batch چرخش خودکار + ۱۴۴ دستی، بدون تکرار): ۱۵۶ success و ۱ timeout (۲۰٫۰۸s)؛ توزیع latency موفق‌ها (n=۱۴۳ موفق از pass دستی؛ مدت batchهای چرخش ذخیره نمی‌شود) min ۲۰۳ms / median ۲۳۱ms / p90 ۳۸۴ms / max ۵۴۲۶ms؛ به تفکیک transport (pass دستی): ws ۱۴۱ success، raw ۱ success + ۱ timeout، xhttp ۱ success. **cooldown:** عضو timeout با ۷ شکست متوالی دقیقاً **۹۰۰s** (سقف ۱۵ دقیقه) cooling شد با reason `cooling:timeout`. **health/ranking:** tick ۳۰ ثانیه‌ای با فاصلهٔ چرخش مستند ۱۰ دقیقه مشاهده شد (یک batch ۸ در اولین tick یعنی +۳۰s و یک batch با ۵ شاهد در +~۱۰m۳۰s پس از gate)؛ cooling از ۳ به ۱ و سپس ۰ رسید فقط با normalize‌شدن cooldownهای منقضی؛ پس از pass: healthy ۱، cooling ۱، unknown ۱۵۵، unsupported ۱۹ و usable ۱۵۶؛ `pool rerank` پیش و پس از pass **همان exit سالم** را انتخاب کرد (skip از ۱۵۶ unknown + ۱۹ unsupported به ۱۵۵ unknown + ۱ cooling + ۱۹ unsupported) — **انتخاب خودکار تغییر نکرد** (artifact ترتیب کامل رتبه را ندارد و این مشاهده سطح انتخاب است)، چون transport success عمداً healthy نمی‌سازد و EWMA را به‌روز نمی‌کند (بند ۵.۳/۶.۲ قرارداد). **churn:** روی نمونهٔ pool دو دور targeted→all-direct→targeted (policy ۱۲۳→۱۲۵ و ۱۲۵→۱۲۷) بدون اتصال زنده اجرا شد و پاسخ‌های ثبت‌شده `closed=0, kept=0`اند (پاسخ ۱۲۴ پیش از بازاجرای loopback با همان نام فایل بازنویسی شد و حفظ نشد؛ ۱۲۵/۱۲۶/۱۲۷ محفوظ‌اند)؛ برای سنجش حساب registry، یک **بازاجرای ایزولهٔ بدون pool** با یک CONNECT زندهٔ **loopback** (۲۰۰ و echo، بدون هیچ ترافیک pool/بیرونی) اجرا شد: `open=1` پیش از تغییر، هر دو گذار `kept=1, closed=0` با policy ۱→۳ (artifact محفوظ) و `open=0` پس از بسته‌شدن کلاینت؛ listenerها باز ماندند. **محدودیت:** نیمهٔ closing گذار برای اتصال‌های pool در این واحد اجرا نشد، چون هیچ ترافیک مقصدی مجاز نبود؛ شاهد زندهٔ قبلی (R2/R4/R7) معتبر است و این نیمه در بخش ۲ با مقاصد تثبیت‌شده انجام شد (بالا؛ `kept=0`/`closed=1` در هر دو گذار). **یکپارچگی:** `state.json` معتبر، `schema_version=1`، ۱۷۰٬۸۰۹ بایت، مجموعهٔ کلیدهای top-level و record برابر نسخهٔ زنده، فایل‌ها mode 0600 و data-dir 0700؛ `doctor` سبز با تنها هشدار `quarantined_records` (۱۹). شاهدهای JSON (import، refresh، probe، rerank، mode/churn، doctor) حفظ شده‌اند؛ state و log طبق قاعدهٔ secret حذف شدند، پس اعداد tick، حجم/کلیدهای state، ترکیب pool و تفکیک ۱۹ unsupported، شمار ۱۲/۹ ردیف import، اعداد cooldown (۷ شکست متوالی و ۹۰۰s)، گذار cooling ۳→۱→۰، «بدون protocol/status تهی» و اسکن log **مشاهدهٔ همین اجرا** هستند و artifact برایشان باقی نمانده است. **ایزولاسیون/secrets:** سرویس زنده پیش و پس `active` با همان `MainPID=2026`، `NRestarts=0`، `ExecMainStatus=0` و listenerهای ۸۳۱۷/۸۳۱۸؛ پس از stop هیچ listener/process آزمایشی نماند، خاموشی تمیز بود و `git status` پاک؛ اسکن log ایزوله **۰** hit برای server/display name هر رکورد، **۰** scheme لینک و **۰** UUID داد و کپی state/منبع و data-dir حذف شدند. **HEAD پیش از این commit: `63e4998`** (باینری از همین HEAD با go1.27.4 و `CGO_ENABLED=0` ساخته شد؛ dev/unstamped). **باقی برای بخش ۲:** اثبات CONNECT به مقاصد (فهرست کوچک پایدار GETمحور که هماهنگ‌کننده تعیین می‌کند)، شکست TLS-pin در برابر یک endpoint عمومی، و HTTP CONNECT از خروجی عمومی اگر دقیقاً تعریف شود؛ **UDP واقعی موضوعیت ندارد** چون v1 هیچ پشتیبانی UDP ندارد؛ **wire-level replay** از فهرست گروه ج باز است و در دامنهٔ توافق‌شدهٔ این بخش ۲ نیست (نیازمند تعریف/تصمیم). **نقص محصول یافت نشد.**
- **بررسی بعد از ریستارت (۲۰۲۶-۱۱-۲۰، ارکستریتور — خواندنی فقط؛ بدون تغییر کد/سرویس/تنظیمات/داده):** به درخواست کاربر، سیستم ریستارت و سپس یکبار دستی سرویس restart شد. `git status` پاک و HEAD `5e5aa81` است. ژورنال user manager نشان میدهد یونیت `routelatch.service` بعد از بوت ۱۲:۴۳:۱۳ در **۱۲:۴۳:۲۷**، یعنی پیش از restart دستی ۱۲:۵۲:۲۰، **خودکار** شروع شد (PID ۲۰۱۴، `mode=targeted policy=117`، `sidecar.init`). وضعیت فعلی: `enabled`/`active`، `ExecMainStatus=0`، `NRestarts=0`، باینری `~/.local/bin/routelatch` و sidecar `~/.local/bin/sing-box`. `status`: targeted/policy 117، pool ۱۷۶ رکورد / ۱۵۷ usable / ۱ healthy؛ `doctor`: همهٔ controlها ok و تنها هشدار ۱۹ رکورد quarantine (مستند و NEVER dialed)؛ `desktop proxy status`: `kde supported:true applied:true` و previous recorded؛ دو لیسنر دقیقاً loopback و socket management `0600`. ژورنال بعد از بوت فقط هشدار deprecation مربوط به Xray دارد و خطای startup یا failure تازهای وجود ندارد. بدینترتیب قسمت **reboot/re-login** از R1/R7/A13 اثبات شد. **باقی (در آن تاریخ):** corrupt-state تحت systemd (فقط offline)، نشست GNOME و smoke ترافیک واقعی post-reboot (شواهد R7 معتبرند). هیچ سرویس/تنظیم/دادهای تغییر نکرد.

- **بررسی R11 (۲۰۲۶-۱۱-۱۸، ارکستریتور — تحقیق خواندنی فقط؛ بدون مجوز و بدون تغییر کد):** دو عامل مستقل وارد تقسیمشدند، یکی مسیر import/اعتبارسنجی/D-item و دیگری موتور/رانتایم. شواهد سورس: `hysteria2://` در `imports/link.go:41-46` به `unsupported`/`protocol_unsupported` و تنظیمات sing-box در `v2rayn.go:29-34,80` به `invalid` میافتد؛ نقاط تصمیم پروتکل پراکندهاند (`contract/pool.go:16-33`، `imports/{link,v2rayn,record}.go`، `engine/config.go:176-232,343-409`). Xray pinشده (`v26.11.9`، `go.mod:8`) تنها `proxy/hysteria` (هیستریا **v1**) دارد و آن outbound در `main/distro/all/all.go` ثبت نشده و outboundای به نام `hysteria2` در tree نیست → «گسترش موتور pinشده» بهتنهایی R11 را برآورده نمیکند. پشتیبانی واقعی یا رانتایم دوم (sing-box) یا مهاجرت تکموتوره میخواهد؛ جداسازی process-global دو core آزموننشده است (`spike/xray/FINDINGS.md:225`) و اسکیمای sing-box در `docs/research.md` شاهدی ندارد. **پایان تحقیق است، نه شروع R11:** تصمیم معماری + مجوز صریح کاربر اخذ نشده و D-itemها (no MITM، preservation hostname، fail-closed، quarantine) تغییرناپذیراند. آزمون/harness آینده: `internal/acceptance/a06_imports_test.go` (مالک import) و الگوی peer محلی `fixtures_test.go`/`peers_test.go`/`exit_test.go:185`.
   **تصمیم + مجوز کاربر (همان جلسه):** معماری «رانتایم دوم (sing-box) کنار Xray» پذیرفته شد — Xray فعلی برای مسیرهای اثباتشده میماند و sing-box فقط exitهای hysteria2/sing-box را هدایت میکند. D-itemها تغییرناپذیرند. **دروازهٔ قبل از کد:** مجوز sing-box (GPL-3.0?) و اسکیمای معتبر hysteria2 outbound باید از منبع رسمی تأیید شود؛ چون D20 با Apache-2.0 بسته شده، تعارض مجوز احتمالی پیش از هر تغییر کد با کاربر باز میشود.
   **نتیجهٔ دروازه (۲۰۲۶-۱۱-۱۸، دو عامل پژوهشی، منابع رسمی pinشده):** sing-box `v1.14.4` (tag ۲۰۲۶-۱۰-۲۴، commit `c005f353`) تحت **GPL-3.0-or-later** + بند ممنوعیت نامگذاری مشتقات است (`LICENSE` سورس رسمی؛ GitHub `spdx_id=NOASSERTION`) و `SagerNet/sing` هم GPL-3.0 است. در مقابل هستهٔ hysteria2 `github.com/apernet/hysteria/core/v2` در tag `core/v2.14.0` **MIT** است. طبق GPL-3.0 §5(c)/§0، جاسازی sing-box در باینری RouteLatch کل باینری را تحت GPL میبرد و با D20/Apache-2.0 و ممیزی «صفر GPL» تعارض دارد؛ ارسال sing-box بهعنوان **executable جدیگانه** (aggregate، ارتباط arm's-length از طریق socket) این تعارض را حل میکند ولی source offer + notices + رعایت بند نامگذاری و تغییر بستهٔ release را اضافه میکند. اسکیمای معتبر: outbound `hysteria2` در `option/hysteria2.go` فیلدهای `server`/`server_port`/`password`/`tls`(اجباری)/`up_mbps`/`down_mbps`/`obfs` و **بدون `transport`** دارد؛ **هیچ RPC اضافه/حذف outbound در لحظه وجود ندارد** (`daemon/started_service.proto`) → رانتایم دوم با regenerate+reload تنظیم میشود؛ handoff محلی از طریق inbound `mixed`/`socks` و حفظ hostname با حذف قواعد `resolve`؛ URI `hysteria2://`/`hy2` با پورت پیشفرض ۴۴۳ و پارامترهای `obfs`/`obfs-password`/`sni`/`insecure`/`pinSHA256`/`ech` و پهنای باند باید توسط RouteLatch تنظیم شود (از URI خوانده نمیشود). **کد هنوز ننوشته است.** **انتخاب نهایی ارکستریتور (با تفویض صریح کاربر «بهترین حالت رو انتخاب کن»، ۲۰۲۶-۱۱-۱۸):** مسیر ۱ — sing-box `v1.14.4` بهعنوان **executable جدیگانهٔ GPL-3.0** (process جدیگانه، ارتباط arm's-length از طریق inbound محلی) ship میشود؛ باینری RouteLatch Apache-2.0، LICENSE/THIRD-PARTY-NOTICES و ممیزی ۶۸ ماژول تغییر نمیکنند. تعهدات اضافی: notices/source offer GPL-3.0 + بند نامگذاری + بستهٔ release حاوی باینری دوم. مسیر ۳ (جاسازی + تغییر مجوز کل باینری) رد شد چون مخزن عمومی قبلاً تحت Apache-2.0 منتشر شده و بازپسگیری آن مجوز معتبر نیست. D-itemها دستنخوردهاند.)

- **R11 انجام شد (۲۰۲۶-۱۱-۱۹):** import `hysteria2://`/`hy2://` و outbound JSON sing-box، فیلدهای typed قرارداد، رانتایم `internal/singbox` با handoff محلی SOCKS5، و اتصال به engine/control — در commit **`84efe5e`**. انطباق GPL جدیگانه و بستهبندی در **`654cbb6`** و هارنس/اثبات ترافیک در **`8d4118b`**. شواهد: `go build ./...` و `go vet ./...` سبز؛ `go test -count=1 ./...` **۱۷/۱۷ پکیج سبز**؛ `go test -race -count=1 ./internal/engine/...` سبز؛ سلول گیتشدهٔ `RL_ACCEPT_HYSTERIA2_TEST=1 go test -count=1 -v -run TestR11Hysteria2RealTraffic ./internal/acceptance/` **pass (~۲۶s)** با باینری رسمی pinشده (archive sha256 `699a1b51…c24968` همخوان با `scripts/package.sh`)، handshake TLS واقعی loopback، echo بایتیکسان با **دقیقاً ۱ تماس مقصد**، exit مرده/نبودن sidecar → 502 با ۰ تماس و بدون direct، مقصد تأییدنشده → direct، quarantine `insecure_tls_removed`، و canary D21 غایب. بازبینی مستقل: کد `approve-with-nits` (نقص مادی نشت process sidecar + ۴ nit رفع و توسط همان بازبین تأیید)، packaging `approve-with-nits` (۴ nit رفع و تأیید)، acceptance `approve-with-nits` (بدون تغییر لازم). **باقی/آزموننشده:** فقط یک مسیر server/cert loopback؛ QUIC roaming و session طولانی آزمون‌نشده؛ (به‌روزرسانی ۲۰۲۶-۱۱-۲۱: sidecar بستهٔ منتشرشدهٔ v0.1.2/amd64 آزموده و بایت‌به‌بایت با آرشیو pin‌شده یکسان یافت شد — بخش ب/۴)؛ وضعیت CONNECT هنگام exit مرده timing-دپندنت است (۰ تماس در همهٔ اجراها ثابت، immutable payload مبنای pass). باینری آزمون در `/tmp/opencode` است؛ در خود R11 چیزی نصب/تغییر نشد و اعمال در نصب فعلی یک مرحلهٔ جداگانهٔ مجاز است.)

- **R12 فاز ۱ انجام شد (۲۰۲۶-۱۱-۱۹؛ `1743044` + اصلاح `d206130`):** طبق مجوز و تصمیم کاربر، `.deb` اولویت این فاز بود؛ `scripts/build.sh` حالا چهار معماری `amd64`/`arm64`/`riscv64`/`ppc64le` را cross-build می‌کند و `scripts/package.sh` کنار tarballها `.deb` بدون امضا با `SHA256SUMS` می‌سازد (بدون GPG/مخزن apt). کنترل: `Package: routelatch`، نسخهٔ نرمال‌شدهٔ Debian، `Architecture`، `Depends: ca-certificates` و description؛ payload ریشهٔ بسته را به `/usr` نگاشت می‌کند و postinst/service enable ندارد. نام Debian بستهٔ پاورپی‌سی `ppc64el` است. `scripts/check-package.sh` مجموعهٔ دقیق `SHA256SUMS`، metadata، control archive بدون maintainer script، مجموعهٔ دقیق payload، mode/owner و اعتبار نام معماری Debian را می‌سنجد و CI job جدید چهار cross-build + package را اجرا/اعتبارسنجی می‌کند. **شواهد:** چهار tarball و چهار `.deb` ساخته شد، `check-artifact.sh` برای amd64 و `check-package.sh` برای هر چهار معماری pass، دو بار packaging همان `SHA256SUMS` را داد، تست‌های منفی (حذف خط checksum، postinst تزریقی، فایل اضافه، mode غلط) همه fail شدند، و `go build`/`go vet`/`go test` سبز (۱۷/۱۷). بازبینی مستقل یک نقص Blocking (نام معماری Debian برای پاورپی‌سی) و یک شکاف verification یافت؛ هر دو در همین فاز اصلاح شدند. `arm64` همچنان runtime-untested و `riscv64`/`ppc64le` فقط cross-build/runtime-untestedاند؛ sidecar فقط amd64/arm64. **فاز ۲ (در آن زمان بعدی؛ سپس انجامشده — ردیف R12):** RPM؛ `exe`/Windows تا implementation-ready شدن milestone ویندوز وارد نمی‌شود. تگ/ریلیز `v0.1.0` دست‌نخورده است. **توجه:** قانون نسخهٔ Debian در این رکورد مربوط به فاز ۱ است و در فاز ۲ با نرمالسازی واحد جایگزین شد.
- **R12 فاز ۲ انجام شد (۲۰۲۶-۱۱-۱۹؛ `3839d6a` + اصلاح `505a650`):** طبق مجوز کاربر، RPM با سیاست یکسان `.deb` (بدون امضا، تنها `SHA256SUMS`) اضافه شد. `scripts/package.sh` حالا `rpm_arch_for()` (`amd64`→`x86_64`، `arm64`→`aarch64`، `riscv64`/`ppc64le` بدون تغییر)، نرمالسازی واحد نسخه (`v0.1.0-r12.2` → `0.1.0.r12.2`) و چهار اسپک RPM را کنار tarball/debها در `SHA256SUMS` ثبت میکند؛ هر اسپک Source0 را با SHA-256 پین میکند، LICENSE/NOTICE را در `/usr/share/licenses/routelatch/` و بقیه اسناد را در `/usr/share/doc/routelatch/` نصب می کند، unit استاندارد را همانند `.deb` به `/usr/bin/routelatch run` بازنویسی میکند و هیچ scriptlet یا فعالسازی سرویسی ندارد. `scripts/check-package.sh` تمام کنترلهای فاز ۱ را حفظ کرده و مجموعهٔ دقیق ۱۲ عضو `SHA256SUMS`، متادیتا/ساختار اسپک (نسخه، معماری، منبع، `%files`) و هشت تست منفی (نسخه، معماری، `%post`، digest، محل LICENSE، sidecar، حذف اسپک، حذف بازنویسی unit) را میسنجد. **شواهد:** چهار باینری، چهار tarball، چهار `.deb` و چهار اسپک ساخته شدند؛ `check-artifact.sh` برای amd64 و `check-package.sh` برای هر چهار معماری (با و بدون sidecar) pass؛ دو اجرای packaging همان `SHA256SUMS` را داد؛ `go build`/`go vet`/`go test -count=1 ./...` سبز (۱۷/۱۷)؛ YAML و shell syntax چک شدند. **بازبینی مستقل:** دور اول `Not ready` با یک نقص Important (`ExecStart` اسپک به مسیر `%h/.local/bin` اشاره میکرد) و یک nit (نرمالسازی ناقص در CI)؛ هر دو در `505a650` رفع و توسط همان بازبین **Ready** (در حدود محدودیتهای فاز) تأیید شد. **باقی/آزموننشده:** rpmbuild/rpm/rpmspec محلی نبودند و نصب نشدند؛ باینری RPM محلی ساخته/بازرسینشده و jobCI `rpm-packages` اجرا نشده؛ `arm64` cross-build/runtime-untested و `riscv64`/`ppc64le` فقط cross-build؛ sidecar فقط amd64/arm64. تگ/ریلیز `v0.1.0` دستنخورده و انتشار مجوز جدا میخواهد. **به‌روزرسانی ۲۰۲۶-۱۱-۲۱:** باینری RPM با rpm 6.0.1 ساخته/بازرسی شد، در `v0.1.1`/`v0.1.2` منتشر شد و payload `x86_64` نسخهٔ `0.1.2.8.g42b9e4e` (HEAD `42b9e4e`، پس از تگ v0.1.2) در container یک‌بارمصرف نصب/اجرا شد (ردیف اجرای payload RPM)؛ jobCI `rpm-packages` در `44682457124` سبز شد.

- **اولین ریلیز `v0.1.0` و شکست CI (۲۰۲۶-۱۱-۱۹):** تگ `v0.1.0` روی `068e9c2` ساخته و به هر دو remote push شد؛ Release عمومی در `https://github.com/m-hosseinpour/routelatch/releases/tag/v0.1.0` با سه دارایی: `routelatch-v0.1.0-linux-amd64.tar.gz` (sha256 `94d25d04…7667cf`)، `routelatch-v0.1.0-linux-arm64.tar.gz` (`7b3dca81…bd96f`) و `SHA256SUMS`. هشarchiveهای sing-box (`699a1b51…`/`436441f7…`) و `sha256sum -c` قبل از آپلود تأیید شدند. **دو اجرای CI روی `068e9c2` شکست خوردند** (`44479272981`، `44479298380`)، ولی نه به علت R11: تست `TestForeignPeerIsRejectedBeforeHandler` flakeای پیشین است. بازبینی/sورس: سرور envelopeٔ `peer_rejected`را مینویسد و بدون خواندن درخواست میبندد؛ write کلاینت با بستن رقابت میکند، `EPIPE` میدهد و `timeoutOr` آنرا به «socket not available» تبدیل میکند (دیال خود سالم بود؛ errno واقعی در CI مشاهده نشد). پیش از رفع ۵/۵۰۰۰ شکست و worktreeهای قبل و بعد از R11 سبز بودند. رفع در **`f3909b5`**: فقط خطای دیال → `ErrNotRunning`؛ کلاینت پاسخ بافرشده را حتی پس از خطای write میخواند تا ردّ peer برگردد. تشخیص socket (`Lstat` + probe خام) و تست رگرسیون اضافه شد؛ assertionها و `handler.calls==0` دستنخوردهاند. بازبینی مستقل `approve-with-nits` (کامنت منسوخ رفع شد). شواهد: `CGO_ENABLED=0 -count=200` در ۲۰ دسته (۴۰۰۰ تکرار)، race ۳۰، Full `go test ./...` ۱۷/۱۷، gofmt/vet سبز. `f3909b5` به هر دو remote push شد؛ اجرای CI جدید `44485453743` روی `f3909b5` **success** تأیید شد (هر دو job: `Build, vet and test` و `Cross-build linux/arm64` سبز). باینری Release مربوط به تگ `068e9c2` است، نه `f3909b5` — پچریلیز جداگانه در صورت درخواست کاربر لازم است.)

- **ریلیز `v0.1.1` منتشر و اصلاح شد (۲۰۲۶-۱۱-۲۰):** تگ annotated `v0.1.1` (شیء تگ `28d1cf89`) روی `2f6381430be9b39aeb736cd77566986a16354fa7` (`2f63814`) ساخته و به هر دو remote push شد. اجرای سبز CI `44682457124` روی `d443bd0` (همهٔ ۶ job شامل `rpm-packages`) مبنای اسپکها بود؛ تنها تفاوت `d443bd0..2f63814` دو خط سند است. بستهها در `DIST` ایزوله با `VERSION=v0.1.1`، `COMMIT=2f63814` و `SOURCE_DATE_EPOCH=1700000000` ساخته شدند؛ `check-artifact.sh` و `check-package.sh` pass و sidecar پینشدهٔ v1.14.4 فقط در amd64/arm64 قرار گرفت. چهار RPM باینری `routelatch-0.1.1-1.*` از اسپکهای v0.1.1 با ابزار استخراجشدهٔ rpm 6.0.1 (نصب نشده) ساخته و بازرسی شدند. **بار اول آپلود ناقص/اشتباه بود:** چهار RPM با نسخهٔ مخصوص CI یعنی `0.0.0.ci-1` و مشاهدهٔ موقت نبودن tarball riscv64 و بستههای `.deb`. پنج دارایی اشتباه (چهار RPM و `SHA256SUMS`) از همین ریلیز حذف و با RPMهای `0.1.1` و `SHA256SUMS` جدید جایگزین شدند؛ بقیهٔ آپلودها به پایان رسیدند. بررسی نهایی API عمومی ۱۷ دارایی را از نظر نام، اندازه و digest دقیقاً برابر با فایلهای محلی تأیید کرد؛ ریلیز عمومی، غیردraft و تگ روی کامیت موردنظر است. تگ/ریلیز با مجوز صریح کاربر انجام شد. جزئیات و checksumها در `release-readiness.md` است.

- **شکست `rpm-packages` در CI و رفع آن (۲۰۲۶-۱۱-۲۰):** push HEAD `bb7050e` اجرای `44680264412` را آغاز کرد؛ ۵/۶ job سبز، ولی `rpm-packages` پس از ساخت موفق `x86_64` در `rpmbuild --target aarch64` با `error: No compatible architectures found for build` شکست و run هیچ artifactای نداشت (`total_count 0`). لاگ job از Actions API خوانده و علت تأیید شد: اسپک تولیدشده دارای `BuildArch: aarch64` است. بازتولید در کانتینر disposable `ubuntu:26.04` با rpm 6.0.1 (همان نسخهٔ runner) نشان داد `BuildArch` بیگانه عامل خطاست؛ همان اسپک بدون `BuildArch` با `--target` برای چهار معماری باینری با ARCHtag درست میسازد. رفع در **`d443bd0`**: حذف `BuildArch` از اسپکها (معماری فقط از `--target`)، الزام نبودن آن در `check-package.sh` بههمراه کامنت هدف، و دو `actions/upload-artifact` (`routelatch-packages`، `routelatch-rpms`) بهعلاوهٔ `SHA256SUMS` برای RPMها. **شواهد محلی:** `sh -n` و parse YAML سبز؛ `package.sh`/`check-package.sh` برای چهار معماری pass و دو اجرا `SHA256SUMS` بایتیکسان؛ ساخت و بازرسی rpm 6.0.1 روی چهار RPM واقعی (اسپک/tarball محلی) pass. **بازبینی مستقل:** **Ready**، بدون نقص مادی؛ یک nit اختیاری (محافظ `BuildArch` در checker به حروف کوچک/بزرگ حساس است، حال آنکه tagهای RPM case-insensitiveاند) و یک مورد خارج از_scope (توضیح `BuildArch` در `packaging/README.md` کهنه است). تگ/ریلیز `v0.1.0` دستنخورده. **اجرای CI جدید `44682457124` روی `d443bd0` با `conclusion=success` تمام شد:** هر شش job (`Build, vet and test`، سه cross-build، `packages` و `rpm-packages`) success؛ دو artifact بارگذاری شد: `routelatch-packages` (tarball/deb/spec/SHA256SUMS) و `routelatch-rpms` (چهار RPM همراه SHA256SUMS؛ دروازهٔ `[ "$count" -eq 4 ]` در job سبز است).

- **رفع ارجاع‌های کهنه و سخت‌ترکردن محافظ `BuildArch` (۲۰۲۶-۱۱-۲۱، ارکستریتور):** `docs/README.md` حالا انتشار `.deb`/اسپک/RPM باینری را در `v0.1.1` و `v0.1.2` (هر کدام ۱۷ دارایی) ثبت می‌کند؛ `packaging/README.md` توضیح `BuildArch` را با کد فعلی هم‌راست کرد (بدون `BuildArch`، معماری فقط از `rpmbuild --target`، و علت خطای «No compatible architectures found for build») و ادعاهای کهنهٔ «CI اجرا نشده/فقط CI» و «منتشر نشده» را اصلاح کرد. در `scripts/check-package.sh` محافظ `BuildArch` حالا case-insensitive و با فاصلهٔ ابتدایی/اطراف و جداکنندهٔ `:` یا `=` تطبیق می‌دهد؛ هیچ کنترل دیگری تغییر نکرد. **شواهد:** `sh -n` سبز؛ `check-package.sh` روی artifactهای واقعی v0.1.2 در `/tmp/opencode/routelatch-v0.1.2-dist` pass؛ چهار اسپک صحیح pass و اسپک‌های ساختگی `BuildArch: x86_64`، `buildarch:x86_64`، `BUILDARCH = x86_64`، `  BuildArch : aarch64`، تب/`=` و `BuildArch` تنها همه با پیام روشن fail شدند؛ checker قبلی حالت‌های lowercase/`=`/indented را pass می‌کرد؛ ردیف‌های وضعیت RPM در همین پلن هم که «باینری: CI فقط» می‌گفتند اصلاح شدند. بازبینی مستقل: **Ready with nits**، بدون نقص مادی در این تغییر؛ nit باقی‌مانده (ادعای «not published» در `README.md` ریشه) پیش‌موجود و خارج از دامنهٔ این بست بود.

- **نسخهٔ لینوکسی پیاده و محلی آزموده است:** `internal/*` و `cmd/routelatch` کامل‌اند؛
  T1 (شواهد هسته)، T2 (قراردادها)، T3/T4/T5 (مسیر، pool، پیشنهادها/مدیریت) و بخش
  کدِ T6 (unit/launcher/desktop adapter/بسته‌بندی) انجام شده‌اند.
- **R5 و R6 انجام شدند:** وضعیت مشتق‌شدهٔ undialable حالا صرف‌نظر از status ذخیره‌شده
  (`unknown`، `healthy`، `cooling` منقضی/زنده، `unsupported`/`engine_record_rejected`)
  در view/status/`doctor` به `unsupported` با دلیل importer تبدیل می‌شود، بدون بازنویسی
  state و با شمارش‌های هم‌خوان؛ ترنسپورت‌های WS، gRPC و XHTTP روی TLS با peer محلی
  واقعاً end-to-end آزموده شدند.
- **R3 انجام شد (`7792cac`):** D20 با **Apache-2.0** بسته شد. `LICENSE` (متن کامل)،
  `NOTICE` و `THIRD-PARTY-NOTICES.md` (۶۸ ماژول و ۶ کامپوننت embedشده) اضافه شدند و
  ممیزی واقعی build در `docs/licensing.md` ثبت است: `go list -deps` برای amd64/arm64 و
  `go version -m` روی باینری هر دو ۶۸ ماژول یکسان دادند، `go mod verify` سبز بود،
  صفر مجوز ناشناخته و هیچ GPL/AGPL به‌عنوان مجوز ماژول. سه ماژول MPL-2.0 به‌صورت
  dependency بدون تغییر (هیچ فایل سورس MPL تغییر نکرده) و `juju/ratelimit` با
  LGPL-3.0، استثنای صریح لینک استاتیک و متن GPL-3.0 در notices. بسته‌بندی حالا
  `LICENSE`/`NOTICE`/notices/`docs/licensing.md`/`go.sum` را در
  `share/doc/routelatch/` می‌گذارد و `internal/licensing` drift بین `go.mod` و
  notices را آفلاین می‌گیرد. checks: `go build ./...`، `go vet ./...` و
  `go test -count=1 ./...` سبز (acceptance: 112.8s); ساخت بسته در یک کپی ایزوله
  بررسی شد و هر سه فایل را حمل می‌کند.
- **R1 انجام شد (`e168512`، `b5b155e`، `5f293e8`، `596529f`) با مجوز صریح کاربر:**
  unit واقعی `systemd --user` نصب و lifecycle آن اجرا شد (enable/start/restart/stop،
  MainPID عوض شد، `ExecMainStatus=0`، `status`/`doctor` روی process تحت manager پاسخ دادند،
  `/proc/PID/exe` باینری نصب‌شده بود). دو listener فقط loopback، socket کنترل `0600` در
  dir `0700`، state/log `0600`. port collision واقعی: `ExecMainStatus=6`، `NRestarts=0`،
  listener بیگانه دست‌نخورده، CLI exit 3، بدون fallback؛ `kill -9` → restart در ~۲s،
  `state.json` بایت‌به‌بایت سالم، مقصد تأییدشده همچنان از exit نشست (بدون direct پنهان)
  و با exit خاموش 502 با ۰ تماس. اجرای دوم exit 4 و loop شروع exit 7 با `StartLimitBurst`.
  **دو نقص واقعی که همین آزمون گرفت و رفع شد:** پیام collision و رد exit 7 توسط سقف
  ۱۲۰ رون display بریده می‌شدند. harness گیت‌شدهٔ `TestA13SystemdUserLifecycle`
  (`ROUTELATCH_SYSTEMD_TEST=1`) همین جریان را روی داده/پورت ایزوله اجرا می‌کند.
  **ماشین بازگردانده شد:** unit متوقف/حذف، پورت‌ها آزاد، هیچ سرویس/تنظیم دیگری تغییر
  نکرد و هیچ‌چیز نصب‌شده نماند. **reboot/re-login (۲۰۲۶-۱۱-۲۰) اثبات شد؛ corrupt-state زیر systemd در ۲۰۲۶-۱۱-۲۱
  با unit موقت انجام شد (ب/۵).** A01 در ۲۰۲۶-۱۱-۲۱ با شهادت کاربر بسته شد (حذف build محلی از این ماشین و نصب `.deb` منتشرشدهٔ `v0.1.2` که طبق انتظار کار کرد)؛ ما محیط پاک را خودمان نیازمودیم.
- **R2 انجام شد (`72835fc`) روی KDE Plasma واقعی:** آداپتر `kwriteconfig6`/`kioslaverc` استفاده شد و
  سرویس `systemd --user` متغیرهای نشست را درست دید (`XDG_CURRENT_DESKTOP=KDE`)؛ daemon از
  shell لخت `supported:false` و `set` exit 7 می‌دهد (حالا مستند). set واقعی روی OS نوشت
  (http/https و socks به پورت‌های routelatch، `ProxyType=1`) و مقدار قبلی را ثبت کرد؛
  restore با **diff بایت‌به‌بایت** به snapshot برگشت و marker `applied:false` شد؛ ویرایش
  دستی کاربر (`:1099`) حفظ شد و `user_modified:[httpProxy]` گزارش شد؛ سرویس خاموش
  **fail closed** بود (۰ تماس مقصد، بدون direct پنهان)؛ `kill -9` → restart ~۲s با state
  سالم و عبور ۲۰۰. **نقص رفع‌شده:** `status` با نشانگر کهنه بازهم مالکیت را ادعا می‌کرد؛
  `Conflicts`/`conflict`/`notice`، ترتیب restore، گزارش marker خراب و خواندن OS بیرون از
  قفل اضافه شد. `TestA11DesktopProxyLifecycle` (گیت `ROUTELATCH_DESKTOP_TEST=1`) زنده pass شد.
  **اجرا نشد:** نشست واقعی GNOME؛ `ftpProxy`/`Authmode` طبق设计中 مدیریت نمی‌شوند.
- **R4 انجام شد (`766edcd`، `da333fe`) با اشتراک پرداختی نیمه‌خصوصی کاربر (او pool خصوصی ندارد؛ فقط‌خواندنی، هیچ secret در repo/گزارش):**
  نمونهٔ قطعی ۴ لینک (۲ trojan + ۲ vless، ۴ سرور) از pool با ۱۶۵ خط؛ import → ۳ valid و
  ۱ `unsupported`/`engine_record_rejected` (VLESS عمومی بدون TLS، مستندشده)؛ `refresh --all`
  شکل را حفظ کرد؛ transport ۳/۳ موفق ۲۷۴–۳۹۴ms؛ یک exit با `bytes_down=1` مدرک egress داد و
  دو تای دیگر `destination_unconfirmed` بدون cooling؛ targeted یک درخواست کنترل‌شده →
  CONNECT 200، پاسخ HTTP/2 200 با body بایت‌یکسان، **۱ تماس مقصد**، IP خروجی ≠ IP مستقیم؛
  exit مرده/مسدود → 502 «exit unreachable» با ۰ افزایش شمارنده و بدون fallback (ادعای تاریخی همان آزمون؛ §۲.۱/§۲.۳: مسیر core-backed با CONNECT می‌تواند ۲۰۰ بدهد و پیش از بایت مقصد ببندد — شاهد بخش ۲)؛ all-direct و
  stopped مطابق قرارداد؛ grep اختصاصی D21: صفر hit برای مقصد در state/log/CLI. **نقص رفع‌شده:**
  شواهد downlink ترافیک واقعی به health نمی‌رسید (`pool.RecordUsage` مرده بود و exit سالم
  `unknown` می‌ماند) — فرانت‌اند حالا اولین بایت downlink را به یک نمونهٔ coalesced تبدیل می‌کند
  و probeها wrap نشده‌اند. **باقی:** مقاصد دلخواه VLESS/Trojan، پایداری
  طولانی‌مدت/churn و همهٔ اعضای pool اثبات نشده؛ state/کپی حاوی secret حذف شد.
- **R7 انجام شد — استفادهٔ واقعی (بدون تغییر کد):** unit ماندگار نصب و `enable --now` شد
  (`~/.local/bin/routelatch`، فقط `127.0.0.1:8317/8318`، socket `0600`)؛ pool با ۱۶۵ خط
  → ۱۵۵ پذیرفته (۱۴۹ Trojan + ۵ VLESS) و ۱۰ `engine_record_rejected`؛ **۳۴ دامنه از لیست
  کاربر → ۳۴ rule دقیق**، mode `targeted`؛ پروکسی دسکتاپ KDE روی 8317/8318 تنظیم و
  مقدار قبلی با `desktop proxy restore` قابل بازگشت است. سه بررسی واقعی: مقصد تأییدشده از
  exit (۱ تماس، IP خروجی ≠ مستقیم)، مقصد غیرتأییدشده direct، exit مرده → 502 بدون direct (ادعای تاریخی؛ رفتار به proof class و مسیر وابسته است — §۲.۱/§۲.۳ و بخش ۲).
  **شروع در login و ریستارت واقعی (۲۰۲۶-۱۱-۲۰) اثبات شد** (رکورد بالا).
- **R8 انجام شد (`9061d92`–`13d0ea0`، merge `e098ceb`):** README عمومی انگلیسی با وضعیت
  واقعی، CI (build/vet/test + cross-build arm64)، `CONTRIBUTING`/`SECURITY`/templateها،
  `.gitignore`، بستهٔ release قابل‌بازتولید با checksum/stamp/source offer و
  `docs/release-readiness.md`. اسکن کل تاریخچه (۴۳ commit): **۰ لینک/UUID/token/pool blob
  یا IP خصوصی**؛ تنها یافته یک مسیر `/home/...` در اویانس `spike/` بود که در tree پاک شد
  ولی در تاریخچه می‌ماند. نام: `routelatch.com` یک SaaS نامرتبط است؛ بقیهٔ registryها آزاد →
  نگه‌داشتن نام با تمایز، و بررسی رسمی کلاس ۹/۴۲ پیش از معرفی.
- **R10 انجام شد (`c1a98f9`, `cbc6a87`, `3425c3f`) با مجوز صریح کاربر:** failover پیش از
  ۲۰۰ در CONNECT — بایتهای کلاینت تا اولین بایت مقصد به exit متعهد نمیشوند؛ مرگ تانل
  پیش از داده روی حداکثر ۳ exit خودکار بافر ۶۴ KiB را امتحان میکند و پاسخ فقط از exit
  موفق میرسد. پین دستی فقط ۱ تلاش دارد و جایگزین نمیشود؛ HTTP ساده و SOCKS5 تغییری
  نکردهاند. ریسک پذیرفتهشدهٔ تکرار بایت در D22 ثبت شد. **شواهد زنده:** ۱۶/۳۰ →
  ۹۲/۱۰۰ و آخرین smoke ۱۹/۲۰؛ `-race` پکیجهای frontend/conns/pool/control سبز و fd
  پس از exhaustion به baseline برگشت. باینری نصب و سرویس روزمره restart شد (دو fetch واقعی ۲۰۰).
- **تنظیم محیط کاربر (خارج از repo):** سرور MCP playwright اکنون مستقیم به RouteLatch
  (`--proxy-server=http://127.0.0.1:8317` + متغیرهای proxy) اشاره میکند و wrapper قدیمی
  ۱۰۸۰ برای آن حذف شد؛ تانل ۱۰۸۰ و سایر سرورها دستنخوردهاند. backup پیکربندی در
  `/tmp/opencode/opencode-config-backup.*` و JSON validate شد.
- **انتشار عمومی (`3cb7bd7`) انجام شد:** تاریخچه با `git-filter-repo` در کپی کاری بازنویسی
  شد تا مسیر ماشین `/home/...` در چهار فایل `spike/` پاک شود؛ ۵۶ commit و درخت HEAD完全
  یکسان ماند، نویسندهها/trailerها دستنخورده و اسکن مجدد ۴۹۰ blob فقط همان مسیر را نشان
  داد. backup کامل در `/tmp/opencode/routelatch-backup-pre-rewrite` نگه داشته شد.
  `origin`=forgejo و `github`=GitHub، هر دو push شدند و heads برابر HEAD محلیاند؛
  GitHub توسط API عمومی (`private:false`) تأیید شد. tag/release ساخته نشد.
- **تنظیمات میزبان خارج از repo:** علاوه بر playwright MCP، drop-in سرویس
  `opencode.service.d/proxy.conf` هم از ۱۰۸۰ به ۸۳۱۷ و `routelatch.service` تغییر کرد؛
  NO_PROXY برای API مدل حفظ شد. اثر env تا restart آن سرویس اعمال نمیشود (برای جلوگیری
  از قطع جلسه فعلی restart نشد).
- **شاهد پذیرش (snapshot تاریخی، HEAD آن زمان `e098ceb`):** `go test -count=1 -v ./internal/acceptance/` →
  **۲۱۵ شاهد `PASS`، ۰ شکست و ۱۳ `NOTE`** (اجراهای گیت‌شده/غیرقابل‌اجرا، نه pass
  جعلی)، ~۱۱۶s؛ ۱۶/۱۶ پکیج `go test -count=1 ./...` سبز. `go build ./...`،
  `go vet ./...` و tree پاک. بستهٔ release روی همین HEAD از یک export پاک ساخته و
  تأیید شد (`routelatch-e098ceb-linux-amd64/arm64`، stamp هم‌خوان BUILD-INFO،
  `sha256sum -c` OK)؛ بسته فقط از tree پاک ساخته شود، چون stamp با tree dirty
  `-dirty` می‌شود. پایه ۲۰۸ بود؛ R10 شش assertion اضافه کرد و عدد ۲۱۵ توسط همان worker تأیید شد.
- **چک سلامت مجدد ۲۰۲۶-۱۱-۲۰ (ارکستریتور، HEAD `db6a50f`):** toolchain Go در محیط نصب نبود؛ نسخهٔ رسمی `go1.27.4` (sha256 `7226736c…b24840` تأییدشده با `go.dev/dl/?mode=json`) بهصورت موقت و بدون نصب سیستمی از آینهٔ `mirrors.aliyun.com` در `/tmp/opencode/gotool` استخراج و با `GOROOT`/`PATH`/`GOTOOLCHAIN=local` اجرا شد. شواهد: `gofmt -l $(git ls-files '*.go')` خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./...` **۱۷/۱۷ پکیج ok** (acceptance ۱۱۹.۸s؛ مجموع ~۲:۰۱)، ۰ FAIL؛ `go test -count=1 -v ./internal/acceptance/` → **۲۲۲ شاهد `PASS`، ۱۳ `NOTE`، ۰ شکست** (۱۱۴.۲s). عدد ۲۱۵ مربوط به HEAD قدیمی `e098ceb` است و شامل اضافات R11/R12/v0.1.2 نمیشود؛ ۲۲۲ هم مخصوص همین HEAD `db6a50f` است و snapshot تازهٔ `15d2acb` جداگانه در «وضعیت فعلی» ثبت شد. هیچ کد/سرویس/تنظیم میزبان تغییر نکرد؛ فقط مستندات رکورد بهروز شدند.
- **بازبینی مستقل:** قراردادها (دو دور)، هر واحد پیاده‌سازی، پذیرش، کل تغییر
  (`1416c32..HEAD`)، D21، تغییر ادغام‌شدهٔ R5+R6، R3 (دو دور: embedded notices و
  attribution)، R1، R2 (approve-with-findings → یافته‌های مادی رفع) و R4 (approve؛ دو
  یافته بسته، دو nit غیرمسدودکننده) verdict مثبت گرفتند.
  یافته‌های مادی (F1–F8، bypass وضعیت `cooling`/`healthy`، بریده‌شدن پیام collision،
  holderهای جاافتاده و کامپوننت‌های embedشده، ادعای مالکیت کهنه در desktop status، و
  نرسیدن شواهد downlink واقعی به health) رفع و بازبینی شدند. هیچ یافتهٔ باز
  مسدودکننده‌ای ثبت نشده است.
- **تصمیم‌های کاربر ثبت‌شده:** دروازهٔ handshake (تأیید واقعی هر جا ممکن + پذیرش صریح
  VLESS/Trojan)، ماتریس amd64/arm64 با GNOME/KDE، D21 (هیچ مقصدی در هیچ لاگ/فایل
  ثبت نشود؛ پیشنهادها فقط در حافظه)، مجوز **Apache-2.0** (D20/R3)، و مجوز نصب سرویس
  برای R1. برای R4 اجازهٔ استفادهٔ خواندنی از pool محلی کاربر (بیرون از repo)
  داده شده است؛ آن مسیر و هیچ لینک/credential آن نباید در repo،
  fixture، لاگ یا گزارش ثبت شود.

### کارها، به ترتیب و با وضعیت مجوز

| # | کار | نتیجهٔ متناظر | مجوز لازم؟ |
| --- | --- | --- | --- |
| R1 | **انجام شد** (`e168512`, `b5b155e`, `5f293e8`, `596529f`): unit واقعی `systemd --user` نصب و lifecycle آن اجرا شد — enable/start/restart/stop، `ExecMainStatus=0`، `/proc/PID/exe` باینری نصب‌شده، دو listener فقط loopback، socket کنترل `0600` در dir `0700`؛ port collision واقعی با `ExecMainStatus=6`/`NRestarts=0`/CLI exit 3 و بدون fallback؛ `kill -9` → restart ~۲s با `state.json` سالم و بدون direct پنهان (exit خاموش → 502 با ۰ تماس)؛ اجرای دوم exit 4 و loop شروع exit 7. دو نقص بریده‌شدن پیام رفع شد و `TestA13SystemdUserLifecycle` (گیت `ROUTELATCH_SYSTEMD_TEST=1`) اضافه شد. **ماشین به وضعیت قبل بازگشت و هیچ چیزی نصب نماند. reboot/re-login (۲۰۲۶-۱۱-۲۰) اثبات شد؛ corrupt-state زیر unit موقت در ۲۰۲۶-۱۱-۲۱ انجام شد (ب/۵).** | A13 (اثبات واقعی) و مسیر نصب A01 | انجام شد با مجوز شما |
| R2 | **انجام شد** (`72835fc`) روی KDE Plasma واقعی: آداپتر `kwriteconfig6`/`kioslaverc`، set واقعی روی OS، ثبت مقدار قبلی، restore با **diff بایت‌به‌بایت** به snapshot، ویرایش دستی کاربر حفظ و `user_modified` گزارش شد، سرویس خاموش **fail closed** (۰ تماس مقصد)، `kill -9` → restart ~۲s با عبور ۲۰۰. نقص ادعای مالکیت کهنه در `status` رفع شد؛ `TestA11DesktopProxyLifecycle` (گیت `ROUTELATCH_DESKTOP_TEST=1`) زنده pass شد. **اجرا نشد:** نشست واقعی GNOME؛ `ftpProxy`/`Authmode` طبق تصمیم مدیریت نمی‌شوند | A11 (KDE) | انجام شد |
| R3 | **انجام شد** (`7792cac`، اصلاحیه‌های notices/attribution `4e0dde6`، `61604c5`): D20 با Apache-2.0 بسته شد؛ `LICENSE`/`NOTICE`/`THIRD-PARTY-NOTICES.md` و ممیزی ۶۸ ماژول و ۶ کامپوننت embedشده (amd64+arm64، `go version -m` هم‌خوان) اضافه شدند. صفر مجوز ناشناخته؛ MPL-2.0 فقط dependency بدون تغییر؛ LGPL-3.0 با استثنای لینک استاتیک و متن GPL-3.0؛ جزئیات و محدودیت‌ها در `docs/licensing.md`. **باقی A14:** source offer برای MPL، بستهٔ سورس/انتشار و بازبینی امنیت/نام — بیرون از این تصمیم | A14 (بخش مجوز/ممیزی) | انجام شد — تصمیم شما ثبت شد |
| R4 | **انجام شد** (`766edcd`, `da333fe`) با اشتراک پرداختی نیمه‌خصوصی کاربر (او pool خصوصی ندارد؛ فقط‌خواندنی؛ هیچ secret در repo/گزارش): نمونهٔ ۴ لینک از ۱۶۵ خط، import ۳/۳ valid + ۱ `engine_record_rejected` مستند، transport ۳/۳ و health/ranking اندازه‌گیری‌شده، یک درخواست targeted با CONNECT 200 و **۱ تماس مقصد** و IP خروجی ≠ مستقیم، exit مرده → 502 بدون fallback (ادعای تاریخی همان آزمون؛ رفتار به proof class و مسیر وابسته است — §۲.۱/§۲.۳ و بخش ۲)، all-direct/stopped مطابق قرارداد، و grep D21 بدون هیچ hit مقصد. نقص «شواهد downlink واقعی به health نمی‌رسید» رفع شد. **باقی:** مقاصد دلخواه، churn/طولانی‌مدت، و همهٔ اعضای pool | A04/A06 (ردیف عمومی، اثبات محدود) | انجام شد |
| R5 | **انجام شد** (`640f83c`, `5d328a6`): مسیر import هرگز `unknown` نمی‌سازد (http → `unsupported`/`http_exit_not_verified`، scheme ناشناس → `unsupported`/`protocol_unsupported`) و view/status حالا رکورد undialable را **صرف‌نظر از status ذخیره‌شده** جز `invalid` مشتق می‌کند. `pool list`، `status` و `doctor` از یک مالک واحد (`EffectiveStatus`) می‌خوانند، state بازنویسی نمی‌شود و رکورد پیش از هر dial/probe رد می‌شود. **Residual پذیرفته‌شده:** protocol تهی/صفر عمداً دست‌نخورده است؛ semantics پروتکل‌های پشتیبانی‌شده با تنظیمات قابل dial تغییر نکرده (رکورد gecko بدون رمز obfs بعداً زیر همین قاعده مشتق شد — «تصمیم‌های باز»)؛ اولین tick چرخش ۳۰ ثانیه‌ای اکنون در سلول گیت‌شدهٔ long-reuse مشاهده می‌شود ولی چرخهٔ کامل ۱۰ دقیقه‌ای در acceptance درایو نمی‌شود؛ `SyncStatuses` پس از فرمان تغییردهنده ممکن است cooldown منقضی را به `unknown` نرمال کند (bookkeeping قبلی، نه نوشتن مشتق‌سازی) | A06/§5 (کیفیت گزارش) | نه |
| R6 | **انجام شد** (`a69ae1e`): WS/TLS، gRPC/TLS (`h2`) و XHTTP/TLS (`h2`) با exit pin‌شدهٔ محلی، rule، `pool select` و CONNECT به peer loopback واقعاً آزموده شدند (هر سلول دقیقاً ۱ درخواست مقصد و پاسخ بدون تغییر)؛ pin غلط ۰ داده به مقصد می‌فرستد و سرویس بالا می‌ماند. **خارج از v1، نه آزمون‌نشده:** REALITY/ECH، mKCP، HTTPUpgrade و mux/XUDP پشتیبانی نمی‌شوند و h3 در آن زمان به‌دلیل سیاست no-UDP/QUIC کنار گذاشته شد (R43-3 بعداً فقط gap ثابت UDP روی XHTTP را برای رکوردهای flow-empty VLESS/Trojan برداشت (flow Vision gap ماند)؛ H3/TCP از قبل با ALPN رکورد بود و این batch آن را تغییر نداد؛ بخش «تفکیک محدودیت‌ها»). **reuse طولانی‌مدت انجام شد (۲۰۲۶-۱۱-۲۱):** سلول گیت‌شدهٔ `RL_ACCEPT_LONG_REUSE_TEST=1` روی WS/TLS: ۳ درخواست در ۳۲٫۰s با شکاف بی‌کار ۳۰٫۰s، ۱ اتصال مشتری که کل پنجره زنده ماند و هر سه درخواست را حمل کرد، ۱ درخواست مقصد در هر تلاش، بدون تحویل direct (نام fixture روی host resolve نمی‌شود؛ ۱ اتصال مقصد)؛ اولین probe سلامتِ زمان‌بندی‌شده (بررسی tick ۳۰s؛ چرخهٔ بعدی ۱۰ دقیقه) یک اتصال کوتاه‌عمر جدا با ۰ تماس مقصد ساخت | T1/T4 دقت ادعا | نه |
| R7 | **انجام شد — استفادهٔ واقعی و ماندگار:** نصب unit و `enable --now`، pool کاربری import شد، ۳۴ قاعده برای دامنه‌های کاربر، mode `targeted`، پروکسی دسکتاپ KDE روی RouteLatch با مسیر بازگشت. سه بررسی واقعی (approved→exit، unapproved→direct، exit مرده→502) pass — این ردیف تاریخیِ همان آزمون است؛ رفتار CONNECT با exit core-backed به proof class وابسته است (§۲.۱/§۲.۳) و جزئیات بخش ۲ در «وضعیت فعلی» آمده. **شروع در login و reboot (۲۰۲۶-۱۱-۲۰) اثبات شد** | A11/A13 در استفادهٔ واقعی + تجربهٔ dogfood | انجام شد با مجوز شما |
| R8 | **انجام شد (`e098ceb` merge):** README/CI/فایل‌های عمومی، بستهٔ release با checksum/stamp/source offer، اسکن تاریخچه (پاک)، بررسی نام، `docs/release-readiness.md`. | آمادگی انتشار | انجام شد؛ push بعداً با مجوز کاربر انجام شد |
| R10 | **انجام شد (`c1a98f9`, `cbc6a87`, `3425c3f`):** failover CONNECT پیش از ۲۰۰ با سقف ۳ exit و بافر ۶۴ KiB، پین دستی تکـتلاش، بدون direct و بدون تغییر HTTP ساده/SOCKS5؛ ۱۶/۳۰ → ۹۲/۱۰۰ و smoke ۱۹/۲۰؛ نصب و restart سرویس روزمره | A02/A03/D22 | انجام شد |
| R11 | **انجام شد (`654cbb6`، `84efe5e`، `8d4118b`):** پشتیبانی واقعی hysteria2/sing-box با رانتایم جدیگانه sing-box `v1.14.4` کنار Xray — import، فیلدهای قرارداد، handoff محلی SOCKS5، انطباق GPL/بستهبندی، و اثبات ترافیک واقعی (۱ تماس مقصد، fail-closed با ۰ تماس، D21). obfs salamander/gecko با ترافیک واقعی اثبات شد (`internal/acceptance/r11_obfs_test.go`). sidecar بستهٔ منتشرشدهٔ v0.1.2 (amd64) آزموده شد (بخش ب/۴). **باقی (کار باز v1):** session طولانی؛ QUIC roaming در repo قابل بازتولید نیست (نیازمند تغییر مسیر/اینترفیس واقعی) | D07/A06/A08 (گسترش دامنه) | انجام شد با تصمیم معماری + مجوز کاربر |
| R12 | **انجام شد (فاز ۱: `1743044` + `d206130`؛ فاز ۲: `3839d6a` + اصلاح `505a650`):** `.deb` بدون امضا و اسپک RPM (`amd64`→`x86_64`، `arm64`→`aarch64`، `riscv64`، `ppc64le`→Debian `ppc64el`) در چهار معماری، هرکدام با سطر `SHA256SUMS`؛ نسخهٔ واحد (`0.1.0.r12.x`) دقیقاً در فیلد Version هر دو قالب. باینری RPM از همین اسپک‌ها با rpm 6.0.1 ساخته/بازرسی و در `v0.1.1`/`v0.1.2` منتشر شد؛ payload `x86_64` نسخهٔ `0.1.2.8.g42b9e4e` (HEAD `42b9e4e`، پس از تگ v0.1.2) در container یک‌بارمصرف نصب و اجرا شد (ردیف اجرای payload RPM)؛ jobCI `rpm-packages` هم همهٔ چهار RPM را می‌سازد/بازرسی می‌کند. متادیتا/payload/اسپک/checksum توسط `check-package.sh` آزموده و تست منفی gate RPM اجرا شد | A01/A14 (توزیع) | فاز ۱ و ۲ با مجوز کاربر؛ Windows `exe` خارج ازScope |
| نام کوتاه `rlch` | **انجام شد (`e181733`؛ CI `45037281497` سبز):** symlink نسبی `rlch -> routelatch` در tarball/`.deb`/RPM، بدون تغییر نام اصلی یا `ExecStart`؛ gate در `check-package.sh` و CI؛ مستندات D25/§۷.۱/README/بسته‌بندی؛ بازبینی مستقل **Ready with nits** و nitها اعمال شدند؛ باینری RPM در job `rpm-packages` ساخته و بررسی شد | D25/A10/A14 | درخواست کاربر |
| R13 | **R13-A..F انجام شد (۲۰۲۶-۱۱-۲۳/۲۴؛ F: verdict Ready):** D26 برای app/tray، `run --headless`، `autostart` و systemd user service opt-in؛ R13-A tray pin، R13-B runtime، R13-C autostart، R13-D service، R13-E حذف unit/مستندات/migration، R13-F acceptance/review. smoke واقعی KDE app/tray PASS؛ full tests **۲۷۴ PASS/۰ FAIL/۱۵ NOTE** و package checks pass؛ یافته‌های بازبینی نهایی (tray error mapping، marker repair) در `2f1e60d` رفع و بازبینی متمرکز **Ready** شد | A13/A15 | اجرای tray واقعی با data-dir ایزوله انجام شد؛ نصب/rollback واقعی service، reboot و کلیک Quit آزمون‌نشده |
| R14 | **انجام شد (۲۰۲۶-۱۱-۲۵؛ اولین ریلیز ساخته‌شده در CI):** `.github/workflows/release.yml` روی تگ annotated `v*` هر ۱۷ دارایی را در CI می‌سازد/تأیید می‌کند و draft→verify→public منتشر می‌کند؛ dry-runهای سبز `45397329232`/`45400769014`/`45422318159`/`45463989732` و شکست کنترل‌شدهٔ `45399453678` در واحد (a) ثبت‌اند. تلاش‌های ۱ و ۲ در gate annotated شکست خوردند و تلاش سوم draft ساخت ولی verify با endpoint تگ برای draft (404) شکست خورد؛ رفع idمحور/یادداشت‌ها در `d14da10` بازبینی مستقل **Ready with findings** (بدون یافتهٔ مسدودکننده) شد. draft `457460945` با مجوز کاربر حذف و نبود Release/draft با listing احرازشده تأیید شد؛ تگ تازه `v1.0.1` (شیء `4462cc86`) روی `d14da10` با CI سبز `45517940277` و `Release` `45521099138` (job انتشار `138895476159`) منتشر شد: Release عمومی `v1.0.1` (id `457516096`) با ۱۷ دارایی، digests منطبق با `SHA256SUMS` و body برابر پیام تگ. **محدودیت‌های شناخته‌شده:** پنجرهٔ create→id می‌تواند draft یتیم بگذارد؛ `check` صفحه‌بندی را با `per_page=100` فرض می‌کند؛ مسیر fail/cleanup فقط stub شده؛ `workflow_dispatch` اجرا نشده؛ flakiness گاه‌به‌گاه step `Test` مشاهده شد. | A14 (انتشار) | مجوز صریح ۲۰۲۶-۱۱-۲۵ |
| R15 | **R15-0 تا R15-H انجام شدند؛ v1.1.0 منتشر شد (۲۰۲۶-۱۱-۲۶):** سطح کنترل tray (D28/A16) با منوی کامل runtime، confirmation دو مرحله‌ای، job/refresh، `restart-engine` سطح process، `Terminal menu` و صفحه‌بندی pool/rules؛ R15-A شاهد منو/زیرمنو/تغییر زنده روی Plasma 6.6.7 را ثبت کرد (شکاف: Wayland/GNOME و دو اسکرین‌شات)، R15-B0 فیلد `resume_requires_restart` را با تست/بازبینی Ready اضافه کرد، R15-B بستهٔ model/controller `internal/trayui` را با تست‌های fake caller/control server و race پیاده کرد و R15-C restart سطح process را با generation/token و بازبینی lifecycle Ready گذراند و R15-D1 binder/runner با backend ساختگی و تست‌های idempotent/race/leak را با بازبینی Ready پیاده کرد و R15-D2 اتصال واقعی deedles/lifecycle/notifier و اجرای KDE gated را با بازبینی Ready گذراند و R15-E منوی pool را audit و دو انحراف ترتیب label/سقف را رفع کرد و R15-F rules/proposals را audit و یک قاعدهٔ availability را یکسان کرد و R15-G1 سطح desktop/diagnostics/data/settings را با چهار اصلاح تکمیل کرد و R15-G2 Terminal menu/Quit را واقعی و audit کرد و R15-H پذیرش/مستندات/بازبینی نهایی را با یک رفع race و شاهد D-Bus/D21 گذراند. هیچ تنظیم میزبان/سرویس تغییر نکرد. **انتشار:** تگ annotated `7abe9704…` روی `532c169` (هر دو remote)؛ CI سبز `45796357850`؛ `Release` `45800238447`؛ Release عمومی id `459257636` با ۱۷ دارایی. | A16 | مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ |
| انتشار | **انجام شد (`3cb7bd7` هنگام push، HEAD پیش از R12 فاز ۱ `a028469`):** بازنویسی تاریخچه در کپی کاری، push به forgejo و GitHub، تأیید عمومی بودن GitHub و برابری remote heads | A14 (انتشار) | مجوز کاربر |
| انتشار `v0.1.1` | **انجام شد (تگ روی `2f63814`):** ۱۷ دارایی شامل چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM با نسخهٔ `0.1.1` و `SHA256SUMS`؛ آپلود اول ناقص بود و با حذف پنج دارایی اشتباه و جایگزینی آنها اصلاح شد؛ تأیید نهایی API عمومی نام/اندازه/digest همگی منطبق | A14 (انتشار) | مجوز صریح کاربر |
| انتشار `v0.1.2` | **انجام شد (تگ annotated روی `88d04b1`):** ۱۷ دارایی شامل چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM باینری `0.1.2` و `SHA256SUMS`؛ CI سبز `44736109624`؛ آپلود نخستین تلاش timeout خورد ولی هیچ دارایی ذخیره نشد و با curl جریانپذیر کامل شد؛ تأیید نهایی API عمومی name/size/digest منطبق | A14 (انتشار) | مجوز صریح کاربر |
| انتشار `v0.1.3` | **انجام شد (تگ annotated `6f226688` روی `a32b033`):** ۱۷ دارایی شامل چهار tarball، چهار `.deb`، چهار اسپک، چهار RPM باینری `0.1.3` و `SHA256SUMS`؛ CI سبز `44883729124` (هر شش job)؛ دو اجرای packaging همان `SHA256SUMS` (`7658f5a0…`)؛ RPMها در container یک‌بارمصرف `ubuntu:26.04` با rpm 6.0.1 ساخته/بازرسی و payload `x86_64` اجرا شد؛ تأیید نهایی API عمومی name/size/digest منطبق، بدون دارایی اضافی، تگ annotated روی `a32b033` | A14 (انتشار) | مجوز صریح کاربر |
| انتشار `v1.0.1` | **انجام شد — اولین ریلیز ساخته‌شده در CI (۲۰۲۶-۱۱-۲۵):** تگ annotated `4462cc86` روی `d14da10` (هر دو remote)؛ CI سبز `45517940277`؛ `Release` `45521099138` (job انتشار `138895476159`)؛ Release عمومی id `457516096` با ۱۷ دارایی نسخه‌درست، digests منطبق با `SHA256SUMS` (sha256 خود فایل `3f683f70…dab7d8`) و body برابر پیام تگ؛ بدون ساخت/آپلود محلی | A14 (انتشار) | مجوز صریح کاربر ۲۰۲۶-۱۱-۲۵ |
| انتشار `v1.1.0` | **انجام شد — سطح کنترل tray (۲۰۲۶-۱۱-۲۶):** تگ annotated `7abe9704f66cbcc78fe6340093e8a365324b9407` روی `532c1697da6140fdfd5258dc98da2c1f7927cc61` (هر دو remote)؛ CI سبز `45796357850`؛ `Release` `45800238447` (plan/build/package/RPM/assemble/publish)؛ Release عمومی id `459257636` با ۱۷ دارایی و body آغازشده با «RouteLatch v1.1.0 — tray control surface»؛ بدون draft/prerelease | A14/A16 (انتشار) | مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ |
| انتشار `v1.2.0` | **انجام شد — پوشش TUN opt-in (۲۰۲۶-۱۱-۲۷):** تگ annotated `cda1fe352a2b1144633415f8b3071b2dcf542382` روی `a8ee4d3` (هر دو remote)؛ CI `45984462533` (attempt 2) سبز؛ `Release` `45985695347`؛ Release عمومی id `460485888` با ۱۷ دارایی و body آغازشده با «RouteLatch v1.2.0 — opt-in TUN coverage»؛ بدون draft/prerelease | A14/A17 (انتشار) | مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ |
| انتشار `v1.2.1` | **انجام شد — patch هشدار وضعیت R-28 (۲۰۲۶-۱۱-۲۷):** تگ annotated `0361006377656a70af94b4fd40401fadc4c2a7ba` روی `d90e17a` (هر دو remote)؛ CI `46037851906` سبز؛ `Release` `46038540738`؛ Release عمومی id `460876153` با ۱۷ دارایی، بدون draft/prerelease، منتشرشده در ۲۰۲۶-۱۱-۲۷T۱۷:۱۰:۱۱Z و body آغازشده با «RouteLatch v1.2.1 — R-28 status warning»؛ رفع `cd1c848`+`2d4da2a` با شاهد `d36361b`؛ بازبینی مستقل PASS؛ اجرای off-link ۳۶/۰/۰ و H addendum ۱۴/۲ | A14/A17 (انتشار) | مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ |

**قاعدهٔ انتخاب:** R1–R8 و R10–R14 و انتشار بسته شدند؛ R9 (انتخاب کاربر) وجود ندارد؛ **`v1.0.0`، `v1.0.1`، `v1.1.0`، `v1.2.0`، `v1.2.1`، `v1.3.0` و `v1.4.0` منتشر شدند و R14 (اولین ریلیز ساخته‌شده در CI) کامل شد. هیچ کار باز v1 نمانده است.** R15 یک capability پس از v1 است که در ۲۰۲۶-۱۱-۲۵ تعریف شد؛ R15-0 تا R15-H انجام و `v1.1.0` در ۲۰۲۶-۱۱-۲۶ منتشر شد؛ هیچ کار باز R15 نمانده است. R16 در ۲۰۲۶-۱۱-۲۶ تعریف و A..H آن انجام شد؛ `v1.2.0` و patch `v1.2.1` در ۲۰۲۶-۱۱-۲۷ منتشر شدند. R16-J-1 در ۲۰۲۶-۱۱-۲۸ قرارداد/پذیرش pilot UDP را نوشت و در ۲۰۲۶-۱۱-۲۹ تأیید شد؛ R16-J-2 همان تاریخ مسیر UDP را در engine/frontend، R16-J-3 در ۲۰۲۶-۱۱-۳۰ مسیر TUN/configure/flush و R16-J-4 در همان تاریخ transport/exit و ماتریس runtime را پیاده/اثبات کردند؛ R16-J-5 نمونهٔ واقعی pool را اجرا کرد ولی عبور UDP را نشان نداد (۰/۱۰)؛ **R16-J-6 در ۲۰۲۶-۱۱-۳۰ ماتریس A18 را ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد و A18 پذیرفته شد؛ R16-J کامل است. R16-I-1A..F پیاده/با fixture محلی اثبات و Ready شدند و G مستندات نهایی/بازبینی‌شده است (verdict `Ready with findings`؛ non-blocking minors بسته شد) و D81/A26 در `6eaaf5c` ادغام شد؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد؛ هیچ کار باز v1 نمانده است.** رفتار منتشرشدهٔ `v1.4.0` همان بلاک UDP است؛ `v1.5.0` (minor)، `v1.5.1` (patch)، `v1.6.0` (سطح کنترل UDP)، `v1.7.0` (suffix خصوصی PSL) و `v1.8.0` (نگهبان
دسترس‌پذیری pool و هشدارهای ماندگار) منتشر شدند؛ `v1.9.0` (محیط پروکسی، آیکن
چندلایه، set-kind، desktop entry و آلیاس‌ها)، `v1.10.0` (آلیاس‌ها و prefix
مقدارهای CLI)، `v1.10.1`/`v1.10.2` (آیکن tray؛ نسخهٔ نهایی همان آیکن برنامه) و
`v1.11.0` (منوی ترمینال گروه‌بندی‌شده با فیلتر تایپی و جدول‌های انسانی)،
`v1.12.0` (پاسخ‌گویی منوی tray در طول job؛ D56)، `v1.13.0` (مدیریت healthy
بدون سقف و بازبینی egress؛ D57)، `v1.13.1` (full-cone مسیر direct UDP)،
`v1.14.0` (REALITY برای VLESS/Trojan و Shadowsocks/VMess)، `v1.15.0`
(بازیابی منبع فایل خراب و VMess inert host)، `v1.16.0` (jobهای دامنه‌های
مستقل در tray)، `v1.17.0` (پیشنهاد برای TLS stall مستقیم)، `v1.18.0`
(محیط پروکسی Git/npm/pip و helper پکیج‌منیجرها)، `v1.18.1` (انتخاب exit در
طول probe jobها)، `v1.19.0` (آزمون همهٔ exitهای usable با `--limit`)،
`v1.20.0` (فهرست مستقیم `bypass`)، `v1.21.0` (دامنهٔ registrable برای پذیرش
suffix پیشنهاد)، `v1.21.1` (حذف IPv6 CIDR از `NO_PROXY`)، `v1.21.2` (گارد
مقصدهای pool در پیشنهادها) و `v1.22.0` (minor؛ `ALL_PROXY` اختیاری روی SOCKS5
با D66)، `v1.22.1` (patch؛ سخت‌کردن offline sniff QUIC)، `v1.23.0` (minor؛
UDP شادوساکس/VMess و رفع رگرسیون relay پاسخ UDP در pool)، `v1.24.0` (minor؛
UDP روی XHTTP برای VLESS/Trojan بدون flow) و `v1.25.0` (minor؛ نمایش passive
`udp_capability` هر exit و failover opt-in)، patch `v1.25.1` (رفع رقابت درخواست
restart دستی پس از ready) و `v1.26.0` (minor؛ هشدار/نگهبان healthy==0 و
تأیید all-proxy) منتشر شدند؛ `v1.29.0` (minor؛ همراه D81/A26 ادغام‌شده در `6eaaf5c`) در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`)، `v1.30.0` (minor؛ hostname resolver از طریق exit، `dns_resolver_server_name` اختیاری و bounded redirectها؛ D82/A27) در ۲۰۲۶-۱۲-۲۶ (tag روی `ae0aadc`) و `v1.31.0` (minor؛ ادامهٔ خودکار `pool test` با cursor پایدار و ردیف/فرمان `pool check`؛ D83/A28) در ۲۰۲۶-۱۲-۲۶ (tag روی `fba57c5`) و `v2.0.0` (major؛ نام‌گذاری v2rayN-وار `pool tcping`/`pool real-delay`، حذف فرمان‌ها/aliasهای قدیمی و تست target فقط‌ترمینالی؛ D84/A29) در ۲۰۲۶-۱۲-۲۶ (tag روی `9ff65d8`)، `v2.1.0` (minor؛ پیشنهاد HTTP ۴۰۳/۴۵۱)، `v2.2.0` (minor؛ پیشنهاد شکست انتقال TLS)، `v2.3.0` (minor؛ اعلان دسکتاپ پیشنهاد با دکمه‌ها)، `v2.3.1` (patch؛ هینت `transient`)، `v2.4.0` (minor؛ operand پیش‌فرض eTLD+1 برای suffix با `--narrow`؛ D88/R50) در ۲۰۲۶-۱۲-۲۷ و `v3.0.0` (major؛ حذف موتور مسیریابی embedded و اجرای همیشهٔ موتور خارجی Xray؛ D89) و `v3.0.1` (patch؛ سازگاری flat schema با Xray 26.12.22؛ D90) و `v3.0.2` (patch؛ اولویت diagnose/recheck دستی بر تشخیص خودکار همان مقصد؛ بازنگری D81/A26) در ۲۰۲۶-۱۲-۲۸ و `v3.1.0` (minor؛ سطح کامل کنترل tray با dialog بومی، اقدام‌های اصلاحی و حذف ردیف‌های مرده؛ D91) در ۲۰۲۶-۱۲-۲۹ و `v3.2.0` (minor؛ ریجکت همیشگی پیشنهادهای route/unroute با فهرست صریح state/backup، suppression خودکار/دستی، un-reject/list/tray/notification؛ D92) در ۲۰۲۶-۱۲-۲۹ و `v3.3.0` (minor؛ دنبال‌کردن bounded redirect در پراب HTTP تشخیصی D85/D86 برای پیشنهاد ۴۰۳/۴۵۱ و TLS-blocked با تأیید pool و مقصد اصلی؛ D93/A34) در ۲۰۲۶-۱۲-۳۱ منتشر شدند و `v3.3.0` آخرین ریلیز عمومی است؛ R16-I-1A..G پیاده/تست/مستند و بازبینی‌شده است؛ R27 (D70) با `v1.26.0` منتشر شد.
**R12 کاملاً بسته شد:** `.deb` بدون امضا + checksum و اسپک RPM چهار معماری، با نسخهٔ واحد و CIjob ساخت/بازرسی RPM. **هیچ فاز بازی از R12 نمانده است**؛ Windows `exe` تا implementation-ready شدن milestone ویندوز وارد نمیشود. تگ `v0.1.0` / ریلیز GitHub دستنخورده است.

کارهای باز v1 و محدودیت‌های محیط/مجوز در بخش «تفکیک محدودیت‌ها» فهرست شده‌اند؛
گروه ج در ۲۰۲۶-۱۱-۲۱ به‌عنوان batch بعدی مجاز شد (**هر سه بخش انجام شد**؛ محدودیت‌ها، اعداد و نمونهٔ ایزوله همان‌جا؛ wire-level replay روی pool واقعی در ۲۰۲۶-۱۱-۲۲ اثبات شد — یک مقصد/دو exit، بدون تعمیم) و سایر اقدام‌های میزبان همچنان مجوز جدا می‌خواهند (corrupt-state
آفلاین در ۲۰۲۶-۱۱-۲۱ انجام شد و مجوزش مصرف شد). push، تگ و ریلیزهای
`v0.1.1`، `v0.1.2` و `v0.1.3` با مجوز صریح کاربر انجام شدند؛ انتشار `v0.1.3` برای
همین batch در ۲۰۲۶-۱۱-۲۱ مجاز شد و در همان تاریخ منتشر شد (قاعدهٔ تحویل در
`AGENTS.md`). batch شواهد گروه ج (`1be8e9f`، `79c0e53`) فقط push شد؛ ریلیز `v0.1.4`
که برایش ساخته شده بود به درخواست کاربر پس‌گرفته شد و آخرین ریلیز در آن تاریخ `v0.1.3` بود.

**شروع R14 واحد (c) — اولین انتشار CI (۲۰۲۶-۱۱-۲۵):** کاربر انتشار **`v1.0.1`**
(patch) را به‌عنوان اولین ریلیز ساخته‌شده در CI مجاز کرد. ترتیب اجرا: یک commit
مستندات روی `main` بدون `[skip ci]` (همین commit شروع؛ بدون ادعای تکمیل)، سبز شدن
`CI` روی همان SHA، سپس تگ annotated `v1.0.1` روی همان commit و push آن برای اجرای
`Release`. تا پایان موفق run انتشار، تکمیل اعلام نمی‌شود.

**نتیجهٔ تلاش اول (۲۰۲۶-۱۱-۲۵) — متوقف:** commit شروع `fb969fb` push شد و `CI`
`45490941645` روی همان SHA سبز شد (هر شش job). تگ annotated `v1.0.1` (شیء
`da6307e`) روی `fb969fb` ساخته و به هر دو remote push شد؛ اجرای `Release`
`45492100825` (job `138792821952`) در gate شکست خورد و jobهای
package/RPM/assemble/publish همه skip شدند؛ هیچ Release یا draft ساخته نشد و
فهرست عمومی releases در آن زمان هنوز به `v1.0.0` ختم می‌شد.

**نتیجهٔ تلاش دوم (۲۰۲۶-۱۱-۲۵) — متوقف:** پس از تغییر اول gate (`4f282a4`)،
commit `5ebbf57` push شد و retry مربوط به step ناپایدار `Test` ثبت شد؛ تگ
`v1.0.1` بازسازی شد (شیء `3b9a8620`) روی `5ebbf57` و push شد. اجرای `Release`
`45502745805` در همان job (`138829983146`) با log احرازشدهٔ
`release gate FAILED: tag v1.0.1 is not annotated` و `SHA: 5ebbf57...` شکست
خورد؛ بدون Release یا draft.

**علت واقعی (هر دو تلاش):** `actions/checkout@v4` با `fetch-depth: 0` ابتدا همهٔ
branchها/tagها را fetch می‌کند، سپس چون `git rev-parse refs/tags/v1.0.1` برای تگ
annotated شیء تگ را برمی‌گرداند (نه `github.sha` که commit است)، با refspec
هدفمند `+<commit>:refs/tags/v1.0.1` دوباره fetch می‌کند. Git این را به‌صورت ref
lightweight روی commit ذخیره می‌کند؛ خط `[tag update] ... -> v1.0.1` در log همان
به‌روزرسانی اجباری است. بنابراین `git cat-file -t refs/tags/v1.0.1` مقدار `commit`
داد و gate annotated شکست خورد، هرچند تگ pushشده annotated بود. منبع checkout:
`getRefSpec` برای `refs/tags/*` با commit مقدار `+${commit}:${ref}` می‌دهد
(actions/checkout v4.2.2، `src/ref-helper.ts`). مسیر branch در dry-run این gate را
اجرا نمی‌کند.

**تشخیص قبلی غلط بود:** ادعای «`github.sha` شیء تگ است و مقایسهٔ خط ۷۸ شکست
خورد» از annotation عمومی check-run که فقط نام step را نشان می‌داد برداشت شده
بود. log احرازشدهٔ تلاش دوم خطای واقعی را صریح می‌گوید و تلاش اول هم همان خطای
annotated را داشت. تغییر `4f282a4` (peel یک‌بارهٔ `$SHA`) بی‌ضرر است و به‌عنوان
guard دفاعی می‌ماند، ولی علت را رفع نمی‌کرد: در push تگ `$SHA` همان commit است.
هارنس محلی قبلی که با قرار دادن شیء تگ در `$SHA` خطا را «بازتولید» می‌کرد،
شکلی را می‌آزمود که GitHub تولید نمی‌کند.

**رفع gate (۲۰۲۶-۱۱-۲۵):** در شاخهٔ tag، workflow پیش از هر بررسی تگ، تگ واقعی را
restore می‌کند
(`git fetch --force --quiet origin "+refs/tags/$tag:refs/tags/$tag"`) و سپس
`git cat-file -t refs/tags/$tag` باید `tag` باشد (پیام شکست نوع واقعی را نام
می‌برد)؛ پیام با `git for-each-ref --format='%(contents)'` از همان ref خوانده
می‌شود، شیء به commit peel می‌شود و با `$commit` (که از peel دفاعی `$SHA` آمده)
مقایسه می‌شود. `$commit` همچنان در on-main، پرس‌وجوی `head_sha=` CI، خروجی
`commit` و `COMMIT` استفاده می‌شود. peel `$SHA`، الگوی `v*`، الزام annotated و
پیام غیرخالی، تطابق تگ↔commit، on-main، CI سبز، رفتار dry-run و
`workflow_dispatch` و permissionها تضعیف نشدند؛ fetch ناموفق، ref غایب یا ref
غیر-tag پیام fail-closed جدا دارند. هیچ step ساخت/انتشار تغییر نکرد و ساختار
workflow بازچینی نشد.

**آزمون محلی (۲۰۲۶-۱۱-۲۵، `/tmp/opencode/rl-gate2`):** بلوک `run:` با PyYAML
استخراج و روی یک remote bare و cloneی که `refs/tags/v1.0.1` در آن lightweight است
(شکل checkout) اجرا شد؛ `curl` stub و URL آن ثبت شد. ۱۴/۱۴ سناریو مطابق انتظار:
تگ annotated با ref محلی lightweight pass شد، ref را به شیء تگ برگرداند و
`version=v1.0.1`/`publish=true`/`tag=v1.0.1`/commit peelشده را داد و CI را با
`head_sha=<commit>` پرسید؛ همان سناریو با gate قبلی با پیام
`tag v1.0.1 is not annotated` شکست خورد (بازتولید همان پیام گزارش‌شده) و همان
setup با ref محلی annotated از gate قبلی pass شد (جداسازی علت)؛ شبیه‌سازی مستقیم
checkout (fetch همهٔ تاریخچه، سپس
`git fetch --no-tags origin +<commit>:refs/tags/v1.0.1`، سپس force-fetch gate)
نوع ref را `tag` → `commit` → `tag` با commit درست نشان داد. رد شدند: تگ lightweight
روی remote، پیام خالی، پیام فقط‌فاصله، تگ روی commit دیگر (پیام شیء تگ و هر دو
commit را نام می‌برد)، commit خارج از main، و نبود CI سبز. تگ غایب روی remote با
`could not fetch tag v1.0.1 from origin` رد شد و به‌عنوان annotated pass نشد؛ نبود
ref محلی با fetch صریح بازسازی و pass شد؛ `$SHA` برابر شیء تگ هم به commit peel
شد؛ تگ غیر-`v*` رد شد؛ dry-run با `v0.0.0-dryrun`/`publish=false` و بدون
پرس‌وجوی CI ماند؛ `workflow_dispatch` روی branch با `publish=true` رد شد و روی تگ
با `publish=false` فقط gateها را اجرا کرد. `bash -n` بلوک و `yaml.safe_load`
workflow pass. این شاهد محلیِ همان دور است؛ در آن زمان هیچ push تگی gate جدید را
اجرا نکرده بود، job انتشار هنوز اجرا نشده بود و `v1.0.1` منتشر نشده بود (آخرین
Release عمومی همان `v1.0.0` بود). تلاش سوم (پایین) بعداً gate را pass کرد و تا
draft/آپلود رسید.

**CI و retry (۲۰۲۶-۱۱-۲۵):** اجرای `45494443321` روی `4f282a4` پنج job از شش را
سبز کرد ولی step «Test» شکست خورد؛ لاگ step بدون احراز هویت در دسترس نیست. diff از
آخرین commit سبز (`fb969fb`) هیچ فایل Go ندارد (فقط workflow و دو سند)، پس شکست به
این تغییر نسبت داده نمی‌شود. مجموعهٔ کامل تست محلی با Go پین‌شدهٔ 1.27.4 pass شد
(`CGO_ENABLED=0 GOPROXY=off go test -count=1 ./...`: هر ۲۲ پکیج،
`internal/acceptance` در ۱۱۸ ثانیه). `0131688` (`45496529871`) هم همان step را
شکست داد و `5ebbf57` retry بعدی را ثبت کرد؛ شکست تلاش دوم پیش از gate CI رخ داد،
پس آن gate ارزیابی نشد. دروازهٔ انتشار همچنان به اجرای سبز روی commit نهایی تگ
نیاز دارد.

**تلاش سوم و دور رفع (۲۰۲۶-۱۱-۲۵):** commit `4121481` push شد و CI آن سبز بود؛
تگ `v1.0.1` (شیء `cce34dcb02cf354f2574d42a02c10bb2d9020b85`) روی همان commit
بازسازی و push شد. اجرای `Release` `45510002182`: jobهای plan/package/RPM/assemble
سبز شدند و job انتشار `138857993885` draft را ساخت و ۱۷ دارایی را آپلود کرد، ولی
در step «Verify name, size and digest of every uploaded asset» شکست خورد؛ هیچ
Release عمومی ساخته نشد.

**علت اول (draft در endpoint تگ دیده نمی‌شود):** `GET
/repos/{repo}/releases/tags/{tag}` برای draft مقدار 404 می‌دهد. verify از همین
endpoint استفاده می‌کرد و در اولین درخواست شکست خورد — بسیار پیش از بودجهٔ
۱۲×۵ ثانیه — هرچند draft و ۱۷ دارایی وجود داشتند. cleanup هم همان lookup را
تکرار کرد، 404 دید و چیزی حذف نکرد؛ بنابراین draft (id `457460945`) باقی ماند و
با بررسی بدون احراز هویت دیده نمی‌شد. این ادعای قبلی که «هیچ draft وجود ندارد»
نادرست بود. draft شناسایی‌شده با مجوز صریح کاربر حذف شد و listing احرازشده نبود
Release یا draftی را تأیید کرد؛ این تغییر خودش آن را نمی‌دید و حذف نمی‌کرد.

**علت دوم (یادداشت‌ها از commit):** step انتشار یادداشت‌ها را با
`git tag -l --format='%(contents)' "$TAG"` از همان checkout می‌خواند؛
`actions/checkout` ref تگ را lightweight روی commit می‌گذارد، پس `%(contents)`
پیام commit را برگرداند و body draft پیام commit شد، نه پیام تگ annotated
(روی draft باقی‌مانده مشاهده شد). gate پلن پیام درست را اعتبارسنجی کرده بود، ولی
publish دوباره از ref اشتباه خواند.

**رفع:** (۱) create پس از ساخت draft، با
`gh api --paginate --slurp "repos/$REPO/releases?per_page=100"` (listing
احرازشده که draftها را شامل می‌شود) دقیقاً یک draft با همان `tag_name` را پیدا
می‌کند، `id` را output می‌دهد و فقط بعد از آن `created=true` می‌نویسد؛ نبود id
fail-closed است. (۲) `scripts/release-verify-upload.sh` مقدار `RELEASE_ID` را
می‌گیرد، `GET /releases/{id}` را polling می‌کند و علاوه بر ۱۷ دارایی/نام/اندازه/
digest، `.tag_name == TAG` و `.draft == true` را الزام می‌کند؛ 404/5xx و خطای
transport داخل بودجه retry می‌شوند و هر پاسخ دیگر fail-closed است؛ هیچ lookup
تگی باقی نمانده. (۳) `release-guard.sh check` همهٔ صفحه‌های listing را می‌خواند و
وجود هر Release با همان tag (draft یا عمومی) را با id و وضعیت رد می‌کند؛ خطای
API، صفحهٔ غیر-array یا JSON ناخوانا fail-closed است. (۴) `delete-draft` فقط
`RELEASE_ID` را می‌پذیرد، دوباره با id می‌خواند، `.draft == true` و
`.tag_name == TAG` را الزام می‌کند و سپس با `DELETE /releases/{id}` حذف می‌کند؛
Release عمومی، tag دیگر، 404 یا خطای API دست‌نخورده می‌ماند؛ حذف با نام tag حذف
شد. (۵) step یادداشت‌ها `+refs/tags/$TAG:refs/tags/$TAG` را force-fetch می‌کند،
نوع `tag` را الزام می‌کند، `%(contents)` را از همان شیء می‌خواند، بررسی غیرخالی
بودن را نگه می‌دارد و شیء تگ را log می‌کند. trigger، permission، gate پلن و
gate انتشار تغییر نکردند.

**آزمون محلی (۲۰۲۶-۱۱-۲۵، `/tmp/opencode/rl-draft-id`):** `curl`/`gh` stub
رفتار واقعی را شبیه‌سازی می‌کند (tag endpoint برای draft = 404؛ listing شامل
draft و صفحه‌بندی؛ حذف فقط با id). ۳۱/۳۱ بررسی pass شد: verify با ۱۷ دارایی
منطبق pass و با دارایی گم‌شده/اضافی/digest نادرست/digest تهی پس از polling/tag
نادرست/Release عمومی/5xx پایدار fail؛ یک 404 گذرا retry و سپس pass؛ `check`
draft یافت‌شده از listing و Release عمومی را رد می‌کند، نبود Release را pass
می‌کند، draft را در صفحهٔ دوم پیدا می‌کند و روی 500 fail-closed است؛
`delete-draft` فقط id داده‌شده را حذف می‌کند و Release عمومی، id ناشناس، 500 و
tag دیگر را دست‌نخورده می‌گذارد؛ کد قدیمی همان حادثه را بازتولید می‌کند (verify
قدیمی «cannot read the draft release»، check قدیمی «no release exists» و cleanup
قدیمی «nothing to delete»)؛ create step مقدار `id=4242`/`created=true` می‌دهد و
بدون id fail-closed است؛ روی یک remote محلی و clone با ref lightweight (شکل
checkout) step قدیمی پیام commit و step جدید پیام تگ annotated را می‌نویسد، و
پیام تگ خالی و تگ lightweight رد می‌شوند. `sh -n` روی هر دو script، `bash -n` روی
stepهای استخراج‌شده و `yaml.safe_load` روی workflow pass شدند. این شواهد محلی و
stubشده‌اند؛ رفتار گذرای digest، صفحه‌بندی واقعی و حذف واقعی draft آزموده نشده‌اند.

**قدم بعد (اکنون انجام‌شده):** listing احرازشده نبود هیچ draft یا Releaseای برای
`v1.0.1` را تأیید کرد (draft `457460945` با مجوز کاربر حذف شد)؛ این رفع merge شد،
CI روی `d14da10` سبز شد، تگ annotated روی همان commit بازسازی و `Release` اجرا
شد. نتیجهٔ نهایی در بخش R14 «وضعیت فعلی» ثبت است.

### آنچه پذیرفته/اثبات نشده است

| معیار | وضعیت | دلیل/حد شاهد |
| --- | --- | --- |
| A02، A03، A05، A06، A08، A12 | اثبات محلی + گروه ج بخش ۱–۳ برای A06 | شمارندهٔ تماس مقصد/خروجی و assertion مستقیم در harness؛ A06 شامل مشتق‌سازی legacy و مسیر import هر دو قاعده؛ گروه ج بخش ۱ (۲۰۲۶-۱۱-۲۱) import کامل pool (۱۷۶ رکورد، ۱۹ unsupported با تفکیک دلیل) و `refresh --all` با حفظ last-good در دو منبع ازکارافتاده را روی نمونهٔ ایزوله اثبات کرد؛ بخش ۲ (۲۰۲۶-۱۱-۲۱) چهار مقصد GETمحور را روی ۶ exit با شمارش تونل، مقایسهٔ بدنه و health مشتق‌شده اثبات کرد (حدود در همان ردیف)؛ بخش ۳ (۲۰۲۶-۱۱-۲۱) روی یک عضو TLS واقعی: pin غلط ۰ درخواست در سمت مقصد و `cooling:exit_unreachable` داد و کنترل با pin حذف‌شده ۱ درخواست/۲۰۰ داد (۱ عضو، بدون تعمیم) |
| WS/gRPC/XHTTP روی TLS | اثبات محلی (R6) | peer loopback pin‌شده، ۱ درخواست مقصد، pin غلط با ۰ داده؛ h3 در آن زمان خارج از v1 بود (سیاست no-UDP/QUIC؛ R43-3 بعداً فقط مسیر UDP رکوردهای flow-empty VLESS/Trojan را باز کرد؛ flow Vision روی XHTTP gap ماند)؛ reuse طولانی‌مدت WS/TLS در سلول گیت‌شدهٔ `RL_ACCEPT_LONG_REUSE_TEST=1` آزموده شد (۳ درخواست/۳۲٫۰s، شکاف ۳۰٫۰s، ۱ اتصال مشتری زنده در کل پنجره) |
| A04، A07، A09، A10 | اثبات محلی + نمونهٔ عمومی محدود (R4) + گروه ج بخش ۱–۳ (۲۰۲۶-۱۱-۲۱) | mode switch زنده+در جریان، rerank/cooldown، مجوز فایل/socket، CLI، launcher env، crash/restart، و ۴ exit عمومی با health/ranking واقعی؛ **گروه ج بخش ۱:** کل pool (۱۷۶ رکورد)، ۱۵۷ transport probe بدون تکرار، cooldown سقف ۹۰۰s، یک batch در اولین tick و یک batch پس از gate ۱۰ دقیقه‌ای، انتخاب خودکار بدون تغییر (ترنسپورت healthy نمی‌سازد)، mode switch با listener/state سالم و شاهد `kept=1/closed=0` برای یک اتصال loopback؛ گروه ج بخش ۲ (۲۰۲۶-۱۱-۲۱) گذار targeted↔all-direct را با CONNECT زندهٔ pool و مستقیم سنجید: هر دو `closed count=1 pending=0 kept=0` و `open 1→0`، بدون fallback؛ فقط ۶ exit/۴ مقصد |
| A13 | **مدل D26 پیاده شد (R13-B/C/D)؛ smoke واقعی app/tray روی KDE PASS؛ نصب/rollback واقعی service و reboot آزمون‌نشده** | smoke واقعی با data-dir ایزوله: `run --json` پس از readiness برگشت، `status.ready`/`listeners_open`، tray روی watcher ثبت شد، SIGHUP/بستن pty ادامه داد، SIGTERM/SIGKILL supervisor بدون orphan و با بستن listener؛ گیت‌شدهٔ autostart واقعی PASS. **مدل قبلی (R1 + بررسی ۲۰۲۶-۱۱-۲۰ + corrupt-state ۲۰۲۶-۱۱-۲۱)** شاهد تاریخی است؛ corrupt-state حالا آفلاین با `run --headless` پوشش داده می‌شود. **باقی:** نصب/rollback/linger واقعی user manager و upgrade unit قدیمی `/usr/lib` آزمون‌نشده؛ فقط host/amd64 |
| A01 | **پذیرفته و بسته (شهادت کاربر، ۲۰۲۶-۱۱-۲۱)** | معیار با شهادت کاربر برآورده شد، نه با اجرای ما: کاربر build محلی را از این ماشین برداشت و `.deb` منتشرشدهٔ `v0.1.2` را روی آن نصب کرد و طبق انتظار کار کرد. ما محیط پاک را نیازمودیم و ادعای آزمون آن را نمی‌کنیم؛ شاهدهای محلی همچنان مسیر نصب واقعی/launch (R1)، metadata/payload `.deb`، اسپک RPM و اجرای payload `0.1.2.8.g42b9e4e`/amd64 در container یک‌بارمصرف‌اند. آزمون آیندهٔ VPS به تصمیم کاربر است و کار باز پذیرش شمرده نمی‌شود |
| A11 | **اثبات واقعی روی KDE (R2)** | set/restore با diff OS، مالکیت، ویرایش کاربر، crash recovery؛ **GNOME به‌تعویق‌افتاد (اولویت پایین، تصمیم کاربر ۲۰۲۶-۱۱-۲۱):** نشست واقعی GNOME آزموده نشده و این یک محدودیت شناخته‌شده است، نه کار معلق این چرخه |
| A14 | **مجوز/ممیزی/بسته (R3+R8+R12)** | Apache-2.0، ممیزی ۶۸ ماژول (چهار معماری cross-build)، tarball/`.deb`/اسپک RPM با `SHA256SUMS` و نسخهٔ واحد؛ R12 `.deb` و اسپکها را محلی تأیید کرد؛ jobCI ساخت/بازرسی RPM اضافه شد (اجرای سبز `44682457124`)؛ ریلیزهای `v0.1.1`، `v0.1.2`، `v0.1.3`، `v1.0.0`، `v1.0.1`، `v1.1.0`، `v1.2.0` و `v1.2.1` هر کدام با ۱۷ دارایی شامل RPM باینری منتشر و تأیید شدند؛ `v1.0.1`، `v1.1.0`، `v1.2.0` و `v1.2.1` در CI ساخته و منتشر شدند. source offer/بسته/licensing در `v1.2.0` منتشر شده و در `v1.2.1` هم حمل می‌شود (بدون ادعای بازبینی امنیتی جدید) |
| A15 | **پیاده‌سازی شد (R13-A..E)؛ smoke واقعی app/tray و package checks pass؛ نصب واقعی service/autostart login و کلیک Quit در tray آزمون‌نشده** | `run` پیش‌فرض detached/tray/readiness، `--headless` foreground، autostart و service idempotent، حذف unit/autostart/postinst از بسته، fail صریح نبود tray/pidfd؛ fake-tray/child و package checks برای idempotency/rollback؛ smoke واقعی KDE (readiness، tray registration، SIGHUP، SIGTERM/SIGKILL بدون orphan) و گیت‌شدهٔ autostart PASS. **باقی:** نصب/rollback/linger واقعی و Quit با کلیک منو؛ GNOME/SSH واقعی؛ pidfd ENOSYS/EPERM؛ runtime غیر-amd64 |
| `.deb` توزیع (R12 فاز ۱) | **ساخت/اعتبارسنجی محلی** | چهار معماری (`amd64`، `arm64`، `riscv64`، `ppc64el`)؛ `check-package.sh` مجموعهٔ دقیق `SHA256SUMS`، control بدون maintainer script، مجموعهٔ دقیق payload، mode/owner و اعتبار نام معماری Debian را میسنجد؛ تکرار بایتیکسان؛ تستهای منفی حذف خط checksum/postinst/فایل اضافه/mode غلط همه fail شدند؛ `arm64` runtime-untested و `riscv64`/`ppc64le` فقط cross-build |
| اسپک/باینری RPM (R12 فاز ۲) | **اسپک: ساخت/اعتبارسنجی محلی؛ باینری: ساخت/بازرسی و اجرای payload روی amd64** | چهار اسپک (`x86_64`، `aarch64`، `riscv64`، `ppc64le`) با Version برابر `.deb`، منبع pin‌شده با SHA256، `%files` شامل LICENSE/NOTICE در `/usr/share/licenses/routelatch/` و بقیه اسناد در `/usr/share/doc/routelatch/`، بدون scriptlet/فعال‌سازی سرویس؛ تست منفی ۷ حالت fail کرد؛ rpmbuild/rpm/rpmspec به‌صورت سیستمی نصب نشدند؛ rpm 6.0.1 استخراج‌شده باینری‌های `0.1.1` را ساخت/بازرسی کرد؛ payload `x86_64` نسخهٔ `0.1.2.8.g42b9e4e` (HEAD `42b9e4e`، پس از تگ v0.1.2) در container یک‌بارمصرف نصب و اجرا شد؛ jobCI `rpm-packages` در اجرای `44682457124` سبز شد |
| hysteria2/sing-box (R11) | **اثبات محلی با ترافیک واقعی** | هارنس گیت‌شدهٔ `RL_ACCEPT_HYSTERIA2_TEST=1`: handshake TLS واقعی با باینری pinشده، echo بایتیک‌سان، ۱ تماس مقصد، fail-closed ۰ تماس، D21؛ فقط loopback. obfs salamander/gecko با سلول گیت‌شدهٔ `RL_ACCEPT_HYSTERIA2_OBFS_TEST=1` اثبات شد؛ **باز v1:** session طولانی؛ sidecar بستهٔ منتشرشدهٔ v0.1.2/amd64 آزموده شد (بخش ب/۴)؛ QUIC roaming در repo بازتولیدپذیر نیست؛ مقصد/exit عمومی در گروه ج است |
| wire-level replay، UDP واقعی، مقاصد دلخواه، churn و خروجی‌های عمومی واقعی (گروه ج) | **بخش ۱–۳ انجام شدند (۲۰۲۶-۱۱-۲۱)؛ D22 روی pool واقعی در ۲۰۲۶-۱۱-۲۲ اثبات شد (یک مقصد/دو exit، بدون تعمیم)** | scope در «تفکیک محدودیت‌ها/ج»؛ اشتراک پرداختی نیمه‌خصوصی کاربر (او pool خصوصی ندارد)، فقط‌خواندنی، بدون لینک/credential/دادهٔ اتصال خصوصی در repo/fixture/لاگ/گزارش و بدون بار سنگین روی نودهای مشترک؛ روی نمونهٔ ایزوله با data-dir و portهای اختصاصی؛ **بخش ۱:** ۱۷۶ رکورد، ۱۵۷ probe بدون تکرار (۱۵۶ success/۱ timeout، median ۲۳۱ms روی n=۱۴۳)، cooldown سقف ۹۰۰s، refresh با حفظ last-good و churn mode switch (شاهد `kept=1` در بازاجرای loopback)، بدون هیچ ترافیک مقصد؛ **بخش ۲:** ۴ مقصد GETمحور روی ۶ exit (حداکثر ۲ درخواست هر exit)، health از unknown→healthy با downlink واقعی، مقصد تأییدنشده direct، exit مرده: CONNECT 200 + ۰ بایت و HTTP ساده 502، بدون fallback، churn pool/مستقیم `kept=0`/`closed=1`، و D22 فقط با fixture محلی (درخواست در مقصد دو بار دیده شد)؛ **بخش ۳:** pin غلط روی یک عضو TLS واقعی ۰ درخواست در شمارندهٔ مقصد و `cooling:exit_unreachable` داد و کنترل با pin حذف‌شده ۱ درخواست/۲۰۰ داد (۱ عضو، بدون تعمیم)؛ **D22:** با gate و مقصد شمارندهٔ تحت کنترل کاربر، شمارنده برای یک CONNECT دو بار شمرد (`OK 2` به کلاینت) و با همان exit پین‌شده ۱ ماند و هیچ بایت بدنه نداد — یک مقصد/دو exit، بدون تعمیم؛ HTTP CONNECT از exit عمومی در بخش ۲ با ۱۱ تلاش CONNECT واقعی اجرا شد؛ UDP واقعی موضوعیت ندارد (v1 بدون UDP) |
| اجرای runtime روی arm64/riscv64/ppc64le و نصب واقعی + سرویس تحت RPM | **multi-arch: به‌تعویق‌افتاده (تصمیم کاربر ۲۰۲۶-۱۱-۲۱)؛ RPM-service: آزمون‌نشده** | فقط amd64 در runtime اجرا شده است (شامل payload RPM در container)؛ سه معماری دیگر فقط cross-build شده‌اند. کاربر runtime سه معماری را برای خود نه ارزشمند و نه امکان‌پذیر دانست؛ کار باز نیست و توسعهٔ نزدیک‌مدت محصول روی amd64 است. نصب واقعی + سرویس تحت RPM همچنان آزمون‌نشده و نیازمند محیط/مجوز جداست (`.github/workflows/ci.yml:147-173,199,239-250`) |

**تفکیک محدودیت‌ها (بازبینی و تصمیم کاربر، ۲۰۲۶-۱۱-۲۰؛ به‌روزشده ۲۰۲۶-۱۱-۲۱ و ۲۰۲۶-۱۱-۲۲):** سه حالت زیر از هم جدا می‌شوند و فقط ردیف (ب) «کار باز v1» است؛ گروه ج بخش ۱–۳ انجام شدند؛ TLS-pin عمومی روی یک عضو واقعی اثبات شد (بدون تعمیم) و HTTP CONNECT از exit عمومی در بخش ۲ پوشش داده شد؛ **wire-level replay روی pool واقعی در ۲۰۲۶-۱۱-۲۲ با gate/مقصد تحت کنترل کاربر اثبات شد** (یک مقصد/دو exit، بدون تعمیم؛ رکورد «وضعیت فعلی»). با این روش، عضو باز از گروه ج نمانده است؛ واریانت «exit تحت کنترل» آزموده نشد. این اثبات v1 تازه یا تغییر دامنه نیست.

**الف) خارج از v1 — پشتیبانی نمی‌شود (نه «آزمون‌نشده»):**
- **ECH:** خارج از v1 است؛ پارامتر `ech` در مسیر hysteria2 با
  `ReasonECHUnsupported` رد می‌شود (`internal/imports/link.go`،
  `internal/imports/sanitize.go`) و H3/XHTTP روی آن باز نمی‌شود. **REALITY از
  ۲۰۲۶-۱۲-۰۲ پشتیبانی می‌شود (R31)، Shadowsocks/VMess هم از همان تاریخ (R32)، و
  هیچ‌کدام در این فهرست نیستند.**
- **mKCP:** در allowlist ترنسپورت نیست (`internal/imports/record.go`،
  `internal/engine/config.go`)؛ `kcp` نگاشت نمی‌شود و peer generator برای آن panic
  می‌کند (`exit_test.go`)؛ UDP/QUIC هم سیاستاً ممنوع است (`docs/requirements.md`
  بخش «امنیت و موارد خارج از نسخهٔ اول»، `docs/architecture.md §۳`).
- **HTTPUpgrade:** همان حذف از allowlist؛ سلول peer ندارد.
- **mux/XUDP:** عمداً حذف شده (`internal/imports/importer.go:80,91`،
  `internal/imports/sanitize.go:164-166`) و در قرارداد sidecar فیلدی ندارد
  (`internal/contract/sidecar.go:7-17`، `internal/singbox/config.go:62-70`).
  استثنای XUDP فقط در مسیر UDP همان pilot (D42/D44) معنا دارد.
- **Windows، UDP از pool، Android، GUI:** خارج از v1 با تصمیم کاربر (D24)؛ نیازمند milestone و تصمیم تازه‌اند. TUN در D29 به R16 تبدیل شده است و بخش v1 نیست؛ UDP از pool همچنان تصمیم جدا می‌خواهد.

**Shadowsocks و VMess از ۲۰۲۶-۱۲-۰۲ (R32) پشتیبانی می‌شوند و در فهرست بالا
نیستند.** VMess فقط با `alterId = 0` و cipherهای `auto`/`aes-128-gcm`/
`chacha20-poly1305` وارد می‌شود؛ `alterId` غیرصفر و cipher `none` با reason
مستقل رد می‌شوند. Shadowsocks فقط methodهای AEAD/SS2022 هستهٔ pin‌شده را
می‌پذیرد و هر plugin با reason مستقل رد می‌شود. این محدودیت‌ها تصمیم R32/D58
هستند، نه جاماندگی. XHTTP روی h3/QUIC در این batch باز نشد؛ R43-3 بعداً فقط
gap ثابت UDP روی XHTTP را برای رکوردهای flow-empty VLESS/Trojan برداشت (flow
Vision gap ماند) و H3/TCP از قبل با ALPN
رکورد بود و تغییر نکرد؛ SS/VMess در R32 فقط TCP بودند، ولی R43-2 (۲۰۲۶-۱۲-۰۶)
UDP آن‌ها را با همان محدودیت‌های import باز کرد (SS2022 هنوز runtime نشده است).
real-exit فقط روی مسیر SOCKS5 UDP ASSOCIATE در محدودهٔ R43-1b اثبات شد (یک SS AEAD: STUN/NTP/QUIC؛ یک VMess:
NTP)؛ مسیر TUN تا exit واقعی unproven است؛ J-5 ۰/۱۰ معتبر و نمونهٔ R43-1 باطل است و بقیهٔ پروتکل‌ها unproven‌اند.

**ب) پیاده‌سازی‌شده — وضعیت اجرا و کار باز v1 (به ترتیب):**
1. **reuse طولانی‌مدت ترنسپورت — انجام شد (۲۰۲۶-۱۱-۲۱):** سلول گیت‌شدهٔ `RL_ACCEPT_LONG_REUSE_TEST=1` در `internal/acceptance/reuse_test.go` یک تانل CONNECT روی WS/TLS (همان سلول اثبات‌شدهٔ R6) را باز می‌کند و سه درخواست keep-alive با بدنهٔ یکتا روی همان تانل می‌فرستد؛ پاسخ هر سه بایت‌به‌بایت برابر echo مبدأ و هر تلاش دقیقاً **۱ درخواست مقصد** (بدون تکرار/replay). **تعریف «طولانی‌مدت» از این پس همین پارامترهای تست است: ۳ درخواست، گسترهٔ زمانی ≥۳۰s و شکاف بی‌کار ≥۱۰s بین دو درخواست.** مشاهده: گسترهٔ ۳۲٫۰s، شکاف بی‌کار ۳۰٫۰s، **۱ اتصال خروجیِ مشتری** که در تمام پنجره زنده ماند و هر سه درخواست از آن رفت (۱ اتصال مقصد، بدون تحویل direct چون نام fixture روی host resolve نمی‌شود، بدون 502/timeout، سرویس پس از شکاف پاسخ‌گو). اولین probe سلامتِ زمان‌بندی‌شده (بررسی tick ۳۰s؛ چرخهٔ بعدی ۱۰ دقیقه) یک اتصال کوتاه‌عمر اضافی به exit ساخت (۰ تماس مقصد) و بسته شد؛ زمانِ آن اندازه‌گیری و به همان tick نسبت داده شد، و شمارش «برای این مشتری» از آن جدا شد و در PASS گزارش می‌شود. **شواهد (درخت کاری این تغییر، والد `ccdb4df`):** `gofmt -l internal/acceptance/reuse_test.go` خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./internal/acceptance/` با گیت خاموش سبز (۱۱۷٫۷s)؛ اجرای گیت‌شده **PASS در ۳۲٫۶۳s** (`RL_ACCEPT_LONG_REUSE_TEST=1 go test -count=1 -v -run TestTransportLongReuse ./internal/acceptance/`). commit محلی این تغییر: `test(acceptance): add gated long-duration transport reuse cell`. **قدم بعدی:** corrupt-state آفلاین زیر systemd که بعداً انجام شد (مورد ۵) و سپس session طولانی hysteria2.
2. **hysteria2 obfs — انجام شد (۲۰۲۶-۱۱-۲۱):** سلول گیت‌شدهٔ `RL_ACCEPT_HYSTERIA2_OBFS_TEST=1` در `internal/acceptance/r11_obfs_test.go` هر دو نوع مجاز را از مسیر واقعی محصول می‌آزماید: import لینک `hysteria2://…?obfs=salamander|gecko&obfs-password=…` از CLI، تولید بلوک top-level `obfs` در کانفیگ sidecar، و سپس CONNECT تأییدشده به مقصد fixture. سرور fixture همان باینری رسمی pinشدهٔ v1.14.4 است (archive sha256 `699a1b51…c24968`، commit `c005f353`) و بلوک `obfs` را کنار `users`/`tls` روی inbound hysteria2 می‌گذارد؛ این شکل پیش از اجرا با `sing-box check` همان باینری تأیید شد (هر دو نوع پذیرفته؛ `gecko` بدون رمز با `missing obfs password` رد می‌شود). **مشاهده:** هر دو حالت PASS — salamander **۱٫۳۵s** و gecko **۱٫۳۰s** (کل تست **۵۰٫۲۲s** با احتساب دانلود/بررسی digest؛ پکیج **۵۱٫۳۹s**)؛ هر کدام echo بایتیک‌سان، **دقیقاً ۱ تماس مقصد** و ۱ proof تأییدشده. دو حالت منفی (رمز اشتباه، و نوع اشتباه gecko در برابر salamander) هر کدام در **۱۱٫۴s** با **HTTP 504** و بدون payload، **۰ تماس مقصد**، و سرویس پس از شکست بالا و خوانا (`mode=targeted`، ۱ ردیف pool) — PASS. سلول فقط دو شکل fail-closed را می‌پذیرد: pool-timeout با `504 deadline exceeded` یا handoff خالی `200`؛ یک `502 dns failure` (که direct fallback نامحلول تولید می‌کند) یا هر پاسخ دیگر fail می‌شود. **شواهد:** `gofmt -l` روی دو فایل تغییرکرده خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./internal/acceptance/` با گیت خاموش سبز (**۱۲۲٫۰۴۷s**)؛ اجرای گیت‌شدهٔ بالا PASS. بدون تغییر رفتار محصول؛ تغییر harness فقط: پارامتر obfs اختیاری در helper سرور (`r11StartServer` → `r11StartServerWithObfs`) و جایگزینی بررسی no-op لایوینس با انتظار واقعی روی خروج پروسهٔ سرور. **یافتهٔ خارج از دامنه (اکنون رفع شد):** محصول رمز obfs را فقط برای salamander اجباری می‌کرد (`internal/imports/record.go:155-158`، `internal/engine/config.go:367-375`، `internal/singbox/config.go:232-240`) در حالی که `sing-box 1.14.4` برای gecko با رمز خالی هم `missing obfs password` می‌دهد؛ ورودی gecko بدون `obfs-password` در import پذیرفته می‌شد و کانفیگ تولیدشده را sidecar بارگذاری نمی‌کرد. طبق رفع ۲۰۲۶-۱۱-۲۱ در ابتدای «وضعیت فعلی» (دلیل `missing_obfs_password`)، import اکنون آن را رد می‌کند؛ برای رکورد قدیمی هم رفع ۲۰۲۶-۱۱-۲۱ در «تصمیم‌های باز» وضعیت مشتق‌شدهٔ `unsupported`/`missing_obfs_password` و کنارگذاری per-record از کانفیگ sidecar را اضافه کرد (state بازنویسی نمی‌شود) و validator سازندهٔ کانفیگ gecko بدون رمز را رد می‌کند. **قدم بعدی:** session طولانی hysteria2 (مورد ۳).
3. **session طولانی hysteria2:** آزمون‌نشده ولی شدنی است؛ به یک origin/exit محلی با عمر طولانی نیاز دارد.
4. **sidecar بستهٔ منتشرشده به‌جای باینری آزمون `/tmp` — انجام شد (۲۰۲۶-۱۱-۲۱):** `routelatch-v0.1.2-linux-amd64.tar.gz` و `SHA256SUMS` دوباره از ریلیز عمومی v0.1.2 دانلود شدند و فقط در `/tmp/opencode/rl-sidecar-proof` ماندند؛ چیزی نصب یا جایگزین نشد. sha256 فایل `SHA256SUMS` برابر `83b51b5b4f4b4d963b259de26c292963fb22276237df32908bc16ab1ea503bf2` (منطبق با digest اعلام‌شدهٔ همان دارایی در GitHub API) و sha256 تاربال برابر `fd6158bb7bb8973a9350e8419f6826066c276673c539e28ad7388d24ecb5de6e` (منطبق با `SHA256SUMS` و API؛ `sha256sum -c` = OK). محتویات: `bin/routelatch` با sha256 `5657903cc125c253756164afb8d8a0ebeae9e2cf6c98b0cd4e40f106e4363954` و `version` برابر `v0.1.2`/`88d04b1`، و `bin/sing-box` با sha256 `1264361b5f8868c8768f7555d3e77e20118bf503c41ac08bb290a0d99056aa3a` که **بایت‌به‌بایت** با باینری استخراج‌شده از آرشیو رسمی pin‌شدهٔ sing-box `v1.14.4` (archive sha256 `699a1b510aa4396b2176d32d1181920399ebf1e267835da6f3b598d0f7c24968`، commit `c005f353`) یکسان است؛ هر دو `1.14.4`/همان commit را گزارش می‌کنند و `SINGBOX-INFO` داخل بسته همین sha256 را تأیید می‌کند. سلول‌های گیت‌شده با همین sidecar اجرا شدند: `RL_ACCEPT_HYSTERIA2_TEST=1 RL_ACCEPT_HYSTERIA2_OBFS_TEST=1 RL_ACCEPT_SINGBOX_EXEC=<extracted>/bin/sing-box go test -count=1 -v -run 'TestR11Hysteria2RealTraffic|TestR11Hysteria2ObfsRealTraffic' ./internal/acceptance/` → **PASS**. `TestR11Hysteria2RealTraffic` **۴٫۶۱s**: echo بایت‌به‌بایت، **۱ تماس مقصد**، ۱ proof، exit مرده **502 با ۰ تماس جدید** (بدون direct)، مقصد تأییدنشده direct، D21، و بدون sidecar **502** — همه PASS. `TestR11Hysteria2ObfsRealTraffic` **۲۵٫۵۶s**: salamander **۱٫۳۳s** و gecko **۱٫۳۶s** هر کدام echo یکسان و **۱ تماس**؛ رمز اشتباه **۱۱٫۴۰s** و نوع اشتباه **۱۱٫۳۱s** هر کدام **HTTP 504 (deadline exceeded)** با **۰ تماس** و سرویس سالم — همه PASS؛ پکیج **۳۱٫۵۹s**. محصولِ تحت آزمون از همین درخت بازبینی‌شده ساخته شد و فقط `bin/sing-box` از تاربال آمد؛ از `bin/routelatch` تنها `version` خوانده شد. بدون تغییر کد محصول یا هارنس. **باقی:** فقط `amd64` آزموده شد (سه معماری دیگر و بسته‌های `.deb`/RPM نه)؛ session طولانی hysteria2 همچنان باز است (مورد ۳).
5. **corrupt-state زیر systemd — انجام شد (۲۰۲۶-۱۱-۲۱):** سلول گیت‌شدهٔ `TestA13SystemdCorruptState` در `internal/acceptance/a13_corrupt_state_test.go` (همان گیت `ROUTELATCH_SYSTEMD_TEST=1`) unit واقعی `deploy/systemd/routelatch.service` را با `--data-dir` و دو پورت تصادفی ایزوله اجرا می‌کند. ابتدا با state سالم بالا می‌آید، یک rule از طریق سرویس ثبت می‌کند، تمیز stop می‌شود و `backup` آفلاین می‌گیرد؛ سپس سه سناریو: JSON بریده (`{"schema_version":1,"mode":`)، JSON معتبر با `schema_version: 99`، و state غیرقابل‌خواندن (`chmod 000`). **مشاهده در هر سه:** unit به `failed` می‌رود با **`ExecMainStatus=10`** و **`NRestarts=0`** و `MainPID=0` (پس `RestartPreventExitStatus=10` از حلقهٔ restart جلوگیری می‌کند)؛ هیچ‌کدام از دو listener ترافیک bind نمی‌شود (پس هیچ درخواستی مسیر direct نمی‌گیرد)؛ `routelatch status` آفلاین exit `3` می‌دهد (هیچ managementی ادعای موفقیت نمی‌کند)؛ `doctor` آفلاین exit `10` با `kind=state_corrupt`؛ فایل **بایت‌به‌بایت دست‌نخورده** می‌ماند (۲۷ بایت برای JSON بریده) و mode هم عوض نمی‌شود؛ از `state.json.bak` هم بازگردانی خودکار نمی‌شود. `systemctl status` دلیل مستند را نشان می‌دهد: «state file is not valid JSON; it was not changed»، «state was written by a newer RouteLatch; refusing to guess its structure»، «state file cannot be read». **بازیابی مستند:** `restore <backup path>` آفلاین exit `0` و unit دوباره `active` با هر دو listener و همان rule؛ برای mode 000، chmod صریح `600` (تنها اقدام مجاز، بدون تغییر خودکار) باعث `doctor` exit `0` و شروع موفق با فایل بایت‌به‌بایت یکسان شد. **شواهد (درخت کاری این تغییر، والد `cdb99bd`):** `gofmt -l` روی فایل تغییرکرده خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./internal/acceptance/` با گیت خاموش سبز؛ اجرای گیت‌شده **PASS در ۲٫۰۰s** (اجرای نهایی روی همین درخت). **بازگردانی ماشین اثبات شد:** unit موقت و دایرکتوری‌های موقت حذف شدند، هیچ listener/unit موقتی باقی نماند، و سرویس زندهٔ کاربر پیش و پس `active` با همان `MainPID=142325`، `ExecMainStatus=0` و `NRestarts=0` و همان دو listener بود؛ هیچ state/config/proxy/DNS آن تغییر نکرد. **باقی:** فقط همین host/amd64؛ سناریو با unit موقت آزموده شد نه نصب واقعی کاربر؛ این سلول `backup`/`restore` را فقط آفلاین و روی backup خودش پوشش می‌دهد و بازیابی از `.bak`/فایل دستی را وعده نمی‌دهد (طبق قرارداد). **این ردیف snapshot تاریخی است؛ تست مذکور در R13-E بازنشسته شد و corrupt-state حالا آفلاین با `run --headless` پوشش داده می‌شود.**
6. **tick چرخش ۳۰ ثانیه‌ای:** اولین tick حالا در سلول گیت‌شدهٔ long-reuse مشاهده می‌شود (probe انتقالی ۳۰s، ۰ تماس مقصد)؛ چرخهٔ ۱۰ دقیقه‌ای و اعمال health همچنان در acceptance درایو نمی‌شوند.
7. **REALITY — انجام شد (R31، ۲۰۲۶-۱۲-۰۲):** import برای VLESS/Trojan روی
   `raw`/`gRPC`/`XHTTP`، بلوک `realitySettings` در engine، هویت بر پایهٔ
   pbk/sid/spx، و probe/pool بدون برچسب «unverified». سلول محلی
   `TestRealityPeer` در acceptance یک handshake واقعی REALITY را با سرور
   loopback اجرا می‌کند و با pbk غلط هیچ داده‌ای به مقصد نمی‌رسد. جزئیات در
   R31.
8. **Shadowsocks و VMess — انجام شد (R32، ۲۰۲۶-۱۲-۰۲):** import لینک/فهرست
   base64/v2rayN نوع ۱ و ۳ به recordهای typed، outboundهای `shadowsocks` و
   `vmess` روی هستهٔ pin‌شده، محدودیت‌های اعلام‌شدهٔ `alterId`/cipher/method و
   رد plugin، و cell پذیرش loopback برای هر دو. جزئیات در R32.

**ج) اثبات‌نشده — محدود به محیط/مجوز (شامل اجراشده ولی محدود):**
- **گروه ج — بخش ۱–۳ انجام شد (۲۰۲۶-۱۱-۲۱) و D22 روی pool واقعی در ۲۰۲۶-۱۱-۲۲ اثبات شد (یک مقصد/دو exit، بدون تعمیم):** A04/A06 در مقیاس واقعی
  (import کامل pool، health/refresh واقعی، CONNECT به ۴ مقصد روی ۶ exit، churn و exit مرده)
  روی نمونهٔ ایزوله اجرا شد و اعداد و شاهدهایش در «وضعیت فعلی» ثبت است؛ **بخش ۳:** pin غلط
  روی یک عضو TLS واقعی ۰ درخواست در شمارندهٔ مقصد و `cooling:exit_unreachable` داد و کنترل
  با pin حذف‌شده ۱ درخواست/۲۰۰ داد (یک عضو، بدون تعمیم)؛ **D22:** در ۲۰۲۶-۱۱-۲۲ با gate و
  مقصد شمارندهٔ تحت کنترل کاربر، شمارنده برای یک CONNECT دو بار شمرد و کلاینت فقط یک `OK 2`
  گرفت؛ با همان exit پین‌شده شمارنده ۱ ماند و کلاینت هیچ بایت بدنه نگرفت (یک مقصد/دو exit، بدون تعمیم؛
  جزئیات در «وضعیت فعلی»). UDP واقعی موضوعیت ندارد چون v1 پشتیبانی UDP ندارد. تصمیم‌های کاربر (۲۰۲۶-۱۱-۲۱)
  برای هر سه بخش: اشتراک پرداختی و نیمه‌خصوصی (pool خصوصی وجود ندارد)؛ استفادهٔ
  فقط‌خواندنی؛ **سقف یک transport probe به‌ازای هر عضو pool**؛ هیچ ترافیک مقصدی در بخش
  ۱؛ churn فقط با mode switch/refresh؛ اجرا روی نمونهٔ ایزوله با data-dir و portهای
  اختصاصی تا سرویس زنده و پروکسی دسکتاپ دست‌نخورده بماند؛ هیچ لینک/credential/دادهٔ
  اتصال خصوصی در repo، fixture، لاگ یا گزارش نباشد.
- **اجرای runtime روی arm64/riscv64/ppc64le — به‌تعویق‌افتاده (تصمیم کاربر ۲۰۲۶-۱۱-۲۱):**
  فقط amd64 در runtime آزموده شده (شامل payload RPM در container)؛ سه معماری دیگر فقط
  cross-buildاند. کاربر این کار را برای خود نه ارزشمند و نه امکان‌پذیر دانست؛ کار باز
  نیست و توسعهٔ نزدیک‌مدت محصول روی amd64 است.
- **نشست GNOME برای A11 — به‌تعویق‌افتاده (اولویت پایین، تصمیم کاربر ۲۰۲۶-۱۱-۲۱):**
  KDE اثبات شده، GNOME نه؛ این یک محدودیت شناخته‌شده است، نه کار معلق این چرخه.
- **نصب واقعی + سرویس تحت RPM:** payload `x86_64` یک RPM در container یک‌بارمصرف نصب و اجرا شد (بخش اجرای payload RPM)، ولی systemd واقعی/شروع سرویس در container ممکن نبود و نصب روی host مجاز نیست؛ اجرای RPM روی arm64/سایر معماری‌ها هم آزمون‌نشده است.
- **QUIC roaming و رفتار با exit عمومی کند/ناپایدار:** QUIC roaming به تغییر واقعی مسیر/اینترفیس شبکه نیاز دارد و در repo بازتولیدپذیر نیست؛ رفتار با exit عمومی کند/ناپایدار در بخش ۲ فقط مشاهده‌ای دیده شد (چند exit پیش از بایت اول شکست خورد و طبق قرارداد cooling شد)؛ آزمون سیستماتیک آن انجام نشد.

این موارد مجوز ضعیف‌کردن D-item نیستند.

### تصمیم‌های باز (پیاده‌سازی‌نشده یا تازه‌بسته‌شده — نیازمند تصمیم/مجوز)

1. **وضعیت مؤثر برای رکوردهای ذخیره‌شدهٔ gecko بدون رمز obfs — انجام شد (۲۰۲۶-۱۱-۲۱):** قاعدهٔ مشتق‌سازی R5 حالا این رکورد را هم می‌گیرد. `EffectiveStatus` (مالک واحد) یک رکورد `hysteria2` با `obfs = gecko` و رمز خالی را صرف‌نظر از status ذخیره‌شده (جز `invalid`) به `unsupported` با دلیل پایدار **`missing_obfs_password`** مشتق می‌کند — همان رشته‌ای که import در `15d2acb` برمی‌گرداند. شرط یک‌بار در `contract.Hysteria2ObfsPasswordMissing` تعریف شده و import، view، probe و سازندهٔ کانفیگ sidecar همگی از همان استفاده می‌کنند. `pool.Dialable` این رکورد را رد می‌کند (پس `dialableRecords` آن را به engine نمی‌دهد)، probe انتقالی آن را بدون dial رد می‌کند، و `engine.prepareSidecar` هم به‌عنوان defense-in-depth آن را پیش از تولید کانفیگ کنار می‌گذارد، بدون افزودن به `Excluded` تا state بازنویسی نشود؛ مسیر `AddExit` هم همین رکورد را پیش از commit/Sync با خطای `unsupported` رد می‌کند تا گروه سالم handoff خود را از دست ندهد. exitهای سالم hysteria2 (gecko با رمز و hysteria2 بدون obfs) دست‌نخورده می‌مانند؛ اگر فقط رکورد خراب باشد sidecar کانفیگی نمی‌سازد و مسیر مستند «هیچ exit قابل استفاده نیست» (`pool_unavailable`، بدون direct) برقرار است؛ `singbox.Generate` هنوز هر exit غیرقابل استفاده را رد می‌کند. **شواهد:** تست‌های `TestEffectiveStatusDerivesStoredGeckoWithoutObfsPassword` (pool)، `TestStoredGeckoWithoutObfsPasswordDoesNotBreakTheGroup` و `TestAddExitRejectsStoredGeckoWithoutObfsPassword` (engine با `singbox.Generate` واقعی)، `TestStoredGeckoWithoutObfsPasswordIsIsolated` و `TestOnlyStoredGeckoWithoutObfsPasswordFailsClosed` (control؛ شامل برابری بایت‌به‌بایت state)، `TestTransportProbeSkipsStoredGeckoWithoutObfsPassword` (probes)، و `TestGenerateValidation`/`TestGenerateAcceptsGeckoWithPassword` (singbox) پیش از رفع روی HEAD `c5d48b4` (با تنها shim ثابت/helper قرارداد) fail دادند و پس از رفع pass شدند. `gofmt -l` روی فایل‌های تغییرکرده خالی؛ `go vet ./...` و `go build ./...` exit 0؛ `go test -count=1 ./...` سبز (۱۷/۱۷ پکیج، acceptance **۱۱۷٫۲۶۱s**، گیت‌ها خاموش). **بازبینی مستقل:** دور اول `Ready with nits` (یادداشت کهنهٔ پلن، نبود گارد `AddExit`، کامنت قرارداد) و پس از رفع، دور تأیید **Ready**؛ تست‌های هدفمند و `-race` روی دو تست engine gecko سبز. **باقی:** اگر گروه hysteria2 پیش از این رفع یک‌بار به‌خاطر همین رکورد fail کرده باشد، رکوردهای سالم آن گروه در state با `unsupported`/`sidecar_unavailable` ذخیره شده‌اند و طبق قاعدهٔ «پروتکل پشتیبانی‌شده status ذخیره‌شده را نگه می‌دارد» تا refresh/import دوباره خودکار برنمی‌گردند؛ این تغییر عمداً state را بازنویسی یا مهاجرت نمی‌کند. commit محلی همین تغییر (پیام: `fix(pool): derive stored gecko without obfs password as unsupported`).
2. **R13 — انتخاب فنی tray (۲۰۲۶-۱۱-۲۳):** library/implementation tray هنوز انتخاب و
   pin نشده؛ R13-A باید pure-Go بودن، static build، منو/نوتیفیکیشن، رفتار KDE و
   نبود watcher در GNOME/SSH را اثبات کند. اگر گزینهٔ قابل اتکا پیدا نشد، تغییر
   به cgo/باینری جدا یا تعویق tray تصمیم کاربر است؛ fallback بی‌صدا مجاز نیست.
3. **R27 — آستانهٔ هشدار/نگهبان بر پایهٔ exit اثبات‌شده (ثبت ۲۰۲۶-۱۲-۰۱؛ کاربر
   A–D را در ۲۰۲۶-۱۲-۰۷ انتخاب کرد؛ پیاده/تست ۲۰۲۶-۱۲-۰۸):** هشدار سبک
   `healthy==0` (A)، sweep bounded همان نگهبان (B)، تأیید/لغو all-proxy در
   CLI/tray (C) و نمایش additive `usable`/`healthy`/reason (D) انجام شدند و با
   `v1.26.0` منتشر شدند. شاهد/قیدها/checkها در بخش R27.
4. **مورد دیگری در این بررسی یافت نشد.** این ادعا فقط تا همین بررسی اعتبار دارد.

### نقطهٔ شروع جلسهٔ بعد

**قدم بعد (۲۰۲۶-۱۲-۲۶): R16-I-3 A..D پیاده/runtime-اثبات‌شده و بازبینی/تست مستقل‌شده‌اند؛ E مستندات نهایی/آمادگی انتشار انجام شد و تصمیم D60 (بدون بخش `Post-install / migration commands`؛ نبود تغییر helper/wire/lease از `v1.29.0` تأیید شد) گرفته شد. انتشار `v1.30.0` در ۲۰۲۶-۱۲-۲۶ کامل شد: commit `ae0aadccf4772e48c1375232ea371dc887e17a08` با annotated tag object `42bc9ba92f4e134824a2636b9e70245a2612419b` به هر دو remote push شد؛ CI `51850931034` (main) و `51851682953` (tag) سبز شدند؛ Release run `51851682958` موفق شد و GitHub Release id `497754796` با ۱۷ دارایی، بدون draft/prerelease و بدون بخش `Post-install / migration commands` منتشر شد؛ `SHA256SUMS`/tarball amd64 (`sha256sum --check` = `OK`) و باینری استخراج‌شده (`RouteLatch v1.30.0`، commit `ae0aadccf4772e48c1375232ea371dc887e17a08`، build date `2023-11-14T22:13:20Z`) تأیید شدند؛ در آن زمان آخرین انتشار عمومی `v1.30.0` بود و اکنون `v2.0.0` آخرین انتشار است و کار باز v1 ندارد.**
شاهد D در `spike/tun/evidence/r16i3-2026-12-25/`
(`۸۱۲ PASS/۰ FAIL/۰ BLOCKED؛ S10 شامل ۴۵۱ PASS`) ثبت شده‌اند؛
full suite overlay ۳۴ پکیج ok با ۵ no-test و race/vet/gofmt/bash -n تمیز؛
resolve در exit با fixture map محلی اثبات شد (هیچ public resolver/real-exit
probe اجرا نشد) و `state=applying` unit-tested با runtime probeهای بدون direct
fallback است. سابقهٔ زیر برای `v1.29.0` حفظ می‌شود:

**قدم بعد (۲۰۲۶-۱۲-۲۳): R16-I-1 (DNS-through-pool) A..G کامل شد.** A..F با
fixture محلی/`--internal` و `resolv.conf` لوپ‌بک اثبات و هر واحد `Ready` شد (۳۴۰ PASS/
۰ FAIL/۰ BLOCKED؛ `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`)؛ G مستندات در
`93fed5c`/`d9b469b` نهایی شد. بازبینی مستقل نهایی `d9b469b`+`6eaaf5c` verdict
`Ready with findings` داد (بدون یافتهٔ blocking؛ non-blocking minors در commit نهایی
مستندات بسته شدند). تست مستقل offline در `6eaaf5c` (بدون host/network/DNS/live):
overlay setup؛ `gofmt -l cmd internal` خالی؛ `git diff --check` تمیز؛
`CGO_ENABLED=0 go build ./...` و `go vet ./...` exit 0؛ full suite با CI overlay
GOFLAGS: run1 33 ok/1 fail/5 no-test (flake `TestStalePoolEndpointProposalIsRedactedAndRecheckable`
— `${expires_at}` fractional digits matched `8443`؛ isolated rerun PASS)، run2 33/1/5
(flake شناخته‌شدهٔ `TestSessionBusHandshakeHonoursDeadline/tray_probe`؛ isolated rerun
PASS)، run3 34 ok/0 fail/5 no-test سبز؛ `CGO_ENABLED=1 go test -race -count=1
./internal/diagnostics ./internal/control ./internal/proposals ./internal/probes`
4/4 ok. D81/A26 (`1ad1665` پیاده‌سازی، `9b198ba` رفع یافته‌ها، رکورد `818d673`) با
verdict `Ready` و تأیید کاربر پیش از انتشار در `6eaaf5c` روی main ادغام شد؛ scope
`v1.29.0` (minor) شامل DNS-through-pool و D81/A26 است. **انتشار (۲۰۲۶-۱۲-۲۳):** `v1.29.0` روی commit `3060e15` با annotated tag `b37364a8…`، CI GitHub `51423747090`، Release `51425028593` (id `495164993`، ۱۷ دارایی) و بررسی checksum/tarball موفق منتشر شد؛ heading دقیق D60 (`## Post-install / migration commands` با `sudo routelatch tun setup`) در یادداشت انتشار هست. **قدم بعد:** ندارد؛ هیچ کار باز v1 نمانده است. محدودیت‌های اثبات
(systemd-resolved/LAN/app-DoH فقط شبیه‌سازی source-faithful، پنجرهٔ ~۱٫۲s
سرویس‌پایین D29/R-25 به‌عنوان limit نه fail-closed، tray فقط offline-unit، سازگاری
helper قدیمی با fixture/seam، probeهای گذار bound به `rl-tun0`) و D21 طبق schema
موجود ثبت شده‌اند.**

batch نشانه‌های DNS (D78) با `v1.28.0` و رد پیشنهاد خودکار IP-literal (D79) با
`v1.28.1` منتشر شدند و آزمون runtime گیت‌شدهٔ DNS از TUN همچنان محدودیت مستند
است؛ R27 (D70؛ A–D) با `v1.26.0` و batch D73–D77 با `v1.27.0` منتشر شدند. شاهد اولیه (pool
با `usable > 0` و `healthy == 0`، پنجرهٔ all-proxy و قطعی `stopped`) و گزینه‌های
A–D در بخش R27 همین سند ثبت شده‌اند. R29 (D57؛ مدیریت healthy و بازبینی egress) در همین تاریخ پس از
دو دور بازبینی و verdict نهایی `Ready` با `v1.13.0` منتشر شد؛ R28 (پاسخ‌گویی tray
در طول job؛ D56) پیش‌تر با `v1.12.0` و R26 (آلیاس‌های CLI) با `v1.10.0` منتشر
شده بود. وضعیت انتشار همه در بخش‌های R29/R28/R26 و «کار جاری» آمده است.
R31 (REALITY) و R32 (Shadowsocks/VMess) هم در ۲۰۲۶-۱۲-۰۲ پیاده/تست و با
بازبینی مستقل بسته شدند و همراه با `v1.14.0` (minor) منتشر شدند. R38 (D62؛
گسترش env proxy) در ۲۰۲۶-۱۲-۰۳ پیاده/تست و یافته‌های بازبینی مستقل آن رفع شده
است، بازبینی مستقل آن `Ready with findings` گرفت و با `v1.18.0` (minor) منتشر شد. R39 (بازنگری D56؛ انتخاب exit در طول probe jobها) در همان روز پیاده/تست و با `v1.18.1` (patch) منتشر شد. R40 (D63؛ آزمون همهٔ exitهای usable و `--limit`) هم در ۲۰۲۶-۱۲-۰۳ پس از دو دور رفع یافتهٔ بازبینی با verdict نهایی `Ready` و با `v1.19.0` (minor) منتشر شد. R41 (D64؛ فهرست مستقیم `bypass`) در ۲۰۲۶-۱۲-۰۳ پس از شش دور بازبینی مستقل با verdict نهایی `Ready` و با `v1.20.0` (minor) منتشر شد. R42 (بازنگری D34؛ دامنهٔ registrable برای پذیرش suffix پیشنهاد) در ۲۰۲۶-۱۲-۰۴ پس از سه دور بازبینی مستقل با verdict نهایی `Ready` و با `v1.21.0` (minor) منتشر شد. R16-I-1A..F (DNS؛ D80/A25) پیاده/با fixture محلی اثبات و Ready شدند و G مستندات نهایی/بازبینی‌شده است؛ D81/A26 در `6eaaf5c` ادغام شد و `v1.29.0` در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد؛ R27 (D70) با `v1.26.0` منتشر شد.

1. `AGENTS.md` و همین بخش (مخصوصاً R15 برای تاریخ capability و R14 برای تاریخ انتشار) را
   بخوان؛ `git status` و `git log --oneline -5` را با HEAD ثبت‌شده مقایسه کن؛
   تغییر/دادهٔ کاربر را حفظ کن.
2. وضعیت مرجع تا ۲۰۲۶-۱۲-۰۸ (تاریخی؛ به‌روزرسانی‌های بعدی در بالا و بخش R16-I-1 آمده‌اند): **`v1.26.0` آخرین ریلیز عمومی در آن تاریخ است و R1–R15 و
   R16-A..H از نظر پیاده‌سازی/پذیرش بسته‌اند؛ R16-J-1 تا R16-J-6 انجام شدند؛
   J-5 شاهد real-exit نداد (۰/۱۰) و J-6 ماتریس A18 را ۲۰/۲۰ با limits پذیرفت؛
   R16-I-1A..F (DNS؛ D80/A25) پیاده/با fixture محلی اثبات و Ready شدند؛ G مستندات
   نهایی/بازبینی‌شده است و D81/A26 در `6eaaf5c` ادغام شد؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳
   روی `3060e15` منتشر شد؛ هیچ کار باز v1 نمانده است. batch پس از `v1.7.0` (R22–R24) پیاده/تست و پس از بازبینی مستقل با
   `v1.8.0` (minor) منتشر شد؛ R21 با `v1.7.0` منتشر شد. batch R25 (D49–D53)
   پس از دو دور رفع یافتهٔ بازبینی و verdict نهایی `Ready` با `v1.9.0` (minor)
   منتشر شد، batch R26 (D54؛ آلیاس‌های CLI) با `v1.10.0` (minor)، آیکن
   tray با `v1.10.1` و `v1.10.2` (patch)، batch ترمینال/VPS (D55) با
   `v1.11.0` (minor)، R28 (D56؛ منوی tray در طول job) با `v1.12.0` (minor)،
   R29 (D57؛ مدیریت healthy و بازبینی egress) با `v1.13.0` (minor)، R30
   (full-cone مسیر direct UDP) با `v1.13.1` (patch)، R31/R32 (REALITY و
   Shadowsocks/VMess) با `v1.14.0` (minor)، R33/R34 با `v1.15.0`، R36 با
   `v1.16.0`، R37 (D61؛ پیشنهاد TLS stall مستقیم) با `v1.17.0` (minor)، R38
   (D62؛ env proxy گسترده) با `v1.18.0` (minor)، R39 (بازنگری D56؛ انتخاب exit
   در طول probe) با `v1.18.1` (patch)، R40 (D63؛ آزمون همهٔ exitها و `--limit`)
   با `v1.19.0` (minor)، R41 (D64؛ فهرست مستقیم `bypass`) با `v1.20.0` (minor)
   و R42 (بازنگری D34؛ دامنهٔ registrable برای پذیرش suffix پیشنهاد) با `v1.21.0`
   (minor) منتشر شدند، patch سازگاری `NO_PROXY` با httpx با `v1.21.1`، R44
   (D65؛ گارد مقصدهای pool در پیشنهادها) با `v1.21.2` (patch)، R43-6
   (D66؛ `ALL_PROXY` اختیاری روی SOCKS5) با `v1.22.0` (minor)، R43-7
   (سخت‌کردن offline sniff QUIC) با `v1.22.1` (patch)، R43-2 (UDP
   شادوساکس/VMess و رفع رگرسیون relay پاسخ pool) با `v1.23.0` (minor)، R43-3
   (UDP روی XHTTP برای VLESS/Trojan بدون flow) با `v1.24.0` (minor)، R43-4
   (passive `udp_capability` و failover opt-in؛ D69) با `v1.25.0` (minor)،
   patch `v1.25.1` (رفع رقابت درخواست restart دستی پس از ready) و R27
   (D70؛ هشدار/نگهبان healthy==0 و تأیید all-proxy) با `v1.26.0` (minor) منتشر شد.
   R16-I-1A..F پیاده/Ready و G مستندات نهایی/بازبینی‌شده است (`Ready with findings`؛ minors بسته شد)؛ D81/A26 در `6eaaf5c` ادغام شد و `v1.29.0` در ۲۰۲۶-۱۲-۲۳ روی `3060e15` منتشر شد.**
   **R16-A تا R16-H انجام، بازبینی و پذیرفته
   شدند (A17 = Accepted with limits؛ F: کد/KDE گیت‌شده؛ G: setup/packaging/docs؛
   code fixes `7ff128c`؛ H `a8ee4d3`). tag annotated `v1.2.0` (object
   `cda1fe35…`)، CI `45984462533` (attempt 2) سبز، `Release` `45985695347` و
   Release عمومی id `460485888` با ۱۷ دارایی. **آخرین کد محصول در زمان
   `v1.2.1` `2d4da2a` بود**
   (warning وضعیت R-28؛ commits `cd1c848`+`2d4da2a`) و **شاهد
   post-release `d36361b`** است؛ بازبینی مستقل رفع PASS شد و اجرای off-link روی
   `2d4da2a` ۳۶/۰/۰ داد. شاهد panel contrast `9f89518` (اولیه `3616d11`) است؛
   **وضعیت فعلی: code `2d4da2a`، R-28 evidence `d36361b`، panel evidence `9f89518`**
   و commit مستندات بعد از آن. patch `v1.2.1` از همین revision با تگ annotated
   `03610063…` روی `d90e17a`، CI `46037851906`، `Release` `46038540738` و
   Release عمومی id `460876153` (۱۷ دارایی) منتشر شد. R16-I/J research
   انجام شد (`Ready for decision`)؛ D31/D32 مسیر را تعیین کردند؛ R16-J-1 در
   ۲۰۲۶-۱۱-۲۸ قرارداد/پذیرش pilot UDP را نوشت، بازبینی و در ۲۰۲۶-۱۱-۲۹
   تأیید شد؛ R16-J-2 همان تاریخ مسیر UDP را در engine/frontend پیاده کرد و
   بازبینی `Ready` گرفت؛ R16-J-3 در ۲۰۲۶-۱۱-۳۰ مسیر TUN/configure/flush را
   پیاده و runtime-verified کرد (`Ready with findings`؛ جزئیات در بخش R16-J) و
   R16-J-4 در همان تاریخ transport/exit و ماتریس payload را پیاده و
   runtime-verified کرد (`Ready with findings`)؛ **R16-J-5 در ۲۰۲۶-۱۱-۳۰ نمونهٔ
   واقعی pool را اجرا کرد ولی عبور UDP را نشان نداد (۰/۱۰)؛ R16-J-6 در همان
   تاریخ ماتریس A18 را ۲۰/۲۰ PASS با محدودیت‌های مستند اجرا کرد و A18 پذیرفته
   شد، پس R16-J کامل است و بازبینی مستقل batch J-6 نیز `Ready with findings`
   شد**؛ R16-I-1 تحقیق جامع/اصلاح‌شده دارد و در ۲۰۲۶-۱۲-۱۹ طرح/تصمیم‌های ۱–۱۶
   آن با D80/A25 تأیید شد؛ A..F پیاده/با fixture محلی اثبات و Ready شدند و G مستندات
   نهایی/بازبینی‌شده است؛ D81/A26 در `6eaaf5c` ادغام شد و `v1.29.0` در ۲۰۲۶-۱۲-۲۳
   روی `3060e15` منتشر شد؛ `v1.5.0` تا `v1.8.0` منتشر شدند. implementation
   هر task قرارداد/پذیرش و تأیید جدا می‌خواهد. `v1.1.0` سطح کنترل tray (R15)،
   `status.resume_requires_restart` و lifecycle restart سطح process را اضافه کرد:
   تگ annotated `7abe9704f66cbcc78fe6340093e8a365324b9407` روی
   `532c1697da6140fdfd5258dc98da2c1f7927cc61` (`532c169`، هر دو remote)، CI سبز
   `45796357850`، `Release` `45800238447` و Release عمومی id `459257636` با ۱۷
   دارایی و body آغازشده با «RouteLatch v1.1.0 — tray control surface». `v1.0.1`
   اولین ریلیز ساخته‌شده در CI است: تگ
   annotated `4462cc86` روی `d14da10` (هر دو remote)، CI سبز `45517940277`،
   `Release` `45521099138` (job انتشار `138895476159`) و Release عمومی با ۱۷
   دارایی‌ و digests منطبق. پیش از آن سه تلاش و یک دور رفع ثبت شد (gate
   annotated؛ draft با endpoint تگ 404؛ یادداشت‌های commit‌محور) و جزئیاتشان در
   همین بخش و `docs/release-readiness.md` است. **محدودیت‌های باز (کار v1
   نیستند):** پنجرهٔ create→id می‌تواند draft یتیم بگذارد؛ `check` صفحه‌بندی را
   با `per_page=100` فرض می‌کند؛ مسیر fail/cleanup فقط stub شده است؛
   `workflow_dispatch` اجرا نشده؛ و flakiness گاه‌به‌گاه step `Test` در CI دیده شد.
   محدودیت‌های R15-H (بدون اسکرین‌شات؛ Wayland/GNOME، desktop set/restore و
   autostart اجرانشده؛ proposal accept/recheck/clear و pool remove/test فقط با
   تست واحد؛ non-amd64 runtime-untested) در
   `spike/tray/evidence/r15h-acceptance-2026-11-26.md` است. در آن
   به‌روزرسانی، آخرین commit مستندات `902959f` بود؛ پس از انتشار `v1.2.1`
   (روی `d90e17a`)
   شاهد host TUN-active در `39c6c4f`
   (اجرای محصول روی `6f51554`) اضافه شد و در `bc7428e` مستند شد، و رفع test-only
   رقابت قفل `TestLaunchTrayUnavailable` در `902959f` انجام شد؛ CI آن
   (run `46069056473`) سبز است. **پس از `v1.2.1`، R17 (`7b25e14`) و R18
   (`fb0392f`+`a2e42ae`) کد محصول را تغییر دادند؛** CI/`Release` `v1.2.0` روی
   `a8ee4d3` و `v1.2.1` روی `d90e17a` سبز/موفق بودند و `v1.2.1` منتشر شد.
   `v1.3.0` با تگ annotated `e0acb5f2…` روی `dae857a` منتشر شد (Release id
   `461181047`، ۱۷ دارایی) و اجرای CI خود تگ با یک فلیک procfs در
   `TestLaunchSupervisorPIDFDOpenFailureUsesRawKill` قرمز شد؛ رفع test-only
   `87cc759` همان اسکن را به شرط زنده‌بودن process محدود کرد و به‌دلیل test-only
   بودن، release تازه نساخت. **در آن مقطع، آخرین ریلیز `v1.4.0` روی `14e8040` بود و آخرین
   commit تست‌فقط `2b838da`.** **batch R19 در `fad271f` (کد) و
   `13d4b4f` (مستندات) commit شد؛ بازبینی اول Not ready داد و رفع‌ها در
   `60aa7a1`، nitهای پایانی در `14e8040` و رفع تست post-release در `2b838da`
   اعمال شدند؛ وضعیت کامل در R19 ثبت شده است.**
   flakiness گاه‌به‌گاه step `Test` در CI دیده شد و R18 آن را رفع کرد. دو رفع
   test-only جدا ثبت
   شده‌اند: `TestLaunchCancellationStopsSupervisorAndChildren` در `e4859db` و
   `TestLaunchTrayUnavailable` در `902959f` که روی `bc7428e` در دو تلاش با
   `app.lock is still locked: resource temporarily unavailable` شکست خورد. علت:
   `Launch` روی رویداد `error` سوپروایزر برمی‌گردد و `abortStartup` این رویداد را
   پیش از `closeStartupHandles` (آزادکردن `app.lock`) می‌فرستد؛ قفل چند
   میکروثانیه بعد آزاد می‌شود و نشت نیست. رفع فقط تست را با
   `assertUnlockedEventually` (poll ۱۰ms، مهلت ۵s) به انتظار شرط تغییر داد؛
   رفتار محصول تغییر نکرد. R18 برخلاف آن دو، رفتار محصول را تغییر داد (handler
   سیگنال پیش از readiness و اولویت quit صریح بر exit status تری).
3. تصمیم D27: trigger انتشار، push تگ annotated `v*` است؛ هر ۱۷ دارایی در CI
   ساخته و پس از تأیید خودکار منتشر می‌شوند؛ هیچ ساخت/آپلود محلی در جریان
   ریلیز نیست. قاعدهٔ انتخاب batch در `AGENTS.md` و دروازهٔ CI سبز روی commit
   تگ دست‌نخورده‌اند.
4. ترتیب R14: (a) انجام شد (workflow + dry-run بدون انتشار؛ runهای
   `45397329232`، `45399453678`، `45400769014`، `45422318159` و dry-run نهایی
   `45463989732` روی `02e3226`؛ رفع یافته‌ها `952276e`/`02e3226`)
   → (b) بازبینی مستقل انجام شد (دور اول Not ready، دور دوم Ready with findings،
   تأیید نهایی بسته) و merge شد → (c) انجام شد: پس از حذف draft با مجوز کاربر،
   رفع `d14da10` بازبینی مستقل را گذراند، تگ روی همان commit بازسازی و `Release`
   `45521099138` منتشر شد. `workflow_dispatch` همچنان اجرا نشده است.
5. برای هر تغییر: YAML/shell parse، dry-run کامل، دو اجرای packaging با
   `SHA256SUMS` یکسان، `check-artifact.sh`/`check-package.sh`، و بازبینی مستقل.
   انتشار batch واجد شرایط طبق مجوز ایستادهٔ `AGENTS.md` (۲۰۲۶-۱۱-۲۶) بدون
   درخواست جدا مجاز است؛ هر تغییر میزبان مجوز جدا می‌خواهد.
6. شواهد را از `docs/contracts.md`، `packaging/README.md` و اجرای واقعی CI
   بردار، نه از حافظه؛ اگر رفتار GitHub Actions یا محدودیت runner با فرض‌ها فرق
   داشت، تصمیم را با کاربر باز کن و gate را بی‌صدا ضعیف نکن.
7. پایان هر task: ردیف R15/R16 (یا R14 برای تاریخ انتشار)، HEAD، checks واقعی و
   قدم بعدی را همین‌جا به‌روز کن. R15-0 تا R15-H و انتشار `v1.1.0` کامل شدند؛
   R16-A/B/C/D/E/F/G/H انجام شدند (A17 = Accepted with limits؛ F: کد؛ KDE
   گیت‌شده؛ G: setup/packaging/docs؛ H شاهد/validator) و `v1.2.0` منتشر شد.
   رفع post-release R-28 (`cd1c848`+`2d4da2a`) و شاهد `d36361b` در `d90e17a`
   منتشر شدند و patch `v1.2.1` عمومی است؛ TUN-active واقعی روی یک هاست Plasma/X11
   با helper/tray/restore/uninstall PASS شد (`39c6c4f`، مستند در `bc7428e`) و
   رقابت قفل تست `TestLaunchTrayUnavailable` در `902959f` رفع شد (CI
   `46069056473` سبز)؛
   R16-J-1 قرارداد/پذیرش pilot UDP را نوشت و در ۲۰۲۶-۱۱-۲۹ تأیید شد؛ R16-J-2
   همان تاریخ مسیر UDP را در engine/frontend، R16-J-3 در ۲۰۲۶-۱۱-۳۰ مسیر TUN/
   configure/flush و R16-J-4 transport/exit و ماتریس runtime را پیاده کردند؛
   R16-J-5 نمونهٔ واقعی pool را اجرا کرد (۰/۱۰) و R16-J-6 ماتریس A18 را ۲۰/۲۰
   PASS با محدودیت‌های مستند پذیرفت؛ **R16-J کامل و A18 Accepted with limits است
   و هیچ کار باز v1 نمانده است؛ R16-I-1A..F پیاده/Ready و G مستندات نهایی/بازبینی‌شده
   است و D81/A26 در `6eaaf5c` ادغام شد؛ `v1.29.0` در ۲۰۲۶-۱۲-۲۳ (tag روی `3060e15`) منتشر شد.** `v1.5.0`، `v1.5.1`، `v1.6.0`، `v1.7.0` و `v1.8.0` منتشر
   شدند؛ batch R22–R24 با `v1.8.0` (minor) منتشر شد؛ batch R25 (D49–D53) پیاده و
   تست شده، یافته‌های بازبینی مستقل آن رفع شده، و **در انتظار بازبینی مجدد و
   انتشار (minor) است**. محدودیت‌های ثبت‌شده در بخش R25 (env بدون login/systemd
   واقعی، تری بدون notifier زنده، نبود rpmbuild در worker و caveat چند-instance)
   همچنان پابرجایند.
   موارد آزمون‌نشده (Wayland/GNOME،
   اسکرین‌شات، desktop set/restore، autostart، proposal accept/recheck/clear،
   pool remove/test، runtime غیر-amd64، Login/autostart و service
   install) فقط با مجوز/محیط جدا انجام می‌شوند و کار باز R15 نیستند.

### مسائل و حدود مجوز

- **تصمیم‌های کاربر ثبت‌شده (۲۰۲۶-۱۱-۱۸):** مسیر `/home/...` که در تاریخچهٔ `spike/` مانده
  با بازنویسی در یک کپی پاک می‌شود (تاریخچه‌ای را که product نگه می‌دارد بازنویسی نمی‌کنیم)؛
  بررسی رسمی نام/علامت فعلاً لازم نیست و نام حفظ می‌شود؛ ایمیل committer قابل‌انتشار است؛
  و push مجاز است. شاهد کامل در `docs/release-readiness.md`.
- **remoteها (۲۰۲۶-۱۱-۲۳):** `origin` یک remote با fetch از forgejo `routelatch.git`
  و دو push URL است: forgejo و GitHub `m-hosseinpour/routelatch.git`؛
  `git push origin main` هر دو مقصد را به‌روزرسانی می‌کند و remote جداگانهٔ `github`
  وجود ندارد. **فقط GitHub عمومی است**؛ تغییرهای قبلی که `github` را remote دوم
  ثبت کرده‌اند snapshot تاریخی‌اند.
- **مجوز/ممیزی:** D20 با Apache-2.0 بسته شد (R3)؛ source offer و بستهٔ انتشار در R8 فراهم
  شدند. D22 (نقطهٔ تعهد CONNECT) با موافقت کاربر ثبت شد.
- **مجاز بدون درخواست تازه:** build/test محلی، دریافت وابستگی عمومی، commit محلی،
  تغییر کد/مستندات پروژه.
- **نیازمند درخواست جدا:** نصب/فعال‌سازی سرویس (برای R7 انجام شد)، تغییر proxy/DNS/تنظیمات
  دسکتاپ، استفاده از اطلاعات اتصال خصوصی، آزمون خروجی‌های عمومی (اکنون در batch گروه ج)،
  و دستکاری پروژه‌ها/دادهٔ قبلی. push پس از یک batch تأییدشده، طبق قاعدهٔ
  تحویل `AGENTS.md` و تصمیم ۲۰۲۶-۱۱-۲۱، درخواست جدا نمی‌خواهد. tag/release طبق
  سیاست `AGENTS.md` و مجوز ایستادهٔ ۲۰۲۶-۱۱-۲۶ برای batchی انجام می‌شود که چیزی را
  که کاربر دریافت می‌کند تغییر می‌دهد (رفتار، قابلیت، بسته‌بندی، امنیت یا قرارداد
  کاربرمحور)؛ batch فقط‌مستند/شاهد push می‌شود و ریلیز نمی‌شود. هر انتشار همان
  دروازه‌های انتشار را دارد.
- **R15 و میزبان (۲۰۲۶-۱۱-۲۵):** کد/تست/build/commit محلی مجاز است. اجرای tray
  واقعی روی KDE با data-dir ایزوله (که یک آیتم tray و listener موقت می‌سازد) و
  تغییر واقعی پروکسی دسکتاپ و نصب/فعال‌سازی autostart/service مجوز جدا
  می‌خواهند. آزمون KDE نباید تنظیم میزبان را تغییر دهد؛ `desktop proxy set/restore`
  واقعی فقط با مجوز صریح و ترجیحاً در محیط ایزوله. D21 در کل R15 برقرار است.
- **تصمیم‌های کاربر برای گروه ج (۲۰۲۶-۱۱-۲۱، به‌روزشده ۲۰۲۶-۱۱-۲۲):** pool کاربر یک اشتراک
  **پرداختی و نیمه‌خصوصی** است و pool خصوصی وجود ندارد؛ استفادهٔ **فقط‌خواندنی** مجاز
  است. **بخش ۱:** حداکثر یک transport probe به‌ازای هر عضو pool، **هیچ ترافیک مقصدی**،
  و churn فقط با mode switch/refresh روی نمونهٔ ایزوله با data-dir/port اختصاصی. **بخش
  ۲:** مقاصد یک فهرست کوچک پایدار GETمحور است که هماهنگ‌کننده انتخاب می‌کند؛ IPv4/HTTP
  فقط‌خواندنی و بدون body حساس؛ UDP واقعی موضوعیت ندارد چون v1 پشتیبانی UDP ندارد. **بخش
  ۳:** یک عضو TLS واقعی با pin اشتباه و یک کنترل، هر کدام یک CONNECT؛ شمارندهٔ سمت مقصد از
  یک سرویس ثبت درخواست عمومی و بدون نگه‌داشتن token. **به‌روزرسانی ۲۰۲۶-۱۱-۲۲:** روش
  «exit تحت کنترل» لازم نشد؛ کاربر/هماهنگ‌کننده در ۲۰۲۶-۱۱-۲۲ صریحاً یک gate/مقصد تحت کنترل فراهم کرد که
  درخواست از exit واقعی forward می‌شود و پیش از پاسخ reset می‌کند. این همان پنجرهٔ
  pre-byte را فعال می‌کند؛ gate مقصد است، نه exit، و این روش در همان تاریخ اجرا شد.
  این تصمیم‌ها مجوز نصب سرویس، تغییر پروکسی/شبکهٔ میزبان یا خروجی سنگین نمی‌دهند.
- **تصمیم‌های کاربر (۲۰۲۶-۱۱-۲۰، به‌روزشده ۲۰۲۶-۱۱-۲۱):** ادامهٔ v1 در آن چرخه بدون
  گروه ج بود؛ در ۲۰۲۶-۱۱-۲۱ گروه ج به‌عنوان batch بعدی مجاز شد (A04/A06 در مقیاس
  واقعی، مقاصد دلخواه، churn، خروجی‌های عمومی واقعی، UDP واقعی، wire-level replay تا حد
  امکان؛ بخش ۳ در آن زمان نشان داد replay واقعی بدون exit تحت کنترل قابل اثبات نیست و بعداً در ۲۰۲۶-۱۱-۲۲ با gate/مقصد تحت کنترل کاربر اثبات شد). اشتراک کاربر پرداختی و نیمه‌خصوصی است؛ قواعد R4 عیناً برقرارند: فقط‌خواندنی،
  بدون لینک/credential/دادهٔ اتصال خصوصی در repo، fixture، لاگ یا گزارش، بدون بار سنگین
  روی نودهای مشترک، و روی نمونهٔ ایزوله با data-dir و portهای اختصاصی بدون تغییر سرویس
  زنده/تنظیم پروکسی دسکتاپ. سقف بار و فهرست مقاصد در تصمیم گروه ج بالا تثبیت شد.
  Windows، UDP از pool، Android و GUI «خارج از v1»اند؛ TUN در D29 به R16 (پس از
  v1) منتقل شد. A01 با شهادت کاربر بسته شد؛ runtime
  سه معماری و GNOME به‌تعویق افتادند. corrupt-state آفلاین زیر unit موقت در ۲۰۲۶-۱۱-۲۱
  انجام و مجوزش مصرف شد؛ سایر اقدام‌های میزبان مجوز جدا می‌خواهند.
