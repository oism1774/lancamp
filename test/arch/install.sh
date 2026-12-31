#!/bin/bash
# Проверка пакета в чистом Arch Linux: установка, окно, набор игры, удаление.
# Запускает GitHub Actions в контейнере archlinux. Набор игры качается настоящий.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p shots
export LIBGL_ALWAYS_SOFTWARE=1

ok() { echo "  ok: $1"; }
bad() { echo "ОШИБКА: $1"; shoot failed || true; cat /tmp/app.log || true; exit 1; }
shoot() { DISPLAY=:9 import -window root "shots/$1.png"; echo "SHOT $1 $(magick "shots/$1.png" -resize 1100x -quality 70 jpg:- | base64 -w0)"; }
friend() { runuser -u friend -- env HOME=/home/friend DISPLAY=:9 XDG_RUNTIME_DIR=/run/friend LANG=C.UTF-8 "$@"; }

pacman -Syu --noconfirm --noprogressbar >/dev/null
pacman -U --noconfirm --noprogressbar ../../app/dist/lancamp.pkg.tar.zst
ok "пакет встал: $(pacman -Q lancamp webkit2gtk-4.1 | tr '\n' ' ')"
pacman -Qkk lancamp || bad "файлы пакета не сходятся с описью"
grep -q "x-scheme-handler/lancamp=lancamp.desktop" /usr/share/applications/mimeinfo.cache || bad "нет ссылок lancamp://"
ok "ссылки lancamp:// знает система"

pacman -S --noconfirm --noprogressbar --needed xorg-server-xvfb xdotool imagemagick weston dbus ttf-dejavu >/dev/null
useradd -m friend
install -d -o friend -m 700 /run/friend
Xvfb :9 -screen 0 1400x900x24 >/dev/null 2>&1 &
sleep 2

friend dbus-run-session lancamp > /tmp/app.log 2>&1 &
for _ in $(seq 60); do friend xdotool search --name '^LANCamp$' >/dev/null 2>&1 && break; sleep 0.5; done
friend xdotool search --name '^LANCamp$' >/dev/null || bad "окно не открылось"
sleep 5; shoot window; ok "окно открылось"
friend xdotool mousemove 870 579 click 1 # «Установить»: без оконного менеджера окно всегда в одном месте

KIT=/home/friend/.local/share/lancamp/kit
for _ in $(seq 240); do [ -x "$KIT/bin/freesmlauncher" ] && [ -f "$KIT/manifest.txt" ] && break; sleep 1; done
[ -x "$KIT/bin/freesmlauncher" ] || bad "набор игры не поставился"
sleep 5; shoot kit; ok "набор игры на месте"
(cd "$KIT" && friend env QT_QPA_PLATFORM=offscreen ./FreesmLauncher --version) || bad "лаунчер из набора не запускается"
ok "лаунчер запускается"
pkill -x lancamp || true; sleep 2

# Hyprland работает на Wayland: проверяем и там, без X11.
friend weston --backend=headless --socket=wl-test --idle-time=0 > /tmp/weston.log 2>&1 &
sleep 3
friend env -u DISPLAY GDK_BACKEND=wayland WAYLAND_DISPLAY=wl-test dbus-run-session lancamp > /tmp/app.log 2>&1 &
sleep 12
pgrep -f WebKitWebProcess >/dev/null || bad "на Wayland окно не открылось"
ok "окно живёт на Wayland"
pkill -x lancamp || true; sleep 1

pacman -R --noconfirm lancamp >/dev/null
[ ! -e /usr/bin/lancamp ] && ok "пакет удаляется"
chmod -R a+rwX shots
