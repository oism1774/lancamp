#!/bin/sh
grep -q node1.dev /etc/hosts || echo "127.0.0.1 node1.dev.khandev.xyz" >> /etc/hosts
pkill -f "php-server -r public"; pkill -f rig/wings/wings; sleep 1
cd /home/claude/src/pel-rc
setsid /home/claude/fp/php php-server -r public -l 127.0.0.1:8088 >/home/claude/rig/panel.log 2>&1 </dev/null &
PANEL=http://127.0.0.1:8088 TOKEN=testtokenid12345.tttttttttttttttttttttttttttttttttttttttttttttttttttttttttttttttt setsid /home/claude/rig/wings/wings >/home/claude/rig/wings.log 2>&1 </dev/null &
