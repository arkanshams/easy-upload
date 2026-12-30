# Barandaz (بارانداز)

مدیریت فایل خصوصی برای یک فولدر روی سرور: آپلود، ویرایش، تغییر نام، انتقال، zip، سطل زباله و لینک اشتراک.

- `server/`: برنامه‌ی Go (کتابخانه‌ی استاندارد، و سه بسته‌ی کوچک برای رمز، ترمینال و QR)
- `web/`: رابط کاربری React + TypeScript، که داخل فایل اجرایی قرار می‌گیرد
- `deploy/`: سرویس systemd، کانفیگ nginx و اسکریپت نصب
- `release/`: خروجی آماده برای سرور (سرور همین پوشه را نصب می‌کند و به Go و Node نیاز ندارد)

## نصب روی سرور

**۱. DNS:** یک رکورد `A` با نام `upload` و مقدار IP سرور بساز. اگر دامنه پشت Cloudflare است، هنگام نصب رکورد را روی «DNS only» بگذار.

**۲. ارسال به گیت‌هاب** (از پوشه‌ی پروژه، در PowerShell):

```powershell
.\build.ps1; git add -A; git commit -m "Update"; git push
```

**۳. نصب** (روی سرور):

```bash
git clone --depth 1 https://github.com/arkanshams/easy-upload.git /var/www/easy-upload
cd /var/www/easy-upload/release && sudo bash install.sh upload.example.com
```

certbot باید نصب باشد (`sudo apt install certbot`).

اسکریپت اول تست‌های برنامه را روی خود سرور اجرا می‌کند. بعد نام کاربری و رمز (حداقل ۱۲ کاراکتر) می‌پرسد، گواهی HTTPS می‌گیرد و سایت را به nginx اضافه می‌کند. سایت‌های دیگر تغییر نمی‌کنند. اگر nginx کانفیگ جدید را قبول نکند، همان کانفیگ برداشته می‌شود.

برای به‌روزرسانی، مرحله‌ی ۲ را تکرار کن و روی سرور این را بزن. حساب و فایل‌ها می‌مانند.

```bash
cd /var/www/easy-upload && git pull && cd release && sudo bash install.sh upload.example.com
```

## نگه‌داری

| کار | دستور روی سرور |
|---|---|
| وضعیت و لاگ | `systemctl status barandaz` و `journalctl -u barandaz -n 50` |
| رمز را فراموش کردی، یا می‌خواهی همه‌جا خارج شوی | `sudo runuser -u barandaz -- barandaz setup -data /var/lib/barandaz` |
| ورود دومرحله‌ای با Authenticator (اختیاری) | همان دستور بالا با `-totp` در آخر |
| پشتیبان‌گیری | `/var/www/uploads` و `/var/lib/barandaz` |

- آیتم‌های سطل زباله بعد از ۳۰ روز و آپلودهای نیمه‌کاره بعد از ۷ روز پاک می‌شوند.
- فایل‌ها مال کاربر `barandaz` هستند. فایلی که مستقیم روی سرور در این فولدر می‌گذاری باید برای این کاربر قابل نوشتن باشد.
- برای تغییر فولدر، `-root` و `ReadWritePaths` و `NoExecPaths` را در `barandaz.service` عوض کن. اگر مسیر زیر `/home` است، `ProtectHome` را هم `no` کن.

## میانبرها

`Ctrl+K` یا `/` جستجو و دستورها، `U` آپلود، `N` فولدر جدید، `F2` تغییر نام، `Del` سطل زباله، `Ctrl+C / X / V` کپی و انتقال، `Ctrl+S` ذخیره در ویرایشگر، `Backspace` فولدر بالاتر.

## توسعه

به Node.js 22 و Go 1.27 نیاز دارد. `build.ps1` تست‌ها را اجرا می‌کند و `release/` را می‌سازد.

نسخه‌ی آزمایشی ویندوز: `dev\barandaz.exe serve -root dev/files -data dev/data`، سپس http://localhost:8090. ورود آزمایشی در `dev/test-login.txt` است.
