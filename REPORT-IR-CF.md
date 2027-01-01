# گزارش ممیزی Xray-core برای استقرار «تانل Cloudflare + اینترنت ایران»

> فاز ۱ — فقط تحلیل. هیچ کد، کانفیگ یا تستی تغییر نکرده است. تنها فایل ایجادشده همین گزارش است.
> همه ارجاعات `file:line` از کد فعلی ریپو استخراج شده‌اند. مواردی که قطعی نیستند با «نیازمند تأیید» علامت‌گذاری شده‌اند.

---

## ۱) خلاصه اجرایی

- مسیر واقعی: کلاینت ایران → لبه Cloudflare (TLS) → cloudflared (HTTP/1.1 به `127.0.0.1`) → Xray (VLESS+WS یا VLESS+XHTTP بدون TLS) → freedom.
- بزرگ‌ترین ریسک‌ها در «قطع‌شدن خاموش» و «idle» هستند: `splitConn` هیچ deadline اعمال نمی‌کند (`transport/internet/splithttp/connection.go:51-64`)، WS heartbeat پیش‌فرض صفر است (`transport/internet/websocket/connection.go:27-30`)، و keepalive HTTP/2 برای Chromium صفر برمی‌گردد (`transport/internet/tls/tls.go:264-273`).
- timeout هدر HTTP در سرور XHTTP و WS هر دو ۴ ثانیه است (`transport/internet/splithttp/hub.go:580`، `transport/internet/websocket/hub.go:125`) که در شرایط RTT بالا/قطعی ایران شکننده است.
- استخراج IP واقعی فقط از `X-Forwarded-For` انجام می‌شود و `CF-Connecting-IP` پشتیبانی نمی‌شود (`common/protocol/http/headers.go:13-39`)؛ بدون تنظیم `trustedXForwardedFor` همه کاربران `127.0.0.1` دیده می‌شوند.
- `acceptProxyProtocol` در WS به‌صورت OR با socket settings اعمال می‌شود (`transport/internet/websocket/hub.go:90`)؛ روشن‌بودن آن با cloudflared (که PROXY protocol نمی‌فرستد) اتصال را خراب می‌کند.
- سیاست‌های `UplinkOnly`/`DownlinkOnly` پیش‌فرض ۱ ثانیه‌اند (`app/policy/policy.go:104-121`) و برای دانلود طولانی پشت CDN خطرناک‌اند.
- DNS پیش‌فرض ۴ ثانیه timeout دارد (`app/dns/nameserver.go:174-177`) و fallback خودکار TCP/DoH ندارد؛ در اختلال UDP/53 ایران باید صریحاً پیکربندی شود.
- `mux.cool`/XUDP پشت CDN با timeoutهای ۶۰/۱۶ ثانیه‌ای (`proxy/vless/multiplex`) توصیه نمی‌شود.
- APIهای gRPC مورد استفاده 3x-ui (`StatsService`/`HandlerService`) دست‌نخورده‌اند و تغییر شکستنی ندارند.
- baseline تست: اکثر پکیج‌های مرتبط پاس؛ خطاها محیطی‌اند (بدون اینترنت، نبود `geosite.dat`/`geoip.dat`، OOM در build پکیج `proxy/http`، 403 از `proxy.golang.org`).

---

## ۲) نقشه کد مسیر کاربر → cloudflared → Xray

```
[کلاینت ایران: v2rayNG / Nekoray / v2box / Streisand / Hiddify]
        │  VLESS + (WS یا XHTTP) + TLS  (SNI/DPI ایران)
        ▼
[لبه Cloudflare]  TLS terminate، CF-Connecting-IP / X-Forwarded-For
        │  HTTP/1.1 (پیش‌فرض cloudflared) به origin
        ▼
[cloudflared روی Ubuntu آلمان]  → 127.0.0.1:<port>
        │  HTTP/1.1 بدون TLS، بدون PROXY protocol
        ▼
[Xray-core (3x-ui)]
   ├─ inbound: VLESS + WS (بدون TLS)   → transport/internet/websocket/hub.go
   ├─ inbound: VLESS + XHTTP (بدون TLS) → transport/internet/splithttp/hub.go
   ├─ policy: app/policy/policy.go
   ├─ dispatcher/sniffing: app/dispatcher/default.go
   ├─ DNS: app/dns/*
   └─ outbound: freedom → transport/internet/dialer.go / system_dialer.go / sockopt_linux.go
```

نقاط کلیدی کد:

| مرحله | فایل | نقش |
|---|---|---|
| XHTTP سرور | `transport/internet/splithttp/hub.go:100-421` | پردازش GET/POST، session، uploadQueue، stream-down |
| XHTTP کلاینت | `transport/internet/splithttp/dialer.go:312-575` | انتخاب mode، xmux، ارسال packet-up |
| XHTTP اتصال | `transport/internet/splithttp/connection.go:9-64` | `splitConn` (deadlineها no-op) |
| XHTTP صف آپلود | `transport/internet/splithttp/upload_queue.go:85-122` | بازچینش seq و سقف حافظه |
| XHTTP padding | `transport/internet/splithttp/xpadding.go:179-188` | پیش‌فرض ۱۰۰–۱۰۰۰ بایت |
| WS سرور | `transport/internet/websocket/hub.go:31-68,79-136` | Upgrade، Early Data، XFF |
| WS کلاینت | `transport/internet/websocket/dialer.go:24-122` | `?ed=`، `Sec-WebSocket-Protocol` |
| WS اتصال | `transport/internet/websocket/connection.go:22-32` | heartbeat اختیاری |
| WS فریم | `common/websocket/conn.go:206-287` | frame، ping/pong، Close |
| سیاست | `app/policy/policy.go:104-121` | Handshake/Idle/UplinkOnly/DownlinkOnly |
| DNS | `app/dns/nameserver.go:174-177` | timeout پیش‌فرض ۴ ثانیه |
| freedom | `proxy/freedom/freedom.go:444-499` | timer inactivity، fragment، splice |
| dialer | `transport/internet/dialer.go:204-259` | DomainStrategy، HappyEyeballs، dialerProxy |
| system dialer | `transport/internet/system_dialer.go:121-154` | keepalive، timeout 16s، MPTCP |
| sockopt | `transport/internet/sockopt_linux.go:118-236` | keepalive/TFO/user_timeout inbound |
| XFF | `common/protocol/http/headers.go:13-39` | فقط `X-Forwarded-For` |

---

## ۳) جدول کامل یافته‌ها

