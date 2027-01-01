# گزارش فاز ۴ — راستی‌آزمایی، تکمیل دروازه CI و مشاهده‌پذیری خرد (VLESS+WS سمت سرور)

> دامنه: فقط `transport/internet/websocket/*`، `common/websocket/*`، `common/task/*` (فقط تست)، `.github/workflows/*` و فایل‌های گزارش. هیچ تغییر wire format، proto، policy، gRPC، کانفیگ یا پیش‌فرض‌های فاز ۲/۳ (heartbeat 30، idle 120، header 90، jitter 20) انجام نشد. همه افزوده‌های فاز ۴ با envهای موجود قابل خاموش‌شدن هستند.

## ۰) خلاصه commits (branch `ws-cf-phase4` از `ws-cf-phase3`)

| بخش | commit | عنوان |
|-----|--------|-------|
| V | `80304ca2` | اثبات حفظ فاصله دقیق با Jitter=nil و منفی‌نشدن gauge فعال |
| N1 | `6ae52751` | افزودن `goroutines` و شمارنده‌های `rejected{...}` به خط stats؛ انتقال لاگ‌های رد درخواست به debug |
| CI | `153e6310` | محدودکردن job `-race` به پکیج‌های دست‌خورده، افزودن job تست کامل و jobهای build جدا |
| CI fix | `175c90e5` | اصلاح URL دانلود geodata به مسیرهای upstream (`geoip/geoip-lite` و `geosite/geosite`) با بررسی sha256 |
| Docs | (همین commit) | گزارش فاز ۴، بخش soak در runbook، ثبت گزارش‌های فاز ۲ و IR-CF و متن issue OCSP |

## ۱) V — راستی‌آزمایی (قبل از هر تغییر)

### V1 — مصرف‌کنندگان `task.Periodic` و اثبات رفتار قدیمی با Jitter=nil

فهرست کامل مصرف‌کنندگان `task.Periodic` در کل مخزن:

| فایل:خط | Jitter |
|---------|--------|
| `transport/internet/websocket/connection.go:59` (keepalive) | تنها مصرف‌کننده‌ای که Jitter دارد (فاز ۳، پیش‌فرض ۲۰٪) |
| `transport/internet/websocket/connection.go:85` (watchdog) | nil |
| `transport/internet/splithttp/hub.go:228` | nil |
| `app/dns/cache_controller.go:53` | nil |
| `app/dns/nameserver_udp.go:55` | nil |
| `proxy/vmess/encoding/server.go:44` | nil |
| `common/signal/timer.go:68` | nil |
| `common/signal/pubsub/pubsub.go:47` | nil |
| `common/task/periodic_test.go:14,43` | تست |
| `common/task/periodic_internal_test.go:13` | تست جدید |

- `common/task/periodic.go:23-28`: `nextInterval()` فقط وقتی `Jitter != nil` آن را صدا می‌زند؛ در غیر این صورت دقیقاً `t.Interval` برمی‌گردد.
- تست جدید `common/task/periodic_internal_test.go:11` (`TestPeriodicNilJitterKeepsExactInterval`): برای `Jitter == nil` و `Jitter` همانی، `nextInterval()` دقیقاً برابر `Interval` است. یعنی رفتار زمان‌بندی برای همه مصرف‌کنندگان قبلی بایت‌به‌بایت مثل قبل است.

### V2 — ایمنی gauge فعال در برابر double-close

- `transport/internet/websocket/connection.go:125-136`: `closeWithReason` کاهش `activeConns` و افزایش شمارنده علت بستن را داخل `c.closeOnce.Do(...)` انجام می‌دهد (`closeOnce` در `connection.go:37`). پس هر اتصال دقیقاً یک‌بار از gauge کم می‌شود.
- تست جدید `transport/internet/websocket/stats_test.go:11` (`TestActiveGaugeNeverNegative`): ۱۶ goroutine هم‌زمان `Close()` را صدا می‌زنند؛ در هر لحظه `active >= 0` بررسی می‌شود و مقدار نهایی باید ۰ باشد. نیازی به اصلاح production نبود (محافظ از قبل موجود بود).

