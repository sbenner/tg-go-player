package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLocalPlayback(t *testing.T) {
	dir := t.TempDir()
	for _, ext := range []string{"mp3", "mp4"} {
		if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.2", "-metadata", "title=Demo", "-metadata", "artist=Artist", filepath.Join(dir, "sample."+ext)).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}
	songs, err := library(dir)
	if err != nil || len(songs) != 2 {
		t.Fatalf("library %v %v", songs, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sendAudio" {
			f, _, err := r.FormFile("audio")
			if err != nil {
				t.Error(err)
			} else {
				defer f.Close()
				n, _ := io.Copy(io.Discard, f)
				if n == 0 {
					t.Error("empty audio")
				}
			}
			if r.FormValue("title") != "Demo" {
				t.Error("missing title")
			}
		}
		io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer server.Close()
	b := bot{url: server.URL + "/", songs: songs}
	for i, s := range songs {
		if s.label() != "Artist — Demo" {
			t.Error(s)
		}
		if err := b.play(42, s); err != nil {
			t.Error(strconv.Itoa(i), err)
		}
	}
}

func TestLibraryPassword(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		io.WriteString(w, `{"ok":true,"result":true}`)
	}))
	defer server.Close()
	b := bot{url: server.URL + "/", password: "secret", unlocked: make(map[int64]bool)}
	m := &message{Text: "secret"}
	m.Chat.ID = 42
	for _, step := range []struct {
		kind, text, want string
		unlocked         bool
	}{
		{"group", "secret", "", false},
		{"private", "/list", "/sendMessage", false},
		{"private", "wrong", "/sendMessage", false},
		{"private", "secret", "/deleteMessage,/sendMessage", true},
	} {
		calls = nil
		m.Chat.Type, m.Text = step.kind, step.text
		if err := b.handle(update{Message: m}); err != nil {
			t.Fatal(err)
		}
		if strings.Join(calls, ",") != step.want || b.unlocked[42] != step.unlocked {
			t.Fatalf("unexpected access or responses for %s: %v", step.kind, calls)
		}
	}
}
