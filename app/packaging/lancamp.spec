Name:     lancamp
Version:  @VERSION@
Release:  1
Summary:  LANCamp
License:  GPL-3.0-or-later
URL:      https://github.com/oism1774/lancamp
Requires: webkit2gtk4.1, xdg-utils, zenity

%description
Installs the camp's Minecraft, signs you in and opens lancamp:// links.

%files
%attr(755, root, root) /usr/bin/lancamp
/usr/share/applications/lancamp.desktop
/usr/share/icons/hicolor/scalable/apps/lancamp.svg
%license /usr/share/licenses/lancamp/copyright
