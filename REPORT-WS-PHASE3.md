# گزارش فاز ۳ — تثبیت و بهینه‌سازی VLESS+WS سمت سرور (فقط هسته)

> دامنه: فقط `transport/internet/websocket/*`، `common/websocket/*`، `common/task/*` (افزایشی)، `.github/workflows/*` و فایل‌های تست/گزارش. هیچ تغییر wire format، proto، کانفیگ اجباری، gRPC، policy، splithttp، dialer کلاینت یا `headers.go` مشترک انجام نشد.

## ۰) خلاصه commits

| ماژول | commit | عنوان |
|-------|--------|-------|
| M0 | `69ea065d` | تست‌های یکپارچه و double-close |
| M1 | `5342c33d` | واچ‌داگ مستقل از heartbeat |
| M2 | `72749a92` | jitter پیش‌فرض ±۲۰٪ |
| M3 | `0223cae4` | ReadHeaderTimeout پیش‌فرض ۹۰ ثانیه |
| M4 | `98992423` | شمارنده‌های داخلی و لاگ تجمیعی stats |
| M5 | `d4b9c9c6` | workflow CI با `-race` و build ماتریسی |
| M6 | `45a190e9` | benchmark خواندن/نوشتن؛ بدون تغییر بهینه‌سازی |

## ۱) M0 — راستی‌آزمایی و تست‌های یکپارچه

- `lastActivity` در سازنده‌های `common/websocket/handshake.go` (`Client` و `Upgrade`) از فاز ۲ مقداردهی می‌شد؛ تست‌های `TestLastActivityInitializedByConstructors` و `TestLastActivityUpdatesOnFrames` اضافه شدند.
- سناریوهای یکپارچه اضافه/تکمیل شد:
  - `TestIdleWatchdogClosesSilentClient`: کلاینت ساکت بدون pong در آستانه بسته می‌شود.
  - `TestIdleWatchdogKeepsPongingClientAlive`: کلاینت pong-ده بی‌ترافیک زنده می‌ماند.
  - `TestAbruptTCPCloseReleasesGoroutines`: قطع ناگهانی TCP بدون close frame؛ تعداد goroutine به baseline برمی‌گردد.
  - `TestConcurrentCloseNoPanic`: ۸ goroutine هم‌زمان `Close()`؛ بدون panic/deadlock (با `-race` تأیید شد).

## ۲) M1 — واچ‌داگ مستقل از heartbeat

- واچ‌داگ از `Execute` تسک heartbeat جدا شد و در `transport/internet/websocket/connection.go` یک `task.Periodic` مستقل شد.
- فاصله بررسی: `idleTimeout/2`؛ اگر `idleTimeout >= 30s` و فاصله کمتر از ۱۵ ثانیه باشد → ۱۵ ثانیه.
- هر دو تسک (`keepalive` و `watchdog`) در `Close` بسته می‌شوند.
- بستن اتصال محدود شد: `c.Conn.Close()` در goroutine با مهلت ۱۰۰ms؛ در صورت گیرکردن write (مثل ping روی peer مرده) `c.Conn.Conn.Close()` اجباری می‌شود تا deadlock رخ ندهد.
- تست بحرانی `TestWatchdogClosesWhilePingWriteBlocked` با `net.Pipe`:
  - قبل از اصلاح: FAIL پس از ~۷ ثانیه با پیام `watchdog did not close connection while ping write was blocked`.
  - بعد از اصلاح: PASS در ~۰.۲۵ ثانیه.

## ۳) M2 — jitter پیش‌فرض ±۲۰٪

- فیلد افزایشی `Jitter func(time.Duration) time.Duration` به `task.Periodic` اضافه شد؛ `nil` = رفتار قبلی بدون تغییر.
- کاربران `task.Periodic` بررسی شدند و همه با `Jitter == nil` بدون تغییر رفتار می‌مانند:
  `app/dns/cache_controller.go`، `app/dns/nameserver_udp.go`، `proxy/vmess/encoding/server.go`، `transport/internet/websocket/connection.go`، `common/task/periodic_test.go`، `transport/internet/splithttp/hub.go`، `common/signal/timer.go`، `common/signal/pubsub/pubsub.go`.
