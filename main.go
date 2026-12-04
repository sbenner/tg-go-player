package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type song struct {
	path, title, artist, id string
	duration                int
	size                    int64
}

func (s song) label() string {
	if s.artist != "" {
		return s.artist + " — " + s.title
	}
	return s.title
}

func fileSize(n int64) string {
	for _, unit := range []struct {
		bytes int64
		name  string
	}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if n >= unit.bytes {
			return fmt.Sprintf("%.1f %s", float64(n)/float64(unit.bytes), unit.name)
		}
	}
	return fmt.Sprintf("%d B", n)
}

func library(dir string) ([]song, error) {
	var songs []song
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !d.Type().IsRegular() || (ext != ".mp3" && ext != ".mp4") {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=index:format=duration:format_tags=artist,title", "-of", "json", path).Output()
		var meta struct {
			Streams []json.RawMessage
			Format  struct {
				Duration string
				Tags     map[string]string
			}
		}
		if err != nil || json.Unmarshal(out, &meta) != nil || len(meta.Streams) == 0 {
			slog.Warn("Skipping unreadable or audio-free file", "path", path)
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		digest := sha256.Sum256([]byte(rel))
		info, err := d.Info()
		if err != nil {
			return err
		}
		s := song{size: info.Size(), path: path, title: strings.TrimSuffix(d.Name(), filepath.Ext(path)), id: fmt.Sprintf("%x", digest[:16])}
		for key, value := range meta.Format.Tags {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			switch strings.ToLower(key) {
			case "artist":
				s.artist = value
			case "title":
				s.title = value
			}
		}
		seconds, _ := strconv.ParseFloat(meta.Format.Duration, 64)
		if seconds > 0 {
			s.duration = int(math.Round(seconds))
		}
		songs = append(songs, s)
		return nil
	})
	sort.SliceStable(songs, func(i, j int) bool { return strings.ToLower(songs[i].label()) < strings.ToLower(songs[j].label()) })
	return songs, err
}

type bot struct {
	stream   *streamServer
	password string
	unlocked map[int64]bool
	url      string
	client   http.Client
	songs    []song
}
type fields = map[string]any

func (b *bot) request(method, kind string, body io.Reader, result any) error {
	resp, err := b.client.Post(b.url+method, kind, body)
	if err != nil {
		return fmt.Errorf("Telegram %s connection failed", method)
	}
	defer resp.Body.Close()
	var envelope struct {
		Ok          bool
		Description string
		Result      json.RawMessage
	}
	if err = json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return err
	}
	if !envelope.Ok {
		return fmt.Errorf("%s: %s", method, envelope.Description)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}
func (b *bot) call(method string, params fields, result any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return b.request(method, "application/json", bytes.NewReader(data), result)
}

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