| ID | عنوان | شدت | سمت | نوع راه‌حل |
|---|---|---|---|---|
| IRCF-001 | `splitConn` هیچ deadline اعمال نمی‌کند | 🔴 Critical | سرور+کلاینت | patch |
| IRCF-002 | heartbeat پیش‌فرض WS صفر است | 🔴 Critical | سرور+کلاینت | config/patch |
| IRCF-003 | keepalive HTTP/2 برای Chromium صفر + HTTP/1.1 keepalive خاموش | 🔴 Critical | کلاینت | config/patch |
| IRCF-004 | padding سرور stream-up فقط با Referer/obfs | 🟠 High | سرور | config/patch |
| IRCF-005 | `ReadHeaderTimeout` چهارثانیه‌ای در XHTTP/WS | 🟠 High | سرور | config/patch |
| IRCF-006 | IP واقعی فقط از `X-Forwarded-For`؛ `CF-Connecting-IP` پشتیبانی نمی‌شود | 🟠 High | سرور | config/patch |
| IRCF-007 | `acceptProxyProtocol` با cloudflared سازگار نیست | 🟠 High | سرور | config |
| IRCF-008 | سقف ۳۰ بسته‌ای صف بازچینش، اتصال را قطع می‌کند | 🟠 High | سرور | config/patch |
| IRCF-009 | `UplinkOnly`/`DownlinkOnly` یک‌ثانیه‌ای برای CDN تنگ است | 🟠 High | سرور | config |
| IRCF-010 | DNS پیش‌فرض ۴ ثانیه، بدون fallback خودکار TCP/DoH | 🟠 High | سرور | config |
| IRCF-011 | dialer سیستمی ۱۶ ثانیه + شرایط محدود HappyEyeballs | 🟠 High | کلاینت | config/patch |
| IRCF-012 | `mux.cool`/XUDP پشت CDN با timeoutهای ۶۰/۱۶ ثانیه | 🟠 High | هر دو | config |
| IRCF-013 | `stream-one` روی cloudflared HTTP/1.1 | 🟠 High | هر دو | config/خارج از core |
| IRCF-014 | sniffing با deadline ۲۰۰ms پشت CDN | 🟡 Medium | سرور | config |
| IRCF-015 | packet-up: یک goroutine به‌ازای هر chunk + فاصله ۳۰ms | 🟡 Medium | کلاینت | patch |
| IRCF-016 | Close در WS با تایمر ۵ ثانیه و رفتار half-open | 🟡 Medium | هر دو | patch |
| IRCF-017 | استخر H1 و `UnreadedResponsesCount` ناقص (TODO) | 🟡 Medium | کلاینت | patch |
| IRCF-018 | پیش‌فرض‌های xmux همه صفر | 🟡 Medium | کلاینت | config |
| IRCF-019 | padding ۱۰۰–۱۰۰۰ بایت در برابر DPI ایران | 🟡 Medium | هر دو | config |
| IRCF-020 | Early Data (`?ed=`) از طریق CF | 🟡 Medium | هر دو | config |
| IRCF-021 | TLS handshake 10s / WS dial 8s | 🟡 Medium | کلاینت | config |
| IRCF-022 | keepalive TCP پیش‌فرض ۴۵s و نبود `tcpUserTimeout` | 🟡 Medium | هر دو | config |
| IRCF-023 | `freedom.domainStrategy` پیش‌فرض AsIs | 🟡 Medium | سرور | config |
| IRCF-024 | شکاف لاگ/متریک برای عیب‌یابی سمت CF | 🟢 Low | سرور | patch |
| IRCF-025 | سازگاری APIهای 3x-ui | 🟢 Low | سرور | بدون تغییر |
| IRCF-026 | `MaxHeaderBytes` 8192 در برابر padding هدر/کوکی | 🟢 Low | سرور | config |
| IRCF-027 | reap شدن session پس از ۳۰ ثانیه و نشتی در قطع ناگهانی | 🟢 Low | سرور | patch |
| IRCF-028 | TFO/MPTCP/v6only پشت CDN | 🟢 Low | هر دو | config |
| IRCF-029 | fragment/tlshello سمت کلاینت برای DPI | 🟢 Low | کلاینت | config |
| IRCF-030 | کاربرد `dialerProxy` در این توپولوژی | 🟢 Low | کلاینت | config |

---

## ۴) جزئیات هر یافته

### IRCF-001 — `splitConn` هیچ deadline اعمال نمی‌کند
- **فایل:** `transport/internet/splithttp/connection.go:51-64`
- **توضیح فنی:** `SetDeadline`، `SetReadDeadline` و `SetWriteDeadline` هر سه `return nil` هستند (با کامنت TODO). در نتیجه هر deadline ای که لایه‌های بالاتر روی اتصال XHTTP تنظیم کنند بی‌اثر است؛ از جمله deadline دست‌دهی VLESS در `proxy/vless/inbound/inbound.go:313` که `sessionPolicy.Timeouts.Handshake` را اعمال می‌کند.
- **سناریوی خرابی در ایران/CF:** کاربر موبایل وسط دانلود یا handshake شبکه‌اش قطع می‌شود. سمت سرور نه deadline خواندن دارد و نه deadline نوشتن؛ goroutine و session تا بسته‌شدن TCP/HTTP توسط cloudflared یا CF باقی می‌مانند. در قطعی‌های مکرر ایران، انباشت session و goroutine رخ می‌دهد.
- **شدت:** 🔴 Critical — مستقیماً به نشتی منابع و اتصال‌های zombie منجر می‌شود.
- **سمت:** سرور + کلاینت.
- **نوع راه‌حل:** patch در core.
- **طرح اصلاح پیشنهادی:** پیاده‌سازی deadline روی `splitConn` با نگه‌داشتن `readDeadline`/`writeDeadline` و اعمال آن‌ها روی `httpServerConn`/`uploadQueue` (مثلاً با context cancel یا wrapper که در `Read`/`Write` deadline را بررسی کند). حداقل: `SetReadDeadline` روی `reader` و `SetWriteDeadline` روی `writer` با پشتیبانی `SetDeadline` در `httpServerConn`.
- **ریسک سازگاری H1:** ندارد؛ تغییر داخلی است و wire format را عوض نمی‌کند.
- **روش تست:** تست واحد با `net.Pipe`/mock reader که deadline منقضی‌شده باید `os.ErrDeadlineExceeded` برگرداند؛ تست یکپارچه با قطع ناگهانی و بررسی تعداد goroutine.
- **وابستگی:** پایه برای IRCF-009 و IRCF-027.

### IRCF-002 — heartbeat پیش‌فرض WS صفر است
- **فایل:** `transport/internet/websocket/connection.go:27-30`، `transport/internet/websocket/config.proto` (فیلد `heartbeatPeriod`)
- **توضیح فنی:** اگر `heartbeatPeriod == 0` هیچ `task.Periodic` برای `conn.Ping` ساخته نمی‌شود. مقدار پیش‌فرض proto صفر است، پس هیچ ping دوره‌ای ارسال نمی‌شود. پاسخ به ping دریافتی در `common/websocket/conn.go` انجام می‌شود، اما ارسال ping اختیاری است.
- **سناریوی خرابی:** اتصال WS بی‌ترافیک (مثلاً کاربر گوشی را قفل کرده) پشت CF؛ CF پس از حدود ۱۰۰ ثانیه idle اتصال را می‌بندد و کلاینت تا اولین بسته بعدی متوجه نمی‌شود. همچنین half-open در قطعی LTE/WiFi تشخیص داده نمی‌شود.
- **شدت:** 🔴 Critical — شایع‌ترین علت «قطع شدن بعد از چند دقیقه بی‌کاری» در این توپولوژی.
- **سمت:** سرور + کلاینت.
- **نوع راه‌حل:** config (تنظیم `heartbeatPeriod` مثلاً ۳۰–۴۵ ثانیه) + patch برای پیش‌فرض امن‌تر.
- **طرح اصلاح:** در فاز بعد، پیش‌فرض `heartbeatPeriod` را در `GetNormalized...` یا در `NewConnection` به مقداری کمتر از idle cutoff CF (مثلاً ۳۰s) تغییر دهیم، اما فقط به‌صورت opt-in برای سازگاری H2. راه‌حل فوری: در کانفیگ 3x-ui مقدار `heartbeatPeriod: 30` برای inbound و کلاینت.
- **ریسک H1:** تغییر پیش‌فرض می‌تواند رفتار اتصال را برای کلاینت‌های قدیمی عوض کند؛ باید opt-in بماند.
- **تست:** اتصال WS، بی‌ترافیک ۱۲۰ ثانیه، بررسی زنده‌ماندن و مشاهده ping/pong در لاگ.
- **وابستگی:** ندارد.

