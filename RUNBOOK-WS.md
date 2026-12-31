# RUNBOOK — استقرار VLESS+WS فاز ۳ پشت cloudflared

> این runbook فقط برای هسته fork شده است. کانفیگ‌ها و wire format تغییر نکرده‌اند؛ کلاینت‌های موجود بدون تغییر کار می‌کنند.

## ۱) Canary (تست تدریجی قبل از جایگزینی اصلی)

هدف: تست fork روی یک مسیر جدا بدون دست‌زدن به کاربران فعلی.

1. یک hostname جدید روی همان tunnel در Cloudflare اضافه کنید (مثلاً `ws-canary.example.com`).
2. در `config.yml` مربوط به cloudflared، ingress جدید به یک پورت loopback جداگانه اشاره کند:
   ```yaml
   - hostname: ws-canary.example.com
     service: http://127.0.0.1:10001
   ```
3. یک instance جدا از Xray با binary fork روی همان پورت loopback اجرا کنید (کانفیگ inbound WS با `listen: 127.0.0.1` و `port: 10001`).
4. envهای لازم را فقط روی همین instance تنظیم کنید (مثلاً `XRAY_WS_STATS_LOG_SECONDS=60` برای دیدن سریع stats).
5. با یک کلاینت تست (v2rayNG یا sing-box) به hostname canary وصل شوید و چک‌لیست میدانی بخش ۵ را اجرا کنید.
6. بعد از تأیید canary، به بخش ۲ بروید.

## ۲) جایگزینی binary اصلی در پنل

> هشدار: به‌روزرسانی هسته از داخل پنل (3x-ui و مشابه) binary fork را بازنویسی می‌کند. بعد از هر core update پنل، binary fork را دوباره جایگزین کنید.

1. از binary فعلی پنل backup بگیرید:
   ```bash
   cp /usr/local/x-ui/bin/xray-linux-amd64 /usr/local/x-ui/bin/xray-linux-amd64.bak-$(date +%Y%m%d-%H%M%S)
   ```
   (مسیر را مطابق نصب پنل خود تنظیم کنید.)
2. binary fork را در همان مسیر کپی کنید و مجوز اجرا بدهید:
   ```bash
   cp xray-fork-linux-amd64 /usr/local/x-ui/bin/xray-linux-amd64
   chmod +x /usr/local/x-ui/bin/xray-linux-amd64
   ```
3. سرویس/هسته را از پنل restart کنید.
4. لاگ شروع listener را بررسی کنید:
   - خط `websocket: heartbeat period ... , idle timeout ...`
   - خط `websocket: stats active=...` بعد از رسیدن بازه `XRAY_WS_STATS_LOG_SECONDS`.
5. اگر پنل امکان core update خودکار دارد، آن را غیرفعال کنید یا بعد از هر update، مرحله ۱ تا ۴ را تکرار کنید.

## ۳) Rollback با env (بدون تعویض binary)

اگر رفتار جدید مشکلی ایجاد کرد، بدون برگرداندن binary می‌توانید با env رفتار را خاموش کنید:

| مشکل | env | مقدار |
|------|-----|-------|
| heartbeat / واچ‌داگ | `XRAY_WS_HEARTBEAT_SECONDS` | `0` (کل heartbeat و واچ‌داگ خاموش) |
| فقط واچ‌داگ | `XRAY_WS_IDLE_TIMEOUT_SECONDS` | `0` |
| فقط jitter | `XRAY_WS_HEARTBEAT_JITTER_PERCENT` | `0` |
| ReadHeaderTimeout | `XRAY_WS_READ_HEADER_TIMEOUT_SECONDS` | `4` (رفتار قدیمی) |
| لاگ stats | `XRAY_WS_STATS_LOG_SECONDS` | `0` |
| IP واقعی از CF | `XRAY_WS_TRUST_CF_IP` | حذف یا غیرفعال |

بعد از تغییر env، هسته را restart کنید. برای rollback کامل binary، فایل backup بخش ۲ را برگردانید.

## ۴) هشدار IP-Limit (ماژول D)

- ماژول D (`XRAY_WS_TRUST_CF_IP=1`) فقط IP واقعی کاربر را از `CF-Connecting-IP`/XFF استخراج می‌کند و روی loopback معتبر است.
- در ایران IP موبایل به‌سرعت عوض می‌شود (WiFi↔LTE، تغییر سلول، CGNAT). اگر IP-Limit پنل فعال باشد، کاربران سالم ممکن است به‌اشتباه محدود شوند.
- توصیه: ماژول D را فقط با IP-Limit خاموش یا سقف بالا فعال کنید. اگر IP-Limit لازم است، ابتدا سقف را بالا ببرید و رفتار reconnect کاربران موبایل را پایش کنید.

## ۵) چک‌لیست تست میدانی

- [ ] idle ≥ 150s روی v2rayNG → اتصال زنده بماند.
- [ ] idle ≥ 150s روی یک کلاینت sing-box → اتصال زنده بماند.
- [ ] قفل گوشی ۵ دقیقه → اتصال بعد از بازکردن زنده باشد یا با یک ping بازیافت شود.
- [ ] سوئیچ WiFi↔LTE → heartbeat شکست بخورد، اتصال بسته و کلاینت reconnect کند.
- [ ] دانلود طولانی (>۵ دقیقه) → بدون قطع idle.
- [ ] خط لاگ تجمیعی M4 را ببینید:
  `websocket: stats active=.. closed{ping=..,idle=..,normal=..} pings=.. pongs=..`
  - `active` باید با تعداد اتصال‌های واقعی هم‌خوان باشد.
  - `pings` و `pongs` باید هم‌راستا رشد کنند.
  - برای کاربر سالم، `closed.idle` نباید بالا برود.
- [ ] دقت آمار آنلاین پنل (3x-ui) → IP واقعی کاربر به‌جای `127.0.0.1` (با `XRAY_WS_TRUST_CF_IP=1`).
