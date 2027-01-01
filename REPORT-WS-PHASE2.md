# گزارش فاز ۲ — اصلاحات هسته برای VLESS+WS پشت cloudflared (فقط سمت سرور)

> دامنه: فقط WebSocket. هیچ تغییر کانفیگ، هیچ تغییر wire format، هیچ فیلد proto جدید. تمام رفتارها از طریق متغیر محیطی و پیش‌فرض جدید کنترل می‌شوند.

## ۱) نتایج گام صفر (راستی‌آزمایی قبل از کدنویسی)

همه موارد گزارش فاز ۱ با کد این برنچ تطبیق داده و تأیید شد:

| # | مورد گزارش شده | فایل:خط | وضعیت |
|---|----------------|---------|--------|
| 1 | اتصال سرور WS با `NewConnection(conn, remoteAddr, extraReader, h.ln.config.HeartbeatPeriod)` | `transport/internet/websocket/hub.go:67` (قبلاً) | تأیید شد |
| 2 | `NewConnection` فقط وقتی `heartbeatPeriod != 0` task.Periodic با `Execute: conn.Ping` می‌سازد | `transport/internet/websocket/connection.go:24-26` (قبلاً) | تأیید شد |
| 3 | `Ping` فریم opPing می‌فرستد؛ `nextFrame` به ping خودکار pong می‌دهد؛ pong دریافتی دور ریخته می‌شود؛ هیچ timestamp/hook آخرین فعالیت وجود ندارد | `common/websocket/conn.go:240-243`, `nextFrame` | تأیید شد |
| 4 | اگر `Execute` خطا دهد، تسک بی‌صدا متوقف می‌شود (`running=false`) و هیچ چیزی بسته نمی‌شود | `common/task/periodic.go:32-37` | تأیید شد |
| 5 | زیرساخت env: `platform.NewEnvFlag` + `GetValue` با نام نرمال‌شده (مثلاً `xray.ws.heartbeat.seconds` → `XRAY_WS_HEARTBEAT_SECONDS`) | `common/platform/platform.go:29-52` | تأیید شد |

## ۲) جدول تغییرات (فایل:خط، قبل/بعد)

### ماژول A — heartbeat پیش‌فرض سمت سرور

| فایل:خط | قبل | بعد |
|---------|-----|-----|
| `transport/internet/websocket/env.go:13-17` | `defaultHeartbeatSeconds = 30`, `defaultIdleTimeoutSeconds = 120` | اضافه شد `defaultReadHeaderTimeoutSecond = 30` |
| `transport/internet/websocket/env.go:19-24` | `heartbeatEnv`, `idleTimeoutEnv` | اضافه شد `readHeaderTimeoutEnv`, `trustCFIPEnv` |
| `transport/internet/websocket/env.go:46-51` | — | `resolveHeartbeatPeriod`: config > 0 gewinnt؛ env `XRAY_WS_HEARTBEAT_SECONDS` (پیش‌فرض 30s؛ 0 = kill-switch؛ نامعتبر → 30s + هشدار) |
| `transport/internet/websocket/hub.go:88-90` | `l.heartbeatPeriod = resolveHeartbeatPeriod(...)` | لاگ info یک‌بار در شروع listener: heartbeat period و idle timeout |
| `transport/internet/websocket/hub.go:67` | `NewConnection(conn, remoteAddr, extraReader, h.ln.config.HeartbeatPeriod)` | `newServerConnection(conn, remoteAddr, extraReader, h.ln.heartbeatPeriod, h.ln.idleTimeout)` |

### ماژول B1 — شکست ping = بستن اتصال

| فایل:خط | قبل | بعد |
|---------|-----|-----|
| `transport/internet/websocket/connection.go:39-59` | `if heartbeatPeriod != 0 { c.keepalive = &task.Periodic{Execute: conn.Ping, ...} }` | `Execute` wrap شده: خطای Ping → لاگ info (با remoteAddr) + `c.Close()` + return err تا تسک متوقف شود |

### ماژول B2 — واچ‌داگ بی‌فعالیتی

