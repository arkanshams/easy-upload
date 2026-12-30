#!/usr/bin/env bash
# Installs or updates Barandaz on Ubuntu. Adds its own nginx site; other sites are not touched.
#   sudo ./install.sh upload.example.com
set -euo pipefail

DOMAIN="${1:-}"
[[ "$DOMAIN" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.[a-z]+$ ]] || { echo "Usage: sudo ./install.sh upload.example.com"; exit 2; }
[[ $EUID -eq 0 ]] || { echo "Run this with sudo."; exit 2; }
cd "$(dirname "$(readlink -f "$0")")"
say() { printf '\n== %s\n' "$*"; }

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "This processor is not supported: $(uname -m)"; exit 1 ;;
esac
command -v nginx >/dev/null || { echo "nginx is not installed."; exit 1; }
nginx -t 2>/dev/null || { echo "The current nginx configuration already has an error. See: sudo nginx -t"; exit 1; }
command -v certbot >/dev/null || { echo "certbot is needed for HTTPS. Install it with: sudo apt install certbot"; exit 1; }
if [[ ! -f /etc/systemd/system/barandaz.service ]] && ss -ltnH 'sport = :8090' | grep -q .; then
  echo "Port 8090 is already used by another program. Change it in barandaz.service and nginx-https.conf, then run this again."; exit 1
fi

say "User and folders"
mkdir -p /var/www
id barandaz &>/dev/null || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin barandaz
if [[ ! -d /var/www/uploads ]]; then install -d -o barandaz -g barandaz -m 755 /var/www/uploads; fi

say "Checking the program on this server"
TESTDIR="$(mktemp -d)"; trap 'rm -rf "$TESTDIR"' EXIT
install -m 755 "selftest-linux-$ARCH" "$TESTDIR/selftest"; chown barandaz: "$TESTDIR"
(cd "$TESTDIR" && runuser -u barandaz -- env TMPDIR="$TESTDIR" GOMEMLIMIT=120MiB ./selftest -test.parallel=1)
# The parts that need root, under the same limits as the service. They only touch $TESTDIR.
LIMITS=(); while IFS= read -r line; do LIMITS+=(-p "$line"); done < <(grep -E '^(CapabilityBoundingSet|NoNewPrivileges|RestrictSUIDSGID|PrivateDevices|ProtectKernelTunables|ProtectControlGroups|LockPersonality|MemoryDenyWriteExecute|SystemCallArchitectures|SystemCallFilter|MemoryMax)=' barandaz.service)
systemd-run --quiet --wait --collect --pipe "${LIMITS[@]}" -p WorkingDirectory="$TESTDIR" -p "Environment=TMPDIR=$TESTDIR GOMEMLIMIT=120MiB" \
  "$TESTDIR/selftest" -test.parallel=1 -test.run 'OwnerIsKept|AbsoluteLinks|SymlinkEscape|MoveBetweenDisks|WholeServer'

say "Program"
OLD=""
if [[ -x /usr/local/bin/barandaz && -f /etc/systemd/system/barandaz.service && -f /var/lib/barandaz/account.json ]]; then
  OLD="$TESTDIR/old"; install -d -m 700 "$OLD"
  systemctl stop barandaz || true
  cp -a /usr/local/bin/barandaz /etc/systemd/system/barandaz.service "$OLD/"
  # Accounts, links and the notes of where trashed files came from (not the files themselves).
  tar -C / -cf "$OLD/state.tar" var/lib/barandaz $(cd / && find var/www/uploads/.barandaz/trash -maxdepth 1 -name '*.json' 2>/dev/null)
fi
go_back() {
  echo "The new version did not start:"; journalctl -u barandaz -n 20 --no-pager || true
  if [[ -n $OLD ]]; then
    systemctl stop barandaz || true
    cp -a "$OLD/barandaz" /usr/local/bin/barandaz
    cp -a "$OLD/barandaz.service" /etc/systemd/system/barandaz.service
    tar -C / -xpf "$OLD/state.tar"
    systemctl daemon-reload; systemctl restart barandaz && echo "The previous version is running again."
  fi
  exit 1
}
install -m 755 "barandaz-linux-$ARCH" /usr/local/bin/barandaz.new
mv /usr/local/bin/barandaz.new /usr/local/bin/barandaz
install -m 644 barandaz.service /etc/systemd/system/barandaz.service
install -d -m 700 /var/lib/barandaz
if [[ ! -f /var/lib/barandaz/account.json ]]; then
  say "Your account"
  /usr/local/bin/barandaz setup -data /var/lib/barandaz
fi
systemctl daemon-reload
systemctl enable barandaz >/dev/null
systemctl restart barandaz || go_back
UP=""
for _ in {1..20}; do curl -fsS -o /dev/null http://127.0.0.1:8090/ 2>/dev/null && UP=1 && break; sleep 0.5; done
[[ -n $UP ]] || go_back

SITE=/etc/nginx/sites-available/barandaz LINK=/etc/nginx/sites-enabled/barandaz
[[ -d /etc/nginx/sites-enabled ]] || { echo "nginx has no sites-enabled folder. Add the two nginx-*.conf files by hand."; exit 1; }

write_site() { # the files to join, in order; puts the old site back if nginx refuses the new one
  local old=""; if [[ -f $SITE ]]; then old="$(mktemp)"; cp "$SITE" "$old"; fi
  local v6='#IPV6 '; [[ -s /proc/net/if_inet6 ]] || v6='#none '
  cat "$@" | sed -e "s/__DOMAIN__/$DOMAIN/g" -e "s/$v6//" > "$SITE"
  ln -sfn "$SITE" "$LINK"
  if ! nginx -t; then
    if [[ -n $old ]]; then cp "$old" "$SITE"; else rm -f "$LINK" "$SITE"; fi
    echo "nginx refused the new site, so it was taken back out."; exit 1
  fi
  if [[ -n $old ]]; then rm -f "$old"; fi
  systemctl reload nginx
}

if [[ ! -f /etc/letsencrypt/live/$DOMAIN/fullchain.pem ]]; then
  say "HTTPS certificate"
  getent ahosts "$DOMAIN" >/dev/null || { echo "$DOMAIN does not point anywhere yet. Add the DNS record, wait a few minutes and run this again."; exit 1; }
  install -d -m 755 /var/www/barandaz-acme
  write_site nginx-http.conf
  certbot certonly --webroot -w /var/www/barandaz-acme -d "$DOMAIN" --deploy-hook "systemctl reload nginx"
fi
say "nginx"
write_site nginx-http.conf nginx-https.conf

say "Done: https://$DOMAIN"