- env جدید: `XRAY_WS_HEARTBEAT_JITTER_PERCENT` (پیش‌فرض ۲۰؛ `0` = خاموش/ثابت؛ بازه معتبر ۰..۵۰؛ نامعتبر/خارج از بازه → ۲۰ + هشدار).
- تست‌ها: `TestJitterDuration` (۰ ثابت؛ ۲۰ در بازه ۰.۸..۱.۲ برابر و توزیع متنوع)، `TestPeriodicJitterApplied`، `TestResolveHeartbeatJitterPercent`.

## ۴) M3 — ReadHeaderTimeout پیش‌فرض ۹۰ ثانیه

- پیش‌فرض `defaultReadHeaderTimeoutSecond` از ۳۰ به ۹۰ تغییر کرد.
- دلیل: `cloudflared` اتصال idle مبدأ را در `keepAliveTimeout` پیش‌فرض ۳۰ ثانیه می‌بندد؛ تایم‌اوت سرور باید واضحاً بزرگ‌تر باشد تا همیشه cloudflared اول ببندد و race مرزی حذف شود.
- env بدون تغییر: `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS`؛ مقدار `4` همچنان رفتار قدیمی است؛ `0` خاموش با هشدار slowloris؛ نامعتبر/منفی → ۹۰.
- تست `TestResolveReadHeaderTimeout` به‌روزرسانی شد.

## ۵) M4 — مشاهده‌پذیری بدون تغییر API

- `transport/internet/websocket/stats.go`: شمارنده‌های اتمیک داخلی:
  - `activeConns` (gauge): افزایش در `newServerConnection`، کاهش دقیقاً یک‌بار در `closeWithReason` با `sync.Once`.
  - `closedPingFailed`، `closedIdle`، `closedNormal` بر اساس علت بستن.
  - `pingsSent` پس از ping موفق.
  - `pongsReceived` از `Conn.PongCount()` (شمارنده افزایشی در `nextFrame` روی `opPong`)؛ همگام‌سازی در `Read` و تسک‌های دوره‌ای چون خواندن pong-only داخل `nextFrame` بلاک می‌ماند و به `Read` برنمی‌گردد.
- لاگ تجمیعی info هر N ثانیه از شروع listener:
  `websocket: stats active=.. closed{ping=..,idle=..,normal=..} pings=.. pongs=..`
- env جدید: `XRAY_WS_STATS_LOG_SECONDS` (پیش‌فرض ۳۰۰؛ `0` = خاموش).
- لاگ‌های per-close فاز ۲ (B1/B2) از info به debug منتقل شدند.
- تست‌ها: `TestStatsCountersByCloseReason`، `TestStatsPingsAndPongs`، `TestResolveStatsLogInterval`.

## ۶) M5 — دروازه کیفیت (`-race` و CI)

- روی ویندوز با نصب WinLibs gcc و `CGO_ENABLED=1` اجرا شد:
  ```
  go test -race ./transport/internet/websocket/... ./common/websocket/... ./common/task/...
  ok  github.com/xtls/xray-core/transport/internet/websocket  6.461s
  ok  github.com/xtls/xray-core/common/websocket              2.577s
  ok  github.com/xtls/xray-core/common/task                   (cached)
  ```
- `go build ./...` → موفق.
- دو race از قبل موجود شناسایی شد:
  1. `common/task/periodic_test.go`: `value++` بدون همگام‌سازی → با `atomic.Int64` در تست اصلاح شد (فایل تست در دامنه).
  2. `transport/internet/tls/config.go` (`setupOcspTicker`): race قبلی upstream، خارج از دامنه H4 → در `transport/internet/websocket/ws_test.go` با `parsedCert.OneTimeLoading = true` دور زده شد و در گزارش ثبت شد.
- `.github/workflows/ci.yml` اضافه شد:
  - `push`/`pull_request` → `ubuntu-latest`، Go از `go.mod`، بازیابی/دانلود `geoip.dat` و `geosite.dat`، `go build ./...`، `go test -race -timeout 1h ./...`.
  - ماتریس build: `linux/amd64`، `linux/arm64`، `windows/amd64` با فلگ‌های رسمی release (`-trimpath -buildvcs=false -gcflags="all=-l=4" -ldflags="-X github.com/xtls/xray-core/core.build=... -s -w -buildid="`)، `CGO_ENABLED=0`، و `GOAMD64=v2` برای `windows/amd64`. بدون secret.

## ۷) M6 — benchmark و تصمیم بهینه‌سازی

فایل `common/websocket/benchmark_test.go` اضافه شد. baseline روی ویندوز (i5-12400F):