### V3 — تست واچ‌داگ با override تست و دست‌نخورده‌بودن clampهای production

- `TestWatchdogClosesWhilePingWriteBlocked` در `transport/internet/websocket/connection_test.go:308` از override کوتاه تست استفاده می‌کند: `connection_test.go:336` مقدار `50*time.Millisecond` برای heartbeat و `150*time.Millisecond` برای idle به `newServerConnection` می‌دهد (بدون env).
- clampهای production دست‌نخورده‌اند:
  - `transport/internet/websocket/env.go:69-72`: اگر `idle < 2*heartbeat` باشد به `2*heartbeat` clamp می‌شود (با هشدار).
  - `transport/internet/websocket/connection.go:81-84`: فاصله بررسی واچ‌داگ `idleTimeout/2` است و اگر `idleTimeout >= 30s` و فاصله کمتر از ۱۵ ثانیه باشد به ۱۵ ثانیه افزایش می‌یابد.
- نتیجه: تست فقط مسیر override را می‌سنجد؛ مقادیر پیش‌فرض/کلمپ production تغییر نکرده‌اند.

### V4 — ثبت گزارش‌های قبلی به‌عنوان docs

- `REPORT-IR-CF.md` و `REPORT-WS-PHASE2.md` در commit مستندات این فاز به مخزن اضافه شدند (قبلاً untracked بودند).

### V5 — متن issue upstream برای race تیکر OCSP

- فایل `ISSUE-OCSP-RACE.md` نوشته شد (انگلیسی، فقط گزارش؛ ارسال نشد).
- race با تست موقت بازتولید شد: خواندن `certs[0]` در `transport/internet/tls/config.go:256` (مسیر handshake در `getNewGetCertificateFunc`) هم‌زمان با نوشتن `certs[index] = cert` در `transport/internet/tls/config.go:93` (کال‌بک `setupOcspTicker` که از `config.go:130` شروع می‌شود). تست موقت بعد از ثبت trace حذف شد.
- راه‌حل موقت در تست‌های WS: `parsedCert.OneTimeLoading = true` (در `transport/internet/websocket/ws_test.go`).
- این race در job `-race` با حذف پکیج `transport/internet/tls` از دامنه، به‌عنوان بدهی upstream ثبت شد. دلیل دوم حذف: تست `TestECHDial` در `transport/internet/tls/ech_test.go` به دسترسی شبکه به `https://cloudflare.com/cdn-cgi/trace` وابسته است و در محیط بدون دسترسی/timeout پنیک می‌کند.

## ۲) N1 — مشاهده‌پذیری خرد

### تغییرات

- `transport/internet/websocket/stats.go`:
  - شمارنده‌های اتمیک جدید: `rejectedPath`، `rejectedHost`، `rejectedUpgrade` (`stats.go:17-19`).
  - `rejectedSnapshot()` (`stats.go:39-41`).
  - `statsLogLine(...)` (`stats.go:45-50`) با قالب جدید:
    `websocket: stats active=%d closed{ping=%d,idle=%d,normal=%d} pings=%d pongs=%d goroutines=%d rejected{path=%d,host=%d,upgrade=%d}`
  - `resetStatsForTest()` هر ۹ شمارنده را صفر می‌کند (`stats.go:53-63`).
- `transport/internet/websocket/hub.go`:
  - host نامعتبر: `rejectedHost.Add(1)` + `errors.LogDebug` + همان پاسخ 404 (`hub.go:33-36`).
  - path نامعتبر: `rejectedPath.Add(1)` + `errors.LogDebug` + همان پاسخ 404 (`hub.go:39-42`).
  - خطای upgrade: `rejectedUpgrade.Add(1)` + `errors.LogDebugInner` + همان رفتار قبلی (`hub.go:56-59`).
  - `logStatsLoop` مقدار `runtime.NumGoroutine()` را به خط stats اضافه می‌کند (`hub.go:167-169`).