| فایل:خط | قبل | بعد |
|---------|-----|-----|
| `common/websocket/conn.go:54` | — | فیلد `lastActivity atomic.Int64` |
| `common/websocket/conn.go:57-59` | — | `touch()` ذخیره unix-nano |
| `common/websocket/conn.go:61-68` | — | `LastActivity() time.Time` getter عمومی |
| `common/websocket/conn.go:160` | `c.left, c.fin = size, first&finBit != 0` | اضافه شد `c.touch()` (داده/continuation) |
| `common/websocket/conn.go:171` | `xor(payload, c.mask)` | اضافه شد `c.touch()` (ping/pong/close) |
| `transport/internet/websocket/connection.go:48-54` | — | در همان تسک heartbeat: اگر `time.Since(lastActivity) > idleTimeout` → لاگ info + `c.Close()` + return err |
| `transport/internet/websocket/env.go:56-69` | — | `resolveIdleTimeout`: heartbeat<=0 → 0؛ env `XRAY_WS_IDLE_TIMEOUT_SECONDS` (پیش‌فرض 120s؛ 0 = خاموش؛ < 2×heartbeat → clamp + هشدار) |

### ماژول C — ReadHeaderTimeout قابل تنظیم

| فایل:خط | قبل | بعد |
|---------|-----|-----|
| `transport/internet/websocket/hub.go:131` | `ReadHeaderTimeout: time.Second * 4` | `ReadHeaderTimeout: resolveReadHeaderTimeout(ctx)` |
| `transport/internet/websocket/env.go:73-79` | — | `resolveReadHeaderTimeout`: env `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS` (پیش‌فرض 30s؛ >0 همان؛ 0 = بدون تایم‌اوت + هشدار؛ 4 = رفتار قدیمی) |
| `transport/internet/websocket/hub.go:132` | `MaxHeaderBytes: 8192` | تغییر نکرد |

### ماژول D — IP واقعی کاربر از CF-Connecting-IP (اختیاری، پیش‌فرض خاموش)

| فایل | قبل | بعد |
|-------|-----|-----|
| `transport/internet/websocket/client_addr.go` | (جدید) | `resolveClientAddr(header, trusted, remoteAddr, trustCF)`: فقط وقتی trustCF=1 و remote loopback است → CF-Connecting-IP، سپس آخرین XFF، وگرنه remoteAddr فعلی |
| `transport/internet/websocket/hub.go:63` | `remoteAddr = http_proto.ApplyTrustedXForwardedFor(...)` | `remoteAddr = resolveClientAddr(request.Header, trustedXFF, remoteAddr, h.trustCF)` |
| `transport/internet/websocket/hub.go:129` | — | `trustCF: trustCFIPEnabled()` |
| `transport/internet/websocket/env.go:82-90` | — | `trustCFIPEnabled()`: env `XRAY_WS_TRUST_CF_IP` (1/true/yes/on = فعال) |

## ۳) جدول متغیرهای محیطی (env)

| نام | پیش‌فرض | اثر | مقدار kill-switch |
|-----|---------|-----|-------------------|
| `XRAY_WS_HEARTBEAT_SECONDS` | 30s | فاصله ping دوره‌ای سمت سرور | `0` → هیچ ping (رفتار قدیمی) |
| `XRAY_WS_IDLE_TIMEOUT_SECONDS` | 120s | آستانه بستن اتصال بی‌فعالی (فقط وقتی heartbeat فعال است) | `0` → واچ‌داگ خاموش |
| `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS` | 30s | تایم‌اوت خواندن هدر HTTP سرور WS | `0` → بدون تایم‌اوت (هشدار slowloris) |
| `XRAY_WS_TRUST_CF_IP` | خاموش (false) | استخراج IP واقعی از CF-Connecting-IP / XFF فقط روی loopback | هر مقدار غیر از 1/true/yes/on → خاموش |

قاعده اولویت: مقدار صریح غیرصفر در کانفیگ (`heartbeatPeriod`) همیشه بر پیش‌فرض env اولویت دارد.

## ۴) ماتریس رفتار قدیمی vs جدید

| سناریو | رفتار قدیمی | رفتار جدید (پیش‌فرض) |
|---------|------------|----------------------|
| اتصال WS بی‌ترافیک ۱۵۰ ثانیه (v2rayNG / sing-box) | CF بعد از ~۱۰۰s idle اتصال را می‌بندد؛ کلاینت تا بسته بعدی متوجه نمی‌شود | heartbeat 30s ping → pong → اتصال زنده می‌ماند |
| کلاینت غیراستاندارد که pong نمی‌دهد و ساکت است | اتصال half-open می‌ماند تا TCP بربندد | idle timeout 120s → اتصال بسته می‌شود (trade-off پذیرفته‌شده، خاموش‌شدنی با env=0) |
| قطع ناگهانی TCP (موبایل) | goroutine و session تا بسته شدن TCP باقی می‌مانند | heartbeat شکست می‌خورد → `c.Close()` + تسک متوقف → منابع آزاد می‌شوند (~heartbeat+آستانه) |
| کلاینت استاندارد pong-ده، بی‌ترافیک بیش از آستانه | — | زنده می‌ماند (هر pong/daten تایمر lastActivity را ریست می‌کند) |
| ReadHeaderTimeout 4s (قدیم) | 4s سخت‌oded | 30s پیش‌فرض (قابل تنظیم/env) |
| IP کاربر در لاگ | `127.0.0.1` (همه کاربران) | با `XRAY_WS_TRUST_CF_IP=1` و remote loopback → IP واقعی از CF-Connecting-IP |

