package main

import (
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestStreamRangeAndAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.mp3")
	if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	s := streamServer{tracks: map[string]song{"abc": {id: "abc", path: path}}}
	for _, tc := range []struct {
		ttl    time.Duration
		tamper bool
		status int
	}{{time.Hour, false, 206}, {-time.Hour, false, 404}, {time.Hour, true, 404}} {
		until := strconv.FormatInt(time.Now().Add(tc.ttl).Unix(), 10)
		sig := hex.EncodeToString(s.signature("/stream/abc", until))
		if tc.tamper {
			sig = "00"
		}
		req := httptest.NewRequest("GET", "/stream/abc?until="+until+"&sig="+sig, nil)
		req.Header.Set("Range", "bytes=2-4")
		res := httptest.NewRecorder()
		s.ServeHTTP(res, req)
		if res.Code != tc.status || (res.Code == 206 && res.Body.String() != "cde") {
			t.Fatalf("got %d %q", res.Code, res.Body.String())
		}
	}
}