- پاسخ‌های HTTP تغییر نکردند (همان 404 برای host/path و همان خطای upgrade).
- `goroutines` **process-wide** است (`runtime.NumGoroutine`)، نه per-listener؛ در گزارش و runbook ذکر شده.

### تست‌ها

- `transport/internet/websocket/connection_test.go:550` (`TestRejectedHandshakeCounters`): سه سناریو (host mismatch → 404، path mismatch → 404، upgrade ناموفق → 400) و افزایش ۱/۱/۱ شمارنده‌ها.
- `transport/internet/websocket/connection_test.go:597` (`TestStatsLogLineIncludesNewFields`): وجود همه فیلدهای جدید در خط لاگ با مقادیر مشخص.

### نمونه خط لاگ جدید

```
websocket: stats active=12 closed{ping=1,idle=0,normal=7} pings=340 pongs=339 goroutines=58 rejected{path=2,host=0,upgrade=1}
```

توضیح فیلدها و «چه عددی سالم است»:

| فیلد | معنی | مقدار سالم |
|------|------|------------|
| `active` | تعداد اتصال‌های WS باز در این listener (gauge) | باید با تعداد واقعی کاربران متصل هم‌خوان باشد؛ نوسان طبیعی دارد |
| `closed.ping` | تعداد بستن به‌دلیل خطای ping | کم و متناسب با قطعی‌های شبکه؛ رشد ناگهانی = مشکل مسیر/کلاینت |
| `closed.idle` | تعداد بستن به‌دلیل بی‌فعالی (واچ‌داگ) | برای کاربر سالم تقریباً ۰؛ رشد مداوم = کلاینت pong نمی‌دهد یا heartbeat/شبکه مشکل دارد |
| `closed.normal` | بستن عادی (Close کلاینت/سرور) | طبیعی؛ با تعداد disconnectها هم‌راستا |
| `pings` | تعداد ping ارسال‌شده | با گذشت زمان رشد یکنواخت |
| `pongs` | تعداد pong دریافت‌شده | باید تقریباً برابر `pings` باشد (اختلاف کوچک به‌خاطر pingهای در پرواز) |
| `goroutines` | تعداد کل goroutineهای پروسه (process-wide) | بعد از هر اختلال سراسری باید به baseline برگردد؛ رشد پله‌ای = نشتی |
| `rejected.path` | handshake ردشده به‌دلیل path نامعتبر | باید نزدیک ۰ باشد؛ رشد = اسکن/کلاینت اشتباه |
| `rejected.host` | handshake ردشده به‌دلیل host نامعتبر | باید نزدیک ۰ باشد؛ رشد = اسکن/دومین اشتباه |
| `rejected.upgrade` | handshake ردشده به‌دلیل upgrade ناموفق | باید نزدیک ۰ باشد؛ رشد = درخواست غیر WS/اسکن |

## ۳) CI — بازطراحی workflow و نتیجه واقعی اجرا

فایل `.github/workflows/ci.yml` بازنویسی شد با ۴ job:

| job | محتوا |
|-----|-------|
| `test-race` | `go test -race -timeout 30m ./transport/internet/websocket/... ./common/websocket/... ./common/task/... ./transport/internet` (پکیج `tls` عمداً حذف شد؛ دلیل: race upstream OCSP + تست شبکه‌ای ECH) |
| `test` | بازیابی cache geodat + دانلود `geoip/geoip-lite.dat` → `resources/geoip.dat` و `geosite/geosite.dat` → `resources/geosite.dat` با بررسی sha256 + `go test -timeout 1h ./...` |
| `build` | `go build ./...` |
| `build-matrix` | `linux/amd64`، `linux/arm64`، `windows/amd64` با فلگ‌های release، `CGO_ENABLED=0`، `GOAMD64=v2` برای windows/amd64 |

### اجرای اول (ناموفق در job تست)

