#!/bin/sh
# build.sh 2.8.0 - собирает установщик Windows и пакеты для Debian, Arch и Fedora в dist/. Запускать в Linux.
# Нужен x86_64-w64-mingw32-windres (пакет binutils-mingw-w64-x86-64): значок и версия exe,
# bsdtar (пакет libarchive-tools): пакет для Arch, и rpmbuild (пакет rpm): для Fedora.
set -e
cd "$(dirname "$0")"
VERSION=${1:-$(cat ../VERSION)}
export CGO_ENABLED=0 GOARCH=amd64
FLAGS="-s -w -X main.built=$(date +%s) -X main.version=$VERSION"
mkdir -p dist
python3 client/build.py "$VERSION" # меню внутри игры, нужен JDK 25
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

# Arch: те же файлы, другая опись. Собираем сами, чтобы не тащить сюда makepkg.
rm -r "$P/DEBIAN"
mkdir -p "$P/usr/share/licenses"
mv "$P/usr/share/doc/lancamp" "$P/usr/share/licenses/lancamp"
rmdir "$P/usr/share/doc"
sed "s/@VERSION@/$VERSION/; s/@DATE@/$(date +%s)/; s/@SIZE@/$(du -sb "$P/usr" | cut -f1)/" packaging/PKGINFO > "$P/.PKGINFO"
chmod 644 "$P/.PKGINFO"
OUT=$PWD/dist
(cd "$P" &&
  bsdtar -czf .MTREE --format=mtree --uid 0 --gid 0 --options='!all,use-set,type,uid,gid,mode,time,size,sha256,link' .PKGINFO usr &&
  bsdtar -cf "$OUT/lancamp.pkg.tar.zst" --zstd --uid 0 --gid 0 --uname root --gname root .PKGINFO .MTREE usr)

# Fedora: снова те же файлы. Программа уже собрана, поэтому rpmbuild только упаковывает.
rm "$P/.PKGINFO" "$P/.MTREE"
R=$(mktemp -d)
sed "s/@VERSION@/$VERSION/" packaging/lancamp.spec > "$R/lancamp.spec"
rpmbuild -bb --quiet --target x86_64 --buildroot "$P" --define "_topdir $R" --define "_rpmdir $R" \
  --define "_build_name_fmt lancamp.rpm" --define "debug_package %{nil}" --define "__os_install_post %{nil}" \
  --define "_build_id_links none" --define "_binary_payload w19.zstdio" --define "__spec_clean_body %{nil}" "$R/lancamp.spec"
cp "$R/lancamp.rpm" dist/
rm -rf "$P" "$R"