## ۵) نتایج تست‌ها

```
go test ./transport/internet/websocket/... ./common/websocket/... ./common/task/...
ok  github.com/xtls/xray-core/transport/internet/websocket  3.440s
ok  github.com/xtls/xray-core/common/websocket  (cached)
ok  github.com/xtls/xray-core/common/task  (cached)
```

تست‌های واحد:
- A: resolveHeartbeatPeriod (config صریح 15 → 15s؛ env unset → 30s؛ env=0 → 0؛ env نامعتبر → 30s + هشدار)
- B1: TestPingFailureClosesConnection (Ping خطا → اتصال بسته، تسک متوقف)
- B2: TestIdleWatchdogClosesSilentClient / KeepsPongingClientAlive / KeepsActiveClientAlive / DisabledByZero / DisabledWhenHeartbeatOff
- C: TestResolveReadHeaderTimeout (unset→30s، positive، 0→disable، 4→legacy، invalid→30s)
- D: TestResolveClientAddr (CF-IP wins، IPv6 loopback، last XFF، invalid CF fallback، non-loopback legacy، trust disabled legacy) + TestTrustCFIPEnabled

تست‌های یکپارچه (ws_test.go): Test_listenWSAndDial، TestDialWithRemoteAddr، Test_listenWSAndDial_TLS — همه پاس.

Build:
- ویندوز: `set CGO_ENABLED=0 && go build -o xray.exe -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -v ./main` → موفق
- لینوکس: `set CGO_ENABLED=0 && set GOOS=linux && set GOARCH=amd64 && go build -o xray-linux-amd64 ...` → موفق

تست `-race`: cgo روی این ویندوز غیرفعال است؛ تست‌ها بدون `-race` اجرا و پاس شدند. در محیط لینوکس با cgo فعال باید `go test -race` تکرار شود.

## ۶) چک‌لیست تست میدانی از ایران

- [ ] idle ≥ 150s روی v2rayNG (اتصال زنده بماند، ping/pong در لاگ دیده شود)
- [ ] idle ≥ 150s روی یک کلاینت sing-box
- [ ] قفل گوشی ۵ دقیقه → اتصال بعد از بازکردن هنوز زنده باشد (یا با یک ping بازیافت شود)
- [ ] سوئیچ WiFi↔LTE → heartbeat شکست می‌خورد → اتصال بسته و کلاینت reconnect می‌کند
- [ ] سرعت دانلود طولانی (>۵ دقیقه) → بدون قطع idle
- [ ] دقت آمار آنلاین پنل (3x-ui) → IP واقعی کاربر به‌جای 127.0.0.1 (با `XRAY_WS_TRUST_CF_IP=1`)

## ۷) دستور rollback با env

| ماژول | مقدار env برایrollback به رفتار قدیمی |
|-------|--------------------------------------|
| A (heartbeat) | `XRAY_WS_HEARTBEAT_SECONDS=0` |
| B2 (idle watchdog) | `XRAY_WS_IDLE_TIMEOUT_SECONDS=0` |
| C (ReadHeaderTimeout) | `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS=4` |
| D (CF IP) | `XRAY_WS_TRUST_CF_IP` تنظیم نشود یا مقدار غیر از 1/true/yes/on باشد |

## ۸) محدودیت‌ها و trade-offها

- کلاینتی که نه داده بفرستد نه pong (غیراستاندارد) بعد از آستانه idle بسته می‌شود؛ این trade-off پذیرفته‌شده است و با `XRAY_WS_IDLE_TIMEOUT_SECONDS=0` خاموش‌شدنی است.
- jitter ±۲۰٪ روی فاصله هر اتصال برای جلوگیری از هم‌فاز شدن pingهای هزاران کاربر در این نسخه پیاده‌سازی نشده است (اختیاری، می‌تواند در نسخه بعد اضافه شود).
- MaxHeaderBytes تغییر نکرده است (8192).
- splithttp/XHTTP، policy، proto، dialer کلاینت، headers.go مشترک و gRPC دست‌نخورده باقی مانده‌اند.
