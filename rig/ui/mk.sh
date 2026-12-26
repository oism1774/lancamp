# панель с нуля: один сервер, заведённый руками, без предела памяти
cd /home/claude/src/pel-rc; /home/claude/fp/phpx /home/claude/rig/clean.php; echo
K=$(cat /home/claude/rig/key); A="curl -s --noproxy * -H Authorization:\ Bearer\ $K -H Accept:application/json -H Content-Type:application/json"
c(){ curl -s --noproxy '*' -H "Authorization: Bearer $K" -H 'Accept: application/json' -H 'Content-Type: application/json' "$@"; }
AL=$(c http://127.0.0.1:8088/api/application/nodes/1/allocations | python3 -c "import json,sys;print([d['attributes']['id'] for d in json.load(sys.stdin)['data'] if d['attributes']['port']==25566][0])")
c -X POST http://127.0.0.1:8088/api/application/servers -d '{"name":"Silvia","user":1,"egg":1,"environment":{"USER_AGENT":"x","MINECRAFT_VERSION":"26.4.1","SERVER_JARFILE":"server.jar","BUILD_NUMBER":"latest","PROJECT":"paper"},"limits":{"memory":0,"swap":0,"disk":0,"io":500,"cpu":0},"feature_limits":{"databases":0,"allocations":0,"backups":0},"allocation":{"default":'$AL'},"start_on_completion":false}' | head -c 300; echo
sleep 6
U=$(c "http://127.0.0.1:8088/api/application/servers" | python3 -c "import json,sys;print(json.load(sys.stdin)['data'][0]['attributes']['uuid'])")
c -X POST "http://127.0.0.1:8088/api/client/servers/$U/files/write?file=%2Feula.txt" -d 'eula=true'
c -X POST "http://127.0.0.1:8088/api/client/servers/$U/power" -d '{"signal":"start"}'; echo $U
