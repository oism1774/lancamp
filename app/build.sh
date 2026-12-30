#!/bin/sh
# build.sh 2.8.0 - собирает установщик Windows и пакет Linux в dist/. Запускать в Linux.
# Нужен x86_64-w64-mingw32-windres (пакет binutils-mingw-w64-x86-64): значок и версия exe.
set -e
cd "$(dirname "$0")"
VERSION=${1:-$(cat ../VERSION)}
export CGO_ENABLED=0 GOARCH=amd64
FLAGS="-s -w -X main.built=$(date +%s) -X main.version=$VERSION"
mkdir -p dist
(cd build && sed "s/@VERSION@/$VERSION/g; s/@COMMAS@/$(echo "$VERSION" | tr . ,)/g" app.rc > ready.rc &&
  x86_64-w64-mingw32-windres --preprocessor=cat ready.rc -O coff -o ../rsrc_windows_amd64.syso && rm ready.rc)
GOOS=windows go build -trimpath -ldflags "-H=windowsgui $FLAGS" -o dist/LANCamp-Setup.exe .
P=$(mktemp -d)
mkdir -p "$P/DEBIAN" "$P/usr/bin" "$P/usr/share/applications" "$P/usr/share/icons/hicolor/scalable/apps" "$P/usr/share/doc/lancamp"
GOOS=linux go build -trimpath -ldflags "$FLAGS" -o "$P/usr/bin/lancamp" .
sed "s/@VERSION@/$VERSION/" packaging/control > "$P/DEBIAN/control"
cp packaging/lancamp.desktop "$P/usr/share/applications/"
cp ui/licenses.txt "$P/usr/share/doc/lancamp/copyright"
cp icon.svg "$P/usr/share/icons/hicolor/scalable/apps/lancamp.svg"
chmod -R u=rwX,go=rX "$P"
dpkg-deb --root-owner-group -Zxz --build "$P" dist/lancamp.deb
rm -rf "$P"
