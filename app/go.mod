module lancamp

go 1.24

require (
	github.com/ebitengine/purego v0.8.4
	github.com/jchv/go-webview2 v0.0.0
	golang.org/x/sys v0.0.0
)

require github.com/jchv/go-winloader v0.0.0

replace (
	github.com/ebitengine/purego => ../deps/purego
	github.com/jchv/go-webview2 => ../deps/go-webview2
	github.com/jchv/go-winloader => ../deps/go-winloader
	golang.org/x/sys => ../xsys
)
