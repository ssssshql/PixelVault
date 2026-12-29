package main

import (
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestVideoStream(t *testing.T) {
	a := &App{}
	defer a.video.close("")
	cancelled := make(chan struct{})
	address, err := a.video.open(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 32768))
		<-r.Context().Done()
		close(cancelled)
	})
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 3 * time.Second}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" {
		t.Fatal("expected loopback address")
	}
	u.Path = "/"
	denied, err := client.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	denied.Body.Close()
	if denied.StatusCode != http.StatusNotFound {
		t.Fatal("missing stream key accepted")
	}
	resp, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadFull(resp.Body, make([]byte, 16384)); err != nil {
		t.Fatal("did not receive a playable prefix before the handler returned", err)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Error("video should not be cached")
	}
	next, err := a.video.open(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "next") })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("switching videos did not cancel the old request")
	}
	a.CloseVideoStream(address)
	resp2, err := client.Get(next)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	body, err := io.ReadAll(resp2.Body)
	if err != nil || string(body) != "next" || a.VideoStreamBytes(next) != 4 {
		t.Fatal("late cleanup interrupted the new stream")
	}
	a.CloseVideoStream(next)
	if a.VideoStreamBytes(next) != 0 {
		t.Fatal("progress still active after close")
	}
}