### IRCF-003 — keepalive HTTP/2 برای Chromium صفر + HTTP/1.1 keepalive خاموش
- **فایل:** `transport/internet/splithttp/dialer.go:191-216`، `transport/internet/tls/tls.go:264-273`
- **توضیح فنی:** `keepAlivePeriod` از `Xmux.HKeepAlivePeriod` خوانده می‌شود؛ اگر صفر باشد `tls.BrowserKeepAlivePeriod(browser)` استفاده می‌شود که برای Chromium مقدار `0` برمی‌گرداند (فقط Firefox 58s و Safari 45s). همچنین `DisableHTTP1KeepAlives: true` است (`dialer.go:210`).
- **سناریوی خرابی:** کلاینت با fingerprint کروم (رایج‌ترین) و HTTP/2 به CF: هیچ PING دوره‌ای ارسال نمی‌شود؛ اتصال idle توسط CF قطع می‌شود. برای HTTP/1.1 هم keepalive خاموش است.
- **شدت:** 🔴 Critical — ترکیب با IRCF-002 ریسک idle را دوچندان می‌کند.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config (`xmux.hKeepAlivePeriod` مثلاً ۳۰) + patch برای پیش‌فرض.
- **طرح اصلاح:** در `createHTTPClient` اگر `keepAlivePeriod == 0` و browser Chromium است، مقدار پیش‌فرض امن (مثلاً ۳۰s) اعمال شود؛ یا `HKeepAlivePeriod` پیش‌فرض غیرصفر شود. `DisableHTTP1KeepAlives` باید مستند بماند چون برای chunked download لازم است.
- **ریسک H1:** ندارد (فقط زمان‌بندی اتصال).
- **تست:** اتصال XHTTP با fingerprint chrome، بی‌ترافیک ۱۲۰s، بررسی PING در capture.
- **وابستگی:** IRCF-018 (xmux).

### IRCF-004 — padding سرور stream-up فقط با Referer/obfs
- **فایل:** `transport/internet/splithttp/hub.go:225-237`
- **توضیح فنی:** در stream-up، `writePadding` فقط اگر `Referer` غیرخالی یا `obfsPaddingAccepted` باشد و `scStreamUpServerSecs.To > 0` ساخته می‌شود. پیش‌فرض `scStreamUpServerSecs` = ۲۰–۸۰ ثانیه (`transport/internet/splithttp/config.go:199-208`).
- **سناریوی خرابی:** کلاینت stream-up بدون Referer (کانفیگ تمیز) و بدون obfs padding: پاسخ POST آپلود هیچ داده‌ای نمی‌فرستد؛ اگر آپلود بی‌ترافیک بماند، CF در ~۱۰۰s اتصال را می‌بندد. همچنین فاصله ۸۰ ثانیه‌ای نزدیک به cutoff است.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config (کاهش `scStreamUpServerSecs` به مثلاً ۱۵–۳۰ و/یا فعال‌کردن obfs padding) + patch برای حذف شرط Referer.
- **طرح اصلاح:** شرط `hasLegacyRefererCompatMarker` را حذف و padding را برای همه stream-up فعال کنیم (با opt-out). مقدار پیش‌فرض `scStreamUpServerSecs` را به بازه‌ای کمتر از ۱۰۰s (مثلاً ۱۵–۳۰) کاهش دهیم.
- **ریسک H1:** padding داده اضافی در پاسخ آپلود است؛ کلاینت‌های استاندارد آن را نادیده می‌گیرند (نیازمند تأیید برای همه کلاینت‌ها).
- **تست:** stream-up بدون Referer، بی‌ترافیک ۱۲۰s، بررسی زنده‌ماندن.
- **وابستگی:** IRCF-001.

### IRCF-005 — `ReadHeaderTimeout` چهارثانیه‌ای در XHTTP/WS
- **فایل:** `transport/internet/splithttp/hub.go:580`، `transport/internet/websocket/hub.go:125`
- **توضیح فنی:** هر دو سرور HTTP مقدار `ReadHeaderTimeout: 4s` دارند. این timeout فقط خواندن هدر درخواست HTTP است، نه کل handshake.
- **سناریوی خرابی:** در ایران با RTT بالا یا قطعی موقت، درخواست از CF به origin ممکن است دیر برسد؛ ۴ ثانیه برای هدر در شرایط congestion کم است و باعث ۴۰۰/بستن اتصال می‌شود. همچنین cloudflared ممکن است در بازپخش/retry تأخیر داشته باشد.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config/patch (قابل تنظیم کردن یا افزایش به ۱۰–۱۵s).
- **طرح اصلاح:** افزودن فیلد config برای `ReadHeaderTimeout` با پیش‌فرض فعلی (H2) و مقدار پیشنهادی ۱۰s؛ یا افزایش مستقیم به ۱۰s.
- **ریسک H1:** ندارد.
- **تست:** تأخیر مصنوعی ۵s قبل از ارسال هدر و بررسی موفقیت.
- **وابستگی:** ندارد.

### IRCF-006 — IP واقعی فقط از `X-Forwarded-For`؛ `CF-Connecting-IP` پشتیبانی نمی‌شود
- **فایل:** `common/protocol/http/headers.go:13-39`، `transport/internet/splithttp/hub.go:181-185`، `transport/internet/websocket/hub.go:58-63`
- **توضیح فنی:** `ApplyTrustedXForwardedFor` فقط `X-Forwarded-For` را می‌خواند و تنها وقتی یکی از هدرهای `trusted` حاضر باشد آن را می‌پذیرد. `CF-Connecting-IP` اصلاً خوانده نمی‌شود. اگر `trustedXForwardedFor` تنظیم نشود، هشدار لاگ می‌شود و `remoteAddr` واقعی (که پشت CF برابر `127.0.0.1` است) استفاده می‌شود.
- **سناریوی خرابی:** همه کاربران در لاگ/آمار/سیاست‌ها با IP `127.0.0.1` دیده می‌شوند؛ محدودیت‌های مبتنی بر IP، تشخیص کاربر و لاگ‌های امنیتی بی‌اثر می‌شوند. اگر `trustedXForwardedFor` اشتباه تنظیم شود، هدر جعلی پذیرفته می‌شود.
- **شدت:** 🟠 High (برای بهره‌برداری امنیتی/عملیاتی).
- **سمت:** سرور.
- **نوع راه‌حل:** config (تنظیم `trustedXForwardedFor` با هدری که CF تضمین می‌کند) + patch برای پشتیبانی اختیاری از `CF-Connecting-IP`.
- **طرح اصلاح:** افزودن گزینه opt-in `trustedCFConnectingIP` یا گسترش `ApplyTrustedXForwardedFor` برای خواندن `CF-Connecting-IP` وقتی هدر trusted حاضر است. پیش‌فرض باید رفتار فعلی بماند (H2).
- **ریسک H1:** ندارد؛ فقط متادیتای منبع.
- **تست:** درخواست با `CF-Connecting-IP` و `X-Forwarded-For` و بررسی `RemoteAddr` در لاگ.
- **وابستگی:** ندارد.

### IRCF-007 — `acceptProxyProtocol` با cloudflared سازگار نیست
- **فایل:** `transport/internet/websocket/hub.go:90`، `transport/internet/websocket/hub.go:106-108`
- **توضیح فنی:** `streamSettings.SocketSettings.AcceptProxyProtocol = l.config.AcceptProxyProtocol || streamSettings.SocketSettings.AcceptProxyProtocol`. اگر در کانفیگ WS یا socket settings روشن باشد، سرور منتظر هدر PROXY protocol می‌ماند.
- **سناریوی خرابی:** cloudflared به‌صورت پیش‌فرض PROXY protocol نمی‌فرستد (نیازمند تأیید نسخه/کانفیگ). با روشن‌بودن این گزینه، اتصال‌ها هنگام parse هدر خراب یا hang می‌شوند.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config (باید خاموش باشد).
- **طرح اصلاح:** در فاز بعد، هشدار صریح‌تر یا رد کردن ترکیب `acceptProxyProtocol` با inbound پشت تانل؛ در فاز ۱ فقط مستندسازی.
- **ریسک H1:** ندارد.
- **تست:** روشن‌کردن گزینه و ارسال اتصال بدون PROXY protocol؛ مشاهده خطا.
- **وابستگی:** ندارد.