- run `53064511147` روی commit `153e6310` — https://github.com/pashaee/Xray-core/actions/runs/53064511147
- `test-race`: success
- `build`: success
- `build-matrix (linux, amd64)`: success
- `build-matrix (linux, arm64)`: success
- `build-matrix (windows, amd64)`: success
- `test`: **failure** در مرحله «Ensure Geodata Assets» — URLهای `.../release/geoip.dat` و `.../release/geosite.dat` در upstream وجود ندارند (HTTP 404). مرحله تست اجرا نشد.

### اصلاح و اجرای دوم (سبز)

- commit `175c90e5`: URLها به مسیرهای واقعی upstream (`geoip/geoip-lite.dat` و `geosite/geosite.dat`) با بررسی sha256 تغییر کرد.
- run `53065412240` روی commit `175c90e5` — https://github.com/pashaee/Xray-core/actions/runs/53065412240
- نتیجه واقعی هر job (همه `completed` / `success`):
  - `test-race`: success
  - `test`: success (شامل `go test -timeout 1h ./...` کامل)
  - `build`: success
  - `build-matrix (linux, amd64)`: success
  - `build-matrix (linux, arm64)`: success
  - `build-matrix (windows, amd64)`: success

## ۴) دروازه‌های کیفیت (محلی + CI)

- `go build ./...` → موفق.
- `go test ./transport/internet/websocket/... ./common/websocket/... ./common/task/...` → موفق.
- `go test -race -count=1 ./transport/internet/websocket/... ./common/websocket/... ./common/task/... ./transport/internet` (ویندوز، WinLibs gcc، `CGO_ENABLED=1`) → موفق:
  - `transport/internet/websocket` ok
  - `common/websocket` ok
  - `common/task` ok
  - `transport/internet` ok
- CI واقعی: run `53065412240` همه jobها سبز (بخش ۳).
- هیچ تست موجودی حذف یا شکسته نشد.

## ۵) جدول کامل env (فاز ۲ + ۳ + ۴)

| نام | پیش‌فرض | اثر | kill-switch / rollback |
|-----|---------|-----|------------------------|
| `XRAY_WS_HEARTBEAT_SECONDS` | 30s | فاصله ping دوره‌ای سمت سرور | `0` → بدون ping (رفتار قدیمی) |
| `XRAY_WS_IDLE_TIMEOUT_SECONDS` | 120s | آستانه بستن اتصال بی‌فعالی (فقط با heartbeat فعال) | `0` → واچ‌داگ خاموش |
| `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS` | 90s (فاز ۳) | تایم‌اوت خواندن هدر HTTP سرور WS | `0` → بدون تایم‌اوت (هشدار slowloris)؛ `4` → رفتار قدیمی |
| `XRAY_WS_TRUST_CF_IP` | خاموش | استخراج IP واقعی از `CF-Connecting-IP`/XFF فقط روی loopback | هر مقدار غیر از `1/true/yes/on` → خاموش |
| `XRAY_WS_HEARTBEAT_JITTER_PERCENT` | 20 | jitter ±درصد روی فاصله heartbeat | `0` → فاصله ثابت (رفتار فاز ۲)؛ بازه معتبر ۰..۵۰ |
| `XRAY_WS_STATS_LOG_SECONDS` | 300 | فاصله لاگ تجمیعی stats (شامل فیلدهای جدید N1) | `0` → لاگ دوره‌ای خاموش |

فاز ۴ env جدیدی اضافه نکرد؛ فیلدهای `goroutines` و `rejected{...}` در همان خط stats و با همان `XRAY_WS_STATS_LOG_SECONDS` منتشر می‌شوند. قاعده اولویت: مقدار صریح غیرصفر `heartbeatPeriod` در کانفیگ همیشه بر env اولویت دارد.

## ۶) بدهی‌های upstream ثبت‌شده

1. race تیکر OCSP در `transport/internet/tls/config.go` — متن issue در `ISSUE-OCSP-RACE.md` (ارسال نشده).
2. تست `TestECHDial` در `transport/internet/tls/ech_test.go` به شبکه خارجی وابسته است و در محیط بدون دسترسی/timeout پنیک می‌کند؛ به همین دلیل پکیج `tls` از job `-race` حذف شد.
