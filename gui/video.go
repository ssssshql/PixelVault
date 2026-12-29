package main

import (
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Wails buffers each Windows asset response until the handler returns. Give
// the video element a real streaming response for just the active original.
type videoStream struct {
	mu     sync.Mutex
	server *http.Server
	url    string
	bytes  *atomic.Int64
}

func (a *App) OpenVideoStream(key string, size int64) (string, error) {
	if key == "" {
		return "", errors.New("missing video key")
	}
	return a.video.open(func(w http.ResponseWriter, r *http.Request) {
		a.svc.StreamCloudVideo(w, r, key, size)
	})
}

func (a *App) CloseVideoStream(url string) {
	if url != "" {
		a.video.close(url)
	}
}

func (a *App) VideoStreamBytes(url string) int64 {
	a.video.mu.Lock()
	defer a.video.mu.Unlock()
	if a.video.bytes == nil || url != a.video.url {
		return 0
	}
	return a.video.bytes.Load()
}

func (v *videoStream) open(serve http.HandlerFunc) (string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	host, path := listener.Addr().String(), "/"+rand.Text()
	count := new(atomic.Int64)
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.Host != host || r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			serve(&videoWriter{ResponseWriter: w, count: count}, r)
		}),
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.server != nil {
		v.server.Close()
	}
	v.server, v.url, v.bytes = server, "http://"+host+path, count
	go server.Serve(listener)
	return v.url, nil
}

func (v *videoStream) close(url string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.server != nil && (url == "" || url == v.url) {
		v.server.Close()
		v.server, v.url, v.bytes = nil, "", nil
	}
}

type videoWriter struct {
	http.ResponseWriter
	count *atomic.Int64
}

func (w *videoWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.count.Add(int64(n))
	return n, err
}