### IRCF-008 — سقف ۳۰ بسته‌ای صف بازچینش، اتصال را قطع می‌کند
- **فایل:** `transport/internet/splithttp/upload_queue.go:103-110`، `transport/internet/splithttp/config.go:191-197`
- **توضیح فنی:** `GetNormalizedScMaxBufferedPosts` پیش‌فرض ۳۰ است. در `uploadQueue.Read` اگر بسته‌ای با `Seq > nextSeq` برسد و `len(heap) > maxPackets` شود، خطای `packet queue is too large` برگردانده و اتصال teardown می‌شود.
- **سناریوی خرابی:** در ایران با packet loss/reordering و ارسال هم‌زمان چند POST از طریق CF، بسته‌ها می‌توانند بیش از ۳۰ عدد جلو بزنند؛ اتصال قطع و کاربر باید reconnect کند.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config (افزایش `scMaxBufferedPosts`) + patch برای مدیریت بهتر.
- **طرح اصلاح:** افزایش پیش‌فرض به مثلاً ۶۴–۱۲۸ با توجه به حافظه (هر بسته تا `scMaxEachPostBytes` ~۱MB)؛ یا سیاست drop/backpressure به‌جای teardown. باید سقف حافظه کل لحاظ شود.
- **ریسک H1:** ندارد.
- **تست:** تست واحد با seqهای نامرتب بیش از سقف و بررسی رفتار.
- **وابستگی:** IRCF-001.

### IRCF-009 — `UplinkOnly`/`DownlinkOnly` یک‌ثانیه‌ای برای CDN تنگ است
- **فایل:** `app/policy/policy.go:104-121`، `proxy/freedom/freedom.go:448-499`
- **توضیح فنی:** پیش‌فرض `UplinkOnly` و `DownlinkOnly` هر دو ۱ ثانیه‌اند. در freedom، پس از پایان `requestDone` تایمر به `DownlinkOnly` و پس از پایان `responseDone` به `UplinkOnly` تغییر می‌کند.
- **سناریوی خرابی:** دانلود طولانی پشت CF: اگر سرور مقصد یا CF برای بیش از ۱ ثانیه داده‌ای نفرستد (buffering، latency، یا مکث طبیعی)، تایمر inactivity اتصال را می‌بندد. همچنین در پاسخ‌های کند، `DownlinkOnly` ۱s خیلی زود است.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config (افزایش در policy level مربوط به 3x-ui، مثلاً ۳۰–۶۰s).
- **طرح اصلاح:** پیشنهاد مقادیر `UplinkOnly`/`DownlinkOnly` = ۳۰s برای این استقرار؛ در فاز بعد شاید پیش‌فرض‌های متفاوت برای inbound پشت CDN.
- **ریسک H1:** ندارد.
- **تست:** دانلود با تأخیر مصنوعی ۵s در پاسخ و بررسی قطع‌نشدن.
- **وابستگی:** IRCF-001.

### IRCF-010 — DNS پیش‌فرض ۴ ثانیه، بدون fallback خودکار TCP/DoH
- **فایل:** `app/dns/nameserver.go:174-177`، `app/dns/nameserver_udp.go:197`، `app/dns/nameserver_tcp.go:139`، `app/dns/nameserver_doh.go:174`
- **توضیح فنی:** `timeoutMs` پیش‌فرض ۴۰۰۰ms است. UDP nameserver expire 8s، TCP/DoH deadline 5s. fallback فقط اگر nameserverهای fallback صریحاً تعریف شوند.
- **سناریوی خرابی:** در ایران UDP/53 مسموم/مسدود است؛ اگر DNS سرور فقط UDP باشد، resolveها timeout می‌خورند و freedom نمی‌تواند مقصد را resolve کند. بدون `serveStale`/cache مناسب، هر اتصال جدید ۴ ثانیه تأخیر دارد.
- **شدت:** 🟠 High.
- **سمت:** سرور.
- **نوع راه‌حل:** config (nameserverهای TCP/DoH + fallback + cache/stale).
- **طرح اصلاح:** کانفیگ DNS با DoH/TCP به‌عنوان primary یا fallback، `timeoutMs` کمتر (مثلاً ۲۰۰۰)، فعال‌کردن cache و `serveStale`.
- **ریسک H1:** ندارد.
- **تست:** شبیه‌سازی قطع UDP/53 و بررسی resolve از طریق TCP/DoH.
- **وابستگی:** IRCF-023.

### IRCF-011 — dialer سیستمی ۱۶ ثانیه + شرایط محدود HappyEyeballs
- **فایل:** `transport/internet/system_dialer.go:144-149`، `transport/internet/dialer.go:227-245`
- **توضیح فنی:** `net.Dialer.Timeout = 16s`. `TcpRaceDial` فقط وقتی استفاده می‌شود که `DomainStrategy` فعال باشد، `HappyEyeballs` تنظیم شده باشد، `len(ips) >= 2`، `DialerProxy` خالی و شبکه TCP باشد (`dialer.go:239-244`).
- **سناریوی خرابی:** کلاینت ایران به IPهای CF وصل می‌شود؛ اگر یکی از IPها blackhole/RST شود و HappyEyeballs فعال نباشد، تا ۱۶ ثانیه معطل می‌ماند. همچنین اگر `dialerProxy` استفاده شود، HappyEyeballs غیرفعال است.
- **شدت:** 🟠 High.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config (فعال‌کردن `happyEyeballs` و `domainStrategy` مناسب) + patch برای بهبود.
- **طرح اصلاح:** فعال‌کردن `happyEyeballs` با `tryDelayMs` مثلاً ۲۵۰ms و `maxConcurrentTry` ۲–۳؛ کاهش timeout dial به ۸–۱۰s برای این استقرار.
- **ریسک H1:** ندارد.
- **تست:** بلاک‌کردن یکی از IPهای CF و اندازه‌گیری زمان اتصال.
- **وابستگی:** ندارد.

### IRCF-012 — `mux.cool`/XUDP پشت CDN با timeoutهای ۶۰/۱۶ ثانیه
- **فایل:** `proxy/vless/multiplex/server.go:20`، `proxy/vless/multiplex/client.go:208`، `proxy/vless/multiplex/client.go:220`
- **توضیح فنی:** carrier سمت سرور ۶۰s و سمت کلاینت ۱۶s؛ `writeFirstPayload` 100ms. XUDP manager در `proxy/vless/multiplex/session.go:190-214` و `xudp.go:261-341`.
- **سناریوی خرابی:** پشت CF با idle cutoff ~۱۰۰s و HTTP/1.1، multiplexing می‌تواند با بسته‌شدن carrier یا رفتار CF تداخل کند؛ XUDP روی WS/XHTTP شکننده است.
- **شدت:** 🟠 High.
- **سمت:** هر دو.
- **نوع راه‌حل:** config (خاموش‌کردن mux/XUDP در این استقرار).
- **طرح اصلاح:** توصیه به `mux.enabled=false` و استفاده از اتصال‌های جدا؛ در صورت نیاز به mux، timeoutها باید با CF هماهنگ شوند.
- **ریسک H1:** ندارد.
- **تست:** مقایسه پایداری با/بدون mux در قطعی مصنوعی.
- **وابستگی:** IRCF-002، IRCF-003.

### IRCF-013 — `stream-one` روی cloudflared HTTP/1.1
- **فایل:** `transport/internet/splithttp/dialer.go:355-364`، `transport/internet/splithttp/hub.go:355-416`
- **توضیح فنی:** `stream-one` یک GET با بدنه است؛ سرور `request.Body` را به‌عنوان reader و `ResponseWriter` را به‌عنوان writer استفاده می‌کند. cloudflared پیش‌فرض HTTP/1.1 است و ممکن است بدنه درخواست را بافر کند یا full-duplex را کامل پشتیبانی نکند.
- **سناریوی خرابی:** در stream-one، آپلود و دانلود روی یک درخواست HTTP/1.1 انجام می‌شود؛ بافرینگ cloudflared/CF می‌تواند باعث تأخیر یا deadlock شود. (نیازمند تأیید عملی با نسخه cloudflared.)
- **شدت:** 🟠 High.
- **سمت:** هر دو.
- **نوع راه‌حل:** config (استفاده از packet-up یا stream-up به‌جای stream-one) + خارج از core (cloudflared).
- **طرح اصلاح:** برای این توپولوژی `mode: packet-up` یا `stream-up` توصیه شود؛ stream-one فقط با تست میدانی.
- **ریسک H1:** ندارد.
- **تست:** تست stream-one از طریق cloudflared واقعی و اندازه‌گیری تأخیر/قطعی.
- **وابستگی:** IRCF-004.

