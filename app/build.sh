#!/bin/sh
# Собирает установщик Windows и пакет Linux в dist/. Запускать в Linux.
set -e
cd "$(dirname "$0")"
export CGO_ENABLED=0 GOARCH=amd64
FLAGS="-s -w -X main.built=$(date +%s)"
mkdir -p dist
GOOS=windows go build -trimpath -ldflags "-H=windowsgui $FLAGS" -o dist/LANCamp-Setup.exe .
P=$(mktemp -d)
mkdir -p "$P/DEBIAN" "$P/usr/bin" "$P/usr/share/applications" "$P/usr/share/icons/hicolor/scalable/apps"
GOOS=linux go build -trimpath -ldflags "$FLAGS" -o "$P/usr/bin/lancamp" .
cp packaging/control "$P/DEBIAN/"
cp packaging/lancamp.desktop "$P/usr/share/applications/"
cp icon.svg "$P/usr/share/icons/hicolor/scalable/apps/lancamp.svg"
chmod -R u=rwX,go=rX "$P"
dpkg-deb --root-owner-group -Zxz --build "$P" dist/lancamp.deb
rm -rf "$P"
