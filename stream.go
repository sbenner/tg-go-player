package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const uploadLimit = 50_000_000

type streamServer struct {
	origin string
	key    [32]byte
	tracks map[string]song
}

func startStream(origin, addr string, songs []song) (*streamServer, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return nil, errors.New("stream_url must be an HTTPS origin such as https://music.example.com")
	}
	s := &streamServer{origin: strings.TrimRight(origin, "/"), tracks: make(map[string]song)}
	rand.Read(s.key[:])
	for _, track := range songs {
		s.tracks[track.id] = track
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	slog.Info("Stream listener started", "address", listener.Addr().String())
	go func() { fatal(server.Serve(listener)) }()
	return s, nil
}
func (s *streamServer) signature(path, expiry string) []byte {
	mac := hmac.New(sha256.New, s.key[:])
	mac.Write([]byte(path + "\n" + expiry))
	return mac.Sum(nil)
}
func (b *bot) streamLink(chat int64, s song) error {
	path := "/stream/" + s.id
	expiry := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10)
	link := b.stream.origin + path + "?until=" + expiry + "&sig=" + hex.EncodeToString(b.stream.signature(path, expiry))
	err := b.call("sendMessage", fields{"chat_id": chat, "text": s.label(), "reply_markup": fields{"inline_keyboard": [][]fields{{{"text": "Stream track", "url": link}}}}}, nil)
	if err == nil {
		slog.Info("Stream link sent", "track", s.title)
	}
	return err
}
func (s *streamServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	expiry := r.URL.Query().Get("until")
	end, err := strconv.ParseInt(expiry, 10, 64)
	sig, _ := hex.DecodeString(r.URL.Query().Get("sig"))
	track, ok := s.tracks[strings.TrimPrefix(r.URL.Path, "/stream/")]
	if !ok || r.URL.Path != "/stream/"+track.id || err != nil || time.Now().Unix() >= end || !hmac.Equal(sig, s.signature(r.URL.Path, expiry)) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(track.path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	kind := "audio/mpeg"
	if strings.EqualFold(filepath.Ext(track.path), ".mp4") {
		kind = "video/mp4"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, no-store")
	slog.Debug("Serving stream request", "track", track.title, "method", r.Method)
	http.ServeContent(w, r, track.title, info.ModTime(), f)
}