### IRCF-014 — sniffing با deadline ۲۰۰ms پشت CDN
- **فایل:** `app/dispatcher/default.go:361-415`
- **توضیح فنی:** `cacheDeadline := 200 * time.Millisecond`؛ اگر `totalAttempt >= 2` یا deadline تمام شود، `errSniffingTimeout` برمی‌گردد و به metadata fallback می‌شود.
- **سناریوی خرابی:** پشت CF با RTT بالا، بایت‌های اولیه دیر می‌رسند؛ sniffing محتوایی timeout می‌خورد و `destOverride` اعمال نمی‌شود؛ در نتیجه routing مبتنی بر دامنه/پروتکل اشتباه می‌شود.
- **شدت:** 🟡 Medium.
- **سمت:** سرور.
- **نوع راه‌حل:** config (تکیه بر metadata sniffing یا افزایش deadline در patch).
- **طرح اصلاح:** در فاز بعد قابل تنظیم کردن `cacheDeadline`؛ فعلاً `metadataOnly` یا اتکا به دامنه در routing.
- **ریسک H1:** ندارد.
- **تست:** تأخیر مصنوعی در اولین بایت و بررسی نتیجه sniff.
- **وابستگی:** ندارد.

### IRCF-015 — packet-up: یک goroutine به‌ازای هر chunk + فاصله ۳۰ms
- **فایل:** `transport/internet/splithttp/dialer.go:529-569`
- **توضیح فنی:** برای هر chunk یک goroutine `PostPacket` ساخته می‌شود؛ `scMinPostsIntervalMs` پیش‌فرض ۳۰ms است (`config.go:180-189`). برای `DefaultDialerClient` تا `wroteRequest` صبر می‌شود، اما برای بقیه نه.
- **سناریوی خرابی:** با `scMaxEachPostBytes` پیش‌فرض ۱MB و آپلود سنگین، تعداد goroutine و POSTهای هم‌زمان بالا می‌رود؛ در ایران با packet loss، retry/backpressure می‌تواند حافظه و اتصال را تحت فشار بگذارد.
- **شدت:** 🟡 Medium.
- **سمت:** کلاینت.
- **نوع راه‌حل:** patch (محدودکردن هم‌زمانی) + config.
- **طرح اصلاح:** افزودن semaphore/worker pool برای `PostPacket`؛ کاهش `scMaxEachPostBytes` به مثلاً ۲۵۶KB–۵۱۲KB برای مسیر ایران.
- **ریسک H1:** ندارد.
- **تست:** آپلود بزرگ با packet loss مصنوعی و پایش goroutine/حافظه.
- **وابستگی:** IRCF-001.

### IRCF-016 — Close در WS با تایمر ۵ ثانیه و رفتار half-open
- **فایل:** `common/websocket/conn.go:282-287`، `common/websocket/conn.go:206-213`
- **توضیح فنی:** `Close` یک close frame می‌فرستد و `time.AfterFunc(5s, ...)` برای بستن اتصال زیرین می‌گذارد؛ `WriteMultiBuffer` فریم‌ها را ۶۴KiB می‌کند.
- **سناریوی خرابی:** در قطع ناگهانی، close frame ممکن است نرسد؛ تایمر ۵s تضمین بستن است اما در half-open ممکن است خواندن تا timeout سیستم طول بکشد. همچنین نوشتن هم‌زمان با close می‌تواند race داشته باشد (نیازمند تأیید).
- **شدت:** 🟡 Medium.
- **سمت:** هر دو.
- **نوع راه‌حل:** patch.
- **طرح اصلاح:** بررسی race با `-race`، تضمین بستن writer/reader، و افزودن deadline خواندن در half-open.
- **ریسک H1:** ندارد.
- **تست:** تست race و تست قطع ناگهانی.
- **وابستگی:** IRCF-002.

### IRCF-017 — استخر H1 و `UnreadedResponsesCount` ناقص (TODO)
- **فایل:** `transport/internet/splithttp/client.go:141-196`
- **توضیح فنی:** در HTTP/1.1، درخواست‌ها روی اتصال pool شده ارسال می‌شوند؛ اگر `UnreadedResponsesCount > 0` باشد پاسخ قبلی خوانده می‌شود، اما کامنت TODO نشان می‌دهد منطق کامل نیست و شمارنده به‌روزرسانی نمی‌شود (نیازمند تأیید).
- **سناریوی خرابی:** در ارسال‌های هم‌زمان/retry، پاسخ‌ها می‌توانند desync شوند و خطای `error while reading response` یا `bad status code` رخ دهد.
- **شدت:** 🟡 Medium.
- **سمت:** کلاینت.
- **نوع راه‌حل:** patch.
- **طرح اصلاح:** تکمیل مدیریت `UnreadedResponsesCount` و تست هم‌زمانی؛ یا استفاده از HTTP/2 در صورت امکان.
- **ریسک H1:** ندارد.
- **تست:** تست هم‌زمانی PostPacket روی HTTP/1.1 با تأخیر پاسخ.
- **وابستگی:** IRCF-015.

### IRCF-018 — پیش‌فرض‌های xmux همه صفر
- **فایل:** `transport/internet/splithttp/config.go:459-512`، `transport/internet/splithttp/mux.go:75-92`
- **توضیح فنی:** همه getterهای xmux پیش‌فرض `{0,0}` برمی‌گردانند. در `newXmuxClient`، `leftUsage=-1` (نامحدود)، `LeftRequests=MaxInt32`، `UnreusableAt` صفر. یعنی بدون محدودیت تعداد درخواست/اتصال.
- **سناریوی خرابی:** در بار بالا یا قطعی، تعداد اتصال‌ها/درخواست‌ها کنترل‌نشده رشد می‌کند؛ همچنین `hKeepAlivePeriod=0` به IRCF-003 منجر می‌شود.
- **شدت:** 🟡 Medium.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config (تنظیم مقادیر منطقی) + patch برای پیش‌فرض‌های امن.
- **طرح اصلاح:** پیشنهاد `maxConcurrency` ۴–۸، `maxConnections` ۲–۴، `hMaxRequestTimes` ۶۰۰–۹۰۰، `hMaxReusableSecs` ۳۰۰–۶۰۰، `hKeepAlivePeriod` ۳۰.
- **ریسک H1:** ندارد.
- **تست:** پایش تعداد اتصال‌ها در بار مصنوعی.
- **وابستگی:** IRCF-003.

### IRCF-019 — padding ۱۰۰–۱۰۰۰ بایت در برابر DPI ایران
- **فایل:** `transport/internet/splithttp/xpadding.go:179-188`، `transport/internet/splithttp/xpadding.go:78-121`
- **توضیح فنی:** `GetNormalizedXPaddingBytes` پیش‌فرض ۱۰۰–۱۰۰۰ بایت. روش‌های `repeat-x` و `tokenish` (Base62) با اعتبارسنجی Huffman HPACK.
- **سناریوی خرابی:** در DPI ایران، padding کوچک ممکن است الگوی طول/فریم را پنهان نکند؛ از طرفی padding بزرگ‌تر در هدر/کوکی می‌تواند از `MaxHeaderBytes` 8192 عبور کند (IRCF-026).
- **شدت:** 🟡 Medium.
- **سمت:** هر دو.
- **نوع راه‌حل:** config.
- **طرح اصلاح:** تنظیم padding بر اساس مسیر (مثلاً ۵۰۰–۲۰۰۰) و تست با DPI؛ استفاده از `tokenish` برای هدر/کوکی.
- **ریسک H1:** ندارد (فقط اندازه).
- **تست:** اندازه‌گیری اندازه هدر و تست عبور از DPI.
- **وابستگی:** IRCF-026.

