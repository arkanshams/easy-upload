<p align="center"><img src="docs/images/banner-en.webp" width="100%" alt="Barandaz, all your server's files in one browser tab"></p>

<p align="center"><b>English</b> &nbsp;&nbsp;|&nbsp;&nbsp; <a href="README.fa.md"><b>فارسی</b></a></p>

Barandaz (بارانداز) is a private file manager that you install on your own server. Send files from a laptop or phone, keep folders tidy, and edit code and config files in place, without FTP and without SSH.

<p align="center">
<a href="#features"><b>Features</b></a> &nbsp;&nbsp;&nbsp;
<a href="#security"><b>Security</b></a> &nbsp;&nbsp;&nbsp;
<a href="#installation"><b>Installation</b></a> &nbsp;&nbsp;&nbsp;
<a href="#maintenance"><b>Maintenance</b></a> &nbsp;&nbsp;&nbsp;
<a href="#shortcuts"><b>Shortcuts</b></a> &nbsp;&nbsp;&nbsp;
<a href="#development"><b>Development</b></a>
</p>

<picture>
  <source media="(prefers-color-scheme: light)" srcset="docs/images/app-light.webp">
  <img src="docs/images/app-dark.webp" width="100%" alt="The folder tree, file list and code editor side by side">
</picture>

## Features

### <img src="docs/images/mark-upload.svg" width="28" alt=""> Uploads that don't stop halfway

Drop a file or a whole folder on the page, or choose the destination yourself and create a new folder on the spot.

- Lost your connection? It retries several times by itself and **continues from where it stopped**.
- Pause, resume or cancel each upload separately.
- If a file with the same name exists, it asks: keep both, replace or skip. The replaced file goes to the trash.
- Files are sent in pieces, so the only size limit is the free disk space.
- The default upload folder is `/var/www/uploads`, and you can change it whenever you like.

<p><img src="docs/images/upload.webp" width="100%" alt="Several uploads at once: one being sent, one paused, one with a name that is taken"></p>

### <img src="docs/images/mark-manage.svg" width="28" alt=""> The whole server within reach

- See and move through **every folder** from `/` down.
- Copy, move, rename and create files and folders, from the menu, by drag and drop, or with the keyboard.
- Zip several files together, extract a zip in place, or download a whole folder at once.
- Search the whole server with <kbd>Ctrl K</kbd>. Type a path such as `/etc/nginx` to go straight there.
- Anything you delete stays **in the trash for 30 days** and comes back with one click.

<p><img src="docs/images/search.webp" width="100%" alt="Searching files, folders and commands from one box"></p>

### <img src="docs/images/mark-edit.svg" width="28" alt=""> Editing and preview

- A code editor with syntax highlighting, line numbers and search, for text files up to 5 MB.
- Preview images, video, audio, PDF and Markdown without downloading them.
- If a file has changed on the server since you opened it, you are told before saving, so nobody's work is lost.
- If you try to leave with unsaved changes, it asks first.

### <img src="docs/images/mark-share.svg" width="28" alt=""> Share links

Create a download link for a file or folder and send it; the recipient does not need an account. A link works for one hour, one day, 7 days, 30 days, or until you remove it.

### <img src="docs/images/mark-phone.svg" width="28" alt=""> The same app everywhere

Uploading, editing and managing files work on a phone too. There are light and dark themes as well.

<p><img src="docs/images/phones.webp" width="100%" alt="The file list, editor and file menu on a phone"></p>

## Security

A program with access to your server's files should have an answer to these questions:

| If… | What Barandaz does |
|---|---|
| **someone tries to guess the password** | After 6 failed attempts, that IP cannot sign in for 15 minutes. The password must have at least 12 characters. |
| **your password leaks** | With two-factor sign-in, the password alone is not enough and an Authenticator code is needed too. Each code works only once. |
| **someone looks for the stored password** | The password itself is not stored anywhere, only its Argon2id hash. Only root can read the account folder on the server. |
| **someone listens to the traffic** | The site works only over HTTPS (TLS 1.2 and up). The program itself cannot be reached from outside; only nginx connects to it. |
| **another site tries to act on your behalf** | Requests that change anything are refused from every other site, even your own subdomains. |
| **an uploaded file contains malicious code** | HTML and SVG files are not allowed to run scripts inside the app. |
| **you open a broken or malicious zip** | Dangerous names are refused, links inside it are ignored, and it cannot fill the disk. |
| **you delete something by mistake** | It goes to the trash. Main folders such as `/etc` and `/var` cannot be deleted or moved at all, and other system files need confirmation. |
| **you edit one of your site's files** | The file keeps its owner and permissions. A new file takes the owner of its folder, so the site keeps working. |
| **the program wants too many resources** | Its memory use never goes above 384 MB. Uploading and extracting always leave 512 MB of the disk free. |

<p><img src="docs/images/guard.webp" width="100%" alt="Asking for confirmation before deleting a system file"></p>

**Your data does not leave your server.** The app has no analytics and no ads, and even its fonts are loaded from your own server. All of its code is open, right here.

