#!/usr/bin/env bash
# Read-only look at the server before installing Barandaz. Changes nothing.
D="${1:-upload.example.com}"
yes() { "$@" &>/dev/null && echo yes || echo no; }
echo "system:        $(. /etc/os-release; echo "$PRETTY_NAME"), $(uname -m), user $(whoami)"
echo "sudo or root:  $( [[ $EUID -eq 0 ]] && echo root || (id -nG | grep -qw sudo && echo "sudo group" || echo no) )"
echo "certbot:       $(command -v certbot || echo missing)"
echo "port 8090:     $(ss -ltnH 'sport = :8090' | grep -q . && echo USED || echo free)"
echo "sites-enabled: $(ls /etc/nginx/sites-enabled 2>/dev/null | tr '\n' ' ')"
echo "conf.d:        $(ls /etc/nginx/conf.d 2>/dev/null | tr '\n' ' ')"
echo "mentions $D: $(grep -rlsF "$D" /etc/nginx 2>/dev/null | tr '\n' ' ')"
echo "/var/www/uploads: $(stat -c '%U:%G %a' /var/www/uploads 2>/dev/null || echo "not there")"
echo "barandaz user: $(yes id barandaz)"
echo "free disk:     $(df -h --output=avail /var | tail -1 | tr -d ' ')"
echo "free memory:   $(free -h | awk '/^Mem/{print $7}')"
echo "== check finished"