### IRCF-020 — Early Data (`?ed=`) از طریق CF
- **فایل:** `transport/internet/websocket/dialer.go:94-97`، `transport/internet/websocket/hub.go:45-50`
- **توضیح فنی:** کلاینت `ed` را در `Sec-WebSocket-Protocol` به‌صورت Base64 RawURL می‌فرستد و در query `?ed=` نیز قرار می‌گیرد؛ سرور آن را decode و به‌عنوان `extraReader` استفاده می‌کند.
- **سناریوی خرابی:** CF ممکن است هدر `Sec-WebSocket-Protocol` را تغییر دهد یا حذف کند (نیازمند تأیید)؛ در این صورت Early Data از دست می‌رود ولی اتصال باید fallback کند. اگر سرور `ed` را از query نخواند، داده اولیه گم می‌شود.
- **شدت:** 🟡 Medium.
- **سمت:** هر دو.
- **نوع راه‌حل:** config (تست `ed`؛ در صورت مشکل خاموش‌کردن) + patch برای fallback.
- **طرح اصلاح:** اطمینان از سازگاری CF با `Sec-WebSocket-Protocol`؛ در صورت عدم پشتیبانی، `ed=0`.
- **ریسک H1:** ندارد.
- **تست:** تست `?ed=2560` از طریق CF و بررسی داده اولیه.
- **وابستگی:** ندارد.

### IRCF-021 — TLS handshake 10s / WS dial 8s
- **فایل:** `transport/internet/splithttp/dialer.go:180`، `transport/internet/websocket/dialer.go:99`
- **توضیح فنی:** XHTTP TLS handshake با context timeout 10s؛ WS dial با 8s.
- **سناریوی خرابی:** در ایران با RTT بالا/قطعی، handshake به CF ممکن است بیش از ۸–۱۰ ثانیه طول بکشد و اتصال fail شود.
- **شدت:** 🟡 Medium.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config/patch (قابل تنظیم کردن).
- **طرح اصلاح:** افزایش به ۱۵–۲۰s یا قابل تنظیم؛ همراه با retry.
- **ریسک H1:** ندارد.
- **تست:** تأخیر مصنوعی در handshake.
- **وابستگی:** IRCF-011.

### IRCF-022 — keepalive TCP پیش‌فرض ۴۵s و نبود `tcpUserTimeout`
- **فایل:** `transport/internet/system_dialer.go:121-143`، `transport/internet/sockopt_linux.go:132-150`
- **توضیح فنی:** پیش‌فرض Chrome: `Idle=45s`, `Interval=45s`, `Count=-1`. `tcpUserTimeout` فقط اگر تنظیم شود اعمال می‌شود (`sockopt_linux.go:164`).
- **سناریوی خرابی:** در NAT/CF، اتصال half-open تا مدت طولانی تشخیص داده نمی‌شود؛ `Count=-1` یعنی تلاش نامحدود. در قطعی LTE/WiFi، سوکت مرده باقی می‌ماند.
- **شدت:** 🟡 Medium.
- **سمت:** هر دو.
- **نوع راه‌حل:** config (تنظیم `tcpKeepAliveIdle`/`tcpKeepAliveInterval` و `tcpUserTimeout`).
- **طرح اصلاح:** `tcpKeepAliveIdle=30`, `tcpKeepAliveInterval=10`, `tcpUserTimeout=30000` (ms) برای مسیر ایران.
- **ریسک H1:** ندارد.
- **تست:** قطع NAT مصنوعی و زمان تشخیص.
- **وابستگی:** ندارد.

### IRCF-023 — `freedom.domainStrategy` پیش‌فرض AsIs
- **فایل:** `proxy/freedom/freedom.go:70-72`، `transport/internet/dialer.go:227-245`
- **توضیح فنی:** `resolveStrategy` از `streamSettings.SocketSettings.DomainStrategy` خوانده می‌شود؛ پیش‌فرض AsIs است.
- **سناریوی خرابی:** سرور مقصد را با DNS محلی resolve می‌کند؛ در ایران DNS مسموم/مختل است و resolve fail می‌شود. با `UseIP`/`UseIPv4` و DNS مناسب، رفتار بهتر می‌شود.
- **شدت:** 🟡 Medium.
- **سمت:** سرور.
- **نوع راه‌حل:** config.
- **طرح اصلاح:** تنظیم `domainStrategy` در outbound freedom و DNS سرور.
- **ریسک H1:** ندارد.
- **تست:** resolve دامنه با DNS مختل و بررسی موفقیت.
- **وابستگی:** IRCF-010.

### IRCF-024 — شکاف لاگ/متریک برای عیب‌یابی سمت CF
- **فایل:** `app/stats/command/command.go:30-207`، `app/proxyman/command/command.go:60-143`
- **توضیح فنی:** APIهای آمار موجودند اما متریک‌های خاص CF (تعداد ۵۲۴، sessionهای XHTTP، XFF، وضعیت uploadQueue) وجود ندارد.
- **سناریوی خرابی:** عیب‌یابی «قطع‌های تصادفی» بدون دیدن session/queue سخت است.
- **شدت:** 🟢 Low.
- **سمت:** سرور.
- **نوع راه‌حل:** patch (افزودن متریک/لاگ).
- **طرح اصلاح:** افزودن شمارنده‌های session/queue و لاگ‌های ساختاریافته در فاز بعد.
- **ریسک H1:** ندارد.
- **تست:** بررسی خروجی API.
- **وابستگی:** ندارد.

### IRCF-025 — سازگاری APIهای 3x-ui
- **فایل:** `app/stats/command/command.go:30-217`، `app/proxyman/command/command.go:60-196`
- **توضیح فنی:** `StatsService` (GetStats، GetStatsOnline، GetAllOnlineUsers، QueryStats، GetSysStats و ...) و `HandlerService` (AddInbound، RemoveInbound، AlterInbound، ListInbounds، GetInboundUsers، GetInboundUsersCount) بدون تغییرند.
- **نتیجه:** هیچ تغییری در فاز ۱ لازم نیست؛ در فازهای بعد نباید امضای این APIها تغییر کند (H3).
- **شدت:** 🟢 Low.
- **سمت:** سرور.
- **نوع راه‌حل:** بدون تغییر.
- **تست:** تست‌های موجود پکیج‌های `app/stats/command` و `app/proxyman/command` پاس می‌شوند.
- **وابستگی:** ندارد.

### IRCF-026 — `MaxHeaderBytes` 8192 در برابر padding هدر/کوکی
- **فایل:** `transport/internet/splithttp/config.go:236-242`، `transport/internet/splithttp/hub.go:581`
- **توضیح فنی:** `GetNormalizedServerMaxHeaderBytes` پیش‌فرض 8192. اگر padding در هدر/کوکی بزرگ باشد یا `uplinkChunkSize` برای cookie ۲–۳KiB باشد، ممکن است از سقف عبور کند.
- **سناریوی خرابی:** درخواست با هدر بزرگ → ۴۳۱/۴۰۰ و قطع اتصال.
- **شدت:** 🟢 Low.
- **سمت:** سرور.
- **نوع راه‌حل:** config (افزایش `serverMaxHeaderBytes` یا کاهش padding).
- **طرح اصلاح:** هماهنگ‌کردن اندازه padding با سقف هدر.
- **ریسک H1:** ندارد.
- **تست:** ارسال هدر بزرگ و بررسی پاسخ.
- **وابستگی:** IRCF-019.