func (b *bot) list(chat int64, msg, page int) error {
	const size = 8
	pages := (len(b.songs) + size - 1) / size
	if page < 0 || (page >= pages && page != 0) {
		return errors.New("invalid page")
	}
	rows := [][]button{}
	title := "No MP3 or MP4 tracks found."
	if pages > 0 {
		title = fmt.Sprintf("Choose a song · %d/%d", page+1, pages)
		for _, s := range b.songs[page*size : min((page+1)*size, len(b.songs))] {
			rows = append(rows, []button{{filepath.Base(s.path) + " - " + s.title + " (" + fileSize(s.size) + ")", "s" + s.id}})
		}
		var nav []button
		if page > 0 {
			nav = append(nav, button{"‹ Previous", "p" + strconv.Itoa(page-1)})
		}
		if page+1 < pages {
			nav = append(nav, button{"Next ›", "p" + strconv.Itoa(page+1)})
		}
		if len(nav) > 0 {
			rows = append(rows, nav)
		}
	}
	params := fields{"chat_id": chat, "text": title, "reply_markup": fields{"inline_keyboard": rows}}
	method := "sendMessage"
	if msg != 0 {
		method = "editMessageText"
		params["message_id"] = msg
	}
	return b.call(method, params, nil)
}
func (b *bot) play(chat int64, s song) error {
	path := s.path
	if b.stream != nil {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Size() > uploadLimit {
			return b.streamLink(chat, s)
		}
	}
	if strings.EqualFold(filepath.Ext(path), ".mp4") {
		dir, err := os.MkdirTemp("", "tg-audio-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		path = filepath.Join(dir, "track.mp3")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-i", s.path, "-map", "0:a:0", "-c:a", "libmp3lame", "-q:a", "2", path).Run(); err != nil {
			return fmt.Errorf("extract audio: %w", err)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > uploadLimit {
		if b.stream != nil {
			return b.streamLink(chat, s)
		}
		return errors.New("audio exceeds the Telegram upload limit")
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	form := multipart.NewWriter(writer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := func() error {
			for k, v := range map[string]string{"chat_id": strconv.FormatInt(chat, 10), "title": s.title, "caption": "File size: " + fileSize(info.Size()), "performer": s.artist, "duration": strconv.Itoa(s.duration)} {
				if err := form.WriteField(k, v); err != nil {
					return err
				}
			}
			part, err := form.CreateFormFile("audio", strings.TrimSuffix(filepath.Base(s.path), filepath.Ext(s.path))+".mp3")
			if err != nil {
				return err
			}
			if _, err = io.Copy(part, f); err != nil {
				return err
			}
			return form.Close()
		}()
		writer.CloseWithError(err)
	}()
	err = b.request("sendAudio", form.FormDataContentType(), reader, nil)
	reader.Close()
	<-done
	if err == nil {
		slog.Info("Audio uploaded", "track", s.title, "bytes", info.Size())
	}
	return err
}

type message struct {
	ID   int `json:"message_id"`
	Chat struct {
		ID   int64
		Type string
	}
	Text string
}
type update struct {
	ID       int64 `json:"update_id"`
	Message  *message
	Callback *struct {
		ID, Data string
		Message  *message
	} `json:"callback_query"`
}

func (b *bot) handle(u update) error {
	if q := u.Callback; q != nil {
		if err := b.call("answerCallbackQuery", fields{"callback_query_id": q.ID}, nil); err != nil {
			slog.Error("Bot operation failed", "error", err)
		}
		if q.Message == nil || q.Message.Chat.Type != "private" || !b.unlocked[q.Message.Chat.ID] || q.Data == "" {
			return nil
		}
		chat := q.Message.Chat.ID
		switch q.Data[0] {
		case 'p':
			page, err := strconv.Atoi(q.Data[1:])
			if err != nil {
				return err
			}
			return b.list(chat, q.Message.ID, page)
		case 's':
			for _, s := range b.songs {
				if s.id == q.Data[1:] {
					if err := b.play(chat, s); err != nil {
						slog.Error("Bot operation failed", "error", err)
						return b.call("sendMessage", fields{"chat_id": chat, "text": "Could not send this track. Check that the file is readable and its audio fits Telegram’s 50 MB limit."}, nil)
					}
					return nil
				}
			}
			return b.call("sendMessage", fields{"chat_id": chat, "text": "This track is no longer listed. Use /list to browse."}, nil)
		}
	}
	if m := u.Message; m != nil {
		if m.Chat.Type != "private" {
			return nil
		}
		chat := m.Chat.ID
		if !b.unlocked[chat] {
			if b.password != "" && m.Text == b.password {
				b.unlocked[chat] = true
				slog.Debug("Library unlocked")
				if err := b.call("deleteMessage", fields{"chat_id": chat, "message_id": m.ID}, nil); err != nil {
					slog.Error("Bot operation failed", "error", err)
				}
				return b.list(chat, 0, 0)
			}
			return b.call("sendMessage", fields{"chat_id": chat, "text": "Send the music library password to unlock the song list."}, nil)
		}
		words := strings.Fields(m.Text)
		if len(words) > 0 {
			cmd, _, _ := strings.Cut(words[0], "@")
			if cmd == "/start" || cmd == "/list" {
				return b.list(m.Chat.ID, 0, 0)
			}
		}
	}
	return nil
}
func main() {
	cfg, err := loadConfig("config.json")
	if err != nil {
		fatal(err)
	}
	if err := configureLogging(cfg); err != nil {
		fatal(err)
	}
	for _, name := range []string{"ffprobe", "ffmpeg"} {
		if _, err := exec.LookPath(name); err != nil {
			fatal(err)
		}
	}
	dir, err := filepath.Abs(cfg.MusicDir)
	if err != nil {
		fatal(err)
	}
	songs, err := library(dir)
	if err != nil {
		fatal(err)
	}
	slog.Info("Library indexed", "tracks", len(songs), "directory", dir)
	b := bot{password: cfg.LibraryPassword, unlocked: make(map[int64]bool), url: "https://api.telegram.org/bot" + cfg.BotToken + "/", songs: songs, client: http.Client{Timeout: 3 * time.Minute}}
	if cfg.StreamURL != "" {
		b.stream, err = startStream(cfg.StreamURL, cfg.StreamAddr, songs)
		if err != nil {
			fatal(err)
		}
	}
	slog.Info("Telegram polling started")
	var offset int64
	for {
		var updates []update
		if err := b.call("getUpdates", fields{"offset": offset, "timeout": 30, "allowed_updates": []string{"message", "callback_query"}}, &updates); err != nil {
			slog.Error("Bot operation failed", "error", err)
			time.Sleep(3 * time.Second)
			continue
		}
		for _, u := range updates {
			if err := b.handle(u); err != nil {
				slog.Error("Bot operation failed", "error", err)
			}
			offset = u.ID + 1
		}
	}
}