### What you should know

<table><tr><td>

⚠️ **Anyone who can sign in effectively has the whole server**, because the program runs as root to manage every user's files. Use a strong, unique password and turn on two-factor sign-in.

</td></tr></table>

- **Two-factor sign-in** is off by default. Turning it on takes one command: [Maintenance](#maintenance).
- **If you don't need the whole server**, limit the program to one folder: [Limiting to one folder](#limiting-to-one-folder).
- **A share link** lets anyone who has it download the file. Choose a short time for important files.
- **The trash is not a backup.** When you save a file in the editor, its previous text is not kept.
- This project has not had an independent security review yet. If you find a problem, tell the repository owner before making it public.

## Installation

**What you need:** an Ubuntu server with nginx and certbot (tried on 24.04), and a subdomain. Go, Node or a database are not needed.

**1. Point the subdomain to the server.** Create an `A` record named `upload` with the server's IP as its value. If the domain is behind Cloudflare, set the record to "DNS only" during installation.

**2. Run these on the server**, with your own address in place of `upload.example.com`:

```bash
sudo git clone --depth 1 https://github.com/arkanshams/easy-upload.git /var/www/easy-upload
cd /var/www/easy-upload/release && sudo bash install.sh upload.example.com
```

**3. Choose a username and password.** The installer asks for them right there. When you see `== Done`, the site is ready.

<details>
<summary><b>What exactly does the installer do?</b></summary>

1. Runs the program's tests on the server itself, in a temporary folder. If one fails, the installation stops there.
2. Installs the program as a systemd service that starts by itself when the server boots.
3. Gets an HTTPS certificate and adds a separate site to nginx. It does not change the config of your other sites.
4. If nginx does not accept the new config, removes it.
5. During an update, if the new version does not start, brings the previous version back.

To look at the server before installing, without changing anything, run `bash check.sh upload.example.com` in the same `release` folder.

</details>

### Updating

Your account, files, links and trash are kept.

```bash
cd /var/www/easy-upload && sudo git pull && cd release && sudo bash install.sh upload.example.com
```

## Maintenance

**Turning on two-factor sign-in.** It asks for the username and password again and shows a QR code for Authenticator:

```bash
sudo barandaz setup -data /var/lib/barandaz -totp
```

**Changing the password, or when you have forgotten it.** This also signs you out on every device. If you use two-factor sign-in, add `-totp` at the end, otherwise it is turned off:

```bash
sudo barandaz setup -data /var/lib/barandaz
```

**Status and logs:**

```bash
systemctl status barandaz
sudo journalctl -u barandaz -n 50
```

**Backups:** copy `/var/lib/barandaz` (account, links and settings) and the folders that matter to you. The two-factor key is in that folder too, so keep the copy somewhere safe.

**Automatic cleanup:** the trash is cleared after 30 days and unfinished uploads after 7 days.

### Limiting to one folder

<details>
<summary>For example, only <code>/var/www</code> instead of the whole server</summary>

Run `sudo systemctl edit barandaz` and write this in it. The `-home` folder must be inside `-root`:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/barandaz serve -root /var/www -home /var/www/uploads -data /var/lib/barandaz -addr 127.0.0.1:8090
```

Then run `sudo systemctl restart barandaz`. This setting survives updates. Share links outside the new folder are removed.

</details>

## Shortcuts

| Key | Action |
|---|---|
| <kbd>Ctrl K</kbd> or <kbd>/</kbd> | Search, commands and going to a path |
| <kbd>U</kbd> | Upload |
| <kbd>N</kbd> | New folder |
| <kbd>Enter</kbd> | Open |
| <kbd>Backspace</kbd> | Parent folder |
| <kbd>F2</kbd> | Rename |
| <kbd>Del</kbd> | Move to trash |
| <kbd>Ctrl A</kbd> | Select all |
| <kbd>Ctrl C</kbd> &nbsp; <kbd>Ctrl X</kbd> &nbsp; <kbd>Ctrl V</kbd> | Copy, cut and paste |
| <kbd>Ctrl S</kbd> | Save in the editor |

## Development

The backend is written in Go with the standard library, and the interface in React and TypeScript. The result is a single executable with everything inside it.

| Folder | What is in it |
|---|---|
| `server/` | The Go program and its tests |
| `web/` | The interface |
| `deploy/` | The systemd service, nginx config and installer |
| `release/` | The ready-made output; this is what the server installs |

<details>
<summary><b>Building and trying it on Windows</b></summary>

You need Node.js 22 and Go 1.27. This command runs the tests and builds `release/`:

```powershell
.\build.ps1
```

To try it, first create an account, then open `http://localhost:8090`:

```powershell
mkdir dev\files -Force
cd server; go build -o ..\dev\barandaz.exe .; cd ..
.\dev\barandaz.exe setup -data dev\data
.\dev\barandaz.exe serve -root dev\files -data dev\data
```

</details>

## License

[MIT](LICENSE)