### IRCF-027 — reap شدن session پس از ۳۰ ثانیه و نشتی در قطع ناگهانی
- **فایل:** `transport/internet/splithttp/hub.go:84-95`، `transport/internet/splithttp/hub.go:355-366`
- **توضیح فنی:** `upsertSession` یک `time.AfterFunc(30s)` می‌گذارد که session را حذف و `uploadQueue.Close()` می‌کند، مگر `isFullyConnected` بسته شود. در GET، `defer h.sessions.Delete(sessionId)`.
- **سناریوی خرابی:** اگر کلاینت POST بفرستد ولی GET نیاید، session پس از ۳۰s پاک می‌شود (خوب). اما در قطع ناگهانی وسط stream، بسته‌شدن `uploadQueue` و goroutineها ممکن است تا timeoutهای پایین‌دست طول بکشد؛ با IRCF-001 تشدید می‌شود.
- **شدت:** 🟢 Low.
- **سمت:** سرور.
- **نوع راه‌حل:** patch.
- **طرح اصلاح:** اطمینان از بستن کامل queue و cancel کردن context در قطع.
- **ریسک H1:** ندارد.
- **تست:** تست قطع ناگهانی و شمارش session/goroutine.
- **وابستگی:** IRCF-001.

### IRCF-028 — TFO/MPTCP/v6only پشت CDN
- **فایل:** `transport/internet/sockopt_linux.go:125-130`، `transport/internet/system_dialer.go:151-154`، `transport/internet/config.proto`
- **توضیح فنی:** `tcpFastOpen` روی inbound/outbound اعمال می‌شود؛ `tcpMptcp` با `SetMultipathTCP(true)`؛ `v6only` در inbound.
- **سناریوی خرابی:** TFO به لبه CF ممکن است نادیده گرفته شود یا در ایران مسدود باشد؛ MPTCP فقط اگر kernel و مسیر پشتیبانی کنند؛ IPv6 ناقص در ایران می‌تواند اتصال را کند کند.
- **شدت:** 🟢 Low.
- **سمت:** هر دو.
- **نوع راه‌حل:** config.
- **طرح اصلاح:** TFO را برای inbound پشت cloudflared لازم نیست؛ MPTCP را فقط در صورت پشتیبانی؛ `v6only` را با توجه به IPv6 ایران تنظیم کنید.
- **ریسک H1:** ندارد.
- **تست:** تست اتصال با/بدون هر گزینه.
- **وابستگی:** ندارد.

### IRCF-029 — fragment/tlshello سمت کلاینت برای DPI
- **فایل:** `proxy/freedom/freedom.go:453-459`، `proxy/freedom/freedom.go:769-848`
- **توضیح فنی:** `FragmentWriter` فقط در freedom و برای TCP؛ `tlshello` در تنظیمات fragment.
- **سناریوی خرابی:** DPI ایران ClientHello را با SNI فیلتر می‌کند؛ fragment سمت کلاینت (قبل از CF) می‌تواند کمک کند، اما روی مسیر کلاینت→CF باید در کانفیگ کلاینت فعال شود، نه سرور.
- **شدت:** 🟢 Low.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config.
- **طرح اصلاح:** فعال‌کردن fragment/tlshello در کانفیگ کلاینت در صورت مشاهده RST/DPI.
- **ریسک H1:** ندارد.
- **تست:** تست با DPI شبیه‌سازی‌شده.
- **وابستگی:** ندارد.

### IRCF-030 — کاربرد `dialerProxy` در این توپولوژی
- **فایل:** `transport/internet/dialer.go:247-256`، `transport/internet/dialer.go:86-114`
- **توضیح فنی:** `dialerProxy` اتصال را از طریق outbound دیگری redirect می‌کند؛ در این حالت HappyEyeballs غیرفعال است (`dialer.go:239`).
- **سناریوی خرابی:** اگر برای دور زدن محدودیت استفاده شود، ممکن است با HappyEyeballs/زمان‌بندی‌ها تداخل کند.
- **شدت:** 🟢 Low.
- **سمت:** کلاینت.
- **نوع راه‌حل:** config.
- **طرح اصلاح:** فقط در صورت نیاز و با آگاهی از غیرفعال‌شدن HappyEyeballs.
- **ریسک H1:** ندارد.
- **تست:** تست زنجیره outbound.
- **وابستگی:** IRCF-011.

---

## ۵) جدول «پیش‌فرض فعلی ← مقدار پیشنهادی»

| پارامتر | پیش‌فرض فعلی | محل | مقدار پیشنهادی | دلیل |
|---|---|---|---|---|
| `heartbeatPeriod` (WS) | 0 (بدون ping) | `transport/internet/websocket/connection.go:27-30` | 30s | جلوگیری از idle cutoff ~100s CF |
| `xmux.hKeepAlivePeriod` | 0 → Chromium 0 | `transport/internet/splithttp/dialer.go:191-216` | 30s | PING دوره‌ای HTTP/2 |
| `scStreamUpServerSecs` | 20–80s | `transport/internet/splithttp/config.go:199-208` | 15–30s | فاصله کمتر از cutoff CF |
| `scMaxBufferedPosts` | 30 | `transport/internet/splithttp/config.go:191-197` | 64–128 | تحمل reordering ایران |
| `scMaxEachPostBytes` | 1,000,000 | `transport/internet/splithttp/config.go:169-178` | 256KB–512KB | کاهش فشار حافظه/goroutine |
| `scMinPostsIntervalMs` | 30ms | `transport/internet/splithttp/config.go:180-189` | 10–30ms | تعادل تأخیر/بار |
| `xPaddingBytes` | 100–1000 | `transport/internet/splithttp/xpadding.go:179-188` | 500–2000 (تست‌شده) | پوشش بهتر DPI |
| `serverMaxHeaderBytes` | 8192 | `transport/internet/splithttp/config.go:236-242` | 16384 در صورت padding بزرگ | جلوگیری از 431 |
| `ReadHeaderTimeout` | 4s | `splithttp/hub.go:580`، `websocket/hub.go:125` | 10s | RTT/قطعی ایران |
| `Handshake` (policy) | 60s | `app/policy/policy.go:109` | 60s (فعلی مناسب) | هم‌ترازی با nginx |
| `ConnectionIdle` | 300s | `app/policy/policy.go:110` | 300s یا کمتر | آزادسازی منابع |
| `UplinkOnly` | 1s | `app/policy/policy.go:111` | 30s | دانلود طولانی پشت CDN |
| `DownlinkOnly` | 1s | `app/policy/policy.go:112` | 30s | پاسخ کند پشت CDN |
| DNS `timeoutMs` | 4000ms | `app/dns/nameserver.go:174-177` | 2000ms + fallback TCP/DoH | اختلال UDP/53 |
| dialer timeout | 16s | `transport/internet/system_dialer.go:145` | 8–10s | شکست سریع‌تر |
| TLS handshake (XHTTP) | 10s | `transport/internet/splithttp/dialer.go:180` | 15–20s | RTT بالا |
| WS dial | 8s | `transport/internet/websocket/dialer.go:99` | 15s | RTT بالا |
| TCP keepalive idle/interval | 45s/45s | `transport/internet/system_dialer.go:122-127` | 30s/10s | تشخیص سریع‌تر half-open |
| `tcpUserTimeout` | 0 (غیرفعال) | `transport/internet/sockopt_linux.go:164` | 30000ms | تشخیص سوکت مرده |
| `happyEyeballs` | غیرفعال | `transport/internet/dialer.go:239-244` | tryDelay 250ms، maxConcurrent 2–3 | انتخاب سریع IP سالم CF |
| `freedom.domainStrategy` | AsIs | `proxy/freedom/freedom.go:70-72` | UseIP/UseIPv4 + DNS سالم | DNS مختل ایران |
| `mux`/XUDP | بسته به کانفیگ | `proxy/vless/multiplex` | خاموش | ناسازگاری با CDN |
| `acceptProxyProtocol` | false | `transport/internet/websocket/hub.go:90` | false (اجباری) | cloudflared PROXY نمی‌فرستد |
| `trustedXForwardedFor` | خالی | `common/protocol/http/headers.go:13-39` | هدر trusted CF | IP واقعی کاربر |

