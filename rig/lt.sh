cd /home/claude/lancamp-link; export PATH=$PATH:/usr/local/go/bin
gofmt -w *.go; go vet . && go test . 2>&1 | tail -30 && PELICAN_TEST_URL=http://127.0.0.1:8088 PELICAN_TEST_KEY=$(cat /home/claude/rig/key) WINGS_DEBUG=http://127.0.0.1:8089/debug NO_PROXY='*' no_proxy='*' timeout 200 go test -count=1 -run CreateWorld -v . 2>&1 | cut -c1-900 | tail -40