```
BenchmarkConnWrite-12    507820    4286 ns/op    0 B/op    0 allocs/op
BenchmarkConnRead-12    1000000    2022 ns/op    0 B/op    0 allocs/op
```

- مسیر پیوسته داده (binary frame) در خواندن و نوشتن از قبل `0 allocs/op` است.
- تخصیص مشکوک `payload := make([]byte, size)` در `nextFrame` فقط برای فریم‌های کنترل (ping/pong/close با اندازه ≤۱۲۵) رخ می‌دهد، نه مسیر پیوسته داده.
- شرط M6: نگه‌داشتن تغییر فقط در صورت بهبود ≥۱۰٪ در `allocs/op` یا `ns/op`. چون baseline صفر تخصیص است و بهبود ≥۱۰٪ حاصل نمی‌شود، هیچ تغییر production اعمال نشد؛ فقط benchmark و گزارش باقی ماند.

## ۸) جدول کامل env (فاز ۲ + فاز ۳)

| نام | پیش‌فرض | اثر | kill-switch / rollback |
|-----|---------|-----|------------------------|
| `XRAY_WS_HEARTBEAT_SECONDS` | 30s | فاصله ping دوره‌ای سمت سرور | `0` → بدون ping (رفتار قدیمی) |
| `XRAY_WS_IDLE_TIMEOUT_SECONDS` | 120s | آستانه بستن اتصال بی‌فعالی (فقط با heartbeat فعال) | `0` → واچ‌داگ خاموش |
| `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS` | 90s (فاز ۳) | تایم‌اوت خواندن هدر HTTP سرور WS | `0` → بدون تایم‌اوت (هشدار slowloris)؛ `4` → رفتار قدیمی |
| `XRAY_WS_TRUST_CF_IP` | خاموش | استخراج IP واقعی از `CF-Connecting-IP`/XFF فقط روی loopback | هر مقدار غیر از `1/true/yes/on` → خاموش |
| `XRAY_WS_HEARTBEAT_JITTER_PERCENT` | 20 | jitter ±درصد روی فاصله heartbeat | `0` → فاصله ثابت (رفتار فاز ۲)؛ بازه معتبر ۰..۵۰ |
| `XRAY_WS_STATS_LOG_SECONDS` | 300 | فاصله لاگ تجمیعی stats | `0` → لاگ دوره‌ای خاموش |

قاعده اولویت: مقدار صریح غیرصفر `heartbeatPeriod` در کانفیگ همیشه بر env اولویت دارد.

## ۹) چک‌لیست تست میدانی (به‌روزرسانی‌شده)

- [ ] idle ≥ 150s روی v2rayNG → اتصال زنده بماند.
- [ ] idle ≥ 150s روی یک کلاینت sing-box → اتصال زنده بماند.
- [ ] قفل گوشی ۵ دقیقه → اتصال بعد از بازکردن زنده باشد یا با یک ping بازیافت شود.
- [ ] سوئیچ WiFi↔LTE → heartbeat شکست بخورد، اتصال بسته و کلاینت reconnect کند.
- [ ] دانلود طولانی (>۵ دقیقه) → بدون قطع idle.
- [ ] خط لاگ تجمیعی M4 را ببینید: `active` منطقی، `pings`/`pongs` هم‌راستا؛ برای کاربر سالم `closed.idle` نباید بالا برود.
- [ ] دقت آمار آنلاین پنل (3x-ui) → IP واقعی کاربر به‌جای `127.0.0.1` (با `XRAY_WS_TRUST_CF_IP=1`).

## ۱۰) rollback با env

| ماژول | مقدار env برای بازگشت به رفتار قدیمی |
|-------|----------------------------------------|
| M1/M2 heartbeat و jitter | `XRAY_WS_HEARTBEAT_SECONDS=0` (کل heartbeat/واچ‌داگ خاموش) یا `XRAY_WS_HEARTBEAT_JITTER_PERCENT=0` (فقط jitter خاموش) |
| M1 واچ‌داگ | `XRAY_WS_IDLE_TIMEOUT_SECONDS=0` |
| M3 ReadHeaderTimeout | `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS=4` |
| M4 لاگ stats | `XRAY_WS_STATS_LOG_SECONDS=0` |
| D (CF IP) | `XRAY_WS_TRUST_CF_IP` تنظیم نشود یا مقدار غیرفعال باشد |