---

## ۶) ماتریس سازگاری کلاینت‌ها (بخش F)

| کلاینت | WS + `?ed=` | XHTTP packet-up | XHTTP stream-up | XHTTP stream-one | نکته |
|---|---|---|---|---|---|
| v2rayNG (Xray) | ✅ | ✅ | ✅ | ✅ | مرجع Xray؛ سازگار با همه حالت‌ها |
| Nekoray (Xray/sing-box) | ✅ | ✅ (Xray) | ✅ (Xray) | ✅ (Xray) | در حالت sing-box هسته، XHTTP پشتیبانی نمی‌شود (نیازمند تأیید نسخه) |
| v2box (sing-box) | ✅ | ❌/محدود | ❌/محدود | ❌/محدود | sing-box XHTTP را کامل پشتیبانی نمی‌کند (نیازمند تأیید نسخه) |
| Streisand (sing-box) | ✅ | ❌/محدود | ❌/محدود | ❌/محدود | همان محدودیت sing-box |
| Hiddify (sing-box) | ✅ | ❌/محدود | ❌/محدود | ❌/محدود | همان محدودیت sing-box |

نکات:
- WS + Early Data (`?ed=`) توسط Xray و sing-box پشتیبانی می‌شود؛ اما عبور `Sec-WebSocket-Protocol` از CF نیازمند تست میدانی است (IRCF-020).
- XHTTP فقط در هسته Xray کامل است؛ برای کاربران sing-box باید WS ارائه شود.
- `stream-one` بیشترین ریسک سازگاری با cloudflared HTTP/1.1 را دارد (IRCF-013).
- هر پیشنهاد فاز بعد که wire format WS/XHTTP را عوض کند (H1) باید ماتریس بالا را دوباره ارزیابی کند.

---

## ۷) نقشه راه فازبندی‌شده

### فاز ۲ — Critical (ریسک کم، اثر بالا)
1. IRCF-002: تنظیم `heartbeatPeriod=30` (config) — ریسک کم.
2. IRCF-003: تنظیم `xmux.hKeepAlivePeriod=30` (config) — ریسک کم.
3. IRCF-001: پیاده‌سازی deadline در `splitConn` (patch) — ریسک متوسط؛ نیاز به تست race.
4. IRCF-006: تنظیم `trustedXForwardedFor` (config) — ریسک کم.
5. IRCF-007: اطمینان از خاموش‌بودن `acceptProxyProtocol` (config) — ریسک کم.

### فاز ۳ — High
6. IRCF-005: افزایش/قابل‌تنظیم‌کردن `ReadHeaderTimeout` (patch) — ریسک کم.
7. IRCF-004: حذف شرط Referer برای padding stream-up (patch) — ریسک متوسط (H1).
8. IRCF-008: افزایش `scMaxBufferedPosts` (config) — ریسک کم.
9. IRCF-009: افزایش `UplinkOnly`/`DownlinkOnly` (config) — ریسک کم.
10. IRCF-010: کانفیگ DNS با TCP/DoH و fallback (config) — ریسک کم.
11. IRCF-011: فعال‌کردن HappyEyeballs و کاهش dial timeout (config) — ریسک کم.
12. IRCF-012: خاموش‌کردن mux/XUDP (config) — ریسک کم.
13. IRCF-013: انتخاب packet-up/stream-up به‌جای stream-one (config) — ریسک کم.

### فاز ۴ — Medium
14. IRCF-014: تنظیم sniffing/metadataOnly (config) — ریسک کم.
15. IRCF-015: محدودکردن goroutineهای PostPacket (patch) — ریسک متوسط.
16. IRCF-016: بهبود Close/half-open WS (patch) — ریسک متوسط.
17. IRCF-017: تکمیل H1 pool (patch) — ریسک متوسط.
18. IRCF-018: پیش‌فرض‌های امن xmux (patch/config) — ریسک کم.
19. IRCF-019: تنظیم padding (config) — ریسک کم.
20. IRCF-020: تست/تنظیم Early Data (config) — ریسک کم.
21. IRCF-021: افزایش timeoutهای handshake (config/patch) — ریسک کم.
22. IRCF-022: تنظیم keepalive/user_timeout (config) — ریسک کم.
23. IRCF-023: تنظیم domainStrategy (config) — ریسک کم.

### فاز ۵ — Low
24. IRCF-024: متریک/لاگ CF (patch) — ریسک کم.
25. IRCF-026: هماهنگی MaxHeaderBytes/padding (config) — ریسک کم.
26. IRCF-027: بهبود reap/cleanup (patch) — ریسک کم.
27. IRCF-028: تنظیم TFO/MPTCP/v6only (config) — ریسک کم.
28. IRCF-029: fragment/tlshello سمت کلاینت (config) — ریسک کم.
29. IRCF-030: dialerProxy در صورت نیاز (config) — ریسک کم.

---

## ۸) ابهام‌ها و سؤالات پیش از اصلاح

1. نسخه دقیق cloudflared و کانفیگ آن (آیا `http2Origin` یا `noTLSVerify` یا `proxyProtocol` فعال است؟) — برای تأیید IRCF-007 و IRCF-013.
2. آیا CF در پلن فعلی هدر `Sec-WebSocket-Protocol` را حفظ می‌کند؟ (IRCF-020)
3. آیا `CF-Connecting-IP` در همه درخواست‌های تانل حاضر است و کدام هدر به‌عنوان trusted استفاده می‌شود؟ (IRCF-006)
4. کدام حالت XHTTP در کانفیگ فعلی 3x-ui استفاده می‌شود: packet-up، stream-up یا stream-one؟ (IRCF-004، IRCF-013)
5. آیا `mux`/XUDP در کانفیگ فعلی فعال است؟ (IRCF-012)
6. مقادیر فعلی policy level در 3x-ui (Handshake/Idle/UplinkOnly/DownlinkOnly) چیست؟ (IRCF-009)
7. DNS سرور فعلی چیست و آیا TCP/DoH در دسترس است؟ (IRCF-010)
8. آیا کاربران sing-box (v2box/Streisand/Hiddify) باید پشتیبانی شوند یا فقط Xray؟ (ماتریس سازگاری)
9. آیا `tcpMptcp` روی سرور آلمان و کلاینت‌های ایران قابل استفاده است؟ (IRCF-028)
10. آیا لاگ‌های دسترسی/آمار 3x-ui برای تشخیص IP واقعی نیاز به تغییر دارند؟ (IRCF-006، IRCF-024)

---

## پیوست: baseline اجرای `go test ./...`

اجرا بدون هیچ تغییر کد:

- اجرای اول با `GOPROXY` پیش‌فرض: خطای `403 Forbidden` برای `github.com/klauspost/compress@v1.20.4` از `proxy.golang.org`.
- اجرای دوم با `set GOPROXY=direct && go test ./...`:
  - پاس: `transport/internet/splithttp` (2.990s)، `transport/internet/websocket` (1.173s)، `common/websocket` (cached)، `app/policy` (cached)، `app/stats/command` (1.740s)، `app/proxyman/outbound` (13.644s)، `proxy/freedom` (6.513s)، `proxy/vless/multiplex` (1.648s)، `transport/internet` (3.274s)، `testing/scenarios` (22.274s).
  - خطاهای محیطی (نه رگرسیون کد):
    - `proxy/http [build failed]` — `fatal error: runtime: cannot allocate memory` (OOM در build).
    - `app/dns` — `TestDNSScriptGeoIPFallback` و `TestDOHNameServer` (بدون اینترنت).
    - `app/router` — `TestChinaSites` (نبود `resources/geosite.dat`).
    - `common/geodata` — نبود `geoip.dat`/`geosite.dat`.
    - `transport/internet/tls` — `TestECHDial` (بدون اینترنت به `cloudflare.com`).

نتیجه: baseline کد سالم است؛ خطاها ناشی از محیط اجرا (اینترنت/فایل‌های geodata/حافظه) هستند.
